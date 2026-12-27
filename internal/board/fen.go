package board

import (
	"errors"
	"strconv"
	"strings"
)

const fenPieceChars = "PNBRQKpnbrqk"

func charToPiece(ch byte) (Piece, bool) {
	switch ch {
	case 'P':
		return WhitePawn, true
	case 'N':
		return WhiteKnight, true
	case 'B':
		return WhiteBishop, true
	case 'R':
		return WhiteRook, true
	case 'Q':
		return WhiteQueen, true
	case 'K':
		return WhiteKing, true
	case 'p':
		return BlackPawn, true
	case 'n':
		return BlackKnight, true
	case 'b':
		return BlackBishop, true
	case 'r':
		return BlackRook, true
	case 'q':
		return BlackQueen, true
	case 'k':
		return BlackKing, true
	default:
		return NoPiece, false
	}
}

func (p *Position) LoadFEN(fen string) error {
	fields := strings.Fields(fen)
	if len(fields) != 6 && len(fields) != 4 {
		return errors.New("invalid FEN field count")
	}

	ranks := strings.Split(fields[0], "/")
	if len(ranks) != 8 {
		return errors.New("invalid FEN rank count")
	}

	// Preserve attached NNUE network settings across reset.
	net := p.Net
	useNNUE := p.UseNNUE

	*p = Position{
		Net:     net,
		UseNNUE: useNNUE,
	}
	for sq := 0; sq < 64; sq++ {
		p.Mailbox[sq] = NoPiece
	}

	for rIdx, rankStr := range ranks {
		rank := 7 - rIdx
		file := 0
		for i := 0; i < len(rankStr); i++ {
			ch := rankStr[i]
			if ch >= '1' && ch <= '8' {
				file += int(ch - '0')
				if file > 8 {
					return errors.New("invalid FEN file overflow")
				}
				continue
			}
			pc, ok := charToPiece(ch)
			if !ok {
				return errors.New("invalid FEN piece character")
			}
			if file >= 8 {
				return errors.New("invalid FEN rank length")
			}
			sq := MakeSquare(file, rank)
			bb := SquareBB(sq)
			p.Pieces[pc] |= bb
			p.Colors[pc.Color()] |= bb
			p.AllPieces |= bb
			p.Mailbox[sq] = pc
			file++
		}
		if file != 8 {
			return errors.New("incomplete FEN rank")
		}
	}

	if p.Pieces[WhiteKing].Count() != 1 || p.Pieces[BlackKing].Count() != 1 {
		return errors.New("FEN must have exactly one white king and one black king")
	}

	switch fields[1] {
	case "w":
		p.SideToMove = White
	case "b":
		p.SideToMove = Black
	default:
		return errors.New("invalid FEN side to move")
	}

	var castling CastlingRights
	if fields[2] != "-" {
		for i := 0; i < len(fields[2]); i++ {
			var bit CastlingRights
			switch fields[2][i] {
			case 'K':
				bit = WhiteOO
			case 'Q':
				bit = WhiteOOO
			case 'k':
				bit = BlackOO
			case 'q':
				bit = BlackOOO
			default:
				return errors.New("invalid FEN castling character")
			}
			if (castling & bit) != 0 {
				return errors.New("duplicate FEN castling character")
			}
			castling |= bit
		}
	}

	epSq := NoSquare
	if fields[3] != "-" {
		if len(fields[3]) != 2 {
			return errors.New("invalid FEN en passant square")
		}
		f := int(fields[3][0] - 'a')
		r := int(fields[3][1] - '1')
		if f < 0 || f > 7 || (r != 2 && r != 5) {
			return errors.New("invalid FEN en passant coordinates")
		}
		epSq = MakeSquare(f, r)
	}

	halfMove := 0
	fullMove := 1
	if len(fields) == 6 {
		var err error
		halfMove, err = strconv.Atoi(fields[4])
		if err != nil || halfMove < 0 {
			return errors.New("invalid FEN halfmove clock")
		}
		fullMove, err = strconv.Atoi(fields[5])
		if err != nil || fullMove < 1 {
			return errors.New("invalid FEN fullmove number")
		}
	}

	p.FullMoveNumber = uint16(fullMove)
	p.HistPly = 0
	p.States[0] = StateInfo{
		Castling:      castling,
		EpSquare:      epSq,
		HalfMoveClock: uint16(halfMove),
		CapturedPiece: NoPiece,
	}
	p.States[0].Hash = p.ComputeHash()
	p.States[0].PawnHash = p.ComputePawnHash()
	p.States[0].NonPawnHash = p.ComputeNonPawnHashes()
	p.States[0].MinorHash = p.ComputeMinorHash()
	p.States[0].MajorHash = p.ComputeMajorHash()
	p.ResetAccTags()
	if p.UseNNUE && p.Net != nil {
		p.AccStack[0].Refresh(p.Net, p.RawPieceBitboards())
		p.SetAccValid(0)
	} else {
		p.AccStack[0].Computed = false
	}
	return nil
}

func (p *Position) FEN() string {
	var sb strings.Builder
	sb.Grow(72)

	for rank := 7; rank >= 0; rank-- {
		empty := 0
		for file := 0; file < 8; file++ {
			pc := p.Mailbox[MakeSquare(file, rank)]
			if pc == NoPiece {
				empty++
			} else {
				if empty > 0 {
					sb.WriteByte(byte('0' + empty))
					empty = 0
				}
				sb.WriteByte(fenPieceChars[pc])
			}
		}
		if empty > 0 {
			sb.WriteByte(byte('0' + empty))
		}
		if rank > 0 {
			sb.WriteByte('/')
		}
	}

	sb.WriteByte(' ')
	if p.SideToMove == White {
		sb.WriteByte('w')
	} else {
		sb.WriteByte('b')
	}

	sb.WriteByte(' ')
	st := p.State()
	if st.Castling == NoCastling {
		sb.WriteByte('-')
	} else {
		if (st.Castling & WhiteOO) != 0 {
			sb.WriteByte('K')
		}
		if (st.Castling & WhiteOOO) != 0 {
			sb.WriteByte('Q')
		}
		if (st.Castling & BlackOO) != 0 {
			sb.WriteByte('k')
		}
		if (st.Castling & BlackOOO) != 0 {
			sb.WriteByte('q')
		}
	}

	sb.WriteByte(' ')
	sb.WriteString(st.EpSquare.String())

	sb.WriteByte(' ')
	sb.WriteString(strconv.Itoa(int(st.HalfMoveClock)))

	sb.WriteByte(' ')
	sb.WriteString(strconv.Itoa(int(p.FullMoveNumber)))

	return sb.String()
}
