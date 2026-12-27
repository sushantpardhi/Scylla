#!/usr/bin/env bash
set -euo pipefail
BUCKET="gs://scylla-datagen-fleet-acumen-518509-c8"
SRC="${1:-${BUCKET}/weights/}"
DEST="${2:-./data/}"
echo "Calculating size for ${SRC}..."
gcloud storage du -s "${SRC}"
read -r -p "Download ${SRC} -> ${DEST}? [y/N] " ans
[[ "$ans" =~ ^[Yy]$ ]] || { echo "Aborted."; exit 0; }
mkdir -p "${DEST}"
gcloud storage cp -r "${SRC}" "${DEST}"
