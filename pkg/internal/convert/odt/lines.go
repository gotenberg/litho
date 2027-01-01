package odt

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// lineDrawing is a draw:line as Writer draws it (ODF 1.3 Part 3, 10.3.3):
// a stroke between its ends, svg:stroke-width wide with butt caps, and
// the outlines of its draw:marker-start and draw:marker-end filled in the
// stroke's color. box is the bound of all of it in the coordinates of
// svg:x1 to svg:y2, the rectangle Writer wraps text around.
type lineDrawing struct {
	box typeset.Rect
	// stroke draws it, nil for a line that draws nothing.
	stroke func(ctx context.Context) []typeset.Fragment
}

// lineDrawing reads the line c and its graphic properties p, its ends as
// [odf.DrawStyles.LineEnd] draws them. A line of draw:stroke none draws
// nothing. Line ends that reach farther than the page is high stay out of the
// box: text has no room around them, and a line's ends make no pages.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt prints its 1 cm
//     line with a 1.676 cm Arrow marker, the tip at svg:x2 and the stroke
//     ending under the marker's base, and wraps the next paragraph below the
//     marker's lowest point.
//   - probe, odt: lines whose marker is ten to ten million times as long as it
//     is wide print on one page.
func (b *builder) lineDrawing(c *odf.Element, p odf.Props) lineDrawing {
	x1, _ := odf.Length(c.A(odf.NSSVG, "x1"))
	y1, _ := odf.Length(c.A(odf.NSSVG, "y1"))
	x2, _ := odf.Length(c.A(odf.NSSVG, "x2"))
	y2, _ := odf.Length(c.A(odf.NSSVG, "y2"))
	color := typeset.Color(odf.ShapeStroke.CSS())
	if col, ok := odf.ParseColor(p.Get("svg:stroke-color")); ok {
		color = typeset.Color(col.CSS())
	}
	width := 0.0
	if w, ok := odf.Length(p.Get("svg:stroke-width")); ok && numeric.PositiveFinite(w) {
		width = w
	}
	minX, minY := math.Min(x1, x2), math.Min(y1, y2)
	maxX, maxY := math.Max(x1, x2), math.Max(y1, y2)
	grow := func(x, y float64) {
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	var d lineDrawing
	if p.Get("draw:stroke") != "none" {
		ops := typeset.LineOps(x1, y1, x2, y2)
		start, end := b.draws().LineEnd(b.ctx, p, "start", odf.WriterMarkerWidth, b.warn), b.draws().LineEnd(b.ctx, p, "end", odf.WriterMarkerWidth, b.warn)
		d.stroke = func(ctx context.Context) []typeset.Fragment {
			line, ends := shape.PlaceEnds(ctx, ops, start, end, color)
			if len(line) == 0 {
				return ends
			}
			return append([]typeset.Fragment{&typeset.Path{Ops: line, Stroke: &typeset.Stroke{Color: color, Width: width, Cap: typeset.ButtCap, Join: typeset.RoundJoin}}}, ends...)
		}
		line, ends, ok := shape.EndsBounds(b.ctx, ops, start, end, typeset.Identity)
		if ok && ends.Height <= b.currentGeom().box.Height {
			grow(ends.X, ends.Y)
			grow(ends.X+ends.Width, ends.Y+ends.Height)
		}
		// The butt ends of the stroke reach half its width either side.
		if length := detmath.Hypot(x2-x1, y2-y1); length > 0 {
			nx, ny := float64(-(y2-y1)/length*width/2), float64((x2-x1)/length*width/2)
			for _, op := range line {
				grow(op.P[0].X+nx, op.P[0].Y+ny)
				grow(op.P[0].X-nx, op.P[0].Y-ny)
			}
		}
	}
	d.box = typeset.Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}
	return d
}

// lineFloor is how far below the top of its paragraph's area the box of
// a line anchored to the paragraph starts at the least: two twips, past
// the twip within which Writer finds a frame touching the line before
// the paragraph.
const lineFloor = 0.1

// lineOf returns the drawing of the line c placed by g. A line anchored to a
// paragraph, placed from it and wrapped keeps its box [lineFloor] below the
// paragraph's top, what it draws above that overflowing the box: Writer wraps
// the lines before a paragraph around a frame or a shape that reaches above
// it or touches them, never around a line.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt draws its arrow 2.2
//     points into the line before the arrow's paragraph, which stays.
//   - probe, odt: on gotenberg/gotenberg:9.4.1 lines whose stroke or
//     marker reaches 0.1 and 0.15 cm above their paragraph, and one whose
//     ends lie 0.5 cm above it, leave the line before the paragraph in
//     place, where a text frame or a rectangle 0.1 cm above it moves that
//     line below itself.
func (b *builder) lineOf(c *odf.Element, g frameGeom) lineDrawing {
	d := b.lineDrawing(c, g.props)
	if b.hf == nil && g.wrap != "run-through" && (g.anchor == "paragraph" || g.anchor == "char") && (g.vrel == "" || g.vrel == "paragraph" || g.vrel == "paragraph-content") && d.box.Y < lineFloor {
		d.box.Height = math.Max(0, d.box.Y+d.box.Height-lineFloor)
		d.box.Y = lineFloor
	}
	return d
}

// picture returns the line's picture, its box d.box.
func (d lineDrawing) picture() *layout.Picture {
	return &layout.Picture{
		Width: math.Max(d.box.Width, 1), Height: math.Max(d.box.Height, 1),
		Vector: func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
			if d.stroke == nil {
				return nil
			}
			return []typeset.Fragment{&typeset.Group{Transform: typeset.Translate(r.X-d.box.X, r.Y-d.box.Y), Opacity: 1, Content: d.stroke(ctx)}}
		},
	}
}

// frameOutline gives st, the box of a text frame of geometry g whose text
// box is k, the outline Writer draws for it: a frame whose graphic style
// sets draw:stroke solid is outlined in svg:stroke-color at
// svg:stroke-width, a hairline when the style states none, in place of
// its fo:border (ODF 1.3 Part 3, 20.148, 20.150, 20.152), and a text box
// of draw:corner-radius (19.137) rounds the frame's corners, each radius
// cut to half the frame's width across and half its height down. It
// reports whether it rounded the corners: Writer does not cut a rounded
// frame's text at its corners.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt outlines a 5.102 by
//     2.117 cm frame of radius 1.799 cm in a blue hairline, its corners
//     1.799 cm across and 1.058 cm down, its text starting left of the
//     curve.
//   - probe, odt: on gotenberg/gotenberg:9.4.1 frames of draw:stroke solid
//     print a hairline outline of their stroke colour whatever fo:border
//     says, a 0.1 cm one at 0.1 cm; a 0.6 cm radius rounds a 5 by 2 cm
//     frame by 0.6 cm, a 3 cm one by 2.5 cm across and 1 cm down.
func frameOutline(st *css.Style, k *odf.Element, g frameGeom) bool {
	if g.props.Get("draw:stroke") == "solid" {
		bd := css.Border{Width: css.MinBorderStroke, Style: css.Solid, Color: odf.ShapeStroke.CSS()}
		if col, ok := odf.ParseColor(g.props.Get("svg:stroke-color")); ok {
			bd.Color = col.CSS()
		}
		if w, ok := odf.Length(g.props.Get("svg:stroke-width")); ok && w > bd.Width {
			bd.Width = w
		}
		st.Border = [4]css.Border{bd, bd, bd, bd}
	}
	r, ok := odf.Length(k.A(odf.NSDraw, "corner-radius"))
	if !ok || !numeric.PositiveFinite(r) || !g.hasW || !g.hasH {
		return false
	}
	rad := css.Radius{H: css.Pts(math.Min(r, g.w/2)), V: css.Pts(math.Min(r, g.h/2))}
	st.BorderRadius = [4]css.Radius{rad, rad, rad, rad}
	return true
}

// measure lays out the dimension line c of geometry g as Writer prints
// it ([odf.LayMeasure], [odf.WriterMeasure]); ok is false for one it
// does not draw.
func (b *builder) measure(c *odf.Element, g frameGeom) (*odf.Measure, bool) {
	return odf.LayMeasure(b.ctx, c, g.props, b.draws(), odf.WriterMeasure, odf.MeasureTextStyle(b.styles, b.scope, c, true), b.fonts)
}

// measurePicture returns the picture of the dimension line m, its box
// m.Bounds.
func measurePicture(m *odf.Measure) *layout.Picture {
	w, h := math.Max(m.Bounds.Width, 1), math.Max(m.Bounds.Height, 1)
	pic := &layout.Picture{Width: w, Height: h}
	pic.Vector = func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return m.Draw(r.X-m.Bounds.X, r.Y-m.Bounds.Y)
	}
	return pic
}
