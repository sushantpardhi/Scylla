#!/usr/bin/env bash
# GCP shutdown-script metadata: runs on Spot preemption (~30s window) or STOP.
set -u

LOG="/var/log/scylla-shutdown.log"
BUCKET="gs://scylla-datagen-fleet-acumen-518509-c8"
HOST="$(hostname -s)"
TS="$(date -u +%Y%m%dT%H%M%SZ)"

exec >>"$LOG" 2>&1
echo "[$TS] Scylla shutdown-script triggered on $HOST"

# Gracefully terminate active engine/training processes
pkill -TERM -f "datagen|fastchess|ordo|bullet|train" || true
sleep 2
sync

# Write a minimal last-state marker
STATE_FILE="/tmp/last-state.json"
cat >"$STATE_FILE" <<EOF
{"host":"$HOST","timestamp":"$TS","reason":"shutdown-script"}
EOF

if command -v gcloud >/dev/null 2>&1; then
  gcloud storage cp "$STATE_FILE" "${BUCKET}/runs/${HOST}/last-state.json" --quiet || true
  for home_dir in /home/*; do
    out_dir="${home_dir}/scylla-runs/out"
    if [ -d "$out_dir" ]; then
      gcloud storage rsync "$out_dir" "${BUCKET}/runs/${HOST}/shutdown-${TS}/" --quiet || true
    fi
  done
fi

echo "[$(date -u +%Y%m%dT%H%M%SZ)] shutdown-script finished"
