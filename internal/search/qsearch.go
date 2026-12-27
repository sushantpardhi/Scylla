package search

import (
	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/eval"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/tt"
)

func (td *ThreadData) quiescence(alpha, beta, ply int) int {
	if ply > td.SelDepth {
		td.SelDepth = ply
	}
	td.checkStop()
	if td.Aborted {
		return 0
	}
	if ply >= MaxPly-1 {
		return eval.Evaluate(&td.Pos)
	}

	if td.Pos.IsInsufficientMaterial() || td.Pos.IsRepetition(td.SearchRootPly) {
		return ScoreDraw
	}
	inCheck := td.Pos.InCheck()
	if td.Pos.IsFiftyMoveDraw() {
		if !inCheck {
			return ScoreDraw
		}
		var evML board.MoveList
		movegen.GenerateAll(&td.Pos, &evML)
		hasLegal := false
		for i := 0; i < evML.Count; i++ {
			if td.Pos.MakeMove(evML.Moves[i]) {
				td.Pos.UnmakeMove(evML.Moves[i])
				hasLegal = true
				break
			}
		}
		if !hasLegal {
			return -ScoreMate + ply
		}
		return ScoreDraw
	}

	isPV := beta-alpha > 1
	var ttEntry tt.TTEntry
	var ttHit bool
	var ttMove16 uint16
	if td.Engine != nil && td.Engine.TT != nil {
		ttEntry, ttHit = td.Engine.TT.Probe(td.Pos.Hash(), ply)
		if ttHit {
			ttMove16 = ttEntry.Move16
			if !isPV && (ttEntry.Bound == tt.BoundExact ||
				(ttEntry.Bound == tt.BoundLower && ttEntry.Score >= beta) ||
				(ttEntry.Bound == tt.BoundUpper && ttEntry.Score <= alpha)) {
				return ttEntry.Score
			}
		}
	}

	rawEval := ScoreNone
	standPat := 0
	bestScore := -ScoreInfinite
	if !inCheck {
		if ttHit && ttEntry.StaticEval != ScoreNone {
			rawEval = ttEntry.StaticEval
		} else {
			rawEval = eval.Evaluate(&td.Pos)
		}
		standPat = td.correctStaticEval(rawEval)
		if standPat >= beta {
			if !ttHit && td.Engine != nil && td.Engine.TT != nil {
				td.Engine.TT.Store(td.Pos.Hash(), board.NoMove, standPat, rawEval, 0, tt.BoundLower, ply)
			}
			return standPat
		}
		if standPat > alpha {
			alpha = standPat
		}
		bestScore = standPat
	}

	var ml board.MoveList
	if inCheck {
		movegen.GenerateAll(&td.Pos, &ml)
		td.scoreMoves(&ml, ply, ttMove16)
	} else {
		movegen.GenerateCaptures(&td.Pos, &ml)
		for i := 0; i < ml.Count; i++ {
			m := ml.Moves[i]
			if ttMove16 != 0 && m.Key16() == ttMove16 {
				ml.Scores[i] = 2_000_000
				continue
			}
			mvvLva := int32(movegen.SEEPieceValues[m.CapturedPiece().Type()]*10 - movegen.SEEPieceValues[m.MovedPiece().Type()])
			if m.IsPromotion() && m.PromoPieceType() == board.Queen {
				ml.Scores[i] = 1_500_000 + mvvLva
			} else {
				ml.Scores[i] = 1_000_000 + mvvLva
			}
		}
	}

	origAlpha := alpha
	bestMove := board.NoMove
	legalMoves := 0
	pinned := td.Pos.PinnedPieces(td.Pos.SideToMove)

	qDelta := td.Params.QDeltaMargin
	if qDelta == 0 {
		qDelta = 200
	}
	for i := 0; i < ml.Count; i++ {
		m := pickNextMove(&ml, i)

		if !inCheck {
			gain := movegen.SEEPieceValues[m.CapturedPiece().Type()]
			if m.IsPromotion() {
				gain += movegen.SEEPieceValues[m.PromoPieceType()] - movegen.SEEPieceValues[board.Pawn]
			}
			if alpha < ScoreMateInMaxPly && standPat+gain+qDelta <= alpha {
				continue
			}
			if m.IsCapture() && !movegen.SEEThreshold(&td.Pos, m, 0) {
				continue
			}
		}

		if !td.Pos.MakeMoveChecked(m, inCheck, pinned) {
			continue
		}
		if td.Engine != nil && td.Engine.TT != nil {
			td.Engine.TT.Prefetch(td.Pos.Hash())
		}
		legalMoves++
		td.Stack[ply].CurrentMove = m
		score := -td.quiescence(-beta, -alpha, ply+1)
		td.Pos.UnmakeMove(m)

		if td.Aborted {
			return 0
		}

		if score > bestScore {
			bestScore = score
			bestMove = m
			if score > alpha {
				alpha = score
				if alpha >= beta {
					break
				}
			}
		}
	}

	if inCheck && legalMoves == 0 {
		return -ScoreMate + ply
	}

	if td.Engine != nil && td.Engine.TT != nil {
		bound := tt.BoundUpper
		if bestScore >= beta {
			bound = tt.BoundLower
		} else if bestScore > origAlpha {
			bound = tt.BoundExact
		}
		td.Engine.TT.Store(td.Pos.Hash(), bestMove, bestScore, rawEval, 0, bound, ply)
	}

	return bestScore
}
