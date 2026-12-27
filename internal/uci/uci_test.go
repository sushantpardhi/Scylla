package uci

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/eval"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/nnue"
	"github.com/sushantpardhi/scylla/internal/search"
)

func TestUCIHandshakeAndMultiMoveSession(t *testing.T) {
	input := strings.Join([]string{
		"uci",
		"isready",
		"setoption name Hash value 16",
		"setoption name Threads value 2",
		"setoption name UseNNUE value false",
		"setoption name OwnBook value false",
		"ucinewgame",
		"position startpos moves e2e4 e7e5",
		"eval",
		"perft 1",
		"go movetime 100",
		"stop",
		"quit",
		"",
	}, "\n")

	var out bytes.Buffer
	eng := NewUCIEngine()
	eng.Loop(strings.NewReader(input), &out)

	output := out.String()
	wantLines := []string{
		"id name Scylla 1.0",
		"id author Scylla Team",
		"option name Hash type spin default 64 min 1 max 16384",
		"option name Threads type spin default 1 min 1 max 256",
		"option name UseNNUE type check default true",
		"option name EvalFile type string default embedded",
		"uciok",
		"readyok",
	}
	for _, want := range wantLines {
		if !strings.Contains(output, want+"\n") {
			t.Fatalf("missing expected line %q in output:\n%s", want, output)
		}
	}

	if !strings.Contains(output, "Nodes searched: 29 ") {
		t.Fatalf("expected perft 1 after 1.e4 e5 to have 29 nodes, got:\n%s", output)
	}
	if !strings.Contains(output, "eval ") {
		t.Fatalf("missing eval line in output:\n%s", output)
	}
	if !strings.Contains(output, "info depth ") {
		t.Fatalf("missing info line in output:\n%s", output)
	}

	var bestMoveStr string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "bestmove ") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				bestMoveStr = fields[1]
			}
		}
	}
	if bestMoveStr == "" || bestMoveStr == "0000" {
		t.Fatalf("expected legal bestmove, got %q in output:\n%s", bestMoveStr, output)
	}

	pos := board.NewPosition()
	for _, uciMove := range []string{"e2e4", "e7e5"} {
		m, ok := movegen.ParseUCIMove(pos, uciMove)
		if !ok || !pos.MakeMove(m) {
			t.Fatalf("setup move %s failed", uciMove)
		}
	}
	if _, ok := movegen.ParseUCIMove(pos, bestMoveStr); !ok {
		t.Fatalf("engine returned illegal bestmove %q after 1.e4 e5", bestMoveStr)
	}
}

func TestUCIGoInfiniteInterruptedByStopAndResponsiveIsReady(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	eng := NewUCIEngine()
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.Loop(inR, outW)
		_ = outW.Close()
	}()

	lines := make(chan string, 128)
	go func() {
		scanner := bufio.NewScanner(outR)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()

	send := func(cmd string) {
		t.Helper()
		if _, err := io.WriteString(inW, cmd+"\n"); err != nil {
			t.Fatalf("write %q failed: %v", cmd, err)
		}
	}

	waitFor := func(prefix string, timeout time.Duration) string {
		t.Helper()
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("output closed while waiting for %q", prefix)
				}
				if strings.HasPrefix(line, prefix) {
					return line
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for %q", prefix)
			}
		}
	}

	send("setoption name OwnBook value false")
	send("position startpos")
	send("go infinite")
	waitFor("info depth 1", 5*time.Second)

	// Verify isready responds while searching
	send("isready")
	waitFor("readyok", 2*time.Second)

	// Interrupt infinite search with stop
	send("stop")
	bmLine := waitFor("bestmove ", 5*time.Second)
	fields := strings.Fields(bmLine)
	if len(fields) < 2 || fields[1] == "0000" {
		t.Fatalf("expected valid bestmove on stop, got %q", bmLine)
	}

	pos := board.NewPosition()
	if _, ok := movegen.ParseUCIMove(pos, fields[1]); !ok {
		t.Fatalf("illegal bestmove %q from startpos", fields[1])
	}

	send("quit")
	_ = inW.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine Loop did not exit after quit")
	}
}

func TestUCIPositionFENAndBench(t *testing.T) {
	input := strings.Join([]string{
		"setoption name OwnBook value false",
		"position fen r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1 moves e1g1",
		"perft 1",
		"go depth 3",
		"stop",
		"bench 3",
		"quit",
		"",
	}, "\n")

	var out bytes.Buffer
	eng := NewUCIEngine()
	eng.Loop(strings.NewReader(input), &out)

	output := out.String()
	if !strings.Contains(output, "bestmove ") {
		t.Fatalf("expected bestmove in output:\n%s", output)
	}
	if !strings.Contains(output, "Nodes: ") || !strings.Contains(output, "NPS: ") {
		t.Fatalf("expected bench summary in output:\n%s", output)
	}
}

func makeRandomNNUEFile(t *testing.T, seed int64) (*nnue.Network, string) {
	t.Helper()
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

	path := filepath.Join(t.TempDir(), "test.nnue")
	if err := net.SaveFile(path); err != nil {
		t.Fatalf("SaveFile failed: %v", err)
	}
	return net, path
}

func extractEvalLines(output string) []string {
	var evals []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "eval ") {
			evals = append(evals, line)
		}
	}
	return evals
}

func TestUCIRuntimeNNUESwitching(t *testing.T) {
	net, nnuePath := makeRandomNNUEFile(t, 20261222)

	// Reference scores for position 1 and position 2.
	pos1 := board.NewPosition()
	for _, mv := range []string{"e2e4", "e7e5", "g1f3"} {
		m, ok := movegen.ParseUCIMove(pos1, mv)
		if !ok || !pos1.MakeMove(m) {
			t.Fatalf("setup move %s failed", mv)
		}
	}
	hce1 := eval.EvaluateHCE(pos1)
	pos1.AttachNNUE(net, true)
	nnue1 := eval.Evaluate(pos1)
	if hce1 == nnue1 {
		t.Fatalf("expected random NNUE eval (%d) to differ from HCE eval (%d)", nnue1, hce1)
	}

	pos2 := board.NewPosition()
	for _, mv := range []string{"e2e4", "e7e5", "g1f3", "b8c6", "f1b5"} {
		m, ok := movegen.ParseUCIMove(pos2, mv)
		if !ok || !pos2.MakeMove(m) {
			t.Fatalf("setup move %s failed", mv)
		}
	}
	hce2 := eval.EvaluateHCE(pos2)
	pos2.AttachNNUE(net, true)
	nnue2 := eval.Evaluate(pos2)

	badPath := filepath.Join(t.TempDir(), "missing.nnue")
	input := strings.Join([]string{
		"position startpos moves e2e4 e7e5 g1f3",
		"setoption name UseNNUE value false",
		"eval",
		"setoption name EvalFile value " + nnuePath,
		"eval",
		"setoption name UseNNUE value false",
		"eval",
		"setoption name UseNNUE value true",
		"eval",
		"position startpos moves e2e4 e7e5 g1f3 b8c6 f1b5",
		"eval",
		"go depth 3",
		"stop",
		"setoption name UseNNUE value false",
		"eval",
		"setoption name EvalFile value " + badPath,
		"eval",
		"quit",
		"",
	}, "\n")

	var out bytes.Buffer
	eng := NewUCIEngine()
	eng.Loop(strings.NewReader(input), &out)
	output := out.String()

	gotEvals := extractEvalLines(output)
	wantEvals := []string{
		fmt.Sprintf("eval %d cp", hce1),
		fmt.Sprintf("eval %d cp", nnue1),
		fmt.Sprintf("eval %d cp", hce1),
		fmt.Sprintf("eval %d cp", nnue1),
		fmt.Sprintf("eval %d cp", nnue2),
		fmt.Sprintf("eval %d cp", hce2),
		fmt.Sprintf("eval %d cp", hce2),
	}
	if len(gotEvals) != len(wantEvals) {
		t.Fatalf("got %d eval lines %v, want %d lines %v\nfull output:\n%s", len(gotEvals), gotEvals, len(wantEvals), wantEvals, output)
	}
	for i := range wantEvals {
		if gotEvals[i] != wantEvals[i] {
			t.Fatalf("eval line %d: got %q, want %q\nfull output:\n%s", i, gotEvals[i], wantEvals[i], output)
		}
	}

	if !strings.Contains(output, "failed to load EvalFile") {
		t.Fatalf("expected error info string for missing EvalFile, got:\n%s", output)
	}

	// Verify NNUE search produced a legal bestmove.
	var bestMoveStr string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "bestmove ") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				bestMoveStr = fields[1]
			}
		}
	}
	if _, ok := movegen.ParseUCIMove(pos2, bestMoveStr); !ok {
		t.Fatalf("expected legal bestmove under NNUE, got %q\noutput:\n%s", bestMoveStr, output)
	}
}

func TestUCIOpeningBookOptionsAndInstantProbe(t *testing.T) {
	bookPath := filepath.Join("..", "..", "books", "gm2001.bin")
	badPath := filepath.Join(t.TempDir(), "missing.bin")

	// 1. Default auto-load check when running from repo root.
	origDir := filepath.Join("..", "..")
	if info, err := os.Stat(filepath.Join(origDir, "books", "komodo.bin")); err == nil && !info.IsDir() {
		cwd, _ := os.Getwd()
		if err := os.Chdir(origDir); err == nil {
			autoEng := NewUCIEngine()
			_ = os.Chdir(cwd)
			if autoEng.OwnBook || autoEng.Book == nil || autoEng.BookBestMove {
				t.Fatalf("expected NewUCIEngine to auto-load default book with OwnBook=false, BookBestMove=false; got OwnBook=%v Book=%v BookBestMove=%v BookFile=%q",
					autoEng.OwnBook, autoEng.Book != nil, autoEng.BookBestMove, autoEng.BookFile)
			}
		}
	}

	// 2. Book enabled with BookBestMove=true returns book move immediately without search output.
	input := strings.Join([]string{
		"uci",
		"setoption name BookFile value " + badPath,
		"setoption name BookFile value " + bookPath,
		"setoption name OwnBook value true",
		"setoption name BookBestMove value true",
		"position startpos",
		"go movetime 100",
		"quit",
		"",
	}, "\n")

	var out bytes.Buffer
	eng := NewUCIEngine()
	eng.Loop(strings.NewReader(input), &out)
	output := out.String()

	for _, want := range []string{
		"option name OwnBook type check default false",
		"option name BookFile type string default <empty>",
		"option name BookBestMove type check default false",
		"info string failed to load BookFile",
		"info string loaded BookFile " + bookPath,
		"info string book move e2e4 (weight=10439)",
		"bestmove e2e4",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing expected line %q in output:\n%s", want, output)
		}
	}
	if strings.Contains(output, "info depth ") {
		t.Fatalf("expected instant book move without invoking search, got:\n%s", output)
	}

	// 2. OwnBook=false or out-of-book position invokes search normally.
	input2 := strings.Join([]string{
		"setoption name BookFile value " + bookPath,
		"setoption name OwnBook value false",
		"position startpos",
		"go depth 2",
		"stop",
		"setoption name OwnBook value true",
		"position fen 8/8/8/8/8/4k3/4P3/4K3 w - - 0 1",
		"go depth 2",
		"stop",
		"setoption name BookFile value <empty>",
		"quit",
		"",
	}, "\n")

	var out2 bytes.Buffer
	eng2 := NewUCIEngine()
	eng2.Loop(strings.NewReader(input2), &out2)
	output2 := out2.String()

	if strings.Contains(output2, "info string book move ") {
		t.Fatalf("did not expect book move when disabled or out of book:\n%s", output2)
	}
	if strings.Count(output2, "bestmove ") != 2 {
		t.Fatalf("expected 2 bestmoves from search, got output:\n%s", output2)
	}
	if !strings.Contains(output2, "info string book unloaded") {
		t.Fatalf("expected book unloaded message, got:\n%s", output2)
	}
}

func TestFormatSearchInfoNormalization(t *testing.T) {
	cases := []struct {
		score   int
		useNNUE bool
		want    int
	}{
		{0, true, 0},
		{42, true, 21},
		{225, true, 113},
		{-225, true, -113},
		{2045, true, 1023},
		{-2045, true, -1023},
		{225, false, 225},
		{-2045, false, -2045},
	}
	for _, tc := range cases {
		if got := normalizeScoreCP(tc.score, tc.useNNUE); got != tc.want {
			t.Fatalf("normalizeScoreCP(%d, %v) = %d, want %d", tc.score, tc.useNNUE, got, tc.want)
		}
	}

	info := search.SearchInfo{Depth: 12, SelDepth: 18, MultiPV: 1, ScoreCP: 2045, Nodes: 1000, NPS: 500000, TimeMs: 2}
	if got := formatSearchInfo(info, true, false, false); !strings.Contains(got, " score cp 1023 ") {
		t.Fatalf("expected normalized score cp 1023 under NNUE, got %q", got)
	}
	if got := formatSearchInfo(info, false, false, false); !strings.Contains(got, " score cp 2045 ") {
		t.Fatalf("expected raw score cp 2045 under HCE, got %q", got)
	}
	if got := formatSearchInfo(info, true, true, true); !strings.Contains(got, " multipv 1 ") || !strings.Contains(got, " wdl 1000 0 0 ") {
		t.Fatalf("expected multipv 1 and wdl 1000 0 0, got %q", got)
	}

	mateInfo := search.SearchInfo{Depth: 12, SelDepth: 18, IsMate: true, MateIn: -5, Nodes: 1000, NPS: 500000, TimeMs: 2}
	if got := formatSearchInfo(mateInfo, true, false, true); !strings.Contains(got, " score mate -5 ") || !strings.Contains(got, " wdl 0 0 1000 ") {
		t.Fatalf("expected mate score untouched and wdl 0 0 1000 under NNUE, got %q", got)
	}

	w, d, l := computeWDL(search.SearchInfo{ScoreCP: 200}, true)
	if w+d+l != 1000 || w != 500 {
		t.Fatalf("expected normalized +100 cp to give w=500 and sum=1000, got %d %d %d", w, d, l)
	}
}

func TestUCIMultiPVShowWDLAndEloInfo(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	eng := NewUCIEngine()
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.Loop(inR, outW)
		_ = outW.Close()
	}()

	var muOutput strings.Builder
	lines := make(chan string, 128)
	go func() {
		scanner := bufio.NewScanner(outR)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()

	for _, cmd := range []string{
		"uci",
		"setoption name OwnBook value false",
		"setoption name MultiPV value 3",
		"setoption name UCI_ShowWDL value true",
		"position startpos",
		"go depth 3",
	} {
		if _, err := io.WriteString(inW, cmd+"\n"); err != nil {
			t.Fatalf("write %q failed: %v", cmd, err)
		}
	}

	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("output closed before bestmove\n%s", muOutput.String())
			}
			muOutput.WriteString(line)
			muOutput.WriteByte('\n')
			if strings.HasPrefix(line, "bestmove ") {
				goto finished
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for bestmove\n%s", muOutput.String())
		}
	}

finished:
	_, _ = io.WriteString(inW, "quit\n")
	_ = inW.Close()
	<-done

	output := muOutput.String()
	for _, want := range []string{
		"option name MultiPV type spin default 1 min 1 max 256",
		"option name UCI_ShowWDL type check default false",
		fmt.Sprintf("info string Elo %d (", TestedElo),
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing expected line %q in output:\n%s", want, output)
		}
	}

	depth3Moves := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "info depth 3 ") {
			if !strings.Contains(line, " multipv ") || !strings.Contains(line, " wdl ") {
				t.Fatalf("expected multipv and wdl in info line, got %q", line)
			}
			fields := strings.Fields(line)
			for i := 0; i < len(fields)-1; i++ {
				if fields[i] == "pv" {
					depth3Moves[fields[i+1]] = true
					break
				}
			}
		}
	}
	if len(depth3Moves) != 3 {
		t.Fatalf("expected 3 distinct root moves at depth 3 with MultiPV=3, got %v\noutput:\n%s", depth3Moves, output)
	}
}

func TestUCIImmediateStopStress(t *testing.T) {
	var cmds []string
	cmds = append(cmds, "setoption name OwnBook value false", "position startpos")
	for i := 0; i < 50; i++ {
		cmds = append(cmds, "go infinite", "stop")
	}
	cmds = append(cmds, "quit", "")

	var out bytes.Buffer
	eng := NewUCIEngine()
	eng.Loop(strings.NewReader(strings.Join(cmds, "\n")), &out)

	got := strings.Count(out.String(), "bestmove ")
	if got != 50 {
		t.Fatalf("expected 50 bestmove responses, got %d", got)
	}
}
