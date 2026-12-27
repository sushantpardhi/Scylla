package board

import (
	"bufio"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestColorPieceSquare(t *testing.T) {
	if White.Flip() != Black || Black.Flip() != White {
		t.Fatalf("Color.Flip failed")
	}

	for c := White; c <= Black; c++ {
		for pt := Pawn; pt <= King; pt++ {
			p := MakePiece(c, pt)
			if p.Color() != c || p.Type() != pt {
				t.Fatalf("MakePiece(%d, %d) -> %d: got color=%d type=%d", c, pt, p, p.Color(), p.Type())
			}
		}
	}
	if MakePiece(NoColor, Pawn) != NoPiece || MakePiece(White, NoPieceType) != NoPiece {
		t.Fatalf("invalid MakePiece did not return NoPiece")
	}
	if NoPiece.Color() != NoColor || NoPiece.Type() != NoPieceType {
		t.Fatalf("NoPiece color/type mismatch")
	}

	for r := 0; r < 8; r++ {
		for f := 0; f < 8; f++ {
			sq := MakeSquare(f, r)
			if sq.File() != f || sq.Rank() != r {
				t.Fatalf("MakeSquare(%d,%d) got file=%d rank=%d", f, r, sq.File(), sq.Rank())
			}
			flipped := sq.FlipRank()
			if flipped.File() != f || flipped.Rank() != 7-r {
				t.Fatalf("FlipRank(%s) got %s", sq.String(), flipped.String())
			}
		}
	}
	if A1.String() != "a1" || H8.String() != "h8" || E4.String() != "e4" || NoSquare.String() != "-" {
		t.Fatalf("unexpected Square.String values")
	}
}

func TestCastlingRightsMask(t *testing.T) {
	for sq := Square(0); sq < NoSquare; sq++ {
		got := CastlingRightsMask[sq]
		switch sq {
		case A1:
			if got != (AllCastling &^ WhiteOOO) {
				t.Fatalf("A1 mask got %04b", got)
			}
		case E1:
			if got != (AllCastling &^ (WhiteOO | WhiteOOO)) {
				t.Fatalf("E1 mask got %04b", got)
			}
		case H1:
			if got != (AllCastling &^ WhiteOO) {
				t.Fatalf("H1 mask got %04b", got)
			}
		case A8:
			if got != (AllCastling &^ BlackOOO) {
				t.Fatalf("A8 mask got %04b", got)
			}
		case E8:
			if got != (AllCastling &^ (BlackOO | BlackOOO)) {
				t.Fatalf("E8 mask got %04b", got)
			}
		case H8:
			if got != (AllCastling &^ BlackOO) {
				t.Fatalf("H8 mask got %04b", got)
			}
		default:
			if got != AllCastling {
				t.Fatalf("sq %s mask got %04b, want AllCastling", sq.String(), got)
			}
		}
	}
}

func TestBitboardHelpersAndMasks(t *testing.T) {
	bb := SquareBB(A1) | SquareBB(E4) | SquareBB(H8)
	if !bb.Has(A1) || !bb.Has(E4) || !bb.Has(H8) || bb.Has(A2) {
		t.Fatalf("Bitboard.Has mismatch")
	}
	if bb.Count() != 3 {
		t.Fatalf("Bitboard.Count got %d, want 3", bb.Count())
	}
	if bb.LSB() != A1 {
		t.Fatalf("Bitboard.LSB got %s, want a1", bb.LSB().String())
	}
	if s1 := bb.PopLSB(); s1 != A1 {
		t.Fatalf("PopLSB 1 got %s", s1.String())
	}
	if s2 := bb.PopLSB(); s2 != E4 {
		t.Fatalf("PopLSB 2 got %s", s2.String())
	}
	if s3 := bb.PopLSB(); s3 != H8 {
		t.Fatalf("PopLSB 3 got %s", s3.String())
	}
	if bb != 0 {
		t.Fatalf("expected empty bitboard after pops, got %#x", bb)
	}

	if FileBB[0] != FileABB || FileBB[7] != FileHBB {
		t.Fatalf("FileBB mismatch")
	}
	if RankBB[0] != Rank1BB || RankBB[7] != Rank8BB {
		t.Fatalf("RankBB mismatch")
	}
	if AdjacentFilesBB[0] != FileBBB || AdjacentFilesBB[7] != FileGBB || AdjacentFilesBB[3] != (FileCBB|FileEBB) {
		t.Fatalf("AdjacentFilesBB mismatch")
	}

	// White pawn on B2: passed mask covers files A,B,C on ranks 3..8 (3*6 = 18 squares)
	if PassedPawnMask[White][B2].Count() != 18 || !PassedPawnMask[White][B2].Has(A3) || PassedPawnMask[White][B2].Has(D3) || PassedPawnMask[White][B2].Has(B2) {
		t.Fatalf("PassedPawnMask[White][B2] invalid: %#x", PassedPawnMask[White][B2])
	}
	// Black pawn on H7: passed mask covers files G,H on ranks 1..6 (2*6 = 12 squares)
	if PassedPawnMask[Black][H7].Count() != 12 || !PassedPawnMask[Black][H7].Has(G1) || PassedPawnMask[Black][H7].Has(F6) || PassedPawnMask[Black][H7].Has(H7) {
		t.Fatalf("PassedPawnMask[Black][H7] invalid: %#x", PassedPawnMask[Black][H7])
	}

	if SquareBB(H1).ShiftEast() != 0 || SquareBB(A1).ShiftWest() != 0 {
		t.Fatalf("ShiftEast/West wraparound detected")
	}
	if SquareBB(E4).ShiftNorthEast() != SquareBB(F5) || SquareBB(E4).ShiftSouthWest() != SquareBB(D3) {
		t.Fatalf("Diagonal shift mismatch")
	}
}

func TestMoveEncodingRoundTrip(t *testing.T) {
	flags := []uint8{
		FlagQuiet, FlagDoublePawn, FlagKingCastle, FlagQueenCastle,
		FlagCapture, FlagEnPassant,
		FlagPromoKnight, FlagPromoBishop, FlagPromoRook, FlagPromoQueen,
		FlagPromoCaptureKnight, FlagPromoCaptureBishop, FlagPromoCaptureRook, FlagPromoCaptureQueen,
	}

	for _, f := range flags {
		for from := Square(0); from < NoSquare; from += 7 {
			for to := Square(0); to < NoSquare; to += 9 {
				for moved := WhitePawn; moved < NoPiece; moved += 3 {
					for cap := WhitePawn; cap <= NoPiece; cap += 4 {
						m := NewMove(from, to, f, moved, cap)
						if m.From() != from || m.To() != to || m.Flags() != f || m.MovedPiece() != moved || m.CapturedPiece() != cap {
							t.Fatalf("round-trip mismatch for from=%d to=%d f=%d moved=%d cap=%d", from, to, f, moved, cap)
						}
						if m.Key16() != uint16(m&0xFFFF) {
							t.Fatalf("Key16 mismatch")
						}
						wantCap := (f & 0x4) != 0
						wantPromo := (f & 0x8) != 0
						if m.IsCapture() != wantCap || m.IsPromotion() != wantPromo {
							t.Fatalf("flag predicates mismatch for flag %d", f)
						}
					}
				}
			}
		}
	}

	if NewMove(E2, E4, FlagDoublePawn, WhitePawn, NoPiece).UCI() != "e2e4" {
		t.Fatalf("UCI e2e4 mismatch")
	}
	if NewMove(E7, E8, FlagPromoQueen, WhitePawn, NoPiece).UCI() != "e7e8q" {
		t.Fatalf("UCI e7e8q mismatch")
	}
	if NewMove(A7, B8, FlagPromoCaptureKnight, WhitePawn, BlackRook).UCI() != "a7b8n" {
		t.Fatalf("UCI a7b8n mismatch")
	}
	if NoMove.UCI() != "0000" {
		t.Fatalf("NoMove UCI mismatch")
	}

	var ml MoveList
	ml.Add(NewMove(E2, E4, FlagDoublePawn, WhitePawn, NoPiece))
	ml.Add(NewMove(D2, D4, FlagDoublePawn, WhitePawn, NoPiece))
	if ml.Count != 2 {
		t.Fatalf("MoveList.Count got %d, want 2", ml.Count)
	}
	ml.Clear()
	if ml.Count != 0 {
		t.Fatalf("MoveList.Clear failed")
	}
}

func TestZobristKeys(t *testing.T) {
	seen := make(map[uint64]bool, 12*64+16+8+1)
	check := func(k uint64, label string) {
		if k == 0 {
			t.Fatalf("zero zobrist key for %s", label)
		}
		if seen[k] {
			t.Fatalf("duplicate zobrist key %#x for %s", k, label)
		}
		seen[k] = true
	}

	for p := 0; p < 12; p++ {
		for sq := 0; sq < 64; sq++ {
			check(ZobristPiece[p][sq], "piece")
		}
	}
	for c := 0; c < 16; c++ {
		check(ZobristCastling[c], "castling")
	}
	for f := 0; f < 8; f++ {
		check(ZobristEP[f], "ep")
	}
	check(ZobristSide, "side")
}

func TestLeaperAttacks(t *testing.T) {
	// Corner/edge pawn attack wraparound checks
	if PawnAttacks[White][H4] != SquareBB(G5) {
		t.Fatalf("PawnAttacks[White][H4] got %#x, want %#x", PawnAttacks[White][H4], SquareBB(G5))
	}
	if PawnAttacks[White][A2] != SquareBB(B3) {
		t.Fatalf("PawnAttacks[White][A2] got %#x, want %#x", PawnAttacks[White][A2], SquareBB(B3))
	}
	if PawnAttacks[White][E4] != (SquareBB(D5) | SquareBB(F5)) {
		t.Fatalf("PawnAttacks[White][E4] mismatch")
	}
	if PawnAttacks[White][A8] != 0 || PawnAttacks[White][H8] != 0 {
		t.Fatalf("White pawn on 8th rank should have no attacks")
	}
	if PawnAttacks[Black][A5] != SquareBB(B4) {
		t.Fatalf("PawnAttacks[Black][A5] mismatch")
	}
	if PawnAttacks[Black][H5] != SquareBB(G4) {
		t.Fatalf("PawnAttacks[Black][H5] mismatch")
	}
	if PawnAttacks[Black][A1] != 0 || PawnAttacks[Black][H1] != 0 {
		t.Fatalf("Black pawn on 1st rank should have no attacks")
	}

	// Knight wraparound checks
	if KnightAttacks[A1] != (SquareBB(B3) | SquareBB(C2)) {
		t.Fatalf("KnightAttacks[A1] got %#x, want %#x", KnightAttacks[A1], SquareBB(B3)|SquareBB(C2))
	}
	if KnightAttacks[H8] != (SquareBB(F7) | SquareBB(G6)) {
		t.Fatalf("KnightAttacks[H8] mismatch")
	}
	if KnightAttacks[D4].Count() != 8 {
		t.Fatalf("KnightAttacks[D4] count got %d, want 8", KnightAttacks[D4].Count())
	}

	// King wraparound checks
	if KingAttacks[A1] != (SquareBB(A2) | SquareBB(B2) | SquareBB(B1)) {
		t.Fatalf("KingAttacks[A1] mismatch")
	}
	if KingAttacks[H8] != (SquareBB(G8) | SquareBB(G7) | SquareBB(H7)) {
		t.Fatalf("KingAttacks[H8] mismatch")
	}
	if KingAttacks[E4].Count() != 8 {
		t.Fatalf("KingAttacks[E4] count got %d, want 8", KingAttacks[E4].Count())
	}
}

func TestMagicBitboards(t *testing.T) {
	seed := uint64(0x123456789ABCDEF0)
	for sq := Square(0); sq < NoSquare; sq++ {
		if RookMagics[sq].Magic == 0 || BishopMagics[sq].Magic == 0 {
			t.Fatalf("zero magic on sq %s", sq.String())
		}
		for i := 0; i < 1000; i++ {
			occ := Bitboard(nextSplitMix64(&seed))
			wantRook := sliderRayAttacks(sq, occ, true)
			gotRook := GetRookAttacks(sq, occ)
			if gotRook != wantRook {
				t.Fatalf("RookAttacks mismatch sq=%s occ=%#x: got %#x want %#x", sq.String(), occ, gotRook, wantRook)
			}

			wantBishop := sliderRayAttacks(sq, occ, false)
			gotBishop := GetBishopAttacks(sq, occ)
			if gotBishop != wantBishop {
				t.Fatalf("BishopAttacks mismatch sq=%s occ=%#x: got %#x want %#x", sq.String(), occ, gotBishop, wantBishop)
			}

			if GetQueenAttacks(sq, occ) != (wantRook | wantBishop) {
				t.Fatalf("QueenAttacks mismatch sq=%s occ=%#x", sq.String(), occ)
			}
		}
	}
}

func TestFENRoundTripAndErrors(t *testing.T) {
	fens := []string{
		StartFEN,
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		"rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 1",
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
		"4k3/8/8/3pP3/8/8/8/4K3 w - d6 12 45",
		"8/8/4k3/8/8/4K3/4P3/8 b - - 50 99",
	}

	pos := NewPosition()
	if pos.FEN() != StartFEN {
		t.Fatalf("NewPosition FEN got %q, want %q", pos.FEN(), StartFEN)
	}

	for _, fen := range fens {
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatalf("LoadFEN(%q) unexpected error: %v", fen, err)
		}
		if got := pos.FEN(); got != fen {
			t.Fatalf("FEN round-trip mismatch:\ngot:  %q\nwant: %q", got, fen)
		}
		if pos.Hash() != pos.ComputeHash() {
			t.Fatalf("Hash != ComputeHash for %q", fen)
		}
	}

	invalid := []string{
		"",
		"8/8/8/8/8/8/8/8 w - - 0 1",                   // missing kings
		"4k3/8/8/8/8/8/8 w - - 0 1",                    // 7 ranks
		"4k3/8/8/8/8/8/8/4K3 x - - 0 1",                // bad stm
		"4k3/8/8/8/8/8/8/4K3 w KK - 0 1",               // duplicate castling
		"4k3/8/8/8/8/8/8/4K3 w - e4 0 1",               // invalid ep rank
		"4k3/8/8/8/8/8/8/4K3 w - - -1 1",               // negative halfmove
		"4k3/8/8/8/8/8/8/4K3 w - - 0 0",                // zero fullmove
	}
	for _, fen := range invalid {
		if err := pos.LoadFEN(fen); err == nil {
			t.Fatalf("expected error for invalid FEN %q", fen)
		}
	}
}

func TestIsSquareAttackedAndInCheck(t *testing.T) {
	pos := NewPosition()

	// Pawn, Knight, King, unblocked Bishop/Queen diagonal, unblocked Rook/Queen orthogonal
	if err := pos.LoadFEN("4k3/8/3n4/8/2b1q3/3P4/8/R3K2r w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	if !pos.InCheck() {
		t.Fatalf("White King on E1 should be in check from Black Queen on E4 and Rook on H1")
	}
	if !pos.IsSquareAttacked(E4, White) { // D3 White pawn attacks E4
		t.Fatalf("E4 should be attacked by White pawn on D3")
	}
	if !pos.IsSquareAttacked(C4, Black) { // D6 Black knight attacks C4
		t.Fatalf("C4 should be attacked by Black knight on D6")
	}
	if !pos.IsSquareAttacked(D7, Black) { // E8 Black king attacks D7
		t.Fatalf("D7 should be attacked by Black king on E8")
	}
	if !pos.IsSquareAttacked(A6, Black) { // C4 Black bishop attacks A6
		t.Fatalf("A6 should be attacked by Black bishop on C4")
	}
	if !pos.IsSquareAttacked(A8, White) { // A1 White rook attacks A8
		t.Fatalf("A8 should be attacked by White rook on A1")
	}

	// Blocked sliders: White pawn on E2 blocks E4 Queen; White knight on F1 blocks H1 Rook; White bishop on B3 blocks C4 Bishop
	if err := pos.LoadFEN("4k3/8/8/8/2b1q3/1B6/4P3/R3KN1r w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	if pos.InCheck() {
		t.Fatalf("White King on E1 should NOT be in check when both rays are blocked")
	}
	if pos.IsSquareAttacked(A2, Black) {
		t.Fatalf("A2 should NOT be attacked by C4 bishop when B3 blocks")
	}
	if !pos.IsSquareAttacked(B3, Black) {
		t.Fatalf("B3 should be attacked by C4 bishop")
	}
	if !pos.IsSquareAttacked(F1, Black) {
		t.Fatalf("F1 should be attacked by H1 rook")
	}
}

func TestDrawHelpersAndHash(t *testing.T) {
	pos := NewPosition()

	insufficient := []string{
		"4k3/8/8/8/8/8/8/4K3 w - - 0 1",
		"4k3/8/8/8/8/8/8/4KN2 w - - 0 1",
		"4k3/8/8/8/8/8/8/4KB2 b - - 0 1",
		"4k3/8/8/8/8/8/4b3/4K3 w - - 0 1",
	}
	for _, fen := range insufficient {
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatal(err)
		}
		if !pos.IsInsufficientMaterial() {
			t.Fatalf("expected insufficient material for %s", fen)
		}
	}

	sufficient := []string{
		"4k3/8/8/8/8/8/4P3/4K3 w - - 0 1",
		"4k3/8/8/8/8/8/8/4KR2 w - - 0 1",
		"4k3/8/8/8/8/8/8/3NNK2 w - - 0 1",
		"4k3/8/8/8/8/8/8/3BBK2 w - - 0 1",
		"4k3/8/8/8/8/8/4n3/4KB2 w - - 0 1",
	}
	for _, fen := range sufficient {
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatal(err)
		}
		if pos.IsInsufficientMaterial() {
			t.Fatalf("did NOT expect insufficient material for %s", fen)
		}
	}

	if err := pos.LoadFEN("4k3/8/8/8/8/8/8/4K3 w - - 100 60"); err != nil {
		t.Fatal(err)
	}
	if !pos.IsFiftyMoveDraw() {
		t.Fatalf("expected IsFiftyMoveDraw at clock 100")
	}
	if pos.HasNonPawnMaterial(White) || pos.HasNonPawnMaterial(Black) {
		t.Fatalf("K vs K should have no non-pawn material")
	}

	if err := pos.LoadFEN("4k3/8/8/8/8/8/8/4KQ2 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	if !pos.HasNonPawnMaterial(White) || pos.HasNonPawnMaterial(Black) {
		t.Fatalf("HasNonPawnMaterial mismatch")
	}

	// Test IsRepetition both inside search tree (2-fold) and pre-root (3-fold)
	pos.HistPly = 4
	pos.States[0].Hash = 111
	pos.States[1].Hash = 222
	pos.States[2].Hash = 111
	pos.States[3].Hash = 222
	pos.States[4].Hash = 111
	pos.States[4].HalfMoveClock = 4

	if !pos.IsRepetition(2) {
		t.Fatalf("expected 2-fold repetition inside search tree (searchRootPly=2)")
	}
	if !pos.IsRepetition(4) {
		t.Fatalf("expected 3-fold repetition from pre-root history (searchRootPly=4)")
	}
	pos.States[4].HalfMoveClock = 1
	if pos.IsRepetition(0) {
		t.Fatalf("HalfMoveClock=1 should prevent looking back 2 plies")
	}
}

func assertBoardConsistent(t *testing.T, pos *Position, label string) {
	t.Helper()
	if pos.Hash() != pos.ComputeHash() {
		t.Fatalf("%s: incremental hash %#x != ComputeHash %#x", label, pos.Hash(), pos.ComputeHash())
	}
	var wOcc, bOcc Bitboard
	for pc := WhitePawn; pc <= WhiteKing; pc++ {
		wOcc |= pos.Pieces[pc]
	}
	for pc := BlackPawn; pc <= BlackKing; pc++ {
		bOcc |= pos.Pieces[pc]
	}
	if wOcc != pos.Colors[White] || bOcc != pos.Colors[Black] || (wOcc|bOcc) != pos.AllPieces || (wOcc&bOcc) != 0 {
		t.Fatalf("%s: color/all occupancy bitboards inconsistent", label)
	}
	for sq := Square(0); sq < NoSquare; sq++ {
		mb := pos.Mailbox[sq]
		found := NoPiece
		for pc := WhitePawn; pc < NoPiece; pc++ {
			if pos.Pieces[pc].Has(sq) {
				if found != NoPiece {
					t.Fatalf("%s: duplicate piece bitboard on %s", label, sq.String())
				}
				found = pc
			}
		}
		if mb != found {
			t.Fatalf("%s: mailbox[%s]=%d != bitboard piece %d", label, sq.String(), mb, found)
		}
	}
}

func TestMakeUnmakeAllMoveTypes(t *testing.T) {
	pos := NewPosition()

	assertMakeUnmake := func(fen string, m Move, wantLegal bool, wantAfterFEN string, label string) {
		t.Helper()
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatalf("%s: LoadFEN failed: %v", label, err)
		}
		origFEN := pos.FEN()
		origHash := pos.Hash()
		origPly := pos.HistPly

		ok := pos.MakeMove(m)
		if ok != wantLegal {
			t.Fatalf("%s: MakeMove legal=%v, want %v", label, ok, wantLegal)
		}
		if ok {
			assertBoardConsistent(t, pos, label+" (after MakeMove)")
			if wantAfterFEN != "" && pos.FEN() != wantAfterFEN {
				t.Fatalf("%s: after FEN got %q, want %q", label, pos.FEN(), wantAfterFEN)
			}
			pos.UnmakeMove(m)
		}
		assertBoardConsistent(t, pos, label+" (after UnmakeMove)")
		if pos.HistPly != origPly || pos.Hash() != origHash || pos.FEN() != origFEN {
			t.Fatalf("%s: failed to restore original state: got FEN=%q hash=%#x ply=%d, want FEN=%q hash=%#x ply=%d",
				label, pos.FEN(), pos.Hash(), pos.HistPly, origFEN, origHash, origPly)
		}
	}

	// 1. Quiet move & Double pawn push
	assertMakeUnmake(
		StartFEN,
		NewMove(E2, E4, FlagDoublePawn, WhitePawn, NoPiece),
		true,
		"rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 1",
		"double pawn e2e4",
	)
	assertMakeUnmake(
		"rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 1",
		NewMove(G8, F6, FlagQuiet, BlackKnight, NoPiece),
		true,
		"rnbqkb1r/pppppppp/5n2/8/4P3/8/PPPP1PPP/RNBQKBNR w KQkq - 1 2",
		"quiet knight g8f6",
	)

	// 2. Legal En Passant
	assertMakeUnmake(
		"4k3/8/8/2pP4/8/8/8/4K3 w - c6 5 10",
		NewMove(D5, C6, FlagEnPassant, WhitePawn, BlackPawn),
		true,
		"4k3/8/2P5/8/8/8/8/4K3 b - - 0 10",
		"legal en passant d5c6",
	)

	// 3. En Passant horizontal pin rejection (Doc 6 #1)
	assertMakeUnmake(
		"8/8/8/KPp4r/8/8/8/4k3 w - c6 0 1",
		NewMove(B5, C6, FlagEnPassant, WhitePawn, BlackPawn),
		false,
		"",
		"horizontal pin en passant rejection",
	)

	// 4. Rook-capture castling rights removal (Doc 6 #2)
	assertMakeUnmake(
		"r3k2r/8/8/8/8/8/1B6/R3K2R w KQkq - 0 1",
		NewMove(B2, H8, FlagCapture, WhiteBishop, BlackRook),
		true,
		"r3k2B/8/8/8/8/8/8/R3K2R b KQq - 0 1",
		"capture unmoved rook clears BlackOO",
	)

	// 5. White & Black Kingside and Queenside Castling
	assertMakeUnmake(
		"r3k2r/8/8/8/8/8/8/R3K2R w KQkq - 4 12",
		NewMove(E1, G1, FlagKingCastle, WhiteKing, NoPiece),
		true,
		"r3k2r/8/8/8/8/8/8/R4RK1 b kq - 5 12",
		"white OO",
	)
	assertMakeUnmake(
		"r3k2r/8/8/8/8/8/8/R3K2R w KQkq - 4 12",
		NewMove(E1, C1, FlagQueenCastle, WhiteKing, NoPiece),
		true,
		"r3k2r/8/8/8/8/8/8/2KR3R b kq - 5 12",
		"white OOO",
	)
	assertMakeUnmake(
		"r3k2r/8/8/8/8/8/8/R3K2R b KQkq - 4 12",
		NewMove(E8, G8, FlagKingCastle, BlackKing, NoPiece),
		true,
		"r4rk1/8/8/8/8/8/8/R3K2R w KQ - 5 13",
		"black OO",
	)
	assertMakeUnmake(
		"r3k2r/8/8/8/8/8/8/R3K2R b KQkq - 4 12",
		NewMove(E8, C8, FlagQueenCastle, BlackKing, NoPiece),
		true,
		"2kr3r/8/8/8/8/8/8/R3K2R w KQ - 5 13",
		"black OOO",
	)

	// 6. Quiet promotions & Capture promotions
	assertMakeUnmake(
		"1n2k3/P7/8/8/8/8/8/4K3 w - - 3 20",
		NewMove(A7, A8, FlagPromoQueen, WhitePawn, NoPiece),
		true,
		"Qn2k3/8/8/8/8/8/8/4K3 b - - 0 20",
		"quiet promo queen",
	)
	assertMakeUnmake(
		"1n2k3/P7/8/8/8/8/8/4K3 w - - 3 20",
		NewMove(A7, B8, FlagPromoCaptureKnight, WhitePawn, BlackKnight),
		true,
		"1N2k3/8/8/8/8/8/8/4K3 b - - 0 20",
		"capture promo knight",
	)
	assertMakeUnmake(
		"4k3/8/8/8/8/8/p7/1R2K3 b - - 1 20",
		NewMove(A2, B1, FlagPromoCaptureRook, BlackPawn, WhiteRook),
		true,
		"4k3/8/8/8/8/8/8/1r2K3 w - - 0 21",
		"black capture promo rook",
	)

	// 7. Null move with and without EP square (Doc 6 #6)
	for _, fen := range []string{
		"rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 1",
		"r3k2r/8/8/8/8/8/8/R3K2R w KQkq - 4 12",
	} {
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatal(err)
		}
		origFEN := pos.FEN()
		origHash := pos.Hash()
		pos.MakeNullMove()
		assertBoardConsistent(t, pos, "after MakeNullMove")
		if pos.State().EpSquare != NoSquare {
			t.Fatalf("MakeNullMove must clear EpSquare")
		}
		pos.UnmakeNullMove()
		assertBoardConsistent(t, pos, "after UnmakeNullMove")
		if pos.Hash() != origHash || pos.FEN() != origFEN {
			t.Fatalf("UnmakeNullMove restore mismatch: got %q want %q", pos.FEN(), origFEN)
		}
	}
}

func BenchmarkMakeUnmake(b *testing.B) {
	pos := NewPosition()
	m1 := NewMove(E2, E4, FlagDoublePawn, WhitePawn, NoPiece)
	m2 := NewMove(E7, E5, FlagDoublePawn, BlackPawn, NoPiece)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !pos.MakeMove(m1) {
			b.Fatal("illegal move")
		}
		if !pos.MakeMove(m2) {
			b.Fatal("illegal move")
		}
		pos.UnmakeMove(m2)
		pos.UnmakeMove(m1)
	}
}

func TestSampleRecordRoundTrip(t *testing.T) {
	fens := []string{
		StartFEN,
		// Middlegame & castling rights
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 b kq - 2 18",
		"rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8",
		"r4rk1/1pp1qppp/p1np1n2/2b1p1B1/2B1P1b1/P1NP1N2/1PP1QPPP/R4RK1 w - - 0 10",
		// En passant positions (White & Black STM)
		"rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 1",
		"4k3/8/8/2pP4/8/8/8/4K3 w - c6 5 10",
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		"4k3/8/8/8/3pP3/8/8/4K3 b - e3 0 22",
		// Endgames (sparse boards testing 0x0F padding)
		"4k3/8/8/8/8/8/8/4K3 w - - 0 1",
		"4k3/8/8/3P4/8/8/4P3/4K3 w - - 12 40",
		"8/5pk1/R5p1/3P3p/1p6/5P2/4r1PP/6K1 b - - 4 50",
		"8/p7/1p4p1/2k1p3/4P3/1P3KP1/P6P/8 w - - 99 60",
		"4k3/8/8/8/8/8/8/4KQ2 w - - 255 120",
		"4k3/8/8/8/8/8/8/4KR2 b - - 30 90",
		"3r2k1/p4ppp/1p6/2p1P3/2P5/1P4P1/P4P1P/3R2K1 w - - 0 25",
		"8/8/8/8/8/5k2/4p3/4K3 b - - 10 80",
		"8/1P6/8/8/8/8/k7/2K5 w - - 0 45",
		"6k1/5ppp/4p3/3pP3/3P4/4P3/5PPP/6K1 w - - 0 30",
		"8/8/4k3/8/8/4K3/4P3/8 b - - 50 99",
	}

	// Load 80+ diverse openings from books/openings.epd so total >= 100 FENs.
	epdPath := filepath.Join("..", "..", "books", "openings.epd")
	f, err := os.Open(epdPath)
	if err != nil {
		t.Fatalf("open %s failed: %v", epdPath, err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() && len(fens) < 105 {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			fens = append(fens, line)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan %s failed: %v", epdPath, err)
	}
	if len(fens) < 100 {
		t.Fatalf("expected at least 100 FENs for round-trip test, got %d", len(fens))
	}

	scores := []int16{0, 1, -1, 123, -456, 3200, -9999, 10000, -10000}
	outcomes := []uint8{SampleOutcomeLoss, SampleOutcomeDraw, SampleOutcomeWin}

	pos := NewPosition()
	for i, fen := range fens {
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatalf("FEN %d LoadFEN(%q) failed: %v", i, fen, err)
		}

		whiteScore := scores[i%len(scores)]
		whiteResult := outcomes[i%len(outcomes)]
		ply := uint8((i * 17) % 256)

		buf := PackSample(pos, whiteScore, whiteResult, ply)
		if len(buf) != SampleRecordSize {
			t.Fatalf("FEN %d: len(buf) = %d, want %d", i, len(buf), SampleRecordSize)
		}

		rec, unpacked, err := UnpackSample(buf)
		if err != nil {
			t.Fatalf("FEN %d (%q): UnpackSample failed: %v", i, fen, err)
		}

		// Verify piece nibble ordering strictly follows PopLSB of Occupancy and unused nibbles are 0x0F.
		occ := Bitboard(rec.Occupancy)
		pieceCount := occ.Count()
		for k := pieceCount; k < 32; k++ {
			b := rec.Pieces[k>>1]
			var nib uint8
			if (k & 1) == 0 {
				nib = b & 0x0F
			} else {
				nib = (b >> 4) & 0x0F
			}
			if nib != 0x0F {
				t.Fatalf("FEN %d: unused nibble %d = %#x, want 0x0F", i, k, nib)
			}
		}

		if unpacked.Pieces != pos.Pieces {
			t.Fatalf("FEN %d: Pieces mismatch", i)
		}
		if unpacked.Colors != pos.Colors {
			t.Fatalf("FEN %d: Colors mismatch", i)
		}
		if unpacked.AllPieces != pos.AllPieces {
			t.Fatalf("FEN %d: AllPieces mismatch", i)
		}
		if unpacked.Mailbox != pos.Mailbox {
			t.Fatalf("FEN %d: Mailbox mismatch", i)
		}
		if unpacked.SideToMove != pos.SideToMove || rec.SideToMove != uint8(pos.SideToMove) {
			t.Fatalf("FEN %d: SideToMove mismatch", i)
		}
		if unpacked.State().Castling != pos.State().Castling || rec.Castling != uint8(pos.State().Castling) {
			t.Fatalf("FEN %d: Castling mismatch", i)
		}
		if unpacked.State().EpSquare != pos.State().EpSquare || rec.EpSquare != uint8(pos.State().EpSquare) {
			t.Fatalf("FEN %d: EpSquare mismatch: got %d want %d", i, unpacked.State().EpSquare, pos.State().EpSquare)
		}
		wantRule50 := pos.State().HalfMoveClock
		if wantRule50 > 255 {
			wantRule50 = 255
		}
		if unpacked.State().HalfMoveClock != wantRule50 || rec.Rule50 != uint8(wantRule50) {
			t.Fatalf("FEN %d: Rule50 mismatch: got %d want %d", i, rec.Rule50, wantRule50)
		}
		if unpacked.Hash() != pos.Hash() || unpacked.Hash() != unpacked.ComputeHash() {
			t.Fatalf("FEN %d: Hash mismatch: got %#x want %#x", i, unpacked.Hash(), pos.Hash())
		}
		if rec.WhiteScore != whiteScore {
			t.Fatalf("FEN %d: WhiteScore mismatch: got %d want %d", i, rec.WhiteScore, whiteScore)
		}
		if rec.WhiteResult != whiteResult {
			t.Fatalf("FEN %d: WhiteResult mismatch: got %d want %d", i, rec.WhiteResult, whiteResult)
		}
		if rec.Ply != ply {
			t.Fatalf("FEN %d: Ply mismatch: got %d want %d", i, rec.Ply, ply)
		}
	}

	// Score clamping and Rule50 clamping checks.
	if err := pos.LoadFEN("4k3/8/8/8/8/8/8/4K3 w - - 300 200"); err != nil {
		t.Fatal(err)
	}
	hiBuf := PackSample(pos, 15000, SampleOutcomeWin, 255)
	hiRec, hiPos, err := UnpackSample(hiBuf)
	if err != nil {
		t.Fatalf("UnpackSample(hiBuf) failed: %v", err)
	}
	if hiRec.WhiteScore != 10000 || hiRec.Rule50 != 255 || hiPos.State().HalfMoveClock != 255 {
		t.Fatalf("high clamp mismatch: score=%d rule50=%d", hiRec.WhiteScore, hiRec.Rule50)
	}
	loBuf := PackSample(pos, -15000, SampleOutcomeLoss, 10)
	loRec, _, err := UnpackSample(loBuf)
	if err != nil {
		t.Fatalf("UnpackSample(loBuf) failed: %v", err)
	}
	if loRec.WhiteScore != -10000 {
		t.Fatalf("low clamp mismatch: score=%d want -10000", loRec.WhiteScore)
	}
}

func TestSampleRecordValidationErrors(t *testing.T) {
	pos := NewPosition()
	if err := pos.LoadFEN("4k3/8/8/8/8/8/8/4K3 w - - 0 1"); err != nil {
		t.Fatal(err)
	}
	valid := PackSample(pos, 0, SampleOutcomeDraw, 10)

	cases := []struct {
		name   string
		mutate func(*[SampleRecordSize]byte)
	}{
		{"too_many_pieces", func(b *[SampleRecordSize]byte) {
			binary.LittleEndian.PutUint64(b[0:8], 0x1FFFFFFFF)
		}},
		{"bad_stm", func(b *[SampleRecordSize]byte) { b[24] = 2 }},
		{"bad_castling", func(b *[SampleRecordSize]byte) { b[25] = 16 }},
		{"bad_outcome", func(b *[SampleRecordSize]byte) { b[28] = 3 }},
		{"bad_ep_square", func(b *[SampleRecordSize]byte) { b[30] = 65 }},
		{"bad_piece_nibble", func(b *[SampleRecordSize]byte) { b[8] = (b[8] & 0xF0) | 12 }},
		{"padding_nibble_in_active_slot", func(b *[SampleRecordSize]byte) { b[8] = (b[8] & 0xF0) | 0x0F }},
		{"dirty_padding_nibble", func(b *[SampleRecordSize]byte) { b[23] = 0x0F }},
		{"missing_black_king", func(b *[SampleRecordSize]byte) { b[8] = (b[8] & 0x0F) | (uint8(WhiteQueen) << 4) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := valid
			tc.mutate(&buf)
			if _, _, err := UnpackSample(buf); err == nil {
				t.Fatalf("expected UnpackSample error for %s", tc.name)
			}
		})
	}
}

func BenchmarkPackSample(b *testing.B) {
	pos := NewPosition()
	if err := pos.LoadFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"); err != nil {
		b.Fatalf("LoadFEN failed: %v", err)
	}
	var sink byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := PackSample(pos, 125, SampleOutcomeWin, 42)
		sink ^= buf[0]
	}
	if sink == 0xAA {
		b.Log(sink)
	}
}

func BenchmarkUnpackSample(b *testing.B) {
	pos := NewPosition()
	if err := pos.LoadFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"); err != nil {
		b.Fatalf("LoadFEN failed: %v", err)
	}
	buf := PackSample(pos, 125, SampleOutcomeWin, 42)
	var sink uint64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, unpacked, err := UnpackSample(buf)
		if err != nil {
			b.Fatal(err)
		}
		sink ^= unpacked.Hash()
	}
	if sink == 123456789 {
		b.Log(sink)
	}
}
