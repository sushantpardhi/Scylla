package uci

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/book"
	"github.com/sushantpardhi/scylla/internal/eval"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/nnue"
	"github.com/sushantpardhi/scylla/internal/perft"
	"github.com/sushantpardhi/scylla/internal/search"
	"github.com/sushantpardhi/scylla/nets"
)

var benchFENs = [8]string{
	// 1. Startpos
	board.StartFEN,
	// 2. Kiwipete
	"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
	// 3. Perft Pos 3 (EP pins)
	"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
	// 4. Middlegame Tactical (WAC Qg6)
	"2rr3k/pp3pp1/1nnqbN1p/3pN3/2pP4/2P3Q1/PPB4P/R4RK1 w - - 0 1",
	// 5. Closed Positional
	"r1bq1rk1/pp2bppp/2n1pn2/2pp4/3P4/2PBPN2/PP1N1PPP/R1BQ1RK1 w - - 2 8",
	// 6. Rook Endgame
	"8/5pk1/R5p1/3P3p/1p6/5P2/4r1PP/6K1 w - - 0 1",
	// 7. Pawn Endgame
	"8/p7/1p4p1/2k1p3/4P3/1P3KP1/P6P/8 w - - 0 1",
	// 8. Queen Sacrifice (Opera Game motif)
	"rn3rk1/pbppq1pp/1p2pb2/4N2Q/3PN3/3B4/PPP2PPP/R3K2R w KQ - 0 1",
}

type UCIEngine struct {
	Engine       *search.Engine
	Pos          *board.Position
	OwnBook      bool
	BookBestMove bool
	BookFile     string
	Book         *book.Book
	MultiPV        int
	ShowWDL        bool
	MoveOverheadMs int64

	mu         sync.Mutex
	outMu      sync.Mutex
	out        io.Writer
	searchDone chan struct{}
}

var defaultBookCandidates = []string{
	filepath.Join("books", "komodo.bin"),
	filepath.Join("books", "gm2001.bin"),
}

func findDefaultBook() string {
	var roots []string
	roots = append(roots, ".")
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		roots = append(roots, exeDir, filepath.Join(exeDir, ".."))
	}
	for _, root := range roots {
		for _, rel := range defaultBookCandidates {
			p := filepath.Join(root, rel)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
	}
	return ""
}

func NewUCIEngine() *UCIEngine {
	u := &UCIEngine{
		Engine:         search.NewEngine(search.DefaultHashMB, search.DefaultThreads),
		Pos:            board.NewPosition(),
		MultiPV:        1,
		MoveOverheadMs: 25,
	}
	if len(nets.ProdNNUE) > 0 {
		if net, err := nnue.LoadBytes(nets.ProdNNUE); err == nil {
			u.Engine.Net = net
			u.Engine.EvalPath = "embedded"
			u.Engine.UseNNUE = true
			u.Pos.AttachNNUE(net, true)
		}
	}
	if bookPath := findDefaultBook(); bookPath != "" {
		if b, err := book.LoadFile(bookPath); err == nil {
			u.Book = b
			u.BookFile = bookPath
			u.OwnBook = false
			u.BookBestMove = false
		}
	}
	return u
}

func (u *UCIEngine) writeLine(line string) {
	u.outMu.Lock()
	defer u.outMu.Unlock()
	if u.out != nil {
		_, _ = fmt.Fprintln(u.out, line)
	}
}

func (u *UCIEngine) stopSearch() {
	u.mu.Lock()
	done := u.searchDone
	u.mu.Unlock()
	if done == nil {
		return
	}

	u.Engine.Stop()
	<-done
	u.mu.Lock()
	if u.searchDone == done {
		u.searchDone = nil
	}
	u.mu.Unlock()
}

func clonePosition(src *board.Position) board.Position {
	var dst board.Position
	dst.Pieces = src.Pieces
	dst.Colors = src.Colors
	dst.AllPieces = src.AllPieces
	dst.Mailbox = src.Mailbox
	dst.SideToMove = src.SideToMove
	dst.FullMoveNumber = src.FullMoveNumber
	dst.HistPly = src.HistPly
	dst.Net = src.Net
	dst.UseNNUE = src.UseNNUE
	copy(dst.States[:src.HistPly+1], src.States[:src.HistPly+1])
	return dst
}

// Latest tested Ordo rating from logs/ordo_gen_0001.csv.
const (
	TestedElo     = 3465
	TestedEloNote = "CCRL Blitz 2+1 1CPU Ordo 3465.3 +/- 14.1 (1200 games)"
)

// nnueNormPawnValue maps raw NNUE centipawns to normalized UCI centipawns (100 cp ≈ 1 pawn).
// Matches Stockfish/Berserk-style display normalization without affecting internal search scores.
const nnueNormPawnValue = 200

func normalizeScoreCP(score int, useNNUE bool) int {
	if !useNNUE {
		return score
	}
	if score >= 0 {
		return (score*100 + nnueNormPawnValue/2) / nnueNormPawnValue
	}
	return (score*100 - nnueNormPawnValue/2) / nnueNormPawnValue
}

// computeWDL converts a search score into win/draw/loss per-mille values summing to 1000.
// Calibrated so normalized +100 cp corresponds to ~50% win probability.
func computeWDL(info search.SearchInfo, useNNUE bool) (win, draw, loss int) {
	if info.IsMate {
		if info.MateIn > 0 {
			return 1000, 0, 0
		}
		return 0, 0, 1000
	}
	cp := float64(normalizeScoreCP(info.ScoreCP, useNNUE))
	winP := 1.0 / (1.0 + math.Exp((100.0-cp)/60.0))
	lossP := 1.0 / (1.0 + math.Exp((100.0+cp)/60.0))
	win = int(math.Round(winP * 1000.0))
	loss = int(math.Round(lossP * 1000.0))
	if win+loss > 1000 {
		if win >= loss {
			win = 1000 - loss
		} else {
			loss = 1000 - win
		}
	}
	draw = 1000 - win - loss
	return win, draw, loss
}

func formatSearchInfo(info search.SearchInfo, useNNUE, showMultiPV, showWDL bool) string {
	var b strings.Builder
	b.Grow(160)
	b.WriteString("info depth ")
	b.WriteString(strconv.Itoa(info.Depth))
	b.WriteString(" seldepth ")
	b.WriteString(strconv.Itoa(info.SelDepth))
	if showMultiPV && info.MultiPV > 0 {
		b.WriteString(" multipv ")
		b.WriteString(strconv.Itoa(info.MultiPV))
	}
	b.WriteString(" score ")
	if info.IsMate {
		b.WriteString("mate ")
		b.WriteString(strconv.Itoa(info.MateIn))
	} else {
		b.WriteString("cp ")
		b.WriteString(strconv.Itoa(normalizeScoreCP(info.ScoreCP, useNNUE)))
	}
	if showWDL {
		w, d, l := computeWDL(info, useNNUE)
		b.WriteString(" wdl ")
		b.WriteString(strconv.Itoa(w))
		b.WriteByte(' ')
		b.WriteString(strconv.Itoa(d))
		b.WriteByte(' ')
		b.WriteString(strconv.Itoa(l))
	}
	b.WriteString(" nodes ")
	b.WriteString(strconv.FormatUint(info.Nodes, 10))
	b.WriteString(" nps ")
	b.WriteString(strconv.FormatUint(info.NPS, 10))
	b.WriteString(" hashfull ")
	b.WriteString(strconv.Itoa(info.Hashfull))
	b.WriteString(" time ")
	b.WriteString(strconv.FormatInt(info.TimeMs, 10))
	if len(info.PV) > 0 {
		b.WriteString(" pv")
		for _, m := range info.PV {
			b.WriteByte(' ')
			b.WriteString(m.UCI())
		}
	}
	return b.String()
}

func (u *UCIEngine) Loop(in io.Reader, out io.Writer) {
	u.outMu.Lock()
	u.out = out
	u.outMu.Unlock()

	u.Engine.SetInfoCallback(func(info search.SearchInfo) {
		u.writeLine(formatSearchInfo(info, u.Pos.UseNNUE && u.Pos.Net != nil, u.MultiPV > 1, u.ShowWDL))
	})

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		tokens := strings.Fields(line)
		if len(tokens) == 0 {
			continue
		}

		cmd := tokens[0]
		switch cmd {
		case "uci":
			u.handleUCI()
		case "isready":
			u.writeLine("readyok")
		case "ucinewgame":
			u.stopSearch()
			u.Engine.Clear()
			_ = u.Pos.LoadFEN(board.StartFEN)
			u.Pos.AttachNNUE(u.Engine.Net, u.Engine.UseNNUE)
		case "setoption":
			u.stopSearch()
			u.handleSetOption(tokens)
		case "position":
			u.stopSearch()
			u.handlePosition(tokens)
		case "go":
			u.handleGo(tokens)
		case "stop":
			u.stopSearch()
		case "quit":
			u.stopSearch()
			return
		case "perft":
			u.stopSearch()
			u.handlePerft(tokens)
		case "eval":
			u.stopSearch()
			score := eval.Evaluate(u.Pos)
			u.writeLine(fmt.Sprintf("eval %d cp", score))
		case "bench":
			u.stopSearch()
			depth := 11
			if len(tokens) >= 2 {
				if d, err := strconv.Atoi(tokens[1]); err == nil && d > 0 {
					depth = d
				}
			}
			u.Bench(out, depth)
		}
	}

	u.stopSearch()
}

func (u *UCIEngine) handleUCI() {
	u.outMu.Lock()
	defer u.outMu.Unlock()
	if u.out == nil {
		return
	}
	_, _ = fmt.Fprintln(u.out, "id name Scylla 1.0")
	_, _ = fmt.Fprintln(u.out, "id author Scylla Team")
	_, _ = fmt.Fprintln(u.out, "option name Hash type spin default 64 min 1 max 16384")
	_, _ = fmt.Fprintln(u.out, "option name Threads type spin default 1 min 1 max 256")
	_, _ = fmt.Fprintln(u.out, "option name Move Overhead type spin default 25 min 0 max 5000")
	_, _ = fmt.Fprintln(u.out, "option name MultiPV type spin default 1 min 1 max 256")
	_, _ = fmt.Fprintln(u.out, "option name UCI_ShowWDL type check default false")
	defaultUseNNUE := "false"
	defaultEvalFile := "<empty>"
	if len(nets.ProdNNUE) > 0 {
		defaultUseNNUE = "true"
		defaultEvalFile = "embedded"
	}
	_, _ = fmt.Fprintf(u.out, "option name UseNNUE type check default %s\n", defaultUseNNUE)
	_, _ = fmt.Fprintf(u.out, "option name EvalFile type string default %s\n", defaultEvalFile)
	defaultOwnBook := "false"
	if u.OwnBook {
		defaultOwnBook = "true"
	}
	defaultBookFile := "<empty>"
	if u.Book != nil && u.BookFile != "" {
		defaultBookFile = u.BookFile
	}
	_, _ = fmt.Fprintf(u.out, "option name OwnBook type check default %s\n", defaultOwnBook)
	_, _ = fmt.Fprintf(u.out, "option name BookFile type string default %s\n", defaultBookFile)
	_, _ = fmt.Fprintln(u.out, "option name BookBestMove type check default false")
	_, _ = fmt.Fprintf(u.out, "info string Elo %d (%s)\n", TestedElo, TestedEloNote)
	_, _ = fmt.Fprintln(u.out, "uciok")
}

func (u *UCIEngine) handlePosition(tokens []string) {
	if len(tokens) < 2 {
		return
	}

	idx := 1
	movesIdx := -1
	for i := idx; i < len(tokens); i++ {
		if tokens[i] == "moves" {
			movesIdx = i
			break
		}
	}

	switch tokens[idx] {
	case "startpos":
		if err := u.Pos.LoadFEN(board.StartFEN); err != nil {
			u.writeLine(fmt.Sprintf("info string failed to load startpos: %v", err))
			return
		}
	case "fen":
		fenEnd := len(tokens)
		if movesIdx != -1 {
			fenEnd = movesIdx
		}
		if idx+1 >= fenEnd {
			u.writeLine("info string missing FEN string")
			return
		}
		fen := strings.Join(tokens[idx+1:fenEnd], " ")
		if err := u.Pos.LoadFEN(fen); err != nil {
			u.writeLine(fmt.Sprintf("info string invalid FEN: %v", err))
			return
		}
	default:
		return
	}

	u.Pos.AttachNNUE(u.Engine.Net, u.Engine.UseNNUE)

	if movesIdx != -1 {
		for i := movesIdx + 1; i < len(tokens); i++ {
			mStr := tokens[i]
			m, ok := movegen.ParseUCIMove(u.Pos, mStr)
			if !ok {
				u.writeLine(fmt.Sprintf("info string invalid move: %s", mStr))
				return
			}
			if !u.Pos.MakeMove(m) {
				u.writeLine(fmt.Sprintf("info string illegal move: %s", mStr))
				return
			}
		}
	}
}

func (u *UCIEngine) handleGo(tokens []string) {
	u.stopSearch()

	var limits search.Limits
	limits.StartTime = time.Now()
	limits.MultiPV = u.MultiPV
	limits.MoveOverheadMs = u.MoveOverheadMs
	hasLimit := false

	for i := 1; i < len(tokens); i++ {
		switch tokens[i] {
		case "wtime":
			if i+1 < len(tokens) {
				i++
				if v, err := strconv.ParseInt(tokens[i], 10, 64); err == nil {
					limits.WhiteTimeMs = v
					limits.HasClock = true
					hasLimit = true
				}
			}
		case "btime":
			if i+1 < len(tokens) {
				i++
				if v, err := strconv.ParseInt(tokens[i], 10, 64); err == nil {
					limits.BlackTimeMs = v
					limits.HasClock = true
					hasLimit = true
				}
			}
		case "winc":
			if i+1 < len(tokens) {
				i++
				if v, err := strconv.ParseInt(tokens[i], 10, 64); err == nil {
					limits.WhiteIncMs = v
				}
			}
		case "binc":
			if i+1 < len(tokens) {
				i++
				if v, err := strconv.ParseInt(tokens[i], 10, 64); err == nil {
					limits.BlackIncMs = v
				}
			}
		case "movestogo":
			if i+1 < len(tokens) {
				i++
				if v, err := strconv.Atoi(tokens[i]); err == nil {
					limits.MovesToGo = v
				}
			}
		case "depth":
			if i+1 < len(tokens) {
				i++
				if v, err := strconv.Atoi(tokens[i]); err == nil && v > 0 {
					limits.MaxDepth = v
					hasLimit = true
				}
			}
		case "nodes":
			if i+1 < len(tokens) {
				i++
				if v, err := strconv.ParseUint(tokens[i], 10, 64); err == nil && v > 0 {
					limits.MaxNodes = v
					hasLimit = true
				}
			}
		case "movetime":
			if i+1 < len(tokens) {
				i++
				if v, err := strconv.ParseInt(tokens[i], 10, 64); err == nil && v >= 0 {
					limits.MoveTimeMs = v
					limits.HasMoveTime = true
					hasLimit = true
				}
			}
		case "infinite":
			limits.Infinite = true
			hasLimit = true
		}
	}

	if !hasLimit {
		limits.Infinite = true
	}

	if u.OwnBook && u.Book != nil {
		if mv, weight, ok := u.Book.ProbeWithWeight(u.Pos, u.BookBestMove); ok {
			uciMove := mv.UCI()
			u.writeLine(fmt.Sprintf("info string book move %s (weight=%d)", uciMove, weight))
			u.writeLine("bestmove " + uciMove)
			return
		}
	}

	searchPos := clonePosition(u.Pos)
	useNNUE := u.Pos.UseNNUE && u.Pos.Net != nil
	showMultiPV := u.MultiPV > 1
	showWDL := u.ShowWDL
	u.Engine.SetInfoCallback(func(info search.SearchInfo) {
		u.writeLine(formatSearchInfo(info, useNNUE, showMultiPV, showWDL))
	})
	u.Engine.StopFlag.Store(false)
	limits.PreClearedStop = true

	done := make(chan struct{})
	u.mu.Lock()
	u.searchDone = done
	u.mu.Unlock()

	go func() {
		defer close(done)
		res := u.Engine.Search(&searchPos, limits)
		if res.BestMove == board.NoMove {
			u.writeLine("bestmove 0000")
		} else {
			u.writeLine("bestmove " + res.BestMove.UCI())
		}
	}()
}

func (u *UCIEngine) handlePerft(tokens []string) {
	depth := 1
	if len(tokens) >= 2 {
		d, err := strconv.Atoi(tokens[1])
		if err != nil || d < 0 {
			u.writeLine("info string invalid perft depth")
			return
		}
		depth = d
	}

	start := time.Now()
	entries, count, total := perft.Divide(u.Pos, depth)
	elapsed := time.Since(start)
	for i := 0; i < count; i++ {
		u.writeLine(fmt.Sprintf("%s: %d", entries[i].Move.UCI(), entries[i].Nodes))
	}
	ms := elapsed.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	nps := (total * 1000) / uint64(ms)
	u.writeLine(fmt.Sprintf("Nodes searched: %d (%d ms, %d nps)", total, elapsed.Milliseconds(), nps))
}

func (u *UCIEngine) Bench(out io.Writer, depth int) {
	if depth <= 0 {
		depth = 11
	}
	u.outMu.Lock()
	prevOut := u.out
	u.out = out
	u.outMu.Unlock()
	defer func() {
		u.outMu.Lock()
		u.out = prevOut
		u.outMu.Unlock()
	}()

	prevCB := u.Engine.OnInfo
	u.Engine.SetInfoCallback(nil)
	defer u.Engine.SetInfoCallback(prevCB)

	prevThreads := len(u.Engine.Threads)
	if prevThreads != 1 {
		u.Engine.SetThreads(1)
		defer u.Engine.SetThreads(prevThreads)
	}

	var totalNodes uint64
	start := time.Now()

	for i, fen := range benchFENs {
		u.Engine.Clear()
		var pos board.Position
		if err := pos.LoadFEN(fen); err != nil {
			u.writeLine(fmt.Sprintf("bench error pos %d: %v", i+1, err))
			continue
		}
		pos.AttachNNUE(u.Engine.Net, u.Engine.UseNNUE)
		res := u.Engine.Search(&pos, search.Limits{
			MaxDepth:  depth,
			StartTime: time.Now(),
		})
		totalNodes += res.Nodes
		u.writeLine(fmt.Sprintf("Position %d/%d depth %d nodes %d bestmove %s", i+1, len(benchFENs), res.Depth, res.Nodes, res.BestMove.UCI()))
	}

	elapsedMs := time.Since(start).Milliseconds()
	if elapsedMs < 1 {
		elapsedMs = 1
	}
	nps := (totalNodes * 1000) / uint64(elapsedMs)
	u.writeLine(fmt.Sprintf("Nodes: %d TimeMs: %d NPS: %d", totalNodes, elapsedMs, nps))
}
