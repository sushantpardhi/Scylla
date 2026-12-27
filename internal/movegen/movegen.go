package movegen

import "github.com/sushantpardhi/scylla/internal/board"

const (
	genAll      uint8 = 0
	genCaptures uint8 = 1
	genQuiets   uint8 = 2
)

func GenerateAll(pos *board.Position, list *board.MoveList) {
	list.Clear()
	generateMoves(pos, list, genAll)
}

func GenerateCaptures(pos *board.Position, list *board.MoveList) {
	list.Clear()
	generateMoves(pos, list, genCaptures)
}

func GenerateQuiets(pos *board.Position, list *board.MoveList) {
	list.Clear()
	generateMoves(pos, list, genQuiets)
}

func GenerateLegal(pos *board.Position, list *board.MoveList) {
	list.Clear()
	var pseudo board.MoveList
	generateMoves(pos, &pseudo, genAll)
	for i := 0; i < pseudo.Count; i++ {
		m := pseudo.Moves[i]
		if pos.MakeMove(m) {
			pos.UnmakeMove(m)
			list.Add(m)
		}
	}
}

// ResolveMove16 reconstructs a full Move from a 16-bit TT move key if it is pseudo-legal in pos.
func ResolveMove16(pos *board.Position, key16 uint16) (board.Move, bool) {
	if key16 == 0 {
		return board.NoMove, false
	}
	from := board.Square(key16 & 0x3F)
	to := board.Square((key16 >> 6) & 0x3F)
	flags := uint8((key16 >> 12) & 0xF)
	moved := pos.Mailbox[from]
	if moved == board.NoPiece || moved.Color() != pos.SideToMove {
		return board.NoMove, false
	}
	var captured board.Piece = board.NoPiece
	if (flags & 0x4) != 0 {
		if flags == board.FlagEnPassant {
			captured = board.MakePiece(pos.SideToMove.Flip(), board.Pawn)
		} else {
			captured = pos.Mailbox[to]
		}
	}
	m := board.NewMove(from, to, flags, moved, captured)
	if !IsPseudoLegal(pos, m) {
		return board.NoMove, false
	}
	return m, true
}

// IsPseudoLegal verifies whether move m is a valid pseudo-legal move in pos.
func IsPseudoLegal(pos *board.Position, m board.Move) bool {
	if m == board.NoMove {
		return false
	}
	us := pos.SideToMove
	them := us.Flip()
	from := m.From()
	to := m.To()
	flags := m.Flags()
	moved := m.MovedPiece()

	if pos.Mailbox[from] != moved || moved == board.NoPiece || moved.Color() != us {
		return false
	}

	if flags == board.FlagEnPassant {
		if moved.Type() != board.Pawn || to != pos.State().EpSquare || pos.Mailbox[to] != board.NoPiece {
			return false
		}
		if (board.PawnAttacks[them][to] & board.SquareBB(from)) == 0 {
			return false
		}
		capSq := board.Square(int(to) - 8)
		if us == board.Black {
			capSq = board.Square(int(to) + 8)
		}
		return pos.Mailbox[capSq] == board.MakePiece(them, board.Pawn) && m.CapturedPiece() == pos.Mailbox[capSq]
	}

	if flags == board.FlagKingCastle {
		if moved.Type() != board.King || m.CapturedPiece() != board.NoPiece {
			return false
		}
		if us == board.White {
			return from == board.E1 && to == board.G1 &&
				(pos.State().Castling&board.WhiteOO) != 0 &&
				(pos.AllPieces&(board.SquareBB(board.F1)|board.SquareBB(board.G1))) == 0 &&
				!pos.IsSquareAttacked(board.E1, board.Black) &&
				!pos.IsSquareAttacked(board.F1, board.Black) &&
				!pos.IsSquareAttacked(board.G1, board.Black)
		}
		return from == board.E8 && to == board.G8 &&
			(pos.State().Castling&board.BlackOO) != 0 &&
			(pos.AllPieces&(board.SquareBB(board.F8)|board.SquareBB(board.G8))) == 0 &&
			!pos.IsSquareAttacked(board.E8, board.White) &&
			!pos.IsSquareAttacked(board.F8, board.White) &&
			!pos.IsSquareAttacked(board.G8, board.White)
	}

	if flags == board.FlagQueenCastle {
		if moved.Type() != board.King || m.CapturedPiece() != board.NoPiece {
			return false
		}
		if us == board.White {
			return from == board.E1 && to == board.C1 &&
				(pos.State().Castling&board.WhiteOOO) != 0 &&
				(pos.AllPieces&(board.SquareBB(board.B1)|board.SquareBB(board.C1)|board.SquareBB(board.D1))) == 0 &&
				!pos.IsSquareAttacked(board.E1, board.Black) &&
				!pos.IsSquareAttacked(board.D1, board.Black) &&
				!pos.IsSquareAttacked(board.C1, board.Black)
		}
		return from == board.E8 && to == board.C8 &&
			(pos.State().Castling&board.BlackOOO) != 0 &&
			(pos.AllPieces&(board.SquareBB(board.B8)|board.SquareBB(board.C8)|board.SquareBB(board.D8))) == 0 &&
			!pos.IsSquareAttacked(board.E8, board.White) &&
			!pos.IsSquareAttacked(board.D8, board.White) &&
			!pos.IsSquareAttacked(board.C8, board.White)
	}

	target := pos.Mailbox[to]
	if m.IsCapture() {
		if target == board.NoPiece || target.Color() != them || target.Type() == board.King || m.CapturedPiece() != target {
			return false
		}
	} else {
		if target != board.NoPiece || m.CapturedPiece() != board.NoPiece {
			return false
		}
	}

	pt := moved.Type()
	if pt != board.Pawn {
		if m.IsPromotion() || flags == board.FlagDoublePawn {
			return false
		}
		toBB := board.SquareBB(to)
		switch pt {
		case board.Knight:
			return (board.KnightAttacks[from] & toBB) != 0
		case board.Bishop:
			return (board.GetBishopAttacks(from, pos.AllPieces) & toBB) != 0
		case board.Rook:
			return (board.GetRookAttacks(from, pos.AllPieces) & toBB) != 0
		case board.Queen:
			return (board.GetQueenAttacks(from, pos.AllPieces) & toBB) != 0
		case board.King:
			return (board.KingAttacks[from] & toBB) != 0
		default:
			return false
		}
	}

	// Pawn moves
	promoRank := 7
	startRank := 1
	pushDelta := 8
	if us == board.Black {
		promoRank = 0
		startRank = 6
		pushDelta = -8
	}
	if m.IsPromotion() != (to.Rank() == promoRank) {
		return false
	}
	if m.IsCapture() {
		return (board.PawnAttacks[us][from] & board.SquareBB(to)) != 0
	}
	if flags == board.FlagDoublePawn {
		mid := board.Square(int(from) + pushDelta)
		return from.Rank() == startRank && int(to) == int(from)+2*pushDelta && pos.Mailbox[mid] == board.NoPiece
	}
	return int(to) == int(from)+pushDelta
}

func ParseUCIMove(pos *board.Position, uciStr string) (board.Move, bool) {
	if len(uciStr) < 4 || len(uciStr) > 5 {
		return board.NoMove, false
	}
	ff := int(uciStr[0] - 'a')
	fr := int(uciStr[1] - '1')
	tf := int(uciStr[2] - 'a')
	tr := int(uciStr[3] - '1')
	if ff < 0 || ff > 7 || fr < 0 || fr > 7 || tf < 0 || tf > 7 || tr < 0 || tr > 7 {
		return board.NoMove, false
	}
	from := board.MakeSquare(ff, fr)
	to := board.MakeSquare(tf, tr)

	wantPromo := board.NoPieceType
	if len(uciStr) == 5 {
		switch uciStr[4] {
		case 'n':
			wantPromo = board.Knight
		case 'b':
			wantPromo = board.Bishop
		case 'r':
			wantPromo = board.Rook
		case 'q':
			wantPromo = board.Queen
		default:
			return board.NoMove, false
		}
	}

	var legal board.MoveList
	GenerateLegal(pos, &legal)
	for i := 0; i < legal.Count; i++ {
		m := legal.Moves[i]
		if m.From() == from && m.To() == to {
			if m.IsPromotion() {
				if m.PromoPieceType() == wantPromo {
					return m, true
				}
			} else if wantPromo == board.NoPieceType {
				return m, true
			}
		}
	}
	return board.NoMove, false
}

func generateMoves(pos *board.Position, list *board.MoveList, mode uint8) {
	us := pos.SideToMove
	them := us.Flip()
	empty := ^pos.AllPieces
	enemies := pos.Colors[them]
	epSq := pos.State().EpSquare

	includeCaptures := mode != genQuiets
	includeQuiets := mode != genCaptures

	// 1. Pawns
	pawn := board.MakePiece(us, board.Pawn)
	pawns := pos.Pieces[pawn]

	if us == board.White {
		promoPawns := pawns & board.Rank7BB
		normalPawns := pawns &^ board.Rank7BB

		if includeQuiets {
			single := normalPawns.ShiftNorth() & empty
			double := (single & board.Rank3BB).ShiftNorth() & empty
			for single != 0 {
				to := single.PopLSB()
				list.Add(board.NewMove(board.Square(int(to)-8), to, board.FlagQuiet, pawn, board.NoPiece))
			}
			for double != 0 {
				to := double.PopLSB()
				list.Add(board.NewMove(board.Square(int(to)-16), to, board.FlagDoublePawn, pawn, board.NoPiece))
			}
		}

		if includeCaptures {
			capL := normalPawns.ShiftNorthWest() & enemies
			for capL != 0 {
				to := capL.PopLSB()
				list.Add(board.NewMove(board.Square(int(to)-7), to, board.FlagCapture, pawn, pos.Mailbox[to]))
			}
			capR := normalPawns.ShiftNorthEast() & enemies
			for capR != 0 {
				to := capR.PopLSB()
				list.Add(board.NewMove(board.Square(int(to)-9), to, board.FlagCapture, pawn, pos.Mailbox[to]))
			}

			if epSq != board.NoSquare {
				epAtk := normalPawns & board.PawnAttacks[board.Black][epSq]
				for epAtk != 0 {
					from := epAtk.PopLSB()
					list.Add(board.NewMove(from, epSq, board.FlagEnPassant, pawn, board.BlackPawn))
				}
			}
		}

		if promoPawns != 0 {
			promoPush := promoPawns.ShiftNorth() & empty
			for promoPush != 0 {
				to := promoPush.PopLSB()
				from := board.Square(int(to) - 8)
				if includeCaptures {
					list.Add(board.NewMove(from, to, board.FlagPromoQueen, pawn, board.NoPiece))
				}
				if includeQuiets {
					list.Add(board.NewMove(from, to, board.FlagPromoRook, pawn, board.NoPiece))
					list.Add(board.NewMove(from, to, board.FlagPromoBishop, pawn, board.NoPiece))
					list.Add(board.NewMove(from, to, board.FlagPromoKnight, pawn, board.NoPiece))
				}
			}

			promoCapL := promoPawns.ShiftNorthWest() & enemies
			for promoCapL != 0 {
				to := promoCapL.PopLSB()
				from := board.Square(int(to) - 7)
				cap := pos.Mailbox[to]
				if includeCaptures {
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureQueen, pawn, cap))
				}
				if includeQuiets {
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureRook, pawn, cap))
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureBishop, pawn, cap))
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureKnight, pawn, cap))
				}
			}

			promoCapR := promoPawns.ShiftNorthEast() & enemies
			for promoCapR != 0 {
				to := promoCapR.PopLSB()
				from := board.Square(int(to) - 9)
				cap := pos.Mailbox[to]
				if includeCaptures {
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureQueen, pawn, cap))
				}
				if includeQuiets {
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureRook, pawn, cap))
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureBishop, pawn, cap))
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureKnight, pawn, cap))
				}
			}
		}
	} else {
		promoPawns := pawns & board.Rank2BB
		normalPawns := pawns &^ board.Rank2BB

		if includeQuiets {
			single := normalPawns.ShiftSouth() & empty
			double := (single & board.Rank6BB).ShiftSouth() & empty
			for single != 0 {
				to := single.PopLSB()
				list.Add(board.NewMove(board.Square(int(to)+8), to, board.FlagQuiet, pawn, board.NoPiece))
			}
			for double != 0 {
				to := double.PopLSB()
				list.Add(board.NewMove(board.Square(int(to)+16), to, board.FlagDoublePawn, pawn, board.NoPiece))
			}
		}

		if includeCaptures {
			capL := normalPawns.ShiftSouthWest() & enemies
			for capL != 0 {
				to := capL.PopLSB()
				list.Add(board.NewMove(board.Square(int(to)+9), to, board.FlagCapture, pawn, pos.Mailbox[to]))
			}
			capR := normalPawns.ShiftSouthEast() & enemies
			for capR != 0 {
				to := capR.PopLSB()
				list.Add(board.NewMove(board.Square(int(to)+7), to, board.FlagCapture, pawn, pos.Mailbox[to]))
			}

			if epSq != board.NoSquare {
				epAtk := normalPawns & board.PawnAttacks[board.White][epSq]
				for epAtk != 0 {
					from := epAtk.PopLSB()
					list.Add(board.NewMove(from, epSq, board.FlagEnPassant, pawn, board.WhitePawn))
				}
			}
		}

		if promoPawns != 0 {
			promoPush := promoPawns.ShiftSouth() & empty
			for promoPush != 0 {
				to := promoPush.PopLSB()
				from := board.Square(int(to) + 8)
				if includeCaptures {
					list.Add(board.NewMove(from, to, board.FlagPromoQueen, pawn, board.NoPiece))
				}
				if includeQuiets {
					list.Add(board.NewMove(from, to, board.FlagPromoRook, pawn, board.NoPiece))
					list.Add(board.NewMove(from, to, board.FlagPromoBishop, pawn, board.NoPiece))
					list.Add(board.NewMove(from, to, board.FlagPromoKnight, pawn, board.NoPiece))
				}
			}

			promoCapL := promoPawns.ShiftSouthWest() & enemies
			for promoCapL != 0 {
				to := promoCapL.PopLSB()
				from := board.Square(int(to) + 9)
				cap := pos.Mailbox[to]
				if includeCaptures {
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureQueen, pawn, cap))
				}
				if includeQuiets {
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureRook, pawn, cap))
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureBishop, pawn, cap))
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureKnight, pawn, cap))
				}
			}

			promoCapR := promoPawns.ShiftSouthEast() & enemies
			for promoCapR != 0 {
				to := promoCapR.PopLSB()
				from := board.Square(int(to) + 7)
				cap := pos.Mailbox[to]
				if includeCaptures {
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureQueen, pawn, cap))
				}
				if includeQuiets {
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureRook, pawn, cap))
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureBishop, pawn, cap))
					list.Add(board.NewMove(from, to, board.FlagPromoCaptureKnight, pawn, cap))
				}
			}
		}
	}

	targetMask := ^pos.Colors[us]
	if mode == genCaptures {
		targetMask = enemies
	} else if mode == genQuiets {
		targetMask = empty
	}

	// 2. Knights
	knight := board.MakePiece(us, board.Knight)
	knights := pos.Pieces[knight]
	for knights != 0 {
		from := knights.PopLSB()
		atk := board.KnightAttacks[from] & targetMask
		emitPieceMoves(pos, list, from, knight, atk, enemies, mode)
	}

	// 3. Bishops
	bishop := board.MakePiece(us, board.Bishop)
	bishops := pos.Pieces[bishop]
	for bishops != 0 {
		from := bishops.PopLSB()
		atk := board.GetBishopAttacks(from, pos.AllPieces) & targetMask
		emitPieceMoves(pos, list, from, bishop, atk, enemies, mode)
	}

	// 4. Rooks
	rook := board.MakePiece(us, board.Rook)
	rooks := pos.Pieces[rook]
	for rooks != 0 {
		from := rooks.PopLSB()
		atk := board.GetRookAttacks(from, pos.AllPieces) & targetMask
		emitPieceMoves(pos, list, from, rook, atk, enemies, mode)
	}

	// 5. Queens
	queen := board.MakePiece(us, board.Queen)
	queens := pos.Pieces[queen]
	for queens != 0 {
		from := queens.PopLSB()
		atk := board.GetQueenAttacks(from, pos.AllPieces) & targetMask
		emitPieceMoves(pos, list, from, queen, atk, enemies, mode)
	}

	// 6. King
	king := board.MakePiece(us, board.King)
	kingSq := pos.KingSquare(us)
	kingAtk := board.KingAttacks[kingSq] & targetMask
	emitPieceMoves(pos, list, kingSq, king, kingAtk, enemies, mode)

	// 7. Castling (Doc 6 #3: B1/B8 only checked for emptiness, E/F/G and E/D/C checked for attacks)
	if includeQuiets {
		castling := pos.State().Castling
		if us == board.White {
			if (castling&board.WhiteOO) != 0 &&
				(pos.AllPieces&(board.SquareBB(board.F1)|board.SquareBB(board.G1))) == 0 &&
				!pos.IsSquareAttacked(board.E1, board.Black) &&
				!pos.IsSquareAttacked(board.F1, board.Black) &&
				!pos.IsSquareAttacked(board.G1, board.Black) {
				list.Add(board.NewMove(board.E1, board.G1, board.FlagKingCastle, board.WhiteKing, board.NoPiece))
			}
			if (castling&board.WhiteOOO) != 0 &&
				(pos.AllPieces&(board.SquareBB(board.B1)|board.SquareBB(board.C1)|board.SquareBB(board.D1))) == 0 &&
				!pos.IsSquareAttacked(board.E1, board.Black) &&
				!pos.IsSquareAttacked(board.D1, board.Black) &&
				!pos.IsSquareAttacked(board.C1, board.Black) {
				list.Add(board.NewMove(board.E1, board.C1, board.FlagQueenCastle, board.WhiteKing, board.NoPiece))
			}
		} else {
			if (castling&board.BlackOO) != 0 &&
				(pos.AllPieces&(board.SquareBB(board.F8)|board.SquareBB(board.G8))) == 0 &&
				!pos.IsSquareAttacked(board.E8, board.White) &&
				!pos.IsSquareAttacked(board.F8, board.White) &&
				!pos.IsSquareAttacked(board.G8, board.White) {
				list.Add(board.NewMove(board.E8, board.G8, board.FlagKingCastle, board.BlackKing, board.NoPiece))
			}
			if (castling&board.BlackOOO) != 0 &&
				(pos.AllPieces&(board.SquareBB(board.B8)|board.SquareBB(board.C8)|board.SquareBB(board.D8))) == 0 &&
				!pos.IsSquareAttacked(board.E8, board.White) &&
				!pos.IsSquareAttacked(board.D8, board.White) &&
				!pos.IsSquareAttacked(board.C8, board.White) {
				list.Add(board.NewMove(board.E8, board.C8, board.FlagQueenCastle, board.BlackKing, board.NoPiece))
			}
		}
	}
}

func emitPieceMoves(pos *board.Position, list *board.MoveList, from board.Square, moved board.Piece, atk, enemies board.Bitboard, mode uint8) {
	if mode != genQuiets {
		caps := atk & enemies
		for caps != 0 {
			to := caps.PopLSB()
			list.Add(board.NewMove(from, to, board.FlagCapture, moved, pos.Mailbox[to]))
		}
	}
	if mode != genCaptures {
		quiets := atk &^ enemies
		for quiets != 0 {
			to := quiets.PopLSB()
			list.Add(board.NewMove(from, to, board.FlagQuiet, moved, board.NoPiece))
		}
	}
}
