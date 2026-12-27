package eval

import "github.com/sushantpardhi/scylla/internal/board"

// EvaluateHCE computes the PeSTO tapered hand-crafted evaluation in centipawns
// from pos.SideToMove's perspective.
func EvaluateHCE(pos *board.Position) int {
	var mgW, egW, mgB, egB, phase int

	// 1. Material + PST + Phase (unrolled White/Black, no MakePiece indirection)
	for pt := board.Pawn; pt <= board.King; pt++ {
		mgBase := MGValue[pt]
		egBase := EGValue[pt]
		pInc := PhaseInc[pt]
		mgPST := &MGPST[pt]
		egPST := &EGPST[pt]

		wBB := pos.Pieces[pt-1]
		for wBB != 0 {
			sq := wBB.PopLSB()
			idx := sq ^ 56
			mgW += mgBase + mgPST[idx]
			egW += egBase + egPST[idx]
			phase += pInc
		}

		bBB := pos.Pieces[5+pt]
		for bBB != 0 {
			sq := bBB.PopLSB()
			mgB += mgBase + mgPST[sq]
			egB += egBase + egPST[sq]
			phase += pInc
		}
	}

	// 2. Bishop Pair
	if (pos.Pieces[board.WhiteBishop] & (pos.Pieces[board.WhiteBishop] - 1)) != 0 {
		mgW += 30
		egW += 45
	}
	if (pos.Pieces[board.BlackBishop] & (pos.Pieces[board.BlackBishop] - 1)) != 0 {
		mgB += 30
		egB += 45
	}

	// 3. Pawn Structure & 4. Rook File Activity
	wPawns := pos.Pieces[board.WhitePawn]
	bPawns := pos.Pieces[board.BlackPawn]
	allPawns := wPawns | bPawns

	for pawns := wPawns; pawns != 0; {
		sq := pawns.PopLSB()
		f := sq.File()
		if (bPawns & board.PassedPawnMask[board.White][sq]) == 0 {
			relRank := sq.Rank()
			mgW += MGPassedBonus[relRank]
			egW += EGPassedBonus[relRank]
		}
		if (wPawns & board.AdjacentFilesBB[f]) == 0 {
			mgW -= 12
			egW -= 15
		}
		if (wPawns & board.PassedPawnMask[board.White][sq] & board.FileBB[f]) != 0 {
			mgW -= 10
			egW -= 20
		}
	}

	for pawns := bPawns; pawns != 0; {
		sq := pawns.PopLSB()
		f := sq.File()
		if (wPawns & board.PassedPawnMask[board.Black][sq]) == 0 {
			relRank := 7 - sq.Rank()
			mgB += MGPassedBonus[relRank]
			egB += EGPassedBonus[relRank]
		}
		if (bPawns & board.AdjacentFilesBB[f]) == 0 {
			mgB -= 12
			egB -= 15
		}
		if (bPawns & board.PassedPawnMask[board.Black][sq] & board.FileBB[f]) != 0 {
			mgB -= 10
			egB -= 20
		}
	}

	for rooks := pos.Pieces[board.WhiteRook]; rooks != 0; {
		sq := rooks.PopLSB()
		fMask := board.FileBB[sq.File()]
		if (allPawns & fMask) == 0 {
			mgW += 25
			egW += 15
		} else if (wPawns & fMask) == 0 {
			mgW += 12
			egW += 8
		}
	}

	for rooks := pos.Pieces[board.BlackRook]; rooks != 0; {
		sq := rooks.PopLSB()
		fMask := board.FileBB[sq.File()]
		if (allPawns & fMask) == 0 {
			mgB += 25
			egB += 15
		} else if (bPawns & fMask) == 0 {
			mgB += 12
			egB += 8
		}
	}

	// 5. Tempo & Tapered Output
	var mgDiff, egDiff int
	if pos.SideToMove == board.White {
		mgDiff = (mgW - mgB) + 15
		egDiff = (egW - egB) + 5
	} else {
		mgDiff = (mgB - mgW) + 15
		egDiff = (egB - egW) + 5
	}

	mgPhase := phase
	if mgPhase > MaxPhase {
		mgPhase = MaxPhase
	}
	egPhase := MaxPhase - mgPhase

	return (mgDiff*mgPhase + egDiff*egPhase) / MaxPhase
}
