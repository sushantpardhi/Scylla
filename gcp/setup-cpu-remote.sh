#!/usr/bin/env bash
set -euo pipefail

# Remote bootstrap for scylla-cpu-* (Ubuntu 24.04 Arm64).
# Pass --datagen-only (or DATAGEN_ONLY=1) to skip fastchess/Ordo on ephemeral workers.
DATAGEN_ONLY="${DATAGEN_ONLY:-0}"
if [ "${1:-}" = "--datagen-only" ]; then
  DATAGEN_ONLY=1
fi

echo "=== Hardware Check ==="
uname -m
nproc
free -h

echo "=== Installing base tools ==="
sudo apt-get update -qq
sudo apt-get install -y -qq git build-essential cmake tmux htop curl jq

if ! command -v go >/dev/null 2>&1; then
  GO_VER="1.24.0"
  curl -sSL "https://go.dev/dl/go${GO_VER}.linux-arm64.tar.gz" | sudo tar -C /usr/local -xzf -
  echo 'export PATH=$PATH:/usr/local/go/bin' >> "$HOME/.bashrc"
  export PATH="$PATH:/usr/local/go/bin"
fi
go version

mkdir -p "$HOME/scylla-runs/out" "$HOME/tools"

if [ "$DATAGEN_ONLY" != "1" ]; then
  echo "=== Building fastchess ==="
  if [ ! -d "$HOME/tools/fastchess" ]; then
    git clone --depth 1 https://github.com/Disservin/fastchess.git "$HOME/tools/fastchess"
    make -C "$HOME/tools/fastchess" -j"$(nproc)"
  fi

  echo "=== Building Ordo ==="
  if [ ! -d "$HOME/tools/Ordo" ]; then
    git clone --depth 1 https://github.com/michiguel/Ordo.git "$HOME/tools/Ordo"
    make -C "$HOME/tools/Ordo" -j"$(nproc)" || true
  fi
fi

echo "=== CPU setup complete. ==="
