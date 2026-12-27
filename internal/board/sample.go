package board

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

const (
	SampleRecordSize  = 32
	SampleOutcomeLoss = uint8(0) // White lost (0.0)
	SampleOutcomeDraw = uint8(1) // Draw (0.5)
	SampleOutcomeWin  = uint8(2) // White won (1.0)

	sampleMaxAbsScore = int16(10000)
)

type SampleRecord struct {
	Occupancy   uint64
	Pieces      [16]uint8
	SideToMove  uint8
	Castling    uint8
	WhiteScore  int16
	WhiteResult uint8
	Ply         uint8
	EpSquare    uint8
	Rule50      uint8
}

func PackSample(pos *Position, whiteScore int16, whiteResult uint8, ply uint8) [SampleRecordSize]byte {
	var buf [SampleRecordSize]byte

	occ := uint64(pos.AllPieces)
	binary.LittleEndian.PutUint64(buf[0:8], occ)

	for i := 8; i < 24; i++ {
		buf[i] = 0xFF
	}

	bb := pos.AllPieces
	k := 0
	for bb != 0 && k < 32 {
		sq := bb.PopLSB()
		pc := uint8(pos.Mailbox[sq]) & 0x0F
		byteIdx := 8 + (k >> 1)
		if (k & 1) == 0 {
			buf[byteIdx] = (buf[byteIdx] & 0xF0) | pc
		} else {
			buf[byteIdx] = (buf[byteIdx] & 0x0F) | (pc << 4)
		}
		k++
	}

	st := pos.State()
	buf[24] = uint8(pos.SideToMove)
	buf[25] = uint8(st.Castling)

	if whiteScore > sampleMaxAbsScore {
		whiteScore = sampleMaxAbsScore
	} else if whiteScore < -sampleMaxAbsScore {
		whiteScore = -sampleMaxAbsScore
	}
	binary.LittleEndian.PutUint16(buf[26:28], uint16(whiteScore))

	buf[28] = whiteResult
	buf[29] = ply
	buf[30] = uint8(st.EpSquare)

	rule50 := st.HalfMoveClock
	if rule50 > 255 {
		rule50 = 255
	}
	buf[31] = uint8(rule50)

	return buf
}

func UnpackSample(buf [SampleRecordSize]byte) (rec SampleRecord, pos Position, err error) {
	rec.Occupancy = binary.LittleEndian.Uint64(buf[0:8])
	copy(rec.Pieces[:], buf[8:24])
	rec.SideToMove = buf[24]
	rec.Castling = buf[25]
	rec.WhiteScore = int16(binary.LittleEndian.Uint16(buf[26:28]))
	rec.WhiteResult = buf[28]
	rec.Ply = buf[29]
	rec.EpSquare = buf[30]
	rec.Rule50 = buf[31]

	pieceCount := bits.OnesCount64(rec.Occupancy)
	if pieceCount > 32 {
		return rec, pos, errors.New("sample occupancy exceeds 32 pieces")
	}
	if rec.SideToMove > uint8(Black) {
		return rec, pos, errors.New("invalid side to move in sample record")
	}
	if rec.Castling > uint8(AllCastling) {
		return rec, pos, errors.New("invalid castling rights in sample record")
	}
	if rec.WhiteResult > SampleOutcomeWin {
		return rec, pos, errors.New("invalid outcome in sample record")
	}
	if rec.EpSquare > uint8(NoSquare) {
		return rec, pos, errors.New("invalid en passant square in sample record")
	}

	var whiteKings, blackKings int
	for k := 0; k < pieceCount; k++ {
		b := rec.Pieces[k>>1]
		var nib uint8
		if (k & 1) == 0 {
			nib = b & 0x0F
		} else {
			nib = (b >> 4) & 0x0F
		}
		if nib >= uint8(NoPiece) {
			return rec, pos, errors.New("invalid piece nibble in sample record")
		}
		if Piece(nib) == WhiteKing {
			whiteKings++
		} else if Piece(nib) == BlackKing {
			blackKings++
		}
	}
	for k := pieceCount; k < 32; k++ {
		b := rec.Pieces[k>>1]
		var nib uint8
		if (k & 1) == 0 {
			nib = b & 0x0F
		} else {
			nib = (b >> 4) & 0x0F
		}
		if nib != 0x0F {
			return rec, pos, errors.New("non-padding nibble in unused sample slot")
		}
	}
	if whiteKings != 1 || blackKings != 1 {
		return rec, pos, errors.New("sample record must contain exactly one white king and one black king")
	}

	for sq := 0; sq < 64; sq++ {
		pos.Mailbox[sq] = NoPiece
	}

	bb := Bitboard(rec.Occupancy)
	k := 0
	for bb != 0 {
		sq := bb.PopLSB()
		b := rec.Pieces[k>>1]
		var nib uint8
		if (k & 1) == 0 {
			nib = b & 0x0F
		} else {
			nib = (b >> 4) & 0x0F
		}
		pc := Piece(nib)
		sqBB := SquareBB(sq)
		pos.Pieces[pc] |= sqBB
		pos.Colors[pc.Color()] |= sqBB
		pos.AllPieces |= sqBB
		pos.Mailbox[sq] = pc
		k++
	}

	pos.SideToMove = Color(rec.SideToMove)
	pos.FullMoveNumber = uint16(rec.Ply)/2 + 1
	pos.HistPly = 0
	pos.States[0] = StateInfo{
		Castling:      CastlingRights(rec.Castling),
		EpSquare:      Square(rec.EpSquare),
		HalfMoveClock: uint16(rec.Rule50),
		CapturedPiece: NoPiece,
	}
	pos.States[0].Hash = pos.ComputeHash()

	return rec, pos, nil
}
