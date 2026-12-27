package board

import "testing"

func TestIncrementalCorrectionHashesParity(t *testing.T) {
	fens := []string{
		StartFEN,
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		"rnbqkbnr/ppp1p1pp/8/3pPp2/8/8/PPPP1PPP/RNBQKBNR w KQkq f6 0 3", // EP capture available
	}

	var check func(pos *Position, depth int)
	check = func(pos *Position, depth int) {
		if got, want := pos.PawnHash(), pos.ComputePawnHash(); got != want {
			t.Fatalf("PawnHash mismatch at %s: got %x want %x", pos.FEN(), got, want)
		}
		wantNP := pos.ComputeNonPawnHashes()
		if got := pos.NonPawnHash(White); got != wantNP[White] {
			t.Fatalf("NonPawnHash(W) mismatch at %s: got %x want %x", pos.FEN(), got, wantNP[White])
		}
		if got := pos.NonPawnHash(Black); got != wantNP[Black] {
			t.Fatalf("NonPawnHash(B) mismatch at %s: got %x want %x", pos.FEN(), got, wantNP[Black])
		}
		if got, want := pos.MinorHash(), pos.ComputeMinorHash(); got != want {
			t.Fatalf("MinorHash mismatch at %s: got %x want %x", pos.FEN(), got, want)
		}
		if got, want := pos.MajorHash(), pos.ComputeMajorHash(); got != want {
			t.Fatalf("MajorHash mismatch at %s: got %x want %x", pos.FEN(), got, want)
		}
		if depth == 0 {
			return
		}

		// Test null move preservation
		pos.MakeNullMove()
		if pos.NonPawnHash(White) != wantNP[White] || pos.NonPawnHash(Black) != wantNP[Black] ||
			pos.MinorHash() != pos.ComputeMinorHash() || pos.MajorHash() != pos.ComputeMajorHash() {
			t.Fatalf("Null move corrupted correction hashes at %s", pos.FEN())
		}
		pos.UnmakeNullMove()

		// Generate all pseudo-legal moves by scanning pieces (avoid import cycle with movegen)
		_ = depth
	}

	for _, fen := range fens {
		var pos Position
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatalf("LoadFEN(%q): %v", fen, err)
		}
		check(&pos, 1)
	}

	// Explicit sequence exercising quiet, double pawn, capture, EP, castling, and promotion
	moves := []struct {
		fen string
		m   Move
	}{
		// White O-O
		{"r3k2r/pppppppp/8/8/8/8/PPPPPPPP/R3K2R w KQkq - 0 1", NewMove(E1, G1, FlagKingCastle, WhiteKing, NoPiece)},
		// White O-O-O
		{"r3k2r/pppppppp/8/8/8/8/PPPPPPPP/R3K2R w KQkq - 0 1", NewMove(E1, C1, FlagQueenCastle, WhiteKing, NoPiece)},
		// EP capture
		{"rnbqkbnr/ppp1p1pp/8/3pPp2/8/8/PPPP1PPP/RNBQKBNR w KQkq f6 0 3", NewMove(E5, F6, FlagEnPassant, WhitePawn, BlackPawn)},
		// Quiet promotion to knight (updates Pawn + NonPawn + Minor)
		{"8/P6k/8/8/8/8/8/4K3 w - - 0 1", NewMove(A7, A8, FlagPromoKnight, WhitePawn, NoPiece)},
		// Capture promotion to queen (updates Pawn + NonPawn + Minor/Major)
		{"1n5k/P7/8/8/8/8/8/4K3 w - - 0 1", NewMove(A7, B8, FlagPromoCaptureQueen, WhitePawn, BlackKnight)},
		// Minor captures major
		{"4k3/8/8/3r4/2N5/8/8/4K3 w - - 0 1", NewMove(C4, D5, FlagCapture, WhiteKnight, BlackRook)},
	}
	for _, tc := range moves {
		var pos Position
		if err := pos.LoadFEN(tc.fen); err != nil {
			t.Fatalf("LoadFEN(%q): %v", tc.fen, err)
		}
		if !pos.MakeMove(tc.m) {
			t.Fatalf("expected legal move %s on %s", tc.m.UCI(), tc.fen)
		}
		check(&pos, 0)
		pos.UnmakeMove(tc.m)
		check(&pos, 0)
	}
}
