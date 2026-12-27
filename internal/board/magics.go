package board

import "math/bits"

const MagicSeed uint64 = 0x5343594C4C415F31

type MagicEntry struct {
	Mask   Bitboard
	Magic  uint64
	Offset uint32
	Shift  uint8
}

const (
	RookAttackTableSize   = 102400
	BishopAttackTableSize = 5248
)

var (
	RookMagics    [64]MagicEntry
	BishopMagics  [64]MagicEntry
	RookAttacks   [RookAttackTableSize]Bitboard
	BishopAttacks [BishopAttackTableSize]Bitboard
)

var (
	rookDirs   = [4][2]int{{0, 1}, {0, -1}, {1, 0}, {-1, 0}}
	bishopDirs = [4][2]int{{1, 1}, {1, -1}, {-1, 1}, {-1, -1}}
)

func rookMask(sq Square) Bitboard {
	f := sq.File()
	r := sq.Rank()
	var mask Bitboard
	for r2 := 1; r2 <= 6; r2++ {
		if r2 != r {
			mask |= SquareBB(MakeSquare(f, r2))
		}
	}
	for f2 := 1; f2 <= 6; f2++ {
		if f2 != f {
			mask |= SquareBB(MakeSquare(f2, r))
		}
	}
	return mask
}

func bishopMask(sq Square) Bitboard {
	f := sq.File()
	r := sq.Rank()
	var mask Bitboard
	for _, d := range bishopDirs {
		nf := f + d[0]
		nr := r + d[1]
		for nf >= 1 && nf <= 6 && nr >= 1 && nr <= 6 {
			mask |= SquareBB(MakeSquare(nf, nr))
			nf += d[0]
			nr += d[1]
		}
	}
	return mask
}

func sliderRayAttacks(sq Square, occ Bitboard, isRook bool) Bitboard {
	dirs := bishopDirs
	if isRook {
		dirs = rookDirs
	}
	f := sq.File()
	r := sq.Rank()
	var attacks Bitboard
	for _, d := range dirs {
		nf := f + d[0]
		nr := r + d[1]
		for nf >= 0 && nf < 8 && nr >= 0 && nr < 8 {
			target := MakeSquare(nf, nr)
			attacks |= SquareBB(target)
			if occ.Has(target) {
				break
			}
			nf += d[0]
			nr += d[1]
		}
	}
	return attacks
}

func findMagic(
	sq Square,
	isRook bool,
	seed *uint64,
	occList *[4096]Bitboard,
	atkList *[4096]Bitboard,
	used *[4096]uint32,
	epoch *uint32,
	table []Bitboard,
) MagicEntry {
	var mask Bitboard
	if isRook {
		mask = rookMask(sq)
	} else {
		mask = bishopMask(sq)
	}
	bitsCount := mask.Count()
	shift := uint8(64 - bitsCount)
	numSubsets := 1 << bitsCount

	sub := Bitboard(0)
	for i := 0; i < numSubsets; i++ {
		occList[i] = sub
		atkList[i] = sliderRayAttacks(sq, sub, isRook)
		sub = (sub - mask) & mask
	}

	for {
		cand := nextSplitMix64(seed) & nextSplitMix64(seed) & nextSplitMix64(seed)
		if bits.OnesCount64((uint64(mask)*cand)&0xFF00000000000000) < 6 {
			continue
		}
		*epoch++
		curEpoch := *epoch
		ok := true
		for i := 0; i < numSubsets; i++ {
			idx := (uint64(occList[i]) * cand) >> shift
			if used[idx] != curEpoch {
				used[idx] = curEpoch
				table[idx] = atkList[i]
			} else if table[idx] != atkList[i] {
				ok = false
				break
			}
		}
		if ok {
			return MagicEntry{
				Mask:  mask,
				Magic: cand,
				Shift: shift,
			}
		}
	}
}

func init() {
	seed := MagicSeed
	var occList [4096]Bitboard
	var atkList [4096]Bitboard
	var used [4096]uint32
	var epoch uint32

	var rookOff uint32
	for sq := Square(0); sq < NoSquare; sq++ {
		bitsCount := rookMask(sq).Count()
		sz := uint32(1) << bitsCount
		entry := findMagic(sq, true, &seed, &occList, &atkList, &used, &epoch, RookAttacks[rookOff:rookOff+sz])
		entry.Offset = rookOff
		RookMagics[sq] = entry
		rookOff += sz
	}
	var bishopOff uint32
	for sq := Square(0); sq < NoSquare; sq++ {
		bitsCount := bishopMask(sq).Count()
		sz := uint32(1) << bitsCount
		entry := findMagic(sq, false, &seed, &occList, &atkList, &used, &epoch, BishopAttacks[bishopOff:bishopOff+sz])
		entry.Offset = bishopOff
		BishopMagics[sq] = entry
		bishopOff += sz
	}
}

func GetRookAttacks(sq Square, occ Bitboard) Bitboard {
	m := &RookMagics[sq&63]
	return RookAttacks[m.Offset+uint32((uint64(occ&m.Mask)*m.Magic)>>m.Shift)]
}

func GetBishopAttacks(sq Square, occ Bitboard) Bitboard {
	m := &BishopMagics[sq&63]
	return BishopAttacks[m.Offset+uint32((uint64(occ&m.Mask)*m.Magic)>>m.Shift)]
}

func GetQueenAttacks(sq Square, occ Bitboard) Bitboard {
	return GetRookAttacks(sq, occ) | GetBishopAttacks(sq, occ)
}
