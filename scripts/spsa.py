#!/usr/bin/env python3
"""Lightweight local SPSA tuner for Scylla search parameters using fastchess.

Example (smoke test):
  python3 scripts/spsa.py --engine ./bin/scylla --eval nets/scylla-gen4.nnue \
    --iterations 1 --games 4 --tc nodes=10000 --concurrency 2

Example (real tuning run):
  python3 scripts/spsa.py --engine ./bin/scylla --eval nets/scylla-gen4.nnue \
    --iterations 200 --games 20 --tc 4+0.04 --concurrency 4 --out logs/spsa_state.json
"""
import argparse
import json
import math
import os
import random
import re
import subprocess
import sys
from typing import Dict, Tuple

SCORE_RE = re.compile(r"Points:\s*([0-9.]+)\s*\(([0-9.]+)\s*%\)")
WDL_RE = re.compile(r"Wins:\s*(\d+),\s*Losses:\s*(\d+),\s*Draws:\s*(\d+)")


def clamp(v: float, lo: float, hi: float) -> float:
    return max(lo, min(hi, v))


def parse_match_result(output: str) -> Tuple[int, int, int]:
    matches = WDL_RE.findall(output)
    if not matches:
        raise RuntimeError(f"Could not parse fastchess W/L/D output:\n{output[-1000:]}")
    w, l, d = matches[-1]
    return int(w), int(l), int(d)


def run_fastchess_pair(
    fastchess: str,
    engine: str,
    eval_file: str,
    book: str,
    tc: str,
    games: int,
    concurrency: int,
    hash_mb: int,
    plus_params: Dict[str, int],
    minus_params: Dict[str, int],
) -> Tuple[int, int, int]:
    rounds = max(1, games // 2)
    cmd = [
        fastchess,
        "-engine", f"cmd={engine}", "name=Plus",
        f"option.Hash={hash_mb}", "option.Threads=1",
        "option.UseNNUE=true", f"option.EvalFile={eval_file}",
    ]
    for k, v in plus_params.items():
        cmd.append(f"option.{k}={v}")

    cmd += [
        "-engine", f"cmd={engine}", "name=Minus",
        f"option.Hash={hash_mb}", "option.Threads=1",
        "option.UseNNUE=true", f"option.EvalFile={eval_file}",
    ]
    for k, v in minus_params.items():
        cmd.append(f"option.{k}={v}")

    tc_arg = tc if tc.startswith(("nodes=", "tc=")) else f"tc={tc}"
    each_args = ["-each", "st=60", tc_arg] if tc_arg.startswith("nodes=") else ["-each", tc_arg]
    cmd += [
        "-openings", f"file={book}", "format=epd", "order=random",
        "-games", "2", "-rounds", str(rounds), "-repeat",
        *each_args,
        "-concurrency", str(concurrency),
        "-recover",
    ]
    proc = subprocess.run(cmd, capture_output=True, text=True, check=False)
    combined = proc.stdout + "\n" + proc.stderr
    if proc.returncode != 0:
        raise RuntimeError(f"fastchess exited {proc.returncode}:\n{combined[-1200:]}")
    return parse_match_result(combined)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--params", default="scripts/spsa_params.json")
    ap.add_argument("--engine", default="./bin/scylla")
    ap.add_argument("--fastchess", default="./bin/fastchess")
    ap.add_argument("--eval", default="nets/scylla-gen4.nnue")
    ap.add_argument("--book", default="books/openings.epd")
    ap.add_argument("--tc", default="4+0.04")
    ap.add_argument("--iterations", type=int, default=100)
    ap.add_argument("--games", type=int, default=20, help="Even number of games per iteration")
    ap.add_argument("--concurrency", type=int, default=4)
    ap.add_argument("--hash-mb", type=int, default=32)
    ap.add_argument("--seed", type=int, default=20261224)
    ap.add_argument("--alpha", type=float, default=0.602)
    ap.add_argument("--gamma", type=float, default=0.101)
    ap.add_argument("--out", default="logs/spsa_state.json")
    ap.add_argument("--resume", default="", help="Optional state JSON to resume theta and iteration from")
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args()

    with open(args.params, "r", encoding="utf-8") as f:
        spec = json.load(f)

    rng = random.Random(args.seed)
    theta = {k: float(v["value"]) for k, v in spec.items()}
    start_iter = 1
    if args.resume and os.path.isfile(args.resume):
        with open(args.resume, "r", encoding="utf-8") as rf:
            st = json.load(rf)
        if "theta" in st:
            for k in spec:
                if k in st["theta"]:
                    theta[k] = float(st["theta"][k])
        if "iteration" in st:
            start_iter = int(st["iteration"]) + 1
        print(f"Resuming SPSA from {args.resume} at iteration {start_iter}", flush=True)
        for _ in range(1, start_iter):
            for _k in spec:
                rng.choice((-1.0, 1.0))
    total_iters = max(1, args.iterations)
    A = 0.1 * total_iters

    # Precompute SPSA schedule constants matching Fishtest/OpenBench conventions.
    c_k_const = {}
    a_k_const = {}
    for k, v in spec.items():
        c_end = float(v["c_end"])
        r_end = float(v["r_end"])
        c_val = c_end * (total_iters ** args.gamma)
        a_val = r_end * (c_end ** 2) * ((A + total_iters) ** args.alpha)
        c_k_const[k] = c_val
        a_k_const[k] = a_val

    if args.dry_run:
        print(f"Loaded {len(spec)} tunable parameters from {args.params}")
        for k in spec:
            print(f"  {k}: value={spec[k]['value']} [{spec[k]['min']}, {spec[k]['max']}] c_end={spec[k]['c_end']}")
        return 0

    for it in range(start_iter, total_iters + 1):
        delta = {k: rng.choice((-1.0, 1.0)) for k in spec}
        plus_p = {}
        minus_p = {}
        c_cur = {}
        for k, v in spec.items():
            ck = c_k_const[k] / (it ** args.gamma)
            c_cur[k] = ck
            plus_p[k] = int(round(clamp(theta[k] + ck * delta[k], v["min"], v["max"])))
            minus_p[k] = int(round(clamp(theta[k] - ck * delta[k], v["min"], v["max"])))

        w, l, d = run_fastchess_pair(
            args.fastchess, args.engine, args.eval, args.book,
            args.tc, args.games, args.concurrency, args.hash_mb,
            plus_p, minus_p,
        )
        # Signed result difference in [-1, 1] scaled by total games
        diff = (w - l) / max(1, w + l + d)

        for k, v in spec.items():
            ak = a_k_const[k] / ((A + it) ** args.alpha)
            step = ak * diff / max(1e-9, c_cur[k]) * delta[k]
            theta[k] = clamp(theta[k] + step, v["min"], v["max"])

        rounded = {k: int(round(val)) for k, val in theta.items()}
        print(f"[iter {it}/{total_iters}] W={w} L={l} D={d} diff={diff:+.3f} params={rounded}", flush=True)

        parent = os.path.dirname(args.out)
        if parent:
            os.makedirs(parent, exist_ok=True)
        with open(args.out, "w", encoding="utf-8") as f:
            json.dump({"iteration": it, "theta": theta, "rounded": rounded}, f, indent=2)

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
