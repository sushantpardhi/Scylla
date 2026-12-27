#!/usr/bin/env bash
set -euo pipefail

mkdir -p web/public
rm -f web/public/scylla*.wasm web/public/wasm-manifest.json
GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o web/public/scylla.wasm cmd/wasm/main.go
WASM_SHA="$(shasum -a 256 web/public/scylla.wasm | awk '{print substr($1, 1, 8)}')"
WASM_NAME="scylla-${WASM_SHA}.wasm"
mv web/public/scylla.wasm "web/public/$WASM_NAME"
printf '{"file":"%s","sha256":"%s"}\n' "$WASM_NAME" "$WASM_SHA" > web/public/wasm-manifest.json
echo "Built WASM engine: web/public/$WASM_NAME"

GOROOT_DIR="$(go env GOROOT)"
if [[ -f "$GOROOT_DIR/lib/wasm/wasm_exec.js" ]]; then
  cp "$GOROOT_DIR/lib/wasm/wasm_exec.js" web/public/
elif [[ -f "$GOROOT_DIR/misc/wasm/wasm_exec.js" ]]; then
  cp "$GOROOT_DIR/misc/wasm/wasm_exec.js" web/public/
else
  echo "Error: Could not find wasm_exec.js in $GOROOT_DIR" >&2
  exit 1
fi

# Select NNUE:
# 1. Explicit NNUE_PATH env var or first positional argument
# 2. Pinned production net at nets/prod.nnue
# 3. Fallback: newest promoted .nnue in nets/ (excluding candidate.nnue), then candidate.nnue
NNUE_INPUT="${NNUE_PATH:-${1:-}}"
LATEST_NNUE=""
if [[ -n "$NNUE_INPUT" ]]; then
  if [[ ! -f "$NNUE_INPUT" ]]; then
    echo "Error: Specified NNUE file not found: $NNUE_INPUT" >&2
    exit 1
  fi
  LATEST_NNUE="$NNUE_INPUT"
elif [[ -f "nets/prod.nnue" ]]; then
  LATEST_NNUE="nets/prod.nnue"
elif compgen -G "nets/*.nnue" > /dev/null; then
  for f in $(ls -t nets/*.nnue); do
    BASE="$(basename "$f")"
    if [[ "$BASE" != "candidate.nnue" ]]; then
      LATEST_NNUE="$f"
      break
    fi
  done
  if [[ -z "$LATEST_NNUE" && -f nets/candidate.nnue ]]; then
    LATEST_NNUE="nets/candidate.nnue"
  fi
fi

rm -f web/public/*.nnue web/public/nnue-manifest.json
if [[ -n "$LATEST_NNUE" ]]; then
  NNUE_BASE="$(basename "$LATEST_NNUE" .nnue)"
  SHORT_SHA="$(shasum -a 256 "$LATEST_NNUE" | awk '{print substr($1, 1, 8)}')"
  NNUE_NAME="${NNUE_BASE}-${SHORT_SHA}.nnue"
  cp "$LATEST_NNUE" "web/public/$NNUE_NAME"
  printf '{"file":"%s","sha256":"%s"}\n' "$NNUE_NAME" "$SHORT_SHA" > web/public/nnue-manifest.json
  echo "Bundling NNUE: $LATEST_NNUE -> web/public/$NNUE_NAME"
else
  echo "Warning: No .nnue found in nets/; web build will run without NNUE weights" >&2
fi

if [[ -f books/gm2001.bin ]]; then
  cp books/gm2001.bin web/public/
fi

(cd web && npm run build)
echo "Built web/dist/ with $WASM_NAME ($(du -h "web/public/$WASM_NAME" | cut -f1))"
