#!/usr/bin/env bash
set -euo pipefail

# Runs datagen shards sequentially on scylla-cpu-1 until TARGET_POSITIONS are
# safely uploaded and size-verified in GCS, then powers off the VM.
#
# Resumable: before each shard, queries GCS for already-uploaded shards under
# runs/<RUN_ID>/shards/, skips existing shard indices, and stops early once
# (total_bytes / 32) >= TARGET_POSITIONS.
#
# Usage:
#   ./run-datagen-batch.sh [RUN_ID] [TARGET_POSITIONS] [GAMES_PER_SHARD] [NODES] [AUTO_POWEROFF] [NNUE_PATH] [WORKER_ID]
#
# Optional env vars:
#   THREADS       (default: nproc)
#   HASH          (default: 2)
#   RANDOM_PLIES  (default: 8)
#   START_IDX     (default: 1)
#   MAX_SHARDS    (default: 500)
#   WORKER_ID     (default: 1)
#   SHARD_PREFIX  (default: w<WORKER_ID>-)
#   SCYLLA_BUCKET (default: gs://scylla-datagen-fleet-acumen-518509-c8)

RUN_ID="${1:-gen3-50m-$(date -u +%Y%m%d)}"
TARGET_POSITIONS="${2:-50000000}"
GAMES="${3:-100000}"
NODES="${4:-5000}"
AUTO_POWEROFF="${5:-1}"
NNUE_PATH="${6:-}"
WORKER_ID="${7:-${WORKER_ID:-1}}"

THREADS="${THREADS:-$(nproc)}"
HASH="${HASH:-2}"
RANDOM_PLIES="${RANDOM_PLIES:-8}"
SOFT_NODES="${SOFT_NODES:-0}"
START_IDX="${START_IDX:-1}"
MAX_SHARDS="${MAX_SHARDS:-500}"
SHARD_PREFIX="${SHARD_PREFIX:-w${WORKER_ID}-}"
BUCKET="${SCYLLA_BUCKET:-gs://scylla-datagen-fleet-acumen-518509-c8}"
SHARDS_PREFIX="${BUCKET}/runs/${RUN_ID}/shards"
LOGS_PREFIX="${BUCKET}/runs/${RUN_ID}/logs"
OUT_DIR="$HOME/scylla-runs/out/${RUN_ID}"
LOG_DIR="$HOME/scylla-runs/logs/${RUN_ID}"

mkdir -p "$OUT_DIR" "$LOG_DIR"

echo "[$(date -u +%FT%TZ)] =========================================="
echo "[$(date -u +%FT%TZ)] Scylla Resumable Datagen Batch"
echo "[$(date -u +%FT%TZ)]   RUN_ID:           ${RUN_ID}"
echo "[$(date -u +%FT%TZ)]   WORKER_ID:        ${WORKER_ID} (prefix=${SHARD_PREFIX}, start_idx=${START_IDX})"
echo "[$(date -u +%FT%TZ)]   TARGET_POSITIONS: ${TARGET_POSITIONS}"
echo "[$(date -u +%FT%TZ)]   GAMES_PER_SHARD:  ${GAMES} (nodes=${NODES}, threads=${THREADS}, hash=${HASH}MB)"
echo "[$(date -u +%FT%TZ)]   RANDOM_PLIES:     ${RANDOM_PLIES}"
echo "[$(date -u +%FT%TZ)]   NNUE_PATH:        ${NNUE_PATH:-HCE}"
echo "[$(date -u +%FT%TZ)]   GCS SHARDS:       ${SHARDS_PREFIX}"
echo "[$(date -u +%FT%TZ)]   AUTO_POWEROFF:    ${AUTO_POWEROFF}"
echo "[$(date -u +%FT%TZ)] =========================================="

if [ -n "$NNUE_PATH" ] && [ ! -f "$NNUE_PATH" ]; then
  echo "[$(date -u +%FT%TZ)] ERROR: NNUE_PATH specified but file not found: ${NNUE_PATH}" >&2
  exit 1
fi

NNUE_ARGS=()
if [ -n "$NNUE_PATH" ]; then
  NNUE_ARGS=(-nnue "$NNUE_PATH")
fi
SOFT_NODES_ARGS=()
if [ "$SOFT_NODES" -gt 0 ] 2>/dev/null; then
  SOFT_NODES_ARGS=(-soft-nodes "$SOFT_NODES")
fi

# Queries GCS for existing .bin shards. Prints "<total_bytes> <shard_count>" on stdout
# and writes one "<basename> <bytes>" line per shard into $1 (if provided).
query_gcs_shards() {
  local manifest="${1:-}"
  local listing
  listing="$(gcloud storage ls -l "${SHARDS_PREFIX}/*.bin" 2>/dev/null || true)"
  if [ -n "$manifest" ]; then
    : > "$manifest"
  fi

  local total_bytes=0
  local shard_count=0
  while IFS= read -r line; do
    # Match object lines: "<bytes>  <timestamp>  gs://.../shard-XXX.bin"
    if [[ "$line" =~ ^[[:space:]]*([0-9]+)[[:space:]]+[^[:space:]]+[[:space:]]+(gs://[^[:space:]]+\.bin)$ ]]; then
      local sz="${BASH_REMATCH[1]}"
      local uri="${BASH_REMATCH[2]}"
      local base="${uri##*/}"
      total_bytes=$((total_bytes + sz))
      shard_count=$((shard_count + 1))
      if [ -n "$manifest" ]; then
        printf '%s %s\n' "$base" "$sz" >> "$manifest"
      fi
    fi
  done <<< "$listing"

  printf '%s %s\n' "$total_bytes" "$shard_count"
}

get_remote_size() {
  local uri="$1"
  local listing
  listing="$(gcloud storage ls -l "$uri" 2>/dev/null || true)"
  while IFS= read -r line; do
    if [[ "$line" =~ ^[[:space:]]*([0-9]+)[[:space:]]+[^[:space:]]+[[:space:]]+(gs://[^[:space:]]+)$ ]]; then
      if [ "${BASH_REMATCH[2]}" = "$uri" ]; then
        printf '%s\n' "${BASH_REMATCH[1]}"
        return 0
      fi
    fi
  done <<< "$listing"
  return 1
}

upload_and_verify() {
  local local_file="$1"
  local remote_uri="$2"
  local local_size
  local_size="$(stat -c%s "$local_file")"

  if [ "$local_size" -le 0 ]; then
    echo "[$(date -u +%FT%TZ)] ERROR: Local shard is empty: ${local_file}" >&2
    return 1
  fi
  if [ $((local_size % 32)) -ne 0 ]; then
    echo "[$(date -u +%FT%TZ)] ERROR: Local shard size (${local_size}) is not divisible by 32: ${local_file}" >&2
    return 1
  fi

  local attempt
  for attempt in 1 2 3; do
    echo "[$(date -u +%FT%TZ)] Uploading ${local_file} (${local_size} B) -> ${remote_uri} (attempt ${attempt}/3)..."
    if gcloud storage cp "$local_file" "$remote_uri" --quiet; then
      local remote_size
      remote_size="$(get_remote_size "$remote_uri" || echo 0)"
      if [ "$remote_size" = "$local_size" ]; then
        echo "[$(date -u +%FT%TZ)] Verified upload: ${remote_uri} (${remote_size} B == ${local_size} B)"
        return 0
      fi
      echo "[$(date -u +%FT%TZ)] WARNING: Size mismatch after upload (remote=${remote_size}, local=${local_size})" >&2
    fi
    sleep 5
  done

  echo "[$(date -u +%FT%TZ)] ERROR: Failed to upload and verify ${remote_uri} after 3 attempts" >&2
  return 1
}

MANIFEST="$(mktemp)"
trap 'rm -f "$MANIFEST"' EXIT

read -r TOTAL_BYTES SHARD_COUNT < <(query_gcs_shards "$MANIFEST")
TOTAL_POSITIONS=$((TOTAL_BYTES / 32))
echo "[$(date -u +%FT%TZ)] Current GCS state: ${SHARD_COUNT} shards, ${TOTAL_BYTES} bytes (${TOTAL_POSITIONS} positions)"

if [ "$TOTAL_POSITIONS" -ge "$TARGET_POSITIONS" ]; then
  echo "[$(date -u +%FT%TZ)] Target already reached (${TOTAL_POSITIONS} >= ${TARGET_POSITIONS}). Skipping generation."
else
  for ((i=0; i<MAX_SHARDS; i++)); do
    idx=$((START_IDX + i))
    shard="$(printf '%sshard-%03d.bin' "$SHARD_PREFIX" "$idx")"
    remote_uri="${SHARDS_PREFIX}/${shard}"

    # Skip shard if already uploaded & valid in GCS
    existing_size="$(awk -v s="$shard" '$1==s {print $2; exit}' "$MANIFEST")"
    if [ -n "${existing_size:-}" ]; then
      if [ "$existing_size" -gt 0 ] && [ $((existing_size % 32)) -eq 0 ]; then
        echo "[$(date -u +%FT%TZ)] Skipping ${shard} (already in GCS: ${existing_size} B)"
        continue
      else
        echo "[$(date -u +%FT%TZ)] WARNING: Existing ${shard} has invalid size ${existing_size} B; regenerating." >&2
      fi
    fi

    # Double-check target before starting another shard
    read -r TOTAL_BYTES SHARD_COUNT < <(query_gcs_shards "$MANIFEST")
    TOTAL_POSITIONS=$((TOTAL_BYTES / 32))
    if [ "$TOTAL_POSITIONS" -ge "$TARGET_POSITIONS" ]; then
      echo "[$(date -u +%FT%TZ)] Target reached in GCS (${TOTAL_POSITIONS} >= ${TARGET_POSITIONS}). Stopping loop."
      break
    fi

    local_shard="${OUT_DIR}/${shard}"
    log="${LOG_DIR}/datagen-w${WORKER_ID}-$(printf '%03d' "$idx").log"
    echo "[$(date -u +%FT%TZ)] [w${WORKER_ID}] Generating ${shard} (${TOTAL_POSITIONS}/${TARGET_POSITIONS} combined positions so far)..."

    (cd "$HOME/Scylla" && ./bin/datagen \
      -threads "$THREADS" \
      -games "$GAMES" \
      -nodes "$NODES" \
      "${SOFT_NODES_ARGS[@]}" \
      -hash "$HASH" \
      -random-plies "$RANDOM_PLIES" \
      "${NNUE_ARGS[@]}" \
      -out "$local_shard") 2>&1 | tee "$log"

    # Upload log best-effort and upload+verify shard strictly
    gcloud storage cp "$log" "${LOGS_PREFIX}/$(basename "$log")" --quiet || true
    upload_and_verify "$local_shard" "$remote_uri"

    # Free boot disk space only after remote size verification passes
    rm -f "$local_shard"
    echo "[$(date -u +%FT%TZ)] Removed local ${local_shard} to keep 40GB boot disk clean."

    read -r TOTAL_BYTES SHARD_COUNT < <(query_gcs_shards "$MANIFEST")
    TOTAL_POSITIONS=$((TOTAL_BYTES / 32))
    echo "[$(date -u +%FT%TZ)] Progress: ${SHARD_COUNT} shards, ${TOTAL_BYTES} bytes (${TOTAL_POSITIONS}/${TARGET_POSITIONS} positions)"

    if [ "$TOTAL_POSITIONS" -ge "$TARGET_POSITIONS" ]; then
      echo "[$(date -u +%FT%TZ)] Target reached! (${TOTAL_POSITIONS} >= ${TARGET_POSITIONS})"
      break
    fi
  done
fi

read -r TOTAL_BYTES SHARD_COUNT < <(query_gcs_shards "$MANIFEST")
TOTAL_POSITIONS=$((TOTAL_BYTES / 32))

if [ "$TOTAL_POSITIONS" -ge "$TARGET_POSITIONS" ] && [ $((TOTAL_BYTES % 32)) -eq 0 ]; then
  DONE_FILE="$(mktemp)"
  cat >"$DONE_FILE" <<EOF
{"run_id":"${RUN_ID}","total_positions":${TOTAL_POSITIONS},"total_bytes":${TOTAL_BYTES},"shard_count":${SHARD_COUNT},"target_positions":${TARGET_POSITIONS},"completed_at":"$(date -u +%FT%TZ)"}
EOF
  gcloud storage cp "$DONE_FILE" "${BUCKET}/runs/${RUN_ID}/DATAGEN_DONE" --quiet
  rm -f "$DONE_FILE"
  echo "[$(date -u +%FT%TZ)] Wrote DATAGEN_DONE marker (${TOTAL_POSITIONS} positions across ${SHARD_COUNT} shards)."
else
  echo "[$(date -u +%FT%TZ)] WARNING: Batch loop ended below target (${TOTAL_POSITIONS}/${TARGET_POSITIONS}, total_bytes=${TOTAL_BYTES})." >&2
fi

if [ "$AUTO_POWEROFF" = "1" ]; then
  echo "[$(date -u +%FT%TZ)] AUTO_POWEROFF=1 -> syncing and powering off VM to save credits."
  sync
  sudo poweroff
fi
