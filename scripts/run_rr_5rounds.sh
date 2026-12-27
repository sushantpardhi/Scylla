#!/usr/bin/env bash
set -euo pipefail

mkdir -p logs/pgn

echo "========================================================"
echo " Starting 5-Round (780 Games) 13-Engine Round-Robin     "
echo "========================================================"

./bin/fastchess \
  -tournament roundrobin \
  -rounds 5 \
  -games 2 \
  -concurrency 8 \
  -openings file=books/openings_balanced.epd format=epd order=random \
  -each tc=2+0.05 option.Hash=16 \
  -engine cmd=./bin/scylla name=Scylla_HCE args="-hce" \
  -engine cmd=./bin/scylla name=Scylla_v1_gen1 args="-nnue nets/v1-gen1.nnue" \
  -engine cmd=./bin/scylla name=Scylla_v1_gen2.1 args="-nnue nets/scylla-v1-gen2.1.nnue" \
  -engine cmd=./bin/scylla name=Scylla_v2_gen2.1 args="-nnue nets/scylla-v2-gen2.1.nnue" \
  -engine cmd=./bin/scylla name=Scylla_v3_gen3 args="-nnue nets/scylla-v3-gen3.nnue" \
  -engine cmd=./bin/scylla name=Scylla_v3_gen4 args="-nnue nets/scylla-v3-gen4.nnue" \
  -engine cmd=./bin/scylla name=Scylla_v3_gen4c args="-nnue nets/scylla-v3-gen4c.nnue" \
  -engine cmd=./bin/scylla name=Scylla_v3_Champion args="-nnue nets/champion.nnue" \
  -engine cmd=./bin/ethereal name=Ethereal_HCE option.MoveOverhead=50 \
  -engine cmd=./bin/rubichess name=RubiChess_Dev option.MoveOverhead=50 option.NNUENetpath=/Users/sushantpardhi/Desktop/Scylla/third_party/engines/rubichess/src/nn-843a8e0936-20261017.nnue \
  -engine cmd=./bin/berserk name=Berserk_Dev option.MoveOverhead=50 \
  -engine cmd=/opt/homebrew/bin/stockfish name=SF_3100 option.UCI_LimitStrength=true option.UCI_Elo=3100 option.MoveOverhead=50 \
  -engine cmd=/opt/homebrew/bin/stockfish name=SF_Full option.MoveOverhead=50 \
  -pgnout file=logs/pgn/round_robin_5r_13e.pgn

echo "========================================================"
echo " Round-Robin Finished. Running Ordo Rating Calculation  "
echo "========================================================"

./bin/ordo \
  -p logs/pgn/round_robin_5r_13e.pgn \
  -a 3100 \
  -A SF_3100 \
  -W -D \
  -c logs/ordo_rr_5r_13e.csv \
  -o logs/ordo_rr_5r_13e.txt \
  -j logs/ordo_rr_5r_13e_matrix.txt

echo "Done!"
