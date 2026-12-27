#!/usr/bin/env bash
set -euo pipefail

PROJECT="fleet-acumen-518509-c8"
BUCKET="gs://scylla-datagen-fleet-acumen-518509-c8"

run_once() {
  echo "=========================================="
  echo "Scylla GCP Monitor — $(date -u +%FT%TZ)"
  echo "Project: ${PROJECT} | Region: europe-west4"
  echo "=========================================="

  echo "--- VMs ---"
  gcloud compute instances list --project="${PROJECT}" \
    --format="table(name,zone,machineType.basename(),status,scheduling.provisioningModel,creationTimestamp)"

  echo ""
  echo "--- Persistent Disks (check for stopped/orphaned disks) ---"
  gcloud compute disks list --project="${PROJECT}" \
    --format="table(name,zone,sizeGb,type.basename(),status,users.basename())"

  echo ""
  echo "--- GCS Bucket Size ---"
  gcloud storage du -s "${BUCKET}" 2>/dev/null || echo "(empty or inaccessible)"

  echo ""
  echo "--- Recent Preemptions (last 7d) ---"
  gcloud logging read 'protoPayload.methodName="compute.instances.preempted"' \
    --project="${PROJECT}" --freshness=7d --limit=10 \
    --format="table(timestamp,protoPayload.resourceName)" 2>/dev/null || echo "(none)"

  echo ""
  echo "--- Budget Buckets (Target Cap: \$300 | Alert Cap: ₹23,200 / ~\$250) ---"
  echo "  CPU Spot:  \$185 (~1,990 hrs in europe-west4 @ ~\$0.093/hr)"
  echo "  GPU Spot:  \$45  (ephemeral 2-6 hr T4 runs, or Colab/Kaggle fallback)"
  echo "  Disk/GCS:  \$25  | Egress: \$25 | Safety Buffer: \$20"
}

if [ "${1:-}" = "--watch" ]; then
  INTERVAL="${2:-60}"
  while true; do
    clear
    run_once
    sleep "${INTERVAL}"
  done
else
  run_once
fi
