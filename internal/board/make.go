package board

import "github.com/sushantpardhi/scylla/internal/nnue"

func (p *Position) MakeMove(m Move) bool {
	return p.makeMoveInternal(m, true, ^Bitboard(0))
}

// MakeMoveChecked skips IsSquareAttacked when !inCheck, not a king/EP move, and from-square is not pinned.
func (p *Position) MakeMoveChecked(m Move, inCheck bool, pinned Bitboard) bool {
	return p.makeMoveInternal(m, inCheck, pinned)
}

func (p *Position) makeMoveInternal(m Move, inCheck bool, pinned Bitboard) bool {
	us := p.SideToMove & 1
	them := us ^ 1
	from := m.From() & 63
	to := m.To() & 63
	flags := m.Flags()
	moved := m.MovedPiece()
	captured := m.CapturedPiece()

	hp := p.HistPly
	if hp < 0 || hp >= MaxGamePly-1 {
		return false
	}
	prev := &p.States[hp]
	next := &p.States[hp+1]
	p.HistPly = hp + 1

	h := prev.Hash
	ph := prev.PawnHash
	nph := prev.NonPawnHash
	mih := prev.MinorHash
	mah := prev.MajorHash
	if prev.EpSquare != NoSquare {
		h ^= ZobristEP[prev.EpSquare.File()&7]
	}

	prevCastle := prev.Castling & 15
	newCastling := prevCastle & CastlingRightsMask[from] & CastlingRightsMask[to]
	h ^= ZobristCastling[prevCastle] ^ ZobristCastling[newCastling]

	next.Castling = newCastling
	next.EpSquare = NoSquare
	next.CapturedPiece = captured
	isCap := m.IsCapture()
	if moved.Type() == Pawn || isCap {
		next.HalfMoveClock = 0
	} else {
		next.HalfMoveClock = prev.HalfMoveClock + 1
	}

	// 1. Remove captured piece (normal capture, capture-promotion, or en passant).
	capSq := to
	if isCap {
		if flags == FlagEnPassant {
			if us == White {
				capSq = (to - 8) & 63
			} else {
				capSq = (to + 8) & 63
			}
		}
		if captured >= NoPiece || captured.Type() == King {
			p.HistPly = hp
			return false
		}
		capBB := SquareBB(capSq)
		p.Pieces[captured] &^= capBB
		p.Colors[them] &^= capBB
		p.AllPieces &^= capBB
		p.Mailbox[capSq] = NoPiece
		capKey := ZobristPiece[captured][capSq]
		h ^= capKey
		switch captured.Type() {
		case Pawn:
			ph ^= capKey
		case Knight, Bishop:
			nph[them] ^= capKey
			mih ^= capKey
		case Rook, Queen:
			nph[them] ^= capKey
			mah ^= capKey
		default:
			nph[them] ^= capKey
		}
	}

	// 2. Move piece from -> to (replacing with promoted piece when applicable).
	fromBB := SquareBB(from)
	toBB := SquareBB(to)
	movedIdx := moved
	if movedIdx >= NoPiece {
		p.HistPly = hp
		return false
	}

	p.Pieces[movedIdx] &^= fromBB
	p.Colors[us] &^= fromBB
	p.AllPieces &^= fromBB
	p.Mailbox[from] = NoPiece
	fromKey := ZobristPiece[movedIdx][from]
	h ^= fromKey
	switch movedIdx.Type() {
	case Pawn:
		ph ^= fromKey
	case Knight, Bishop:
		nph[us] ^= fromKey
		mih ^= fromKey
	case Rook, Queen:
		nph[us] ^= fromKey
		mah ^= fromKey
	default:
		nph[us] ^= fromKey
	}

	placed := movedIdx
	if m.IsPromotion() {
		placed = MakePiece(us, m.PromoPieceType())
		if placed >= NoPiece {
			placed = movedIdx
		}
	}
	p.Pieces[placed] |= toBB
	p.Colors[us] |= toBB
	p.AllPieces |= toBB
	p.Mailbox[to] = placed
	toKey := ZobristPiece[placed][to]
	h ^= toKey
	switch placed.Type() {
	case Pawn:
		ph ^= toKey
	case Knight, Bishop:
		nph[us] ^= toKey
		mih ^= toKey
	case Rook, Queen:
		nph[us] ^= toKey
		mah ^= toKey
	default:
		nph[us] ^= toKey
	}

	// 3. Handle double pawn push EP square and castling rook moves.
	var rFrom, rTo Square
	var rook Piece
	switch flags {
	case FlagDoublePawn:
		epSq := Square((int(from) + int(to)) >> 1)
		next.EpSquare = epSq
		h ^= ZobristEP[epSq.File()&7]
	case FlagKingCastle:
		rFrom, rTo = H1, F1
		if us == Black {
			rFrom, rTo = H8, F8
		}
		rook = MakePiece(us, Rook)
		rBB := SquareBB(rFrom) | SquareBB(rTo)
		p.Pieces[rook] ^= rBB
		p.Colors[us] ^= rBB
		p.AllPieces ^= rBB
		p.Mailbox[rFrom] = NoPiece
		p.Mailbox[rTo] = rook
		rKey := ZobristPiece[rook][rFrom] ^ ZobristPiece[rook][rTo]
		h ^= rKey
		nph[us] ^= rKey
		mah ^= rKey
	case FlagQueenCastle:
		rFrom, rTo = A1, D1
		if us == Black {
			rFrom, rTo = A8, D8
		}
		rook = MakePiece(us, Rook)
		rBB := SquareBB(rFrom) | SquareBB(rTo)
		p.Pieces[rook] ^= rBB
		p.Colors[us] ^= rBB
		p.AllPieces ^= rBB
		p.Mailbox[rFrom] = NoPiece
		p.Mailbox[rTo] = rook
		rKey := ZobristPiece[rook][rFrom] ^ ZobristPiece[rook][rTo]
		h ^= rKey
		nph[us] ^= rKey
		mah ^= rKey
	}

	h ^= ZobristSide
	next.Hash = h
	next.PawnHash = ph
	next.NonPawnHash = nph
	next.MinorHash = mih
	next.MajorHash = mah

	p.SideToMove = them
	if us == Black {
		p.FullMoveNumber++
	}

	if inCheck || movedIdx.Type() == King || flags == FlagEnPassant || (pinned&fromBB) != 0 {
		if p.IsSquareAttacked(p.KingSquare(us), them) {
			p.UnmakeMove(m)
			return false
		}
	}

	if p.UseNNUE && p.Net != nil {
		p.InvalidateAcc(p.HistPly)
		d := &p.accDeltas[p.HistPly]
		d.refreshMask = 0
		if p.Net.Version == nnue.FormatVersion3 {
			if moved.Type() == King && p.Net.NeedsKingRefresh(uint8(us), uint8(from), uint8(to)) {
				d.refreshMask = 1 << uint8(us)
			}
			d.wKingSq = uint8(p.KingSquare(White))
			d.bKingSq = uint8(p.KingSquare(Black))
		}
		switch flags {
		case FlagQuiet, FlagDoublePawn:
			d.kind = accDeltaAddSub
			d.add1P, d.add1Sq = uint8(moved), uint8(to)
			d.sub1P, d.sub1Sq = uint8(moved), uint8(from)
		case FlagCapture:
			d.kind = accDeltaAddSubSub
			d.add1P, d.add1Sq = uint8(moved), uint8(to)
			d.sub1P, d.sub1Sq = uint8(moved), uint8(from)
			d.sub2P, d.sub2Sq = uint8(captured), uint8(to)
		case FlagEnPassant:
			d.kind = accDeltaAddSubSub
			d.add1P, d.add1Sq = uint8(moved), uint8(to)
			d.sub1P, d.sub1Sq = uint8(moved), uint8(from)
			d.sub2P, d.sub2Sq = uint8(captured), uint8(capSq)
		case FlagKingCastle, FlagQueenCastle:
			d.kind = accDeltaAddAddSubSub
			d.add1P, d.add1Sq = uint8(moved), uint8(to)
			d.add2P, d.add2Sq = uint8(rook), uint8(rTo)
			d.sub1P, d.sub1Sq = uint8(moved), uint8(from)
			d.sub2P, d.sub2Sq = uint8(rook), uint8(rFrom)
		case FlagPromoKnight, FlagPromoBishop, FlagPromoRook, FlagPromoQueen:
			d.kind = accDeltaAddSub
			d.add1P, d.add1Sq = uint8(placed), uint8(to)
			d.sub1P, d.sub1Sq = uint8(moved), uint8(from)
		case FlagPromoCaptureKnight, FlagPromoCaptureBishop, FlagPromoCaptureRook, FlagPromoCaptureQueen:
			d.kind = accDeltaAddSubSub
			d.add1P, d.add1Sq = uint8(placed), uint8(to)
			d.sub1P, d.sub1Sq = uint8(moved), uint8(from)
			d.sub2P, d.sub2Sq = uint8(captured), uint8(to)
		}
	}
	return true
}

func (p *Position) UnmakeMove(m Move) {
	p.SideToMove = p.SideToMove.Flip()
	us := p.SideToMove
	them := us.Flip()
	if us == Black {
		p.FullMoveNumber--
	}

	from := m.From()
	to := m.To()
	flags := m.Flags()
	moved := m.MovedPiece()
	captured := m.CapturedPiece()

	switch flags {
	case FlagKingCastle:
		rFrom, rTo := H1, F1
		if us == Black {
			rFrom, rTo = H8, F8
		}
		rook := MakePiece(us, Rook)
		rBB := SquareBB(rFrom) | SquareBB(rTo)
		p.Pieces[rook] ^= rBB
		p.Colors[us] ^= rBB
		p.AllPieces ^= rBB
		p.Mailbox[rTo] = NoPiece
		p.Mailbox[rFrom] = rook
	case FlagQueenCastle:
		rFrom, rTo := A1, D1
		if us == Black {
			rFrom, rTo = A8, D8
		}
		rook := MakePiece(us, Rook)
		rBB := SquareBB(rFrom) | SquareBB(rTo)
		p.Pieces[rook] ^= rBB
		p.Colors[us] ^= rBB
		p.AllPieces ^= rBB
		p.Mailbox[rTo] = NoPiece
		p.Mailbox[rFrom] = rook
	}

	placed := moved
	if m.IsPromotion() {
		placed = MakePiece(us, m.PromoPieceType())
	}
	fromBB := SquareBB(from)
	toBB := SquareBB(to)

	p.Pieces[placed] &^= toBB
	p.Colors[us] &^= toBB
	p.AllPieces &^= toBB
	p.Mailbox[to] = NoPiece

	p.Pieces[moved] |= fromBB
	p.Colors[us] |= fromBB
	p.AllPieces |= fromBB
	p.Mailbox[from] = moved

	if m.IsCapture() {
		capSq := to
		if flags == FlagEnPassant {
			if us == White {
				capSq = Square(int(to) - 8)
			} else {
				capSq = Square(int(to) + 8)
			}
		}
		capBB := SquareBB(capSq)
		p.Pieces[captured] |= capBB
		p.Colors[them] |= capBB
		p.AllPieces |= capBB
		p.Mailbox[capSq] = captured
	}

	p.HistPly--
}

func (p *Position) MakeNullMove() {
	prev := &p.States[p.HistPly]
	next := &p.States[p.HistPly+1]
	p.HistPly++

	h := prev.Hash
	if prev.EpSquare != NoSquare {
		h ^= ZobristEP[prev.EpSquare.File()]
	}
	h ^= ZobristSide

	next.Hash = h
	next.PawnHash = prev.PawnHash
	next.NonPawnHash = prev.NonPawnHash
	next.MinorHash = prev.MinorHash
	next.MajorHash = prev.MajorHash
	next.Castling = prev.Castling
	next.EpSquare = NoSquare
	next.HalfMoveClock = prev.HalfMoveClock + 1
	next.CapturedPiece = NoPiece

	if p.UseNNUE && p.Net != nil {
		p.InvalidateAcc(p.HistPly)
		p.accDeltas[p.HistPly].kind = accDeltaCopy
		p.accDeltas[p.HistPly].refreshMask = 0
	}

	p.SideToMove = p.SideToMove.Flip()
	if p.SideToMove == White {
		p.FullMoveNumber++
	}
}

func (p *Position) UnmakeNullMove() {
	p.SideToMove = p.SideToMove.Flip()
	if p.SideToMove == Black {
		p.FullMoveNumber--
	}
	p.HistPly--
}
