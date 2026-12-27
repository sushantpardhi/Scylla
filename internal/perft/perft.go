package perft

import (
	"github.com/sushantpardhi/scylla/internal/board"
	"github.com/sushantpardhi/scylla/internal/movegen"
)

// DivideEntry holds a root move and its subtree Perft node count.
type DivideEntry struct {
	Move  board.Move
	Nodes uint64
}

// Perft counts all legal leaf nodes at the given depth from pos.
func Perft(pos *board.Position, depth int) uint64 {
	if depth <= 0 {
		return 1
	}
	prevNNUE := pos.UseNNUE
	pos.UseNNUE = false
	nodes := perftRec(pos, depth)
	pos.UseNNUE = prevNNUE
	return nodes
}

func perftRec(pos *board.Position, depth int) uint64 {
	var list board.MoveList
	movegen.GenerateAll(pos, &list)

	var nodes uint64
	if depth == 1 {
		for i := 0; i < list.Count; i++ {
			m := list.Moves[i]
			if pos.MakeMove(m) {
				nodes++
				pos.UnmakeMove(m)
			}
		}
		return nodes
	}

	for i := 0; i < list.Count; i++ {
		m := list.Moves[i]
		if pos.MakeMove(m) {
			nodes += perftRec(pos, depth-1)
			pos.UnmakeMove(m)
		}
	}
	return nodes
}

// Divide computes Perft node counts broken down by each legal root move.
func Divide(pos *board.Position, depth int) ([256]DivideEntry, int, uint64) {
	var entries [256]DivideEntry
	if depth <= 0 {
		return entries, 0, 1
	}

	prevNNUE := pos.UseNNUE
	pos.UseNNUE = false

	var list board.MoveList
	movegen.GenerateAll(pos, &list)

	var count int
	var total uint64
	for i := 0; i < list.Count; i++ {
		m := list.Moves[i]
		if pos.MakeMove(m) {
			var n uint64
			if depth == 1 {
				n = 1
			} else {
				n = perftRec(pos, depth-1)
			}
			pos.UnmakeMove(m)
			entries[count] = DivideEntry{Move: m, Nodes: n}
			count++
			total += n
		}
	}

	pos.UseNNUE = prevNNUE
	return entries, count, total
}
