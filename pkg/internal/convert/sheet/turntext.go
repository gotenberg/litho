package sheet

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TurnText returns, for a drawing's text whose lines run in mode in box, the
// box the lines lay out in, their insets in it, and the transform that sets
// that box onto box: the lines of turned text are as long as box is high and
// stack across its width, down it from its right side or, for
// [css.SidewaysLR], up it from its left side, each inset staying on its side
// of the shape. ok is false for horizontal text.
func TurnText(mode css.WritingMode, box typeset.Rect, ins [4]float64) (lay typeset.Rect, in [4]float64, m typeset.Matrix, ok bool) {
	lay = typeset.Rect{Width: box.Height, Height: box.Width}
	switch mode {
	case css.VerticalRL, css.SidewaysRL:
		in[css.Top], in[css.Right], in[css.Bottom], in[css.Left] = ins[css.Right], ins[css.Bottom], ins[css.Left], ins[css.Top]
		return lay, in, typeset.Matrix{A: 0, B: 1, C: -1, D: 0, E: box.X + box.Width, F: box.Y}, true
	case css.SidewaysLR:
		in[css.Top], in[css.Right], in[css.Bottom], in[css.Left] = ins[css.Left], ins[css.Top], ins[css.Right], ins[css.Bottom]
		return lay, in, typeset.Matrix{A: 0, B: -1, C: 1, D: 0, E: box.X, F: box.Y + box.Height}, true
	case css.HorizontalTB, css.VerticalLR:
	}
	return box, ins, typeset.Matrix{}, false
}
