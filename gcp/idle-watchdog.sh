#!/usr/bin/env bash
set -euo pipefail

# Prevents wasted idle spend on Spot VMs.
# Override pause: touch ~/scylla-runs/KEEP_ALIVE
MODE="${1:-cpu}" # cpu | gpu
KEEP_ALIVE="$HOME/scylla-runs/KEEP_ALIVE"
STATE_FILE="$HOME/scylla-runs/.idle_count"
SYNC_SCRIPT="$HOME/scylla-runs/periodic-sync.sh"

mkdir -p "$HOME/scylla-runs"

if [ -f "$KEEP_ALIVE" ]; then
  echo 0 > "$STATE_FILE"
  echo "[$(date -u +%FT%TZ)] KEEP_ALIVE present; skipping idle check."
  exit 0
fi

IDLE=0
if [ "$MODE" = "gpu" ]; then
  # GPU VM: idle if GPU util < 5% and no training process active (threshold: 3 ticks * 5 min = 15 min)
  THRESHOLD=3
  GPU_UTIL="$(nvidia-smi --query-gpu=utilization.gpu --format=csv,noheader,nounits 2>/dev/null | head -n1 | tr -d ' ' || echo 0)"
  if [ "${GPU_UTIL:-0}" -lt 5 ] && ! pgrep -f "bullet|train|python.*nnue" >/dev/null 2>&1; then
    IDLE=1
  fi
else
  # CPU VM: idle if 5-min load < 10% of cores and no datagen/fastchess/ordo active (threshold: 4 ticks * 5 min = 20 min)
  THRESHOLD=4
  CORES="$(nproc)"
  LOAD5="$(awk '{print $2}' /proc/loadavg)"
  IS_LOW="$(awk -v l="$LOAD5" -v c="$CORES" 'BEGIN { print (l < (c * 0.10)) ? 1 : 0 }')"
  if [ "$IS_LOW" -eq 1 ] && ! pgrep -f "datagen|fastchess|ordo" >/dev/null 2>&1; then
    IDLE=1
  fi
fi

COUNT=0
[ -f "$STATE_FILE" ] && COUNT="$(cat "$STATE_FILE" 2>/dev/null || echo 0)"

if [ "$IDLE" -eq 1 ]; then
  COUNT=$((COUNT + 1))
  echo "$COUNT" > "$STATE_FILE"
  echo "[$(date -u +%FT%TZ)] Idle tick $COUNT/$THRESHOLD ($MODE mode)"
  if [ "$COUNT" -ge "$THRESHOLD" ]; then
    echo "[$(date -u +%FT%TZ)] Idle threshold reached; syncing and powering off."
    [ -x "$SYNC_SCRIPT" ] && "$SYNC_SCRIPT" || true
    sudo poweroff
  fi
else
  echo 0 > "$STATE_FILE"
fi
