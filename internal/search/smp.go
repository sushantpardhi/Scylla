package search

import (
	"sync"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/nnue"
	"github.com/sushantpardhi/scylla/internal/tt"
)

func NewEngine(hashMB int, threads int) *Engine {
	if hashMB < 1 {
		hashMB = DefaultHashMB
	}
	if threads < 1 {
		threads = DefaultThreads
	}
	if threads > 256 {
		threads = 256
	}

	e := &Engine{
		TT:         tt.NewTableWithMode(hashMB, threads == 1),
		NumThreads: threads,
		Params:     DefaultSearchParams(),
	}
	e.SetThreads(threads)
	return e
}

func (e *Engine) SetHash(mb int) {
	if mb < 1 {
		mb = 1
	}
	e.TT.Resize(mb)
}

func (e *Engine) SetThreads(threads int) {
	if threads < 1 {
		threads = 1
	}
	if threads > 256 {
		threads = 256
	}
	e.NumThreads = threads
	if e.TT != nil {
		e.TT.SetSingleThreaded(threads == 1)
	}
	e.Threads = make([]*ThreadData, threads)
	for i := 0; i < threads; i++ {
		e.Threads[i] = &ThreadData{
			ID:     i,
			IsMain: i == 0,
			Engine: e,
		}
	}
}

func (e *Engine) SetUseNNUE(enabled bool) {
	e.UseNNUE = enabled
}

func (e *Engine) LoadEvalFile(path string) error {
	net, err := nnue.LoadFile(path)
	if err != nil {
		return err
	}
	e.Net = net
	e.EvalPath = path
	e.UseNNUE = true
	return nil
}

func (e *Engine) SetInfoCallback(cb InfoCallback) {
	e.OnInfo = cb
}

func (e *Engine) Clear() {
	e.TT.Clear()
	for _, td := range e.Threads {
		td.History = [2][64][64]int32{}
		td.CapHist = [12][64][6]int32{}
		td.ContHist = [12][64][12][64]int16{}
		td.PawnCorrHist = [2][16384]int32{}
		td.NonPawnCorrHist = [2][2][16384]int32{}
		td.MinorCorrHist = [2][16384]int32{}
		td.MajorCorrHist = [2][16384]int32{}
		td.CounterMoves = [13][64]board.Move{}
		td.Stack = [MaxPly + 4]SearchStackEntry{}
	}
}

func (e *Engine) Stop() {
	e.StopFlag.Store(true)
}

func copyPosition(dst, src *board.Position) {
	dst.Pieces = src.Pieces
	dst.Colors = src.Colors
	dst.AllPieces = src.AllPieces
	dst.Mailbox = src.Mailbox
	dst.SideToMove = src.SideToMove
	dst.HistPly = src.HistPly
	dst.FullMoveNumber = src.FullMoveNumber
	dst.Net = src.Net
	dst.UseNNUE = src.UseNNUE
	copy(dst.States[:src.HistPly+1], src.States[:src.HistPly+1])
	dst.ResetAccTags()
	if src.UseNNUE && src.Net != nil {
		dst.AccStack[src.HistPly&board.AccRingMask] = *src.EnsureAcc()
		dst.SetAccValid(src.HistPly)
	} else {
		dst.AccStack[src.HistPly&board.AccRingMask].Computed = false
	}
}

func (e *Engine) Search(rootPos *board.Position, limits Limits) SearchResult {
	if !limits.PreClearedStop {
		e.StopFlag.Store(false)
	}
	e.TT.NewSearch()
	initTimeLimits(&limits, rootPos.SideToMove)
	params := e.Params
	if params.RFPMargin == 0 {
		params = DefaultSearchParams()
	}

	for _, td := range e.Threads {
		copyPosition(&td.Pos, rootPos)
		td.SearchRootPly = rootPos.HistPly
		td.Nodes.Store(0)
		td.LocalNodes = 0
		td.SelDepth = 0
		td.Aborted = false
		td.BestMove = board.NoMove
		td.BestScore = 0
		td.Completed = 0
		td.Params = params
		td.Limits = limits
		td.Engine = e
		td.Stack[0] = SearchStackEntry{}
		td.Stack[1].Killers = [2]board.Move{}
		if td.IsMain {
			td.RootNodes = [64][64]uint64{}
			td.TotalRootNodes = 0
		}
	}

	mainTD := e.Threads[0]
	if len(e.Threads) == 1 {
		mainTD.iterativeDeepening()
		e.StopFlag.Store(true)
	} else {
		var wg sync.WaitGroup
		for i := 1; i < len(e.Threads); i++ {
			wg.Add(1)
			go func(td *ThreadData) {
				defer wg.Done()
				td.iterativeDeepening()
			}(e.Threads[i])
		}
		mainTD.iterativeDeepening()
		e.StopFlag.Store(true)
		wg.Wait()
	}

	mainTD.Nodes.Store(mainTD.LocalNodes)
	var totalNodes uint64
	for _, td := range e.Threads {
		totalNodes += td.Nodes.Load()
	}

	bestMove := mainTD.BestMove
	if bestMove == board.NoMove {
		var tmpPos board.Position
		copyPosition(&tmpPos, rootPos)
		var ml board.MoveList
		movegen.GenerateAll(&tmpPos, &ml)
		for i := 0; i < ml.Count; i++ {
			if len(limits.RootExcludeMoves) > 0 && isExcludedMove(ml.Moves[i], limits.RootExcludeMoves) {
				continue
			}
			if tmpPos.MakeMove(ml.Moves[i]) {
				bestMove = ml.Moves[i]
				tmpPos.UnmakeMove(ml.Moves[i])
				break
			}
		}
	}

	return SearchResult{
		BestMove: bestMove,
		Score:    mainTD.BestScore,
		Depth:    mainTD.Completed,
		Nodes:    totalNodes,
	}
}
