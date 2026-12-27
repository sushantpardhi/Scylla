package nnue

import (
	"encoding/binary"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func newBoundedRandomNetwork(seed int64) *Network {
	rng := rand.New(rand.NewSource(seed))
	net := &Network{}
	for f := 0; f < InputSize; f++ {
		for h := 0; h < HiddenSize; h++ {
			net.L1Weights[f][h] = int16(rng.Intn(1011) - 505) // [-505, +505]
		}
	}
	for h := 0; h < HiddenSize; h++ {
		net.L1Biases[h] = int16(rng.Intn(1011) - 505) // [-505, +505]
	}
	for i := 0; i < 2*HiddenSize; i++ {
		net.L2Weights[i] = int16(rng.Intn(255) - 127) // [-127, +127]
	}
	net.L2Bias = int32(rng.Intn(32641) - 16320) // [-16320, +16320]
	return net
}

func TestFeatureIndexPerspective(t *testing.T) {
	// Verify vertical rank flip only (sq ^ 56), never 180-degree rotation (63 - sq).
	cases := []struct {
		name     string
		piece    uint8
		sq       uint8
		wantW    int
		wantB    int
	}{
		{"WhiteKing_E1", 5, 4, 5*64 + 4, 11*64 + 60},
		{"BlackKing_E8", 11, 60, 11*64 + 60, 5*64 + 4},
		{"BlackKing_G8_Kingside", 11, 62, 11*64 + 62, 5*64 + 6}, // G8->G1 (6), NOT B1 (1)
		{"BlackRook_A8", 9, 56, 9*64 + 56, 3*64 + 0},
		{"WhitePawn_H2", 0, 15, 0*64 + 15, 6*64 + 55},
		{"BlackPawn_H7", 6, 55, 6*64 + 55, 0*64 + 15},
		{"WhiteQueen_D1", 4, 3, 4*64 + 3, 10*64 + 59},
		{"BlackQueen_D8", 10, 59, 10*64 + 59, 4*64 + 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FeatureIndex(0, tc.piece, tc.sq); got != tc.wantW {
				t.Fatalf("FeatureIndex(0, %d, %d) = %d, want %d", tc.piece, tc.sq, got, tc.wantW)
			}
			if got := FeatureIndex(1, tc.piece, tc.sq); got != tc.wantB {
				t.Fatalf("FeatureIndex(1, %d, %d) = %d, want %d", tc.piece, tc.sq, got, tc.wantB)
			}
		})
	}

	// Exhaustively check bounds and involution across all 12 pieces and 64 squares.
	for piece := uint8(0); piece < 12; piece++ {
		for sq := uint8(0); sq < 64; sq++ {
			wIdx := FeatureIndex(0, piece, sq)
			bIdx := FeatureIndex(1, piece, sq)
			if wIdx < 0 || wIdx >= InputSize || bIdx < 0 || bIdx >= InputSize {
				t.Fatalf("feature index out of bounds for piece=%d sq=%d: w=%d b=%d", piece, sq, wIdx, bIdx)
			}
			mirrorPiece := uint8((piece + 6) % 12)
			mirrorSq := sq ^ 56
			if got := FeatureIndex(1, mirrorPiece, mirrorSq); got != wIdx {
				t.Fatalf("perspective involution failed for piece=%d sq=%d: got %d want %d", piece, sq, got, wIdx)
			}
		}
	}
}

func TestBinaryRoundTrip(t *testing.T) {
	orig := newBoundedRandomNetwork(20261222)
	path := filepath.Join(t.TempDir(), "roundtrip.nnue")

	if err := orig.SaveFile(path); err != nil {
		t.Fatalf("SaveFile failed: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if info.Size() != ExactFileSize {
		t.Fatalf("file size = %d, want %d", info.Size(), ExactFileSize)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(raw[0:8]) != "SCYLLANN" {
		t.Fatalf("magic = %q, want SCYLLANN", raw[0:8])
	}
	if got := binary.LittleEndian.Uint32(raw[8:12]); got != FormatVersion {
		t.Fatalf("version = %d, want %d", got, FormatVersion)
	}
	if got := binary.LittleEndian.Uint32(raw[12:16]); got != InputSize {
		t.Fatalf("inputSize = %d, want %d", got, InputSize)
	}
	if got := binary.LittleEndian.Uint32(raw[16:20]); got != HiddenSize {
		t.Fatalf("hiddenSize = %d, want %d", got, HiddenSize)
	}
	if got := binary.LittleEndian.Uint32(raw[20:24]); got != QA {
		t.Fatalf("QA = %d, want %d", got, QA)
	}
	if got := binary.LittleEndian.Uint32(raw[24:28]); got != QB {
		t.Fatalf("QB = %d, want %d", got, QB)
	}
	if got := binary.LittleEndian.Uint32(raw[28:32]); got != Scale {
		t.Fatalf("Scale = %d, want %d", got, Scale)
	}

	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile failed: %v", err)
	}
	if loaded.L1Weights != orig.L1Weights {
		t.Fatal("L1Weights mismatch after round-trip")
	}
	if loaded.L1Biases != orig.L1Biases {
		t.Fatal("L1Biases mismatch after round-trip")
	}
	if loaded.L2Weights != orig.L2Weights {
		t.Fatal("L2Weights mismatch after round-trip")
	}
	if loaded.L2Bias != orig.L2Bias {
		t.Fatalf("L2Bias = %d, want %d", loaded.L2Bias, orig.L2Bias)
	}
}

func TestLoadFileValidation(t *testing.T) {
	dir := t.TempDir()
	validPath := filepath.Join(dir, "valid.nnue")
	net := newBoundedRandomNetwork(7)
	if err := net.SaveFile(validPath); err != nil {
		t.Fatalf("SaveFile failed: %v", err)
	}
	validBytes, err := os.ReadFile(validPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}

	if _, err := LoadFile(filepath.Join(dir, "missing.nnue")); err == nil {
		t.Fatal("expected error for missing file")
	}

	writeAndExpectErr := func(name string, data []byte) {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, name+".nnue")
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatalf("WriteFile failed: %v", err)
			}
			if _, err := LoadFile(p); err == nil {
				t.Fatalf("expected LoadFile error for %s", name)
			}
		})
	}

	writeAndExpectErr("too_short", validBytes[:ExactFileSize-1])
	writeAndExpectErr("too_long", append(append([]byte(nil), validBytes...), 0))

	badMagic := append([]byte(nil), validBytes...)
	badMagic[0] = 'X'
	writeAndExpectErr("bad_magic", badMagic)

	badHeaderField := func(name string, offset int, val uint32) {
		b := append([]byte(nil), validBytes...)
		binary.LittleEndian.PutUint32(b[offset:offset+4], val)
		writeAndExpectErr(name, b)
	}
	badHeaderField("bad_version", 8, 99)
	badHeaderField("bad_input_size", 12, 769)
	badHeaderField("bad_hidden_size", 16, 128)
	badHeaderField("bad_qa", 20, 127)
	badHeaderField("bad_qb", 24, 32)
	badHeaderField("bad_scale", 28, 300)
}

func TestEvaluateExtremeSaturation(t *testing.T) {
	net := &Network{}
	for f := 0; f < InputSize; f++ {
		for h := 0; h < HiddenSize; h++ {
			net.L1Weights[f][h] = 505
		}
	}
	for h := 0; h < HiddenSize; h++ {
		net.L1Biases[h] = 505
	}
	for i := 0; i < 2*HiddenSize; i++ {
		net.L2Weights[i] = 127
	}
	net.L2Bias = 0

	// 32 active pieces (e.g. first 32 squares occupied by WhitePawn = 0).
	var pieceBB [12]uint64
	pieceBB[0] = 0x00000000FFFFFFFF

	var acc Accumulator
	acc.Refresh(net, pieceBB)

	// 33 * 505 = 16,665 (< int16 max 32,767), clamped to QA = 255 in SCReLU.
	for p := 0; p < 2; p++ {
		for h := 0; h < HiddenSize; h++ {
			if acc.Vals[p][h] != 33*505 {
				t.Fatalf("acc.Vals[%d][%d] = %d, want %d", p, h, acc.Vals[p][h], 33*505)
			}
		}
	}

	gotPos := net.Evaluate(&acc, 0)
	// Exact sum = 512 * 255^2 * 127 = 4,228,185,600 (overflows signed int32).
	refSum := 512.0 * float64(QA*QA) * 127.0
	refPos := int(math.Trunc(((math.Trunc(refSum/float64(QA)) + float64(net.L2Bias)) * float64(Scale)) / float64(QA*QB)))
	if gotPos != refPos {
		t.Fatalf("positive saturation Evaluate = %d, float64 ref = %d", gotPos, refPos)
	}
	if gotPos <= 0 {
		t.Fatalf("expected positive saturated eval, got %d", gotPos)
	}

	// Negative L2 saturation check.
	for i := 0; i < 2*HiddenSize; i++ {
		net.L2Weights[i] = -127
	}
	gotNeg := net.Evaluate(&acc, 1)
	if gotNeg != -refPos {
		t.Fatalf("negative saturation Evaluate = %d, want %d", gotNeg, -refPos)
	}

	// Zero/negative accumulator clamping check.
	var zeroAcc Accumulator
	for h := 0; h < HiddenSize; h++ {
		zeroAcc.Vals[0][h] = -500
		zeroAcc.Vals[1][h] = 0
	}
	net.L2Bias = 16320 // +1.0 * QA * QB -> +400 cp
	if got := net.Evaluate(&zeroAcc, 0); got != 400 {
		t.Fatalf("clamped-zero Evaluate = %d, want 400", got)
	}
}

func mirrorPieceBB(pieceBB [12]uint64) [12]uint64 {
	var mirrored [12]uint64
	for piece := uint8(0); piece < 12; piece++ {
		mp := flipPieceTable[piece]
		bb := pieceBB[piece]
		for bb != 0 {
			sq := uint8(0)
			for (bb & (1 << sq)) == 0 {
				sq++
			}
			bb &^= 1 << sq
			mirrored[mp] |= uint64(1) << (sq ^ 56)
		}
	}
	return mirrored
}

func TestEvaluatePerspectiveSymmetry(t *testing.T) {
	net := newBoundedRandomNetwork(99)

	// Asymmetric board states (castling rights, passed pawns, imbalances).
	boards := [][12]uint64{
		{
			0: (1 << 12) | (1 << 15) | (1 << 36), // WP: e2, h2, e5
			1: (1 << 18),                         // WN: c3
			2: (1 << 26),                         // WB: c4
			3: (1 << 0) | (1 << 5),               // WR: a1, f1
			4: (1 << 3),                          // WQ: d1
			5: (1 << 6),                          // WK: g1
			6: (1 << 48) | (1 << 50) | (1 << 35), // BP: a7, c7, d5
			7: (1 << 45),                         // BN: f6
			8: (1 << 42),                         // BB: c6
			9: (1 << 56) | (1 << 63),             // BR: a8, h8
			10: (1 << 51),                        // BQ: d7
			11: (1 << 60),                        // BK: e8
		},
		{
			0:  (1 << 41), // WP: b6
			5:  (1 << 10), // WK: c2
			9:  (1 << 23), // BR: h3
			11: (1 << 54), // BK: g7
		},
	}

	for idx, bb := range boards {
		mbb := mirrorPieceBB(bb)
		var acc, mAcc Accumulator
		acc.Refresh(net, bb)
		mAcc.Refresh(net, mbb)

		wEval := net.Evaluate(&acc, 0)
		mbEval := net.Evaluate(&mAcc, 1)
		if wEval != mbEval {
			t.Fatalf("board %d: white eval %d != mirrored black eval %d", idx, wEval, mbEval)
		}

		bEval := net.Evaluate(&acc, 1)
		mwEval := net.Evaluate(&mAcc, 0)
		if bEval != mwEval {
			t.Fatalf("board %d: black eval %d != mirrored white eval %d", idx, bEval, mwEval)
		}
	}
}

func TestIncrementalAccumulatorOps(t *testing.T) {
	net := newBoundedRandomNetwork(4242)
	var pieceBB [12]uint64
	pieceBB[0] = (1 << 12) | (1 << 13) // WP on e2, f2
	pieceBB[3] = (1 << 7)              // WR on h1
	pieceBB[5] = (1 << 4)              // WK on e1
	pieceBB[6] = (1 << 52)             // BP on e7
	pieceBB[7] = (1 << 28)             // BN on e4
	pieceBB[11] = (1 << 60)            // BK on e8

	var base, inc, fresh Accumulator
	base.Refresh(net, pieceBB)

	// CopyFrom
	inc.CopyFrom(&base)
	if inc.Vals != base.Vals || !inc.Computed {
		t.Fatal("CopyFrom mismatch")
	}

	// UpdateAddSub (quiet move: WP f2 -> f4)
	bb1 := pieceBB
	bb1[0] &^= 1 << 13
	bb1[0] |= 1 << 29
	inc.UpdateAddSub(&base, net, 0, 29, 0, 13)
	fresh.Refresh(net, bb1)
	if inc.Vals != fresh.Vals {
		t.Fatal("UpdateAddSub mismatch vs Refresh")
	}

	// UpdateAddSubSub (capture: WP e2 captures BN e4)
	bb2 := pieceBB
	bb2[0] &^= 1 << 12
	bb2[7] &^= 1 << 28
	bb2[0] |= 1 << 28
	inc.UpdateAddSubSub(&base, net, 0, 28, 0, 12, 7, 28)
	fresh.Refresh(net, bb2)
	if inc.Vals != fresh.Vals {
		t.Fatal("UpdateAddSubSub mismatch vs Refresh")
	}

	// UpdateAddAddSubSub (castling: WK e1->g1, WR h1->f1)
	bb3 := pieceBB
	bb3[5] &^= 1 << 4
	bb3[5] |= 1 << 6
	bb3[3] &^= 1 << 7
	bb3[3] |= 1 << 5
	inc.UpdateAddAddSubSub(&base, net, 5, 6, 3, 5, 5, 4, 3, 7)
	fresh.Refresh(net, bb3)
	if inc.Vals != fresh.Vals {
		t.Fatal("UpdateAddAddSubSub mismatch vs Refresh")
	}

	// SubFeature + AddFeature
	inc.CopyFrom(&base)
	inc.SubFeature(net, 0, 13)
	inc.AddFeature(net, 0, 29)
	fresh.Refresh(net, bb1)
	if inc.Vals != fresh.Vals {
		t.Fatal("SubFeature/AddFeature mismatch vs Refresh")
	}
}

func BenchmarkNNUERefresh(b *testing.B) {
	net := newBoundedRandomNetwork(1)
	var pieceBB [12]uint64
	pieceBB[0] = 0x000000000000FF00
	pieceBB[1] = 0x0000000000000042
	pieceBB[2] = 0x0000000000000024
	pieceBB[3] = 0x0000000000000081
	pieceBB[4] = 0x0000000000000008
	pieceBB[5] = 0x0000000000000010
	pieceBB[6] = 0x00FF000000000000
	pieceBB[7] = 0x4200000000000000
	pieceBB[8] = 0x2400000000000000
	pieceBB[9] = 0x8100000000000000
	pieceBB[10] = 0x0800000000000000
	pieceBB[11] = 0x1000000000000000
	var acc Accumulator
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		acc.Refresh(net, pieceBB)
	}
}

func BenchmarkNNUEIncremental(b *testing.B) {
	net := newBoundedRandomNetwork(1)
	var src, dst Accumulator
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst.UpdateAddSub(&src, net, 0, 28, 0, 12)
	}
}

func BenchmarkNNUEUpdateAddSubSub(b *testing.B) {
	net := newBoundedRandomNetwork(1)
	var src, dst Accumulator
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst.UpdateAddSubSub(&src, net, 0, 28, 0, 12, 7, 28)
	}
}

func BenchmarkNNUEUpdateAddAddSubSub(b *testing.B) {
	net := newBoundedRandomNetwork(1)
	var src, dst Accumulator
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst.UpdateAddAddSubSub(&src, net, 5, 6, 3, 5, 5, 4, 3, 7)
	}
}

func BenchmarkNNUEEvaluate(b *testing.B) {
	net := newBoundedRandomNetwork(1)
	var acc Accumulator
	var pieceBB [12]uint64
	pieceBB[0] = 0x000000000000FF00
	pieceBB[5] = 0x0000000000000010
	pieceBB[6] = 0x00FF000000000000
	pieceBB[11] = 0x1000000000000000
	acc.Refresh(net, pieceBB)
	var sink int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink += net.Evaluate(&acc, uint8(i&1))
	}
	_ = sink
}

func TestSIMDParityWithGo(t *testing.T) {
	var vals, weights, src, add1, add2, sub1, sub2 [HiddenSize]int16
	state := uint64(0x123456789ABCDEF0)
	next16 := func() int16 {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		return int16(state)
	}

	// Test 100 random vectors including extreme saturation bounds
	for iter := 0; iter < 100; iter++ {
		for i := 0; i < HiddenSize; i++ {
			if iter == 0 {
				vals[i] = 32767
				weights[i] = 32767
			} else if iter == 1 {
				vals[i] = 255
				weights[i] = -32768
			} else if iter == 2 {
				vals[i] = -32768
				weights[i] = 32767
			} else {
				vals[i] = next16()
				weights[i] = next16()
			}
			src[i] = next16()
			add1[i] = next16()
			add2[i] = next16()
			sub1[i] = next16()
			sub2[i] = next16()
		}

		if got, want := screluDot256(&vals, &weights), screluDot256Go(&vals, &weights); got != want {
			t.Fatalf("iter %d: screluDot256 = %d, want %d", iter, got, want)
		}

		var gotDst, wantDst [HiddenSize]int16
		addSub256(&gotDst, &src, &add1, &sub1)
		addSub256Go(&wantDst, &src, &add1, &sub1)
		if gotDst != wantDst {
			t.Fatalf("iter %d: addSub256 mismatch", iter)
		}

		addSubSub256(&gotDst, &src, &add1, &sub1, &sub2)
		addSubSub256Go(&wantDst, &src, &add1, &sub1, &sub2)
		if gotDst != wantDst {
			t.Fatalf("iter %d: addSubSub256 mismatch", iter)
		}

		addAddSubSub256(&gotDst, &src, &add1, &add2, &sub1, &sub2)
		addAddSubSub256Go(&wantDst, &src, &add1, &add2, &sub1, &sub2)
		if gotDst != wantDst {
			t.Fatalf("iter %d: addAddSubSub256 mismatch", iter)
		}
	}
}

func TestV2OutputBucketsRoundTripAndEval(t *testing.T) {
	if got := OutputBucket(2, OutputBuckets); got != 0 {
		t.Fatalf("pc=2 bucket=%d want 0", got)
	}
	if got := OutputBucket(32, OutputBuckets); got != 7 {
		t.Fatalf("pc=32 bucket=%d want 7", got)
	}
	if got := OutputBucket(10, OutputBuckets); got != 2 {
		t.Fatalf("pc=10 bucket=%d want 2", got)
	}

	net := newBoundedRandomNetwork(20261224)
	net.Version = FormatVersion2
	net.NumOutputBuckets = OutputBuckets
	for b := 0; b < OutputBuckets; b++ {
		for i := 0; i < 2*HiddenSize; i++ {
			net.L2BucketWeights[b][i] = int16((b*17 + i) % 63)
		}
		net.L2BucketBias[b] = int32(b * 1632) // +40 cp step per bucket
	}

	path := filepath.Join(t.TempDir(), "v2_buckets.nnue")
	if err := net.SaveFile(path); err != nil {
		t.Fatalf("SaveFile(v2) failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if info.Size() != ExactFileSizeV2 {
		t.Fatalf("v2 file size = %d, want %d", info.Size(), ExactFileSizeV2)
	}

	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile(v2) failed: %v", err)
	}
	if loaded.Version != FormatVersion2 || loaded.NumOutputBuckets != OutputBuckets {
		t.Fatalf("unexpected v2 header metadata: version=%d buckets=%d", loaded.Version, loaded.NumOutputBuckets)
	}
	if loaded.L2BucketWeights != net.L2BucketWeights || loaded.L2BucketBias != net.L2BucketBias {
		t.Fatal("v2 bucket weights/biases mismatch after round-trip")
	}

	// Verify distinct piece counts select distinct buckets
	var zeroAcc Accumulator
	e0 := loaded.EvaluateWithPieces(&zeroAcc, 0, 2)
	e7 := loaded.EvaluateWithPieces(&zeroAcc, 0, 32)
	if e0 != 0 || e7 != 280 {
		t.Fatalf("expected bucket 0=0cp and bucket 7=280cp on zero acc, got e0=%d e7=%d", e0, e7)
	}
}

func TestV3WiderL1AndKingBucketsRoundTripAndParity(t *testing.T) {
	// Horizontal mirroring: WK e1 (4) and WK d1 (3) share king bucket 3, with file flip on e1
	wD1 := FeatureIndexKingBucket(0, 0, 12, 3, 8, true) // WP e2 with WK d1 (no mirror)
	wE1 := FeatureIndexKingBucket(0, 0, 11, 4, 8, true) // WP d2 with WK e1 (mirrored -> e2)
	if wD1 != wE1 {
		t.Fatalf("expected horizontal mirror parity: wD1=%d wE1=%d", wD1, wE1)
	}

	const h = 512
	const ob = 8
	const kb = 8
	rng := rand.New(rand.NewSource(20261225))
	net := &Network{
		Version:          FormatVersion3,
		NumOutputBuckets: ob,
		HiddenSizeDim:    h,
		NumKingBuckets:   kb,
		MirrorKing:       true,
		V3L1Weights:      make([]int16, kb*InputSize*h),
		V3L1Biases:       make([]int16, h),
		V3L2Weights:      make([]int16, ob*2*h),
		V3L2Bias:         make([]int32, ob),
	}
	for i := range net.V3L1Weights {
		net.V3L1Weights[i] = int16(rng.Intn(255) - 127)
	}
	for i := range net.V3L1Biases {
		net.V3L1Biases[i] = int16(rng.Intn(129) - 64)
	}
	for i := range net.V3L2Weights {
		net.V3L2Weights[i] = int16(rng.Intn(129) - 64)
	}
	for i := range net.V3L2Bias {
		net.V3L2Bias[i] = int32(rng.Intn(4001) - 2000)
	}

	path := filepath.Join(t.TempDir(), "v3_512_8kb_8ob.nnue")
	if err := net.SaveFile(path); err != nil {
		t.Fatalf("SaveFile(v3) failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	wantSize := int64(ExpectedFileSizeV3(h, ob, kb))
	if info.Size() != wantSize {
		t.Fatalf("v3 file size = %d, want %d", info.Size(), wantSize)
	}

	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile(v3) failed: %v", err)
	}
	if loaded.Version != FormatVersion3 || loaded.HiddenSizeDim != h || loaded.NumKingBuckets != kb || !loaded.MirrorKing || loaded.NumOutputBuckets != ob {
		t.Fatalf("unexpected v3 metadata: %+v", struct {
			V      uint32
			H, O, K int
			M      bool
		}{loaded.Version, loaded.HiddenSizeDim, loaded.NumOutputBuckets, loaded.NumKingBuckets, loaded.MirrorKing})
	}

	// Verify incremental UpdateAddSubWithKings matches full RefreshWithKings
	var pieceBB [12]uint64
	pieceBB[0] = (1 << 12) // WP e2
	pieceBB[5] = (1 << 4)  // WK e1
	pieceBB[6] = (1 << 52) // BP e7
	pieceBB[11] = (1 << 60) // BK e8

	var base, inc, fresh Accumulator
	base.RefreshWithKings(loaded, pieceBB, 4, 60)
	inc.UpdateAddSubWithKings(&base, loaded, 0, 28, 0, 12, 4, 60)
	pieceBB[0] = (1 << 28)
	fresh.RefreshWithKings(loaded, pieceBB, 4, 60)
	if inc.Vals != fresh.Vals {
		t.Fatal("v3 UpdateAddSubWithKings mismatch vs RefreshWithKings")
	}

	// Verify eval matches scalar float64 reference across output buckets
	gotEval := loaded.EvaluateWithPieces(&fresh, 0, 4)
	bucket := OutputBucket(4, ob)
	var refSum int64
	baseL2 := bucket * 2 * h
	for i := 0; i < h; i++ {
		u := clampInt16(fresh.Vals[0][i])
		tVal := clampInt16(fresh.Vals[1][i])
		refSum += u*u*int64(loaded.V3L2Weights[baseL2+i]) + tVal*tVal*int64(loaded.V3L2Weights[baseL2+h+i])
	}
	wantEval := int((((refSum / QA) + int64(loaded.V3L2Bias[bucket])) * Scale) / (QA * QB))
	if gotEval != wantEval {
		t.Fatalf("v3 EvaluateWithPieces = %d, want %d", gotEval, wantEval)
	}

	// Verify NeedsKingRefresh detects mirror flip and bucket change
	if !loaded.NeedsKingRefresh(0, 4, 3) {
		t.Fatal("expected NeedsKingRefresh on e1->d1 horizontal mirror flip")
	}
	if !loaded.NeedsKingRefresh(0, 4, 6) {
		t.Fatal("expected NeedsKingRefresh on e1->g1 king bucket change")
	}
	if loaded.NeedsKingRefresh(0, 4, 4) {
		t.Fatal("unexpected NeedsKingRefresh for identical square")
	}
}
