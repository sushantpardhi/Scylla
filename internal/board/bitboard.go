package board

import "math/bits"

type Bitboard uint64

const (
	FileABB Bitboard = 0x0101010101010101
	FileBBB Bitboard = FileABB << 1
	FileCBB Bitboard = FileABB << 2
	FileDBB Bitboard = FileABB << 3
	FileEBB Bitboard = FileABB << 4
	FileFBB Bitboard = FileABB << 5
	FileGBB Bitboard = FileABB << 6
	FileHBB Bitboard = FileABB << 7

	Rank1BB Bitboard = 0x00000000000000FF
	Rank2BB Bitboard = Rank1BB << 8
	Rank3BB Bitboard = Rank1BB << 16
	Rank4BB Bitboard = Rank1BB << 24
	Rank5BB Bitboard = Rank1BB << 32
	Rank6BB Bitboard = Rank1BB << 40
	Rank7BB Bitboard = Rank1BB << 48
	Rank8BB Bitboard = Rank1BB << 56
)

var (
	FileBB          [8]Bitboard
	RankBB          [8]Bitboard
	AdjacentFilesBB [8]Bitboard
	PassedPawnMask  [2][64]Bitboard
)

func init() {
	for f := 0; f < 8; f++ {
		FileBB[f] = FileABB << f
	}
	for r := 0; r < 8; r++ {
		RankBB[r] = Rank1BB << (r * 8)
	}
	for f := 0; f < 8; f++ {
		var adj Bitboard
		if f > 0 {
			adj |= FileBB[f-1]
		}
		if f < 7 {
			adj |= FileBB[f+1]
		}
		AdjacentFilesBB[f] = adj
	}

	for sq := 0; sq < 64; sq++ {
		f := sq & 7
		r := sq >> 3
		fileSpan := FileBB[f] | AdjacentFilesBB[f]

		var whiteAhead Bitboard
		for rr := r + 1; rr < 8; rr++ {
			whiteAhead |= RankBB[rr]
		}
		PassedPawnMask[White][sq] = fileSpan & whiteAhead

		var blackAhead Bitboard
		for rr := r - 1; rr >= 0; rr-- {
			blackAhead |= RankBB[rr]
		}
		PassedPawnMask[Black][sq] = fileSpan & blackAhead
	}
}

func SquareBB(sq Square) Bitboard     { return Bitboard(1) << sq }
func (b Bitboard) Has(sq Square) bool { return (b & (Bitboard(1) << sq)) != 0 }
func (b Bitboard) Count() int         { return bits.OnesCount64(uint64(b)) }
func (b Bitboard) LSB() Square        { return Square(bits.TrailingZeros64(uint64(b))) }

func (b *Bitboard) PopLSB() Square {
	sq := Square(bits.TrailingZeros64(uint64(*b)))
	*b &= *b - 1
	return sq
}

func (b Bitboard) ShiftNorth() Bitboard     { return b << 8 }
func (b Bitboard) ShiftSouth() Bitboard     { return b >> 8 }
func (b Bitboard) ShiftEast() Bitboard      { return (b & ^FileHBB) << 1 }
func (b Bitboard) ShiftWest() Bitboard      { return (b & ^FileABB) >> 1 }
func (b Bitboard) ShiftNorthEast() Bitboard { return (b & ^FileHBB) << 9 }
func (b Bitboard) ShiftNorthWest() Bitboard { return (b & ^FileABB) << 7 }
func (b Bitboard) ShiftSouthEast() Bitboard { return (b & ^FileHBB) >> 7 }
func (b Bitboard) ShiftSouthWest() Bitboard { return (b & ^FileABB) >> 9 }
