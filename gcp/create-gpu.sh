#!/usr/bin/env bash
set -euo pipefail

# Launches ephemeral scylla-gpu-1 (n1-standard-4 + 1x T4 Spot, 50GB pd-balanced)
# in europe-west4 with instance-termination-action=DELETE so GCP automatically
# deletes the VM and its auto-delete boot disk on Spot preemption or max-run (6h).
# Also supports zone fallback across europe-west4-{a,b,c}.
#
# Optional env vars:
#   SCYLLA_GPU_ZONE        (preferred zone; tried first, default: europe-west4-a)
#   SCYLLA_GPU_STRICT_ZONE (set to 1 to disable zone fallback)
#   SCYLLA_GPU_ZONE_FILE   (if set, writes the winning zone to this file)
#   SCYLLA_GPU_MAX_RUN     (default: 6h)

PROJECT="fleet-acumen-518509-c8"
NAME="scylla-gpu-1"
SA="scylla-worker@${PROJECT}.iam.gserviceaccount.com"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
MAX_RUN="${SCYLLA_GPU_MAX_RUN:-6h}"
MACHINE_TYPE="${SCYLLA_GPU_MACHINE_TYPE:-g2-standard-4}"
DISK_SIZE="${SCYLLA_GPU_DISK_SIZE:-50GB}"
PREFERRED_ZONE="${SCYLLA_GPU_ZONE:-europe-west4-a}"
STRICT_ZONE="${SCYLLA_GPU_STRICT_ZONE:-0}"
ZONE_FILE="${SCYLLA_GPU_ZONE_FILE:-}"
PROVISIONING="${SCYLLA_GPU_PROVISIONING:-SPOT}"

CANDIDATE_ZONES=("${PREFERRED_ZONE}")
if [ "$STRICT_ZONE" != "1" ]; then
  for z in europe-west4-a europe-west4-b europe-west4-c; do
    if [ "$z" != "$PREFERRED_ZONE" ]; then
      CANDIDATE_ZONES+=("$z")
    fi
  done
fi

ACCEL_ARGS=(--accelerator="type=nvidia-tesla-t4,count=1")
if [[ "$MACHINE_TYPE" == g2-* ]]; then
  ACCEL_ARGS=()
fi

PROV_ARGS=(--provisioning-model="SPOT" --instance-termination-action="DELETE" --max-run-duration="${MAX_RUN}")
if [ "$PROVISIONING" = "STANDARD" ]; then
  PROV_ARGS=(--provisioning-model="STANDARD" --instance-termination-action="DELETE" --max-run-duration="${MAX_RUN}")
fi

LAST_ERR=""
for ZONE in "${CANDIDATE_ZONES[@]}"; do
  echo "Attempting to create ${NAME} in ${ZONE} (${MACHINE_TYPE}, ${PROVISIONING}, DELETE, max-run ${MAX_RUN}, ${DISK_SIZE} pd-balanced)..."
  ERR_LOG="$(mktemp)"
  if gcloud compute instances create "${NAME}" \
    --project="${PROJECT}" \
    --zone="${ZONE}" \
    --machine-type="${MACHINE_TYPE}" \
    ${ACCEL_ARGS[@]+"${ACCEL_ARGS[@]}"} \
    --maintenance-policy="TERMINATE" \
    "${PROV_ARGS[@]}" \
    --image-family="common-cu129-ubuntu-2404-nvidia-580" \
    --image-project="deeplearning-platform-release" \
    --boot-disk-size="${DISK_SIZE}" \
    --boot-disk-type="pd-balanced" \
    --boot-disk-auto-delete \
    --service-account="${SA}" \
    --scopes="https://www.googleapis.com/auth/devstorage.read_write,https://www.googleapis.com/auth/logging.write" \
    --metadata="enable-oslogin=TRUE" \
    --metadata-from-file="shutdown-script=${SCRIPT_DIR}/shutdown-script.sh" \
    --tags="scylla-gpu" 2>"$ERR_LOG"; then
    rm -f "$ERR_LOG"
    echo "CREATED_ZONE=${ZONE}"
    if [ -n "$ZONE_FILE" ]; then
      printf '%s\n' "$ZONE" > "$ZONE_FILE"
    fi
    exit 0
  fi

  LAST_ERR="$(cat "$ERR_LOG")"
  rm -f "$ERR_LOG"
  echo "WARNING: Failed in ${ZONE}: ${LAST_ERR}" >&2

  # Retry next zone only on capacity/stockout/resource-availability errors
  if [[ "$LAST_ERR" =~ (ZONE_RESOURCE_POOL_EXHAUSTED|stockout|does\ not\ have\ enough\ resources|unavailable|unsupported) ]]; then
    echo "Trying next fallback zone..."
    continue
  fi

  # Non-capacity error (quota, auth, invalid flag, already exists): fail fast
  echo "ERROR: Non-capacity failure while creating ${NAME}; aborting." >&2
  exit 1
done

echo "ERROR: Could not allocate ${NAME} (T4 Spot) in any candidate zone: ${CANDIDATE_ZONES[*]}" >&2
exit 1
