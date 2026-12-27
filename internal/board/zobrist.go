package board

const ZobristSeed uint64 = 0x5343594C4C415F5A

var (
	ZobristPiece    [12][64]uint64
	ZobristCastling [16]uint64
	ZobristEP       [8]uint64
	ZobristSide     uint64
)

func nextSplitMix64(state *uint64) uint64 {
	*state += 0x9E3779B97F4A7C15
	z := *state
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}

func init() {
	seed := ZobristSeed
	for p := 0; p < 12; p++ {
		for sq := 0; sq < 64; sq++ {
			ZobristPiece[p][sq] = nextSplitMix64(&seed)
		}
	}
	for c := 0; c < 16; c++ {
		ZobristCastling[c] = nextSplitMix64(&seed)
	}
	for f := 0; f < 8; f++ {
		ZobristEP[f] = nextSplitMix64(&seed)
	}
	ZobristSide = nextSplitMix64(&seed)
}
