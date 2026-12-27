package board_test

import (
	"math/rand"
	"testing"

	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
	"github.com/sushantpardhi/scylla/internal/nnue"
)

func newRandomV3TestNet(seed int64) *nnue.Network {
	rng := rand.New(rand.NewSource(seed))
	const (
		hiddenSize    = 512
		kingBuckets   = 8
		outputBuckets = 8
	)
	net := &nnue.Network{
		Version:          nnue.FormatVersion3,
		HiddenSizeDim:    hiddenSize,
		NumKingBuckets:   kingBuckets,
		NumOutputBuckets: outputBuckets,
		MirrorKing:       true,
		V3L1Weights:      make([]int16, kingBuckets*nnue.InputSize*hiddenSize),
		V3L1Biases:       make([]int16, hiddenSize),
		V3L2Weights:      make([]int16, outputBuckets*2*hiddenSize),
		V3L2Bias:         make([]int32, outputBuckets),
	}
	for i := range net.V3L1Weights {
		net.V3L1Weights[i] = int16(rng.Intn(511) - 255)
	}
	for i := range net.V3L1Biases {
		net.V3L1Biases[i] = int16(rng.Intn(511) - 255)
	}
	for i := range net.V3L2Weights {
		net.V3L2Weights[i] = int16(rng.Intn(255) - 127)
	}
	for i := range net.V3L2Bias {
		net.V3L2Bias[i] = int32(rng.Intn(32641) - 16320)
	}
	return net
}

func assertAccMatchesScratch(t *testing.T, pos *board.Position, net *nnue.Network, label string) {
	t.Helper()
	got := pos.EnsureAcc()
	var want nnue.Accumulator
	want.RefreshWithKings(net, pos.RawPieceBitboards(), uint8(pos.KingSquare(board.White)), uint8(pos.KingSquare(board.Black)))
	if got.Vals != want.Vals {
		t.Fatalf("%s: accumulator mismatch vs RefreshWithKings", label)
	}
}

func TestFinnyAndIncrementalV3Parity(t *testing.T) {
	net, err := nnue.LoadFile("../../nets/scylla-v3-gen2.1.nnue")
	if err != nil {
		net = newRandomV3TestNet(12345)
	}

	fens := []string{
		board.StartFEN,
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1", // Kiwipete (castling + captures + ep)
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",                             // Endgame king moves across buckets/mirror
		"rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8",             // Promotions + captures + king moves
	}

	rng := rand.New(rand.NewSource(42))
	checked := 0

	for _, fen := range fens {
		var pos board.Position
		if err := pos.LoadFEN(fen); err != nil {
			t.Fatalf("LoadFEN(%q): %v", fen, err)
		}
		pos.AttachNNUE(net, true)

		// Exercise null-move accumulator preservation before random walks.
		pos.MakeNullMove()
		assertAccMatchesScratch(t, &pos, net, "FEN="+fen+" after MakeNullMove")
		checked++
		pos.UnmakeNullMove()
		assertAccMatchesScratch(t, &pos, net, "FEN="+fen+" after UnmakeNullMove")
		checked++

		// Exercise every legal root move (covers O-O, O-O-O, captures, promotions, king moves).
		var rootML board.MoveList
		movegen.GenerateAll(&pos, &rootML)
		for i := 0; i < rootML.Count; i++ {
			m := rootML.Moves[i]
			if !pos.MakeMove(m) {
				continue
			}
			assertAccMatchesScratch(t, &pos, net, "FEN="+fen+" root move="+m.UCI())
			checked++
			pos.UnmakeMove(m)
		}

		var moves []board.Move
		for ply := 0; ply < 80; ply++ {
			var ml board.MoveList
			movegen.GenerateAll(&pos, &ml)
			var legal []board.Move
			for i := 0; i < ml.Count; i++ {
				if pos.MakeMove(ml.Moves[i]) {
					legal = append(legal, ml.Moves[i])
					pos.UnmakeMove(ml.Moves[i])
				}
			}
			if len(legal) == 0 {
				break
			}
			m := legal[rng.Intn(len(legal))]
			if !pos.MakeMove(m) {
				t.Fatalf("illegal move selected: %v", m)
			}
			moves = append(moves, m)

			// Intentionally skip EnsureAcc on some plies to exercise multi-ply lazy refresh!
			if ply%2 == 0 || m.MovedPiece().Type() == board.King {
				got := pos.EnsureAcc()
				var want nnue.Accumulator
				want.RefreshWithKings(net, pos.RawPieceBitboards(), uint8(pos.KingSquare(board.White)), uint8(pos.KingSquare(board.Black)))
				if got.Vals != want.Vals {
					t.Fatalf("FEN=%s ply=%d move=%v: accumulator mismatch vs RefreshWithKings", fen, ply, m)
				}
				checked++
			}
		}

		// Also test unmaking and taking alternate branches (sibling refresh case!)
		for len(moves) > 0 {
			m := moves[len(moves)-1]
			moves = moves[:len(moves)-1]
			pos.UnmakeMove(m)
		}

		var ml board.MoveList
		movegen.GenerateAll(&pos, &ml)
		for i := 0; i < ml.Count; i++ {
			if !pos.MakeMove(ml.Moves[i]) {
				continue
			}
			var ml2 board.MoveList
			movegen.GenerateAll(&pos, &ml2)
			for j := 0; j < ml2.Count && j < 5; j++ {
				if !pos.MakeMove(ml2.Moves[j]) {
					continue
				}
				got := pos.EnsureAcc()
				var want nnue.Accumulator
				want.RefreshWithKings(net, pos.RawPieceBitboards(), uint8(pos.KingSquare(board.White)), uint8(pos.KingSquare(board.Black)))
				if got.Vals != want.Vals {
					t.Fatalf("FEN=%s sibling branch (%v -> %v): accumulator mismatch", fen, ml.Moves[i], ml2.Moves[j])
				}
				checked++
				pos.UnmakeMove(ml2.Moves[j])
			}
			pos.UnmakeMove(ml.Moves[i])
		}
	}

	t.Logf("Verified %d positions bit-for-bit against RefreshWithKings", checked)
}
