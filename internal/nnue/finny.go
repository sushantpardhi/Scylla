package nnue

import "math/bits"

// FinnyEntry caches a materialized perspective accumulator and the piece bitboards
// it represents for a specific (perspective, mirror, kingBucket) slot.
type FinnyEntry struct {
	Vals   [MaxHiddenSize]int16
	Pieces [12]uint64
}

// FinnyTable caches materialized v3 accumulators per (perspective, mirror, kingBucket).
// When a king moves across a bucket or mirror boundary, only the differing pieces since
// the last visit to that slot need to be added/subtracted instead of all 32 pieces.
type FinnyTable struct {
	Entries [2][2 * MaxKingBuckets]FinnyEntry
	valid   [2][2 * MaxKingBuckets]bool
	net     *Network
}

func (ft *FinnyTable) Reset(net *Network) {
	ft.net = net
	ft.valid = [2][2 * MaxKingBuckets]bool{}
}

// RefreshPerspective writes the exact refreshed accumulator for perspective p (0=White, 1=Black)
// into dst using the Finny cache, updating only pieces that changed since the last cached state.
func (ft *FinnyTable) RefreshPerspective(dst *[MaxHiddenSize]int16, net *Network, p uint8, pieceBB [12]uint64, kingSq uint8) {
	if ft.net != net {
		ft.Reset(net)
	}
	h := net.effectiveHiddenSize()
	pKingSq := kingSq
	sqFlip := uint8(0)
	if p != 0 {
		pKingSq ^= 56
		sqFlip = 56
	}
	mirror := 0
	if net.MirrorKing && (pKingSq&7) >= 4 {
		mirror = 1
		sqFlip ^= 7
	}
	bucket := KingBucket(pKingSq, net.NumKingBuckets)
	slot := mirror*MaxKingBuckets + bucket
	bucketBase := bucket * InputSize

	entry := &ft.Entries[p][slot]
	if !ft.valid[p][slot] {
		copy(entry.Vals[:h], net.V3L1Biases[:h])
		entry.Pieces = [12]uint64{}
		ft.valid[p][slot] = true
	}

	w := net.V3L1Weights
	if h == MaxHiddenSize {
		dst512 := &entry.Vals
		for piece := uint8(0); piece < 12; piece++ {
			cur := pieceBB[piece]
			old := entry.Pieces[piece]
			if cur == old {
				continue
			}
			pPiece := piece
			if p != 0 {
				pPiece = flipPieceTable[piece]
			}
			featBase := bucketBase + int(pPiece)*64
			added := cur &^ old
			removed := old &^ cur
			for added != 0 {
				sq := uint8(bits.TrailingZeros64(added))
				added &= added - 1
				rowOff := (featBase + int(sq^sqFlip)) * MaxHiddenSize
				addFeature512(dst512, (*[MaxHiddenSize]int16)(w[rowOff:rowOff+MaxHiddenSize]))
			}
			for removed != 0 {
				sq := uint8(bits.TrailingZeros64(removed))
				removed &= removed - 1
				rowOff := (featBase + int(sq^sqFlip)) * MaxHiddenSize
				subFeature512(dst512, (*[MaxHiddenSize]int16)(w[rowOff:rowOff+MaxHiddenSize]))
			}
			entry.Pieces[piece] = cur
		}
		*dst = entry.Vals
		return
	}

	dst0 := (*[HiddenSize]int16)(entry.Vals[0:HiddenSize])
	for piece := uint8(0); piece < 12; piece++ {
		cur := pieceBB[piece]
		old := entry.Pieces[piece]
		if cur == old {
			continue
		}
		pPiece := piece
		if p != 0 {
			pPiece = flipPieceTable[piece]
		}
		featBase := bucketBase + int(pPiece)*64
		added := cur &^ old
		removed := old &^ cur
		for added != 0 {
			sq := uint8(bits.TrailingZeros64(added))
			added &= added - 1
			rowOff := (featBase + int(sq^sqFlip)) * HiddenSize
			addFeature256(dst0, (*[HiddenSize]int16)(w[rowOff:rowOff+HiddenSize]))
		}
		for removed != 0 {
			sq := uint8(bits.TrailingZeros64(removed))
			removed &= removed - 1
			rowOff := (featBase + int(sq^sqFlip)) * HiddenSize
			subFeature256(dst0, (*[HiddenSize]int16)(w[rowOff:rowOff+HiddenSize]))
		}
		entry.Pieces[piece] = cur
	}
	copy(dst[:HiddenSize], entry.Vals[:HiddenSize])
}

func perspectiveParams(p, kingSq uint8, numKingBuckets int, mirrorKing bool) (bucketBase int, sqFlip uint8) {
	pKingSq := kingSq
	if p != 0 {
		pKingSq ^= 56
		sqFlip = 56
	}
	if mirrorKing && (pKingSq&7) >= 4 {
		sqFlip ^= 7
	}
	bucketBase = KingBucket(pKingSq, numKingBuckets) * InputSize
	return bucketBase, sqFlip
}

func featIdxFast(bucketBase int, sqFlip, p, piece, sq uint8) int {
	if p != 0 {
		piece = flipPieceTable[piece]
	}
	return bucketBase + int(piece)*64 + int(sq^sqFlip)
}

// UpdatePerspectiveAddSub incrementally updates a single perspective p for v3 nets.
func (a *Accumulator) UpdatePerspectiveAddSub(src *Accumulator, net *Network, p, addP, addSq, subP, subSq, kingSq uint8) {
	h := net.effectiveHiddenSize()
	bucketBase, sqFlip := perspectiveParams(p, kingSq, net.NumKingBuckets, net.MirrorKing)
	addOff := featIdxFast(bucketBase, sqFlip, p, addP, addSq) * h
	subOff := featIdxFast(bucketBase, sqFlip, p, subP, subSq) * h
	w := net.V3L1Weights
	if h == MaxHiddenSize {
		addSub512(
			&a.Vals[p],
			&src.Vals[p],
			(*[MaxHiddenSize]int16)(w[addOff:addOff+MaxHiddenSize]),
			(*[MaxHiddenSize]int16)(w[subOff:subOff+MaxHiddenSize]),
		)
		return
	}
	addSub256(
		(*[HiddenSize]int16)(a.Vals[p][0:HiddenSize]),
		(*[HiddenSize]int16)(src.Vals[p][0:HiddenSize]),
		(*[HiddenSize]int16)(w[addOff:addOff+HiddenSize]),
		(*[HiddenSize]int16)(w[subOff:subOff+HiddenSize]),
	)
}

// UpdatePerspectiveAddSubSub incrementally updates a single perspective p for v3 nets.
func (a *Accumulator) UpdatePerspectiveAddSubSub(src *Accumulator, net *Network, p, addP, addSq, sub1P, sub1Sq, sub2P, sub2Sq, kingSq uint8) {
	h := net.effectiveHiddenSize()
	bucketBase, sqFlip := perspectiveParams(p, kingSq, net.NumKingBuckets, net.MirrorKing)
	addOff := featIdxFast(bucketBase, sqFlip, p, addP, addSq) * h
	sub1Off := featIdxFast(bucketBase, sqFlip, p, sub1P, sub1Sq) * h
	sub2Off := featIdxFast(bucketBase, sqFlip, p, sub2P, sub2Sq) * h
	w := net.V3L1Weights
	if h == MaxHiddenSize {
		addSubSub512(
			&a.Vals[p],
			&src.Vals[p],
			(*[MaxHiddenSize]int16)(w[addOff:addOff+MaxHiddenSize]),
			(*[MaxHiddenSize]int16)(w[sub1Off:sub1Off+MaxHiddenSize]),
			(*[MaxHiddenSize]int16)(w[sub2Off:sub2Off+MaxHiddenSize]),
		)
		return
	}
	addSubSub256(
		(*[HiddenSize]int16)(a.Vals[p][0:HiddenSize]),
		(*[HiddenSize]int16)(src.Vals[p][0:HiddenSize]),
		(*[HiddenSize]int16)(w[addOff:addOff+HiddenSize]),
		(*[HiddenSize]int16)(w[sub1Off:sub1Off+HiddenSize]),
		(*[HiddenSize]int16)(w[sub2Off:sub2Off+HiddenSize]),
	)
}

// UpdatePerspectiveAddAddSubSub incrementally updates a single perspective p for v3 nets.
func (a *Accumulator) UpdatePerspectiveAddAddSubSub(src *Accumulator, net *Network, p, add1P, add1Sq, add2P, add2Sq, sub1P, sub1Sq, sub2P, sub2Sq, kingSq uint8) {
	h := net.effectiveHiddenSize()
	bucketBase, sqFlip := perspectiveParams(p, kingSq, net.NumKingBuckets, net.MirrorKing)
	add1Off := featIdxFast(bucketBase, sqFlip, p, add1P, add1Sq) * h
	add2Off := featIdxFast(bucketBase, sqFlip, p, add2P, add2Sq) * h
	sub1Off := featIdxFast(bucketBase, sqFlip, p, sub1P, sub1Sq) * h
	sub2Off := featIdxFast(bucketBase, sqFlip, p, sub2P, sub2Sq) * h
	w := net.V3L1Weights
	if h == MaxHiddenSize {
		addAddSubSub512(
			&a.Vals[p],
			&src.Vals[p],
			(*[MaxHiddenSize]int16)(w[add1Off:add1Off+MaxHiddenSize]),
			(*[MaxHiddenSize]int16)(w[add2Off:add2Off+MaxHiddenSize]),
			(*[MaxHiddenSize]int16)(w[sub1Off:sub1Off+MaxHiddenSize]),
			(*[MaxHiddenSize]int16)(w[sub2Off:sub2Off+MaxHiddenSize]),
		)
		return
	}
	addAddSubSub256(
		(*[HiddenSize]int16)(a.Vals[p][0:HiddenSize]),
		(*[HiddenSize]int16)(src.Vals[p][0:HiddenSize]),
		(*[HiddenSize]int16)(w[add1Off:add1Off+HiddenSize]),
		(*[HiddenSize]int16)(w[add2Off:add2Off+HiddenSize]),
		(*[HiddenSize]int16)(w[sub1Off:sub1Off+HiddenSize]),
		(*[HiddenSize]int16)(w[sub2Off:sub2Off+HiddenSize]),
	)
}
