package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/book"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/search"
)

type splitMix64 struct {
	state uint64
}

func (r *splitMix64) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func positionKey(fen string) string {
	fields := strings.Fields(fen)
	if len(fields) >= 4 {
		return strings.Join(fields[:4], " ")
	}
	return fen
}

func chooseUniformEntry(entries []book.MoveEntry, rng *splitMix64) (board.Move, bool) {
	if len(entries) == 0 {
		return board.NoMove, false
	}
	return entries[rng.next()%uint64(len(entries))].Move, true
}

func loadOpeningBooks(preferred string) ([]*book.Book, []string, error) {
	candidates := []string{preferred}
	if preferred == "" {
		candidates = []string{"books/komodo.bin", "books/gm2001.bin"}
	}
	var books []*book.Book
	var names []string
	var lastErr error
	for _, path := range candidates {
		if path == "" {
			continue
		}
		b, err := book.LoadFile(path)
		if err == nil {
			books = append(books, b)
			names = append(names, path)
			continue
		}
		lastErr = err
	}
	if len(books) == 0 {
		return nil, nil, fmt.Errorf("failed to load polyglot book from %v: %w", candidates, lastErr)
	}
	return books, names, nil
}

func combinedEntries(books []*book.Book, pos *board.Position) []book.MoveEntry {
	if len(books) == 1 {
		return books[0].Entries(pos)
	}
	seen := make(map[board.Move]struct{})
	var out []book.MoveEntry
	for _, b := range books {
		for _, e := range b.Entries(pos) {
			if _, ok := seen[e.Move]; ok {
				continue
			}
			seen[e.Move] = struct{}{}
			out = append(out, e)
		}
	}
	return out
}

func main() {
	outPath := flag.String("out", "books/openings.epd", "output EPD/FEN file path")
	bookPath := flag.String("book", "", "Polyglot .bin opening book path (defaults to books/komodo.bin, fallback books/gm2001.bin)")
	count := flag.Int("count", 2500, "number of unique balanced 8-12 ply openings to generate")
	minPlies := flag.Int("min-plies", 8, "minimum opening length in plies")
	maxPlies := flag.Int("max-plies", 12, "maximum opening length in plies")
	maxAbsScore := flag.Int("max-cp", 50, "maximum absolute shallow-search score in centipawns")
	searchDepth := flag.Int("depth", 4, "shallow search depth used to verify tactical balance")
	seed := flag.Int64("seed", 20261224, "deterministic PRNG seed")
	flag.Parse()

	if *count <= 0 {
		fmt.Fprintf(os.Stderr, "invalid count: %d\n", *count)
		os.Exit(1)
	}
	if *minPlies < 2 || *maxPlies < *minPlies {
		fmt.Fprintf(os.Stderr, "invalid ply range: [%d, %d]\n", *minPlies, *maxPlies)
		os.Exit(1)
	}
	if *maxAbsScore <= 0 {
		fmt.Fprintf(os.Stderr, "invalid max-cp: %d\n", *maxAbsScore)
		os.Exit(1)
	}

	books, usedBooks, err := loadOpeningBooks(*bookPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	for _, b := range books {
		defer b.Close()
	}
	usedBook := strings.Join(usedBooks, "+")

	dir := filepath.Dir(*outPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "mkdir %s: %v\n", dir, err)
			os.Exit(1)
		}
	}

	rng := splitMix64{state: uint64(*seed)}
	seen := make(map[string]struct{}, *count)
	openings := make([]string, 0, *count)
	eng := search.NewEngine(16, 1)
	limits := search.Limits{MaxDepth: *searchDepth}

	maxAttempts := (*count) * 100
	plySpan := uint64(*maxPlies - *minPlies + 1)
	var pos board.Position
	var legal board.MoveList

	for attempt := 0; attempt < maxAttempts && len(openings) < *count; attempt++ {
		if err := pos.LoadFEN(board.StartFEN); err != nil {
			fmt.Fprintf(os.Stderr, "load startpos: %v\n", err)
			os.Exit(1)
		}

		targetPlies := *minPlies + int(rng.next()%plySpan)
		valid := true
		for ply := 0; ply < targetPlies; ply++ {
			entries := combinedEntries(books, &pos)
			if len(entries) == 0 {
				valid = false
				break
			}
			mv, ok := chooseUniformEntry(entries, &rng)
			if !ok || !pos.MakeMove(mv) {
				valid = false
				break
			}
		}
		if !valid || pos.InCheck() || pos.IsInsufficientMaterial() || pos.IsFiftyMoveDraw() || pos.IsRepetition(0) {
			continue
		}
		movegen.GenerateLegal(&pos, &legal)
		if legal.Count == 0 {
			continue
		}

		fen := pos.FEN()
		key := positionKey(fen)
		if _, exists := seen[key]; exists {
			continue
		}

		res := eng.Search(&pos, limits)
		if res.Score < -*maxAbsScore || res.Score > *maxAbsScore {
			continue
		}

		seen[key] = struct{}{}
		openings = append(openings, fen)
	}

	if len(openings) < *count {
		fmt.Fprintf(os.Stderr, "warning: generated %d/%d unique balanced openings from %s after %d attempts\n", len(openings), *count, usedBook, maxAttempts)
	}
	if len(openings) == 0 {
		fmt.Fprintf(os.Stderr, "no balanced openings generated from %s\n", usedBook)
		os.Exit(1)
	}

	f, err := os.Create(*outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create %s: %v\n", *outPath, err)
		os.Exit(1)
	}
	w := bufio.NewWriter(f)
	for _, fen := range openings {
		if _, err := fmt.Fprintln(w, fen); err != nil {
			_ = f.Close()
			fmt.Fprintf(os.Stderr, "write %s: %v\n", *outPath, err)
			os.Exit(1)
		}
	}
	if err := w.Flush(); err != nil {
		_ = f.Close()
		fmt.Fprintf(os.Stderr, "flush %s: %v\n", *outPath, err)
		os.Exit(1)
	}
	if err := f.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "close %s: %v\n", *outPath, err)
		os.Exit(1)
	}
	fmt.Printf("Generated %d unique balanced openings (%d-%d plies, |score|<=%d cp @ d%d) from %s -> %s\n",
		len(openings), *minPlies, *maxPlies, *maxAbsScore, *searchDepth, usedBook, *outPath)
}
