#!/usr/bin/env bash
set -euo pipefail
PROJECT="fleet-acumen-518509-c8"
ZONE="${SCYLLA_ZONE:-europe-west4-a}"
gcloud compute instances stop scylla-cpu-1 --project="${PROJECT}" --zone="${ZONE}"
echo "Reminder: 40GB hyperdisk-balanced continues accruing small storage charges while stopped."
