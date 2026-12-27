package search

import (
	"time"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/eval"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/tt"
)

func (td *ThreadData) iterativeDeepening() {
	maxDepth := td.Limits.MaxDepth
	if maxDepth <= 0 || maxDepth > MaxPly {
		maxDepth = MaxPly
	}

	prevScore := 0
	prevBestMove := board.NoMove
	bestMoveStreak := 0
	baseSoftDur := td.Limits.SoftDeadline.Sub(td.Limits.StartTime)

	multiPV := td.Limits.MultiPV
	if !td.IsMain || multiPV <= 1 || len(td.Limits.RootExcludeMoves) > 0 {
		multiPV = 1
	}
	if multiPV > 1 {
		var rootML board.MoveList
		movegen.GenerateAll(&td.Pos, &rootML)
		legalCount := 0
		for i := 0; i < rootML.Count; i++ {
			if td.Pos.MakeMove(rootML.Moves[i]) {
				td.Pos.UnmakeMove(rootML.Moves[i])
				legalCount++
			}
		}
		if multiPV > legalCount {
			multiPV = legalCount
		}
		if multiPV < 1 {
			multiPV = 1
		}
	}

	origExcluded := td.Limits.RootExcludeMoves
	var excluded []board.Move
	if multiPV > 1 {
		excluded = make([]board.Move, 0, multiPV)
	}

	for depth := 1; depth <= maxDepth; depth++ {
		if !td.IsMain && depth > 1 && (depth+td.ID)%4 == 0 {
			continue
		}

		td.SelDepth = 0
		if td.IsMain {
			// Reset per-iteration root node counters for accurate soft-deadline scaling (T-3).
			td.RootNodes = [64][64]uint64{}
			td.TotalRootNodes = 0
		}
		var score int
		var primaryMove board.Move
		primaryScore := 0

		if multiPV == 1 {
			if depth < 5 || prevScore >= ScoreMateInMaxPly || prevScore <= -ScoreMateInMaxPly {
				score = td.negamax(depth, -ScoreInfinite, ScoreInfinite, 0, true, false)
			} else {
				delta := td.Params.AspDelta
				alpha := max(-ScoreInfinite, prevScore-delta)
				beta := min(ScoreInfinite, prevScore+delta)

				for {
					score = td.negamax(depth, alpha, beta, 0, true, false)
					if td.Aborted {
						break
					}
					if score <= alpha {
						if score <= -ScoreMateInMaxPly {
							alpha = -ScoreInfinite
						} else {
							beta = (alpha + beta) / 2
							alpha = max(-ScoreInfinite, score-delta)
						}
					} else if score >= beta {
						if score >= ScoreMateInMaxPly {
							beta = ScoreInfinite
						} else {
							beta = min(ScoreInfinite, score+delta)
						}
					} else {
						break
					}
					delta += delta / 2
					if delta > 500 {
						alpha = -ScoreInfinite
						beta = ScoreInfinite
					}
				}
			}
			if td.Aborted {
				break
			}
			primaryMove = td.PVTable[0][0]
			primaryScore = score
			if td.IsMain {
				td.Nodes.Store(td.LocalNodes)
				if td.Engine != nil && td.Engine.OnInfo != nil {
					td.emitSearchInfo(depth, score, 1)
				}
			}
		} else {
			excluded = excluded[:0]
			for pvIdx := 1; pvIdx <= multiPV; pvIdx++ {
				td.Limits.RootExcludeMoves = excluded
				s := td.negamax(depth, -ScoreInfinite, ScoreInfinite, 0, true, false)
				if td.Aborted {
					break
				}
				mv := td.PVTable[0][0]
				if mv == board.NoMove {
					break
				}
				if pvIdx == 1 {
					primaryMove = mv
					primaryScore = s
				}
				excluded = append(excluded, mv)
				if td.IsMain {
					td.Nodes.Store(td.LocalNodes)
					if td.Engine != nil && td.Engine.OnInfo != nil {
						td.emitSearchInfo(depth, s, pvIdx)
					}
				}
			}
			td.Limits.RootExcludeMoves = origExcluded
			if td.Aborted {
				break
			}
		}

		td.BestMove = primaryMove
		td.BestScore = primaryScore
		td.Completed = depth

		if td.BestMove == prevBestMove {
			bestMoveStreak++
		} else {
			prevBestMove = td.BestMove
			bestMoveStreak = 1
		}
		scoreDrop := prevScore - primaryScore
		prevScore = primaryScore

		if td.IsMain {
			if td.Limits.SoftNodes > 0 && td.LocalNodes >= td.Limits.SoftNodes {
				if td.Engine != nil {
					td.Engine.StopFlag.Store(true)
				}
				break
			}
			if td.Limits.HasTimeLimit && td.Limits.MoveTimeMs <= 0 {
				// Dynamic soft deadline scaling based on best-move stability, score drop, and root node fraction
				var bestMoveNodes uint64
				if td.BestMove != board.NoMove {
					bestMoveNodes = td.RootNodes[td.BestMove.From()][td.BestMove.To()]
				}
				scalePct := computeSoftDeadlineScale(depth, bestMoveStreak, scoreDrop, bestMoveNodes, td.TotalRootNodes)
				adjDeadline := td.Limits.StartTime.Add((baseSoftDur * time.Duration(scalePct)) / 100)
				if adjDeadline.After(td.Limits.HardDeadline) {
					adjDeadline = td.Limits.HardDeadline
				}
				if time.Now().After(adjDeadline) {
					if td.Engine != nil {
						td.Engine.StopFlag.Store(true)
					}
					break
				}
			}
		}
	}
}

func isExcludedMove(m board.Move, excluded []board.Move) bool {
	for _, ex := range excluded {
		if m == ex {
			return true
		}
	}
	return false
}

func (td *ThreadData) emitSearchInfo(depth, score, multiPV int) {
	elapsed := time.Since(td.Limits.StartTime)
	timeMs := elapsed.Milliseconds()
	if timeMs < 1 {
		timeMs = 1
	}

	var totalNodes uint64
	for _, thread := range td.Engine.Threads {
		totalNodes += thread.Nodes.Load()
	}
	if totalNodes < td.LocalNodes {
		totalNodes = td.LocalNodes
	}

	nps := (totalNodes * 1000) / uint64(timeMs)
	hashfull := 0
	if td.Engine.TT != nil {
		hashfull = td.Engine.TT.Hashfull()
	}

	isMate := false
	mateIn := 0
	scoreCP := score
	if score >= ScoreMateInMaxPly {
		isMate = true
		mateIn = (ScoreMate - score + 1) / 2
	} else if score <= -ScoreMateInMaxPly {
		isMate = true
		mateIn = -((ScoreMate + score + 1) / 2)
	}

	pvLen := td.PVLength[0]
	pv := make([]board.Move, pvLen)
	copy(pv, td.PVTable[0][:pvLen])

	td.Engine.OnInfo(SearchInfo{
		Depth:    depth,
		SelDepth: td.SelDepth,
		MultiPV:  multiPV,
		ScoreCP:  scoreCP,
		IsMate:   isMate,
		MateIn:   mateIn,
		Nodes:    totalNodes,
		NPS:      nps,
		Hashfull: hashfull,
		TimeMs:   timeMs,
		PV:       pv,
	})
}

func (td *ThreadData) negamax(depth, alpha, beta, ply int, isPV, cutNull bool) int {
	td.PVLength[ply] = ply
	if ply > td.SelDepth {
		td.SelDepth = ply
	}

	td.checkStop()
	if td.Aborted {
		return 0
	}

	if ply > 0 {
		if td.Pos.IsInsufficientMaterial() || td.Pos.IsRepetition(td.SearchRootPly) {
			return ScoreDraw
		}
		if td.Pos.IsFiftyMoveDraw() {
			if !td.Pos.InCheck() {
				return ScoreDraw
			}
			var ml board.MoveList
			movegen.GenerateAll(&td.Pos, &ml)
			hasLegal := false
			for i := 0; i < ml.Count; i++ {
				if td.Pos.MakeMove(ml.Moves[i]) {
					td.Pos.UnmakeMove(ml.Moves[i])
					hasLegal = true
					break
				}
			}
			if !hasLegal {
				return -ScoreMate + ply
			}
			return ScoreDraw
		}

		if a := -ScoreMate + ply; a > alpha {
			alpha = a
		}
		if b := ScoreMate - ply - 1; b < beta {
			beta = b
		}
		if alpha >= beta {
			return alpha
		}
	}

	inCheck := td.Pos.InCheck()
	if inCheck && ply < MaxPly-1 {
		depth++
	}

	if depth <= 0 {
		return td.quiescence(alpha, beta, ply)
	}
	if ply >= MaxPly-1 {
		return eval.Evaluate(&td.Pos)
	}

	excludedMove := td.Stack[ply].ExcludedMove

	var ttEntry tt.TTEntry
	var ttHit bool
	ttMove16 := uint16(0)
	if excludedMove == board.NoMove && !(ply == 0 && len(td.Limits.RootExcludeMoves) > 0) && td.Engine != nil && td.Engine.TT != nil {
		ttEntry, ttHit = td.Engine.TT.Probe(td.Pos.Hash(), ply)
		if ttHit {
			ttMove16 = ttEntry.Move16
			if !isPV && ttEntry.Depth >= depth {
				if ttEntry.Bound == tt.BoundExact ||
					(ttEntry.Bound == tt.BoundLower && ttEntry.Score >= beta) ||
					(ttEntry.Bound == tt.BoundUpper && ttEntry.Score <= alpha) {
					return ttEntry.Score
				}
			}
		}
	}

	// Internal Iterative Reductions (IIR)
	if !ttHit && excludedMove == board.NoMove && depth >= 4 {
		depth--
	}

	rawEval := ScoreNone
	staticEval := ScoreNone
	improving := false
	if inCheck {
		td.Stack[ply].StaticEval = ScoreNone
	} else {
		if ttHit && ttEntry.StaticEval != ScoreNone {
			rawEval = ttEntry.StaticEval
		} else {
			rawEval = eval.Evaluate(&td.Pos)
		}
		staticEval = td.correctStaticEval(rawEval)
		td.Stack[ply].StaticEval = staticEval
		improving = ply >= 2 && td.Stack[ply-2].StaticEval != ScoreNone && staticEval > td.Stack[ply-2].StaticEval
	}

	// Reverse Futility Pruning (RFP)
	if !isPV && !inCheck && excludedMove == board.NoMove && depth <= 7 && beta < ScoreMateInMaxPly && beta > -ScoreMateInMaxPly {
		margin := td.Params.RFPMargin * depth
		if improving {
			margin = td.Params.RFPImprovingMargin * depth
		}
		if staticEval-margin >= beta {
			return staticEval - margin
		}
	}

	// Note (S-12b): Razoring was evaluated at depth<=2 and depth==1 (margin 500),
	// but caused TestSearchWACTacticalQg6 (1.Qg6 mate-in-2) to fail even at depth 8;
	// keep disabled until tuned with isolated fastchess SPRT + tactical suite.

	// Null Move Pruning (NMP) with verification search at high depth (S-12c)
	if !isPV && !inCheck && !cutNull && excludedMove == board.NoMove && depth >= 3 && beta > -ScoreMateInMaxPly && staticEval >= beta && td.Pos.HasNonPawnMaterial(td.Pos.SideToMove) {
		R := td.Params.NMPBaseR + depth/4 + min((staticEval-beta)/td.Params.NMPEvalDiv, 3)
		td.Stack[ply].CurrentMove = board.NoMove
		td.Pos.MakeNullMove()
		nullScore := -td.negamax(depth-R, -beta, -beta+1, ply+1, false, true)
		td.Pos.UnmakeNullMove()
		if td.Aborted {
			return 0
		}
		if nullScore >= beta {
			if nullScore >= ScoreMateInMaxPly {
				nullScore = beta
			}
			if depth < 12 || td.negamax(depth-R, beta-1, beta, ply, false, true) >= beta {
				if td.Aborted {
					return 0
				}
				return nullScore
			}
			if td.Aborted {
				return 0
			}
		}
	}

	// ProbCut: verify if a winning capture already beats beta+margin at reduced depth (S-12a)
	if !isPV && !inCheck && excludedMove == board.NoMove && depth >= 5 && beta < ScoreMateInMaxPly && beta > -ScoreMateInMaxPly {
		probBeta := beta + td.Params.ProbCutMargin
		if probBeta < ScoreMateInMaxPly && (!ttHit || ttEntry.Depth < depth-3 || ttEntry.Score >= probBeta) {
			var pcML board.MoveList
			movegen.GenerateCaptures(&td.Pos, &pcML)
			for i := 0; i < pcML.Count; i++ {
				m := pcML.Moves[i]
				mvvLva := int32(movegen.SEEPieceValues[m.CapturedPiece().Type()]*10 - movegen.SEEPieceValues[m.MovedPiece().Type()])
				pcML.Scores[i] = mvvLva
			}
			pcPinned := td.Pos.PinnedPieces(td.Pos.SideToMove)
			for i := 0; i < pcML.Count; i++ {
				m := pickNextMove(&pcML, i)
				if !movegen.SEEThreshold(&td.Pos, m, probBeta-staticEval) {
					continue
				}
				if !td.Pos.MakeMoveChecked(m, false, pcPinned) {
					continue
				}
				td.Stack[ply].CurrentMove = m
				score := -td.quiescence(-probBeta, -probBeta+1, ply+1)
				if !td.Aborted && score >= probBeta {
					score = -td.negamax(depth-4, -probBeta, -probBeta+1, ply+1, false, false)
				}
				td.Pos.UnmakeMove(m)
				if td.Aborted {
					return 0
				}
				if score >= probBeta {
					if td.Engine != nil && td.Engine.TT != nil {
						td.Engine.TT.Store(td.Pos.Hash(), m, score, rawEval, depth-3, tt.BoundLower, ply)
					}
					return score
				}
			}
		}
	}

	td.Stack[ply+1].Killers = [2]board.Move{}
	td.Stack[ply+1].ExcludedMove = board.NoMove

	var mp movePicker
	mp.init(td, ply, ttMove16)
	pinned := td.Pos.PinnedPieces(td.Pos.SideToMove)

	legalMoves := 0
	bestScore := -ScoreInfinite
	bestMove := board.NoMove
	origAlpha := alpha
	var quietsTried [64]board.Move
	numQuiets := 0
	var capturesTried [32]board.Move
	numCaptures := 0

	for {
		m := mp.next(td)
		if m == board.NoMove {
			break
		}
		if m == excludedMove {
			continue
		}
		if ply == 0 && len(td.Limits.RootExcludeMoves) > 0 && isExcludedMove(m, td.Limits.RootExcludeMoves) {
			continue
		}

		isQuiet := !m.IsCapture() && !m.IsPromotion()

		// Singular Extensions on TT move
		extension := 0
		if ply > 0 && depth >= 8 && m == mp.ttMove && excludedMove == board.NoMove &&
			ttHit && ttEntry.Depth >= depth-3 &&
			(ttEntry.Bound == tt.BoundLower || ttEntry.Bound == tt.BoundExact) &&
			ttEntry.Score < ScoreMateInMaxPly && ttEntry.Score > -ScoreMateInMaxPly {
			sBeta := max(ttEntry.Score-2*depth, -ScoreMateInMaxPly+1)
			sDepth := (depth - 1) / 2
			td.Stack[ply].ExcludedMove = m
			sScore := td.negamax(sDepth, sBeta-1, sBeta, ply, false, true)
			td.Stack[ply].ExcludedMove = board.NoMove
			if td.Aborted {
				return 0
			}
			if sScore < sBeta {
				extension = 1
			} else if !isPV && sBeta >= beta {
				// Multi-Cut: proven lower bound >= sBeta >= beta
				return min(sScore, ScoreMateInMaxPly-1)
			} else if ttEntry.Score >= beta {
				// Negative Extension: TT move isn't singular and fails high anyway
				extension = -1
			}
		}

		// Compute capture/quiet SEE and quiet history before MakeMove for pruning
		var pruneBySEE bool
		var quietHist int32
		if isQuiet {
			quietHist = td.quietHistoryScore(td.Pos.SideToMove, ply, m)
		}
		if !isPV && !inCheck && bestScore > -ScoreMateInMaxPly && legalMoves >= 1 && depth <= 6 {
			if isQuiet {
				if depth <= 3 && !movegen.SEEThreshold(&td.Pos, m, -td.Params.SEEQuietMargin*depth*depth) {
					pruneBySEE = true
				}
			} else if m.IsCapture() && !(m.IsPromotion() && m.PromoPieceType() == board.Queen) {
				if !movegen.SEEThreshold(&td.Pos, m, -td.Params.SEECapMargin*depth) {
					pruneBySEE = true
				}
			}
		}

		if !td.Pos.MakeMoveChecked(m, inCheck, pinned) {
			continue
		}
		td.Engine.TT.Prefetch(td.Pos.Hash())
		givesCheck := td.Pos.InCheck()

		if !isPV && !inCheck && !givesCheck && bestScore > -ScoreMateInMaxPly && legalMoves >= 1 {
			if pruneBySEE {
				td.Pos.UnmakeMove(m)
				continue
			}
			if isQuiet {
				lmpLimit := 3 + depth*depth
				if !improving {
					lmpLimit /= 2
				}
				if depth <= 4 && legalMoves >= lmpLimit {
					td.Pos.UnmakeMove(m)
					continue
				}
				if depth <= 5 && alpha < ScoreMateInMaxPly && staticEval+td.Params.FutilityBase+td.Params.FutilityDepth*depth <= alpha {
					td.Pos.UnmakeMove(m)
					continue
				}
				if depth <= 3 && quietHist < int32(-td.Params.HistPruneMargin*depth) {
					td.Pos.UnmakeMove(m)
					continue
				}
			}
		}

		legalMoves++
		td.Stack[ply].CurrentMove = m
		newDepth := depth - 1 + extension

		var nodesBefore uint64
		if ply == 0 && td.IsMain {
			nodesBefore = td.LocalNodes
		}

		var score int
		if legalMoves == 1 {
			score = -td.negamax(newDepth, -beta, -alpha, ply+1, isPV, false)
		} else {
			r := 0
			if depth >= 3 && legalMoves >= 2 && isQuiet {
				r = LMRTable[min(depth, 63)][min(legalMoves, 63)]
				if isPV {
					r--
				} else if !improving && ply >= 2 && td.Stack[ply-2].StaticEval != ScoreNone {
					r++
				}
				if givesCheck {
					r--
				}
				if m == td.Stack[ply].Killers[0] || m == td.Stack[ply].Killers[1] {
					r--
				}
				r -= int(quietHist / int32(td.Params.LMRQuietDiv))
				if r < 0 {
					r = 0
				}
				if r > newDepth-1 {
					r = newDepth - 1
				}
				if r < 0 {
					r = 0
				}
			} else if !isPV && depth >= 3 && legalMoves >= 3 && m.IsCapture() && !m.IsPromotion() && !givesCheck && mp.stage == stageBadCaps {
				// Capture LMR restricted to non-PV losing captures adjusted by Capture History (S-8)
				r = 1
				if mpPiece := m.MovedPiece(); mpPiece < 12 {
					if ct := m.CapturedPiece().Type(); ct < 6 {
						r -= int(td.CapHist[mpPiece][m.To()][ct] / int32(td.Params.LMRCapDiv))
					}
				}
				if r < 0 {
					r = 0
				}
				if r > newDepth-1 {
					r = newDepth - 1
				}
				if r < 0 {
					r = 0
				}
			}

			score = -td.negamax(newDepth-r, -alpha-1, -alpha, ply+1, false, false)
			if score > alpha && r > 0 {
				score = -td.negamax(newDepth, -alpha-1, -alpha, ply+1, false, false)
			}
			if isPV && score > alpha && score < beta {
				score = -td.negamax(newDepth, -beta, -alpha, ply+1, true, false)
			}
		}

		td.Pos.UnmakeMove(m)
		if td.Aborted {
			return 0
		}
		if ply == 0 && td.IsMain {
			spent := td.LocalNodes - nodesBefore
			td.RootNodes[m.From()][m.To()] += spent
			td.TotalRootNodes += spent
		}

		if score > bestScore {
			bestScore = score
			bestMove = m
			if score > alpha {
				alpha = score
				td.PVTable[ply][ply] = m
				for next := ply + 1; next < td.PVLength[ply+1]; next++ {
					td.PVTable[ply][next] = td.PVTable[ply+1][next]
				}
				td.PVLength[ply] = td.PVLength[ply+1]

				if alpha >= beta {
					if isQuiet {
						td.updateKillers(ply, m)
						td.updateCounterMove(ply, m)
						td.updateQuietHistory(ply, depth, m, quietsTried[:numQuiets])
					} else if m.IsCapture() {
						td.updateCaptureHistory(depth, m, capturesTried[:numCaptures])
					}
					break
				}
			}
		}

		if isQuiet {
			if numQuiets < len(quietsTried) {
				quietsTried[numQuiets] = m
				numQuiets++
			}
		} else if m.IsCapture() {
			if numCaptures < len(capturesTried) {
				capturesTried[numCaptures] = m
				numCaptures++
			}
		}
	}

	if legalMoves == 0 {
		if excludedMove != board.NoMove {
			return alpha
		}
		if inCheck {
			return -ScoreMate + ply
		}
		return ScoreDraw
	}

	if excludedMove == board.NoMove && !(ply == 0 && len(td.Limits.RootExcludeMoves) > 0) && td.Engine != nil && td.Engine.TT != nil {
		bound := tt.BoundUpper
		if bestScore >= beta {
			bound = tt.BoundLower
		} else if bestScore > origAlpha {
			bound = tt.BoundExact
		}
		// Update Correction Histories (Pawn, Non-Pawn W/B, Minor, Major) on quiet/non-check positions
		if !inCheck && staticEval != ScoreNone &&
			bestScore < ScoreMateInMaxPly && bestScore > -ScoreMateInMaxPly &&
			(bestMove == board.NoMove || (!bestMove.IsCapture() && !bestMove.IsPromotion())) {
			if (bound == tt.BoundExact) ||
				(bound == tt.BoundLower && bestScore > staticEval) ||
				(bound == tt.BoundUpper && bestScore < staticEval) {
				td.updateCorrHist(depth, bestScore-staticEval)
			}
		}
		td.Engine.TT.Store(td.Pos.Hash(), bestMove, bestScore, rawEval, depth, bound, ply)
	}

	return bestScore
}
