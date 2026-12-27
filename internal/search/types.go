package search

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/nnue"
	"github.com/sushantpardhi/scylla/internal/tt"
)

const (
	ScoreInfinite     = 32000
	ScoreMate         = 31000
	MaxPly            = 128
	ScoreMateInMaxPly = ScoreMate - MaxPly // 30872
	ScoreDraw         = 0
	ScoreNone         = 32001
	DefaultHashMB     = 64
	DefaultThreads    = 1
)

var LMRTable [64][64]int

func init() {
	for d := 1; d < 64; d++ {
		for m := 1; m < 64; m++ {
			LMRTable[d][m] = int(0.75 + math.Log(float64(d))*math.Log(float64(m))/2.25)
		}
	}
}

type Limits struct {
	MaxDepth         int
	MaxNodes         uint64 // Hard node cap for Thread 0 / single-thread datagen
	SoftNodes        uint64 // Soft node cap checked after each completed iteration
	MoveTimeMs       int64
	WhiteTimeMs      int64
	BlackTimeMs      int64
	WhiteIncMs       int64
	BlackIncMs       int64
	MovesToGo        int
	MoveOverheadMs   int64
	HasClock         bool
	HasMoveTime      bool
	PreClearedStop   bool
	Infinite         bool
	HasTimeLimit     bool
	StartTime        time.Time
	SoftDeadline     time.Time
	HardDeadline     time.Time
	RootExcludeMoves []board.Move
	MultiPV          int
}

type SearchInfo struct {
	Depth    int
	SelDepth int
	MultiPV  int
	ScoreCP  int
	IsMate   bool
	MateIn   int
	Nodes    uint64
	NPS      uint64
	Hashfull int
	TimeMs   int64
	PV       []board.Move
}

type InfoCallback func(info SearchInfo)

type SearchStackEntry struct {
	Ply          int
	StaticEval   int
	CurrentMove  board.Move
	ExcludedMove board.Move
	Killers      [2]board.Move
}

type ThreadData struct {
	ID            int
	IsMain        bool
	Pos           board.Position
	SearchRootPly int
	Nodes         atomic.Uint64
	LocalNodes    uint64
	SelDepth      int
	Aborted       bool

	Stack        [MaxPly + 4]SearchStackEntry
	PVTable      [MaxPly + 4][MaxPly + 4]board.Move
	PVLength     [MaxPly + 4]int
	History         [2][64][64]int32
	CapHist         [12][64][6]int32
	ContHist        [12][64][12][64]int16
	PawnCorrHist    [2][16384]int32
	NonPawnCorrHist [2][2][16384]int32
	MinorCorrHist   [2][16384]int32
	MajorCorrHist   [2][16384]int32
	CounterMoves    [13][64]board.Move
	RootNodes       [64][64]uint64
	TotalRootNodes  uint64

	BestMove  board.Move
	BestScore int
	Completed int

	Params SearchParams
	Engine *Engine
	Limits Limits
}

type SearchResult struct {
	BestMove board.Move
	Score    int
	Depth    int
	Nodes    uint64
}

type Engine struct {
	TT         *tt.Table
	Net        *nnue.Network
	UseNNUE    bool
	EvalPath   string
	NumThreads int
	Params     SearchParams
	StopFlag   atomic.Bool
	Threads    []*ThreadData
	OnInfo     InfoCallback
}
