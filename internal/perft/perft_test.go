package perft

import (
	"testing"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
)

type perftCase struct {
	name   string
	fen    string
	counts []uint64 // index 0 = depth 1, index 1 = depth 2, ...
}

var canonicalPerftCases = []perftCase{
	{
		name:   "Pos1_Startpos",
		fen:    "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1",
		counts: []uint64{20, 400, 8902, 197281, 4865609},
	},
	{
		name:   "Pos2_Kiwipete",
		fen:    "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		counts: []uint64{48, 2039, 97862, 4085603},
	},
	{
		name:   "Pos3_EP_Pins",
		fen:    "8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		counts: []uint64{14, 191, 2812, 43238, 674624},
	},
	{
		name:   "Pos4_Promotions_Mirrored",
		fen:    "r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
		counts: []uint64{6, 264, 9467, 422333},
	},
	{
		name:   "Pos5_CPW",
		fen:    "rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8",
		counts: []uint64{44, 1486, 62379, 2103487},
	},
	{
		name:   "Pos6_CPW",
		fen:    "r4rk1/1pp1qppp/p1np1n2/2b1p1B1/2B1P1b1/P1NP1N2/1PP1QPPP/R4RK1 w - - 0 10",
		counts: []uint64{46, 2079, 89890, 3894594},
	},
}

func TestPerftCanonicalSuite(t *testing.T) {
	for _, tc := range canonicalPerftCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			pos := board.NewPosition()
			if err := pos.LoadFEN(tc.fen); err != nil {
				t.Fatalf("LoadFEN(%q) failed: %v", tc.fen, err)
			}
			initFEN := pos.FEN()
			initHash := pos.Hash()

			for i, expected := range tc.counts {
				depth := i + 1
				got := Perft(pos, depth)
				if got != expected {
					t.Fatalf("%s depth %d: got %d nodes, want %d", tc.name, depth, got, expected)
				}
				if pos.FEN() != initFEN {
					t.Fatalf("%s depth %d: FEN mutated: got %q, want %q", tc.name, depth, pos.FEN(), initFEN)
				}
				if pos.Hash() != initHash {
					t.Fatalf("%s depth %d: Hash mutated: got %#x, want %#x", tc.name, depth, pos.Hash(), initHash)
				}
			}
		})
	}
}

func TestPerftZobristHashAuditDepth3(t *testing.T) {
	for _, tc := range canonicalPerftCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			pos := board.NewPosition()
			if err := pos.LoadFEN(tc.fen); err != nil {
				t.Fatalf("LoadFEN(%q) failed: %v", tc.fen, err)
			}
			initFEN := pos.FEN()
			initHash := pos.Hash()

			nodes := hashAuditWalk(t, pos, 3)
			if nodes != tc.counts[2] {
				t.Fatalf("%s depth 3 hash audit: got %d nodes, want %d", tc.name, nodes, tc.counts[2])
			}
			if pos.FEN() != initFEN {
				t.Fatalf("%s hash audit: FEN mutated: got %q, want %q", tc.name, pos.FEN(), initFEN)
			}
			if pos.Hash() != initHash {
				t.Fatalf("%s hash audit: Hash mutated: got %#x, want %#x", tc.name, pos.Hash(), initHash)
			}
		})
	}
}

func hashAuditWalk(t *testing.T, pos *board.Position, depth int) uint64 {
	t.Helper()
	if got, want := pos.Hash(), pos.ComputeHash(); got != want {
		t.Fatalf("Zobrist hash mismatch at FEN %q: pos.Hash()=%#x != ComputeHash()=%#x", pos.FEN(), got, want)
	}
	if depth == 0 {
		return 1
	}

	var list board.MoveList
	movegen.GenerateAll(pos, &list)
	var nodes uint64
	for i := 0; i < list.Count; i++ {
		m := list.Moves[i]
		if pos.MakeMove(m) {
			nodes += hashAuditWalk(t, pos, depth-1)
			pos.UnmakeMove(m)
		}
	}
	return nodes
}

func TestDivideAndUseNNUERestore(t *testing.T) {
	pos := board.NewPosition()
	if err := pos.LoadFEN(canonicalPerftCases[1].fen); err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}
	pos.UseNNUE = true
	initFEN := pos.FEN()
	initHash := pos.Hash()

	entries, count, total := Divide(pos, 3)
	if !pos.UseNNUE {
		t.Fatalf("Divide did not restore pos.UseNNUE=true")
	}
	if count != int(canonicalPerftCases[1].counts[0]) {
		t.Fatalf("Divide root move count: got %d, want %d", count, canonicalPerftCases[1].counts[0])
	}
	var sum uint64
	for i := 0; i < count; i++ {
		if entries[i].Move == board.NoMove {
			t.Fatalf("Divide entry %d has NoMove", i)
		}
		sum += entries[i].Nodes
	}
	if sum != total || total != canonicalPerftCases[1].counts[2] {
		t.Fatalf("Divide total mismatch: sum=%d total=%d want=%d", sum, total, canonicalPerftCases[1].counts[2])
	}
	if pos.FEN() != initFEN || pos.Hash() != initHash {
		t.Fatalf("Divide mutated position state")
	}

	if got := Perft(pos, 0); got != 1 {
		t.Fatalf("Perft(pos, 0) = %d, want 1", got)
	}
	if !pos.UseNNUE {
		t.Fatalf("Perft(pos, 0) did not preserve pos.UseNNUE=true")
	}
}
