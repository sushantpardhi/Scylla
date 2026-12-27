#!/usr/bin/env bash
set -euo pipefail

# Standalone resumable multi-worker CPU datagen launcher (Phase 1 only, no GPU).
# Reuses persistent scylla-cpu-1 (stops on exit) + ephemeral scylla-cpu-2..N (deletes on exit).
#
# Usage:
#   RUN_ID=scylla-v3-gen4 TARGET_POSITIONS=150000000 SOFT_NODES=6000 NODES=24000 \
#   CPU_WORKERS=4 HASH=4 RANDOM_PLIES=8 GAMES_PER_SHARD=100000 \
#   CHAMPION_NET=nets/prod.nnue ./gcp/run-datagen-only.sh

PROJECT="fleet-acumen-518509-c8"
REGION="europe-west4"
CPU_ZONE="europe-west4-a"
CPU_ZONES=("europe-west4-a" "europe-west4-b" "europe-west4-c")
BUCKET="${SCYLLA_BUCKET:-gs://scylla-datagen-fleet-acumen-518509-c8}"
SA="scylla-worker@${PROJECT}.iam.gserviceaccount.com"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

RUN_ID="${RUN_ID:?RUN_ID is required}"
TARGET_POSITIONS="${TARGET_POSITIONS:?TARGET_POSITIONS is required}"
GAMES_PER_SHARD="${GAMES_PER_SHARD:-100000}"
NODES="${NODES:-24000}"
SOFT_NODES="${SOFT_NODES:-6000}"
HASH="${HASH:-4}"
RANDOM_PLIES="${RANDOM_PLIES:-8}"
CPU_WORKERS="${CPU_WORKERS:-4}"
CHAMPION_NET="${CHAMPION_NET:-${REPO_ROOT}/nets/prod.nnue}"
MAX_CPU_RESUMES="${MAX_CPU_RESUMES:-12}"

SHARDS_PREFIX="${BUCKET}/runs/${RUN_ID}/shards"
TMP_DIR="$(mktemp -d)"

get_instance_status() {
  gcloud compute instances describe "$1" --project="$PROJECT" --zone="$2" --format='value(status)' 2>/dev/null || echo "NOT_FOUND"
}

query_gcs_positions() {
  local listing total_bytes=0 shard_count=0
  listing="$(gcloud storage ls -l "${SHARDS_PREFIX}/*.bin" 2>/dev/null || true)"
  while IFS= read -r line; do
    if [[ "$line" =~ ^[[:space:]]*([0-9]+)[[:space:]]+[^[:space:]]+[[:space:]]+(gs://[^[:space:]]+\.bin)$ ]]; then
      total_bytes=$((total_bytes + BASH_REMATCH[1]))
      shard_count=$((shard_count + 1))
    fi
  done <<< "$listing"
  printf '%s %s %s\n' "$total_bytes" "$((total_bytes / 32))" "$shard_count"
}

cleanup_cpu_workers() {
  echo "[$(date -u +%FT%TZ)] [CLEANUP] Stopping scylla-cpu-1 and deleting scylla-cpu-2+..."
  local st
  st="$(get_instance_status scylla-cpu-1 "$CPU_ZONE")"
  if [ "$st" = "RUNNING" ] || [ "$st" = "STAGING" ]; then
    gcloud compute instances stop scylla-cpu-1 --project="$PROJECT" --zone="$CPU_ZONE" --quiet || true
  fi
  local inst_list
  inst_list="$(gcloud compute instances list --project="$PROJECT" \
    --filter="name~'^scylla-cpu-([2-9]|[1-9][0-9]+)$'" \
    --format="csv[no-heading](name,zone.basename())" 2>/dev/null || true)"
  while IFS=, read -r wname wzone; do
    [ -n "${wname:-}" ] || continue
    echo "  Deleting ${wname} (${wzone})..."
    gcloud compute instances delete "$wname" --project="$PROJECT" --zone="$wzone" --quiet || true
  done <<< "$inst_list"
}
trap 'cleanup_cpu_workers; rm -rf "$TMP_DIR"' EXIT INT TERM

wait_for_ssh() {
  local name="$1" zone="$2" max_tries="${3:-30}" i
  for ((i=1; i<=max_tries; i++)); do
    if gcloud compute ssh "$name" --project="$PROJECT" --zone="$zone" --quiet --command="echo ready" >/dev/null 2>&1; then
      return 0
    fi
    sleep 10
  done
  return 1
}

create_ephemeral_worker() {
  local wid="$1" vm="scylla-cpu-${wid}"
  local start_idx=$(( (wid - 1) % ${#CPU_ZONES[@]} )) i z err
  for ((i=0; i<${#CPU_ZONES[@]}; i++)); do
    z="${CPU_ZONES[$(((start_idx + i) % ${#CPU_ZONES[@]}))]}"
    echo "  [w${wid}] Creating ${vm} in ${z} (c4a-highcpu-16, SPOT, DELETE)..."
    err="$(mktemp)"
    if gcloud compute instances create "$vm" \
      --project="$PROJECT" --zone="$z" \
      --machine-type="c4a-highcpu-16" \
      --provisioning-model="SPOT" \
      --instance-termination-action="DELETE" \
      --max-run-duration="10h" \
      --image-family="ubuntu-2404-lts-arm64" \
      --image-project="ubuntu-os-cloud" \
      --boot-disk-size="40GB" \
      --boot-disk-type="hyperdisk-balanced" \
      --boot-disk-auto-delete \
      --service-account="$SA" \
      --scopes="https://www.googleapis.com/auth/devstorage.read_write,https://www.googleapis.com/auth/logging.write" \
      --metadata="enable-oslogin=TRUE" \
      --metadata-from-file="shutdown-script=${SCRIPT_DIR}/shutdown-script.sh" \
      --tags="scylla-worker" 2>"$err"; then
      rm -f "$err"
      printf '%s\n' "$z" > "${TMP_DIR}/worker-${wid}.zone"
      return 0
    fi
    cat "$err" >&2
    rm -f "$err"
  done
  return 1
}

launch_worker() {
  local wid="$1" src_tar="$2"
  local vm="scylla-cpu-${wid}" zone="" need_boot=0
  if [ "$wid" -eq 1 ]; then
    zone="$CPU_ZONE"
    printf '%s\n' "$zone" > "${TMP_DIR}/worker-1.zone"
    local st
    st="$(get_instance_status "$vm" "$zone")"
    if [ "$st" = "NOT_FOUND" ]; then
      "${SCRIPT_DIR}/create-cpu.sh"
      need_boot=1
    elif [ "$st" != "RUNNING" ]; then
      gcloud compute instances start "$vm" --project="$PROJECT" --zone="$zone" --quiet
    fi
    wait_for_ssh "$vm" "$zone" 30
  else
    local ez est
    ez="$(gcloud compute instances list --project="$PROJECT" --filter="name=${vm}" --format="value(zone.basename())" 2>/dev/null | head -n1 || true)"
    if [ -n "$ez" ]; then
      est="$(get_instance_status "$vm" "$ez")"
      if [ "$est" = "RUNNING" ]; then
        zone="$ez"
        printf '%s\n' "$zone" > "${TMP_DIR}/worker-${wid}.zone"
      else
        gcloud compute instances delete "$vm" --project="$PROJECT" --zone="$ez" --quiet || true
        ez=""
      fi
    fi
    if [ -z "$ez" ]; then
      create_ephemeral_worker "$wid"
      zone="$(cat "${TMP_DIR}/worker-${wid}.zone")"
      need_boot=1
    fi
    wait_for_ssh "$vm" "$zone" 30
  fi

  if [ "$need_boot" != "1" ]; then
    if ! gcloud compute ssh "$vm" --project="$PROJECT" --zone="$zone" --quiet \
      --command="([ -x /usr/local/go/bin/go ] || command -v go >/dev/null 2>&1) && command -v tmux >/dev/null 2>&1" >/dev/null 2>&1; then
      need_boot=1
    fi
  fi
  if [ "$need_boot" = "1" ]; then
    gcloud compute scp "${SCRIPT_DIR}/setup-cpu-remote.sh" "${vm}:~/setup-cpu-remote.sh" --project="$PROJECT" --zone="$zone" --quiet
    gcloud compute ssh "$vm" --project="$PROJECT" --zone="$zone" --quiet --command="chmod +x ~/setup-cpu-remote.sh && ~/setup-cpu-remote.sh --datagen-only"
  fi

  gcloud compute scp "$src_tar" "${vm}:~/scylla-src.tar.gz" --project="$PROJECT" --zone="$zone" --quiet
  gcloud compute ssh "$vm" --project="$PROJECT" --zone="$zone" --quiet \
    --command="mkdir -p \$HOME/Scylla/bin \$HOME/scylla-runs && rm -rf \$HOME/Scylla/cmd \$HOME/Scylla/internal && tar -xzf \$HOME/scylla-src.tar.gz -C \$HOME/Scylla && rm -f \$HOME/scylla-src.tar.gz && export PATH=\$PATH:/usr/local/go/bin && cd \$HOME/Scylla && go build -o bin/datagen ./cmd/datagen"
  gcloud compute scp "$CHAMPION_NET" "${vm}:~/scylla-runs/champion.nnue" --project="$PROJECT" --zone="$zone" --quiet
  gcloud compute scp "${SCRIPT_DIR}/run-datagen-batch.sh" "${vm}:~/scylla-runs/run-datagen-batch.sh" --project="$PROJECT" --zone="$zone" --quiet
  gcloud compute ssh "$vm" --project="$PROJECT" --zone="$zone" --quiet \
    --command="chmod +x \$HOME/scylla-runs/run-datagen-batch.sh && tmux kill-session -t batch 2>/dev/null || true; tmux new-session -d -s batch 'SOFT_NODES=${SOFT_NODES} HASH=${HASH} RANDOM_PLIES=${RANDOM_PLIES} \$HOME/scylla-runs/run-datagen-batch.sh ${RUN_ID} ${TARGET_POSITIONS} ${GAMES_PER_SHARD} ${NODES} 1 \$HOME/scylla-runs/champion.nnue ${wid}'"
  echo "  [w${wid}] Launched on ${vm} (${zone})"
}

echo "============================================================"
echo "Scylla Datagen-Only: RUN_ID=${RUN_ID} TARGET=${TARGET_POSITIONS}"
echo "  Workers: ${CPU_WORKERS}x c4a-highcpu-16 Spot | SOFT_NODES=${SOFT_NODES} | NODES=${NODES} | HASH=${HASH}"
echo "  Net: ${CHAMPION_NET}"
echo "============================================================"

SRC_TAR="${TMP_DIR}/scylla-src.tar.gz"
(cd "$REPO_ROOT" && tar -czf "$SRC_TAR" go.mod cmd internal)

pids=()
for ((w=1; w<=CPU_WORKERS; w++)); do
  (launch_worker "$w" "$SRC_TAR") &
  pids+=($!)
done
failed=0
for pid in "${pids[@]}"; do
  wait "$pid" || failed=1
done
if [ "$failed" = "1" ]; then
  echo "ERROR: One or more workers failed to launch." >&2
  exit 1
fi

START_TS="$(date +%s)"
read -r _ INIT_POS _ < <(query_gcs_positions)
resumes=0
while true; do
  read -r CUR_BYTES CUR_POS CUR_SHARDS < <(query_gcs_positions)
  ELAPSED=$(( $(date +%s) - START_TS ))
  NEW_POS=$((CUR_POS - INIT_POS))
  RATE=0
  if [ "$ELAPSED" -ge 15 ] && [ "$NEW_POS" -gt 0 ]; then
    RATE=$((NEW_POS / ELAPSED))
  fi
  PCT="$(awk -v c="$CUR_POS" -v t="$TARGET_POSITIONS" 'BEGIN{printf "%.1f", (c*100.0)/t}')"
  echo "[$(date -u +%H:%M:%S)] GCS=${CUR_SHARDS} shards, ${CUR_POS}/${TARGET_POSITIONS} (${PCT}%) | rate=${RATE} pos/s | +${ELAPSED}s"
  if [ "$CUR_POS" -ge "$TARGET_POSITIONS" ] && [ $((CUR_BYTES % 32)) -eq 0 ]; then
    echo "TARGET REACHED: ${CUR_POS} positions (${CUR_BYTES} bytes, mod32=0)"
    break
  fi
  for ((w=1; w<=CPU_WORKERS; w++)); do
    wn="scylla-cpu-${w}"
    wz="$(cat "${TMP_DIR}/worker-${w}.zone" 2>/dev/null || echo "$CPU_ZONE")"
    ws="$(get_instance_status "$wn" "$wz")"
    if [ "$ws" = "TERMINATED" ] || [ "$ws" = "NOT_FOUND" ]; then
      if [ "$resumes" -lt "$MAX_CPU_RESUMES" ]; then
        resumes=$((resumes + 1))
        echo "  [Resume ${resumes}/${MAX_CPU_RESUMES}] Restarting ${wn}..."
        launch_worker "$w" "$SRC_TAR" || true
      fi
    elif [ "$ws" = "RUNNING" ]; then
      wline="$(gcloud compute ssh "$wn" --project="$PROJECT" --zone="$wz" --quiet --ssh-flag='-o ConnectTimeout=5' \
        --command="f=\$(ls -t \$HOME/scylla-runs/logs/${RUN_ID}/datagen-w${w}-*.log 2>/dev/null | head -n1); [ -n \"\$f\" ] && tail -n1 \"\$f\" | tr -d '\r'" 2>/dev/null || true)"
      [ -n "$wline" ] && echo "    w${w}(${wz}): ${wline}"
    fi
  done
  sleep 60
done
