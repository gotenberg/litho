package svg

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// lineTurn returns the transform that puts a text of the writing mode m, laid
// out as a horizontal line, on the drawing: a quarter turn clockwise for a
// vertical one, or counterclockwise for sideways-lr, which reads up. The
// characters that stand upright are turned back by [typeset.Text.Upright].
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws every property of a vertical text so:
//     its x and y, its anchor, its length, the turns of its characters and
//     the lines of its decorations. vertical-lr is vertical-rl there, for a
//     text has one line, and tb and tb-rl are too. It takes the mode of the
//     elements around the drawing, and reads glyph-orientation-vertical,
//     text-combine-upright and a text-orientation attribute nowhere.
func lineTurn(m css.WritingMode) typeset.Matrix {
	switch m {
	case css.HorizontalTB:
		return identity
	case css.SidewaysLR:
		return typeset.Matrix{B: -1, C: 1}
	case css.VerticalRL, css.VerticalLR, css.SidewaysRL:
	}
	return typeset.Matrix{B: 1, C: -1}
}

// alongLine returns the point (x, y) of the drawing, or a distance on it, in
// the coordinates a text of the writing mode m is laid out in, before
// [lineTurn].
func alongLine(m css.WritingMode, x, y float64) (float64, float64) {
	switch m {
	case css.HorizontalTB:
		return x, y
	case css.SidewaysLR:
		return -y, x
	case css.VerticalRL, css.VerticalLR, css.SidewaysRL:
	}
	return y, -x
}

// orientation returns how the characters of an element styled st stand in a
// text of the writing mode m (CSS Writing Modes 4, 5.1).
func (st *style) orientation(m css.WritingMode) text.Orientation {
	if m != css.VerticalRL && m != css.VerticalLR {
		return text.OrientNone
	}
	switch st.stands {
	case css.OrientUpright:
		return text.OrientUpright
	case css.OrientSideways:
		return text.OrientNone
	case css.OrientMixed:
	}
	return text.OrientMixed
}
