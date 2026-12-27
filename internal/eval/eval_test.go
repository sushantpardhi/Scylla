package eval

import (
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/nnue"
)

func mirrorFEN(fen string) string {
	fields := strings.Fields(fen)
	ranks := strings.Split(fields[0], "/")
	mirroredRanks := make([]string, 8)
	for i := 0; i < 8; i++ {
		var sb strings.Builder
		for _, ch := range ranks[7-i] {
			switch {
			case ch >= 'A' && ch <= 'Z':
				sb.WriteByte(byte(ch + ('a' - 'A')))
			case ch >= 'a' && ch <= 'z':
				sb.WriteByte(byte(ch - ('a' - 'A')))
			default:
				sb.WriteRune(ch)
			}
		}
		mirroredRanks[i] = sb.String()
	}
	fields[0] = strings.Join(mirroredRanks, "/")

	if fields[1] == "w" {
		fields[1] = "b"
	} else {
		fields[1] = "w"
	}

	if fields[2] != "-" {
		hasK := strings.ContainsRune(fields[2], 'k')
		hasQ := strings.ContainsRune(fields[2], 'q')
		hask := strings.ContainsRune(fields[2], 'K')
		hasq := strings.ContainsRune(fields[2], 'Q')
		var c strings.Builder
		if hasK {
			c.WriteByte('K')
		}
		if hasQ {
			c.WriteByte('Q')
		}
		if hask {
			c.WriteByte('k')
		}
		if hasq {
			c.WriteByte('q')
		}
		if c.Len() == 0 {
			fields[2] = "-"
		} else {
			fields[2] = c.String()
		}
	}

	if fields[3] != "-" && len(fields[3]) == 2 {
		r := fields[3][1]
		switch r {
		case '3':
			fields[3] = string([]byte{fields[3][0], '6'})
		case '6':
			fields[3] = string([]byte{fields[3][0], '3'})
		}
	}

	return strings.Join(fields, " ")
}

func TestStartposEval(t *testing.T) {
	pos := board.NewPosition()
	if err := pos.LoadFEN(board.StartFEN); err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}
	if got := EvaluateHCE(pos); got != 15 {
		t.Fatalf("EvaluateHCE(startpos) = %d, want 15", got)
	}
	if got := Evaluate(pos); got != 15 {
		t.Fatalf("Evaluate(startpos) = %d, want 15", got)
	}

	// Fallback when UseNNUE is true but Net is nil.
	pos.UseNNUE = true
	pos.Net = nil
	if got := Evaluate(pos); got != 15 {
		t.Fatalf("Evaluate(UseNNUE=true, Net=nil) = %d, want 15", got)
	}
}

func TestColorFlipSymmetry(t *testing.T) {
	fens := []string{
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
		"rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8",
		"r4rk1/1pp1qppp/p1np1n2/2b1p1B1/2B1P1b1/P1NP1N2/1PP1QPPP/R4RK1 w - - 0 10",
		"r1bqkbnr/pppp1ppp/2n5/4p3/4P3/5N2/PPPP1PPP/RNBQKB1R w KQkq - 2 3",
		"r2q1rk1/ppp2ppp/2np1n2/2b1p1B1/4P1b1/2NP1N2/PPP1BPPP/R2Q1RK1 b - - 4 8",
		"3r2k1/p4ppp/1p6/2p1P3/2P5/1P4P1/P4P1P/3R2K1 w - - 0 25",
		"6k1/5ppp/4p3/3pP3/3P4/4P3/5PPP/6K1 w - - 0 30",
		"r1bq1rk1/pp2ppbp/2np1np1/8/3NP3/2N1BP2/PPPQ2PP/R3KB1R w KQ - 1 9",
		"2rr2k1/1b3ppp/p2bp3/1p1n4/3P4/1BN1P3/PP3PPP/2RR2K1 b - - 0 18",
		"4k3/8/8/3P4/8/8/4P3/4K3 w - - 0 40",
		"rnbqk2r/pppp1ppp/5n2/2b1p3/2B1P3/2N2N2/PPPP1PPP/R1BQK2R b KQkq - 5 4",
		"2k4r/ppp2ppp/2n5/3p4/3P2b1/2N2N2/PPP2PPP/R2Q1RK1 w - - 0 12",
		"r3kb1r/1bqn1ppp/p2ppn2/1p6/3NP3/1BN1B3/PPP2PPP/R2Q1RK1 w kq - 2 11",
		"8/5pk1/6p1/3P3p/8/5P2/6PP/6K1 b - - 0 45",
		"r4rk1/pp1n1ppp/2pbpn2/3p4/2PP4/2N1PN2/PP2BPPP/R1BQ1RK1 w - - 0 10",
		"1r3rk1/2q2ppp/p2p4/1p1Pp3/4P3/P1P2P2/1P2Q1PP/2R2RK1 b - - 0 20",
		"r1b1k2r/ppppqppp/2n2n2/2b1p3/2B1P3/2NP1N2/PPP2PPP/R1BQK2R w KQkq - 0 6",
		"5rk1/p4ppp/1p2p3/3pP3/1b1P4/4BN2/PP3PPP/3R2K1 w - - 0 22",
	}

	pos := board.NewPosition()
	mirrored := board.NewPosition()

	for i, fen := range fens {
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatalf("FEN %d LoadFEN failed: %v", i, err)
		}
		mFEN := mirrorFEN(fen)
		if err := mirrored.LoadFEN(mFEN); err != nil {
			t.Fatalf("FEN %d mirrored LoadFEN(%q) failed: %v", i, mFEN, err)
		}

		e1 := EvaluateHCE(pos)
		e2 := EvaluateHCE(mirrored)
		if e1 != e2 {
			t.Errorf("symmetry mismatch for FEN %d:\n  orig:     %s -> %d\n  mirrored: %s -> %d", i, fen, e1, mFEN, e2)
		}
	}
}

func TestPhaseClampingAndEndgameTempo(t *testing.T) {
	pos := board.NewPosition()
	// Pure K+P symmetric endgame: phase == 0 -> (15*0 + 5*24) / 24 = 5.
	if err := pos.LoadFEN("4k3/4p3/8/8/8/8/4P3/4K3 w - - 0 1"); err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}
	if got := EvaluateHCE(pos); got != 5 {
		t.Fatalf("endgame symmetric eval = %d, want 5", got)
	}
}

func BenchmarkEvalHCE(b *testing.B) {
	pos := board.NewPosition()
	if err := pos.LoadFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"); err != nil {
		b.Fatalf("LoadFEN failed: %v", err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	var sum int
	for i := 0; i < b.N; i++ {
		sum += EvaluateHCE(pos)
	}
	if sum == 123456789 {
		b.Log(sum)
	}
}

func newTestRandomNNUE(seed int64) *nnue.Network {
	rng := rand.New(rand.NewSource(seed))
	net := &nnue.Network{}
	for f := 0; f < nnue.InputSize; f++ {
		for h := 0; h < nnue.HiddenSize; h++ {
			net.L1Weights[f][h] = int16(rng.Intn(1011) - 505)
		}
	}
	for h := 0; h < nnue.HiddenSize; h++ {
		net.L1Biases[h] = int16(rng.Intn(1011) - 505)
	}
	for i := 0; i < 2*nnue.HiddenSize; i++ {
		net.L2Weights[i] = int16(rng.Intn(255) - 127)
	}
	net.L2Bias = int32(rng.Intn(32641) - 16320)
	return net
}

type parityStats struct {
	nodes        uint64
	quiet        uint64
	doublePawn   uint64
	capture      uint64
	enPassant    uint64
	kingCastle   uint64
	queenCastle  uint64
	quietPromo   uint64
	capturePromo uint64
	nullMoves    uint64
}

func assertAccParity(pos *board.Position, net *nnue.Network, fresh *nnue.Accumulator, ctx string) error {
	acc := pos.EnsureAcc()
	if !acc.Computed {
		return fmt.Errorf("%s: accumulator not marked Computed at FEN %q", ctx, pos.FEN())
	}
	fresh.Refresh(net, pos.RawPieceBitboards())
	if acc.Vals != fresh.Vals {
		return fmt.Errorf("%s: incremental accumulator mismatch vs Refresh at FEN %q", ctx, pos.FEN())
	}
	incEval := Evaluate(pos)
	refEval := net.Evaluate(fresh, uint8(pos.SideToMove))
	if incEval != refEval {
		return fmt.Errorf("%s: incremental Evaluate=%d != full-refresh Evaluate=%d at FEN %q", ctx, incEval, refEval, pos.FEN())
	}
	return nil
}

func recordMoveType(flags uint8, stats *parityStats) {
	switch flags {
	case board.FlagQuiet:
		stats.quiet++
	case board.FlagDoublePawn:
		stats.doublePawn++
	case board.FlagCapture:
		stats.capture++
	case board.FlagEnPassant:
		stats.enPassant++
	case board.FlagKingCastle:
		stats.kingCastle++
	case board.FlagQueenCastle:
		stats.queenCastle++
	case board.FlagPromoKnight, board.FlagPromoBishop, board.FlagPromoRook, board.FlagPromoQueen:
		stats.quietPromo++
	case board.FlagPromoCaptureKnight, board.FlagPromoCaptureBishop, board.FlagPromoCaptureRook, board.FlagPromoCaptureQueen:
		stats.capturePromo++
	}
}

func walkNNUEParity(pos *board.Position, net *nnue.Network, fresh *nnue.Accumulator, depth int, stats *parityStats, failed *atomic.Bool) error {
	if failed.Load() {
		return nil
	}
	stats.nodes++
	if err := assertAccParity(pos, net, fresh, "node"); err != nil {
		return err
	}

	if depth == 0 {
		return nil
	}

	// Verify MakeNullMove / UnmakeNullMove accumulator parity on non-check nodes.
	if !pos.InCheck() && depth >= 2 {
		prevVals := pos.EnsureAcc().Vals
		pos.MakeNullMove()
		stats.nullMoves++
		if err := assertAccParity(pos, net, fresh, "after MakeNullMove"); err != nil {
			pos.UnmakeNullMove()
			return err
		}
		pos.UnmakeNullMove()
		if pos.EnsureAcc().Vals != prevVals {
			return fmt.Errorf("after UnmakeNullMove: accumulator changed at FEN %q", pos.FEN())
		}
	}

	var ml board.MoveList
	movegen.GenerateAll(pos, &ml)
	for i := 0; i < ml.Count; i++ {
		m := ml.Moves[i]
		prevVals := pos.EnsureAcc().Vals
		if !pos.MakeMove(m) {
			if pos.EnsureAcc().Vals != prevVals {
				return fmt.Errorf("illegal MakeMove(%s) corrupted accumulator at FEN %q", m.UCI(), pos.FEN())
			}
			continue
		}

		recordMoveType(m.Flags(), stats)
		if err := walkNNUEParity(pos, net, fresh, depth-1, stats, failed); err != nil {
			pos.UnmakeMove(m)
			return err
		}
		pos.UnmakeMove(m)
		if pos.EnsureAcc().Vals != prevVals {
			return fmt.Errorf("after UnmakeMove(%s): accumulator not restored at FEN %q", m.UCI(), pos.FEN())
		}
	}
	return nil
}

func TestNNUEIncrementalVsRefreshParity(t *testing.T) {
	net := newTestRandomNNUE(20261222)
	perftPositions := []struct {
		name string
		fen  string
	}{
		{"Pos1_Startpos", "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"},
		{"Pos2_Kiwipete", "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"},
		{"Pos3_EP_Pins", "8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1"},
		{"Pos4_Promotions", "r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1"},
		{"Pos5_CPW", "rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8"},
		{"Pos6_CPW", "r4rk1/1pp1qppp/p1np1n2/2b1p1B1/2B1P1b1/P1NP1N2/1PP1QPPP/R4RK1 w - - 0 10"},
	}

	type parityJob struct {
		posName string
		fen     string
		move    board.Move
	}

	var jobs []parityJob
	var totalStats parityStats
	var rootFresh nnue.Accumulator

	for _, tc := range perftPositions {
		pos := board.NewPosition()
		pos.AttachNNUE(net, true)
		if err := pos.LoadFEN(tc.fen); err != nil {
			t.Fatalf("%s: LoadFEN(%q) failed: %v", tc.name, tc.fen, err)
		}
		totalStats.nodes++
		if err := assertAccParity(pos, net, &rootFresh, tc.name+" root"); err != nil {
			t.Fatal(err)
		}
		if !pos.InCheck() {
			prevVals := pos.EnsureAcc().Vals
			pos.MakeNullMove()
			totalStats.nullMoves++
			if err := assertAccParity(pos, net, &rootFresh, tc.name+" root null"); err != nil {
				t.Fatal(err)
			}
			pos.UnmakeNullMove()
			if pos.EnsureAcc().Vals != prevVals {
				t.Fatalf("%s: root UnmakeNullMove changed accumulator", tc.name)
			}
		}

		var ml board.MoveList
		movegen.GenerateAll(pos, &ml)
		for i := 0; i < ml.Count; i++ {
			m := ml.Moves[i]
			prevVals := pos.EnsureAcc().Vals
			if !pos.MakeMove(m) {
				if pos.EnsureAcc().Vals != prevVals {
					t.Fatalf("%s: illegal root MakeMove(%s) corrupted accumulator", tc.name, m.UCI())
				}
				continue
			}
			pos.UnmakeMove(m)
			if pos.EnsureAcc().Vals != prevVals {
				t.Fatalf("%s: root UnmakeMove(%s) did not restore accumulator", tc.name, m.UCI())
			}
			jobs = append(jobs, parityJob{posName: tc.name, fen: tc.fen, move: m})
		}
	}

	workers := runtime.GOMAXPROCS(0)
	if workers > len(jobs) {
		workers = len(jobs)
	}
	if workers < 1 {
		workers = 1
	}

	jobCh := make(chan parityJob, len(jobs))
	for _, j := range jobs {
		jobCh <- j
	}
	close(jobCh)

	workerStats := make([]parityStats, workers)
	workerErrs := make([]error, workers)
	var failed atomic.Bool
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var pos board.Position
			var fresh nnue.Accumulator
			local := &workerStats[id]
			for job := range jobCh {
				if failed.Load() {
					return
				}
				pos.AttachNNUE(net, true)
				if err := pos.LoadFEN(job.fen); err != nil {
					workerErrs[id] = fmt.Errorf("%s: LoadFEN failed: %w", job.posName, err)
					failed.Store(true)
					return
				}
				prevVals := pos.EnsureAcc().Vals
				if !pos.MakeMove(job.move) {
					workerErrs[id] = fmt.Errorf("%s: expected legal root move %s", job.posName, job.move.UCI())
					failed.Store(true)
					return
				}
				recordMoveType(job.move.Flags(), local)
				if err := walkNNUEParity(&pos, net, &fresh, parityWalkDepth-1, local, &failed); err != nil {
					workerErrs[id] = fmt.Errorf("%s (%s): %w", job.posName, job.move.UCI(), err)
					failed.Store(true)
					return
				}
				pos.UnmakeMove(job.move)
				if pos.EnsureAcc().Vals != prevVals {
					workerErrs[id] = fmt.Errorf("%s: root UnmakeMove(%s) mismatch", job.posName, job.move.UCI())
					failed.Store(true)
					return
				}
			}
		}(w)
	}
	wg.Wait()

	for _, err := range workerErrs {
		if err != nil {
			t.Fatal(err)
		}
	}

	for _, ws := range workerStats {
		totalStats.nodes += ws.nodes
		totalStats.quiet += ws.quiet
		totalStats.doublePawn += ws.doublePawn
		totalStats.capture += ws.capture
		totalStats.enPassant += ws.enPassant
		totalStats.kingCastle += ws.kingCastle
		totalStats.queenCastle += ws.queenCastle
		totalStats.quietPromo += ws.quietPromo
		totalStats.capturePromo += ws.capturePromo
		totalStats.nullMoves += ws.nullMoves
	}

	if totalStats.quiet == 0 || totalStats.doublePawn == 0 || totalStats.capture == 0 ||
		totalStats.enPassant == 0 || totalStats.kingCastle == 0 || totalStats.queenCastle == 0 ||
		totalStats.quietPromo == 0 || totalStats.capturePromo == 0 || totalStats.nullMoves == 0 {
		t.Fatalf("not all move types were exercised in parity walk: %+v", totalStats)
	}
	t.Logf("NNUE depth-%d parity verified across %d nodes (%d root subtrees, %d workers): %+v", parityWalkDepth, totalStats.nodes, len(jobs), workers, totalStats)
}

func BenchmarkMakeMoveAndEvalNNUE(b *testing.B) {
	net := newTestRandomNNUE(12345)
	pos := board.NewPosition()
	pos.AttachNNUE(net, true)
	if err := pos.LoadFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"); err != nil {
		b.Fatalf("LoadFEN failed: %v", err)
	}
	m1 := board.NewMove(board.E1, board.G1, board.FlagKingCastle, board.WhiteKing, board.NoPiece)
	m2 := board.NewMove(board.E8, board.C8, board.FlagQueenCastle, board.BlackKing, board.NoPiece)

	var sink int
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !pos.MakeMove(m1) {
			b.Fatal("illegal castle m1")
		}
		sink += Evaluate(pos)
		if !pos.MakeMove(m2) {
			b.Fatal("illegal castle m2")
		}
		sink += Evaluate(pos)
		pos.UnmakeMove(m2)
		pos.UnmakeMove(m1)
	}
	if sink == 123456789 {
		b.Log(sink)
	}
}
