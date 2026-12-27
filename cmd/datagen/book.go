package main

import (
	"bufio"
	"errors"
	"os"
	"strings"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
)

const (
	// bookExtraPlies appends 2 random legal plies after loading a book FEN to
	// diversify positions when games >> len(bookLines).
	bookExtraPlies = 2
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

func loadBook(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var lines []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if semi := strings.IndexByte(line, ';'); semi >= 0 {
			line = strings.TrimSpace(line[:semi])
			if line == "" {
				continue
			}
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, errors.New("opening book contains no valid FEN/EPD entries")
	}
	return lines, nil
}

func sampleOpeningPosition(pos *board.Position, bookLines []string, randomPlies int, rng *splitMix64) bool {
	var nPlies int
	if len(bookLines) > 0 {
		fen := bookLines[rng.next()%uint64(len(bookLines))]
		if err := pos.LoadFEN(fen); err != nil {
			return false
		}
		nPlies = bookExtraPlies
	} else {
		if err := pos.LoadFEN(board.StartFEN); err != nil {
			return false
		}
		nPlies = randomPlies + int(rng.next()&1)
	}

	var legal board.MoveList
	for ply := 0; ply < nPlies; ply++ {
		movegen.GenerateLegal(pos, &legal)
		if legal.Count == 0 {
			return false
		}
		idx := int(rng.next() % uint64(legal.Count))
		if !pos.MakeMove(legal.Moves[idx]) {
			return false
		}
	}

	movegen.GenerateLegal(pos, &legal)
	if legal.Count == 0 {
		return false
	}
	if pos.IsInsufficientMaterial() || pos.IsFiftyMoveDraw() || pos.IsRepetition(0) {
		return false
	}
	return true
}
