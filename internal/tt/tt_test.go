package tt

import (
	"sync"
	"testing"

	"github.com/sushantpardhi/scylla/internal/board"
)

func TestTableSizeAndResize(t *testing.T) {
	tbl := NewTable(1)
	if len(tbl.entries) != 65536 {
		t.Fatalf("expected 65536 slots for 1MB, got %d", len(tbl.entries))
	}
	if tbl.mask != 65535 {
		t.Fatalf("expected mask 65535, got %d", tbl.mask)
	}

	tbl10 := NewTable(10)
	if len(tbl10.entries) != 524288 {
		t.Fatalf("expected 524288 slots for 10MB, got %d", len(tbl10.entries))
	}

	tblZero := NewTable(0)
	if len(tblZero.entries) != 1 || tblZero.mask != 0 {
		t.Fatalf("expected 1 slot for 0MB, got %d (mask %d)", len(tblZero.entries), tblZero.mask)
	}

	m := board.NewMove(board.E2, board.E4, board.FlagDoublePawn, board.WhitePawn, board.NoPiece)
	tbl.Store(0x123456789ABCDEF0, m, 100, 50, 6, BoundExact, 0)
	tbl.Resize(2)
	if len(tbl.entries) != 131072 {
		t.Fatalf("expected 131072 slots after Resize(2), got %d", len(tbl.entries))
	}
	if _, ok := tbl.Probe(0x123456789ABCDEF0, 0); ok {
		t.Fatal("expected Resize to clear entries")
	}
}

func TestStoreProbeRoundTripAndClear(t *testing.T) {
	tbl := NewTable(1)
	m := board.NewMove(board.G1, board.F3, board.FlagQuiet, board.WhiteKnight, board.NoPiece)
	hash := uint64(0xCAFEBABEDEADBEEF)

	tbl.Store(hash, m, -245, -180, 12, BoundLower, 3)
	entry, ok := tbl.Probe(hash, 3)
	if !ok {
		t.Fatal("expected TT hit")
	}
	if entry.Move16 != m.Key16() {
		t.Fatalf("Move16 mismatch: got %d, want %d", entry.Move16, m.Key16())
	}
	if entry.Score != -245 {
		t.Fatalf("Score mismatch: got %d, want -245", entry.Score)
	}
	if entry.StaticEval != -180 {
		t.Fatalf("StaticEval mismatch: got %d, want -180", entry.StaticEval)
	}
	if entry.Depth != 12 {
		t.Fatalf("Depth mismatch: got %d, want 12", entry.Depth)
	}
	if entry.Bound != BoundLower {
		t.Fatalf("Bound mismatch: got %d, want %d", entry.Bound, BoundLower)
	}
	if entry.Age != 0 {
		t.Fatalf("Age mismatch: got %d, want 0", entry.Age)
	}

	// ScoreNone (32001) round-trip
	hash2 := uint64(0x0102030405060708)
	tbl.Store(hash2, board.NoMove, 0, 32001, 1, BoundUpper, 0)
	entry2, ok2 := tbl.Probe(hash2, 0)
	if !ok2 || entry2.StaticEval != 32001 {
		t.Fatalf("expected StaticEval 32001, got %+v (ok=%v)", entry2, ok2)
	}

	tbl.Clear()
	if _, ok := tbl.Probe(hash, 3); ok {
		t.Fatal("expected miss after Clear")
	}
}

func TestMateScorePlyIndependence(t *testing.T) {
	if got := ScoreToTT(ScoreMate-6, 4); got != ScoreMate-2 {
		t.Fatalf("ScoreToTT(ScoreMate-6, 4) = %d, want %d", got, ScoreMate-2)
	}
	if got := ScoreFromTT(ScoreMate-2, 10); got != ScoreMate-12 {
		t.Fatalf("ScoreFromTT(ScoreMate-2, 10) = %d, want %d", got, ScoreMate-12)
	}

	tbl := NewTable(1)
	m := board.NewMove(board.D1, board.H5, board.FlagQuiet, board.WhiteQueen, board.NoPiece)
	hash := uint64(0x1122334455667788)

	// Store mate-in-6 at ply 4 -> ScoreToTT = ScoreMate - 2
	tbl.Store(hash, m, ScoreMate-6, 500, 8, BoundExact, 4)

	// Probe at ply 10 -> returns ScoreMate - 12
	entry, ok := tbl.Probe(hash, 10)
	if !ok {
		t.Fatal("expected TT hit")
	}
	if entry.Score != ScoreMate-12 {
		t.Fatalf("positive mate ply adjustment: got %d, want %d", entry.Score, ScoreMate-12)
	}

	// Negative mate score (being mated)
	hashNeg := uint64(0x8877665544332211)
	tbl.Store(hashNeg, board.NoMove, -ScoreMate+6, -500, 8, BoundExact, 4)
	entryNeg, okNeg := tbl.Probe(hashNeg, 10)
	if !okNeg {
		t.Fatal("expected TT hit for negative mate")
	}
	if entryNeg.Score != -ScoreMate+12 {
		t.Fatalf("negative mate ply adjustment: got %d, want %d", entryNeg.Score, -ScoreMate+12)
	}

	// Non-mate score just below ScoreMateInMaxPly should not be ply-adjusted
	nonMate := ScoreMateInMaxPly - 1
	if got := ScoreToTT(nonMate, 10); got != int16(nonMate) {
		t.Fatalf("ScoreToTT(%d, 10) = %d, want %d", nonMate, got, nonMate)
	}
	if got := ScoreFromTT(int16(nonMate), 10); got != nonMate {
		t.Fatalf("ScoreFromTT(%d, 10) = %d, want %d", nonMate, got, nonMate)
	}
}

func TestReplacementRulesAndMovePreservation(t *testing.T) {
	tbl := NewTable(1)
	m1 := board.NewMove(board.E2, board.E4, board.FlagDoublePawn, board.WhitePawn, board.NoPiece)
	m2 := board.NewMove(board.D2, board.D4, board.FlagDoublePawn, board.WhitePawn, board.NoPiece)
	hash := uint64(0xABCDEF0123456789)

	// Initial store at depth 6, BoundUpper
	tbl.Store(hash, m1, 50, 40, 6, BoundUpper, 0)

	// Same hash, same age, non-exact, depth < oldDepth (4 < 6) -> should NOT overwrite
	tbl.Store(hash, m2, 99, 88, 4, BoundLower, 0)
	e, ok := tbl.Probe(hash, 0)
	if !ok || e.Depth != 6 || e.Score != 50 || e.Move16 != m1.Key16() {
		t.Fatalf("expected shallow non-exact store to be rejected, got %+v", e)
	}

	// Same hash, same age, BoundExact with depth == 0 over oldDepth > 0 -> should NOT overwrite (QSearch guard)
	tbl.Store(hash, m2, 120, 60, 0, BoundExact, 0)
	e, ok = tbl.Probe(hash, 0)
	if !ok || e.Depth != 6 || e.Score != 50 || e.Bound != BoundUpper {
		t.Fatalf("expected depth=0 BoundExact store not to clobber deep entry, got %+v", e)
	}

	// Same hash, same age, BoundExact with depth+3 < oldDepth (2+3 < 6) -> should NOT overwrite
	tbl.Store(hash, m2, 120, 60, 2, BoundExact, 0)
	e, ok = tbl.Probe(hash, 0)
	if !ok || e.Depth != 6 || e.Score != 50 {
		t.Fatalf("expected depth+3<oldDepth BoundExact store to be rejected, got %+v", e)
	}

	// Same hash, same age, non-exact, depth >= oldDepth (6 >= 6) -> SHOULD overwrite
	tbl.Store(hash, board.NoMove, 75, 45, 6, BoundLower, 0)
	e, ok = tbl.Probe(hash, 0)
	if !ok || e.Depth != 6 || e.Score != 75 || e.Bound != BoundLower {
		t.Fatalf("expected depth>=oldDepth store to overwrite, got %+v", e)
	}
	// Verify Move16 preserved when move == NoMove and sameHash
	if e.Move16 != m1.Key16() {
		t.Fatalf("expected Move16 %d to be preserved when storing NoMove, got %d", m1.Key16(), e.Move16)
	}

	// Same hash, same age, BoundExact with depth+3 >= oldDepth (3+3 >= 6) -> SHOULD overwrite
	tbl.Store(hash, m2, 120, 60, 3, BoundExact, 0)
	e, ok = tbl.Probe(hash, 0)
	if !ok || e.Depth != 3 || e.Score != 120 || e.Bound != BoundExact || e.Move16 != m2.Key16() {
		t.Fatalf("expected BoundExact with depth+3>=oldDepth to overwrite, got %+v", e)
	}

	// Advance generation via NewSearch: oldAge != curAge -> shallow BoundUpper SHOULD overwrite
	tbl.NewSearch()
	tbl.Store(hash, m1, 10, 5, 0, BoundUpper, 0)
	e, ok = tbl.Probe(hash, 0)
	if !ok || e.Age != 1 || e.Score != 10 || e.Move16 != m1.Key16() {
		t.Fatalf("expected new generation to overwrite, got %+v", e)
	}

	// Different hash mapping to same slot -> SHOULD overwrite and NOT preserve old move
	hashCollision := hash ^ (uint64(1) << 20) // same lower 16 bits for 1MB table
	tbl.Store(hashCollision, board.NoMove, -30, -20, 1, BoundUpper, 0)
	e, ok = tbl.Probe(hashCollision, 0)
	if !ok || e.Score != -30 || e.Move16 != 0 {
		t.Fatalf("expected collision overwrite with Move16=0, got %+v", e)
	}
}

func TestHashfullAndAgeWrap(t *testing.T) {
	tbl := NewTable(1)
	if hf := tbl.Hashfull(); hf != 0 {
		t.Fatalf("expected initial Hashfull 0, got %d", hf)
	}

	// Fill first 250 slots directly via hashes 0..249
	for i := uint64(0); i < 250; i++ {
		tbl.Store(i, board.NoMove, int(i), 0, 1, BoundExact, 0)
	}
	if hf := tbl.Hashfull(); hf != 250 {
		t.Fatalf("expected Hashfull 250, got %d", hf)
	}

	tbl.NewSearch()
	if hf := tbl.Hashfull(); hf != 0 {
		t.Fatalf("expected Hashfull 0 after NewSearch, got %d", hf)
	}

	// Wrap 6-bit age past 64
	for i := 0; i < 65; i++ {
		tbl.NewSearch()
	}
	tbl.Store(0x9999, board.NoMove, 42, 10, 2, BoundExact, 0)
	e, ok := tbl.Probe(0x9999, 0)
	if !ok || e.Age != (66&0x3F) {
		t.Fatalf("expected wrapped age %d, got %d (ok=%v)", 66&0x3F, e.Age, ok)
	}
}

func TestConcurrentStress(t *testing.T) {
	tbl := NewTable(1)

	const numKeys = 1024
	type expected struct {
		hash       uint64
		move       board.Move
		score      int
		staticEval int
		depth      int
		bound      Bound
	}
	keys := make([]expected, numKeys)
	for i := 0; i < numKeys; i++ {
		// SplitMix64-like hash mixing
		h := uint64(i+1) * 0x9E3779B97F4A7C15
		h = (h ^ (h >> 30)) * 0xBF58476D1CE4E5B9
		h = (h ^ (h >> 27)) * 0x94D049BB133111EB
		h ^= h >> 31

		from := board.Square(i % 64)
		to := board.Square((i*7 + 3) % 64)
		m := board.NewMove(from, to, board.FlagQuiet, board.WhitePawn, board.NoPiece)
		keys[i] = expected{
			hash:       h,
			move:       m,
			score:      (i % 500) - 250,
			staticEval: (i % 300) - 150,
			depth:      (i % 20) + 1,
			bound:      Bound((i % 3) + 1),
		}
	}

	const workers = 8
	const opsPerWorker = 25000 // 8 * 25,000 = 200,000 parallel Store/Probe calls
	var wg sync.WaitGroup
	wg.Add(workers)

	for w := 0; w < workers; w++ {
		go func(id int) {
			defer wg.Done()
			x := uint64(id+1) * 0x517CC1B727220A95
			for i := 0; i < opsPerWorker; i++ {
				x ^= x << 13
				x ^= x >> 7
				x ^= x << 17
				idx := int(x % numKeys)
				k := keys[idx]

				if i&1 == 0 {
					tbl.Store(k.hash, k.move, k.score, k.staticEval, k.depth, k.bound, 0)
				} else {
					if e, ok := tbl.Probe(k.hash, 0); ok {
						if e.Move16 != k.move.Key16() ||
							e.Score != k.score ||
							e.StaticEval != k.staticEval ||
							e.Depth != k.depth ||
							e.Bound != k.bound {
							t.Errorf("corrupted TT payload for hash %#x: got %+v, want move16=%d score=%d staticEval=%d depth=%d bound=%d",
								k.hash, e, k.move.Key16(), k.score, k.staticEval, k.depth, k.bound)
							return
						}
					}
				}
			}
		}(w)
	}

	wg.Wait()
}

func BenchmarkTTProbeStore(b *testing.B) {
	tbl := NewTable(16)
	m := board.NewMove(board.E2, board.E4, board.FlagDoublePawn, board.WhitePawn, board.NoPiece)
	h := uint64(0x123456789ABCDEF0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h += 0x9E3779B97F4A7C15
		tbl.Store(h, m, 100, 80, 8, BoundExact, 2)
		if e, ok := tbl.Probe(h, 2); !ok || e.Score != 100 {
			b.Fatalf("unexpected probe result: ok=%v, score=%d", ok, e.Score)
		}
	}
}
