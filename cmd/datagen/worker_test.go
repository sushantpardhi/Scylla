package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sushantpardhi/scylla/internal/board"
)

func verifySampleFile(t *testing.T, path string) (int, int, int) {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read sample file %s: %v", path, err)
	}
	if len(data) == 0 {
		t.Fatalf("sample file %s is empty", path)
	}
	if len(data)%board.SampleRecordSize != 0 {
		t.Fatalf("sample file size %d is not a multiple of %d", len(data), board.SampleRecordSize)
	}

	numRecords := len(data) / board.SampleRecordSize
	seenSequences := make(map[string]struct{})
	var curSeq []byte
	var prevPly uint8
	havePrev := false
	gameCount := 0
	whiteCount := 0
	blackCount := 0

	flushGame := func() {
		if len(curSeq) == 0 {
			return
		}
		key := string(curSeq)
		if _, dup := seenSequences[key]; dup {
			t.Fatalf("duplicate full-game position sequence detected at game %d", gameCount)
		}
		seenSequences[key] = struct{}{}
		gameCount++
		curSeq = curSeq[:0]
	}

	var buf [board.SampleRecordSize]byte
	for i := 0; i < numRecords; i++ {
		copy(buf[:], data[i*board.SampleRecordSize:(i+1)*board.SampleRecordSize])
		rec, pos, err := board.UnpackSample(buf)
		if err != nil {
			t.Fatalf("record %d unpack failed: %v", i, err)
		}
		if pos.InCheck() {
			t.Fatalf("record %d is in check (ply=%d, fen=%s)", i, rec.Ply, pos.FEN())
		}
		if rec.Ply < 10 {
			t.Fatalf("record %d has ply %d < 10", i, rec.Ply)
		}
		if rec.WhiteResult > board.SampleOutcomeWin {
			t.Fatalf("record %d has invalid outcome %d", i, rec.WhiteResult)
		}
		if rec.WhiteScore < -10000 || rec.WhiteScore > 10000 {
			t.Fatalf("record %d has out-of-range white score %d", i, rec.WhiteScore)
		}
		if pos.SideToMove == board.White {
			whiteCount++
		} else {
			blackCount++
		}

		if havePrev && (rec.Ply < prevPly || (rec.Ply == prevPly && rec.Ply < 255)) {
			flushGame()
		}
		// Fingerprint position bytes (occupancy + packed pieces + side + castling + ep)
		curSeq = append(curSeq, buf[0:26]...)
		curSeq = append(curSeq, buf[30])
		prevPly = rec.Ply
		havePrev = true
	}
	flushGame()

	if whiteCount == 0 || blackCount == 0 {
		t.Fatalf("expected both White and Black side-to-move samples, got white=%d black=%d", whiteCount, blackCount)
	}
	return numRecords, whiteCount, blackCount
}

func TestDatagenSelfPlayWithBook(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "datagen_book.bin")
	bookPath := filepath.Join("..", "..", "books", "openings.epd")

	cfg := datagenConfig{
		threads:     4,
		games:       40,
		nodes:       1500,
		hashMB:      4,
		bookPath:    bookPath,
		randomPlies: 8,
		seed:        20261222,
		outPath:     outPath,
	}

	stats, err := runDatagen(cfg, nil)
	if err != nil {
		t.Fatalf("runDatagen failed: %v", err)
	}
	if stats.games != 40 {
		t.Fatalf("expected 40 games, got %d", stats.games)
	}
	if stats.bytes == 0 || stats.bytes%board.SampleRecordSize != 0 {
		t.Fatalf("invalid output bytes: %d", stats.bytes)
	}

	numRecords, whiteCount, blackCount := verifySampleFile(t, outPath)
	if int64(numRecords) != stats.positions {
		t.Fatalf("record count mismatch: file has %d, stats reports %d", numRecords, stats.positions)
	}
	t.Logf("book datagen: games=%d records=%d (white=%d black=%d)", stats.games, numRecords, whiteCount, blackCount)

	for w := 0; w < cfg.threads; w++ {
		shardPath := outPath + ".part." + string(rune('0'+w))
		if _, err := os.Stat(shardPath); !os.IsNotExist(err) {
			t.Fatalf("temporary shard file was not removed: %s", shardPath)
		}
	}
}

func TestDatagenSelfPlayWithoutBook(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "datagen_nobook.bin")

	cfg := datagenConfig{
		threads:     4,
		games:       40,
		nodes:       1500,
		hashMB:      4,
		randomPlies: 8,
		seed:        123456789,
		outPath:     outPath,
	}

	stats, err := runDatagen(cfg, nil)
	if err != nil {
		t.Fatalf("runDatagen failed: %v", err)
	}
	if stats.games != 40 {
		t.Fatalf("expected 40 games, got %d", stats.games)
	}

	numRecords, whiteCount, blackCount := verifySampleFile(t, outPath)
	t.Logf("nobook datagen: games=%d records=%d (white=%d black=%d)", stats.games, numRecords, whiteCount, blackCount)
}

func TestDatagenDeterministicSingleThread(t *testing.T) {
	dir := t.TempDir()
	out1 := filepath.Join(dir, "run1.bin")
	out2 := filepath.Join(dir, "run2.bin")

	cfg := datagenConfig{
		threads:     1,
		games:       4,
		nodes:       1000,
		hashMB:      4,
		randomPlies: 8,
		seed:        424242,
		outPath:     out1,
	}
	if _, err := runDatagen(cfg, nil); err != nil {
		t.Fatalf("run 1 failed: %v", err)
	}
	cfg.outPath = out2
	if _, err := runDatagen(cfg, nil); err != nil {
		t.Fatalf("run 2 failed: %v", err)
	}

	b1, err := os.ReadFile(out1)
	if err != nil {
		t.Fatalf("read out1: %v", err)
	}
	b2, err := os.ReadFile(out2)
	if err != nil {
		t.Fatalf("read out2: %v", err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("single-thread datagen is not deterministic (len %d vs %d)", len(b1), len(b2))
	}
}

func TestLoadBookSkipsCommentsAndEPDOps(t *testing.T) {
	dir := t.TempDir()
	bookPath := filepath.Join(dir, "test.epd")
	content := "# comment\n\n; another comment\n" +
		"rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq - 0 1; bm c5;\n" +
		"rnbqkbnr/pppppppp/8/8/3P4/8/PPP1PPPP/RNBQKBNR b KQkq - 0 1\n"
	if err := os.WriteFile(bookPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write book: %v", err)
	}

	lines, err := loadBook(bookPath)
	if err != nil {
		t.Fatalf("loadBook failed: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("expected 2 entries, got %d: %v", len(lines), lines)
	}
	var pos board.Position
	for i, line := range lines {
		if err := pos.LoadFEN(line); err != nil {
			t.Fatalf("entry %d (%q) failed LoadFEN: %v", i, line, err)
		}
	}
}
