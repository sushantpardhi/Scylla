package search

import (
	"time"

	"github.com/sushantpardhi/scylla/internal/board"
)

func initTimeLimits(limits *Limits, us board.Color) {
	if limits.StartTime.IsZero() {
		limits.StartTime = time.Now()
	}
	if limits.Infinite {
		limits.HasTimeLimit = false
		return
	}
	if limits.HasMoveTime || limits.MoveTimeMs > 0 {
		overhead := limits.MoveOverheadMs
		if overhead <= 0 {
			overhead = 10
		}
		dur := time.Duration(max(1, limits.MoveTimeMs-overhead)) * time.Millisecond
		limits.SoftDeadline = limits.StartTime.Add(dur)
		limits.HardDeadline = limits.SoftDeadline
		limits.HasTimeLimit = true
		return
	}

	var rem, inc int64
	if us == board.White {
		rem = limits.WhiteTimeMs
		inc = limits.WhiteIncMs
	} else {
		rem = limits.BlackTimeMs
		inc = limits.BlackIncMs
	}

	if !limits.HasClock && rem <= 0 {
		limits.HasTimeLimit = false
		return
	}
	if rem <= 0 {
		limits.SoftDeadline = limits.StartTime.Add(1 * time.Millisecond)
		limits.HardDeadline = limits.SoftDeadline
		limits.HasTimeLimit = true
		return
	}

	overhead := limits.MoveOverheadMs
	if overhead <= 0 {
		overhead = 25
	}
	safeRem := max(1, rem-overhead)
	mtg := limits.MovesToGo
	if mtg <= 0 || mtg > 40 {
		mtg = 25
	}

	optMs := safeRem/int64(mtg) + (inc*3)/4
	maxMs := safeRem / 3
	if inc == 0 && limits.MovesToGo == 0 {
		maxMs = min(safeRem/5, optMs*3)
	}
	if optMs > maxMs {
		optMs = maxMs
	}
	if optMs < 1 {
		optMs = 1
	}
	if maxMs > safeRem {
		maxMs = safeRem
	}
	if maxMs < 1 {
		maxMs = 1
	}

	limits.SoftDeadline = limits.StartTime.Add(time.Duration(optMs) * time.Millisecond)
	limits.HardDeadline = limits.StartTime.Add(time.Duration(maxMs) * time.Millisecond)
	limits.HasTimeLimit = true
}

// computeSoftDeadlineScale returns a percentage multiplier for the base soft deadline
// combining best-move stability, score drop, and node-based effort distribution.
func computeSoftDeadlineScale(depth, bestMoveStreak, scoreDrop int, bestMoveNodes, totalRootNodes uint64) int64 {
	scalePct := int64(100)
	if depth < 5 {
		return scalePct
	}
	if bestMoveStreak >= 5 {
		scalePct = 75
	} else if bestMoveStreak >= 3 {
		scalePct = 88
	} else if bestMoveStreak == 1 {
		scalePct = 125
	}
	if scoreDrop >= 25 {
		scalePct += 25
	}
	if scoreDrop >= 60 {
		scalePct += 25
	}
	if totalRootNodes > 0 && bestMoveNodes <= totalRootNodes {
		// Node TM: spend less when one move dominates the tree, more when moves compete.
		// factor = (1.5 - frac) * 1.35, mapped to percentage [65, 150].
		fracPct := int64((bestMoveNodes * 100) / totalRootNodes)
		nodePct := ((150 - fracPct) * 135) / 100
		if nodePct < 65 {
			nodePct = 65
		} else if nodePct > 150 {
			nodePct = 150
		}
		scalePct = (scalePct * nodePct) / 100
	}
	if scalePct < 40 {
		return 40
	}
	if scalePct > 220 {
		return 220
	}
	return scalePct
}

func (td *ThreadData) checkStop() {
	td.LocalNodes++
	if td.Completed < 1 {
		if (td.LocalNodes & 1023) == 0 {
			td.Nodes.Store(td.LocalNodes)
		}
		return
	}
	if td.IsMain && td.Limits.MaxNodes > 0 && td.LocalNodes >= td.Limits.MaxNodes {
		td.Aborted = true
		if td.Engine != nil {
			td.Engine.StopFlag.Store(true)
		}
		return
	}
	if (td.LocalNodes & 1023) == 0 {
		td.Nodes.Store(td.LocalNodes)
		if td.Engine != nil && td.Engine.StopFlag.Load() {
			td.Aborted = true
			return
		}
		if td.IsMain && td.Limits.HasTimeLimit && time.Now().After(td.Limits.HardDeadline) {
			td.Aborted = true
			if td.Engine != nil {
				td.Engine.StopFlag.Store(true)
			}
		}
	}
}
