#!/usr/bin/env bash
set -euo pipefail

# Launches scylla-cpu-1 (c4a-highcpu-16 Spot, Arm64, 40GB hyperdisk-balanced)
# in europe-west4. Does NOT auto-run unless you invoke this script.
PROJECT="fleet-acumen-518509-c8"
REGION="europe-west4"
ZONE="${SCYLLA_ZONE:-europe-west4-a}"
NAME="scylla-cpu-1"
SA="scylla-worker@${PROJECT}.iam.gserviceaccount.com"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

echo "Creating ${NAME} in ${ZONE} (c4a-highcpu-16, SPOT, STOP, max-run 10h, 40GB hyperdisk-balanced)..."
echo "Est. Spot cost: ~\$0.093/hr (~₹8.63/hr) | 40GB disk while stopped: ~\$0.004/hr (~₹0.37/hr)"

gcloud compute instances create "${NAME}" \
  --project="${PROJECT}" \
  --zone="${ZONE}" \
  --machine-type="c4a-highcpu-16" \
  --provisioning-model="SPOT" \
  --instance-termination-action="STOP" \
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
  --tags="scylla-worker"
