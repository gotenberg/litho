package cssfilter

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestPasses_CountsBlursAndFilterElements counts a blur for more than a color
// function, and the passes of a filter element at the resolution asked.
func TestPasses_CountsBlursAndFilterElements(t *testing.T) {
	fs := []css.Filter{{Kind: css.FilterInvert}, {Kind: css.FilterBlur}, {Kind: css.FilterDropShadow}, {Kind: css.FilterURL}, {Kind: css.FilterURL}}
	refs := []*Ref{nil, nil, nil, {Passes: func(k float64) int64 { return int64(10 * k) }}, nil}
	if got := Passes(fs, refs, 2); got != 1+4+3+20 {
		t.Errorf("%d passes, want 28", got)
	}
}
