package search

import (
	"testing"

	"github.com/sushantpardhi/scylla/internal/board"
)

func TestCorrectionHistoriesUpdateAndApply(t *testing.T) {
	td := newTestThreadData(board.StartFEN)
	raw := 100
	if got := td.correctStaticEval(raw); got != raw {
		t.Fatalf("expected zeroed correction hist to preserve eval %d, got %d", raw, got)
	}

	// Repeated positive diff should push all 5 tables positive and raise corrected eval
	for i := 0; i < 8; i++ {
		td.updateCorrHist(6, 40)
	}
	got := td.correctStaticEval(raw)
	if got <= raw {
		t.Fatalf("expected positive correction to raise eval above %d, got %d", raw, got)
	}
	if td.correctStaticEval(ScoreMateInMaxPly-5) >= ScoreMateInMaxPly {
		t.Fatal("correctStaticEval must clamp below ScoreMateInMaxPly")
	}

	// Verify individual table entries were populated and bounded
	us := td.Pos.SideToMove
	checks := []struct {
		name string
		val  int32
	}{
		{"pawn", td.PawnCorrHist[us][td.Pos.PawnHash()&16383]},
		{"nonPawnW", td.NonPawnCorrHist[us][board.White][td.Pos.NonPawnHash(board.White)&16383]},
		{"nonPawnB", td.NonPawnCorrHist[us][board.Black][td.Pos.NonPawnHash(board.Black)&16383]},
		{"minor", td.MinorCorrHist[us][td.Pos.MinorHash()&16383]},
		{"major", td.MajorCorrHist[us][td.Pos.MajorHash()&16383]},
	}
	for _, c := range checks {
		if c.val <= 0 || c.val > corrHistMax {
			t.Fatalf("%s corr hist out of expected (0, %d]: got %d", c.name, corrHistMax, c.val)
		}
	}

	// Engine.Clear must reset all correction histories
	td.Engine.Threads = []*ThreadData{td}
	td.Engine.Clear()
	if td.correctStaticEval(raw) != raw {
		t.Fatalf("expected Clear to reset correction histories, got %d", td.correctStaticEval(raw))
	}
}
