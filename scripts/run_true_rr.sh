#!/usr/bin/env bash
set -euo pipefail

mkdir -p logs/pgn

echo "=========================================================="
echo " Starting 1-Round (156 Games) True Multi-Variant RR       "
echo "=========================================================="

./bin/fastchess \
  -tournament roundrobin \
  -rounds 1 \
  -games 2 \
  -concurrency 8 \
  -openings file=books/openings_balanced.epd format=epd order=random \
  -each tc=2+0.05 option.Hash=16 \
  -engine cmd=./bin/scylla name=Scylla_HCE option.UseNNUE=false \
  -engine cmd=./bin/scylla name=Scylla_v1_gen1 option.EvalFile=nets/v1-gen1.nnue \
  -engine cmd=./bin/scylla name=Scylla_v1_gen2.1 option.EvalFile=nets/scylla-v1-gen2.1.nnue \
  -engine cmd=./bin/scylla name=Scylla_v2_gen2.1 option.EvalFile=nets/scylla-v2-gen2.1.nnue \
  -engine cmd=./bin/scylla name=Scylla_v3_gen3 option.EvalFile=nets/scylla-v3-gen3.nnue \
  -engine cmd=./bin/scylla name=Scylla_v3_gen4 option.EvalFile=nets/scylla-v3-gen4.nnue \
  -engine cmd=./bin/scylla name=Scylla_v3_gen4c option.EvalFile=nets/scylla-v3-gen4c.nnue \
  -engine cmd=./bin/scylla name=Scylla_v3_Champion option.EvalFile=nets/champion.nnue \
  -engine cmd=./bin/ethereal name=Ethereal_HCE option.MoveOverhead=50 \
  -engine cmd=./bin/rubichess name=RubiChess_Dev option.MoveOverhead=50 option.NNUENetpath=/Users/sushantpardhi/Desktop/Scylla/third_party/engines/rubichess/src/nn-843a8e0936-20261017.nnue \
  -engine cmd=./bin/berserk name=Berserk_Dev option.MoveOverhead=50 \
  -engine cmd=/opt/homebrew/bin/stockfish name=SF_3100 option.UCI_LimitStrength=true option.UCI_Elo=3100 option.MoveOverhead=50 \
  -engine cmd=/opt/homebrew/bin/stockfish name=SF_Full option.MoveOverhead=50 \
  -pgnout file=logs/pgn/true_rr_1round.pgn

echo "=========================================================="
echo " Tournament Finished. Running Ordo Rating Calculation     "
echo "=========================================================="

./bin/ordo \
  -p logs/pgn/true_rr_1round.pgn \
  -a 3100 \
  -A SF_3100 \
  -W -D \
  -c logs/ordo_true_rr_1round.csv \
  -o logs/ordo_true_rr_1round.txt \
  -j logs/ordo_true_rr_1round_matrix.txt

echo "Done!"
