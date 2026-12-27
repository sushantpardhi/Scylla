#!/usr/bin/env bash
set -euo pipefail
PROJECT="fleet-acumen-518509-c8"
BUCKET="gs://scylla-datagen-fleet-acumen-518509-c8"
read -r -p "Delete ALL Scylla VMs (scylla-cpu-1, scylla-gpu-1)? [y/N] " ans
[[ "$ans" =~ ^[Yy]$ ]] || { echo "Aborted."; exit 0; }
for entry in "scylla-cpu-1:europe-west4-a" "scylla-gpu-1:europe-west4-a"; do
  name="${entry%%:*}"; zone="${entry##*:}"
  gcloud compute instances delete "${name}" --project="${PROJECT}" --zone="${zone}" --quiet 2>/dev/null || true
done
echo "Remaining disks:"
gcloud compute disks list --project="${PROJECT}" --format="table(name,zone,sizeGb,status)"
read -r -p "Also DELETE GCS bucket ${BUCKET}? [y/N] " bans
if [[ "$bans" =~ ^[Yy]$ ]]; then
  gcloud storage rm -r "${BUCKET}"
fi
