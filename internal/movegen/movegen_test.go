package movegen

import (
	"testing"

	"github.com/sushantpardhi/scylla/internal/board"
)

func hasUCIMove(list *board.MoveList, uci string) bool {
	for i := 0; i < list.Count; i++ {
		if list.Moves[i].UCI() == uci {
			return true
		}
	}
	return false
}

func TestMoveGenStartposAndKiwipete(t *testing.T) {
	pos := board.NewPosition()
	var list board.MoveList

	GenerateLegal(pos, &list)
	if list.Count != 20 {
		t.Fatalf("StartFEN legal moves got %d, want 20", list.Count)
	}

	kiwipete := "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"
	if err := pos.LoadFEN(kiwipete); err != nil {
		t.Fatal(err)
	}
	GenerateLegal(pos, &list)
	if list.Count != 48 {
		t.Fatalf("Kiwipete legal moves got %d, want 48", list.Count)
	}
	if !hasUCIMove(&list, "e1g1") || !hasUCIMove(&list, "e1c1") {
		t.Fatalf("Kiwipete missing castling moves e1g1 or e1c1")
	}
}

func TestMoveGenPromotionsAndCaptures(t *testing.T) {
	pos := board.NewPosition()
	if err := pos.LoadFEN("1n2k3/P7/8/8/8/8/8/4K3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}

	var all board.MoveList
	GenerateLegal(pos, &all)
	wantAll := []string{"a7a8q", "a7a8r", "a7a8b", "a7a8n", "a7b8q", "a7b8r", "a7b8b", "a7b8n"}
	for _, uci := range wantAll {
		if !hasUCIMove(&all, uci) {
			t.Fatalf("GenerateLegal missing promotion %s", uci)
		}
	}

	var caps board.MoveList
	GenerateCaptures(pos, &caps)
	if !hasUCIMove(&caps, "a7a8q") || !hasUCIMove(&caps, "a7b8q") {
		t.Fatalf("GenerateCaptures missing queen promotions")
	}
	if hasUCIMove(&caps, "a7a8n") || hasUCIMove(&caps, "a7b8n") {
		t.Fatalf("GenerateCaptures should only emit queen promotions")
	}

	// Black promotions & EP
	if err := pos.LoadFEN("4k3/8/8/2pP4/8/8/p7/1R2K3 b - - 0 1"); err != nil {
		t.Fatal(err)
	}
	GenerateLegal(pos, &all)
	for _, uci := range []string{"a2a1q", "a2a1r", "a2a1b", "a2a1n", "a2b1q", "a2b1r", "a2b1b", "a2b1n"} {
		if !hasUCIMove(&all, uci) {
			t.Fatalf("GenerateLegal missing black promotion %s", uci)
		}
	}
}

func TestMoveGenQueensideCastlingAndEPPin(t *testing.T) {
	pos := board.NewPosition()
	var list board.MoveList

	// B1 attacked: e1c1 MUST be legal (Doc 6 #3)
	if err := pos.LoadFEN("4k3/8/8/8/8/8/1r6/R3K3 w Q - 0 1"); err != nil {
		t.Fatal(err)
	}
	GenerateLegal(pos, &list)
	if !hasUCIMove(&list, "e1c1") {
		t.Fatalf("e1c1 should be legal when only B1 is attacked")
	}

	// D1 attacked: e1c1 MUST be excluded
	if err := pos.LoadFEN("4k3/8/8/8/8/8/3r4/R3K3 w Q - 0 1"); err != nil {
		t.Fatal(err)
	}
	GenerateLegal(pos, &list)
	if hasUCIMove(&list, "e1c1") {
		t.Fatalf("e1c1 should be illegal when D1 is attacked")
	}

	// B1 occupied: e1c1 MUST be excluded
	if err := pos.LoadFEN("4k3/8/8/8/8/8/8/RN2K3 w Q - 0 1"); err != nil {
		t.Fatal(err)
	}
	GenerateLegal(pos, &list)
	if hasUCIMove(&list, "e1c1") {
		t.Fatalf("e1c1 should be illegal when B1 is occupied")
	}

	// Horizontal EP pin: b5c6 MUST be excluded from legal moves (Doc 6 #1)
	if err := pos.LoadFEN("8/8/8/KPp4r/8/8/8/4k3 w - c6 0 1"); err != nil {
		t.Fatal(err)
	}
	GenerateLegal(pos, &list)
	if hasUCIMove(&list, "b5c6") {
		t.Fatalf("b5c6 en passant should be excluded due to horizontal rook pin")
	}
}

func TestParseUCIMove(t *testing.T) {
	pos := board.NewPosition()
	m, ok := ParseUCIMove(pos, "e2e4")
	if !ok || m.Flags() != board.FlagDoublePawn || m.UCI() != "e2e4" {
		t.Fatalf("ParseUCIMove(e2e4) failed: ok=%v m=%v", ok, m.UCI())
	}
	if _, ok := ParseUCIMove(pos, "e2e5"); ok {
		t.Fatalf("ParseUCIMove accepted illegal e2e5")
	}
	if _, ok := ParseUCIMove(pos, "z9a1"); ok {
		t.Fatalf("ParseUCIMove accepted out-of-bounds coordinates")
	}

	if err := pos.LoadFEN("1n2k3/P7/8/8/8/8/8/4K3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	mp, ok := ParseUCIMove(pos, "a7b8n")
	if !ok || mp.Flags() != board.FlagPromoCaptureKnight {
		t.Fatalf("ParseUCIMove(a7b8n) failed: ok=%v flags=%d", ok, mp.Flags())
	}
}

func BenchmarkMoveGen(b *testing.B) {
	pos := board.NewPosition()
	if err := pos.LoadFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"); err != nil {
		b.Fatal(err)
	}
	var list board.MoveList
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		GenerateAll(pos, &list)
	}
}

func TestAttackersToAndSEE(t *testing.T) {
	pos := board.NewPosition()

	// 1. Winning capture: PxN undefended
	if err := pos.LoadFEN("4k3/8/8/3n4/4P3/8/8/4K3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	m, ok := ParseUCIMove(pos, "e4d5")
	if !ok {
		t.Fatal("missing e4d5")
	}
	if !SEEThreshold(pos, m, 0) || !SEEThreshold(pos, m, 320) || SEEThreshold(pos, m, 321) {
		t.Fatalf("PxN undefended SEE failed")
	}

	// 2. Losing capture: QxP defended by Pawn
	if err := pos.LoadFEN("4k3/8/2p5/3p4/8/3Q4/8/4K3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	m, ok = ParseUCIMove(pos, "d3d5")
	if !ok {
		t.Fatal("missing d3d5")
	}
	if SEEThreshold(pos, m, 0) {
		t.Fatalf("QxP defended by pawn should fail SEEThreshold(0)")
	}
	if !SEEThreshold(pos, m, -800) {
		t.Fatalf("QxP defended by pawn should pass SEEThreshold(-800)")
	}

	// 3. Equal trade: NxN defended by Knight
	if err := pos.LoadFEN("4k3/8/5n2/3n4/8/4N3/8/4K3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	m, ok = ParseUCIMove(pos, "e3d5")
	if !ok {
		t.Fatal("missing e3d5")
	}
	if !SEEThreshold(pos, m, 0) || SEEThreshold(pos, m, 1) {
		t.Fatalf("NxN defended by knight equal trade SEE failed")
	}

	// 4. X-ray Rook-behind-Rook battery
	if err := pos.LoadFEN("3rk3/8/8/3n4/8/8/3R4/3RK3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	m, ok = ParseUCIMove(pos, "d2d5")
	if !ok {
		t.Fatal("missing d2d5")
	}
	if !SEEThreshold(pos, m, 320) || SEEThreshold(pos, m, 321) {
		t.Fatalf("X-ray Rook-behind-Rook battery SEE failed")
	}

	// 5. En passant capture with X-ray discovery through captured pawn square (d5)
	if err := pos.LoadFEN("4k3/2p5/8/3pP3/8/8/8/3RK3 w - d6 0 1"); err != nil {
		t.Fatal(err)
	}
	m, ok = ParseUCIMove(pos, "e5d6")
	if !ok {
		t.Fatal("missing e5d6")
	}
	if !SEEThreshold(pos, m, 100) || SEEThreshold(pos, m, 101) {
		t.Fatalf("En passant with d-file X-ray SEE failed")
	}

	// 6. King illegal recapture into defended square vs legal recapture when undefended
	if err := pos.LoadFEN("8/8/4k3/3p4/8/8/6B1/3RK3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	m, ok = ParseUCIMove(pos, "d1d5")
	if !ok {
		t.Fatal("missing d1d5")
	}
	if !SEEThreshold(pos, m, 100) || SEEThreshold(pos, m, 101) {
		t.Fatalf("King illegal recapture into Bishop-defended d5 should pass SEEThreshold(100)")
	}

	if err := pos.LoadFEN("8/8/4k3/3p4/8/8/8/3RK3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	m, ok = ParseUCIMove(pos, "d1d5")
	if !ok {
		t.Fatal("missing d1d5")
	}
	if SEEThreshold(pos, m, 0) {
		t.Fatalf("King legal recapture of undefended Rook should fail SEEThreshold(0)")
	}
}

func TestGenerateQuietsAndPseudoLegal(t *testing.T) {
	fens := []string{
		board.StartFEN,
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
		"rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8",
		"r4rk1/1pp1qppp/p1np1n2/2b1p1B1/2B1P1b1/P1NP1N2/1PP1QPPP/R4RK1 w - - 0 10",
		"rnbqkbnr/ppp1p1pp/8/3pPp2/8/8/PPPP1PPP/RNBQKBNR w KQkq f6 0 3",
	}

	pos := board.NewPosition()
	for _, fen := range fens {
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatalf("LoadFEN(%q): %v", fen, err)
		}
		var all, caps, quiets board.MoveList
		GenerateAll(pos, &all)
		GenerateCaptures(pos, &caps)
		GenerateQuiets(pos, &quiets)

		if caps.Count+quiets.Count != all.Count {
			t.Fatalf("FEN %q: caps(%d) + quiets(%d) != all(%d)", fen, caps.Count, quiets.Count, all.Count)
		}

		seen := make(map[board.Move]bool, all.Count)
		for i := 0; i < caps.Count; i++ {
			m := caps.Moves[i]
			if seen[m] {
				t.Fatalf("FEN %q: duplicate capture %s", fen, m.UCI())
			}
			seen[m] = true
		}
		for i := 0; i < quiets.Count; i++ {
			m := quiets.Moves[i]
			if seen[m] {
				t.Fatalf("FEN %q: overlap between caps and quiets: %s", fen, m.UCI())
			}
			seen[m] = true
		}

		for i := 0; i < all.Count; i++ {
			m := all.Moves[i]
			if !seen[m] {
				t.Fatalf("FEN %q: move %s missing from caps+quiets", fen, m.UCI())
			}
			if !IsPseudoLegal(pos, m) {
				t.Fatalf("FEN %q: IsPseudoLegal(%s) = false, want true", fen, m.UCI())
			}
			resolved, ok := ResolveMove16(pos, m.Key16())
			if !ok || resolved != m {
				t.Fatalf("FEN %q: ResolveMove16(%s) = (%s, %v), want (%s, true)", fen, m.UCI(), resolved.UCI(), ok, m.UCI())
			}
		}
	}
}
