#!/usr/bin/env bash
set -euo pipefail

# Remote testing suite executed on ephemeral high-vCPU scylla-test-1 VM.
# Runs:
#   1. Net integrity & UCI smoke test
#   2. SPRT gate (fastchess / arena sprt) using all CPU cores
#   3. If SPRT passes (or FORCE_ALL_TESTS=1):
#      - Gauntlet (arena gauntlet -mode gauntlet)
#      - Round Robin (arena gauntlet -mode round-robin)
#   4. Uploads all logs/PGNs/CSVs to GCS and writes DONE or FAILED marker.
#
# Usage:
#   ./run-tests-remote.sh <run_id> <out_net_name> <champion_net_path> <candidate_net_path> <gcs_tests_prefix> [tc] [sprt_rounds] [gauntlet_rounds] [force_all_tests]

RUN_ID="${1:?Missing run_id}"
OUT_NET_NAME="${2:?Missing out_net_name}"
CHAMPION_NET="${3:?Missing champion_net_path}"
CANDIDATE_NET="${4:?Missing candidate_net_path}"
GCS_TESTS_PREFIX="${5:?Missing gcs_tests_prefix}"
TEST_TC="${6:-1+0.05}"
SPRT_ROUNDS="${7:-200}"
GAUNTLET_ROUNDS="${8:-50}"
FORCE_ALL_TESTS="${9:-0}"

SCYLLA_DIR="$HOME/Scylla"
LOGS_DIR="$SCYLLA_DIR/logs"
THREADS="${CONCURRENCY:-28}"
export PATH="$PATH:/usr/local/go/bin:$HOME/tools/fastchess:$HOME/tools/Ordo"

mkdir -p "$LOGS_DIR" "$SCYLLA_DIR/bin" "$SCYLLA_DIR/nets"
MASTER_LOG="$LOGS_DIR/test-suite-${RUN_ID}.log"
exec > >(tee -a "$MASTER_LOG") 2>&1

upload_results() {
  local status="${1:-FAILED}"
  echo "[$(date -u +%FT%TZ)] Uploading test artifacts to ${GCS_TESTS_PREFIX}/ (status=${status})..."
  if [ -d "$LOGS_DIR" ]; then
    gcloud storage cp -r "$LOGS_DIR" "${GCS_TESTS_PREFIX}/" --quiet || true
  fi
  printf '%s %s\n' "$status" "$(date -u +%FT%TZ)" | gcloud storage cp - "${GCS_TESTS_PREFIX}/${status}" --quiet || true
}

on_exit() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    upload_results "FAILED"
  fi
}
trap on_exit EXIT

echo "============================================================"
echo "Scylla Remote Test Suite (run_id=${RUN_ID})"
echo "  CPUs:            ${THREADS}"
echo "  Candidate:       ${CANDIDATE_NET}"
echo "  Champion:        ${CHAMPION_NET}"
echo "  Time Control:    ${TEST_TC}"
echo "  SPRT Rounds:     ${SPRT_ROUNDS}"
echo "  Gauntlet Rounds: ${GAUNTLET_ROUNDS}"
echo "  Force All Tests: ${FORCE_ALL_TESTS}"
echo "  GCS Output:      ${GCS_TESTS_PREFIX}/"
echo "============================================================"

# Ensure fastchess, ordo, and stockfish are available
if ! command -v fastchess >/dev/null 2>&1; then
  echo "[Setup] Building fastchess..."
  mkdir -p "$HOME/tools"
  if [ ! -d "$HOME/tools/fastchess" ]; then
    git clone --depth 1 https://github.com/Disservin/fastchess.git "$HOME/tools/fastchess"
  fi
  make -C "$HOME/tools/fastchess" -j"$THREADS"
  ln -sf "$HOME/tools/fastchess/fastchess" "$SCYLLA_DIR/bin/fastchess" || true
fi

if ! command -v ordo >/dev/null 2>&1 && [ -x "$HOME/tools/Ordo/ordo" ]; then
  ln -sf "$HOME/tools/Ordo/ordo" "$SCYLLA_DIR/bin/ordo" || true
fi

if ! command -v stockfish >/dev/null 2>&1; then
  echo "[Setup] Installing stockfish via apt (if available)..."
  sudo apt-get update -qq && sudo apt-get install -y -qq stockfish || true
fi

# ------------------------------------------------------------------
# Install anchor engines (Berserk, Ethereal, RubiChess) & anchors.json
# ------------------------------------------------------------------
install_anchors() {
  local anchors_dir="$HOME/tools/anchors"
  mkdir -p "$anchors_dir" "$SCYLLA_DIR/bin"

  echo "[Setup] Installing anchor engines into ${SCYLLA_DIR}/bin/ ..."

  # 1. Berserk
  if [ ! -x "$SCYLLA_DIR/bin/berserk" ]; then
    echo "  [Anchor] Building Berserk..."
    rm -rf "$anchors_dir/berserk"
    if git clone --depth 1 https://github.com/jhonnold/berserk.git "$anchors_dir/berserk" && \
       make -C "$anchors_dir/berserk/src" -j"$THREADS" ARCH=native 2>/dev/null || \
       make -C "$anchors_dir/berserk/src" -j"$THREADS"; then
      if [ -x "$anchors_dir/berserk/src/berserk" ]; then
        cp "$anchors_dir/berserk/src/berserk" "$SCYLLA_DIR/bin/berserk"
        chmod +x "$SCYLLA_DIR/bin/berserk"
      fi
    else
      echo "  [Anchor] WARNING: Berserk build failed; skipping."
    fi
  fi

  # 2. Ethereal
  if [ ! -x "$SCYLLA_DIR/bin/ethereal" ]; then
    echo "  [Anchor] Building Ethereal..."
    rm -rf "$anchors_dir/ethereal"
    if git clone --depth 1 https://github.com/AndyGrant/Ethereal.git "$anchors_dir/ethereal" && \
       make -C "$anchors_dir/ethereal/src" -j"$THREADS" 2>/dev/null; then
      if [ -x "$anchors_dir/ethereal/src/Ethereal" ]; then
        cp "$anchors_dir/ethereal/src/Ethereal" "$SCYLLA_DIR/bin/ethereal"
        chmod +x "$SCYLLA_DIR/bin/ethereal"
      elif [ -x "$anchors_dir/ethereal/src/ethereal" ]; then
        cp "$anchors_dir/ethereal/src/ethereal" "$SCYLLA_DIR/bin/ethereal"
        chmod +x "$SCYLLA_DIR/bin/ethereal"
      fi
    else
      echo "  [Anchor] WARNING: Ethereal build failed; skipping."
    fi
  fi

  # 3. RubiChess
  local rubi_nnue=""
  if [ ! -x "$SCYLLA_DIR/bin/rubichess" ]; then
    echo "  [Anchor] Building RubiChess..."
    rm -rf "$anchors_dir/rubichess"
    if git clone --depth 1 https://github.com/Matthies/RubiChess.git "$anchors_dir/rubichess" && \
       make -C "$anchors_dir/rubichess/src" -j"$THREADS" build ARCH=native 2>/dev/null || \
       make -C "$anchors_dir/rubichess/src" -j"$THREADS" build; then
      local rbin
      rbin="$(find "$anchors_dir/rubichess/src" -maxdepth 2 -type f -executable -name 'RubiChess*' 2>/dev/null | head -n1 || true)"
      if [ -n "$rbin" ]; then
        cp "$rbin" "$SCYLLA_DIR/bin/rubichess"
        chmod +x "$SCYLLA_DIR/bin/rubichess"
      fi
      rubi_nnue="$(find "$anchors_dir/rubichess/src" -maxdepth 2 -type f -name 'nn-*.nnue' 2>/dev/null | head -n1 || true)"
    else
      echo "  [Anchor] WARNING: RubiChess build failed; skipping."
    fi
  fi

  # Write Linux-compatible anchors.json with only successfully built anchors
  python3 - "$SCYLLA_DIR" "$rubi_nnue" <<'PY'
import json, os, sys
scylla_dir, rubi_nnue = sys.argv[1], sys.argv[2]
anchors = []
if os.access(os.path.join(scylla_dir, "bin/berserk"), os.X_OK):
    anchors.append({
        "name": "Berserk_Dev",
        "cmd": "./bin/berserk",
        "elo": 0,
        "options": {"MoveOverhead": "5"},
    })
if os.access(os.path.join(scylla_dir, "bin/ethereal"), os.X_OK):
    anchors.append({
        "name": "Ethereal_HCE",
        "cmd": "./bin/ethereal",
        "elo": 0,
        "options": {"MoveOverhead": "10"},
    })
if os.access(os.path.join(scylla_dir, "bin/rubichess"), os.X_OK):
    opts = {}
    if rubi_nnue and os.path.isfile(rubi_nnue):
        opts["NNUENetpath"] = rubi_nnue
    anchors.append({
        "name": "RubiChess_Dev",
        "cmd": "./bin/rubichess",
        "elo": 0,
        "options": opts,
    })
out_path = os.path.join(scylla_dir, "anchors.json")
with open(out_path, "w") as f:
    json.dump(anchors, f, indent=2)
print(f"[Setup] Wrote {out_path} with {len(anchors)} anchor(s): {[a['name'] for a in anchors]}")
PY
}

install_anchors

cd "$SCYLLA_DIR"
echo "[Build] Building bin/scylla and bin/arena..."
go build -o bin/scylla ./cmd/scylla
go build -o bin/arena ./cmd/arena

FASTCHESS_BIN="$(command -v fastchess || echo "$SCYLLA_DIR/bin/fastchess")"
ORDO_BIN="$(command -v ordo || echo "$SCYLLA_DIR/bin/ordo")"
STOCKFISH_BIN="$(command -v stockfish || true)"

# ------------------------------------------------------------------
# 1. UCI Smoke Test
# ------------------------------------------------------------------
echo "[Test 1/4] Running UCI smoke test on ${CANDIDATE_NET}..."
SMOKE_OUT="$(printf 'uci\nsetoption name EvalFile value %s\nisready\nposition startpos\ngo nodes 5000\nquit\n' "$CANDIDATE_NET" | ./bin/scylla)"
echo "$SMOKE_OUT" | grep -q "uciok"
echo "$SMOKE_OUT" | grep -q "readyok"
BESTMOVE="$(echo "$SMOKE_OUT" | grep '^bestmove ' | tail -n1 || true)"
if [ -z "$BESTMOVE" ]; then
  echo "ERROR: UCI smoke test did not return a bestmove"
  exit 1
fi
echo "[Test 1/4] Passed (${BESTMOVE})."

# ------------------------------------------------------------------
# 2. SPRT Gate (Fastest signal — gates Gauntlet & Round Robin)
# ------------------------------------------------------------------
SPRT_ELO0="${SPRT_ELO0:-0}"
SPRT_ELO1="${SPRT_ELO1:-10}"
echo "[Test 2/4] Running SPRT (concurrency=${THREADS}, tc=${TEST_TC}, elo=[${SPRT_ELO0}, ${SPRT_ELO1}], max-rounds=${SPRT_ROUNDS})..."
SPRT_OK=0
SPRT_OUT="$(./bin/arena sprt \
  -engine ./bin/scylla \
  -fastchess "$FASTCHESS_BIN" \
  -candidate "$CANDIDATE_NET" \
  -champion "$CHAMPION_NET" \
  -tc "$TEST_TC" \
  -elo0 "$SPRT_ELO0" -elo1 "$SPRT_ELO1" \
  -max-rounds "$SPRT_ROUNDS" \
  -concurrency "$THREADS" 2>&1 || true)"
echo "$SPRT_OUT" | tee "$LOGS_DIR/sprt-${RUN_ID}.txt"

if echo "$SPRT_OUT" | grep -qiE "verdict=(H1|PROMOTED|PASS)"; then
  SPRT_OK=1
  echo "[Test 2/4] SPRT PASSED."
else
  echo "[Test 2/4] SPRT did not promote (output above)."
fi

if [ "$SPRT_OK" != "1" ] && [ "$FORCE_ALL_TESTS" != "1" ]; then
  echo "[Gate] Skipping Gauntlet & Round Robin because SPRT did not pass. (Set --force-all-tests to override.)"
  upload_results "DONE"
  exit 0
fi

# ------------------------------------------------------------------
# 3. Gauntlet
# ------------------------------------------------------------------
if [ -n "$STOCKFISH_BIN" ] && [ -x "$ORDO_BIN" ]; then
  echo "[Test 3/4] Running Gauntlet (concurrency=${THREADS}, tc=${TEST_TC}, rounds=${GAUNTLET_ROUNDS})..."
  ./bin/arena gauntlet \
    -mode gauntlet \
    -engine ./bin/scylla \
    -stockfish "$STOCKFISH_BIN" \
    -fastchess "$FASTCHESS_BIN" \
    -ordo "$ORDO_BIN" \
    -nnue "$CANDIDATE_NET" \
    -tc "$TEST_TC" \
    -rounds "$GAUNTLET_ROUNDS" \
    -concurrency "$THREADS" 2>&1 | tee "$LOGS_DIR/gauntlet-${RUN_ID}.txt" || true

  # ------------------------------------------------------------------
  # 4. Round Robin
  # ------------------------------------------------------------------
  echo "[Test 4/4] Running Round Robin (concurrency=${THREADS}, tc=${TEST_TC}, rounds=${GAUNTLET_ROUNDS})..."
  ./bin/arena gauntlet \
    -mode round-robin \
    -engine ./bin/scylla \
    -stockfish "$STOCKFISH_BIN" \
    -fastchess "$FASTCHESS_BIN" \
    -ordo "$ORDO_BIN" \
    -nnue "$CANDIDATE_NET" \
    -tc "$TEST_TC" \
    -rounds "$GAUNTLET_ROUNDS" \
    -concurrency "$THREADS" 2>&1 | tee "$LOGS_DIR/roundrobin-${RUN_ID}.txt" || true
else
  echo "[Test 3/4 & 4/4] WARNING: stockfish or ordo not found on VM; running fastchess head-to-head Arena fallback."
  "$FASTCHESS_BIN" \
    -engine "name=challenger" "cmd=./bin/scylla" "option.EvalFile=${CANDIDATE_NET}" \
    -engine "name=champion" "cmd=./bin/scylla" "option.EvalFile=${CHAMPION_NET}" \
    -each "tc=${TEST_TC}" \
    -rounds "$GAUNTLET_ROUNDS" -games 2 -concurrency "$THREADS" \
    -pgnout "file=${LOGS_DIR}/arena-${RUN_ID}.pgn" 2>&1 | tee "$LOGS_DIR/arena-${RUN_ID}.txt" || true
fi

upload_results "DONE"
echo "[ALL DONE] Remote test suite completed."
