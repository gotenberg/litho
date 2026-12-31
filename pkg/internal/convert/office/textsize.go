package office

import (
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TextSide is how a text sizes one side of its shape's box, as LibreOffice
// sizes the box of an OpenDocument shape (ODF 1.3, Part 3, 20.98
// draw:auto-grow-height and 20.99 draw:auto-grow-width).
type TextSide struct {
	// Need is the length the text asks of its text area, its padding
	// included; 0 or less leaves the side as it is.
	Need float64
	// Before is the share of the change that goes before the box, at its
	// left or its top: 0 keeps that edge, 1 the opposite one.
	Before float64
}

// SizeBox returns box sized to the text of the text area it holds: width and
// height say what the text asks of each side. The area keeps the share of the
// box it has, and the box takes the size that gives it the length asked, up to
// the longest page for one that is no longer; an area of no size counts as the
// whole box.
//
// # Corpus evidence
//
//   - probe, odg, odp, ods, odt: a custom shape 3 by 2 cm whose text area is
//     the middle half of each of its sides prints twice as high as its eight
//     lines and their padding, and twice as wide as its line where it does not
//     wrap. The top edge stays under a draw:textarea-vertical-align of top, the
//     middle under middle and the bottom one under bottom, the left edge under
//     a draw:textarea-horizontal-align of left, the right one under right and
//     the middle under center, justify or none. The ODS and ODT readers do not
//     size a shape to its text: odf.WrappedTextLosses reports it.
func SizeBox(box, area typeset.Rect, width, height TextSide) typeset.Rect {
	side := func(start, size, part float64, s TextSide) (float64, float64) {
		if !numeric.Positive(s.Need) {
			return start, size
		}
		to := s.Need
		if part > 0 && size > 0 {
			to = float64(to * size / part)
		}
		to = min(to, max(size, MaxPageSide))
		if !numeric.Positive(to) {
			return start, size
		}
		return start - float64((to-size)*s.Before), to
	}
	box.X, box.Width = side(box.X, box.Width, area.Width, width)
	box.Y, box.Height = side(box.Y, box.Height, area.Height, height)
	return box
}
