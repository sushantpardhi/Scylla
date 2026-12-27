#!/usr/bin/env bash
set -euo pipefail

# Remote bootstrap for scylla-gpu-1 (CUDA 12.9, Ubuntu 24.04, 50GB pd-balanced).
echo "=== GPU Check ==="
nvidia-smi
df -h /

echo "=== Setting up Python venv ==="
sudo apt-get update -qq
sudo apt-get install -y -qq python3-venv tmux htop
mkdir -p "$HOME/scylla-runs/out" "$HOME/scylla-runs/data"

if [ ! -d "$HOME/venv" ]; then
  python3 -m venv "$HOME/venv"
  "$HOME/venv/bin/pip" install --upgrade pip
  "$HOME/venv/bin/pip" install torch --index-url https://download.pytorch.org/whl/cu124
fi

echo "=== GPU setup complete. Test GCS connectivity with: ==="
echo "  gcloud storage ls gs://scylla-datagen-fleet-acumen-518509-c8/"
