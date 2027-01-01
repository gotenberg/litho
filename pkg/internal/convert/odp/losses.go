package odp

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// approximated reports the construct what, drawn simpler than the source asks.
func (r *reader) approximated(what, msg string) {
	r.warn(what, warn.ContentUnsupported, warn.Approximated, msg)
}

// textLosses reports what the text of the shape s, read from el of style ss,
// sets otherwise than the source asks: its writing mode (ODF 1.3, Part 3,
// 20.404), its columns (17.12), the outline it fits (20.129), the mirror of
// its shape (19.193) and the direction of a line under it. It reports nothing
// of a shape without text.
//
// # Corpus evidence
//
//   - probe, odg, odp: text frames print vertically under a writing mode of
//     tb-rl of their automatic style's paragraph properties, and level under
//     tb-lr, under tb-rl of a common style and of a draw:text-style-name.
//   - probe, odg, odp: frames, custom shapes and captions print their text in
//     the columns of a style:columns; rectangles, ellipses, polygons and table
//     cells do not.
//   - probe, odg, odp: under draw:fit-to-contour an ellipse and a polygon print
//     their text inside their outline; a frame, a rectangle and a custom shape
//     print it in their box.
//   - probe, odg, odp: a custom shape of draw:mirror-vertical prints its text
//     turned a half turn, one of draw:mirror-horizontal alone upright.
//   - probe, odg, odp: the text of a draw:line runs along it, upside down where
//     it goes left; that of a connector is level, in one line.
func (r *reader) textLosses(el *odf.Element, ss *shapeStyle, s *slides.Shape) {
	width, ok := textWidth(s.Text)
	if !ok {
		return
	}
	mode := ""
	for _, l := range ss.text {
		if v, ok := l.para.Lookup("style:writing-mode"); ok && l.shapeAuto {
			mode = v
		}
	}
	if mode == "tb-rl" && !s.Text.Vertical.Vertical() {
		r.approximated("writing-mode", "vertical text of writing mode tb-rl is laid out in horizontal lines")
	}
	switch el.Name.Local {
	case "frame", "custom-shape", "caption":
		n, err := intconv.Atoi(ss.graphic.Child("style:columns").A(odf.NSFO, "column-count"))
		if err == nil && n > 1 {
			r.approximated("text-columns", "the text of a shape in several columns is laid out in one")
		}
		if s.Geometry != nil && s.Geometry.MirrorV {
			r.approximated("text-mirrored", "the text of a shape mirrored top to bottom is not turned upside down with it")
		}
	case "ellipse", "circle", "path", "polygon", "polyline", "regular-polygon":
		if ss.graphic.Get("draw:fit-to-contour") == "true" {
			r.approximated("text-contour", "the text fitted to the outline of a shape is laid out in its box")
		}
	case "line":
		if s.FlipH || s.Box.Height > 0 {
			r.approximated("line-text", "the text of a line is set level, not along it")
		}
	case "connector":
		if s.FlipV || s.Text.Wrap && width > s.Box.Width {
			r.approximated("connector-text", "the text of a connector is broken into the lines its box holds, upside down where the connector rises")
		}
	}
}

// textWidth returns about how wide the longest paragraph of tb is in one line,
// half its size a character, and whether tb holds text at all.
func textWidth(tb *slides.TextBody) (width float64, ok bool) {
	if tb == nil {
		return 0, false
	}
	for _, p := range tb.Paragraphs {
		w := 0.0
		for _, run := range p.Runs {
			ok = ok || strings.TrimSpace(run.Text) != ""
			w += float64(float64(utf8.RuneCountInString(run.Text)) * run.Style.Size / 2)
		}
		width = max(width, w)
	}
	return width, ok
}

// objectText reports the text over the embedded object el, which LibreOffice
// writes in it as loext:p and ODF 1.3 has no element for.
//
// # Corpus evidence
//
//   - libreoffice/odg: sd-data/objectwithtext.fodg prints "foobar" over its
//     formula.
func (r *reader) objectText(el *odf.Element) {
	for _, k := range el.Children {
		if (k.Is(odf.NSLOExt, "p") || k.Is(odf.NSText, "p")) && strings.TrimSpace(k.TextContent()) != "" {
			r.warn("object-text", warn.ContentUnsupported, warn.Omitted, "the text over an embedded object is not drawn")
			return
		}
	}
}

// calloutLoss reports a caption of style ss, w by h points, whose callout line
// LibreOffice does not draw straight from the middle of the side nearest the
// caption point, as [odf.CaptionGeometry] does (ODF 1.3, Part 3, 20.105 and
// 20.109).
//
// # Corpus evidence
//
//   - probe, odg, odp: the line of an angled-line caption is straight, from the
//     left or the right side, from the top or the bottom one under a
//     draw:caption-escape-direction of vertical and from the nearest under
//     auto. That of a straight-line one runs along a side, and that of one of
//     another type, or of none, bends between the side and the caption point.
func (r *reader) calloutLoss(el *odf.Element, ss *shapeStyle, w, h float64) {
	px, okX := odf.FarLength(el.A(odf.NSDraw, "caption-point-x"))
	py, okY := odf.FarLength(el.A(odf.NSDraw, "caption-point-y"))
	if !okX || !okY || w <= 0 || h <= 0 {
		return
	}
	dx, dy := px-float64(w/2), py-float64(h/2)
	across := math.Abs(dx/w) >= math.Abs(dy/h)
	direction := ss.graphic.Get("draw:caption-escape-direction")
	same := false
	switch ss.graphic.Get("draw:caption-type") {
	case "straight-line":
	case "angled-line":
		same = direction == "auto" || across == (direction != "vertical")
	default:
		// Level with the middle of the side, the line has no bend to show.
		same = across && direction != "vertical" && math.Abs(dy) < 1
	}
	if !same {
		r.approximated("caption-line", "the line of a caption is drawn straight from the nearest side of its box")
	}
}

// foreign reports whether el is an element of a vocabulary that neither
// OpenDocument nor LibreOffice defines.
func foreign(el *odf.Element) bool {
	return !el.IsText() && el.Name.Space != odf.NSLOExt && el.Name.Space != odf.NSOfficeOOO &&
		!strings.HasPrefix(el.Name.Space, "urn:oasis:names:tc:opendocument:")
}

// holdsShape reports whether el holds a drawing shape, at any depth.
func holdsShape(el *odf.Element) bool {
	for _, k := range el.Children {
		if k.Name.Space == odf.NSDraw || holdsShape(k) {
			return true
		}
	}
	return false
}
