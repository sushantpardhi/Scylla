# Scylla `bullet` Trainer (Rust + CUDA)

Matches Scylla's exact NNUE architecture:
- `(768 -> 256)x2 -> 1`, **SCReLU**, `QA=255`, `QB=64`, `SCALE=400`
- Final file size: **`394,788` bytes** (`SCYLLANN` v1 header + quantized weights)

## 1. Convert Scylla `.bin` shards to `bullet` format
```bash
python3 ./gcp/convert-to-bullet.py ./data/shard-002.bin ./data/bullet-shard-002.bin
```

## 2. Build & run on a CUDA GPU (`scylla-gpu-1` or Kaggle T4)
```bash
cd gcp/bullet-trainer
SCYLLA_BULLET_DATA=../../data/bullet-shard-002.bin \
SCYLLA_BULLET_OUT=./checkpoints \
SCYLLA_SUPERBATCHES=20 \
cargo run --release
```

## 3. Wrap output with Scylla's 32-byte `SCYLLANN` header
```bash
python3 export_to_scylla.py checkpoints/scylla-bullet-20/quantised.bin ../../nets/scylla-gen2.nnue
```
