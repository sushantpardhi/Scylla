package board

var (
	PawnAttacks   [2][64]Bitboard
	KnightAttacks [64]Bitboard
	KingAttacks   [64]Bitboard
	BetweenBB     [64][64]Bitboard
	RookRays      [64]Bitboard
	BishopRays    [64]Bitboard
)

var knightOffsets = [8][2]int{
	{1, 2}, {2, 1}, {2, -1}, {1, -2},
	{-1, -2}, {-2, -1}, {-2, 1}, {-1, 2},
}

func init() {
	for sq := Square(0); sq < NoSquare; sq++ {
		bb := SquareBB(sq)
		PawnAttacks[White][sq] = bb.ShiftNorthWest() | bb.ShiftNorthEast()
		PawnAttacks[Black][sq] = bb.ShiftSouthWest() | bb.ShiftSouthEast()

		f := sq.File()
		r := sq.Rank()

		var kn Bitboard
		for _, off := range knightOffsets {
			nf := f + off[0]
			nr := r + off[1]
			if nf >= 0 && nf < 8 && nr >= 0 && nr < 8 {
				kn |= SquareBB(MakeSquare(nf, nr))
			}
		}
		KnightAttacks[sq] = kn

		var kg Bitboard
		for df := -1; df <= 1; df++ {
			for dr := -1; dr <= 1; dr++ {
				if df == 0 && dr == 0 {
					continue
				}
				nf := f + df
				nr := r + dr
				if nf >= 0 && nf < 8 && nr >= 0 && nr < 8 {
					kg |= SquareBB(MakeSquare(nf, nr))
				}
			}
		}
		KingAttacks[sq] = kg
	}

	// Precompute empty-board slider rays and exclusive between-square masks for fast pin detection.
	for sq1 := Square(0); sq1 < NoSquare; sq1++ {
		f1, r1 := sq1.File(), sq1.Rank()
		var rRay, bRay Bitboard
		for df := -1; df <= 1; df++ {
			for dr := -1; dr <= 1; dr++ {
				if df == 0 && dr == 0 {
					continue
				}
				isDiag := df != 0 && dr != 0
				nf, nr := f1+df, r1+dr
				var path Bitboard
				for nf >= 0 && nf < 8 && nr >= 0 && nr < 8 {
					sq2 := MakeSquare(nf, nr)
					BetweenBB[sq1][sq2] = path
					bit := SquareBB(sq2)
					path |= bit
					if isDiag {
						bRay |= bit
					} else {
						rRay |= bit
					}
					nf += df
					nr += dr
				}
			}
		}
		RookRays[sq1] = rRay
		BishopRays[sq1] = bRay
	}
}

// PinnedPieces returns the bitboard of friendly pieces pinned to us's king.
func (p *Position) PinnedPieces(us Color) Bitboard {
	them := us.Flip()
	kingSq := p.KingSquare(us)
	enemyRQ := p.Pieces[MakePiece(them, Rook)] | p.Pieces[MakePiece(them, Queen)]
	enemyBQ := p.Pieces[MakePiece(them, Bishop)] | p.Pieces[MakePiece(them, Queen)]
	snipers := (RookRays[kingSq] & enemyRQ) | (BishopRays[kingSq] & enemyBQ)

	var pinned Bitboard
	occ := p.AllPieces
	usOcc := p.Colors[us]
	for snipers != 0 {
		sniperSq := snipers.PopLSB()
		between := BetweenBB[kingSq][sniperSq] & occ
		if between != 0 && (between&(between-1)) == 0 {
			pinned |= between & usOcc
		}
	}
	return pinned
}

func (p *Position) IsSquareAttacked(sq Square, by Color) bool {
	sq &= 63
	by &= 1
	if (PawnAttacks[by^1][sq] & p.Pieces[MakePiece(by, Pawn)]) != 0 {
		return true
	}
	if (KnightAttacks[sq] & p.Pieces[MakePiece(by, Knight)]) != 0 {
		return true
	}
	if (KingAttacks[sq] & p.Pieces[MakePiece(by, King)]) != 0 {
		return true
	}
	rookQueens := p.Pieces[MakePiece(by, Rook)] | p.Pieces[MakePiece(by, Queen)]
	if (GetRookAttacks(sq, p.AllPieces) & rookQueens) != 0 {
		return true
	}
	bishopQueens := p.Pieces[MakePiece(by, Bishop)] | p.Pieces[MakePiece(by, Queen)]
	if (GetBishopAttacks(sq, p.AllPieces) & bishopQueens) != 0 {
		return true
	}
	return false
}

func (p *Position) InCheck() bool {
	return p.IsSquareAttacked(p.KingSquare(p.SideToMove), p.SideToMove.Flip())
}
