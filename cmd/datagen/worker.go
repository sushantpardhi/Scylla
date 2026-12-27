package main

import (
	"bufio"
	"os"
	"sync/atomic"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/nnue"
	"github.com/sushantpardhi/scylla/internal/search"
)

const (
	maxOpeningAttempts   = 32
	openingSanityNodes   = 1000
	openingMaxAbsScore   = 600
	maxGamePlies         = 512
	minRecordPly         = 10
	winAdjMinPly         = 24
	winAdjScoreThreshold = 1000
	winAdjStreakTarget   = 5
	drawAdjMinPly        = 80
	drawAdjScoreLimit    = 10
	drawAdjStreakTarget  = 8
	shardBufferSize      = 256 * 1024
)

type workerConfig struct {
	id           int
	totalGames   int64
	nodes        uint64
	softNodes    uint64
	hashMB       int
	net          *nnue.Network
	bookLines    []string
	randomPlies  int
	seed         uint64
	shardPath    string
	gamesClaimed *atomic.Int64
	gamesDone    *atomic.Int64
	posCount     *atomic.Int64
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func clampInt16Score(score int) int16 {
	if score > 10000 {
		return 10000
	}
	if score < -10000 {
		return -10000
	}
	return int16(score)
}

func prepareOpening(pos *board.Position, eng *search.Engine, bookLines []string, randomPlies int, rng *splitMix64) bool {
	sanityLimits := search.Limits{
		MaxNodes: openingSanityNodes,
		MaxDepth: 64,
	}
	for attempt := 0; attempt < maxOpeningAttempts; attempt++ {
		if !sampleOpeningPosition(pos, bookLines, randomPlies, rng) {
			continue
		}
		res := eng.Search(pos, sanityLimits)
		if absInt(res.Score) <= openingMaxAbsScore {
			return true
		}
	}
	return false
}

func playSelfPlayGame(
	pos *board.Position,
	eng *search.Engine,
	bookLines []string,
	randomPlies int,
	nodesLimit uint64,
	softNodesLimit uint64,
	rng *splitMix64,
	pending *[maxGamePlies][board.SampleRecordSize]byte,
) (int, uint8, bool) {
	eng.Clear()
	if !prepareOpening(pos, eng, bookLines, randomPlies, rng) {
		return 0, board.SampleOutcomeDraw, false
	}

	limits := search.Limits{
		MaxNodes:  nodesLimit,
		SoftNodes: softNodesLimit,
		MaxDepth:  64,
	}
	if softNodesLimit > 0 && limits.MaxNodes < softNodesLimit*4 {
		limits.MaxNodes = softNodesLimit * 4
	}

	var legal board.MoveList
	numPending := 0
	winStreak := 0
	winSign := 0
	drawStreak := 0
	whiteOutcome := board.SampleOutcomeDraw

	terminatedCleanly := false
	for pos.HistPly < maxGamePlies {
		inCheck := pos.InCheck()
		if pos.IsInsufficientMaterial() || pos.IsRepetition(pos.HistPly+1) {
			whiteOutcome = board.SampleOutcomeDraw
			terminatedCleanly = true
			break
		}
		if pos.IsFiftyMoveDraw() {
			movegen.GenerateLegal(pos, &legal)
			if legal.Count == 0 && inCheck {
				if pos.SideToMove == board.Black {
					whiteOutcome = board.SampleOutcomeWin
				} else {
					whiteOutcome = board.SampleOutcomeLoss
				}
			} else {
				whiteOutcome = board.SampleOutcomeDraw
			}
			terminatedCleanly = true
			break
		}

		res := eng.Search(pos, limits)
		if res.BestMove == board.NoMove {
			movegen.GenerateLegal(pos, &legal)
			if legal.Count == 0 {
				if inCheck {
					if pos.SideToMove == board.Black {
						whiteOutcome = board.SampleOutcomeWin
					} else {
						whiteOutcome = board.SampleOutcomeLoss
					}
				} else {
					whiteOutcome = board.SampleOutcomeDraw
				}
			}
			terminatedCleanly = true
			break
		}

		whiteScore := res.Score
		if pos.SideToMove == board.Black {
			whiteScore = -whiteScore
		}

		if pos.HistPly >= minRecordPly &&
			!inCheck &&
			!res.BestMove.IsCapture() &&
			!res.BestMove.IsPromotion() &&
			absInt(res.Score) <= 3000 &&
			numPending < maxGamePlies {
			plyByte := pos.HistPly
			if plyByte > 255 {
				plyByte = 255
			}
			pending[numPending] = board.PackSample(pos, clampInt16Score(whiteScore), 0, uint8(plyByte))
			numPending++
		}

		if pos.HistPly >= winAdjMinPly && absInt(whiteScore) >= winAdjScoreThreshold {
			sign := 1
			if whiteScore < 0 {
				sign = -1
			}
			if sign == winSign {
				winStreak++
			} else {
				winSign = sign
				winStreak = 1
			}
			if winStreak >= winAdjStreakTarget {
				if winSign > 0 {
					whiteOutcome = board.SampleOutcomeWin
				} else {
					whiteOutcome = board.SampleOutcomeLoss
				}
				terminatedCleanly = true
				break
			}
		} else {
			winStreak = 0
			winSign = 0
		}

		if pos.HistPly >= drawAdjMinPly && absInt(whiteScore) <= drawAdjScoreLimit {
			drawStreak++
			if drawStreak >= drawAdjStreakTarget {
				whiteOutcome = board.SampleOutcomeDraw
				terminatedCleanly = true
				break
			}
		} else {
			drawStreak = 0
		}

		if !pos.MakeMove(res.BestMove) {
			break
		}
	}

	if !terminatedCleanly {
		return 0, board.SampleOutcomeDraw, false
	}

	return numPending, whiteOutcome, true
}

func runWorker(cfg workerConfig) error {
	f, err := os.Create(cfg.shardPath)
	if err != nil {
		return err
	}

	bw := bufio.NewWriterSize(f, shardBufferSize)
	eng := search.NewEngine(cfg.hashMB, 1)
	if cfg.net != nil {
		eng.Net = cfg.net
		eng.SetUseNNUE(true)
	}

	pos := new(board.Position)
	if cfg.net != nil {
		pos.AttachNNUE(cfg.net, true)
	}

	rng := splitMix64{state: cfg.seed}
	pending := new([maxGamePlies][board.SampleRecordSize]byte)

	for cfg.gamesClaimed.Add(1) <= cfg.totalGames {
		numPending, outcome, ok := playSelfPlayGame(pos, eng, cfg.bookLines, cfg.randomPlies, cfg.nodes, cfg.softNodes, &rng, pending)
		if !ok {
			cfg.gamesDone.Add(1)
			continue
		}

		for i := 0; i < numPending; i++ {
			pending[i][28] = outcome
			if _, err := bw.Write(pending[i][:]); err != nil {
				_ = f.Close()
				return err
			}
		}

		cfg.posCount.Add(int64(numPending))
		cfg.gamesDone.Add(1)
	}

	if err := bw.Flush(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
