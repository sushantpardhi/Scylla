#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${REPO_ROOT}"

STOCKFISH_BIN="${STOCKFISH_BIN:-stockfish}"
while [ $# -gt 0 ]; do
    case "$1" in
        --stockfish-bin)
            if [ $# -lt 2 ]; then
                echo "error: --stockfish-bin requires a path or command name" >&2
                exit 1
            fi
            STOCKFISH_BIN="$2"
            shift 2
            ;;
        --help|-h)
            echo "Usage: $0 [--stockfish-bin <path>]"
            exit 0
            ;;
        *)
            echo "error: unknown argument: $1" >&2
            exit 1
            ;;
    esac
done

detect_jobs() {
    if command -v nproc >/dev/null 2>&1; then
        nproc
    elif command -v sysctl >/dev/null 2>&1; then
        sysctl -n hw.ncpu 2>/dev/null || echo 4
    else
        echo 4
    fi
}
JOBS="$(detect_jobs)"

echo "[1/7] Creating project directories..."
mkdir -p bin books nets/archive data logs/pgn

echo "[2/7] Building Scylla Go binaries..."
go build -o ./bin/scylla ./cmd/scylla
go build -o ./bin/datagen ./cmd/datagen
if [ -d "./cmd/arena" ]; then
    go build -o ./bin/arena ./cmd/arena
else
    echo "  skipping ./bin/arena (cmd/arena not yet created)"
fi

echo "[3/7] Checking fastchess..."
FASTCHESS_BIN=""
if command -v fastchess >/dev/null 2>&1; then
    FASTCHESS_BIN="$(command -v fastchess)"
elif [ -x "./bin/fastchess" ]; then
    FASTCHESS_BIN="./bin/fastchess"
else
    echo "  fastchess not found; building from source into ./bin/fastchess..."
    FC_TMP="/tmp/fastchess_build"
    rm -rf "${FC_TMP}"
    if ! git clone --branch v1.4.0 --depth 1 https://github.com/Disservin/fastchess.git "${FC_TMP}" 2>/dev/null; then
        echo "  tag v1.4.0 unavailable; cloning default branch..."
        rm -rf "${FC_TMP}"
        git clone --depth 1 https://github.com/Disservin/fastchess.git "${FC_TMP}"
    fi
    if ! make -C "${FC_TMP}" -j"${JOBS}"; then
        echo "  build failed on cloned revision; retrying latest default branch..."
        rm -rf "${FC_TMP}"
        git clone --depth 1 https://github.com/Disservin/fastchess.git "${FC_TMP}"
        make -C "${FC_TMP}" -j"${JOBS}"
    fi
    if [ -x "${FC_TMP}/fastchess" ]; then
        cp "${FC_TMP}/fastchess" ./bin/fastchess
    elif [ -x "${FC_TMP}/build/fastchess" ]; then
        cp "${FC_TMP}/build/fastchess" ./bin/fastchess
    else
        echo "error: fastchess binary not found after build in ${FC_TMP}" >&2
        exit 1
    fi
    chmod +x ./bin/fastchess
    rm -rf "${FC_TMP}"
    FASTCHESS_BIN="./bin/fastchess"
fi
echo "  using fastchess: ${FASTCHESS_BIN}"
"${FASTCHESS_BIN}" --version

echo "[4/7] Checking ordo..."
ORDO_BIN=""
if command -v ordo >/dev/null 2>&1; then
    ORDO_BIN="$(command -v ordo)"
elif [ -x "./bin/ordo" ]; then
    ORDO_BIN="./bin/ordo"
else
    echo "  ordo not found; building from source into ./bin/ordo..."
    ORDO_TMP="/tmp/ordo_build"
    rm -rf "${ORDO_TMP}"
    git clone --depth 1 https://github.com/michiguel/Ordo.git "${ORDO_TMP}"
    if [ "$(uname -s)" = "Darwin" ]; then
        make -C "${ORDO_TMP}" -j"${JOBS}" \
            CFLAGS="-DNDEBUG -DMY_SEMAPHORES -DNSPINLOCKS -flto -I myopt -I sysport" \
            WARN="-Wall -Wextra"
    else
        make -C "${ORDO_TMP}" -j"${JOBS}"
    fi
    if [ -x "${ORDO_TMP}/ordo" ]; then
        cp "${ORDO_TMP}/ordo" ./bin/ordo
    else
        echo "error: ordo binary not found after build in ${ORDO_TMP}" >&2
        exit 1
    fi
    chmod +x ./bin/ordo
    rm -rf "${ORDO_TMP}"
    ORDO_BIN="./bin/ordo"
fi
echo "  using ordo: ${ORDO_BIN}"
"${ORDO_BIN}" -v

echo "[5/7] Verifying stockfish..."
RESOLVED_SF=""
if [ -x "${STOCKFISH_BIN}" ]; then
    RESOLVED_SF="${STOCKFISH_BIN}"
elif command -v "${STOCKFISH_BIN}" >/dev/null 2>&1; then
    RESOLVED_SF="$(command -v "${STOCKFISH_BIN}")"
else
    for candidate in /opt/homebrew/bin/stockfish /usr/local/bin/stockfish /usr/games/stockfish /usr/bin/stockfish; do
        if [ -x "${candidate}" ]; then
            RESOLVED_SF="${candidate}"
            break
        fi
    done
fi
if [ -z "${RESOLVED_SF}" ]; then
    echo "error: stockfish not found (install stockfish or pass --stockfish-bin <path>)" >&2
    exit 1
fi
echo "  using stockfish: ${RESOLVED_SF}"

echo "[6/7] Checking Python trainer virtualenv..."
if [ ! -x "trainer/.venv/bin/python" ]; then
    python3 -m venv trainer/.venv
fi
if ! trainer/.venv/bin/python -c "import numpy, torch" >/dev/null 2>&1; then
    trainer/.venv/bin/pip install --upgrade pip
    trainer/.venv/bin/pip install -r trainer/requirements.txt
else
    echo "  trainer/.venv already has numpy and torch installed"
fi

echo "[7/7] Checking opening book books/openings.epd..."
if [ ! -s "books/openings.epd" ]; then
    go run ./scripts/gen_openings.go --out books/openings.epd --count 2500 --seed 20261222
else
    echo "  books/openings.epd already exists ($(wc -l < books/openings.epd | tr -d ' ') openings)"
fi

echo "Setup complete."
