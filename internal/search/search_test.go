package search

import (
	"math/rand"
	"runtime"
	"testing"
	"time"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/nnue"
)

func loadPos(t *testing.T, fen string) *board.Position {
	t.Helper()
	var pos board.Position
	if err := pos.LoadFEN(fen); err != nil {
		t.Fatalf("LoadFEN(%q) failed: %v", fen, err)
	}
	return &pos
}

func isLegalMove(pos *board.Position, m board.Move) bool {
	if m == board.NoMove {
		return false
	}
	var copyPos board.Position
	copyPosition(&copyPos, pos)
	var ml board.MoveList
	movegen.GenerateAll(&copyPos, &ml)
	for i := 0; i < ml.Count; i++ {
		if ml.Moves[i] == m {
			ok := copyPos.MakeMove(m)
			if ok {
				copyPos.UnmakeMove(m)
			}
			return ok
		}
	}
	return false
}

func TestSearchMateInOne(t *testing.T) {
	// Scholar's Mate: Qxf7#
	pos := loadPos(t, "r1bqkb1r/pppp1ppp/2n2n2/4p2Q/2B1P3/8/PPPP1PPP/RNB1K1NR w KQkq - 4 4")
	eng := NewEngine(16, 1)
	res := eng.Search(pos, Limits{MaxDepth: 4})
	if res.BestMove.UCI() != "h5f7" {
		t.Fatalf("expected h5f7, got %s (score=%d)", res.BestMove.UCI(), res.Score)
	}
	if res.Score != ScoreMate-1 {
		t.Fatalf("expected mate-in-1 score %d, got %d", ScoreMate-1, res.Score)
	}
}

func TestSearchMateInTwoOperaGame(t *testing.T) {
	// Opera Game: 1.Qb8+ Nxb8 2.Rd8#
	pos := loadPos(t, "4kb1r/p2n1ppp/4q3/4p1B1/4P3/1Q6/PPP2PPP/2KR4 w k - 1 16")
	eng := NewEngine(16, 1)
	res := eng.Search(pos, Limits{MaxDepth: 6})
	if res.BestMove.UCI() != "b3b8" {
		t.Fatalf("expected b3b8, got %s (score=%d)", res.BestMove.UCI(), res.Score)
	}
	if res.Score != ScoreMate-3 {
		t.Fatalf("expected mate-in-2 score %d, got %d", ScoreMate-3, res.Score)
	}
}

func TestSearchMateInThree(t *testing.T) {
	// 1.Qxf7+ Kh8 2.Qxf8+ Rxf8 3.Rxf8# (or 1...Rxf7 2.Re8+ Rf8 3.Rfxf8#)
	pos := loadPos(t, "rn3rk1/5ppp/8/8/8/8/5QPP/4RRK1 w - - 0 1")
	eng := NewEngine(16, 1)
	res := eng.Search(pos, Limits{MaxDepth: 7})
	if res.BestMove.UCI() != "f2f7" {
		t.Fatalf("expected f2f7, got %s (score=%d)", res.BestMove.UCI(), res.Score)
	}
	if res.Score != ScoreMate-5 {
		t.Fatalf("expected mate-in-3 score %d, got %d", ScoreMate-5, res.Score)
	}
}

func TestSearchWACTacticalQg6(t *testing.T) {
	pos := loadPos(t, "2rr3k/pp3pp1/1nnqbN1p/3pN3/2pP4/2P3Q1/PPB4P/R4RK1 w - - 0 1")
	eng := NewEngine(32, 1)
	res := eng.Search(pos, Limits{MaxDepth: 7})
	if res.BestMove.UCI() != "g3g6" {
		t.Fatalf("expected g3g6, got %s (score=%d)", res.BestMove.UCI(), res.Score)
	}
}

func TestSearchPerpetualCheckDraw(t *testing.T) {
	// White is down 2 Queens + Rook, but saves a draw via 1.Qh5+ Kg8 2.Qd5+ Kh8 3.Qh5+
	pos := loadPos(t, "5b1k/6p1/8/4Q3/qq6/r7/5PPP/7K w - - 0 1")
	eng := NewEngine(16, 1)
	res := eng.Search(pos, Limits{MaxDepth: 8})
	if res.BestMove.UCI() != "e5h5" {
		t.Fatalf("expected e5h5 perpetual check, got %s (score=%d)", res.BestMove.UCI(), res.Score)
	}
	if res.Score != ScoreDraw {
		t.Fatalf("expected ScoreDraw (0) for perpetual check, got %d", res.Score)
	}
}

func TestSearchLazySMPAndMaxNodesOne(t *testing.T) {
	pos := loadPos(t, "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1")
	eng := NewEngine(32, 4)

	var infoCount int
	eng.SetInfoCallback(func(info SearchInfo) {
		infoCount++
	})

	res := eng.Search(pos, Limits{MaxDepth: 8})
	if !isLegalMove(pos, res.BestMove) {
		t.Fatalf("Lazy SMP returned illegal move: %v", res.BestMove)
	}
	if res.Depth != 8 {
		t.Fatalf("expected completed depth 8, got %d", res.Depth)
	}
	if infoCount == 0 {
		t.Fatal("expected info callback to be invoked")
	}

	// MaxNodes: 1 must still complete depth 1 and return a 100% legal BestMove
	eng.Clear()
	resMin := eng.Search(pos, Limits{MaxNodes: 1})
	if !isLegalMove(pos, resMin.BestMove) {
		t.Fatalf("MaxNodes:1 returned illegal move: %v", resMin.BestMove)
	}
	if resMin.Depth < 1 {
		t.Fatalf("expected at least depth 1 completed on MaxNodes:1, got %d", resMin.Depth)
	}
}

func newTestNNUENetwork(seed int64) *nnue.Network {
	rng := rand.New(rand.NewSource(seed))
	net := &nnue.Network{}
	for f := 0; f < nnue.InputSize; f++ {
		for h := 0; h < nnue.HiddenSize; h++ {
			net.L1Weights[f][h] = int16(rng.Intn(255) - 127)
		}
	}
	for h := 0; h < nnue.HiddenSize; h++ {
		net.L1Biases[h] = int16(rng.Intn(129) - 64)
	}
	for i := 0; i < 2*nnue.HiddenSize; i++ {
		net.L2Weights[i] = int16(rng.Intn(129) - 64)
	}
	net.L2Bias = int32(rng.Intn(201) - 100)
	return net
}

func BenchmarkSearchDepth8HCE(b *testing.B) {
	var pos board.Position
	if err := pos.LoadFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"); err != nil {
		b.Fatal(err)
	}
	eng := NewEngine(32, 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		eng.Clear()
		b.StartTimer()
		res := eng.Search(&pos, Limits{MaxDepth: 8})
		if res.BestMove == board.NoMove {
			b.Fatal("unexpected NoMove")
		}
	}
}

func BenchmarkSearchDepth8NNUE(b *testing.B) {
	var pos board.Position
	if err := pos.LoadFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"); err != nil {
		b.Fatal(err)
	}
	net := newTestNNUENetwork(20261222)
	pos.AttachNNUE(net, true)

	eng := NewEngine(32, 1)
	eng.Net = net
	eng.SetUseNNUE(true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		eng.Clear()
		b.StartTimer()
		res := eng.Search(&pos, Limits{MaxDepth: 8})
		if res.BestMove == board.NoMove {
			b.Fatal("unexpected NoMove")
		}
	}
}

func TestLazySMPThroughputScaling(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping Lazy SMP scaling test in -short mode")
	}

	const fen = "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"
	pos := loadPos(t, fen)
	net := newTestNNUENetwork(20261222)
	pos.AttachNNUE(net, true)

	// Measure 1-thread baseline
	eng1 := NewEngine(64, 1)
	eng1.Net = net
	eng1.SetUseNNUE(true)
	t1Start := time.Now()
	res1 := eng1.Search(pos, Limits{MaxDepth: 10})
	t1Elapsed := time.Since(t1Start)
	if !isLegalMove(pos, res1.BestMove) {
		t.Fatalf("1-thread search returned illegal move: %v", res1.BestMove)
	}
	nps1 := float64(res1.Nodes) / t1Elapsed.Seconds()

	// Measure 4-thread Lazy SMP aggregate throughput
	eng4 := NewEngine(64, 4)
	eng4.Net = net
	eng4.SetUseNNUE(true)
	t4Start := time.Now()
	res4 := eng4.Search(pos, Limits{MaxDepth: 10})
	t4Elapsed := time.Since(t4Start)
	if !isLegalMove(pos, res4.BestMove) {
		t.Fatalf("4-thread search returned illegal move: %v", res4.BestMove)
	}
	nps4 := float64(res4.Nodes) / t4Elapsed.Seconds()

	ratio := nps4 / nps1
	t.Logf("Lazy SMP depth-10 (NNUE): 1T=%d nodes in %v (%.0f NPS), 4T=%d nodes in %v (%.0f NPS), scaling=%.2fx (CPUs=%d)",
		res1.Nodes, t1Elapsed.Round(time.Millisecond), nps1,
		res4.Nodes, t4Elapsed.Round(time.Millisecond), nps4,
		ratio, runtime.NumCPU(),
	)

	if !raceDetectorEnabled && runtime.NumCPU() >= 4 && ratio < 2.2 {
		t.Fatalf("Lazy SMP 4-thread scaling too low: got %.2fx (want >= 2.20x); 1T=%.0f NPS, 4T=%.0f NPS",
			ratio, nps1, nps4)
	}
}
