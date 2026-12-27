#!/usr/bin/env bash
set -euo pipefail

# Deletes scylla-gpu-1 and confirms its 50GB auto-delete boot disk is gone.
# Idempotent: exits 0 if the VM no longer exists.
#
# Usage:
#   ./gcp/delete-gpu.sh [--force|-y] [--zone <zone>]

PROJECT="fleet-acumen-518509-c8"
NAME="scylla-gpu-1"
FORCE=0
ZONE="${SCYLLA_GPU_ZONE:-}"

while [ $# -gt 0 ]; do
  case "$1" in
    --force|-y)
      FORCE=1
      shift
      ;;
    --zone)
      ZONE="${2:-}"
      if [ -z "$ZONE" ]; then
        echo "ERROR: --zone requires a value" >&2
        exit 2
      fi
      shift 2
      ;;
    -h|--help)
      echo "Usage: $0 [--force|-y] [--zone <zone>]"
      exit 0
      ;;
    *)
      echo "ERROR: Unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

# Auto-discover zone if not explicitly supplied (handles fallback zones)
if [ -z "$ZONE" ]; then
  ZONE="$(gcloud compute instances list --project="${PROJECT}" \
    --filter="name=${NAME}" --format="value(zone.basename())" 2>/dev/null | head -n1 || true)"
fi

if [ -z "$ZONE" ]; then
  echo "${NAME} is not present in project ${PROJECT} (already deleted)."
  echo "Confirming no orphaned GPU disks:"
  gcloud compute disks list --project="${PROJECT}" --format="table(name,zone,sizeGb,status,users.basename())" || true
  exit 0
fi

if [ "$FORCE" != "1" ]; then
  read -r -p "Delete ${NAME} (zone=${ZONE}) and its 50GB boot disk? [y/N] " ans
  [[ "$ans" =~ ^[Yy]$ ]] || { echo "Aborted."; exit 0; }
fi

echo "Deleting ${NAME} in ${ZONE}..."
if ! gcloud compute instances delete "${NAME}" --project="${PROJECT}" --zone="${ZONE}" --quiet 2>&1; then
  # Re-check whether it was concurrently deleted by Spot preemption / DELETE policy
  STILL_EXISTS="$(gcloud compute instances list --project="${PROJECT}" \
    --filter="name=${NAME}" --format="value(name)" 2>/dev/null || true)"
  if [ -n "$STILL_EXISTS" ]; then
    echo "ERROR: Failed to delete ${NAME} (still exists)." >&2
    exit 1
  fi
  echo "${NAME} already removed."
fi

echo "Deleted ${NAME}. Confirming disks:"
gcloud compute disks list --project="${PROJECT}" --format="table(name,zone,sizeGb,status,users.basename())" || true
