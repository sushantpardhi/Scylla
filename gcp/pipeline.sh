#!/usr/bin/env bash
set -euo pipefail

# End-to-end automated Scylla cloud pipeline (zero paid controller VM):
#   Phase 0: Pre-flight checks (auth, GCS bucket, champion net, live T4 GPU quota)
#   Phase 1: 1..N CPU Spot VMs (scylla-cpu-1 persistent stopped + optional ephemeral
#            scylla-cpu-2..N across europe-west4-{a,b,c}) -> generate TARGET_POSITIONS ->
#            upload+verify each shard in GCS FIRST -> stop scylla-cpu-1 & delete 2..N
#   Phase 2: Ephemeral T4 GPU Spot VM (scylla-gpu-1, termination-action=DELETE) ->
#            download shards -> convert + shuffle in RAM -> train with Rust bullet ->
#            export SCYLLANN .nnue -> upload to GCS -> GUARANTEED delete VM + 50GB disk
#   Phase 3: Download new net locally -> verify 394,788 B & UCI smoke test ->
#            print (or optionally run via --run-sprt) fastchess SPRT vs champion
#
# Usage:
#   ./gcp/pipeline.sh [options]
#
# Options:
#   --run-id <id>             Run identifier in GCS (default: gen3-<target>-YYYYMMDD)
#   --cpu-workers <n|auto>    Parallel c4a-highcpu-16 Spot VMs, or 'auto' from live quota (default: auto)
#   --max-cpu-workers <n>     Optional cap when --cpu-workers auto (0 = unlimited, default: 0)
#   --target-positions <n>    Minimum positions in GCS, e.g. 50000000 or 50M (default: 50000000)
#   --positions <n>           Alias for --target-positions
#   --games-per-shard <n>     Games per shard (default: 100000)
#   --nodes <n>               Nodes per move for datagen (default: 5000)
#   --superbatches <n>        bullet training superbatches (default: 30)
#   --champion-net <path>     Champion .nnue for datagen & SPRT (default: ./nets/champion.nnue)
#   --out-net <path>          Local destination for new net (default: ./nets/scylla-gen3.nnue)
#   --run-sprt                Run local fastchess SPRT after staging when --test-mode local
#   --test-mode <gcp|local>   Where to run Phase 3 tests: gcp (ephemeral high-vCPU VM) or local (default: gcp)
#   --test-tc <tc>            Time control for remote SPRT/Gauntlet/Round Robin (default: 1+0.05)
#   --sprt-rounds <n>         Max paired rounds for SPRT gate (default: 200)
#   --gauntlet-rounds <n>     Paired rounds per opponent for Gauntlet/Round Robin (default: 50)
#   --force-all-tests         Run Gauntlet & Round Robin even if SPRT gate does not pass
#   --v1                      Use NNUE v1 architecture (256, 1 output bucket, 1 king bucket)
#   --v2                      Use NNUE v2 architecture (256, 8 output buckets, 1 king bucket)
#   --v3                      Use NNUE v3 architecture (512, 8 output buckets, 8 mirrored king buckets) [default]
#   --skip-gpu-quota-check    Skip live T4 GPU quota pre-flight check
#   --skip-datagen            Skip CPU datagen phase (use existing shards for --run-id)
#   --dry-run                 Run pre-flight checks & print execution plan without starting VMs
#   -h, --help                Show this help

PROJECT="fleet-acumen-518509-c8"
REGION="europe-west4"
CPU_ZONE="${SCYLLA_ZONE:-europe-west4-a}"
CPU_ZONES=("europe-west4-a" "europe-west4-b" "europe-west4-c")
BUCKET="${SCYLLA_BUCKET:-gs://scylla-datagen-fleet-acumen-518509-c8}"
SA="scylla-worker@${PROJECT}.iam.gserviceaccount.com"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

RUN_ID="${RUN_ID:-}"
CPU_WORKERS="${CPU_WORKERS:-auto}"
MAX_CPU_WORKERS="${MAX_CPU_WORKERS:-0}"
TARGET_POSITIONS="${TARGET_POSITIONS:-50000000}"
GAMES_PER_SHARD="${GAMES_PER_SHARD:-100000}"
NODES="${NODES:-5000}"
SUPERBATCHES="${SUPERBATCHES:-30}"
CHAMPION_NET="${CHAMPION_NET:-${REPO_ROOT}/nets/champion.nnue}"
OUT_NET="${OUT_NET:-${REPO_ROOT}/nets/scylla-gen3.nnue}"
MODE="${TRAIN_MODE:-gcp-gpu}" # gcp-gpu | kaggle
TEST_MODE="${TEST_MODE:-gcp}" # gcp | local
TEST_TC="${TEST_TC:-1+0.05}"
SPRT_ROUNDS="${SPRT_ROUNDS:-200}"
GAUNTLET_ROUNDS="${GAUNTLET_ROUNDS:-50}"
FORCE_ALL_TESTS="${FORCE_ALL_TESTS:-0}"

RUN_SPRT=0
SKIP_GPU_QUOTA=0
SKIP_DATAGEN=0
DRY_RUN=0
MAX_CPU_RESUMES="${MAX_CPU_RESUMES:-10}"
SOFT_NODES="${SOFT_NODES:-0}"
HASH="${HASH:-2}"
RANDOM_PLIES="${RANDOM_PLIES:-8}"
EXTRA_SHARDS_PREFIXES="${EXTRA_SHARDS_PREFIXES:-}"
SCYLLA_WDL_START="${SCYLLA_WDL_START:-0.25}"
SCYLLA_WDL_END="${SCYLLA_WDL_END:-${SCYLLA_WDL_START}}"
SCYLLA_BATCHES_PER_SB="${SCYLLA_BATCHES_PER_SB:-6104}"
SCYLLA_BATCH_SIZE="${SCYLLA_BATCH_SIZE:-16384}"
SCYLLA_INITIAL_LR="${SCYLLA_INITIAL_LR:-0.001}"
SCYLLA_FINAL_LR="${SCYLLA_FINAL_LR:-0.0001}"
SCYLLA_SAVE_RATE="${SCYLLA_SAVE_RATE:-5}"
RAM_SHUFFLE_MAX_BYTES="${RAM_SHUFFLE_MAX_BYTES:-4294967296}"
SHUFFLE_BUCKETS="${SHUFFLE_BUCKETS:-32}"
SCYLLA_GPU_DISK_SIZE="${SCYLLA_GPU_DISK_SIZE:-}"
SCYLLA_HIDDEN_SIZE="${SCYLLA_HIDDEN_SIZE:-512}"
SCYLLA_OUTPUT_BUCKETS="${SCYLLA_OUTPUT_BUCKETS:-8}"
SCYLLA_KING_BUCKETS="${SCYLLA_KING_BUCKETS:-8}"
SCYLLA_MIRROR_KING="${SCYLLA_MIRROR_KING:-1}"
EXPECTED_NNUE_BYTES=$(( 44 + (SCYLLA_KING_BUCKETS * 768 * SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_OUTPUT_BUCKETS * 2 * SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_OUTPUT_BUCKETS * 4) ))

usage() {
  sed -n '4,32p' "$0" | sed 's/^# \{0,1\}//'
}

parse_count() {
  local raw="${1//,/}"
  raw="${raw//_/}"
  if [[ "$raw" =~ ^([0-9]+)[Mm]$ ]]; then
    printf '%s\n' "$((BASH_REMATCH[1] * 1000000))"
  elif [[ "$raw" =~ ^([0-9]+)[Kk]$ ]]; then
    printf '%s\n' "$((BASH_REMATCH[1] * 1000))"
  elif [[ "$raw" =~ ^[0-9]+$ ]]; then
    printf '%s\n' "$raw"
  else
    echo "ERROR: Invalid numeric count: $1" >&2
    exit 2
  fi
}

format_pos_label() {
  local n="$1"
  if [ $((n % 1000000)) -eq 0 ]; then
    printf '%sm\n' "$((n / 1000000))"
  elif [ $((n % 1000)) -eq 0 ]; then
    printf '%sk\n' "$((n / 1000))"
  else
    printf '%s\n' "$n"
  fi
}

while [ $# -gt 0 ]; do
  case "$1" in
    --run-id) RUN_ID="$2"; shift 2 ;;
    --cpu-workers) CPU_WORKERS="$2"; shift 2 ;;
    --max-cpu-workers) MAX_CPU_WORKERS="$2"; shift 2 ;;
    --target-positions|--positions) TARGET_POSITIONS="$(parse_count "$2")"; shift 2 ;;
    --games-per-shard) GAMES_PER_SHARD="$(parse_count "$2")"; shift 2 ;;
    --nodes) NODES="$(parse_count "$2")"; shift 2 ;;
    --superbatches) SUPERBATCHES="$2"; shift 2 ;;
    --champion-net) CHAMPION_NET="$2"; shift 2 ;;
    --out-net) OUT_NET="$2"; shift 2 ;;
    --run-sprt) RUN_SPRT=1; shift ;;
    --test-mode) TEST_MODE="$2"; shift 2 ;;
    --test-tc) TEST_TC="$2"; shift 2 ;;
    --sprt-rounds) SPRT_ROUNDS="$2"; shift 2 ;;
    --gauntlet-rounds) GAUNTLET_ROUNDS="$2"; shift 2 ;;
    --force-all-tests) FORCE_ALL_TESTS=1; shift ;;
    --v1)
      SCYLLA_HIDDEN_SIZE=256
      SCYLLA_OUTPUT_BUCKETS=1
      SCYLLA_KING_BUCKETS=1
      SCYLLA_MIRROR_KING=0
      shift ;;
    --v2)
      SCYLLA_HIDDEN_SIZE=256
      SCYLLA_OUTPUT_BUCKETS=8
      SCYLLA_KING_BUCKETS=1
      SCYLLA_MIRROR_KING=0
      shift ;;
    --v3)
      SCYLLA_HIDDEN_SIZE=512
      SCYLLA_OUTPUT_BUCKETS=8
      SCYLLA_KING_BUCKETS=8
      SCYLLA_MIRROR_KING=1
      shift ;;
    --skip-gpu-quota-check) SKIP_GPU_QUOTA=1; shift ;;
    --skip-datagen) SKIP_DATAGEN=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "ERROR: Unknown option: $1" >&2; usage; exit 2 ;;
  esac
done

TARGET_POSITIONS="$(parse_count "$TARGET_POSITIONS")"
GAMES_PER_SHARD="$(parse_count "$GAMES_PER_SHARD")"
NODES="$(parse_count "$NODES")"
EXPECTED_NNUE_BYTES=$(( 44 + (SCYLLA_KING_BUCKETS * 768 * SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_OUTPUT_BUCKETS * 2 * SCYLLA_HIDDEN_SIZE * 2) + (SCYLLA_OUTPUT_BUCKETS * 4) ))

if [ "$CPU_WORKERS" != "auto" ]; then
  if ! [[ "$CPU_WORKERS" =~ ^[0-9]+$ ]] || [ "$CPU_WORKERS" -lt 1 ]; then
    echo "ERROR: --cpu-workers must be 'auto' or an integer >= 1 (got: ${CPU_WORKERS})" >&2
    exit 2
  fi
fi
if [ "$TEST_MODE" != "gcp" ] && [ "$TEST_MODE" != "local" ]; then
  echo "ERROR: --test-mode must be 'gcp' or 'local' (got: ${TEST_MODE})" >&2
  exit 2
fi
if [ "$TARGET_POSITIONS" -le 0 ]; then
  echo "ERROR: --target-positions must be > 0 (got: ${TARGET_POSITIONS})" >&2
  exit 2
fi

if [ -z "$RUN_ID" ]; then
  RUN_ID="gen3-$(format_pos_label "$TARGET_POSITIONS")-$(date -u +%Y%m%d)"
fi

OUT_NET_NAME="$(basename "$OUT_NET")"
SHARDS_PREFIX="${BUCKET}/runs/${RUN_ID}/shards"
WEIGHTS_PREFIX="${BUCKET}/weights/${RUN_ID}"
TESTS_PREFIX="${BUCKET}/runs/${RUN_ID}/tests"

CPU_CLEANUP_NEEDED=0
GPU_CLEANUP_NEEDED=0
TEST_CLEANUP_NEEDED=0
GPU_ZONE=""
TEST_ZONE=""
TMP_DIR="$(mktemp -d)"

get_instance_status() {
  local name="$1"
  local zone="$2"
  gcloud compute instances describe "$name" \
    --project="${PROJECT}" --zone="${zone}" \
    --format='value(status)' 2>/dev/null || echo "NOT_FOUND"
}

cleanup_cpu_workers() {
  echo ""
  echo "[$(date -u +%FT%TZ)] [CLEANUP] Stopping scylla-cpu-1 and deleting ephemeral CPU workers (2..${CPU_WORKERS})..."

  # 1. Stop scylla-cpu-1 (persistent VM — never delete)
  local cpu1_status
  cpu1_status="$(get_instance_status "scylla-cpu-1" "$CPU_ZONE")"
  if [ "$cpu1_status" = "RUNNING" ] || [ "$cpu1_status" = "STAGING" ]; then
    echo "  Stopping scylla-cpu-1 (${CPU_ZONE}, status=${cpu1_status})..."
    gcloud compute instances stop scylla-cpu-1 --project="${PROJECT}" --zone="${CPU_ZONE}" --quiet || true
  fi
  cpu1_status="$(get_instance_status "scylla-cpu-1" "$CPU_ZONE")"
  echo "  scylla-cpu-1 status: ${cpu1_status}"

  # 2. Delete all ephemeral worker VMs (scylla-cpu-2..N + any discovered scylla-cpu-<id>=2+)
  local inst_list
  inst_list="$(gcloud compute instances list --project="${PROJECT}" \
    --filter="name~'^scylla-cpu-([2-9]|[1-9][0-9]+)$'" \
    --format="csv[no-heading](name,zone.basename())" 2>/dev/null || true)"
  while IFS=, read -r wname wzone; do
    [ -n "${wname:-}" ] || continue
    echo "  Deleting ephemeral CPU worker ${wname} (${wzone})..."
    gcloud compute instances delete "$wname" --project="${PROJECT}" --zone="$wzone" --quiet || true
  done <<< "$inst_list"

  # 3. Confirm zero orphaned ephemeral CPU worker disks
  local orphan_disks
  orphan_disks="$(gcloud compute disks list --project="${PROJECT}" \
    --filter="name~'^scylla-cpu-([2-9]|[1-9][0-9]+)$'" \
    --format="csv[no-heading](name,zone.basename(),users)" 2>/dev/null || true)"
  if [ -n "$orphan_disks" ]; then
    while IFS=, read -r dname dzone dusers; do
      [ -n "${dname:-}" ] || continue
      if [ -z "${dusers:-}" ]; then
        echo "  Deleting orphaned ephemeral disk ${dname} (${dzone})..."
        gcloud compute disks delete "$dname" --project="${PROJECT}" --zone="$dzone" --quiet || true
      else
        echo "  WARNING: Ephemeral disk ${dname} (${dzone}) still attached to: ${dusers}" >&2
      fi
    done <<< "$orphan_disks"
  fi
  local remaining_disks
  remaining_disks="$(gcloud compute disks list --project="${PROJECT}" \
    --filter="name~'^scylla-cpu-([2-9]|[1-9][0-9]+)$'" \
    --format="value(name)" 2>/dev/null || true)"
  if [ -z "$remaining_disks" ]; then
    echo "  Confirmed: zero orphaned ephemeral CPU worker disks."
  else
    echo "  WARNING: Remaining ephemeral CPU disks: ${remaining_disks}" >&2
  fi
}

cleanup_all() {
  local rc=$?
  set +e
  if [ "$CPU_CLEANUP_NEEDED" = "1" ]; then
    cleanup_cpu_workers || true
    CPU_CLEANUP_NEEDED=0
  fi
  if [ "$GPU_CLEANUP_NEEDED" = "1" ]; then
    echo ""
    echo "[$(date -u +%FT%TZ)] [CLEANUP] Ensuring scylla-gpu-1 and its 50GB disk are deleted..."
    if [ -n "$GPU_ZONE" ]; then
      "${SCRIPT_DIR}/delete-gpu.sh" --force --zone "$GPU_ZONE" || true
    else
      "${SCRIPT_DIR}/delete-gpu.sh" --force || true
    fi
    GPU_CLEANUP_NEEDED=0
  fi
  if [ "$TEST_CLEANUP_NEEDED" = "1" ]; then
    echo ""
    echo "[$(date -u +%FT%TZ)] [CLEANUP] Ensuring scylla-test-1 is deleted..."
    if [ -n "$TEST_ZONE" ]; then
      gcloud compute instances delete scylla-test-1 --project="${PROJECT}" --zone="$TEST_ZONE" --quiet || true
    else
      local tzone
      tzone="$(gcloud compute instances list --project="${PROJECT}" --filter="name=scylla-test-1" --format="value(zone.basename())" 2>/dev/null | head -n1 || true)"
      if [ -n "$tzone" ]; then
        gcloud compute instances delete scylla-test-1 --project="${PROJECT}" --zone="$tzone" --quiet || true
      fi
    fi
    TEST_CLEANUP_NEEDED=0
  fi
  rm -rf "$TMP_DIR"
  exit "$rc"
}
trap cleanup_all EXIT INT TERM

query_gcs_positions() {
  local listing
  listing="$(gcloud storage ls -l "${SHARDS_PREFIX}/*.bin" 2>/dev/null || true)"
  local total_bytes=0
  local shard_count=0
  while IFS= read -r line; do
    if [[ "$line" =~ ^[[:space:]]*([0-9]+)[[:space:]]+[^[:space:]]+[[:space:]]+(gs://[^[:space:]]+\.bin)$ ]]; then
      total_bytes=$((total_bytes + BASH_REMATCH[1]))
      shard_count=$((shard_count + 1))
    fi
  done <<< "$listing"
  printf '%s %s %s\n' "$total_bytes" "$((total_bytes / 32))" "$shard_count"
}

wait_for_ssh() {
  local name="$1"
  local zone="$2"
  local max_tries="${3:-30}"
  local i
  for ((i=1; i<=max_tries; i++)); do
    if gcloud compute ssh "$name" --project="${PROJECT}" --zone="${zone}" --quiet \
      --command="echo ready" >/dev/null 2>&1; then
      return 0
    fi
    echo "  [$(date -u +%H:%M:%S)] Waiting for SSH on ${name} (${i}/${max_tries})..."
    sleep 10
  done
  echo "ERROR: Timed out waiting for SSH on ${name} (${zone})" >&2
  return 1
}

detect_max_cpu_workers() {
  echo "[Pre-flight] Querying live GCP CPU quotas in ${PROJECT} (${REGION})..."
  local proj_json reg_json
  if ! proj_json="$(gcloud compute project-info describe --project="${PROJECT}" --format=json)"; then
    echo "ERROR: Failed to query GCP project quotas for ${PROJECT}. Pass --cpu-workers <n> or fix gcloud auth." >&2
    exit 1
  fi
  if ! reg_json="$(gcloud compute regions describe "${REGION}" --project="${PROJECT}" --format=json)"; then
    echo "ERROR: Failed to query GCP region quotas for ${REGION}. Pass --cpu-workers <n> or fix gcloud auth." >&2
    exit 1
  fi

  local all_avail reg_avail c4a_avail pcpu_avail min_vcpus
  all_avail="$(printf '%s' "$proj_json" | jq -r '[.quotas[]? | select(.metric=="CPUS_ALL_REGIONS") | ((.limit // 0) - (.usage // 0))] | first // empty')"
  reg_avail="$(printf '%s' "$reg_json" | jq -r '[.quotas[]? | select(.metric=="CPUS") | ((.limit // 0) - (.usage // 0))] | first // empty')"
  c4a_avail="$(printf '%s' "$reg_json" | jq -r '[.quotas[]? | select(.metric=="C4A_CPUS") | ((.limit // 0) - (.usage // 0))] | first // empty')"
  pcpu_avail="$(printf '%s' "$reg_json" | jq -r '[.quotas[]? | select(.metric=="PREEMPTIBLE_CPUS") | ((.limit // 0) - (.usage // 0))] | first // empty')"

  all_avail="${all_avail:-9999}"
  reg_avail="${reg_avail:-9999}"
  c4a_avail="${c4a_avail:-9999}"
  pcpu_avail="${pcpu_avail:-9999}"

  echo "  Available vCPUs -> CPUS_ALL_REGIONS=${all_avail}, CPUS=${reg_avail}, C4A_CPUS=${c4a_avail}, PREEMPTIBLE_CPUS=${pcpu_avail}"
  min_vcpus="$(awk -v a="$all_avail" -v b="$reg_avail" -v c="$c4a_avail" -v d="$pcpu_avail" 'BEGIN{m=a; if(b<m)m=b; if(c<m)m=c; if(d<m)m=d; if(m<0)m=0; printf "%d", m}')"
  if [ "$min_vcpus" -ge 9999 ]; then
    echo "ERROR: Could not determine any CPU quota metric from GCP response. Pass --cpu-workers <n> explicitly." >&2
    exit 1
  fi
  local workers=$(( min_vcpus / 16 ))
  if [ "$workers" -lt 1 ]; then
    workers=1
  fi
  if [ "$MAX_CPU_WORKERS" -gt 0 ] && [ "$workers" -gt "$MAX_CPU_WORKERS" ]; then
    workers="$MAX_CPU_WORKERS"
  fi
  CPU_WORKERS="$workers"
  echo "  Auto-selected CPU_WORKERS=${CPU_WORKERS} (floor(${min_vcpus} / 16), cap=${MAX_CPU_WORKERS})"
}

check_gpu_quota() {
  echo "[Pre-flight] Checking live GPU quotas in ${PROJECT} (${REGION})..."
  local proj_json reg_json
  proj_json="$(gcloud compute project-info describe --project="${PROJECT}" --format=json)"
  reg_json="$(gcloud compute regions describe "${REGION}" --project="${PROJECT}" --format=json)"

  local all_limit all_usage t4_limit t4_usage pt4_limit pt4_usage
  all_limit="$(printf '%s' "$proj_json" | jq -r '.quotas[] | select(.metric=="GPUS_ALL_REGIONS") | .limit // 0')"
  all_usage="$(printf '%s' "$proj_json" | jq -r '.quotas[] | select(.metric=="GPUS_ALL_REGIONS") | .usage // 0')"
  t4_limit="$(printf '%s' "$reg_json" | jq -r '.quotas[] | select(.metric=="NVIDIA_T4_GPUS") | .limit // 0')"
  t4_usage="$(printf '%s' "$reg_json" | jq -r '.quotas[] | select(.metric=="NVIDIA_T4_GPUS") | .usage // 0')"
  pt4_limit="$(printf '%s' "$reg_json" | jq -r '.quotas[] | select(.metric=="PREEMPTIBLE_NVIDIA_T4_GPUS") | .limit // 0')"
  pt4_usage="$(printf '%s' "$reg_json" | jq -r '.quotas[] | select(.metric=="PREEMPTIBLE_NVIDIA_T4_GPUS") | .usage // 0')"

  echo "  GPUS_ALL_REGIONS:           limit=${all_limit} used=${all_usage}"
  echo "  NVIDIA_T4_GPUS:             limit=${t4_limit} used=${t4_usage}"
  echo "  PREEMPTIBLE_NVIDIA_T4_GPUS: limit=${pt4_limit} used=${pt4_usage}"

  local avail_all avail_pt4
  avail_all="$(awk -v l="$all_limit" -v u="$all_usage" 'BEGIN{print (l - u >= 1) ? 1 : 0}')"
  avail_pt4="$(awk -v l="$pt4_limit" -v u="$pt4_usage" 'BEGIN{print (l - u >= 1) ? 1 : 0}')"
  if [ "$avail_all" != "1" ] || [ "$avail_pt4" != "1" ]; then
    echo "ERROR: Insufficient available T4 Spot GPU quota. Request quota >= 1 or pass --skip-gpu-quota-check." >&2
    exit 1
  fi
}

if [ "$CPU_WORKERS" = "auto" ]; then
  if [ "$SKIP_DATAGEN" = "1" ]; then
    CPU_WORKERS=1
  else
    detect_max_cpu_workers
  fi
fi

echo "============================================================"
echo "Scylla Automated Pipeline (mode=${MODE}, test-mode=${TEST_MODE})"
echo "  Project:          ${PROJECT} | Region: ${REGION}"
echo "  Run ID:           ${RUN_ID}"
echo "  CPU Workers:      ${CPU_WORKERS}x c4a-highcpu-16 Spot (zones: ${CPU_ZONES[*]})"
echo "  Target Positions: ${TARGET_POSITIONS} (>= $((TARGET_POSITIONS * 32)) bytes)"
echo "  Datagen Batch:    ${GAMES_PER_SHARD} games/shard @ ${NODES} nodes/move, threads=\$(nproc)"
echo "  GPU Training:     bullet (Rust+CUDA), ${SUPERBATCHES} superbatches"
echo "  Test Suite:       ${TEST_MODE} (SPRT gate -> Gauntlet + Round Robin, tc=${TEST_TC})"
echo "  Champion Net:     ${CHAMPION_NET}"
echo "  Output Net:       ${OUT_NET}"
echo "  Run SPRT Gate:    ${RUN_SPRT}"
echo "============================================================"

# ------------------------------------------------------------------
# Phase 0: Pre-flight Checks
# ------------------------------------------------------------------
for tool in gcloud jq python3 tar; do
  command -v "$tool" >/dev/null 2>&1 || { echo "ERROR: Missing required tool: $tool" >&2; exit 1; }
done

echo "[Pre-flight] Verifying GCS bucket access..."
gcloud storage ls "${BUCKET}/" >/dev/null

if [ "$SKIP_DATAGEN" != "1" ]; then
  if [ ! -f "$CHAMPION_NET" ]; then
    echo "ERROR: Champion net not found: ${CHAMPION_NET}" >&2
    exit 1
  fi
  CHAMP_SIZE="$(wc -c < "$CHAMPION_NET" | tr -d ' ')"
if [ "$CHAMP_SIZE" != "394788" ] && [ "$CHAMP_SIZE" != "401996" ] && [ "$CHAMP_SIZE" != "401988" ] && [ "$CHAMP_SIZE" != "6308940" ]; then
    echo "ERROR: Champion net size mismatch: got ${CHAMP_SIZE}" >&2
    exit 1
  fi
  echo "[Pre-flight] Champion net OK (${CHAMP_SIZE} bytes)."
fi

if [ "$MODE" = "gcp-gpu" ] && [ "$SKIP_GPU_QUOTA" != "1" ]; then
  check_gpu_quota
fi

read -r CUR_BYTES CUR_POS CUR_SHARDS < <(query_gcs_positions)
echo "[Pre-flight] Existing GCS data for ${RUN_ID}: ${CUR_SHARDS} shards, ${CUR_BYTES} bytes (${CUR_POS} positions)."

if [ "$DRY_RUN" = "1" ]; then
  echo ""
  echo "[DRY RUN] Execution plan:"
  if [ "$SKIP_DATAGEN" = "1" ]; then
    echo "  Phase 1: Skipped (--skip-datagen)"
  else
    echo "  Phase 1: ${CPU_WORKERS} parallel CPU worker(s):"
    echo "    - w1: scylla-cpu-1 (${CPU_ZONE}, persistent STOP) -> ${SHARDS_PREFIX}/w1-shard-XXX.bin"
    for ((w=2; w<=CPU_WORKERS; w++)); do
      z="${CPU_ZONES[$(((w - 1) % ${#CPU_ZONES[@]}))]}"
      echo "    - w${w}: scylla-cpu-${w} (primary=${z}, fallback=${CPU_ZONES[*]}, ephemeral DELETE) -> ${SHARDS_PREFIX}/w${w}-shard-XXX.bin"
    done
    echo "    - Stop condition: combined GCS positions >= ${TARGET_POSITIONS} (${GAMES_PER_SHARD} games/shard, -nodes ${NODES}, -threads \$(nproc))"
  fi
  echo "  Phase 2: Ephemeral scylla-gpu-1 (T4 Spot, DELETE) -> bullet (${SUPERBATCHES} superbatches) -> ${WEIGHTS_PREFIX}/${OUT_NET_NAME}"
  if [ "$TEST_MODE" = "gcp" ]; then
    echo "  Phase 3: Ephemeral scylla-test-1 (c4a-highcpu 72->64->48->32->16 Spot, DELETE) -> SPRT gate -> Gauntlet + Round Robin -> ${TESTS_PREFIX}/"
  else
    echo "  Phase 3: Download -> verify ${EXPECTED_NNUE_BYTES} B & SCYLLANN -> local UCI smoke test / SPRT"
  fi
  echo "[DRY RUN] Pre-flight checks passed. No VMs created or started."
  exit 0
fi

# ------------------------------------------------------------------
# Phase 1: Parallel CPU Datagen (copy-first -> verify -> stop/delete)
# ------------------------------------------------------------------
create_ephemeral_cpu_worker() {
  local worker_id="$1"
  local vm_name="scylla-cpu-${worker_id}"
  local start_idx=$(( (worker_id - 1) % ${#CPU_ZONES[@]} ))
  local ordered_zones=()
  local i
  for ((i=0; i<${#CPU_ZONES[@]}; i++)); do
    ordered_zones+=("${CPU_ZONES[$(((start_idx + i) % ${#CPU_ZONES[@]}))]}")
  done

  local zone err_log last_err
  for zone in "${ordered_zones[@]}"; do
    echo "  [w${worker_id}] Creating ephemeral ${vm_name} in ${zone} (c4a-highcpu-16, SPOT, DELETE, auto-delete disk)..."
    err_log="$(mktemp)"
    if gcloud compute instances create "${vm_name}" \
      --project="${PROJECT}" \
      --zone="${zone}" \
      --machine-type="c4a-highcpu-16" \
      --provisioning-model="SPOT" \
      --instance-termination-action="DELETE" \
      --max-run-duration="10h" \
      --image-family="ubuntu-2404-lts-arm64" \
      --image-project="ubuntu-os-cloud" \
      --boot-disk-size="40GB" \
      --boot-disk-type="hyperdisk-balanced" \
      --boot-disk-auto-delete \
      --service-account="${SA}" \
      --scopes="https://www.googleapis.com/auth/devstorage.read_write,https://www.googleapis.com/auth/logging.write" \
      --metadata="enable-oslogin=TRUE" \
      --metadata-from-file="shutdown-script=${SCRIPT_DIR}/shutdown-script.sh" \
      --tags="scylla-worker" 2>"$err_log"; then
      rm -f "$err_log"
      printf '%s\n' "$zone" > "${TMP_DIR}/worker-${worker_id}.zone"
      return 0
    fi

    last_err="$(cat "$err_log")"
    rm -f "$err_log"
    echo "  [w${worker_id}] WARNING: Failed in ${zone}: ${last_err}" >&2
    if [[ "$last_err" =~ (ZONE_RESOURCE_POOL_EXHAUSTED|stockout|does\ not\ have\ enough\ resources|unavailable|unsupported) ]]; then
      echo "  [w${worker_id}] Trying next fallback zone..."
      continue
    fi
    echo "  [w${worker_id}] ERROR: Non-capacity failure creating ${vm_name}; aborting." >&2
    return 1
  done

  echo "  [w${worker_id}] ERROR: Could not allocate ${vm_name} in any zone: ${ordered_zones[*]}" >&2
  return 1
}

ensure_and_launch_worker() {
  local worker_id="$1"
  local src_tar="$2"
  local vm_name="scylla-cpu-${worker_id}"
  local zone=""
  local need_bootstrap=0

  if [ "$worker_id" -eq 1 ]; then
    zone="$CPU_ZONE"
    printf '%s\n' "$zone" > "${TMP_DIR}/worker-1.zone"
    local status
    status="$(get_instance_status "$vm_name" "$zone")"
    if [ "$status" = "NOT_FOUND" ]; then
      echo "  [w1] scylla-cpu-1 does not exist; creating via create-cpu.sh..."
      "${SCRIPT_DIR}/create-cpu.sh"
      wait_for_ssh "$vm_name" "$zone" 36
      need_bootstrap=1
    elif [ "$status" != "RUNNING" ]; then
      echo "  [w1] Starting existing scylla-cpu-1 (status=${status})..."
      gcloud compute instances start "$vm_name" --project="${PROJECT}" --zone="$zone" --quiet
      wait_for_ssh "$vm_name" "$zone" 30
    else
      echo "  [w1] scylla-cpu-1 is already RUNNING."
      wait_for_ssh "$vm_name" "$zone" 15
    fi
  else
    # Ephemeral worker 2..N: reuse if already RUNNING, delete if TERMINATED, else create fresh
    local existing_zone existing_status=""
    existing_zone="$(gcloud compute instances list --project="${PROJECT}" \
      --filter="name=${vm_name}" --format="value(zone.basename())" 2>/dev/null | head -n1 || true)"
    if [ -n "$existing_zone" ]; then
      existing_status="$(get_instance_status "$vm_name" "$existing_zone")"
      if [ "$existing_status" = "RUNNING" ]; then
        zone="$existing_zone"
        printf '%s\n' "$zone" > "${TMP_DIR}/worker-${worker_id}.zone"
        echo "  [w${worker_id}] ${vm_name} is already RUNNING in ${zone}."
        wait_for_ssh "$vm_name" "$zone" 15
      else
        echo "  [w${worker_id}] Removing stale ${vm_name} (zone=${existing_zone}, status=${existing_status})..."
        gcloud compute instances delete "$vm_name" --project="${PROJECT}" --zone="$existing_zone" --quiet || true
        existing_zone=""
      fi
    fi

    if [ -z "$existing_zone" ]; then
      create_ephemeral_cpu_worker "$worker_id"
      zone="$(cat "${TMP_DIR}/worker-${worker_id}.zone")"
      wait_for_ssh "$vm_name" "$zone" 36
      need_bootstrap=1
    fi
  fi

  if [ "$need_bootstrap" != "1" ]; then
    if ! gcloud compute ssh "$vm_name" --project="${PROJECT}" --zone="$zone" --quiet \
      --command="([ -x /usr/local/go/bin/go ] || command -v go >/dev/null 2>&1) && command -v tmux >/dev/null 2>&1" >/dev/null 2>&1; then
      echo "  [w${worker_id}] ${vm_name} missing go or tmux; running setup-cpu-remote.sh..."
      need_bootstrap=1
    fi
  fi

  if [ "$need_bootstrap" = "1" ]; then
    echo "  [w${worker_id}] Bootstrapping ${vm_name} (${zone})..."
    gcloud compute scp "${SCRIPT_DIR}/setup-cpu-remote.sh" "${vm_name}:~/setup-cpu-remote.sh" \
      --project="${PROJECT}" --zone="$zone" --quiet
    if [ "$worker_id" -eq 1 ]; then
      gcloud compute ssh "$vm_name" --project="${PROJECT}" --zone="$zone" --quiet \
        --command="chmod +x ~/setup-cpu-remote.sh && ~/setup-cpu-remote.sh"
    else
      gcloud compute ssh "$vm_name" --project="${PROJECT}" --zone="$zone" --quiet \
        --command="chmod +x ~/setup-cpu-remote.sh && ~/setup-cpu-remote.sh --datagen-only"
    fi
  fi

  echo "  [w${worker_id}] Uploading Scylla Go source & building ./bin/datagen on ${vm_name}..."
  gcloud compute scp "$src_tar" "${vm_name}:~/scylla-src.tar.gz" \
    --project="${PROJECT}" --zone="$zone" --quiet
  gcloud compute ssh "$vm_name" --project="${PROJECT}" --zone="$zone" --quiet \
    --command="mkdir -p \$HOME/Scylla/bin \$HOME/scylla-runs && rm -rf \$HOME/Scylla/cmd \$HOME/Scylla/internal && tar -xzf \$HOME/scylla-src.tar.gz -C \$HOME/Scylla && rm -f \$HOME/scylla-src.tar.gz && export PATH=\$PATH:/usr/local/go/bin && cd \$HOME/Scylla && go build -o bin/datagen ./cmd/datagen && ls -la bin/datagen"

  echo "  [w${worker_id}] Uploading champion net & starting datagen batch (prefix=w${worker_id}-)..."
  gcloud compute scp "$CHAMPION_NET" "${vm_name}:~/scylla-runs/champion.nnue" \
    --project="${PROJECT}" --zone="$zone" --quiet
  gcloud compute scp "${SCRIPT_DIR}/run-datagen-batch.sh" "${vm_name}:~/scylla-runs/run-datagen-batch.sh" \
    --project="${PROJECT}" --zone="$zone" --quiet
  gcloud compute ssh "$vm_name" --project="${PROJECT}" --zone="$zone" --quiet \
    --command="chmod +x \$HOME/scylla-runs/run-datagen-batch.sh && tmux kill-session -t batch 2>/dev/null || true; tmux new-session -d -s batch 'SOFT_NODES=${SOFT_NODES} HASH=${HASH} RANDOM_PLIES=${RANDOM_PLIES} \$HOME/scylla-runs/run-datagen-batch.sh ${RUN_ID} ${TARGET_POSITIONS} ${GAMES_PER_SHARD} ${NODES} 1 \$HOME/scylla-runs/champion.nnue ${worker_id}'"
}

if [ "$SKIP_DATAGEN" = "1" ]; then
  echo "[Phase 1] Skipping CPU datagen (--skip-datagen)."
elif [ "$CUR_POS" -ge "$TARGET_POSITIONS" ] && [ $((CUR_BYTES % 32)) -eq 0 ]; then
  echo "[Phase 1] GCS already has ${CUR_POS} >= ${TARGET_POSITIONS} positions. Skipping CPU datagen."
else
  CPU_CLEANUP_NEEDED=1
  echo "[Phase 1] Starting CPU datagen across ${CPU_WORKERS} worker(s)..."

  SRC_TAR="${TMP_DIR}/scylla-src.tar.gz"
  (cd "$REPO_ROOT" && tar -czf "$SRC_TAR" go.mod cmd internal)

  # Launch all workers in parallel
  launch_pids=()
  for ((w=1; w<=CPU_WORKERS; w++)); do
    (ensure_and_launch_worker "$w" "$SRC_TAR") &
    launch_pids+=($!)
  done
  launch_failed=0
  for pid in "${launch_pids[@]}"; do
    if ! wait "$pid"; then
      launch_failed=1
    fi
  done
  if [ "$launch_failed" = "1" ]; then
    echo "ERROR: One or more CPU workers failed to launch." >&2
    exit 1
  fi

  format_duration() {
    local secs="$1"
    if [ "$secs" -lt 60 ]; then
      printf '%ds\n' "$secs"
    elif [ "$secs" -lt 3600 ]; then
      printf '%dm%02ds\n' "$((secs / 60))" "$((secs % 60))"
    else
      printf '%dh%02dm\n' "$((secs / 3600))" "$(((secs % 3600) / 60))"
    fi
  }

  echo "  Monitoring ${CPU_WORKERS} worker(s) until combined GCS positions >= ${TARGET_POSITIONS}..."
  read -r _ INIT_POS _ < <(query_gcs_positions)
  PHASE1_START_TS="$(date +%s)"
  resumes_used=0
  while true; do
    read -r CUR_BYTES CUR_POS CUR_SHARDS < <(query_gcs_positions)
    NOW_TS="$(date +%s)"
    ELAPSED=$((NOW_TS - PHASE1_START_TS))
    PCT="$(awk -v c="$CUR_POS" -v t="$TARGET_POSITIONS" 'BEGIN{printf "%.1f", (c*100.0)/t}')"
    NEW_POS=$((CUR_POS - INIT_POS))
    RATE_STR="warming up"
    ETA_STR="--"
    if [ "$ELAPSED" -ge 10 ] && [ "$NEW_POS" -gt 0 ]; then
      POS_SEC=$((NEW_POS / ELAPSED))
      if [ "$POS_SEC" -gt 0 ]; then
        RATE_STR="${POS_SEC} pos/s"
        REM_POS=$((TARGET_POSITIONS - CUR_POS))
        if [ "$REM_POS" -gt 0 ]; then
          ETA_STR="$(format_duration "$((REM_POS / POS_SEC))")"
        else
          ETA_STR="0s"
        fi
      fi
    fi

    status_summary=""
    worker_details=""
    down_workers=()

    for ((w=1; w<=CPU_WORKERS; w++)); do
      wname="scylla-cpu-${w}"
      wzone="$(cat "${TMP_DIR}/worker-${w}.zone" 2>/dev/null || echo "$CPU_ZONE")"
      wstatus="$(get_instance_status "$wname" "$wzone")"
      status_summary="${status_summary} w${w}(${wzone})=${wstatus}"
      if [ "$wstatus" = "TERMINATED" ] || [ "$wstatus" = "NOT_FOUND" ]; then
        down_workers+=("$w")
      elif [ "$wstatus" = "RUNNING" ]; then
        wprog="$(gcloud compute ssh "$wname" --project="${PROJECT}" --zone="$wzone" --quiet \
          --ssh-flag="-o ConnectTimeout=5" \
          --command="f=\$(ls -t \$HOME/scylla-runs/logs/${RUN_ID}/datagen-w${w}-*.log 2>/dev/null | head -n1); [ -n \"\$f\" ] && printf '%s: %s' \"\$(basename \"\$f\")\" \"\$(tail -n1 \"\$f\" | tr -d '\r')\"" 2>/dev/null || true)"
        if [ -n "$wprog" ]; then
          worker_details="${worker_details}"$'\n'"    w${w}: ${wprog}"
        fi
      fi
    done

    echo "  [$(date -u +%H:%M:%S)] Phase 1 | GCS=${CUR_SHARDS} shards, ${CUR_POS}/${TARGET_POSITIONS} pos (${PCT}%) | rate=${RATE_STR} | ETA=${ETA_STR} |${status_summary}${worker_details}"

    if [ "$CUR_POS" -ge "$TARGET_POSITIONS" ] && [ $((CUR_BYTES % 32)) -eq 0 ]; then
      echo "  Target reached in GCS: ${CUR_POS} >= ${TARGET_POSITIONS} positions."
      break
    fi

    if [ "${#down_workers[@]}" -gt 0 ]; then
      if [ "$resumes_used" -ge "$MAX_CPU_RESUMES" ]; then
        if [ "${#down_workers[@]}" -eq "$CPU_WORKERS" ]; then
          echo "ERROR: All CPU workers exited and MAX_CPU_RESUMES (${MAX_CPU_RESUMES}) reached below target (${CUR_POS}/${TARGET_POSITIONS})." >&2
          exit 1
        fi
      else
        for w in "${down_workers[@]}"; do
          if [ "$resumes_used" -ge "$MAX_CPU_RESUMES" ]; then
            break
          fi
          resumes_used=$((resumes_used + 1))
          echo "  [Resume ${resumes_used}/${MAX_CPU_RESUMES}] Recovering scylla-cpu-${w}..."
          ensure_and_launch_worker "$w" "$SRC_TAR"
        done
      fi
    fi

    sleep 2
  done

  cleanup_cpu_workers
  CPU_CLEANUP_NEEDED=0
  echo "[Phase 1] All CPU workers cleaned up (scylla-cpu-1 stopped, scylla-cpu-2..${CPU_WORKERS} deleted)."
fi

# Verify dataset integrity in GCS before spending GPU time
read -r CUR_BYTES CUR_POS CUR_SHARDS < <(query_gcs_positions)
if [ "$CUR_POS" -lt "$TARGET_POSITIONS" ] || [ $((CUR_BYTES % 32)) -ne 0 ]; then
  echo "ERROR: GCS dataset check failed: ${CUR_SHARDS} shards, ${CUR_BYTES} bytes (${CUR_POS}/${TARGET_POSITIONS} pos)" >&2
  exit 1
fi
echo "[Phase 1 DONE] Verified ${CUR_POS} positions (${CUR_BYTES} bytes across ${CUR_SHARDS} shards) in ${SHARDS_PREFIX}/"

# ------------------------------------------------------------------
# Phase 2: Ephemeral T4 GPU Training (auto-deleted on exit/failure)
# ------------------------------------------------------------------
if [ "$MODE" = "kaggle" ]; then
  echo "[Phase 2] TRAIN_MODE=kaggle: download ${SHARDS_PREFIX}/ to Kaggle T4x2 and train."
  exit 0
fi

echo "[Phase 2] Launching ephemeral T4 GPU VM (scylla-gpu-1, termination-action=DELETE)..."
ZONE_FILE="${TMP_DIR}/gpu-zone.txt"
GPU_CLEANUP_NEEDED=1
if [ -n "$SCYLLA_GPU_DISK_SIZE" ]; then
  echo "  Using SCYLLA_GPU_DISK_SIZE=${SCYLLA_GPU_DISK_SIZE}"
  SCYLLA_GPU_DISK_SIZE="$SCYLLA_GPU_DISK_SIZE" SCYLLA_GPU_ZONE_FILE="$ZONE_FILE" "${SCRIPT_DIR}/create-gpu.sh"
else
  SCYLLA_GPU_ZONE_FILE="$ZONE_FILE" "${SCRIPT_DIR}/create-gpu.sh"
fi
if [ -f "$ZONE_FILE" ]; then
  GPU_ZONE="$(cat "$ZONE_FILE")"
fi
if [ -z "$GPU_ZONE" ]; then
  GPU_ZONE="$(gcloud compute instances list --project="${PROJECT}" \
    --filter="name=scylla-gpu-1" --format="value(zone.basename())" | head -n1)"
fi
echo "  scylla-gpu-1 created in zone: ${GPU_ZONE}"

wait_for_ssh "scylla-gpu-1" "$GPU_ZONE" 36

echo "  Packaging & uploading bullet trainer bundle to scylla-gpu-1..."
TRAIN_TAR="${TMP_DIR}/scylla-train.tar.gz"
(cd "$SCRIPT_DIR" && tar --exclude='bullet-trainer/target' -czf "$TRAIN_TAR" \
  convert-to-bullet.py run-gpu-train-remote.sh bullet-trainer)
gcloud compute scp "$TRAIN_TAR" scylla-gpu-1:~/scylla-train.tar.gz \
  --project="${PROJECT}" --zone="${GPU_ZONE}" --quiet
gcloud compute ssh scylla-gpu-1 --project="${PROJECT}" --zone="${GPU_ZONE}" --quiet \
  --command="mkdir -p \$HOME/scylla-train && tar -xzf \$HOME/scylla-train.tar.gz -C \$HOME/scylla-train && rm -f \$HOME/scylla-train.tar.gz && chmod +x \$HOME/scylla-train/run-gpu-train-remote.sh \$HOME/scylla-train/convert-to-bullet.py \$HOME/scylla-train/bullet-trainer/export_to_scylla.py && tmux kill-session -t train 2>/dev/null || true; tmux new-session -d -s train 'SCYLLA_HIDDEN_SIZE=${SCYLLA_HIDDEN_SIZE} SCYLLA_OUTPUT_BUCKETS=${SCYLLA_OUTPUT_BUCKETS} SCYLLA_KING_BUCKETS=${SCYLLA_KING_BUCKETS} SCYLLA_MIRROR_KING=${SCYLLA_MIRROR_KING} EXTRA_SHARDS_PREFIXES=\"${EXTRA_SHARDS_PREFIXES}\" SCYLLA_WDL_START=${SCYLLA_WDL_START} SCYLLA_WDL_END=${SCYLLA_WDL_END} SCYLLA_BATCHES_PER_SB=${SCYLLA_BATCHES_PER_SB} SCYLLA_BATCH_SIZE=${SCYLLA_BATCH_SIZE} SCYLLA_INITIAL_LR=${SCYLLA_INITIAL_LR} SCYLLA_FINAL_LR=${SCYLLA_FINAL_LR} SCYLLA_SAVE_RATE=${SCYLLA_SAVE_RATE} RAM_SHUFFLE_MAX_BYTES=${RAM_SHUFFLE_MAX_BYTES} SHUFFLE_BUCKETS=${SHUFFLE_BUCKETS} \$HOME/scylla-train/run-gpu-train-remote.sh ${RUN_ID} ${OUT_NET_NAME} ${SUPERBATCHES} 1'"

echo "  Monitoring GPU training job (DONE marker: ${WEIGHTS_PREFIX}/DONE)..."
PHASE2_START_TS="$(date +%s)"
TRAIN_OK=0
while true; do
  if gcloud storage ls "${WEIGHTS_PREFIX}/DONE" >/dev/null 2>&1; then
    echo "  [$(date -u +%H:%M:%S)] DONE marker detected in GCS!"
    TRAIN_OK=1
    break
  fi
  if gcloud storage ls "${WEIGHTS_PREFIX}/FAILED" >/dev/null 2>&1; then
    echo "  [$(date -u +%H:%M:%S)] FAILED marker detected in GCS!" >&2
    gcloud storage cat "${WEIGHTS_PREFIX}/train.log" 2>/dev/null | tail -n 60 || true
    break
  fi
  GPU_STATUS="$(get_instance_status "scylla-gpu-1" "$GPU_ZONE")"
  GPU_ELAPSED="$(( $(date +%s) - PHASE2_START_TS ))"
  GPU_LINE=""
  if [ "$GPU_STATUS" = "RUNNING" ]; then
    GPU_LINE="$(gcloud compute ssh scylla-gpu-1 --project="${PROJECT}" --zone="$GPU_ZONE" --quiet \
      --ssh-flag="-o ConnectTimeout=5" \
      --command="tail -n1 \$HOME/scylla-train-work/train-${RUN_ID}.log 2>/dev/null | tr -d '\r'" 2>/dev/null || true)"
  fi
  echo "  [$(date -u +%H:%M:%S)] Phase 2 | scylla-gpu-1=${GPU_STATUS} (${GPU_ELAPSED}s elapsed) | ${GPU_LINE:-waiting for log...}"
  if [ "$GPU_STATUS" = "TERMINATED" ] || [ "$GPU_STATUS" = "NOT_FOUND" ]; then
    # Re-check DONE/FAILED once after VM exits
    sleep 5
    if gcloud storage ls "${WEIGHTS_PREFIX}/DONE" >/dev/null 2>&1; then
      TRAIN_OK=1
    else
      echo "ERROR: scylla-gpu-1 exited (${GPU_STATUS}) without writing DONE marker." >&2
      gcloud storage cat "${WEIGHTS_PREFIX}/train.log" 2>/dev/null | tail -n 60 || true
    fi
    break
  fi
  sleep 30
done

# Immediately delete GPU VM & its 50GB boot disk before local staging
cleanup_gpu_now() {
  if [ "$GPU_CLEANUP_NEEDED" = "1" ]; then
    "${SCRIPT_DIR}/delete-gpu.sh" --force --zone "$GPU_ZONE"
    GPU_CLEANUP_NEEDED=0
  fi
}
cleanup_gpu_now

if [ "$TRAIN_OK" != "1" ]; then
  echo "ERROR: GPU training failed. scylla-gpu-1 has been deleted." >&2
  exit 1
fi
echo "[Phase 2 DONE] Training succeeded and scylla-gpu-1 deleted."

# ------------------------------------------------------------------
# Phase 3: Download & Test Suite (Ephemeral High-vCPU VM or Local)
# ------------------------------------------------------------------
echo "[Phase 3] Downloading ${WEIGHTS_PREFIX}/${OUT_NET_NAME} -> ${OUT_NET}..."
mkdir -p "$(dirname "$OUT_NET")"
gcloud storage cp "${WEIGHTS_PREFIX}/${OUT_NET_NAME}" "$OUT_NET" --quiet

LOCAL_SIZE="$(wc -c < "$OUT_NET" | tr -d ' ')"
if [ "$LOCAL_SIZE" != "$EXPECTED_NNUE_BYTES" ]; then
  echo "ERROR: Downloaded net size mismatch: got ${LOCAL_SIZE}, expected ${EXPECTED_NNUE_BYTES}" >&2
  exit 1
fi
python3 - "$OUT_NET" <<'PY'
import sys
with open(sys.argv[1], "rb") as f:
    magic = f.read(8)
if magic != b"SCYLLANN":
    raise SystemExit(f"Invalid magic header: {magic!r}")
print("Verified local SCYLLANN header OK.")
PY

create_ephemeral_test_vm() {
  local sizes=("c4a-highcpu-72" "c4a-highcpu-64" "c4a-highcpu-48" "c4a-highcpu-32" "c4a-highcpu-16")
  local mtype zone err_log last_err
  for mtype in "${sizes[@]}"; do
    for zone in "${CPU_ZONES[@]}"; do
      echo "  [Test VM] Attempting scylla-test-1 (${mtype}, ${zone}, SPOT, DELETE)..."
      err_log="$(mktemp)"
      if gcloud compute instances create "scylla-test-1" \
        --project="${PROJECT}" \
        --zone="${zone}" \
        --machine-type="${mtype}" \
        --provisioning-model="SPOT" \
        --instance-termination-action="DELETE" \
        --max-run-duration="6h" \
        --image-family="ubuntu-2404-lts-arm64" \
        --image-project="ubuntu-os-cloud" \
        --boot-disk-size="40GB" \
        --boot-disk-type="hyperdisk-balanced" \
        --boot-disk-auto-delete \
        --service-account="${SA}" \
        --scopes="https://www.googleapis.com/auth/devstorage.read_write,https://www.googleapis.com/auth/logging.write" \
        --metadata="enable-oslogin=TRUE" \
        --metadata-from-file="shutdown-script=${SCRIPT_DIR}/shutdown-script.sh" \
        --tags="scylla-worker" 2>"$err_log"; then
        rm -f "$err_log"
        TEST_ZONE="$zone"
        echo "  [Test VM] Created scylla-test-1 (${mtype}) in ${zone}."
        return 0
      fi
      last_err="$(cat "$err_log")"
      rm -f "$err_log"
      echo "  [Test VM] WARNING: ${mtype} in ${zone} failed: ${last_err}" >&2
      if [[ "$last_err" =~ (ZONE_RESOURCE_POOL_EXHAUSTED|stockout|does\ not\ have\ enough\ resources|unavailable|unsupported|QUOTA_EXCEEDED) ]]; then
        continue
      fi
      echo "  [Test VM] ERROR: Non-capacity failure creating scylla-test-1; aborting." >&2
      return 1
    done
  done
  echo "  [Test VM] ERROR: Could not allocate scylla-test-1 in any size/zone." >&2
  return 1
}

if [ "$TEST_MODE" = "gcp" ]; then
  echo "[Phase 3] Launching ephemeral high-vCPU test VM (scylla-test-1)..."
  TEST_CLEANUP_NEEDED=1
  create_ephemeral_test_vm
  wait_for_ssh "scylla-test-1" "$TEST_ZONE" 36

  echo "  [Test VM] Bootstrapping scylla-test-1 (${TEST_ZONE})..."
  gcloud compute scp "${SCRIPT_DIR}/setup-cpu-remote.sh" "scylla-test-1:~/setup-cpu-remote.sh" \
    --project="${PROJECT}" --zone="$TEST_ZONE" --quiet
  gcloud compute ssh "scylla-test-1" --project="${PROJECT}" --zone="$TEST_ZONE" --quiet \
    --command="chmod +x ~/setup-cpu-remote.sh && ~/setup-cpu-remote.sh"

  TEST_SRC_TAR="${TMP_DIR}/scylla-test-src.tar.gz"
  (cd "$REPO_ROOT" && tar -czf "$TEST_SRC_TAR" go.mod cmd internal nets/embed_native.go nets/embed_wasm.go nets/prod.nnue books anchors.json 2>/dev/null || tar -czf "$TEST_SRC_TAR" go.mod cmd internal nets/embed_native.go nets/embed_wasm.go nets/prod.nnue)
  gcloud compute scp "$TEST_SRC_TAR" "scylla-test-1:~/scylla-src.tar.gz" \
    --project="${PROJECT}" --zone="$TEST_ZONE" --quiet
  gcloud compute scp "$CHAMPION_NET" "scylla-test-1:~/champion.nnue" \
    --project="${PROJECT}" --zone="$TEST_ZONE" --quiet
  gcloud compute scp "$OUT_NET" "scylla-test-1:~/candidate.nnue" \
    --project="${PROJECT}" --zone="$TEST_ZONE" --quiet
  gcloud compute scp "${SCRIPT_DIR}/run-tests-remote.sh" "scylla-test-1:~/run-tests-remote.sh" \
    --project="${PROJECT}" --zone="$TEST_ZONE" --quiet

  gcloud compute ssh "scylla-test-1" --project="${PROJECT}" --zone="$TEST_ZONE" --quiet \
    --command="mkdir -p \$HOME/Scylla/nets && tar -xzf \$HOME/scylla-src.tar.gz -C \$HOME/Scylla && rm -f \$HOME/scylla-src.tar.gz && mv \$HOME/champion.nnue \$HOME/Scylla/nets/champion.nnue && mv \$HOME/candidate.nnue \$HOME/Scylla/nets/candidate.nnue && chmod +x \$HOME/run-tests-remote.sh && \$HOME/run-tests-remote.sh '${RUN_ID}' '${OUT_NET_NAME}' \$HOME/Scylla/nets/champion.nnue \$HOME/Scylla/nets/candidate.nnue '${TESTS_PREFIX}' '${TEST_TC}' '${SPRT_ROUNDS}' '${GAUNTLET_ROUNDS}' '${FORCE_ALL_TESTS}'"

  gcloud compute instances delete "scylla-test-1" --project="${PROJECT}" --zone="$TEST_ZONE" --quiet || true
  TEST_CLEANUP_NEEDED=0
  echo "[Phase 3 DONE] Remote tests finished and uploaded to ${TESTS_PREFIX}/; scylla-test-1 deleted."
else
  echo "[Phase 3] Running local UCI smoke test..."
  SMOKE_OUT="$(printf 'uci\nsetoption name EvalFile value %s\nisready\nposition startpos\ngo nodes 5000\nquit\n' "$OUT_NET" | "${REPO_ROOT}/bin/scylla")"
  echo "$SMOKE_OUT" | grep -q "uciok" || { echo "ERROR: Missing uciok" >&2; exit 1; }
  echo "$SMOKE_OUT" | grep -q "readyok" || { echo "ERROR: Missing readyok" >&2; exit 1; }
  BESTMOVE="$(echo "$SMOKE_OUT" | grep '^bestmove ' | tail -n1 || true)"
  if [ -z "$BESTMOVE" ]; then
    echo "ERROR: UCI smoke test did not return a bestmove" >&2
    echo "$SMOKE_OUT" >&2
    exit 1
  fi
  echo "[Phase 3] UCI smoke test passed (${BESTMOVE})."

  SPRT_CMD=(
    "${REPO_ROOT}/bin/fastchess"
    -engine "name=challenger" "cmd=${REPO_ROOT}/bin/scylla" "option.EvalFile=${OUT_NET}"
    -engine "name=champion" "cmd=${REPO_ROOT}/bin/scylla" "option.EvalFile=${CHAMPION_NET}"
    -each "tc=${TEST_TC}"
    -rounds "${SPRT_ROUNDS}" -games 2 -concurrency 4
    -sprt elo0=0 elo1=10 alpha=0.05 beta=0.05
  )

  if [ "$RUN_SPRT" = "1" ]; then
    echo ""
    echo "[Phase 3] Running local fastchess SPRT gate (will NOT overwrite ${CHAMPION_NET})..."
    "${SPRT_CMD[@]}"
  else
    echo ""
    echo "Ready to challenge the champion! Run:"
    printf '  %q' "${SPRT_CMD[@]}"
    echo ""
  fi
fi

echo ""
echo "=== Final GCP Cost-Safety Check ==="
"${SCRIPT_DIR}/monitor.sh"
