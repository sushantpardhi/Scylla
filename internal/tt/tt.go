package tt

import (
	"math/bits"
	"sync/atomic"
	"unsafe"

	"github.com/sushantpardhi/scylla/internal/board"
)

type Bound uint8

const (
	BoundNone  Bound = 0
	BoundUpper Bound = 1 // Fail-low (<= alpha)
	BoundLower Bound = 2 // Fail-high (>= beta)
	BoundExact Bound = 3 // PV exact score
)

const (
	ScoreMate         = 31000
	MaxPly            = 128
	ScoreMateInMaxPly = ScoreMate - MaxPly // 30872
)

type TTEntry struct {
	Move16     uint16
	Score      int
	StaticEval int
	Depth      int
	Bound      Bound
	Age        uint8
}

type ttSlot struct {
	key  atomic.Uint64 // stores hash ^ data
	data atomic.Uint64 // packed 64-bit payload
}

type ttPlainSlot struct {
	key  uint64
	data uint64
}

const bucketSize = 4

type Table struct {
	entries        []ttSlot
	plainEntries   []ttPlainSlot
	singleThreaded bool
	mask           uint64
	bucketMask     uint64
	age            atomic.Uint32
	plainAge       uint32
}

func calcNumSlots(sizeMB int) uint64 {
	if sizeMB <= 0 {
		return 1
	}
	maxSlots := (uint64(sizeMB) * 1024 * 1024) / 16
	if maxSlots == 0 {
		return 1
	}
	return uint64(1) << (bits.Len64(maxSlots) - 1)
}

func calcBucketMask(numSlots uint64) uint64 {
	if numSlots < bucketSize {
		return 0
	}
	return (numSlots / bucketSize) - 1
}

func NewTable(sizeMB int) *Table {
	return NewTableWithMode(sizeMB, false)
}

func NewTableWithMode(sizeMB int, singleThreaded bool) *Table {
	numSlots := calcNumSlots(sizeMB)
	t := &Table{
		singleThreaded: singleThreaded,
		mask:           numSlots - 1,
		bucketMask:     calcBucketMask(numSlots),
	}
	if singleThreaded {
		t.plainEntries = make([]ttPlainSlot, numSlots)
	} else {
		t.entries = make([]ttSlot, numSlots)
	}
	return t
}

func (t *Table) SetSingleThreaded(enabled bool) {
	if t.singleThreaded == enabled {
		return
	}
	numSlots := uint64(len(t.entries))
	if numSlots == 0 {
		numSlots = uint64(len(t.plainEntries))
	}
	t.singleThreaded = enabled
	if enabled {
		t.plainEntries = make([]ttPlainSlot, numSlots)
		t.entries = nil
		t.plainAge = 0
	} else {
		t.entries = make([]ttSlot, numSlots)
		t.plainEntries = nil
		t.age.Store(0)
	}
}

func (t *Table) Resize(sizeMB int) {
	numSlots := calcNumSlots(sizeMB)
	if t.singleThreaded {
		t.plainEntries = make([]ttPlainSlot, numSlots)
		t.entries = nil
		t.plainAge = 0
	} else {
		t.entries = make([]ttSlot, numSlots)
		t.plainEntries = nil
		t.age.Store(0)
	}
	t.mask = numSlots - 1
	t.bucketMask = calcBucketMask(numSlots)
}

func (t *Table) Clear() {
	if t.singleThreaded {
		clear(t.plainEntries)
		t.plainAge = 0
		return
	}
	for i := range t.entries {
		t.entries[i].key.Store(0)
		t.entries[i].data.Store(0)
	}
	t.age.Store(0)
}

func (t *Table) NewSearch() {
	if t.singleThreaded {
		t.plainAge++
		return
	}
	t.age.Add(1)
}

func packData(move16 uint16, score int16, staticEval int16, depth int8, bound Bound, age uint8) uint64 {
	return uint64(move16) |
		(uint64(uint16(score)) << 16) |
		(uint64(uint16(staticEval)) << 32) |
		(uint64(uint8(depth)) << 48) |
		(uint64(bound&0x03) << 56) |
		(uint64(age&0x3F) << 58)
}

// Prefetch issues a non-blocking cache-line prefetch hint for hash's TT bucket.
func (t *Table) Prefetch(hash uint64) {
	if t.singleThreaded {
		if len(t.plainEntries) >= bucketSize {
			base := int((hash & t.bucketMask) * bucketSize)
			prefetch(unsafe.Pointer(&t.plainEntries[base]))
		}
		return
	}
	if len(t.entries) >= bucketSize {
		base := int((hash & t.bucketMask) * bucketSize)
		prefetch(unsafe.Pointer(&t.entries[base]))
	}
}

func (t *Table) Probe(hash uint64, ply int) (TTEntry, bool) {
	if t.singleThreaded {
		n := len(t.plainEntries)
		base := int((hash & t.bucketMask) * bucketSize)
		ways := bucketSize
		if n < bucketSize {
			base = 0
			ways = n
		}
		for i := 0; i < ways; i++ {
			slot := &t.plainEntries[base+i]
			data := slot.data
			if data == 0 {
				break
			}
			if (slot.key ^ data) == hash {
				return TTEntry{
					Move16:     uint16(data),
					Score:      ScoreFromTT(int16(uint16(data>>16)), ply),
					StaticEval: int(int16(uint16(data >> 32))),
					Depth:      int(int8(uint8(data >> 48))),
					Bound:      Bound((data >> 56) & 0x03),
					Age:        uint8((data >> 58) & 0x3F),
				}, true
			}
		}
		return TTEntry{}, false
	}

	n := len(t.entries)
	base := int((hash & t.bucketMask) * bucketSize)
	ways := bucketSize
	if n < bucketSize {
		base = 0
		ways = n
	}
	for i := 0; i < ways; i++ {
		slot := &t.entries[base+i]
		data := slot.data.Load()
		if data == 0 {
			continue
		}
		key := slot.key.Load()
		if (key ^ data) == hash {
			return TTEntry{
				Move16:     uint16(data),
				Score:      ScoreFromTT(int16(uint16(data>>16)), ply),
				StaticEval: int(int16(uint16(data >> 32))),
				Depth:      int(int8(uint8(data >> 48))),
				Bound:      Bound((data >> 56) & 0x03),
				Age:        uint8((data >> 58) & 0x3F),
			}, true
		}
	}
	return TTEntry{}, false
}

func (t *Table) Store(hash uint64, move board.Move, score int, staticEval int, depth int, bound Bound, ply int) {
	if t.singleThreaded {
		n := len(t.plainEntries)
		base := int((hash & t.bucketMask) * bucketSize)
		ways := bucketSize
		if n < bucketSize {
			base = 0
			ways = n
		}

		curAge := uint8(t.plainAge & 0x3F)
		replaceIdx := base
		replacePriority := 1 << 30
		var oldMove16 uint16
		sameHash := false

		for i := 0; i < ways; i++ {
			idx := base + i
			slot := &t.plainEntries[idx]
			oldData := slot.data
			if oldData == 0 {
				replaceIdx = idx
				sameHash = false
				break
			}
			oldHash := slot.key ^ oldData
			oldAge := uint8((oldData >> 58) & 0x3F)
			oldDepth := int(int8(uint8(oldData >> 48)))

			if oldHash == hash {
				if oldAge == curAge {
					if depth == 0 && oldDepth > 0 {
						return
					}
					if bound != BoundExact && depth < oldDepth {
						return
					}
					if bound == BoundExact && depth+3 < oldDepth {
						return
					}
				}
				replaceIdx = idx
				sameHash = true
				oldMove16 = uint16(oldData)
				break
			}

			ageDist := int((curAge - oldAge) & 0x3F)
			priority := oldDepth - ageDist*8
			if priority < replacePriority {
				replacePriority = priority
				replaceIdx = idx
			}
		}

		move16 := move.Key16()
		if move == board.NoMove && sameHash && oldMove16 != 0 {
			move16 = oldMove16
		}

		newData := packData(move16, ScoreToTT(score, ply), int16(staticEval), int8(depth), bound, curAge)
		slot := &t.plainEntries[replaceIdx]
		slot.key = hash ^ newData
		slot.data = newData
		return
	}

	n := len(t.entries)
	base := int((hash & t.bucketMask) * bucketSize)
	ways := bucketSize
	if n < bucketSize {
		base = 0
		ways = n
	}

	curAge := uint8(t.age.Load() & 0x3F)
	replaceIdx := base
	replacePriority := 1 << 30
	var oldMove16 uint16
	sameHash := false

	for i := 0; i < ways; i++ {
		idx := base + i
		slot := &t.entries[idx]
		oldData := slot.data.Load()
		if oldData == 0 {
			replaceIdx = idx
			sameHash = false
			break
		}
		oldKeyWord := slot.key.Load()
		oldHash := oldKeyWord ^ oldData
		oldAge := uint8((oldData >> 58) & 0x3F)
		oldDepth := int(int8(uint8(oldData >> 48)))

		if oldHash == hash {
			if oldAge == curAge {
				if depth == 0 && oldDepth > 0 {
					return
				}
				if bound != BoundExact && depth < oldDepth {
					return
				}
				if bound == BoundExact && depth+3 < oldDepth {
					return
				}
			}
			replaceIdx = idx
			sameHash = true
			oldMove16 = uint16(oldData)
			break
		}

		// Replacement priority: lower is more expendable (stale age penalized heavily, shallower depth preferred).
		ageDist := int((curAge - oldAge) & 0x3F)
		priority := oldDepth - ageDist*8
		if priority < replacePriority {
			replacePriority = priority
			replaceIdx = idx
		}
	}

	move16 := move.Key16()
	if move == board.NoMove && sameHash && oldMove16 != 0 {
		move16 = oldMove16
	}

	newData := packData(move16, ScoreToTT(score, ply), int16(staticEval), int8(depth), bound, curAge)
	slot := &t.entries[replaceIdx]
	slot.key.Store(hash ^ newData)
	slot.data.Store(newData)
}

func (t *Table) Hashfull() int {
	if t.singleThreaded {
		limit := 1000
		if len(t.plainEntries) < limit {
			limit = len(t.plainEntries)
		}
		if limit == 0 {
			return 0
		}
		curAge := uint8(t.plainAge & 0x3F)
		used := 0
		for i := 0; i < limit; i++ {
			data := t.plainEntries[i].data
			if data != 0 && uint8((data>>58)&0x3F) == curAge {
				used++
			}
		}
		return (used * 1000) / limit
	}

	limit := 1000
	if len(t.entries) < limit {
		limit = len(t.entries)
	}
	if limit == 0 {
		return 0
	}
	curAge := uint8(t.age.Load() & 0x3F)
	used := 0
	for i := 0; i < limit; i++ {
		data := t.entries[i].data.Load()
		if data != 0 && uint8((data>>58)&0x3F) == curAge {
			used++
		}
	}
	return (used * 1000) / limit
}

func ScoreToTT(score int, ply int) int16 {
	if score >= ScoreMateInMaxPly {
		return int16(score + ply)
	}
	if score <= -ScoreMateInMaxPly {
		return int16(score - ply)
	}
	return int16(score)
}

func ScoreFromTT(score int16, ply int) int {
	s := int(score)
	if s >= ScoreMateInMaxPly {
		return s - ply
	}
	if s <= -ScoreMateInMaxPly {
		return s + ply
	}
	return s
}
