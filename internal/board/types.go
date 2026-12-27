package board

type Color uint8

const (
	White   Color = 0
	Black   Color = 1
	NoColor Color = 2
)

func (c Color) Flip() Color { return c ^ 1 }

type PieceType uint8

const (
	NoPieceType PieceType = 0
	Pawn        PieceType = 1
	Knight      PieceType = 2
	Bishop      PieceType = 3
	Rook        PieceType = 4
	Queen       PieceType = 5
	King        PieceType = 6
)

type Piece uint8

const (
	WhitePawn   Piece = 0
	WhiteKnight Piece = 1
	WhiteBishop Piece = 2
	WhiteRook   Piece = 3
	WhiteQueen  Piece = 4
	WhiteKing   Piece = 5
	BlackPawn   Piece = 6
	BlackKnight Piece = 7
	BlackBishop Piece = 8
	BlackRook   Piece = 9
	BlackQueen  Piece = 10
	BlackKing   Piece = 11
	NoPiece     Piece = 12
)

var pieceColorTable = [13]Color{
	White, White, White, White, White, White,
	Black, Black, Black, Black, Black, Black,
	NoColor,
}

var pieceTypeTable = [13]PieceType{
	Pawn, Knight, Bishop, Rook, Queen, King,
	Pawn, Knight, Bishop, Rook, Queen, King,
	NoPieceType,
}

func MakePiece(c Color, pt PieceType) Piece {
	if c >= NoColor || pt == NoPieceType || pt > King {
		return NoPiece
	}
	return Piece(uint8(c)*6 + uint8(pt) - 1)
}

func (p Piece) Color() Color {
	if p >= NoPiece {
		return NoColor
	}
	return pieceColorTable[p]
}

func (p Piece) Type() PieceType {
	if p >= NoPiece {
		return NoPieceType
	}
	return pieceTypeTable[p]
}

// Square uses Little-Endian Rank-File (LERF) mapping: sq = rank*8 + file.
type Square uint8

const (
	A1 Square = iota
	B1
	C1
	D1
	E1
	F1
	G1
	H1
	A2
	B2
	C2
	D2
	E2
	F2
	G2
	H2
	A3
	B3
	C3
	D3
	E3
	F3
	G3
	H3
	A4
	B4
	C4
	D4
	E4
	F4
	G4
	H4
	A5
	B5
	C5
	D5
	E5
	F5
	G5
	H5
	A6
	B6
	C6
	D6
	E6
	F6
	G6
	H6
	A7
	B7
	C7
	D7
	E7
	F7
	G7
	H7
	A8
	B8
	C8
	D8
	E8
	F8
	G8
	H8
	NoSquare Square = 64
)

var squareNames = [64]string{
	"a1", "b1", "c1", "d1", "e1", "f1", "g1", "h1",
	"a2", "b2", "c2", "d2", "e2", "f2", "g2", "h2",
	"a3", "b3", "c3", "d3", "e3", "f3", "g3", "h3",
	"a4", "b4", "c4", "d4", "e4", "f4", "g4", "h4",
	"a5", "b5", "c5", "d5", "e5", "f5", "g5", "h5",
	"a6", "b6", "c6", "d6", "e6", "f6", "g6", "h6",
	"a7", "b7", "c7", "d7", "e7", "f7", "g7", "h7",
	"a8", "b8", "c8", "d8", "e8", "f8", "g8", "h8",
}

func MakeSquare(file, rank int) Square { return Square((rank << 3) | file) }
func (sq Square) File() int            { return int(sq & 7) }
func (sq Square) Rank() int            { return int(sq >> 3) }
func (sq Square) FlipRank() Square     { return sq ^ 56 }

func (sq Square) String() string {
	if sq >= NoSquare {
		return "-"
	}
	return squareNames[sq]
}

type CastlingRights uint8

const (
	NoCastling  CastlingRights = 0
	WhiteOO     CastlingRights = 1 << 0 // K
	WhiteOOO    CastlingRights = 1 << 1 // Q
	BlackOO     CastlingRights = 1 << 2 // k
	BlackOOO    CastlingRights = 1 << 3 // q
	AllCastling CastlingRights = WhiteOO | WhiteOOO | BlackOO | BlackOOO
)

// CastlingRightsMask updates rights on every move via: rights &= CastlingRightsMask[from] & CastlingRightsMask[to]
var CastlingRightsMask [64]CastlingRights

func init() {
	for sq := 0; sq < 64; sq++ {
		CastlingRightsMask[sq] = AllCastling
	}
	CastlingRightsMask[A1] &^= WhiteOOO
	CastlingRightsMask[E1] &^= (WhiteOO | WhiteOOO)
	CastlingRightsMask[H1] &^= WhiteOO
	CastlingRightsMask[A8] &^= BlackOOO
	CastlingRightsMask[E8] &^= (BlackOO | BlackOOO)
	CastlingRightsMask[H8] &^= BlackOO
}
