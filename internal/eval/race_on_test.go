//go:build race

package eval

// Under -race, Go's instrumentation adds ~30-50x overhead to the inner 256-wide
// int16 accumulator Refresh loop. Depth 3 across all 6 Perft positions still
// verifies every move type and concurrent read-only access to *nnue.Network in
// seconds, while non-race runs execute the exhaustive depth-4 (11M-node) walk.
const parityWalkDepth = 3
