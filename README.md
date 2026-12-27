# Scylla

Scylla is an open-source UCI chess engine written in pure Go with an embedded NNUE evaluation network.

## Strength

- **~3465 CCRL Blitz (1 CPU)**

## Downloads

Prebuilt 64-bit binaries for Windows, Linux, and macOS are available on the [Releases](https://github.com/sushantpardhi/Scylla/releases) page.

- **Windows (`x86_64`)**: `scylla-windows-x64-avx2.exe` (recommended) or `scylla-windows-x64.exe` (baseline)
- **Linux (`x86_64`)**: `scylla-linux-x64-avx2` (recommended) or `scylla-linux-x64` (baseline)
- **macOS**: `scylla-macos-arm64` (Apple Silicon) or `scylla-macos-x64` (Intel)

## Building from Source

Requires Go 1.21+ (`CGO_ENABLED=0`):

```bash
go build -trimpath -ldflags="-s -w" -o scylla ./cmd/scylla
```

## UCI Options

| Option | Description | Default |
| --- | --- | --- |
| `Hash` | Transposition table size in MB | — |
| `Threads` | Number of search threads | — |
| `Move Overhead` | Time management overhead in ms | — |
| `UseNNUE` | Enable NNUE evaluation (embedded network) | `true` |
| `OwnBook` | Use internal opening book | `false` |

## Project Structure

- `cmd/scylla` — UCI engine entry point
- `cmd/arena`, `cmd/datagen`, `cmd/wasm` — Arena, data generation, and WebAssembly targets
- `internal/` — Board representation, move generation, search, transposition table, NNUE, and UCI
- `nets/` — Embedded and archived NNUE networks
- `books/` — Opening books
- `trainer/` — NNUE training pipeline
- `web/` — Web UI

## License

[MIT](LICENSE)
