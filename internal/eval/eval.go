package eval

import "github.com/sushantpardhi/scylla/internal/board"

const maxEvalCP = 30000

// Evaluate returns static score in centipawns from pos.SideToMove's perspective.
// Routes to pos.Net.EvaluateWithPieces when pos.UseNNUE && pos.Net != nil,
// otherwise calls EvaluateHCE(pos). Clamped strictly inside mate range.
func Evaluate(pos *board.Position) int {
	var score int
	if pos.UseNNUE && pos.Net != nil {
		score = pos.Net.EvaluateWithPieces(pos.EnsureAcc(), uint8(pos.SideToMove), pos.PieceCount())
	} else {
		score = EvaluateHCE(pos)
	}
	if score > maxEvalCP {
		return maxEvalCP
	}
	if score < -maxEvalCP {
		return -maxEvalCP
	}
	return score
}
