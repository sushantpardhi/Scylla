package movegen

import "github.com/sushantpardhi/scylla/internal/board"

var SEEPieceValues = [7]int{0, 100, 320, 330, 500, 900, 20000}

// AttackersTo returns a Bitboard of all White and Black pieces attacking sq under occupancy occ.
func AttackersTo(pos *board.Position, sq board.Square, occ board.Bitboard) board.Bitboard {
	bishopsQueens := pos.Pieces[board.WhiteBishop] | pos.Pieces[board.BlackBishop] |
		pos.Pieces[board.WhiteQueen] | pos.Pieces[board.BlackQueen]
	rooksQueens := pos.Pieces[board.WhiteRook] | pos.Pieces[board.BlackRook] |
		pos.Pieces[board.WhiteQueen] | pos.Pieces[board.BlackQueen]

	return (board.PawnAttacks[board.Black][sq] & pos.Pieces[board.WhitePawn]) |
		(board.PawnAttacks[board.White][sq] & pos.Pieces[board.BlackPawn]) |
		(board.KnightAttacks[sq] & (pos.Pieces[board.WhiteKnight] | pos.Pieces[board.BlackKnight])) |
		(board.KingAttacks[sq] & (pos.Pieces[board.WhiteKing] | pos.Pieces[board.BlackKing])) |
		(board.GetBishopAttacks(sq, occ) & bishopsQueens) |
		(board.GetRookAttacks(sq, occ) & rooksQueens)
}

// SEEThreshold evaluates whether the static exchange evaluation of move m is >= threshold.
func SEEThreshold(pos *board.Position, m board.Move, threshold int) bool {
	if m.IsCastle() {
		return 0 >= threshold
	}

	from := m.From()
	to := m.To()

	nextVictim := m.MovedPiece().Type()
	if m.IsPromotion() {
		nextVictim = m.PromoPieceType()
	}

	balance := SEEPieceValues[m.CapturedPiece().Type()] - threshold
	if m.IsPromotion() {
		balance += SEEPieceValues[m.PromoPieceType()] - SEEPieceValues[board.Pawn]
	}
	if balance < 0 {
		return false
	}

	balance -= SEEPieceValues[nextVictim]
	if balance >= 0 {
		return true
	}

	occ := (pos.AllPieces ^ board.SquareBB(from)) | board.SquareBB(to)
	if m.IsEnPassant() {
		epCapSq := board.Square(int(to) - 8)
		if pos.SideToMove == board.Black {
			epCapSq = board.Square(int(to) + 8)
		}
		occ ^= board.SquareBB(epCapSq)
	}

	attackers := AttackersTo(pos, to, occ) & occ
	diagSliders := pos.Pieces[board.WhiteBishop] | pos.Pieces[board.BlackBishop] |
		pos.Pieces[board.WhiteQueen] | pos.Pieces[board.BlackQueen]
	orthSliders := pos.Pieces[board.WhiteRook] | pos.Pieces[board.BlackRook] |
		pos.Pieces[board.WhiteQueen] | pos.Pieces[board.BlackQueen]

	stm := pos.SideToMove.Flip()
	for {
		myAttackers := attackers & pos.Colors[stm]
		if myAttackers == 0 {
			break
		}

		base := int(stm) * 6
		var pt board.PieceType
		var ptBB board.Bitboard
		if ptBB = myAttackers & pos.Pieces[base]; ptBB != 0 {
			pt = board.Pawn
		} else if ptBB = myAttackers & pos.Pieces[base+1]; ptBB != 0 {
			pt = board.Knight
		} else if ptBB = myAttackers & pos.Pieces[base+2]; ptBB != 0 {
			pt = board.Bishop
		} else if ptBB = myAttackers & pos.Pieces[base+3]; ptBB != 0 {
			pt = board.Rook
		} else if ptBB = myAttackers & pos.Pieces[base+4]; ptBB != 0 {
			pt = board.Queen
		} else {
			ptBB = myAttackers & pos.Pieces[base+5]
			pt = board.King
		}

		attSq := ptBB.PopLSB()
		occ ^= board.SquareBB(attSq)

		if pt == board.Pawn || pt == board.Bishop || pt == board.Queen {
			attackers |= board.GetBishopAttacks(to, occ) & diagSliders
		}
		if pt == board.Rook || pt == board.Queen {
			attackers |= board.GetRookAttacks(to, occ) & orthSliders
		}
		attackers &= occ

		stm = stm.Flip()
		balance = -balance - 1 - SEEPieceValues[pt]
		if balance >= 0 {
			if pt == board.King && (attackers&pos.Colors[stm]) != 0 {
				stm = stm.Flip()
			}
			break
		}
	}

	return stm != pos.SideToMove
}
