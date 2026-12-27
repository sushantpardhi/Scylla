package search

import "strings"

// SearchParams holds SPSA-tunable search constants.
// Zero values indicate an uninitialized struct; call DefaultSearchParams().
type SearchParams struct {
	RFPMargin          int
	RFPImprovingMargin int
	NMPBaseR           int
	NMPEvalDiv         int
	ProbCutMargin      int
	FutilityBase       int
	FutilityDepth      int
	LMRQuietDiv        int
	LMRCapDiv          int
	SEECapMargin       int
	SEEQuietMargin     int
	HistPruneMargin    int
	AspDelta           int
	QDeltaMargin       int
}

func DefaultSearchParams() SearchParams {
	return SearchParams{
		RFPMargin:          75,
		RFPImprovingMargin: 60,
		NMPBaseR:           3,
		NMPEvalDiv:         200,
		ProbCutMargin:      200,
		FutilityBase:       100,
		FutilityDepth:      100,
		LMRQuietDiv:        16384,
		LMRCapDiv:          8192,
		SEECapMargin:       110,
		SEEQuietMargin:     80,
		HistPruneMargin:    2048,
		AspDelta:           25,
		QDeltaMargin:       200,
	}
}

func (e *Engine) SetParam(name string, value int) bool {
	if e.Params.RFPMargin == 0 {
		e.Params = DefaultSearchParams()
	}
	switch strings.ToLower(name) {
	case "rfpmargin":
		e.Params.RFPMargin = max(1, value)
	case "rfpimprovingmargin":
		e.Params.RFPImprovingMargin = max(1, value)
	case "nmpbaser":
		e.Params.NMPBaseR = max(1, min(6, value))
	case "nmpevaldiv":
		e.Params.NMPEvalDiv = max(10, value)
	case "probcutmargin":
		e.Params.ProbCutMargin = max(10, value)
	case "futilitybase":
		e.Params.FutilityBase = max(0, value)
	case "futilitydepth":
		e.Params.FutilityDepth = max(1, value)
	case "lmrquietdiv":
		e.Params.LMRQuietDiv = max(512, value)
	case "lmrcapdiv":
		e.Params.LMRCapDiv = max(512, value)
	case "seecapmargin":
		e.Params.SEECapMargin = max(1, value)
	case "seequietmargin":
		e.Params.SEEQuietMargin = max(1, value)
	case "histprunemargin":
		e.Params.HistPruneMargin = max(64, value)
	case "aspdelta":
		e.Params.AspDelta = max(5, value)
	case "qdeltamargin":
		e.Params.QDeltaMargin = max(10, value)
	default:
		return false
	}
	return true
}
