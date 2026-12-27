package board

type Move uint32

const NoMove Move = 0

const (
	FlagQuiet              uint8 = 0  // 0b0000
	FlagDoublePawn         uint8 = 1  // 0b0001
	FlagKingCastle         uint8 = 2  // 0b0010
	FlagQueenCastle        uint8 = 3  // 0b0011
	FlagCapture            uint8 = 4  // 0b0100
	FlagEnPassant          uint8 = 5  // 0b0101
	FlagPromoKnight        uint8 = 8  // 0b1000
	FlagPromoBishop        uint8 = 9  // 0b1001
	FlagPromoRook          uint8 = 10 // 0b1010
	FlagPromoQueen         uint8 = 11 // 0b1011
	FlagPromoCaptureKnight uint8 = 12 // 0b1100
	FlagPromoCaptureBishop uint8 = 13 // 0b1101
	FlagPromoCaptureRook   uint8 = 14 // 0b1110
	FlagPromoCaptureQueen  uint8 = 15 // 0b1111
)

var promoChars = [7]byte{0, 0, 'n', 'b', 'r', 'q', 0}

func NewMove(from, to Square, flags uint8, moved, captured Piece) Move {
	return Move(from) |
		(Move(to) << 6) |
		(Move(flags&0xF) << 12) |
		(Move(moved&0xF) << 16) |
		(Move(captured&0xF) << 20)
}

func (m Move) From() Square              { return Square(m & 0x3F) }
func (m Move) To() Square                { return Square((m >> 6) & 0x3F) }
func (m Move) Flags() uint8              { return uint8((m >> 12) & 0xF) }
func (m Move) MovedPiece() Piece         { return Piece((m >> 16) & 0xF) }
func (m Move) CapturedPiece() Piece      { return Piece((m >> 20) & 0xF) }
func (m Move) Key16() uint16             { return uint16(m & 0xFFFF) }
func (m Move) IsCapture() bool           { return (m.Flags() & 0x4) != 0 }
func (m Move) IsEnPassant() bool         { return m.Flags() == FlagEnPassant }
func (m Move) IsCastle() bool            { return m.Flags() == FlagKingCastle || m.Flags() == FlagQueenCastle }
func (m Move) IsPromotion() bool         { return (m.Flags() & 0x8) != 0 }
func (m Move) PromoPieceType() PieceType { return PieceType((m.Flags() & 0x3) + uint8(Knight)) }

func (m Move) UCI() string {
	if m == NoMove {
		return "0000"
	}
	from := m.From()
	to := m.To()
	if from >= NoSquare || to >= NoSquare {
		return "0000"
	}
	fStr := squareNames[from]
	tStr := squareNames[to]
	var buf [5]byte
	buf[0] = fStr[0]
	buf[1] = fStr[1]
	buf[2] = tStr[0]
	buf[3] = tStr[1]
	if m.IsPromotion() {
		buf[4] = promoChars[m.PromoPieceType()]
		return string(buf[:5])
	}
	return string(buf[:4])
}

// MoveList is stack-allocated on hot paths (zero heap allocations).
type MoveList struct {
	Moves  [256]Move
	Scores [256]int32
	Count  int
}

func (ml *MoveList) Clear()     { ml.Count = 0 }
func (ml *MoveList) Add(m Move) { ml.Moves[ml.Count] = m; ml.Count++ }
