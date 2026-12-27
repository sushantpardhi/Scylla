#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 <path-to-nnue> [elo-note]" >&2
  exit 1
fi

SRC="$1"
ELO_NOTE="${2:-Promoted manually via promote_prod_nnue.sh}"

if [[ ! -f "$SRC" ]]; then
  echo "Error: NNUE file not found: $SRC" >&2
  exit 1
fi

PROD_NET="nets/prod.nnue"
PROD_META="nets/prod.json"
ARCHIVE_DIR="nets/archive"

mkdir -p nets "$ARCHIVE_DIR"

# Archive existing production net if present
if [[ -f "$PROD_NET" ]]; then
  TS="$(date -u +%Y%m%dT%H%M%SZ)"
  ARCHIVE_PATH="$ARCHIVE_DIR/prod-prev-$TS.nnue"
  cp "$PROD_NET" "$ARCHIVE_PATH"
  echo "Archived previous prod net to: $ARCHIVE_PATH"
fi

cp "$SRC" "$PROD_NET"

SHA256="$(shasum -a 256 "$PROD_NET" | awk '{print $1}')"
SIZE_BYTES="$(wc -c < "$PROD_NET" | tr -d ' ')"
SRC_BASE="$(basename "$SRC")"
PROMOTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

cat > "$PROD_META" <<EOF
{
  "file": "prod.nnue",
  "source": "$SRC_BASE",
  "sha256": "$SHA256",
  "size_bytes": $SIZE_BYTES,
  "promoted_at": "$PROMOTED_AT",
  "elo_note": "$ELO_NOTE"
}
EOF

echo "Promoted $SRC -> $PROD_NET"
echo "  sha256: $SHA256"
echo "  size:   $SIZE_BYTES bytes"
echo "  meta:   $PROD_META"
