package board

import "github.com/sushantpardhi/scylla/internal/nnue"

const (
	MaxGamePly  = 1024
	AccRingSize = 256 // power of 2, > MaxPly (128)
	AccRingMask = AccRingSize - 1
	StartFEN    = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"
)

const (
	accDeltaNone         uint8 = 0
	accDeltaCopy         uint8 = 1
	accDeltaAddSub       uint8 = 2
	accDeltaAddSubSub    uint8 = 3
	accDeltaAddAddSubSub uint8 = 4
	accDeltaRefresh      uint8 = 5
)

type accDelta struct {
	kind        uint8
	refreshMask uint8
	add1P       uint8
	add1Sq      uint8
	add2P       uint8
	add2Sq      uint8
	sub1P       uint8
	sub1Sq      uint8
	sub2P       uint8
	sub2Sq      uint8
	wKingSq     uint8
	bKingSq     uint8
}

// StateInfo holds lightweight irreversible state for ply HistPly.
type StateInfo struct {
	Hash          uint64
	PawnHash      uint64
	NonPawnHash   [2]uint64
	MinorHash     uint64
	MajorHash     uint64
	Castling      CastlingRights
	EpSquare      Square
	HalfMoveClock uint16
	CapturedPiece Piece
}

type Position struct {
	Pieces         [12]Bitboard
	Colors         [2]Bitboard
	AllPieces      Bitboard
	Mailbox        [64]Piece
	SideToMove     Color
	FullMoveNumber uint16
	HistPly        int
	States         [MaxGamePly]StateInfo

	UseNNUE     bool
	Net         *nnue.Network
	AccStack    [AccRingSize]nnue.Accumulator
	accValidPly [AccRingSize]int16 // stores hp+1 when slot holds valid acc for ply hp; 0 = invalid
	accDeltas   [MaxGamePly]accDelta
	finny       *nnue.FinnyTable
}

func (p *Position) SetAccValid(hp int) {
	p.accValidPly[hp&AccRingMask] = int16(hp + 1)
}

func (p *Position) InvalidateAcc(hp int) {
	slot := hp & AccRingMask
	p.AccStack[slot].Computed = false
	p.accValidPly[slot] = 0
}

func (p *Position) ResetAccTags() {
	p.accValidPly = [AccRingSize]int16{}
}

func (p *Position) ensureFinny() *nnue.FinnyTable {
	if p.finny == nil {
		p.finny = &nnue.FinnyTable{}
	}
	return p.finny
}

func NewPosition() *Position {
	p := &Position{}
	_ = p.LoadFEN(StartFEN)
	return p
}

func (p *Position) State() *StateInfo         { return &p.States[p.HistPly] }
func (p *Position) Hash() uint64              { return p.States[p.HistPly].Hash }
func (p *Position) PawnHash() uint64          { return p.States[p.HistPly].PawnHash }
func (p *Position) NonPawnHash(c Color) uint64 { return p.States[p.HistPly].NonPawnHash[c] }
func (p *Position) MinorHash() uint64         { return p.States[p.HistPly].MinorHash }
func (p *Position) MajorHash() uint64         { return p.States[p.HistPly].MajorHash }
func (p *Position) PieceCount() int           { return p.AllPieces.Count() }

func (p *Position) AttachNNUE(net *nnue.Network, enabled bool) {
	p.Net = net
	p.UseNNUE = enabled && net != nil
	p.ResetAccTags()
	if p.UseNNUE {
		slot := p.HistPly & AccRingMask
		p.AccStack[slot].Refresh(p.Net, p.RawPieceBitboards())
		p.accValidPly[slot] = int16(p.HistPly + 1)
	} else {
		p.AccStack[p.HistPly&AccRingMask].Computed = false
	}
}

// EnsureAcc lazily materializes the NNUE accumulator at HistPly from the nearest computed ancestor.
func (p *Position) EnsureAcc() *nnue.Accumulator {
	cur := p.HistPly
	curSlot := cur & AccRingMask
	if p.accValidPly[curSlot] == int16(cur+1) && p.AccStack[curSlot].Computed {
		return &p.AccStack[curSlot]
	}

	k := cur - 1
	minK := cur - AccRingSize + 1
	if minK < 0 {
		minK = 0
	}
	for k >= minK {
		ks := k & AccRingMask
		if p.accValidPly[ks] == int16(k+1) && p.AccStack[ks].Computed {
			break
		}
		k--
	}
	if k < minK {
		p.AccStack[curSlot].Refresh(p.Net, p.RawPieceBitboards())
		p.accValidPly[curSlot] = int16(cur + 1)
		return &p.AccStack[curSlot]
	}

	h := p.Net.HiddenSizeDim
	if h == 0 {
		h = nnue.HiddenSize
	}

	if p.Net.Version == nnue.FormatVersion3 {
		var mask uint8
		for i := k + 1; i <= cur; i++ {
			mask |= p.accDeltas[i].refreshMask
			if p.accDeltas[i].kind == accDeltaRefresh {
				mask = 3
				break
			}
		}
		if mask == 0 {
			for i := k + 1; i <= cur; i++ {
				d := &p.accDeltas[i]
				dstSlot := i & AccRingMask
				srcSlot := (i - 1) & AccRingMask
				switch d.kind {
				case accDeltaCopy:
					p.AccStack[dstSlot].CopyFromWidth(&p.AccStack[srcSlot], h)
				case accDeltaAddSub:
					p.AccStack[dstSlot].UpdateAddSubWithKings(&p.AccStack[srcSlot], p.Net, d.add1P, d.add1Sq, d.sub1P, d.sub1Sq, d.wKingSq, d.bKingSq)
				case accDeltaAddSubSub:
					p.AccStack[dstSlot].UpdateAddSubSubWithKings(&p.AccStack[srcSlot], p.Net, d.add1P, d.add1Sq, d.sub1P, d.sub1Sq, d.sub2P, d.sub2Sq, d.wKingSq, d.bKingSq)
				case accDeltaAddAddSubSub:
					p.AccStack[dstSlot].UpdateAddAddSubSubWithKings(&p.AccStack[srcSlot], p.Net, d.add1P, d.add1Sq, d.add2P, d.add2Sq, d.sub1P, d.sub1Sq, d.sub2P, d.sub2Sq, d.wKingSq, d.bKingSq)
				default:
					ft := p.ensureFinny()
					raw := p.RawPieceBitboards()
					ft.RefreshPerspective(&p.AccStack[curSlot].Vals[0], p.Net, 0, raw, uint8(p.KingSquare(White)))
					ft.RefreshPerspective(&p.AccStack[curSlot].Vals[1], p.Net, 1, raw, uint8(p.KingSquare(Black)))
					p.AccStack[curSlot].Computed = true
					p.accValidPly[curSlot] = int16(cur + 1)
					return &p.AccStack[curSlot]
				}
				p.accValidPly[dstSlot] = int16(i + 1)
			}
			return &p.AccStack[curSlot]
		}

		ft := p.ensureFinny()
		raw := p.RawPieceBitboards()
		wKing := uint8(p.KingSquare(White))
		bKing := uint8(p.KingSquare(Black))
		if mask == 3 {
			ft.RefreshPerspective(&p.AccStack[curSlot].Vals[0], p.Net, 0, raw, wKing)
			ft.RefreshPerspective(&p.AccStack[curSlot].Vals[1], p.Net, 1, raw, bKing)
			p.AccStack[curSlot].Computed = true
			p.accValidPly[curSlot] = int16(cur + 1)
			return &p.AccStack[curSlot]
		}

		// Only one perspective crossed a king-bucket/mirror boundary; update the other incrementally.
		refreshP := uint8(0)
		incP := uint8(1)
		refreshKing := wKing
		if mask == 2 {
			refreshP = 1
			incP = 0
			refreshKing = bKing
		}
		incFailed := false
		for i := k + 1; i <= cur; i++ {
			d := &p.accDeltas[i]
			dstSlot := i & AccRingMask
			srcSlot := (i - 1) & AccRingMask
			kingSq := d.bKingSq
			if incP == 0 {
				kingSq = d.wKingSq
			}
			switch d.kind {
			case accDeltaCopy:
				copy(p.AccStack[dstSlot].Vals[incP][:h], p.AccStack[srcSlot].Vals[incP][:h])
			case accDeltaAddSub:
				p.AccStack[dstSlot].UpdatePerspectiveAddSub(&p.AccStack[srcSlot], p.Net, incP, d.add1P, d.add1Sq, d.sub1P, d.sub1Sq, kingSq)
			case accDeltaAddSubSub:
				p.AccStack[dstSlot].UpdatePerspectiveAddSubSub(&p.AccStack[srcSlot], p.Net, incP, d.add1P, d.add1Sq, d.sub1P, d.sub1Sq, d.sub2P, d.sub2Sq, kingSq)
			case accDeltaAddAddSubSub:
				p.AccStack[dstSlot].UpdatePerspectiveAddAddSubSub(&p.AccStack[srcSlot], p.Net, incP, d.add1P, d.add1Sq, d.add2P, d.add2Sq, d.sub1P, d.sub1Sq, d.sub2P, d.sub2Sq, kingSq)
			default:
				incFailed = true
			}
			if incFailed {
				break
			}
		}
		if incFailed {
			incKing := bKing
			if incP == 0 {
				incKing = wKing
			}
			ft.RefreshPerspective(&p.AccStack[curSlot].Vals[incP], p.Net, incP, raw, incKing)
		}
		ft.RefreshPerspective(&p.AccStack[curSlot].Vals[refreshP], p.Net, refreshP, raw, refreshKing)
		p.AccStack[curSlot].Computed = true
		p.accValidPly[curSlot] = int16(cur + 1)
		return &p.AccStack[curSlot]
	}

	for i := k + 1; i <= cur; i++ {
		d := &p.accDeltas[i]
		dstSlot := i & AccRingMask
		srcSlot := (i - 1) & AccRingMask
		switch d.kind {
		case accDeltaCopy:
			p.AccStack[dstSlot].CopyFromWidth(&p.AccStack[srcSlot], h)
		case accDeltaAddSub:
			p.AccStack[dstSlot].UpdateAddSub(&p.AccStack[srcSlot], p.Net, d.add1P, d.add1Sq, d.sub1P, d.sub1Sq)
		case accDeltaAddSubSub:
			p.AccStack[dstSlot].UpdateAddSubSub(&p.AccStack[srcSlot], p.Net, d.add1P, d.add1Sq, d.sub1P, d.sub1Sq, d.sub2P, d.sub2Sq)
		case accDeltaAddAddSubSub:
			p.AccStack[dstSlot].UpdateAddAddSubSub(&p.AccStack[srcSlot], p.Net, d.add1P, d.add1Sq, d.add2P, d.add2Sq, d.sub1P, d.sub1Sq, d.sub2P, d.sub2Sq)
		default:
			p.AccStack[dstSlot].Refresh(p.Net, p.RawPieceBitboards())
		}
		p.accValidPly[dstSlot] = int16(i + 1)
	}
	return &p.AccStack[curSlot]
}

func (p *Position) RawPieceBitboards() [12]uint64 {
	var raw [12]uint64
	for i := 0; i < 12; i++ {
		raw[i] = uint64(p.Pieces[i])
	}
	return raw
}

func (p *Position) ComputePawnHash() uint64 {
	var ph uint64
	for _, pc := range [2]Piece{WhitePawn, BlackPawn} {
		bb := p.Pieces[pc]
		for bb != 0 {
			sq := bb.PopLSB()
			ph ^= ZobristPiece[pc][sq]
		}
	}
	return ph
}

func (p *Position) ComputeNonPawnHashes() [2]uint64 {
	var nph [2]uint64
	for pc := 0; pc < 12; pc++ {
		piece := Piece(pc)
		if piece.Type() == Pawn {
			continue
		}
		c := piece.Color()
		bb := p.Pieces[pc]
		for bb != 0 {
			sq := bb.PopLSB()
			nph[c] ^= ZobristPiece[pc][sq]
		}
	}
	return nph
}

func (p *Position) ComputeMinorHash() uint64 {
	var mih uint64
	for _, pc := range [4]Piece{WhiteKnight, WhiteBishop, BlackKnight, BlackBishop} {
		bb := p.Pieces[pc]
		for bb != 0 {
			sq := bb.PopLSB()
			mih ^= ZobristPiece[pc][sq]
		}
	}
	return mih
}

func (p *Position) ComputeMajorHash() uint64 {
	var mah uint64
	for _, pc := range [4]Piece{WhiteRook, WhiteQueen, BlackRook, BlackQueen} {
		bb := p.Pieces[pc]
		for bb != 0 {
			sq := bb.PopLSB()
			mah ^= ZobristPiece[pc][sq]
		}
	}
	return mah
}

func (p *Position) ComputeHash() uint64 {
	var h uint64
	for pc := 0; pc < 12; pc++ {
		bb := p.Pieces[pc]
		for bb != 0 {
			sq := bb.PopLSB()
			h ^= ZobristPiece[pc][sq]
		}
	}
	st := p.State()
	h ^= ZobristCastling[st.Castling]
	if st.EpSquare != NoSquare {
		h ^= ZobristEP[st.EpSquare.File()]
	}
	if p.SideToMove == Black {
		h ^= ZobristSide
	}
	return h
}

func (p *Position) KingSquare(c Color) Square {
	return p.Pieces[MakePiece(c, King)].LSB()
}

func (p *Position) HasNonPawnMaterial(c Color) bool {
	return (p.Pieces[MakePiece(c, Knight)] |
		p.Pieces[MakePiece(c, Bishop)] |
		p.Pieces[MakePiece(c, Rook)] |
		p.Pieces[MakePiece(c, Queen)]) != 0
}

func (p *Position) IsRepetition(searchRootPly int) bool {
	st := p.State()
	minPly := p.HistPly - int(st.HalfMoveClock)
	if minPly < 0 {
		minPly = 0
	}
	curHash := st.Hash
	preRootMatches := 0
	for i := p.HistPly - 2; i >= minPly; i -= 2 {
		if p.States[i].Hash == curHash {
			if i >= searchRootPly {
				return true
			}
			preRootMatches++
			if preRootMatches >= 2 {
				return true
			}
		}
	}
	return false
}

func (p *Position) IsFiftyMoveDraw() bool {
	return p.State().HalfMoveClock >= 100
}

func (p *Position) IsInsufficientMaterial() bool {
	if (p.Pieces[WhitePawn] | p.Pieces[BlackPawn] |
		p.Pieces[WhiteRook] | p.Pieces[BlackRook] |
		p.Pieces[WhiteQueen] | p.Pieces[BlackQueen]) != 0 {
		return false
	}
	minors := p.Pieces[WhiteKnight] | p.Pieces[BlackKnight] |
		p.Pieces[WhiteBishop] | p.Pieces[BlackBishop]
	return minors.Count() <= 1
}
