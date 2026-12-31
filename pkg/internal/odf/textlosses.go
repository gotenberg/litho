package odf

import (
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// PlainTextWraps reports whether the text of a shape of the graphic properties
// p that is neither a custom shape, a caption nor a text box breaks into lines:
// it runs on past the shape but where draw:fit-to-contour lays it inside the
// outline (ODF 1.3, Part 3, 20.129) and where the shape scales it, by a
// draw:fit-to-size (20.130) or a style:shrink-to-fit (20.360).
func PlainTextWraps(p Props) bool {
	scaled, shrunk := textScales(p)
	return scaled || shrunk || p.Get("draw:fit-to-contour") == "true"
}

// textScales reports whether the graphic properties p scale a text to fill its
// shape, and whether they scale one that does not fit down.
func textScales(p Props) (scaled, shrunk bool) {
	fit := p.Get("draw:fit-to-size")
	return fit == "true" || fit == "all", fit == "shrink-to-fit" || p.Get("style:shrink-to-fit") == "true"
}

// WrappedTextLosses returns what LibreOffice does to the text of the shape el,
// of the graphic properties p, that laying it in lines as long as the shape, at
// its own size, leaves out whatever room they take: a warning a loss
// ([TextSizing] has the others).
//
// # Corpus evidence
//
//   - probe, odt, ods: under draw:fit-to-contour an ellipse prints its text
//     inside its outline. Under a draw:fit-to-size of true a rectangle prints
//     it in one line scaled to its box, and under one of shrink-to-fit in
//     lines scaled down where its height asks.
func WrappedTextLosses(el *Element, p Props) []string {
	var out []string
	switch el.Name.Local {
	case "ellipse", "circle", "path", "polygon", "polyline", "regular-polygon":
		if p.Get("draw:fit-to-contour") == "true" {
			out = append(out, "the text fitted to the outline of a shape is laid out in its box")
		}
	}
	scaled, shrunk := textScales(p)
	if scaled {
		out = append(out, office.TextScaled)
	}
	if !scaled && (holdsText(el) || shrunk) && TextColumns(p) {
		out = append(out, ColumnsLost)
	}
	return out
}

// holdsText reports the elements LibreOffice may size to their text: a custom
// shape, a caption and a text box.
func holdsText(el *Element) bool {
	return el.Is(NSDraw, "custom-shape") || el.Is(NSDraw, "caption") || el.Is(NSDraw, "text-box")
}

// TextSizing is what LibreOffice does where a shape and its text are not of one
// size: it sizes the shape, or it scales the text down. The zero value does
// neither.
type TextSizing struct{ grows, hugs, shrinks bool }

// TextSizingOf returns the sizing of the shape el of the graphic properties p,
// whose text runs in lines down the page where vertical.
//
// # Corpus evidence
//
//   - probe, odt, ods: a rectangle of tb-rl text and a draw:fit-to-size of
//     shrink-to-fit prints more lines than it is wide at their own size, past
//     its left side. A custom shape of such text takes the height of the text
//     in one line, and the width of that line.
func TextSizingOf(el *Element, p Props, vertical bool) TextSizing {
	scaled, shrunk := textScales(p)
	if scaled {
		return TextSizing{}
	}
	grows := holdsText(el) && p.Get("draw:auto-grow-height") != "false"
	return TextSizing{grows: grows, hugs: grows && el.Is(NSDraw, "custom-shape"), shrinks: shrunk && !grows && !vertical}
}

// textFits is how much of a shape's room a text that fits may fill: a shape
// that was sized to its text is as high as it, to the rounding of its lines.
const textFits = 1.05

// Loss returns the warning of a text whose lines fill need points of the room
// its shape has for them, where a layout in the shape as it stands is not
// what t asks for; "" where it is.
func (t TextSizing) Loss(need, room float64) string {
	over := need > float64(room*textFits)
	switch {
	case t.shrinks && over:
		return office.TextScaled
	case t.grows && over, t.hugs && need < room/2:
		return "a shape sized to its text keeps the size the file gives it"
	}
	return ""
}

// ColumnsLost is the warning of a text whose [TextColumns] are not set.
const ColumnsLost = "the text columns of a shape are set in one"

// TextColumns reports whether the graphic properties p set a text in several
// columns (ODF 1.3, Part 3, 17.12 style:columns).
func TextColumns(p Props) bool {
	cols := p.Child("style:columns")
	if cols == nil {
		return false
	}
	n, err := intconv.Atoi(cols.A(NSFO, "column-count"))
	return err == nil && n > 1
}
