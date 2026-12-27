package book

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
)

func encodePolyglotMove(from, to board.Square, promo int) uint16 {
	return uint16(to.File()) |
		(uint16(to.Rank()) << 3) |
		(uint16(from.File()) << 6) |
		(uint16(from.Rank()) << 9) |
		(uint16(promo) << 12)
}

func writeBookFile(t *testing.T, entries []Entry) string {
	t.Helper()
	buf := make([]byte, len(entries)*entrySize)
	for i, e := range entries {
		off := i * entrySize
		binary.BigEndian.PutUint64(buf[off:off+8], e.Key)
		binary.BigEndian.PutUint16(buf[off+8:off+10], e.Move)
		binary.BigEndian.PutUint16(buf[off+10:off+12], e.Weight)
		binary.BigEndian.PutUint32(buf[off+12:off+16], e.Learn)
	}
	path := filepath.Join(t.TempDir(), "test.bin")
	if err := os.WriteFile(path, buf, 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	return path
}

func positionFromMoves(t *testing.T, uciMoves ...string) *board.Position {
	t.Helper()
	pos := board.NewPosition()
	for _, s := range uciMoves {
		m, ok := movegen.ParseUCIMove(pos, s)
		if !ok || !pos.MakeMove(m) {
			t.Fatalf("failed to play move %s", s)
		}
	}
	return pos
}

func TestPolyglotZobristKnownHashes(t *testing.T) {
	cases := []struct {
		name string
		fen  string
		want uint64
	}{
		{
			name: "startpos",
			fen:  board.StartFEN,
			want: 0x463b96181691fc9c,
		},
		{
			name: "after_e4",
			fen:  "rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 1",
			want: 0x823c9b50fd114196,
		},
		{
			name: "ep_capturable_white",
			fen:  "rnbqkbnr/ppp1p1pp/8/3pPp2/8/8/PPPP1PPP/RNBQKBNR w KQkq f6 0 3",
			want: 0x22a48b5a8e47ff78,
		},
		{
			name: "ep_not_capturable_c6",
			fen:  "rnbqkbnr/pp2pppp/8/2ppP3/8/8/PPPP1PPP/RNBQKBNR w KQkq c6 0 3",
			want: 0x805e7e179a9c22a9,
		},
		{
			name: "ep_dash_matches_non_capturable",
			fen:  "rnbqkbnr/pp2pppp/8/2ppP3/8/8/PPPP1PPP/RNBQKBNR w KQkq - 0 3",
			want: 0x805e7e179a9c22a9,
		},
		{
			name: "ep_pinned_still_hashed",
			fen:  "4k3/8/8/3pP3/8/8/8/4K2r w - d6 0 1",
			want: 0x4f98fd233c542c7e,
		},
		{
			name: "ep_capturable_black_e3",
			fen:  "rnbqkbnr/ppp1pppp/8/8/3pP3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 2",
			want: 0x2a0a96f4a72767de,
		},
		{
			name: "no_castling_startpos",
			fen:  "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w - - 0 1",
			want: 0x3d01bbb3c1105375,
		},
		{
			name: "white_oo_only",
			fen:  "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w K - 0 1",
			want: 0x0cd6a67da5a29065,
		},
		{
			name: "ruy_lopez",
			fen:  "r1bqkbnr/pppp1ppp/2n5/1B2p3/4P3/5N2/PPPP1PPP/RNBQK2R b KQkq - 3 3",
			want: 0x4b1376a17217ee1d,
		},
		{
			name: "sicilian",
			fen:  "rnbqkbnr/pp1ppppp/8/2p5/4P3/8/PPPP1PPP/RNBQKBNR w KQkq c6 0 2",
			want: 0x644d4afe02564aeb,
		},
		{
			name: "queens_gambit",
			fen:  "rnbqkbnr/ppp1pppp/8/3p4/2PP4/8/PP2PPPP/RNBQKBNR b KQkq c3 0 2",
			want: 0x8a470482d88334ff,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var pos board.Position
			if err := pos.LoadFEN(tc.fen); err != nil {
				t.Fatalf("LoadFEN(%q) failed: %v", tc.fen, err)
			}
			got := Hash(&pos)
			if got != tc.want {
				t.Fatalf("Hash(%s) = 0x%016x, want 0x%016x", tc.name, got, tc.want)
			}
		})
	}

	// Verify MakeMove path agrees with LoadFEN hash after 1.e4.
	posAfterE4 := positionFromMoves(t, "e2e4")
	if got := Hash(posAfterE4); got != 0x823c9b50fd114196 {
		t.Fatalf("Hash after MakeMove(e2e4) = 0x%016x, want 0x823c9b50fd114196", got)
	}
}

func TestDecodeCastlingAndPromotions(t *testing.T) {
	t.Run("white_castling", func(t *testing.T) {
		var pos board.Position
		if err := pos.LoadFEN("r3k2r/8/8/8/8/8/8/R3K2R w KQkq - 0 1"); err != nil {
			t.Fatal(err)
		}
		mv, ok := DecodeMove(&pos, encodePolyglotMove(board.E1, board.H1, 0))
		if !ok || mv.UCI() != "e1g1" || !mv.IsCastle() {
			t.Fatalf("expected e1g1 castle, got ok=%v mv=%s castle=%v", ok, mv.UCI(), mv.IsCastle())
		}
		mv, ok = DecodeMove(&pos, encodePolyglotMove(board.E1, board.A1, 0))
		if !ok || mv.UCI() != "e1c1" || !mv.IsCastle() {
			t.Fatalf("expected e1c1 castle, got ok=%v mv=%s castle=%v", ok, mv.UCI(), mv.IsCastle())
		}
	})

	t.Run("black_castling", func(t *testing.T) {
		var pos board.Position
		if err := pos.LoadFEN("r3k2r/8/8/8/8/8/8/R3K2R b KQkq - 0 1"); err != nil {
			t.Fatal(err)
		}
		mv, ok := DecodeMove(&pos, encodePolyglotMove(board.E8, board.H8, 0))
		if !ok || mv.UCI() != "e8g8" || !mv.IsCastle() {
			t.Fatalf("expected e8g8 castle, got ok=%v mv=%s castle=%v", ok, mv.UCI(), mv.IsCastle())
		}
		mv, ok = DecodeMove(&pos, encodePolyglotMove(board.E8, board.A8, 0))
		if !ok || mv.UCI() != "e8c8" || !mv.IsCastle() {
			t.Fatalf("expected e8c8 castle, got ok=%v mv=%s castle=%v", ok, mv.UCI(), mv.IsCastle())
		}
	})

	t.Run("promotions", func(t *testing.T) {
		var pos board.Position
		if err := pos.LoadFEN("k2r4/4P3/8/8/8/8/8/4K3 w - - 0 1"); err != nil {
			t.Fatal(err)
		}
		wants := []struct {
			promo int
			uci   string
		}{
			{1, "e7e8n"},
			{2, "e7e8b"},
			{3, "e7e8r"},
			{4, "e7e8q"},
		}
		for _, w := range wants {
			mv, ok := DecodeMove(&pos, encodePolyglotMove(board.E7, board.E8, w.promo))
			if !ok || mv.UCI() != w.uci || !mv.IsPromotion() {
				t.Fatalf("promo %d: got ok=%v mv=%s, want %s", w.promo, ok, mv.UCI(), w.uci)
			}
		}
		// Capture promotion e7xd8=Q
		mv, ok := DecodeMove(&pos, encodePolyglotMove(board.E7, board.D8, 4))
		if !ok || mv.UCI() != "e7d8q" || !mv.IsCapture() || !mv.IsPromotion() {
			t.Fatalf("capture promo: got ok=%v mv=%s", ok, mv.UCI())
		}
		// Invalid promo code rejected
		if _, ok := DecodeMove(&pos, encodePolyglotMove(board.E7, board.E8, 5)); ok {
			t.Fatal("expected invalid promo code 5 to be rejected")
		}
	})
}

func TestBookBinarySearchSelectionAndLegalityFilter(t *testing.T) {
	pos := board.NewPosition()
	startHash := Hash(pos)

	entries := []Entry{
		// Deliberately include smaller and larger keys, unsorted, zero-weight, and illegal moves.
		{Key: startHash + 99, Move: encodePolyglotMove(board.D2, board.D4, 0), Weight: 500},
		{Key: startHash, Move: encodePolyglotMove(board.E1, board.E5, 0), Weight: 9999}, // illegal king teleport
		{Key: startHash, Move: encodePolyglotMove(board.C2, board.C4, 0), Weight: 0},    // zero weight ignored
		{Key: startHash, Move: encodePolyglotMove(board.D2, board.D4, 0), Weight: 30},
		{Key: startHash, Move: encodePolyglotMove(board.E2, board.E4, 0), Weight: 100},
		{Key: startHash - 5, Move: encodePolyglotMove(board.A2, board.A4, 0), Weight: 100},
	}

	path := writeBookFile(t, entries)
	b, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile failed: %v", err)
	}
	defer b.Close()

	if b.Len() != len(entries) {
		t.Fatalf("Len() = %d, want %d", b.Len(), len(entries))
	}

	// Deterministic best move skips illegal e1e5 and selects highest-weight legal e2e4.
	mv, weight, ok := b.ProbeWithWeight(pos, true)
	if !ok || mv.UCI() != "e2e4" || weight != 100 {
		t.Fatalf("best move probe: got ok=%v mv=%s weight=%d, want e2e4 (100)", ok, mv.UCI(), weight)
	}

	// Weighted-random selection should only ever return e2e4 or d2d4, and see both over many draws.
	seen := map[string]int{}
	for i := 0; i < 400; i++ {
		m, ok := b.Probe(pos, false)
		if !ok {
			t.Fatal("weighted probe unexpectedly returned false")
		}
		uci := m.UCI()
		if uci != "e2e4" && uci != "d2d4" {
			t.Fatalf("unexpected move %q from weighted probe", uci)
		}
		seen[uci]++
	}
	if seen["e2e4"] == 0 || seen["d2d4"] == 0 {
		t.Fatalf("expected weighted probe to sample both legal moves, got %v", seen)
	}

	// Close makes future probes return false cleanly.
	b.Close()
	if _, ok := b.Probe(pos, true); ok {
		t.Fatal("expected Probe after Close to return false")
	}
}

func TestLoadFileErrors(t *testing.T) {
	if _, err := LoadFile(""); err == nil {
		t.Fatal("expected error for empty path")
	}
	if _, err := LoadFile(filepath.Join(t.TempDir(), "does-not-exist.bin")); err == nil {
		t.Fatal("expected error for missing file")
	}

	empty := filepath.Join(t.TempDir(), "empty.bin")
	if err := os.WriteFile(empty, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(empty); err == nil {
		t.Fatal("expected error for 0-byte book file")
	}

	bad := filepath.Join(t.TempDir(), "bad.bin")
	if err := os.WriteFile(bad, make([]byte, 15), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(bad); err == nil {
		t.Fatal("expected error for book file size not divisible by 16")
	}
}

func TestProbeDownloadedOpeningBooks(t *testing.T) {
	books := []struct {
		path          string
		startBestWant string
	}{
		{path: filepath.Join("..", "..", "books", "gm2001.bin"), startBestWant: "e2e4"},
		{path: filepath.Join("..", "..", "books", "komodo.bin"), startBestWant: "e2e4"},
	}

	lines := []struct {
		name  string
		moves []string
	}{
		{name: "startpos", moves: nil},
		{name: "ruy_lopez", moves: []string{"e2e4", "e7e5", "g1f3", "b8c6", "f1b5"}},
		{name: "sicilian", moves: []string{"e2e4", "c7c5"}},
		{name: "queens_gambit", moves: []string{"d2d4", "d7d5", "c2c4"}},
	}

	for _, bk := range books {
		if _, err := os.Stat(bk.path); err != nil {
			t.Fatalf("expected downloaded book %s to exist: %v", bk.path, err)
		}
		b, err := LoadFile(bk.path)
		if err != nil {
			t.Fatalf("LoadFile(%s) failed: %v", bk.path, err)
		}
		defer b.Close()

		for _, line := range lines {
			pos := positionFromMoves(t, line.moves...)
			mv, wt, ok := b.ProbeWithWeight(pos, true)
			if !ok {
				t.Fatalf("%s: expected book hit for %s", bk.path, line.name)
			}
			if wt == 0 {
				t.Fatalf("%s: expected non-zero weight for %s", bk.path, line.name)
			}
			if _, legal := movegen.ParseUCIMove(pos, mv.UCI()); !legal {
				t.Fatalf("%s: book returned illegal move %s for %s", bk.path, mv.UCI(), line.name)
			}
			if line.name == "startpos" && mv.UCI() != bk.startBestWant {
				t.Fatalf("%s: startpos best move = %s, want %s", bk.path, mv.UCI(), bk.startBestWant)
			}
			t.Logf("%s [%s]: %s (weight=%d)", filepath.Base(bk.path), line.name, mv.UCI(), wt)
		}
	}
}
