package nnue

import "math/bits"

const (
	InputSize       = 768    // 12 pieces * 64 squares
	HiddenSize      = 256    // Base SIMD chunk & v1/v2 neurons per perspective
	MaxHiddenSize   = 512    // Maximum supported L1 neurons per perspective (v3)
	OutputBuckets   = 8      // Material-count output buckets (v2+)
	MaxKingBuckets  = 8      // Maximum supported king buckets (v3)
	QA              = 255    // Layer 1 weight & activation clamp scale (int16)
	QB              = 64     // Layer 2 weight quantization scale (int16)
	Scale           = 400    // Output centipawn scaling constant
	FormatVersion   = uint32(1)
	FormatVersion2  = uint32(2)
	FormatVersion3  = uint32(3)
	HeaderSize      = 32
	HeaderSizeV2    = 36
	HeaderSizeV3    = 44
	FlagMirrorKing  = uint32(1)
	ExactFileSize   = 394788 // 32 + (768*256*2) + (256*2) + (512*2) + 4
	ExactFileSizeV2 = 401988 // 36 + (768*256*2) + (256*2) + (8*512*2) + (8*4)
)

var MagicHeader = [8]byte{'S', 'C', 'Y', 'L', 'L', 'A', 'N', 'N'}

// Accumulator stores pre-activation quantized Layer 1 sums for White (index 0) and Black (index 1).
// Embedded inside board.StateInfo/AccStack so UnmakeMove restores it in O(1) via stack pointer decrement.
// v1/v2 nets use Vals[p][:256]; v3 nets use Vals[p][:net.HiddenSizeDim] (256 or 512).
type Accumulator struct {
	Vals     [2][MaxHiddenSize]int16
	Computed bool
}

var flipPieceTable = [12]uint8{6, 7, 8, 9, 10, 11, 0, 1, 2, 3, 4, 5}

// KingBucketTable8 maps a perspective-relative king square (ranks 1..8, files a..h)
// to one of 8 horizontally symmetric king buckets.
var KingBucketTable8 = [64]int{
	0, 1, 2, 3, 3, 2, 1, 0, // Rank 1
	4, 4, 5, 5, 5, 5, 4, 4, // Rank 2
	6, 6, 6, 6, 6, 6, 6, 6, // Rank 3
	6, 6, 6, 6, 6, 6, 6, 6, // Rank 4
	7, 7, 7, 7, 7, 7, 7, 7, // Rank 5
	7, 7, 7, 7, 7, 7, 7, 7, // Rank 6
	7, 7, 7, 7, 7, 7, 7, 7, // Rank 7
	7, 7, 7, 7, 7, 7, 7, 7, // Rank 8
}

// KingBucketTable4 maps a perspective-relative king square to one of 4 symmetric buckets.
var KingBucketTable4 = [64]int{
	0, 0, 1, 1, 1, 1, 0, 0, // Rank 1
	0, 0, 1, 1, 1, 1, 0, 0, // Rank 2
	2, 2, 2, 2, 2, 2, 2, 2, // Rank 3
	2, 2, 2, 2, 2, 2, 2, 2, // Rank 4
	3, 3, 3, 3, 3, 3, 3, 3, // Rank 5
	3, 3, 3, 3, 3, 3, 3, 3, // Rank 6
	3, 3, 3, 3, 3, 3, 3, 3, // Rank 7
	3, 3, 3, 3, 3, 3, 3, 3, // Rank 8
}

func KingBucket(pKingSq uint8, numKingBuckets int) int {
	switch numKingBuckets {
	case 8:
		return KingBucketTable8[pKingSq&63]
	case 4:
		return KingBucketTable4[pKingSq&63]
	default:
		return 0
	}
}

func FeatureIndex(perspective uint8, piece uint8, sq uint8) int {
	if perspective == 0 {
		return int(piece)*64 + int(sq)
	}
	return int(flipPieceTable[piece])*64 + int(sq^56)
}

func FeatureIndexKingBucket(perspective, piece, sq, kingSq uint8, numKingBuckets int, mirrorKing bool) int {
	pKingSq := kingSq
	pSq := sq
	pPiece := piece
	if perspective != 0 {
		pKingSq ^= 56
		pSq ^= 56
		pPiece = flipPieceTable[piece]
	}
	if mirrorKing && (pKingSq&7) >= 4 {
		pSq ^= 7
	}
	bucket := KingBucket(pKingSq, numKingBuckets)
	return bucket*InputSize + int(pPiece)*64 + int(pSq)
}

func (a *Accumulator) Refresh(net *Network, pieceBB [12]uint64) {
	if net.Version == FormatVersion3 {
		wKingSq := uint8(bits.TrailingZeros64(pieceBB[5]))
		bKingSq := uint8(bits.TrailingZeros64(pieceBB[11]))
		a.RefreshWithKings(net, pieceBB, wKingSq, bKingSq)
		return
	}
	copy(a.Vals[0][:HiddenSize], net.L1Biases[:])
	copy(a.Vals[1][:HiddenSize], net.L1Biases[:])
	for piece := uint8(0); piece < 12; piece++ {
		bb := pieceBB[piece]
		for bb != 0 {
			sq := uint8(bits.TrailingZeros64(bb))
			bb &= bb - 1
			a.AddFeature(net, piece, sq)
		}
	}
	a.Computed = true
}

func (a *Accumulator) RefreshWithKings(net *Network, pieceBB [12]uint64, wKingSq, bKingSq uint8) {
	h := net.effectiveHiddenSize()
	copy(a.Vals[0][:h], net.V3L1Biases[:h])
	copy(a.Vals[1][:h], net.V3L1Biases[:h])
	kings := [2]uint8{wKingSq, bKingSq}
	for piece := uint8(0); piece < 12; piece++ {
		bb := pieceBB[piece]
		for bb != 0 {
			sq := uint8(bits.TrailingZeros64(bb))
			bb &= bb - 1
			for p := uint8(0); p < 2; p++ {
				feat := FeatureIndexKingBucket(p, piece, sq, kings[p], net.NumKingBuckets, net.MirrorKing)
				row := net.V3L1Weights[feat*h : (feat+1)*h]
				for off := 0; off < h; off += HiddenSize {
					addFeature256(
						(*[HiddenSize]int16)(a.Vals[p][off:off+HiddenSize]),
						(*[HiddenSize]int16)(row[off:off+HiddenSize]),
					)
				}
			}
		}
	}
	a.Computed = true
}

func (a *Accumulator) CopyFrom(src *Accumulator) {
	*a = *src
}

func (a *Accumulator) CopyFromWidth(src *Accumulator, hiddenSize int) {
	if hiddenSize == HiddenSize {
		copy(a.Vals[0][:HiddenSize], src.Vals[0][:HiddenSize])
		copy(a.Vals[1][:HiddenSize], src.Vals[1][:HiddenSize])
		a.Computed = src.Computed
		return
	}
	*a = *src
}

func (a *Accumulator) AddFeature(net *Network, piece uint8, sq uint8) {
	addFeature256((*([HiddenSize]int16))(a.Vals[0][:HiddenSize]), &net.L1Weights[FeatureIndex(0, piece, sq)])
	addFeature256((*([HiddenSize]int16))(a.Vals[1][:HiddenSize]), &net.L1Weights[FeatureIndex(1, piece, sq)])
}

func (a *Accumulator) SubFeature(net *Network, piece uint8, sq uint8) {
	for p := uint8(0); p < 2; p++ {
		row := &net.L1Weights[FeatureIndex(p, piece, sq)]
		acc := &a.Vals[p]
		for i := 0; i < HiddenSize; i++ {
			acc[i] -= row[i]
		}
	}
}

func (a *Accumulator) UpdateAddSub(src *Accumulator, net *Network, addPiece, addSq, subPiece, subSq uint8) {
	if net.Version == FormatVersion3 {
		if net.NumKingBuckets > 1 || net.MirrorKing {
			panic("nnue: UpdateAddSub requires UpdateAddSubWithKings on king-bucketed/mirrored v3 networks")
		}
		h := net.effectiveHiddenSize()
		for p := uint8(0); p < 2; p++ {
			addF := FeatureIndexKingBucket(p, addPiece, addSq, 0, 1, false)
			subF := FeatureIndexKingBucket(p, subPiece, subSq, 0, 1, false)
			for off := 0; off < h; off += HiddenSize {
				addSub256(
					(*[HiddenSize]int16)(a.Vals[p][off:off+HiddenSize]),
					(*[HiddenSize]int16)(src.Vals[p][off:off+HiddenSize]),
					(*[HiddenSize]int16)(net.V3L1Weights[addF*h+off:addF*h+off+HiddenSize]),
					(*[HiddenSize]int16)(net.V3L1Weights[subF*h+off:subF*h+off+HiddenSize]),
				)
			}
		}
		a.Computed = true
		return
	}
	for p := uint8(0); p < 2; p++ {
		addSub256(
			(*[HiddenSize]int16)(a.Vals[p][:HiddenSize]),
			(*[HiddenSize]int16)(src.Vals[p][:HiddenSize]),
			&net.L1Weights[FeatureIndex(p, addPiece, addSq)],
			&net.L1Weights[FeatureIndex(p, subPiece, subSq)],
		)
	}
	a.Computed = true
}

func (a *Accumulator) UpdateAddSubWithKings(src *Accumulator, net *Network, addPiece, addSq, subPiece, subSq, wKingSq, bKingSq uint8) {
	a.UpdatePerspectiveAddSub(src, net, 0, addPiece, addSq, subPiece, subSq, wKingSq)
	a.UpdatePerspectiveAddSub(src, net, 1, addPiece, addSq, subPiece, subSq, bKingSq)
	a.Computed = true
}

func (a *Accumulator) UpdateAddSubSub(src *Accumulator, net *Network, addPiece, addSq, sub1Piece, sub1Sq, sub2Piece, sub2Sq uint8) {
	if net.Version == FormatVersion3 {
		if net.NumKingBuckets > 1 || net.MirrorKing {
			panic("nnue: UpdateAddSubSub requires UpdateAddSubSubWithKings on king-bucketed/mirrored v3 networks")
		}
		a.UpdateAddSubSubWithKings(src, net, addPiece, addSq, sub1Piece, sub1Sq, sub2Piece, sub2Sq, 0, 0)
		return
	}
	for p := uint8(0); p < 2; p++ {
		addSubSub256(
			(*[HiddenSize]int16)(a.Vals[p][:HiddenSize]),
			(*[HiddenSize]int16)(src.Vals[p][:HiddenSize]),
			&net.L1Weights[FeatureIndex(p, addPiece, addSq)],
			&net.L1Weights[FeatureIndex(p, sub1Piece, sub1Sq)],
			&net.L1Weights[FeatureIndex(p, sub2Piece, sub2Sq)],
		)
	}
	a.Computed = true
}

func (a *Accumulator) UpdateAddSubSubWithKings(src *Accumulator, net *Network, addPiece, addSq, sub1Piece, sub1Sq, sub2Piece, sub2Sq, wKingSq, bKingSq uint8) {
	a.UpdatePerspectiveAddSubSub(src, net, 0, addPiece, addSq, sub1Piece, sub1Sq, sub2Piece, sub2Sq, wKingSq)
	a.UpdatePerspectiveAddSubSub(src, net, 1, addPiece, addSq, sub1Piece, sub1Sq, sub2Piece, sub2Sq, bKingSq)
	a.Computed = true
}

func (a *Accumulator) UpdateAddAddSubSub(src *Accumulator, net *Network, add1P, add1Sq, add2P, add2Sq, sub1P, sub1Sq, sub2P, sub2Sq uint8) {
	if net.Version == FormatVersion3 {
		if net.NumKingBuckets > 1 || net.MirrorKing {
			panic("nnue: UpdateAddAddSubSub requires UpdateAddAddSubSubWithKings on king-bucketed/mirrored v3 networks")
		}
		a.UpdateAddAddSubSubWithKings(src, net, add1P, add1Sq, add2P, add2Sq, sub1P, sub1Sq, sub2P, sub2Sq, 0, 0)
		return
	}
	for p := uint8(0); p < 2; p++ {
		addAddSubSub256(
			(*[HiddenSize]int16)(a.Vals[p][:HiddenSize]),
			(*[HiddenSize]int16)(src.Vals[p][:HiddenSize]),
			&net.L1Weights[FeatureIndex(p, add1P, add1Sq)],
			&net.L1Weights[FeatureIndex(p, add2P, add2Sq)],
			&net.L1Weights[FeatureIndex(p, sub1P, sub1Sq)],
			&net.L1Weights[FeatureIndex(p, sub2P, sub2Sq)],
		)
	}
	a.Computed = true
}

func (a *Accumulator) UpdateAddAddSubSubWithKings(src *Accumulator, net *Network, add1P, add1Sq, add2P, add2Sq, sub1P, sub1Sq, sub2P, sub2Sq, wKingSq, bKingSq uint8) {
	a.UpdatePerspectiveAddAddSubSub(src, net, 0, add1P, add1Sq, add2P, add2Sq, sub1P, sub1Sq, sub2P, sub2Sq, wKingSq)
	a.UpdatePerspectiveAddAddSubSub(src, net, 1, add1P, add1Sq, add2P, add2Sq, sub1P, sub1Sq, sub2P, sub2Sq, bKingSq)
	a.Computed = true
}
