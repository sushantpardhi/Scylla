package search

import (
	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
)

func (td *ThreadData) scoreMoves(ml *board.MoveList, ply int, ttMove16 uint16) {
	us := td.Pos.SideToMove
	var prevMove board.Move
	if ply > 0 {
		prevMove = td.Stack[ply-1].CurrentMove
	}
	for i := 0; i < ml.Count; i++ {
		m := ml.Moves[i]
		if ttMove16 != 0 && m.Key16() == ttMove16 {
			ml.Scores[i] = 2_000_000
			continue
		}
		if m.IsCapture() || m.IsPromotion() {
			mvvLva := int32(movegen.SEEPieceValues[m.CapturedPiece().Type()]*10 - movegen.SEEPieceValues[m.MovedPiece().Type()])
			if m.IsPromotion() && m.PromoPieceType() == board.Queen {
				ml.Scores[i] = 1_500_000 + mvvLva
			} else if m.IsCapture() {
				if movegen.SEEThreshold(&td.Pos, m, 0) {
					ml.Scores[i] = 1_000_000 + mvvLva
				} else {
					ml.Scores[i] = -500_000 + mvvLva
				}
			} else {
				ml.Scores[i] = -50_000
			}
			continue
		}

		if m == td.Stack[ply].Killers[0] {
			ml.Scores[i] = 900_000
		} else if m == td.Stack[ply].Killers[1] {
			ml.Scores[i] = 800_000
		} else if ply > 0 && prevMove != board.NoMove && m == td.CounterMoves[prevMove.MovedPiece()][prevMove.To()] {
			ml.Scores[i] = 700_000
		} else {
			ml.Scores[i] = td.History[us][m.From()][m.To()]
		}
	}
}

func pickNextMove(ml *board.MoveList, startIdx int) board.Move {
	count := ml.Count
	scores := ml.Scores[:count]
	bestIdx := startIdx
	bestScore := scores[startIdx]
	for j := startIdx + 1; j < count; j++ {
		if scores[j] > bestScore {
			bestScore = scores[j]
			bestIdx = j
		}
	}
	if bestIdx != startIdx {
		moves := ml.Moves[:count]
		moves[startIdx], moves[bestIdx] = moves[bestIdx], moves[startIdx]
		scores[startIdx], scores[bestIdx] = scores[bestIdx], scores[startIdx]
	}
	return ml.Moves[startIdx]
}

func (td *ThreadData) updateKillers(ply int, m board.Move) {
	if td.Stack[ply].Killers[0] != m {
		td.Stack[ply].Killers[1] = td.Stack[ply].Killers[0]
		td.Stack[ply].Killers[0] = m
	}
}

func (td *ThreadData) updateCounterMove(ply int, m board.Move) {
	if ply > 0 {
		prev := td.Stack[ply-1].CurrentMove
		if prev != board.NoMove {
			td.CounterMoves[prev.MovedPiece()][prev.To()] = m
		}
	}
}

func updateHistoryEntry(entry *int32, delta int32) {
	absDelta := delta
	if absDelta < 0 {
		absDelta = -absDelta
	}
	*entry += delta - int32((int64(*entry)*int64(absDelta))/16384)
}

func updateContHistoryEntry(entry *int16, delta int32) {
	absDelta := delta
	if absDelta < 0 {
		absDelta = -absDelta
	}
	cur := int32(*entry)
	cur += delta - int32((int64(cur)*int64(absDelta))/16384)
	if cur > 16384 {
		cur = 16384
	} else if cur < -16384 {
		cur = -16384
	}
	*entry = int16(cur)
}

func (td *ThreadData) quietHistoryScore(us board.Color, ply int, m board.Move) int32 {
	score := td.History[us][m.From()][m.To()]
	moved := m.MovedPiece()
	to := m.To()
	if moved < 12 {
		if ply >= 1 {
			prev1 := td.Stack[ply-1].CurrentMove
			if prev1 != board.NoMove && prev1.MovedPiece() < 12 {
				score += int32(td.ContHist[prev1.MovedPiece()][prev1.To()][moved][to])
			}
		}
		if ply >= 2 {
			prev2 := td.Stack[ply-2].CurrentMove
			if prev2 != board.NoMove && prev2.MovedPiece() < 12 {
				score += int32(td.ContHist[prev2.MovedPiece()][prev2.To()][moved][to])
			}
		}
	}
	return score
}

func (td *ThreadData) updateQuietHistory(ply, depth int, bestMove board.Move, quietsTried []board.Move) {
	us := td.Pos.SideToMove
	bonus := int32(min(depth*depth*16, 1600))
	var prev1, prev2 board.Move
	if ply >= 1 {
		prev1 = td.Stack[ply-1].CurrentMove
	}
	if ply >= 2 {
		prev2 = td.Stack[ply-2].CurrentMove
	}

	updateHistoryEntry(&td.History[us][bestMove.From()][bestMove.To()], bonus)
	if bm := bestMove.MovedPiece(); bm < 12 {
		if prev1 != board.NoMove && prev1.MovedPiece() < 12 {
			updateContHistoryEntry(&td.ContHist[prev1.MovedPiece()][prev1.To()][bm][bestMove.To()], bonus)
		}
		if prev2 != board.NoMove && prev2.MovedPiece() < 12 {
			updateContHistoryEntry(&td.ContHist[prev2.MovedPiece()][prev2.To()][bm][bestMove.To()], bonus)
		}
	}

	for i := 0; i < len(quietsTried); i++ {
		q := quietsTried[i]
		updateHistoryEntry(&td.History[us][q.From()][q.To()], -bonus)
		if qm := q.MovedPiece(); qm < 12 {
			if prev1 != board.NoMove && prev1.MovedPiece() < 12 {
				updateContHistoryEntry(&td.ContHist[prev1.MovedPiece()][prev1.To()][qm][q.To()], -bonus)
			}
			if prev2 != board.NoMove && prev2.MovedPiece() < 12 {
				updateContHistoryEntry(&td.ContHist[prev2.MovedPiece()][prev2.To()][qm][q.To()], -bonus)
			}
		}
	}
}

const (
	corrHistGrain = 256
	corrHistMax   = corrHistGrain * 32
)

func updateCorrHistEntry(entry *int32, weight, scaledDiff int) {
	cur := int(*entry)
	updated := (cur*(256-weight) + scaledDiff*weight) / 256
	if updated > corrHistMax {
		updated = corrHistMax
	} else if updated < -corrHistMax {
		updated = -corrHistMax
	}
	*entry = int32(updated)
}

func (td *ThreadData) correctStaticEval(rawEval int) int {
	us := td.Pos.SideToMove
	pawnCorr := int(td.PawnCorrHist[us][td.Pos.PawnHash()&16383])
	npWCorr := int(td.NonPawnCorrHist[us][board.White][td.Pos.NonPawnHash(board.White)&16383])
	npBCorr := int(td.NonPawnCorrHist[us][board.Black][td.Pos.NonPawnHash(board.Black)&16383])
	minorCorr := int(td.MinorCorrHist[us][td.Pos.MinorHash()&16383])
	majorCorr := int(td.MajorCorrHist[us][td.Pos.MajorHash()&16383])
	// Weighted blend bounded to roughly ±64 cp max total swing
	corr := (4*pawnCorr + 3*npWCorr + 3*npBCorr + 2*minorCorr + 2*majorCorr) / (corrHistGrain * 7)
	adjusted := rawEval + corr
	if adjusted >= ScoreMateInMaxPly {
		return ScoreMateInMaxPly - 1
	}
	if adjusted <= -ScoreMateInMaxPly {
		return -ScoreMateInMaxPly + 1
	}
	return adjusted
}

func (td *ThreadData) updateCorrHist(depth, diff int) {
	us := td.Pos.SideToMove
	weight := min(depth*depth+2*depth+1, 128)
	scaledDiff := diff * corrHistGrain
	if scaledDiff > corrHistMax {
		scaledDiff = corrHistMax
	} else if scaledDiff < -corrHistMax {
		scaledDiff = -corrHistMax
	}
	updateCorrHistEntry(&td.PawnCorrHist[us][td.Pos.PawnHash()&16383], weight, scaledDiff)
	updateCorrHistEntry(&td.NonPawnCorrHist[us][board.White][td.Pos.NonPawnHash(board.White)&16383], weight, scaledDiff)
	updateCorrHistEntry(&td.NonPawnCorrHist[us][board.Black][td.Pos.NonPawnHash(board.Black)&16383], weight, scaledDiff)
	updateCorrHistEntry(&td.MinorCorrHist[us][td.Pos.MinorHash()&16383], weight, scaledDiff)
	updateCorrHistEntry(&td.MajorCorrHist[us][td.Pos.MajorHash()&16383], weight, scaledDiff)
}

func (td *ThreadData) updateCaptureHistory(depth int, bestMove board.Move, capturesTried []board.Move) {
	bonus := int32(min(depth*depth*16, 1600))
	if bestMove.IsCapture() {
		mp := bestMove.MovedPiece()
		ct := bestMove.CapturedPiece().Type()
		if mp < 12 && ct < 6 {
			updateHistoryEntry(&td.CapHist[mp][bestMove.To()][ct], bonus)
		}
	}
	for i := 0; i < len(capturesTried); i++ {
		c := capturesTried[i]
		if c == bestMove || !c.IsCapture() {
			continue
		}
		mp := c.MovedPiece()
		ct := c.CapturedPiece().Type()
		if mp < 12 && ct < 6 {
			updateHistoryEntry(&td.CapHist[mp][c.To()][ct], -bonus)
		}
	}
}

const (
	stageTT          uint8 = 0
	stageGenCaptures uint8 = 1
	stageGoodCaps    uint8 = 2
	stageKiller1     uint8 = 3
	stageKiller2     uint8 = 4
	stageCounter     uint8 = 5
	stageGenQuiets   uint8 = 6
	stageQuiets      uint8 = 7
	stageBadCaps     uint8 = 8
	stageDone        uint8 = 9
)

type movePicker struct {
	stage         uint8
	ply           int
	ttMove        board.Move
	killer1       board.Move
	killer2       board.Move
	counter       board.Move
	ml            board.MoveList
	idx           int
	skipSortQuiet bool
	badCaps       [64]board.Move
	badCapCnt     int
	badCapIdx     int
}

func (mp *movePicker) init(td *ThreadData, ply int, ttMove16 uint16) {
	mp.stage = stageTT
	mp.ply = ply
	mp.idx = 0
	mp.badCapCnt = 0
	mp.badCapIdx = 0
	mp.ttMove = board.NoMove
	if ttMove16 != 0 {
		if m, ok := movegen.ResolveMove16(&td.Pos, ttMove16); ok {
			mp.ttMove = m
		}
	}
	mp.killer1 = td.Stack[ply].Killers[0]
	mp.killer2 = td.Stack[ply].Killers[1]
	mp.counter = board.NoMove
	if ply > 0 {
		if prev := td.Stack[ply-1].CurrentMove; prev != board.NoMove {
			mp.counter = td.CounterMoves[prev.MovedPiece()][prev.To()]
		}
	}
}

func (mp *movePicker) next(td *ThreadData) board.Move {
	for {
		switch mp.stage {
		case stageTT:
			mp.stage = stageGenCaptures
			if mp.ttMove != board.NoMove {
				return mp.ttMove
			}

		case stageGenCaptures:
			movegen.GenerateCaptures(&td.Pos, &mp.ml)
			for i := 0; i < mp.ml.Count; i++ {
				m := mp.ml.Moves[i]
				mvvLva := int32(movegen.SEEPieceValues[m.CapturedPiece().Type()]*10 - movegen.SEEPieceValues[m.MovedPiece().Type()])
				var capHist int32
				if m.IsCapture() {
					if mpPiece := m.MovedPiece(); mpPiece < 12 {
						if ct := m.CapturedPiece().Type(); ct < 6 {
							capHist = td.CapHist[mpPiece][m.To()][ct] / 32
						}
					}
				}
				if m.IsPromotion() && m.PromoPieceType() == board.Queen {
					mp.ml.Scores[i] = 1_500_000 + mvvLva + capHist
				} else {
					mp.ml.Scores[i] = 1_000_000 + mvvLva + capHist
				}
			}
			mp.idx = 0
			mp.stage = stageGoodCaps

		case stageGoodCaps:
			for mp.idx < mp.ml.Count {
				m := pickNextMove(&mp.ml, mp.idx)
				mp.idx++
				if m == mp.ttMove {
					continue
				}
				if m.IsCapture() && !(m.IsPromotion() && m.PromoPieceType() == board.Queen) {
					if !movegen.SEEThreshold(&td.Pos, m, 0) {
						if mp.badCapCnt < len(mp.badCaps) {
							mp.badCaps[mp.badCapCnt] = m
							mp.badCapCnt++
						}
						continue
					}
				}
				return m
			}
			mp.stage = stageKiller1

		case stageKiller1:
			mp.stage = stageKiller2
			if mp.killer1 != board.NoMove && mp.killer1 != mp.ttMove &&
				!mp.killer1.IsCapture() && !mp.killer1.IsPromotion() &&
				movegen.IsPseudoLegal(&td.Pos, mp.killer1) {
				return mp.killer1
			}

		case stageKiller2:
			mp.stage = stageCounter
			if mp.killer2 != board.NoMove && mp.killer2 != mp.ttMove && mp.killer2 != mp.killer1 &&
				!mp.killer2.IsCapture() && !mp.killer2.IsPromotion() &&
				movegen.IsPseudoLegal(&td.Pos, mp.killer2) {
				return mp.killer2
			}

		case stageCounter:
			mp.stage = stageGenQuiets
			if mp.counter != board.NoMove && mp.counter != mp.ttMove &&
				mp.counter != mp.killer1 && mp.counter != mp.killer2 &&
				!mp.counter.IsCapture() && !mp.counter.IsPromotion() &&
				movegen.IsPseudoLegal(&td.Pos, mp.counter) {
				return mp.counter
			}

		case stageGenQuiets:
			movegen.GenerateQuiets(&td.Pos, &mp.ml)
			for i := 0; i < mp.ml.Count; i++ {
				m := mp.ml.Moves[i]
				if m.IsPromotion() {
					mp.ml.Scores[i] = -50_000
				} else {
					mp.ml.Scores[i] = td.quietHistoryScore(td.Pos.SideToMove, mp.ply, m)
				}
			}
			mp.idx = 0
			mp.skipSortQuiet = false
			mp.stage = stageQuiets

		case stageQuiets:
			for mp.idx < mp.ml.Count {
				m := pickNextMove(&mp.ml, mp.idx)
				mp.idx++
				if m == mp.ttMove || m == mp.killer1 || m == mp.killer2 || m == mp.counter {
					continue
				}
				return m
			}
			mp.stage = stageBadCaps

		case stageBadCaps:
			if mp.badCapIdx < mp.badCapCnt {
				m := mp.badCaps[mp.badCapIdx]
				mp.badCapIdx++
				return m
			}
			mp.stage = stageDone
			return board.NoMove

		default:
			return board.NoMove
		}
	}
}
