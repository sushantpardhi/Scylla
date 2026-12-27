package search

import (
	"testing"
	"time"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/tt"
)

func newTestThreadData(fen string) *ThreadData {
	eng := &Engine{
		TT:         tt.NewTable(1),
		NumThreads: 1,
		Params:     DefaultSearchParams(),
	}
	td := &ThreadData{
		ID:     0,
		IsMain: true,
		Engine: eng,
		Params: DefaultSearchParams(),
	}
	if err := td.Pos.LoadFEN(fen); err != nil {
		panic(err)
	}
	return td
}

func TestInitTimeLimitsAndCheckStop(t *testing.T) {
	// Infinite
	limInf := Limits{Infinite: true}
	initTimeLimits(&limInf, board.White)
	if limInf.HasTimeLimit {
		t.Fatal("expected Infinite to have HasTimeLimit=false")
	}

	// MoveTimeMs
	limMT := Limits{MoveTimeMs: 500}
	initTimeLimits(&limMT, board.White)
	if !limMT.HasTimeLimit || limMT.SoftDeadline != limMT.HardDeadline {
		t.Fatalf("expected MoveTimeMs to set equal Soft/Hard deadlines, got %+v", limMT)
	}

	// Clock time
	limClock := Limits{WhiteTimeMs: 60000, WhiteIncMs: 1000, MovesToGo: 20, HasClock: true}
	initTimeLimits(&limClock, board.White)
	if !limClock.HasTimeLimit || limClock.SoftDeadline.After(limClock.HardDeadline) {
		t.Fatalf("expected SoftDeadline <= HardDeadline, got %+v", limClock)
	}

	// Zero / negative clock and movetime 0 must never become infinite searches
	for _, tc := range []struct {
		name string
		lim  Limits
	}{
		{"clock_zero", Limits{HasClock: true, WhiteTimeMs: 0}},
		{"clock_negative", Limits{HasClock: true, WhiteTimeMs: -50}},
		{"movetime_zero", Limits{HasMoveTime: true, MoveTimeMs: 0}},
	} {
		lim := tc.lim
		initTimeLimits(&lim, board.White)
		if !lim.HasTimeLimit || lim.HardDeadline.Sub(lim.StartTime) != time.Millisecond {
			t.Fatalf("%s: expected 1ms hard deadline with HasTimeLimit=true, got %+v", tc.name, lim)
		}
	}

	// Sudden-death (inc == 0, mtg == 0) tightens maxMs to <= safeRem/5
	limSD := Limits{HasClock: true, WhiteTimeMs: 10025, MoveOverheadMs: 25}
	initTimeLimits(&limSD, board.White)
	if got := limSD.HardDeadline.Sub(limSD.StartTime); got > 2000*time.Millisecond {
		t.Fatalf("expected sudden-death hard deadline <= 2000ms, got %v", got)
	}

	// checkStop must NEVER abort when Completed < 1
	td := newTestThreadData(board.StartFEN)
	td.Limits = Limits{MaxNodes: 1, HasTimeLimit: true, HardDeadline: time.Now().Add(-time.Second)}
	td.Engine.StopFlag.Store(true)
	td.Completed = 0
	td.checkStop()
	if td.Aborted {
		t.Fatal("checkStop must not abort while Completed < 1")
	}

	// Once Completed >= 1, StopFlag triggers abort
	td.Completed = 1
	td.checkStop()
	if !td.Aborted {
		t.Fatal("expected checkStop to abort when Completed >= 1 and StopFlag is set")
	}

	// Node-based & score-drop dynamic soft deadline scaling
	if got := computeSoftDeadlineScale(4, 1, 100, 10, 100); got != 100 {
		t.Fatalf("expected depth<5 scale 100, got %d", got)
	}
	dominant := computeSoftDeadlineScale(8, 5, 0, 95, 100)
	contested := computeSoftDeadlineScale(8, 1, 70, 25, 100)
	if !(dominant < 75 && contested > 150 && contested <= 220) {
		t.Fatalf("unexpected node/score-drop scales: dominant=%d contested=%d", dominant, contested)
	}
}

func TestScoreMovesAndPickNextMove(t *testing.T) {
	td := newTestThreadData("r1bqkbnr/pppp1ppp/2n5/4p3/4P3/5N2/PPPP1PPP/RNBQKB1R w KQkq - 2 3")
	var ml board.MoveList
	movegen.GenerateAll(&td.Pos, &ml)

	// Pick a quiet move as TT move, another as killer
	ttMove := ml.Moves[0]
	killerMove := ml.Moves[1]
	td.Stack[0].Killers[0] = killerMove

	td.scoreMoves(&ml, 0, ttMove.Key16())
	first := pickNextMove(&ml, 0)
	if first != ttMove {
		t.Fatalf("expected TT move %v first, got %v", ttMove, first)
	}

	// Verify descending partial selection sort order
	prevScore := ml.Scores[0]
	for i := 1; i < ml.Count; i++ {
		_ = pickNextMove(&ml, i)
		if ml.Scores[i] > prevScore {
			t.Fatalf("pickNextMove out of order at %d: %d > %d", i, ml.Scores[i], prevScore)
		}
		prevScore = ml.Scores[i]
	}
}

func TestQuiescenceCheckmateDetection(t *testing.T) {
	// Fool's mate position: White is in checkmate
	td := newTestThreadData("rnb1kbnr/pppp1ppp/8/4p3/6Pq/5P2/PPPPP2P/RNBQKBNR w KQkq - 1 3")
	score := td.quiescence(-ScoreInfinite, ScoreInfinite, 4)
	if score != -ScoreMate+4 {
		t.Fatalf("expected checkmate score %d, got %d", -ScoreMate+4, score)
	}
}

func TestQuiescenceWinningCapture(t *testing.T) {
	// White pawn on d4 can capture hanging black queen on e5
	td := newTestThreadData("4k3/8/8/4q3/3P4/8/8/4K3 w - - 0 1")
	score := td.quiescence(-ScoreInfinite, ScoreInfinite, 1)
	// White is down a queen (~ -900 cp) statically, but dxe5 wins the hanging queen (+100+ cp)
	if score <= 0 {
		t.Fatalf("expected positive score after capturing hanging queen, got %d", score)
	}
}

func TestQuiescenceStandPatTTStore(t *testing.T) {
	td := newTestThreadData("4k3/8/8/8/8/8/4Q3/4K3 w - - 0 1")
	score := td.quiescence(-5000, -4000, 1)
	if score < -4000 {
		t.Fatalf("expected stand-pat beta cutoff >= -4000, got %d", score)
	}
	entry, hit := td.Engine.TT.Probe(td.Pos.Hash(), 1)
	if !hit {
		t.Fatal("expected stand-pat beta cutoff to populate TT entry")
	}
	if entry.Bound != tt.BoundLower || entry.Score != score {
		t.Fatalf("unexpected TT entry on stand-pat cutoff: got %+v (want BoundLower, score=%d)", entry, score)
	}
}

func BenchmarkScoreMovesAndQuiescence(b *testing.B) {
	td := newTestThreadData("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1")
	var ml board.MoveList
	movegen.GenerateAll(&td.Pos, &ml)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		td.scoreMoves(&ml, 0, 0)
		_ = td.quiescence(-ScoreInfinite, ScoreInfinite, 1)
	}
}
