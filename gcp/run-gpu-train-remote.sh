#!/usr/bin/env bash
set -euo pipefail

# Remote T4 GPU training job for Scylla using Rust+CUDA `bullet`.
# Executed on scylla-gpu-1 inside tmux by gcp/pipeline.sh.
#
# Steps:
#   1. Hardware & toolchain bootstrap (CUDA, numpy, Rust/cargo)
#   2. Download all 50M+ shards from gs://<bucket>/runs/<RUN_ID>/shards/*.bin
#   3. Convert Scylla .bin -> bullet ChessBoard .bin
#   4. Merge and shuffle all 32-byte records in RAM (chunked write)
#   5. Build & run gcp/bullet-trainer (CUDA)
#   6. Wrap quantised.bin with SCYLLANN header & verify exact 394,788 bytes
#   7. Upload .nnue, metadata.json, train.log, and DONE marker to GCS
#   8. Power off VM immediately when AUTO_POWEROFF=1 (pipeline.sh also deletes VM)
#
# Usage:
#   ./run-gpu-train-remote.sh <RUN_ID> [OUT_NET_NAME] [SUPERBATCHES] [AUTO_POWEROFF]

RUN_ID="${1:?RUN_ID is required}"
OUT_NET_NAME="${2:-scylla-gen3.nnue}"
SUPERBATCHES="${3:-30}"
AUTO_POWEROFF="${4:-1}"

BUCKET="${SCYLLA_BUCKET:-gs://scylla-datagen-fleet-acumen-518509-c8}"
SHUFFLE_SEED="${SHUFFLE_SEED:-42}"
BASE_DIR="$(cd "$(dirname "$0")" && pwd)"
WORK="$HOME/scylla-train-work/${RUN_ID}"
RAW_DIR="${WORK}/raw_shards"
BULLET_DIR="${WORK}/bullet_shards"
MERGED_BIN="${WORK}/bullet-train.bin"
CKPT_DIR="${WORK}/checkpoints"
OUT_NNUE="${WORK}/${OUT_NET_NAME}"
LOG_FILE="$HOME/scylla-train-work/train-${RUN_ID}.log"

SHARDS_PREFIX="${PRIMARY_SHARDS_PREFIX:-${BUCKET}/runs/${RUN_ID}/shards}"
EXTRA_SHARDS_PREFIXES="${EXTRA_SHARDS_PREFIXES:-}" # Optional comma-separated GCS shards prefixes for replay mixing
WEIGHTS_PREFIX="${BUCKET}/weights/${RUN_ID}"
RAM_SHUFFLE_MAX_BYTES="${RAM_SHUFFLE_MAX_BYTES:-4294967296}" # 4 GiB threshold before disk-bucket shuffle
SHUFFLE_BUCKETS="${SHUFFLE_BUCKETS:-32}"
SCYLLA_WDL_START="${SCYLLA_WDL_START:-0.25}"
SCYLLA_WDL_END="${SCYLLA_WDL_END:-${SCYLLA_WDL_START}}"
SCYLLA_BATCHES_PER_SB="${SCYLLA_BATCHES_PER_SB:-6104}"
SCYLLA_BATCH_SIZE="${SCYLLA_BATCH_SIZE:-16384}"
SCYLLA_INITIAL_LR="${SCYLLA_INITIAL_LR:-0.001}"
SCYLLA_FINAL_LR="${SCYLLA_FINAL_LR:-0.0001}"
SCYLLA_SAVE_RATE="${SCYLLA_SAVE_RATE:-5}"
SCYLLA_LOADER_THREADS="${SCYLLA_LOADER_THREADS:-$(nproc)}"
CONVERT_JOBS="${CONVERT_JOBS:-2}"
CACHE_BULLET_SHARDS="${CACHE_BULLET_SHARDS:-1}"
CACHE_SHUFFLED_BIN="${CACHE_SHUFFLED_BIN:-1}"
SHUFFLED_BIN_URI="${WEIGHTS_PREFIX}/bullet-train.bin"

SCYLLA_HIDDEN_SIZE="${SCYLLA_HIDDEN_SIZE:-512}"
SCYLLA_OUTPUT_BUCKETS="${SCYLLA_OUTPUT_BUCKETS:-8}"
SCYLLA_KING_BUCKETS="${SCYLLA_KING_BUCKETS:-8}"
SCYLLA_MIRROR_KING="${SCYLLA_MIRROR_KING:-1}"
EXPECTED_NNUE_BYTES=$(( 44 + (SCYLLA_KING_BUCKETS * 768 * SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_OUTPUT_BUCKETS * 2 * SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_OUTPUT_BUCKETS * 4) ))
SUCCEEDED=0

mkdir -p "$RAW_DIR" "$BULLET_DIR" "$CKPT_DIR" "$(dirname "$LOG_FILE")"
exec > >(tee -a "$LOG_FILE") 2>&1

on_exit() {
  local rc=$?
  set +e
  echo "[$(date -u +%FT%TZ)] on_exit triggered (rc=${rc}, succeeded=${SUCCEEDED})"
  if [ "$SUCCEEDED" != "1" ]; then
    echo "[$(date -u +%FT%TZ)] --- Diagnostic dmesg tail ---"
    (sudo dmesg -T 2>/dev/null || dmesg -T 2>/dev/null || true) | tail -n 25 || true
    free -h || true
    df -h / || true
    ls -la "$RAW_DIR" "$BULLET_DIR" 2>/dev/null | head -n 40 || true
  fi
  if command -v gcloud >/dev/null 2>&1; then
    gcloud storage cp "$LOG_FILE" "${WEIGHTS_PREFIX}/train.log" --quiet || true
    if [ "$SUCCEEDED" != "1" ]; then
      local fail_file
      fail_file="$(mktemp)"
      printf '{"run_id":"%s","exit_code":%d,"failed_at":"%s"}\n' \
        "$RUN_ID" "$rc" "$(date -u +%FT%TZ)" > "$fail_file"
      gcloud storage cp "$fail_file" "${WEIGHTS_PREFIX}/FAILED" --quiet || true
      rm -f "$fail_file"
    fi
  fi
  if [ "$AUTO_POWEROFF" = "1" ]; then
    echo "[$(date -u +%FT%TZ)] AUTO_POWEROFF=1 -> syncing and powering off GPU VM."
    sync
    sudo poweroff || true
  fi
  exit "$rc"
}
trap 'echo "[$(date -u +%FT%TZ)] [ERR] line=${LINENO} rc=$? cmd=${BASH_COMMAND}"' ERR
trap on_exit EXIT

echo "[$(date -u +%FT%TZ)] =========================================="
echo "[$(date -u +%FT%TZ)] Scylla Remote T4 GPU Training (bullet)"
echo "[$(date -u +%FT%TZ)]   RUN_ID:        ${RUN_ID}"
echo "[$(date -u +%FT%TZ)]   OUT_NET_NAME:  ${OUT_NET_NAME}"
echo "[$(date -u +%FT%TZ)]   SUPERBATCHES:  ${SUPERBATCHES}"
echo "[$(date -u +%FT%TZ)]   SHUFFLE_SEED:  ${SHUFFLE_SEED}"
echo "[$(date -u +%FT%TZ)]   SHARDS_PREFIX: ${SHARDS_PREFIX}"
echo "[$(date -u +%FT%TZ)]   WEIGHTS_DEST:  ${WEIGHTS_PREFIX}"
echo "[$(date -u +%FT%TZ)] =========================================="

echo "[$(date -u +%FT%TZ)] [1/6] Checking hardware & bootstrapping toolchain..."
sudo systemctl stop unattended-upgrades apt-daily.timer apt-daily-upgrade.timer 2>/dev/null || true
export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l
nvidia-smi
nproc
free -h
df -h /

if ! python3 -c "import numpy" >/dev/null 2>&1; then
  sudo apt-get update -qq
  sudo NEEDRESTART_MODE=l apt-get install -y -qq python3-numpy
fi

if ! command -v cc >/dev/null 2>&1 || ! command -v pkg-config >/dev/null 2>&1 || ! command -v git >/dev/null 2>&1; then
  sudo apt-get update -qq
  sudo NEEDRESTART_MODE=l apt-get install -y -qq build-essential pkg-config git curl
fi

if [ -d /usr/local/cuda ]; then
  export CUDA_HOME="/usr/local/cuda"
  export CUDA_PATH="/usr/local/cuda"
  export PATH="/usr/local/cuda/bin:${PATH}"
  export LD_LIBRARY_PATH="/usr/local/cuda/lib64:${LD_LIBRARY_PATH:-}"
fi
command -v nvcc >/dev/null 2>&1 && nvcc --version || echo "WARNING: nvcc not found in PATH"

if [ ! -f "$HOME/.cargo/env" ] && ! command -v cargo >/dev/null 2>&1; then
  echo "[$(date -u +%FT%TZ)] Installing Rust toolchain via rustup..."
  curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh -s -- -y --default-toolchain stable
fi
if [ -f "$HOME/.cargo/env" ]; then
  # shellcheck disable=SC1091
  source "$HOME/.cargo/env"
fi
rustc --version
cargo --version

echo "[$(date -u +%FT%TZ)] [2/6] Checking shuffled cache / fetching shards (CACHE_SHUFFLED_BIN=${CACHE_SHUFFLED_BIN}, CACHE_BULLET_SHARDS=${CACHE_BULLET_SHARDS})..."
USED_SHUFFLED_CACHE=0
if [ "$CACHE_SHUFFLED_BIN" = "1" ] && gcloud storage ls "$SHUFFLED_BIN_URI" >/dev/null 2>&1; then
  echo "[$(date -u +%FT%TZ)] Found cached shuffled dataset at ${SHUFFLED_BIN_URI}; downloading directly..."
  if gcloud storage cp "$SHUFFLED_BIN_URI" "$MERGED_BIN" --quiet; then
    RAW_TOTAL_BYTES="$(stat -c%s "$MERGED_BIN")"
    if [ "$RAW_TOTAL_BYTES" -gt 0 ] && [ $((RAW_TOTAL_BYTES % 32)) -eq 0 ]; then
      TOTAL_POSITIONS=$((RAW_TOTAL_BYTES / 32))
      USED_SHUFFLED_CACHE=1
      echo "[$(date -u +%FT%TZ)] Reused cached bullet-train.bin: ${RAW_TOTAL_BYTES} bytes (${TOTAL_POSITIONS} positions). Skipping shard fetch/convert/shuffle!"
    else
      echo "[$(date -u +%FT%TZ)] WARNING: Cached bullet-train.bin invalid size (${RAW_TOTAL_BYTES}); falling back to shards." >&2
      rm -f "$MERGED_BIN"
    fi
  else
    echo "[$(date -u +%FT%TZ)] WARNING: Failed to download cached bullet-train.bin; falling back to shards." >&2
  fi
fi

if [ "$USED_SHUFFLED_CACHE" != "1" ]; then
CACHE_MAP="${WORK}/bullet_cache_map.tsv"
: > "$CACHE_MAP"
CACHE_HITS=0
CACHE_MISSES=0

fetch_prefix() {
  local tag="$1"
  local raw_prefix="$2"
  raw_prefix="${raw_prefix%/}"
  local bullet_prefix="${raw_prefix%/shards}/bullet_shards"
  echo "[$(date -u +%FT%TZ)]   [${tag}] raw=${raw_prefix} | bullet_cache=${bullet_prefix}"

  local raw_list bullet_list
  raw_list="$(gcloud storage ls -l "${raw_prefix}/*.bin" 2>/dev/null || true)"
  bullet_list=""
  if [ "$CACHE_BULLET_SHARDS" = "1" ]; then
    bullet_list="$(gcloud storage ls -l "${bullet_prefix}/*.bin" 2>/dev/null || true)"
  fi

  local missing_raw=()
  local cached_bullet=()
  local -A b_sizes=()
  while IFS= read -r line; do
    if [[ "$line" =~ ^[[:space:]]*([0-9]+)[[:space:]]+[^[:space:]]+[[:space:]]+(gs://[^[:space:]]+\.bin)$ ]]; then
      local bsz="${BASH_REMATCH[1]}"
      local bname="${BASH_REMATCH[2]##*/}"
      b_sizes["$bname"]="$bsz"
    fi
  done <<< "$bullet_list"

  while IFS= read -r line; do
    if [[ "$line" =~ ^[[:space:]]*([0-9]+)[[:space:]]+[^[:space:]]+[[:space:]]+(gs://[^[:space:]]+\.bin)$ ]]; then
      local rsz="${BASH_REMATCH[1]}"
      local ruri="${BASH_REMATCH[2]}"
      local rname="${ruri##*/}"
      if [ "$CACHE_BULLET_SHARDS" = "1" ] && [ "${b_sizes[$rname]:-}" = "$rsz" ]; then
        cached_bullet+=("${bullet_prefix}/${rname}")
        CACHE_HITS=$((CACHE_HITS + 1))
      else
        missing_raw+=("$ruri")
        printf '%s__%s\t%s/%s\n' "$tag" "$rname" "$bullet_prefix" "$rname" >> "$CACHE_MAP"
        CACHE_MISSES=$((CACHE_MISSES + 1))
      fi
    fi
  done <<< "$raw_list"

  if [ "${#cached_bullet[@]}" -gt 0 ]; then
    echo "[$(date -u +%FT%TZ)]   [${tag}] Downloading ${#cached_bullet[@]} cached bullet shard(s)..."
    local cdir="${BULLET_DIR}/${tag}"
    mkdir -p "$cdir"
    gcloud storage cp "${cached_bullet[@]}" "$cdir/" --quiet
    for f in "$cdir/"*.bin; do
      [ -e "$f" ] || continue
      mv "$f" "${BULLET_DIR}/${tag}__$(basename "$f")"
    done
    rmdir "$cdir" 2>/dev/null || true
  fi

  if [ "${#missing_raw[@]}" -gt 0 ]; then
    echo "[$(date -u +%FT%TZ)]   [${tag}] Downloading ${#missing_raw[@]} raw shard(s) to convert..."
    local rdir="${RAW_DIR}/${tag}"
    mkdir -p "$rdir"
    gcloud storage cp "${missing_raw[@]}" "$rdir/" --quiet
    for f in "$rdir/"*.bin; do
      [ -e "$f" ] || continue
      mv "$f" "${RAW_DIR}/${tag}__$(basename "$f")"
    done
    rmdir "$rdir" 2>/dev/null || true
  fi
}

fetch_prefix "primary" "$SHARDS_PREFIX"

if [ -n "$EXTRA_SHARDS_PREFIXES" ]; then
  IFS=',' read -r -a extra_arr <<< "$EXTRA_SHARDS_PREFIXES"
  extra_idx=1
  for extra_prefix in "${extra_arr[@]}"; do
    extra_prefix="${extra_prefix#"${extra_prefix%%[![:space:]]*}"}"
    extra_prefix="${extra_prefix%"${extra_prefix##*[![:space:]]}"}"
    [ -z "$extra_prefix" ] && continue
    fetch_prefix "extra${extra_idx}" "$extra_prefix"
    extra_idx=$((extra_idx + 1))
  done
fi

RAW_COUNT="$(find "$RAW_DIR" -maxdepth 1 -name '*.bin' | wc -l | tr -d ' ')"
CACHED_COUNT="$(find "$BULLET_DIR" -maxdepth 1 -name '*.bin' | wc -l | tr -d ' ')"
if [ $((RAW_COUNT + CACHED_COUNT)) -eq 0 ]; then
  echo "ERROR: No .bin shards found in ${SHARDS_PREFIX}" >&2
  exit 1
fi
echo "[$(date -u +%FT%TZ)] Shard cache summary: hits=${CACHE_HITS} misses=${CACHE_MISSES} (to_convert=${RAW_COUNT}, already_bullet=${CACHED_COUNT})"

if [ "$RAW_COUNT" -gt 0 ]; then
  echo "[$(date -u +%FT%TZ)] [3/6] Converting ${RAW_COUNT} raw shard(s) -> bullet format (parallel, jobs=${CONVERT_JOBS})..."
  free -h
  df -h /
  export BASE_DIR BULLET_DIR CACHE_MAP CACHE_BULLET_SHARDS
  set +e
  find "$RAW_DIR" -maxdepth 1 -name '*.bin' | sort | xargs -r -n 1 -P "$CONVERT_JOBS" bash -c '
    set -euo pipefail
    raw_file="$1"
    base="$(basename "$raw_file")"
    out_file="${BULLET_DIR}/${base}"
    python3 "${BASE_DIR}/convert-to-bullet.py" "$raw_file" "$out_file"
    raw_sz="$(stat -c%s "$raw_file")"
    out_sz="$(stat -c%s "$out_file")"
    if [ "$raw_sz" != "$out_sz" ]; then
      echo "ERROR: Size mismatch converting ${base}: raw=${raw_sz} vs bullet=${out_sz}" >&2
      exit 1
    fi
    rm -f "$raw_file"
    if [ "${CACHE_BULLET_SHARDS:-1}" = "1" ]; then
      dest_uri="$(awk -F"\t" -v k="$base" "\$1==k {print \$2; exit}" "$CACHE_MAP")"
      if [ -n "$dest_uri" ]; then
        (gcloud storage cp "$out_file" "$dest_uri" --quiet || echo "WARNING: Failed to cache ${dest_uri}" >&2) &
      fi
    fi
  ' _
  CONVERT_RC=$?
  set -e
  wait || true
  if [ "$CONVERT_RC" -ne 0 ]; then
    echo "[$(date -u +%FT%TZ)] ERROR: Shard conversion failed with rc=${CONVERT_RC}" >&2
    exit "$CONVERT_RC"
  fi
  free -h
  df -h /
else
  echo "[$(date -u +%FT%TZ)] [3/6] All shards came from GCS bullet_shards cache; skipping conversion!"
fi
rm -rf "$RAW_DIR"

RAW_TOTAL_BYTES="$(BULLET_DIR="$BULLET_DIR" python3 -c '
import glob, os
files = sorted(glob.glob(os.path.join(os.environ["BULLET_DIR"], "*.bin")))
print(sum(os.path.getsize(f) for f in files))
')"
if [ "$RAW_TOTAL_BYTES" -le 0 ] || [ $((RAW_TOTAL_BYTES % 32)) -ne 0 ]; then
  echo "ERROR: Invalid bullet shard total bytes: ${RAW_TOTAL_BYTES}" >&2
  exit 1
fi
TOTAL_POSITIONS=$((RAW_TOTAL_BYTES / 32))
echo "[$(date -u +%FT%TZ)] Ready to shuffle $((RAW_COUNT + CACHED_COUNT)) bullet shards: ${RAW_TOTAL_BYTES} bytes (${TOTAL_POSITIONS} positions)"

echo "[$(date -u +%FT%TZ)] [4/6] Merging & shuffling ${TOTAL_POSITIONS} positions..."
BULLET_DIR="$BULLET_DIR" MERGED_BIN="$MERGED_BIN" EXPECTED_BYTES="$RAW_TOTAL_BYTES" \
SHUFFLE_SEED="$SHUFFLE_SEED" RAM_SHUFFLE_MAX_BYTES="$RAM_SHUFFLE_MAX_BYTES" \
SHUFFLE_BUCKETS="$SHUFFLE_BUCKETS" \
python3 - <<'PY'
import glob
import os
import tempfile
import time
import numpy as np

t0 = time.time()
bullet_dir = os.environ["BULLET_DIR"]
merged_bin = os.environ["MERGED_BIN"]
expected_bytes = int(os.environ["EXPECTED_BYTES"])
seed = int(os.environ["SHUFFLE_SEED"])
ram_limit = int(os.environ["RAM_SHUFFLE_MAX_BYTES"])
num_buckets = max(2, int(os.environ["SHUFFLE_BUCKETS"]))

files = sorted(glob.glob(os.path.join(bullet_dir, "*.bin")))
if not files:
    raise RuntimeError(f"No converted shards in {bullet_dir}")

rec_dtype = np.dtype([("raw", "u1", (32,))])
total_records = expected_bytes // 32
rng = np.random.default_rng(seed)

if expected_bytes <= ram_limit:
    print(f"Using fast in-RAM shuffle ({expected_bytes / (1024**3):.2f} GiB <= {ram_limit / (1024**3):.2f} GiB limit)")
    buf = np.empty(total_records, dtype=rec_dtype)
    offset = 0
    for path in files:
        arr = np.fromfile(path, dtype=rec_dtype)
        n = len(arr)
        buf[offset:offset + n] = arr
        offset += n
        del arr
    if offset != total_records:
        raise RuntimeError(f"Expected {total_records} records, loaded {offset}")
    perm = rng.permutation(total_records)
    chunk_size = 2_000_000
    with open(merged_bin, "wb") as fout:
        for start in range(0, total_records, chunk_size):
            fout.write(buf[perm[start:start + chunk_size]].tobytes())
else:
    from concurrent.futures import ThreadPoolExecutor

    workers = max(1, min(os.cpu_count() or 1, 4, len(files)))
    print(f"Using parallel disk-bucket shuffle ({expected_bytes / (1024**3):.2f} GiB > {ram_limit / (1024**3):.2f} GiB limit, {num_buckets} buckets, {workers} workers)")
    chunk_recs = 1_000_000

    with tempfile.TemporaryDirectory(dir=os.path.dirname(merged_bin)) as bdir:
        # Partition shards evenly across workers; each worker writes its own bucket files (no lock contention).
        worker_shards = [files[i::workers] for i in range(workers)]

        def scatter_worker(wid: int, shard_paths: list) -> None:
            wrng = np.random.default_rng(seed + wid + 1)
            wpaths = [os.path.join(bdir, f"w{wid}-b{b:03d}.bin") for b in range(num_buckets)]
            wfiles = [open(p, "wb") for p in wpaths]
            try:
                for path in shard_paths:
                    with open(path, "rb") as fin:
                        while True:
                            raw = fin.read(chunk_recs * 32)
                            if not raw:
                                break
                            arr = np.frombuffer(raw, dtype=rec_dtype)
                            bids = wrng.integers(0, num_buckets, size=len(arr), dtype=np.int32)
                            # Single vectorized pass instead of num_buckets boolean scans.
                            order = np.argsort(bids, kind="quicksort")
                            sorted_arr = arr[order]
                            counts = np.bincount(bids, minlength=num_buckets)
                            pos = 0
                            for b in range(num_buckets):
                                cnt = int(counts[b])
                                if cnt:
                                    wfiles[b].write(memoryview(sorted_arr[pos:pos + cnt]))
                                    pos += cnt
                    os.remove(path)
            finally:
                for wf in wfiles:
                    wf.close()

        t_scatter = time.time()
        with ThreadPoolExecutor(max_workers=workers) as ex:
            futs = [ex.submit(scatter_worker, wid, sp) for wid, sp in enumerate(worker_shards)]
            for fut in futs:
                fut.result()
        print(f"Scatter pass complete in {time.time() - t_scatter:.1f}s")

        # Shuffle each bucket independently with 1-bucket prefetch overlap.
        def load_and_shuffle_bucket(b: int):
            brng = np.random.default_rng(seed + 10_000 + b)
            parts = []
            for wid in range(workers):
                bp = os.path.join(bdir, f"w{wid}-b{b:03d}.bin")
                if os.path.exists(bp):
                    arr = np.fromfile(bp, dtype=rec_dtype)
                    os.remove(bp)
                    if len(arr):
                        parts.append(arr)
            if not parts:
                return None
            merged = parts[0] if len(parts) == 1 else np.concatenate(parts)
            del parts
            brng.shuffle(merged)
            return merged

        t_merge = time.time()
        bucket_order = rng.permutation(num_buckets)
        written = 0
        with ThreadPoolExecutor(max_workers=2) as ex, open(merged_bin, "wb") as fout:
            pending = ex.submit(load_and_shuffle_bucket, int(bucket_order[0]))
            for idx in range(len(bucket_order)):
                next_fut = None
                if idx + 1 < len(bucket_order):
                    next_fut = ex.submit(load_and_shuffle_bucket, int(bucket_order[idx + 1]))
                arr = pending.result()
                if arr is not None:
                    fout.write(memoryview(arr))
                    written += len(arr)
                    del arr
                pending = next_fut
        print(f"Shuffle+merge pass complete in {time.time() - t_merge:.1f}s")
        if written != total_records:
            raise RuntimeError(f"Expected {total_records} records after bucket shuffle, wrote {written}")

actual_bytes = os.path.getsize(merged_bin)
if actual_bytes != expected_bytes:
    raise RuntimeError(f"Merged size mismatch: actual={actual_bytes} vs expected={expected_bytes}")

print(f"Shuffled {total_records:,} records ({actual_bytes:,} bytes) -> {merged_bin} in {time.time() - t0:.1f}s")
PY
rm -rf "$BULLET_DIR"

if [ "$CACHE_SHUFFLED_BIN" = "1" ]; then
  echo "[$(date -u +%FT%TZ)] Uploading shuffled dataset to ${SHUFFLED_BIN_URI} for fast resume..."
  gcloud storage cp "$MERGED_BIN" "$SHUFFLED_BIN_URI" --quiet || echo "[$(date -u +%FT%TZ)] WARNING: Failed to upload cached bullet-train.bin" >&2
fi
fi # end USED_SHUFFLED_CACHE != 1

echo "[$(date -u +%FT%TZ)] [5/6] Building and running bullet-trainer (superbatches=${SUPERBATCHES})..."
cd "${BASE_DIR}/bullet-trainer"
cargo build --release

GCS_CKPT_PREFIX="${WEIGHTS_PREFIX}/checkpoints"
SCYLLA_RESUME_FROM=""
SCYLLA_START_SB=1
if [ "${ENABLE_CKPT_RESUME:-1}" = "1" ]; then
  BEST_SB=0
  CKPT_LIST="$(gcloud storage ls "${GCS_CKPT_PREFIX}/" 2>/dev/null || true)"
  while IFS= read -r cdir; do
    if [[ "$cdir" =~ scylla-bullet-([0-9]+)/?$ ]]; then
      csb="${BASH_REMATCH[1]}"
      if [ "$csb" -gt "$BEST_SB" ] && [ "$csb" -lt "$SUPERBATCHES" ]; then
        if gcloud storage ls "${GCS_CKPT_PREFIX}/scylla-bullet-${csb}/quantised.bin" >/dev/null 2>&1; then
          BEST_SB="$csb"
        fi
      fi
    fi
  done <<< "$CKPT_LIST"
  if [ "$BEST_SB" -gt 0 ]; then
    echo "[$(date -u +%FT%TZ)] Found GCS checkpoint scylla-bullet-${BEST_SB}; downloading to resume from superbatch $((BEST_SB + 1))..."
    mkdir -p "${CKPT_DIR}/scylla-bullet-${BEST_SB}"
    if gcloud storage cp -r "${GCS_CKPT_PREFIX}/scylla-bullet-${BEST_SB}/*" "${CKPT_DIR}/scylla-bullet-${BEST_SB}/" --quiet; then
      SCYLLA_RESUME_FROM="${CKPT_DIR}/scylla-bullet-${BEST_SB}"
      SCYLLA_START_SB=$((BEST_SB + 1))
    else
      echo "[$(date -u +%FT%TZ)] WARNING: Failed to download checkpoint; starting from superbatch 1." >&2
    fi
  fi
fi

SYNC_CKPT_PID=""
if [ "${ENABLE_CKPT_RESUME:-1}" = "1" ]; then
  (
    set +e
    uploaded=""
    tick=0
    while true; do
      for cpath in "${CKPT_DIR}"/scylla-bullet-*; do
        [ -d "$cpath" ] || continue
        [ -f "${cpath}/quantised.bin" ] || continue
        cname="$(basename "$cpath")"
        case " $uploaded " in
          *" $cname "*) continue ;;
        esac
        # Wait briefly so bullet finishes writing all files in this checkpoint dir
        sleep 2
        echo "[$(date -u +%FT%TZ)] [ckpt-sync] Uploading ${cname} -> ${GCS_CKPT_PREFIX}/${cname}/"
        if gcloud storage cp -r "${cpath}" "${GCS_CKPT_PREFIX}/" --quiet; then
          uploaded="${uploaded} ${cname}"
        fi
      done
      tick=$((tick + 1))
      if [ $((tick % 3)) -eq 0 ]; then
        gcloud storage cp "$LOG_FILE" "${WEIGHTS_PREFIX}/train.log" --quiet || true
      fi
      sleep 20
    done
  ) &
  SYNC_CKPT_PID=$!
fi

SCYLLA_BULLET_DATA="$MERGED_BIN" \
SCYLLA_BULLET_OUT="$CKPT_DIR" \
SCYLLA_SUPERBATCHES="$SUPERBATCHES" \
SCYLLA_START_SB="$SCYLLA_START_SB" \
SCYLLA_RESUME_FROM="$SCYLLA_RESUME_FROM" \
SCYLLA_HIDDEN_SIZE="$SCYLLA_HIDDEN_SIZE" \
SCYLLA_OUTPUT_BUCKETS="$SCYLLA_OUTPUT_BUCKETS" \
SCYLLA_KING_BUCKETS="$SCYLLA_KING_BUCKETS" \
SCYLLA_WDL_START="$SCYLLA_WDL_START" \
SCYLLA_WDL_END="$SCYLLA_WDL_END" \
SCYLLA_BATCHES_PER_SB="$SCYLLA_BATCHES_PER_SB" \
SCYLLA_BATCH_SIZE="$SCYLLA_BATCH_SIZE" \
SCYLLA_INITIAL_LR="$SCYLLA_INITIAL_LR" \
SCYLLA_FINAL_LR="$SCYLLA_FINAL_LR" \
SCYLLA_SAVE_RATE="$SCYLLA_SAVE_RATE" \
SCYLLA_LOADER_THREADS="$SCYLLA_LOADER_THREADS" \
  ./target/release/scylla-bullet

if [ -n "$SYNC_CKPT_PID" ]; then
  kill "$SYNC_CKPT_PID" 2>/dev/null || true
  wait "$SYNC_CKPT_PID" 2>/dev/null || true
fi

echo "[$(date -u +%FT%TZ)] [6/6] Exporting final SCYLLANN weights and uploading to GCS..."
FINAL_RAW="${CKPT_DIR}/scylla-bullet-${SUPERBATCHES}/quantised.bin"
if [ ! -f "$FINAL_RAW" ]; then
  FINAL_RAW="$(python3 -c '
import glob, os, re, sys
ckpt_dir = sys.argv[1]
matches = []
for p in glob.glob(os.path.join(ckpt_dir, "scylla-bullet-*", "quantised.bin")):
    m = re.search(r"scylla-bullet-(\d+)[/\\]quantised\.bin$", p)
    if m:
        matches.append((int(m.group(1)), p))
if not matches:
    sys.exit(1)
matches.sort()
print(matches[-1][1])
' "$CKPT_DIR")"
fi

if [ -z "$FINAL_RAW" ] || [ ! -f "$FINAL_RAW" ]; then
  echo "ERROR: Could not locate quantised.bin under ${CKPT_DIR}" >&2
  ls -laR "$CKPT_DIR" || true
  exit 1
fi
echo "[$(date -u +%FT%TZ)] Using checkpoint: ${FINAL_RAW}"

EXPORT_FLAGS=(--version 3 --hidden-size "${SCYLLA_HIDDEN_SIZE}" --output-buckets "${SCYLLA_OUTPUT_BUCKETS}" --king-buckets "${SCYLLA_KING_BUCKETS}")
if [ "$SCYLLA_MIRROR_KING" = "1" ]; then
  EXPORT_FLAGS+=(--mirror-king)
fi
python3 "${BASE_DIR}/bullet-trainer/export_to_scylla.py" "$FINAL_RAW" "$OUT_NNUE" "${EXPORT_FLAGS[@]}"

OUT_SIZE="$(stat -c%s "$OUT_NNUE")"
if [ "$OUT_SIZE" != "$EXPECTED_NNUE_BYTES" ]; then
  echo "ERROR: Exported .nnue size mismatch: got ${OUT_SIZE}, expected ${EXPECTED_NNUE_BYTES}" >&2
  exit 1
fi

python3 - "$OUT_NNUE" <<'PY'
import sys
with open(sys.argv[1], "rb") as f:
    magic = f.read(8)
if magic != b"SCYLLANN":
    raise SystemExit(f"Invalid magic header: {magic!r}")
print("Verified SCYLLANN header OK.")
PY

META_FILE="${WORK}/metadata.json"
cat >"$META_FILE" <<EOF
{"run_id":"${RUN_ID}","positions":${TOTAL_POSITIONS},"raw_bytes":${RAW_TOTAL_BYTES},"superbatches":${SUPERBATCHES},"shuffle_seed":${SHUFFLE_SEED},"out_net":"${OUT_NET_NAME}","nnue_bytes":${OUT_SIZE},"checkpoint":"${FINAL_RAW}","completed_at":"$(date -u +%FT%TZ)"}
EOF

gcloud storage cp "$OUT_NNUE" "${WEIGHTS_PREFIX}/${OUT_NET_NAME}" --quiet
gcloud storage cp "$META_FILE" "${WEIGHTS_PREFIX}/metadata.json" --quiet
gcloud storage cp "$LOG_FILE" "${WEIGHTS_PREFIX}/train.log" --quiet

DONE_FILE="${WORK}/DONE"
cp "$META_FILE" "$DONE_FILE"
gcloud storage cp "$DONE_FILE" "${WEIGHTS_PREFIX}/DONE" --quiet

if [ "$CACHE_SHUFFLED_BIN" = "1" ]; then
  echo "[$(date -u +%FT%TZ)] Deleting cached shuffled dataset ${SHUFFLED_BIN_URI}..."
  gcloud storage rm "$SHUFFLED_BIN_URI" --quiet || true
fi

SUCCEEDED=1
echo "[$(date -u +%FT%TZ)] Training complete! Uploaded ${WEIGHTS_PREFIX}/${OUT_NET_NAME} and DONE marker."
