//go:build js && wasm

package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"syscall/js"
	"time"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/book"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/nnue"
	"github.com/sushantpardhi/scylla/internal/search"
)

const (
	defaultMoveTime = int64(1000)
	maxMoveTimeMs   = int64(10000)
	maxDepth        = 20
	maxMoveHistory  = 500
)

type presetConfig struct {
	Depth      int   `json:"depth,omitempty"`
	MoveTimeMs int64 `json:"movetime_ms,omitempty"`
	UseBook    bool  `json:"use_book"`
	UseNNUE    bool  `json:"use_nnue"`
}

type infoResponse struct {
	Name          string                  `json:"name"`
	NNUEEnabled   bool                    `json:"nnue_enabled"`
	BookLoaded    bool                    `json:"book_loaded"`
	BookEntries   int                     `json:"book_entries"`
	Books         []string                `json:"books"`
	MaxMoveTimeMs int64                   `json:"max_movetime_ms"`
	MaxDepth      int                     `json:"max_depth"`
	Presets       map[string]presetConfig `json:"presets"`
}

type moveRequest struct {
	FEN          string   `json:"fen"`
	Moves        []string `json:"moves"`
	MoveTimeMs   int64    `json:"movetime_ms"`
	Depth        int      `json:"depth"`
	UseBook      *bool    `json:"use_book"`
	UseNNUE      *bool    `json:"use_nnue"`
	BookBestMove bool     `json:"book_best_move"`
}

type moveResponse struct {
	BestMove *string  `json:"bestmove"`
	Source   string   `json:"source"`
	Weight   *uint16  `json:"weight,omitempty"`
	ScoreCP  *int     `json:"score_cp"`
	MateIn   *int     `json:"mate_in"`
	Depth    int      `json:"depth"`
	Nodes    uint64   `json:"nodes"`
	TimeMs   int64    `json:"time_ms"`
	PV       []string `json:"pv"`
	GameOver bool     `json:"game_over"`
}

type analyzeRequest struct {
	FEN        string   `json:"fen"`
	Moves      []string `json:"moves"`
	MultiPV    int      `json:"multipv"`
	MoveTimeMs int64    `json:"movetime_ms"`
	Depth      int      `json:"depth"`
	UseNNUE    *bool    `json:"use_nnue"`
}

type analyzeLine struct {
	BestMove string   `json:"bestmove"`
	ScoreCP  *int     `json:"score_cp"`
	MateIn   *int     `json:"mate_in"`
	Depth    int      `json:"depth"`
	Nodes    uint64   `json:"nodes"`
	PV       []string `json:"pv"`
}

type analyzeResponse struct {
	Lines    []analyzeLine `json:"lines"`
	TimeMs   int64         `json:"time_ms"`
	GameOver bool          `json:"game_over"`
}

type bookRequest struct {
	FEN   string   `json:"fen"`
	Moves []string `json:"moves"`
}

type bookMoveItem struct {
	Move   string  `json:"move"`
	Weight uint16  `json:"weight"`
	Pct    float64 `json:"pct"`
}

type bookResponse struct {
	Moves []bookMoveItem `json:"moves"`
	Book  string         `json:"book,omitempty"`
}

type wasmEngine struct {
	mu        sync.Mutex
	eng       *search.Engine
	net       *nnue.Network
	books     []*book.Book
	bookNames []string
	callback  js.Value
}

func (w *wasmEngine) reply(id string, ok bool, payload any) {
	if !w.callback.Truthy() {
		return
	}
	b, err := json.Marshal(payload)
	if err != nil {
		w.callback.Invoke(id, false, fmt.Sprintf(`{"error":%q}`, err.Error()))
		return
	}
	w.callback.Invoke(id, ok, string(b))
}

func (w *wasmEngine) replyErr(id string, msg string) {
	w.reply(id, false, map[string]string{"error": msg})
}

func loadPosition(fen string, moves []string) (*board.Position, error) {
	if len(moves) > maxMoveHistory {
		return nil, fmt.Errorf("too many moves (max %d)", maxMoveHistory)
	}
	f := strings.TrimSpace(fen)
	if f == "" || f == "startpos" {
		f = board.StartFEN
	}
	pos := &board.Position{}
	if err := pos.LoadFEN(f); err != nil {
		return nil, fmt.Errorf("invalid FEN: %v", err)
	}
	for i, mvStr := range moves {
		m, ok := movegen.ParseUCIMove(pos, strings.TrimSpace(mvStr))
		if !ok || !pos.MakeMove(m) {
			return nil, fmt.Errorf("illegal move %q at index %d", mvStr, i)
		}
	}
	return pos, nil
}

func (w *wasmEngine) handleInfo(id string) {
	bookEntries := 0
	for _, bk := range w.books {
		if bk != nil {
			bookEntries += bk.Len()
		}
	}
	names := make([]string, len(w.bookNames))
	copy(names, w.bookNames)

	w.reply(id, true, infoResponse{
		Name:          "Scylla",
		NNUEEnabled:   w.net != nil,
		BookLoaded:    bookEntries > 0,
		BookEntries:   bookEntries,
		Books:         names,
		MaxMoveTimeMs: maxMoveTimeMs,
		MaxDepth:      maxDepth,
		Presets: map[string]presetConfig{
			"casual": {Depth: 3, UseBook: false, UseNNUE: false},
			"club":   {Depth: 6, UseBook: true, UseNNUE: false},
			"strong": {MoveTimeMs: 500, UseBook: true, UseNNUE: w.net != nil},
			"max":    {MoveTimeMs: 2500, UseBook: true, UseNNUE: w.net != nil},
		},
	})
}

func (w *wasmEngine) handleMove(id string, body string) {
	start := time.Now()
	var req moveRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		w.replyErr(id, "invalid JSON request body")
		return
	}
	pos, err := loadPosition(req.FEN, req.Moves)
	if err != nil {
		w.replyErr(id, err.Error())
		return
	}

	var legal board.MoveList
	movegen.GenerateLegal(pos, &legal)
	if legal.Count == 0 {
		w.reply(id, true, moveResponse{
			Source:   "none",
			TimeMs:   time.Since(start).Milliseconds(),
			PV:       []string{},
			GameOver: true,
		})
		return
	}

	useBook := true
	if req.UseBook != nil {
		useBook = *req.UseBook
	}
	if useBook && len(w.books) > 0 {
		for _, bk := range w.books {
			if bk == nil {
				continue
			}
			if mv, wt, ok := bk.ProbeWithWeight(pos, req.BookBestMove); ok {
				uci := mv.UCI()
				wCopy := wt
				w.reply(id, true, moveResponse{
					BestMove: &uci,
					Source:   "book",
					Weight:   &wCopy,
					TimeMs:   time.Since(start).Milliseconds(),
					PV:       []string{},
					GameOver: false,
				})
				return
			}
		}
	}

	limits := search.Limits{StartTime: time.Now()}
	moveTime := req.MoveTimeMs
	depth := req.Depth
	if moveTime == 0 && depth == 0 {
		moveTime = defaultMoveTime
	}
	if moveTime > maxMoveTimeMs {
		moveTime = maxMoveTimeMs
	}
	if depth > maxDepth {
		depth = maxDepth
	}
	if moveTime > 0 {
		limits.MoveTimeMs = moveTime
	} else {
		limits.MoveTimeMs = maxMoveTimeMs
	}
	if depth > 0 {
		limits.MaxDepth = depth
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	useNNUE := w.net != nil
	if req.UseNNUE != nil {
		useNNUE = *req.UseNNUE && w.net != nil
	}
	w.eng.SetUseNNUE(useNNUE)
	pos.AttachNNUE(w.net, useNNUE)
	w.eng.Clear()

	var lastInfo search.SearchInfo
	w.eng.SetInfoCallback(func(info search.SearchInfo) {
		lastInfo = info
		if len(info.PV) > 0 {
			pvCopy := make([]board.Move, len(info.PV))
			copy(pvCopy, info.PV)
			lastInfo.PV = pvCopy
		}
	})

	res := w.eng.Search(pos, limits)

	var bestMovePtr *string
	if res.BestMove != board.NoMove {
		uci := res.BestMove.UCI()
		bestMovePtr = &uci
	}

	scoreCP, mateIn := extractScore(res, lastInfo)
	pv := extractPV(res, lastInfo)

	w.reply(id, true, moveResponse{
		BestMove: bestMovePtr,
		Source:   "search",
		ScoreCP:  scoreCP,
		MateIn:   mateIn,
		Depth:    res.Depth,
		Nodes:    res.Nodes,
		TimeMs:   time.Since(start).Milliseconds(),
		PV:       pv,
		GameOver: false,
	})
}

func (w *wasmEngine) handleAnalyze(id string, body string) {
	start := time.Now()
	var req analyzeRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		w.replyErr(id, "invalid JSON request body")
		return
	}
	pos, err := loadPosition(req.FEN, req.Moves)
	if err != nil {
		w.replyErr(id, err.Error())
		return
	}

	var legal board.MoveList
	movegen.GenerateLegal(pos, &legal)
	if legal.Count == 0 {
		w.reply(id, true, analyzeResponse{
			Lines:    []analyzeLine{},
			TimeMs:   time.Since(start).Milliseconds(),
			GameOver: true,
		})
		return
	}

	k := req.MultiPV
	if k <= 0 {
		k = 3
	}
	if k > 5 {
		k = 5
	}
	if k > legal.Count {
		k = legal.Count
	}

	totalMs := req.MoveTimeMs
	if totalMs <= 0 {
		totalMs = 1200
	}
	if totalMs > maxMoveTimeMs {
		totalMs = maxMoveTimeMs
	}
	perLineMs := max(int64(50), totalMs/int64(k))
	d := req.Depth
	if d > maxDepth {
		d = maxDepth
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	useNNUE := w.net != nil
	if req.UseNNUE != nil {
		useNNUE = *req.UseNNUE && w.net != nil
	}
	w.eng.SetUseNNUE(useNNUE)
	pos.AttachNNUE(w.net, useNNUE)

	var excluded []board.Move
	lines := make([]analyzeLine, 0, k)

	for i := 0; i < k; i++ {
		w.eng.Clear()
		var lastInfo search.SearchInfo
		w.eng.SetInfoCallback(func(info search.SearchInfo) {
			lastInfo = info
			if len(info.PV) > 0 {
				pvCopy := make([]board.Move, len(info.PV))
				copy(pvCopy, info.PV)
				lastInfo.PV = pvCopy
			}
		})

		res := w.eng.Search(pos, search.Limits{
			StartTime:        time.Now(),
			MoveTimeMs:       perLineMs,
			MaxDepth:         d,
			RootExcludeMoves: excluded,
		})
		if res.BestMove == board.NoMove {
			break
		}
		excluded = append(excluded, res.BestMove)

		scoreCP, mateIn := extractScore(res, lastInfo)
		pv := extractPV(res, lastInfo)
		lines = append(lines, analyzeLine{
			BestMove: res.BestMove.UCI(),
			ScoreCP:  scoreCP,
			MateIn:   mateIn,
			Depth:    res.Depth,
			Nodes:    res.Nodes,
			PV:       pv,
		})
	}

	sort.SliceStable(lines, func(i, j int) bool {
		return analyzeLineRank(lines[i]) > analyzeLineRank(lines[j])
	})

	w.reply(id, true, analyzeResponse{
		Lines:    lines,
		TimeMs:   time.Since(start).Milliseconds(),
		GameOver: false,
	})
}

func (w *wasmEngine) handleBook(id string, body string) {
	var req bookRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		w.replyErr(id, "invalid JSON request body")
		return
	}
	pos, err := loadPosition(req.FEN, req.Moves)
	if err != nil {
		w.replyErr(id, err.Error())
		return
	}

	for idx, bk := range w.books {
		if bk == nil {
			continue
		}
		entries := bk.Entries(pos)
		if len(entries) == 0 {
			continue
		}
		var total uint64
		for _, e := range entries {
			total += uint64(e.Weight)
		}
		items := make([]bookMoveItem, 0, len(entries))
		for _, e := range entries {
			pct := 0.0
			if total > 0 {
				pct = float64(e.Weight) * 100.0 / float64(total)
			}
			items = append(items, bookMoveItem{
				Move:   e.Move.UCI(),
				Weight: e.Weight,
				Pct:    pct,
			})
		}
		bookName := ""
		if idx < len(w.bookNames) {
			bookName = w.bookNames[idx]
		}
		w.reply(id, true, bookResponse{Moves: items, Book: bookName})
		return
	}
	w.reply(id, true, bookResponse{Moves: []bookMoveItem{}})
}

func extractScore(res search.SearchResult, lastInfo search.SearchInfo) (*int, *int) {
	if lastInfo.Depth > 0 {
		if lastInfo.IsMate {
			m := lastInfo.MateIn
			return nil, &m
		}
		cp := lastInfo.ScoreCP
		return &cp, nil
	}
	if res.Score >= search.ScoreMateInMaxPly {
		m := (search.ScoreMate - res.Score + 1) / 2
		return nil, &m
	}
	if res.Score <= -search.ScoreMateInMaxPly {
		m := -(search.ScoreMate + res.Score + 1) / 2
		return nil, &m
	}
	cp := res.Score
	return &cp, nil
}

func extractPV(res search.SearchResult, lastInfo search.SearchInfo) []string {
	pv := make([]string, 0, len(lastInfo.PV))
	for _, m := range lastInfo.PV {
		pv = append(pv, m.UCI())
	}
	if len(pv) == 0 && res.BestMove != board.NoMove {
		pv = append(pv, res.BestMove.UCI())
	}
	return pv
}

func analyzeLineRank(l analyzeLine) int {
	if l.MateIn != nil {
		if *l.MateIn > 0 {
			return 100000 - *l.MateIn
		}
		return -100000 - *l.MateIn
	}
	if l.ScoreCP != nil {
		return *l.ScoreCP
	}
	return 0
}

func main() {
	we := &wasmEngine{
		eng: search.NewEngine(32, 1),
	}

	js.Global().Set("scyllaSetCallback", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			we.callback = args[0]
		}
		return nil
	}))

	js.Global().Set("scyllaLoadAssets", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Truthy() {
			buf := make([]byte, args[0].Get("byteLength").Int())
			js.CopyBytesToGo(buf, args[0])
			if net, err := nnue.LoadBytes(buf); err == nil {
				we.net = net
			}
		}
		if len(args) > 1 && args[1].Truthy() {
			buf := make([]byte, args[1].Get("byteLength").Int())
			js.CopyBytesToGo(buf, args[1])
			if bk, err := book.LoadBytes(buf, "gm2001.bin"); err == nil {
				we.books = []*book.Book{bk}
				we.bookNames = []string{"gm2001.bin"}
			}
		}
		return nil
	}))

	js.Global().Set("scyllaRequest", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 {
			return nil
		}
		id := args[0].String()
		action := args[1].String()
		body := "{}"
		if len(args) > 2 && args[2].Truthy() {
			body = args[2].String()
		}
		go func() {
			switch action {
			case "info":
				we.handleInfo(id)
			case "move":
				we.handleMove(id, body)
			case "analyze":
				we.handleAnalyze(id, body)
			case "book":
				we.handleBook(id, body)
			default:
				we.replyErr(id, "unknown action: "+action)
			}
		}()
		return nil
	}))

	js.Global().Set("scyllaStop", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		we.eng.Stop()
		return nil
	}))

	select {}
}
