#!/usr/bin/env bash
set -euo pipefail

# Uploads completed Scylla run artifacts from ~/scylla-runs/out/ to GCS,
# skipping actively written files (modified within the last 30 seconds).
BUCKET="${SCYLLA_BUCKET:-gs://scylla-datagen-fleet-acumen-518509-c8}"
OUT_DIR="${SCYLLA_OUT_DIR:-$HOME/scylla-runs/out}"
HOST="$(hostname -s)"
STAMP="$(date -u +%Y%m%d)"
DEST="${BUCKET}/runs/${HOST}/${STAMP}/"

mkdir -p "$OUT_DIR"

# Find files older than 30s (not actively written) and rsync/copy them to GCS
if command -v gcloud >/dev/null 2>&1; then
  find "$OUT_DIR" -type f -not -name '*.tmp' -not -name '*.part' -mmin +0.5 -print0 | while IFS= read -r -d '' f; do
    rel="${f#$OUT_DIR/}"
    gcloud storage cp "$f" "${DEST}${rel}" --if-generation-match=0 2>/dev/null || \
      gcloud storage cp "$f" "${DEST}${rel}" --quiet || true
  done
  echo "[$(date -u +%FT%TZ)] periodic-sync completed -> ${DEST}"
else
  echo "[$(date -u +%FT%TZ)] ERROR: gcloud not found" >&2
  exit 1
fi
