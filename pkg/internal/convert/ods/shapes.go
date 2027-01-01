package ods

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// shapeElement reports a drawing shape of ODF 1.3, Part 3, 10.3 and 10.6
// that [reader.shape] draws.
func shapeElement(el *odf.Element) bool {
	if el.Name.Space != odf.NSDraw {
		return false
	}
	switch el.Name.Local {
	case "custom-shape", "rect", "ellipse", "circle", "line", "polyline", "polygon", "path", "regular-polygon", "measure", "connector", "caption":
		return true
	}
	return false
}

// shapeArt is what a shape paints, in sheet coordinates: draw returns
// its fragments, and bounds the box they cover.
type shapeArt struct {
	// draw draws the art on the sheet, for a page that shows the part v of it.
	// Each page the art reaches draws its own, and the budget is charged for it
	// until the page is written.
	draw   func(ctx context.Context, v view) []typeset.Fragment
	bounds typeset.Rect
	// logic, when set, is the shape's unturned box, which the anchors of
	// a shape resized with its cells place (ODF 1.3, Part 3, 19.661
	// table:end-cell-address); nil for a line or a dimension line, whose
	// ends place it.
	logic *logicBox
	// picture marks the art of a turned picture, which is no shape
	// ([sheet.Drawing.Shape]).
	picture bool
	// text is the text the shape shows ([sheet.Drawing.Text]), "" for
	// none.
	text string
	// pages is set for art that leaves out the lines of text a page does not
	// show ([sheet.Drawing.Draw]).
	pages bool
	// lines, when not nil, returns the box the lines of the text fill in the
	// box (0, 0, w, h) of logic, which they can run past.
	lines func(ctx context.Context) typeset.Rect
	// ends, when not nil, returns the box the ends of the stroke fill, which
	// lie past bounds, under a transform of the box (0, 0, w, h) of logic, or
	// of the sheet's coordinates without one.
	ends func(ctx context.Context, m typeset.Matrix) (typeset.Rect, bool)
	// field, when not nil, makes the art of a form control a form field
	// ([sheet.Drawing.Field]); its functions draw in the box of logic.
	field *ctrlField
}

// ctrlField is the form field of a control's art: the field, and what
// stays on the page and what the widget draws, in the control's unturned
// box (0, 0, w, h) of its logicBox.
type ctrlField struct {
	f typeset.Field
	// page draws what stays on the page, nil for nothing.
	page func(ctx context.Context, box typeset.Rect) []typeset.Fragment
	// widget returns the widget's rectangle, its on and its off drawing.
	widget func(ctx context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment)
}

// logicBox is a shape's unturned box: its corner (x, y) on the sheet, its
// size w by h, the linear part lin of its transform about that corner,
// and what local draws in the box (0, 0, w, h) for a page that shows the part
// v of it.
type logicBox struct {
	x, y, w, h float64
	lin        typeset.Matrix
	local      func(ctx context.Context, box typeset.Rect, v view) []typeset.Fragment
}

// view is what a page shows of a drawing: the part area of the coordinates to
// carries those of the drawing into, infinite for a page that shows it whole.
type view struct {
	area typeset.Rect
	to   typeset.Matrix
}

// in returns v from the coordinates m carries into those of the drawing.
func (v view) in(m typeset.Matrix) view { return view{area: v.area, to: m.Then(v.to)} }

// wholeDrawing is the view of a page that shows all of a drawing.
func wholeDrawing() view {
	return view{area: typeset.Rect{X: math.Inf(-1), Y: math.Inf(-1), Width: math.Inf(1), Height: math.Inf(1)}, to: typeset.Identity}
}

// shape reads a drawing shape (ODF 1.3, Part 3, 10.3 and 10.6) into a
// drawing whose picture paints its geometry with its fill and stroke, under
// its draw:transform, as Calc's drawing layer prints it, its text over it
// ([reader.shapeTextOf]); at is its anchor cell, nil for a shape of the
// sheet.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/legacycellanchoredrotatedhiddenshape.ods prints
//     no shape, its anchor row hidden.
//   - libreoffice/ods: sc/LargeAnchorOffset.ods prints its dimension line
//     from the left edge of its anchor column E.
//   - libreoffice/ods: sc/hideColsShow.ods prints its shape 15 mm right of
//     its anchor column C.
func (r *reader) shape(ts *tableState, el *odf.Element, at *sheet.Anchor) {
	if at != nil && (ts.rowHidden || ts.colHidden(at.Column)) {
		// Calc hides a shape whose anchor cell is in a hidden row or
		// column.
		return
	}
	p := r.styles.Resolve(odf.ScopeContent, odf.FamilyGraphic, el.A(odf.NSDraw, "style-name"), odf.GraphicProps)
	paint, hatch := r.shapePaint(p), r.shapeHatch(p)
	line := r.shapeLine(p)
	// Calc writes the position of a shape anchored to a cell from the
	// cell's corner.
	dx, dy := 0.0, 0.0
	if at != nil {
		dx, dy = ts.colLeft(at.Column), ts.rowY
	}
	var art shapeArt
	var ok bool
	switch el.Name.Local {
	case "line", "connector":
		art, ok = lineArt(el, line, dx, dy)
		ok = ok && (line != nil || len(paragraphsOf(r.ctx, el)) > 0)
	case "measure":
		art, ok = r.measureArt(el, p, dx, dy)
	default:
		art, ok = r.geometryArt(el, paint, hatch, line, dx, dy)
	}
	if !ok {
		return
	}
	if len(paragraphsOf(r.ctx, el)) > 0 && el.Name.Local != "measure" {
		st := r.shapeTextOf(el, el.A(odf.NSDraw, "style-name"), p, "solid")
		if x1, y1, x2, y2, ends := lineEnds(el, dx, dy); ends && art.logic == nil {
			art = r.alongLine(art, st, el.Name.Local == "connector", x1, y1, x2, y2)
		} else {
			if art.logic != nil {
				r.losses(el, p, st, art.logic.w, art.logic.h)
			}
			art = r.withText(art, st)
		}
	}
	r.place(ts, el, at, art)
}

// place adds the drawing of art to the sheet: anchored to the cell at,
// the offset from its corner kept, and its bottom-right corner to the
// cell table:end-cell-address names when the shape gives one, as Calc
// resizes a shape with its cells; from the sheet's origin when at is nil.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/formula-across-sheets.ods prints no line, its
//     ends both left of the sheet's origin.
func (r *reader) place(ts *tableState, el *odf.Element, at *sheet.Anchor, art shapeArt) {
	b := art.bounds
	if b.X+b.Width <= 0 || b.Y+b.Height <= 0 {
		// A shape wholly left of or above the sheet's origin prints
		// nowhere.
		return
	}
	if !numeric.Positive(b.Width) {
		b.Width = 1
	}
	if !numeric.Positive(b.Height) {
		b.Height = 1
	}
	draw := art.draw
	drawIn := func(ctx context.Context, rect typeset.Rect, v view) []typeset.Fragment {
		sx, sy := rect.Width/b.Width, rect.Height/b.Height
		m := typeset.Matrix{A: sx, D: sy, E: rect.X - float64(b.X*sx), F: rect.Y - float64(b.Y*sy)}
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: draw(ctx, v.in(m))}}
	}
	pic := &layout.Picture{Width: b.Width, Height: b.Height, Vector: func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		return drawIn(ctx, rect, wholeDrawing())
	}}
	// local maps the shape's unturned box, or the sheet for a shape of none,
	// into the box rect the drawing is drawn in.
	local := func(rect typeset.Rect) typeset.Matrix {
		sx, sy := rect.Width/b.Width, rect.Height/b.Height
		m := typeset.Identity
		if lb := art.logic; lb != nil {
			m = lb.lin
			m.E, m.F = lb.x, lb.y
		}
		return m.Then(typeset.Matrix{A: sx, D: sy, E: rect.X - float64(b.X*sx), F: rect.Y - float64(b.Y*sy)})
	}
	if draw == nil {
		pic = nil
	}
	d := sheet.Drawing{Name: el.A(odf.NSDraw, "name"), Alt: odf.Describe(el), Decorative: r.decorative(el), Shape: !art.picture, Text: art.text, Picture: pic, Width: b.Width, Height: b.Height, Unbounded: true}
	end, resize := cellRef(el.A(odf.NSTable, "end-cell-address"))
	switch {
	case at == nil:
		d.Absolute, d.X, d.Y = true, max(b.X, 0), max(b.Y, 0)
	case resize && art.logic != nil && art.logic.w > 0 && art.logic.h > 0:
		// Calc sets the unturned box of a shape resized with its cells
		// from its anchors, then turns it about its corner
		// (ScDrawLayer::InitializeCellAnchoredObj, lcl_SetLogicRectFromAnchor).
		lb := art.logic
		ex, _ := odf.Length(el.A(odf.NSTable, "end-x"))
		ey, _ := odf.Length(el.A(odf.NSTable, "end-y"))
		d.From = sheet.Anchor{Row: at.Row, Column: at.Column, DX: lb.x - ts.colLeft(at.Column), DY: lb.y - ts.rowY}
		d.To = &sheet.Anchor{Row: end.row, Column: end.col, DX: max(ex, 0), DY: max(ey, 0)}
		d.Width, d.Height = lb.w, lb.h
		d.Painted = &typeset.Rect{X: b.X - lb.x, Y: b.Y - lb.y, Width: b.Width, Height: b.Height}
		resized := func(rect typeset.Rect) typeset.Matrix {
			return typeset.Matrix{A: rect.Width / lb.w, D: rect.Height / lb.h}.Then(lb.lin).Then(typeset.Translate(rect.X, rect.Y))
		}
		local = resized
		if pic != nil {
			pic.Width, pic.Height = lb.w, lb.h
			drawIn = func(ctx context.Context, rect typeset.Rect, v view) []typeset.Fragment {
				m := resized(rect)
				return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: lb.local(ctx, typeset.Rect{Width: lb.w, Height: lb.h}, v.in(m))}}
			}
		}
	default:
		d.From = sheet.Anchor{Row: at.Row, Column: at.Column, DX: b.X - ts.colLeft(at.Column), DY: b.Y - ts.rowY}
	}
	if art.pages {
		d.Draw = func(ctx context.Context, rect, area typeset.Rect) []typeset.Fragment {
			frags := drawIn(ctx, rect, view{area: area, to: typeset.Identity})
			limits.BudgetFrom(ctx).Take(1, typeset.TextHeld(&typeset.Page{Content: frags}), "glyph runs")
			return frags
		}
	}
	if art.field != nil && art.logic != nil {
		d.Field = drawingField(art.field, art.logic, local)
	}
	if art.lines != nil || art.ends != nil {
		painted := d.Painted
		d.Reach = func(ctx context.Context, rect typeset.Rect) []typeset.Rect {
			in := local(rect)
			if painted != nil {
				rect = typeset.Rect{X: rect.X + painted.X, Y: rect.Y + painted.Y, Width: painted.Width, Height: painted.Height}
			}
			parts := []typeset.Rect{rect}
			if art.lines != nil {
				parts = append(parts, in.Bounds(art.lines(ctx)))
			}
			if art.ends != nil {
				if ends, ok := art.ends(ctx, in); ok {
					parts = append(parts, ends)
				}
			}
			return parts
		}
	}
	r.drawings++
	ts.sh.Drawings = append(ts.sh.Drawings, d)
	ts.order = append(ts.order, stackKeyOf(el))
}

// drawingField returns the sheet field of the control field cf of
// unturned box lb, local mapping that box into the box its drawing is
// drawn in: a control turned or sheared by its transform is no field.
func drawingField(cf *ctrlField, lb *logicBox, local func(typeset.Rect) typeset.Matrix) *sheet.DrawingField {
	in := typeset.Rect{Width: lb.w, Height: lb.h}
	df := &sheet.DrawingField{Field: cf.f}
	if cf.page != nil {
		df.Page = func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Group{Transform: local(box), Opacity: 1, Content: cf.page(ctx, in)}}
		}
	}
	df.Widget = func(ctx context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment, bool) {
		m := local(box)
		if m.B != 0 || m.C != 0 || !(m.A > 0) || !(m.D > 0) {
			return typeset.Rect{}, nil, nil, false
		}
		r, on, off := cf.widget(ctx, in)
		wrap := func(frags []typeset.Fragment) []typeset.Fragment {
			if len(frags) == 0 {
				return nil
			}
			return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: frags}}
		}
		x, y := m.ApplyXY(r.X, r.Y)
		return typeset.Rect{X: x, Y: y, Width: r.Width * m.A, Height: r.Height * m.D}, wrap(on), wrap(off), true
	}
	return df
}

// turnEpsilon is the slack under which a transform's shear or a text's
// angle reads as none, against the rounding of the trigonometry that
// builds it.
const turnEpsilon = 1e-9

// shapePaint reads the fill of graphic properties p (ODF 1.3, Part 3,
// 20.118 draw:fill and the properties it selects), nil for none: a fill
// no style sets is solid, as LibreOffice's item pool gives it. A picture
// fill is drawn as the fill colour, with a warning; a hatch paints
// the fill colour under its lines when draw:fill-hatch-solid is true,
// nothing else ([reader.shapeHatch] draws the lines).
func (r *reader) shapePaint(p odf.Props) *shape.Paint {
	kind, ok := p.Lookup("draw:fill")
	if !ok {
		kind = "solid"
	}
	mem := limits.BudgetFrom(r.ctx)
	alpha, fade := r.drawStyles().Opacity(p)
	solid := func() *shape.Paint {
		c, ok := odf.ParseColor(p.Get("draw:fill-color"))
		if !ok {
			c = odf.ShapeFill
		}
		col := typeset.Color(c.CSS())
		col.A = alpha
		if fade != nil {
			return r.gradientPaint(fade.Fade(mem, col))
		}
		return &shape.Paint{Kind: shape.PaintSolid, Color: col}
	}
	switch kind {
	case "none":
		return nil
	case "gradient":
		g := r.drawStyles().Gradients[p.Get("draw:fill-gradient-name")]
		if g == nil {
			return solid()
		}
		pt := r.gradientPaint(g.Paint(mem, alpha))
		if fade != nil {
			pt.Fade = r.gradientPaint(fade.Fade(mem, typeset.Color{A: 1}))
		}
		return pt
	case "hatch":
		// The lines are drawn over this ([reader.shapeHatch]).
		if p.Get("draw:fill-hatch-solid") == "true" {
			return solid()
		}
		return nil
	case "bitmap":
		r.warn("shape-fill", warn.ContentUnsupported, warn.Approximated, "picture fills of drawing shapes are drawn as their fill colour")
		return solid()
	}
	return solid()
}

// gradientPaint returns p, the paint of a gradient ([odf.Gradient.Paint],
// [odf.Gradient.Fade]), with the warning near for one drawn as another kind and
// another for one of sampled stops.
func (r *reader) gradientPaint(p shape.Paint, near string, sampled bool) *shape.Paint {
	if near != "" {
		r.warn(near, warn.ContentUnsupported, warn.Approximated, near)
	}
	if sampled {
		r.warn("gradient-stops", warn.LimitReached, warn.Approximated, typeset.SampledStops)
	}
	return &p
}

// hatchArt draws a hatch's lines over the area ops encloses within box, painted
// under onPage ([office.Hatch.Draw]), nil for no hatch.
type hatchArt func(ctx context.Context, ops []typeset.PathOp, box typeset.Rect, onPage typeset.Matrix) []typeset.Fragment

// shapeHatch returns the hatch the graphic properties p fill a shape with
// (ODF 1.3, Part 3, 20.145 draw:fill-hatch-name, 16.42.5 draw:hatch), nil
// for another fill: its lines draw:distance apart through the top-left
// corner of the shape's box, clipped to the shape, as Calc draws them, over
// the colour [reader.shapePaint] paints under a solid hatch.
//
// # Corpus evidence
//
//   - probe, ods: through gotenberg/gotenberg:9.10.3, Calc draws a
//     rectangle's horizontal hatch of draw:distance 0.5 cm in 0.1-point
//     lines 14.2 points apart from the shape's top edge.
func (r *reader) shapeHatch(p odf.Props) hatchArt {
	if p.Get("draw:fill") != "hatch" {
		return nil
	}
	alpha, graded := r.drawStyles().Opacity(p)
	var fade *shape.Paint
	if graded != nil {
		fade = r.gradientPaint(graded.Fade(limits.BudgetFrom(r.ctx), typeset.Color{A: 1}))
	}
	lines := r.drawStyles().Hatch(p.Get("draw:fill-hatch-name")).Lines(1, alpha)
	return func(ctx context.Context, ops []typeset.PathOp, box typeset.Rect, onPage typeset.Matrix) []typeset.Fragment {
		drawn := lines.Draw(ctx, ops, box, onPage)
		if fade != nil {
			return shape.Faded(ops, box, fade.Placed(ctx, onPage, nil), drawn)
		}
		return drawn
	}
}

// hairlineWidth is the width a hairline's arrowheads and dashes are sized
// for: half a point.
const hairlineWidth = 0.5

// shapeLine reads the stroke of graphic properties p (ODF 1.3, Part 3,
// 20.167 draw:stroke, 20.410 svg:stroke-width, 20.408 svg:stroke-color,
// 20.168 draw:stroke-dash, 20.146 and 20.143 the markers), nil for none:
// a stroke no style sets is a solid hairline, as LibreOffice's item pool
// gives it.
func (r *reader) shapeLine(p odf.Props) *shape.Line {
	stroke, ok := p.Lookup("draw:stroke")
	if !ok {
		stroke = "solid"
	}
	if stroke == "none" {
		return nil
	}
	w, _ := odf.Length(p.Get("svg:stroke-width"))
	w = max(w, 0)
	c, ok := odf.ParseColor(p.Get("svg:stroke-color"))
	if !ok {
		c = odf.ShapeStroke
	}
	s := &shape.Line{Width: w, Color: typeset.Color(c.CSS()), Join: typeset.RoundJoin}
	if v, ok := odf.Percent(p.Get("svg:stroke-opacity")); ok {
		s.Color.A = math.Max(0, math.Min(1, v))
	}
	if w == 0 {
		s.Width, s.Hairline = hairlineWidth, true
	}
	if stroke == "dash" {
		s.Dash = r.drawStyles().DashArray(p.Get("draw:stroke-dash"), s.Width)
	}
	switch p.Get("svg:stroke-linecap") {
	case "round":
		s.Cap = typeset.RoundCap
	case "square":
		s.Cap = typeset.SquareCap
	}
	s.Head.Outline = r.drawStyles().LineEnd(r.ctx, p, "start", odf.MarkerWidth, r.warn)
	s.Tail.Outline = r.drawStyles().LineEnd(r.ctx, p, "end", odf.MarkerWidth, r.warn)
	return s
}

// stroke returns the fragments that stroke ops with s, nil for no line, the
// ends of the line charged to mem.
func stroke(mem *limits.Budget, ops []typeset.PathOp, s *shape.Line) []typeset.Fragment {
	if s == nil || s.Color.A <= 0 || len(ops) < 2 {
		return nil
	}
	return shape.Stroke(mem, ops, *s)
}

// bounds returns the bounding box of the points pts, grown by pad.
func bounds(pts [][2]float64, pad float64) typeset.Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range pts {
		x0, y0 = math.Min(x0, p[0]), math.Min(y0, p[1])
		x1, y1 = math.Max(x1, p[0]), math.Max(y1, p[1])
	}
	if math.IsInf(x0, 0) {
		return typeset.Rect{}
	}
	return typeset.Rect{X: x0 - pad, Y: y0 - pad, Width: x1 - x0 + 2*pad, Height: y1 - y0 + 2*pad}
}

// lineEnds reads a line's or a connector's svg:x1, svg:y1, svg:x2 and
// svg:y2 (ODF 1.3, Part 3, 19.568 to 19.573), moved by (dx, dy).
func lineEnds(el *odf.Element, dx, dy float64) (x1, y1, x2, y2 float64, ok bool) {
	x1, ok1 := odf.Length(el.A(odf.NSSVG, "x1"))
	y1, ok2 := odf.Length(el.A(odf.NSSVG, "y1"))
	x2, ok3 := odf.Length(el.A(odf.NSSVG, "x2"))
	y2, ok4 := odf.Length(el.A(odf.NSSVG, "y2"))
	return x1 + dx, y1 + dy, x2 + dx, y2 + dy, ok1 && ok2 && ok3 && ok4
}

// lineEndsArt returns the [shapeArt.ends] of the line ends of s on the outlines
// of paths, nil for a stroke without any.
//
// # Corpus evidence
//
//   - probe, ods: the print range takes in the whole line end of a line and
//     of a polyline: one whose half lies over a row no cell fills, one ten
//     times as long as it is wide past the end of its line, one centered on
//     it. On a right-to-left sheet the line lies where it does without its
//     ends.
func lineEndsArt(s *shape.Line, paths func(context.Context) []shape.Path) func(context.Context, typeset.Matrix) (typeset.Rect, bool) {
	if s == nil || (s.Head.Outline == nil && s.Tail.Outline == nil) {
		return nil
	}
	return func(ctx context.Context, m typeset.Matrix) (typeset.Rect, bool) {
		var ops []typeset.PathOp
		for _, p := range paths(ctx) {
			if p.Stroke {
				ops = append(ops, p.Ops...)
			}
		}
		return shape.EndsBounds(limits.BudgetFrom(ctx), ops, s.Head.Outline, s.Tail.Outline, m)
	}
}

// lineArt draws a draw:line or draw:connector (ODF 1.3, Part 3, 10.3.3 and
// 10.3.10) as the straight line between its ends, with its arrowheads.
func lineArt(el *odf.Element, s *shape.Line, dx, dy float64) (shapeArt, bool) {
	x1, y1, x2, y2, ok := lineEnds(el, dx, dy)
	if !ok {
		return shapeArt{}, false
	}
	if s == nil {
		s = &shape.Line{}
	}
	ops := typeset.LineOps(x1, y1, x2, y2)
	return shapeArt{
		bounds: bounds([][2]float64{{x1, y1}, {x2, y2}}, s.Width),
		ends:   lineEndsArt(s, func(context.Context) []shape.Path { return []shape.Path{{Ops: ops, Stroke: true}} }),
		draw: func(ctx context.Context, _ view) []typeset.Fragment {
			return stroke(limits.BudgetFrom(ctx), ops, s)
		},
	}, true
}

// measureArt draws a draw:measure (ODF 1.3, Part 3, 10.3.12) of graphic
// properties p, its points moved by (dx, dy), as Calc prints it
// ([odf.LayMeasure]).
func (r *reader) measureArt(el *odf.Element, p odf.Props, dx, dy float64) (shapeArt, bool) {
	m, ok := odf.LayMeasure(r.ctx, el, p, r.drawStyles(), odf.CalcMeasure, odf.MeasureTextStyle(r.styles, odf.ScopeContent, el, true), r.fonts)
	if !ok {
		return shapeArt{}, false
	}
	b := m.Bounds
	b.X, b.Y = b.X+dx, b.Y+dy
	art := shapeArt{bounds: b, draw: func(context.Context, view) []typeset.Fragment { return m.Draw(dx, dy) }}
	if m.Text != "" {
		art.text = office.Caption(limits.BudgetFrom(r.ctx), m.Text)
	}
	return art, true
}

// geometryArt draws a shape of a box: a custom shape's enhanced geometry,
// a rectangle, an ellipse, a polygon, polyline or path, in the box svg:x,
// svg:y, svg:width and svg:height give, under its draw:transform, moved
// by (dx, dy), filled with paint and hatch, nil for none.
//
// # Corpus evidence
//
//   - libreoffice/ods chart2/moving-type.ods: Calc prints a draw:caption
//     beside the chart, its box, its callout line and its text.
func (r *reader) geometryArt(el *odf.Element, paint *shape.Paint, hatch hatchArt, s *shape.Line, dx, dy float64) (shapeArt, bool) {
	x, _ := odf.Length(el.A(odf.NSSVG, "x"))
	y, _ := odf.Length(el.A(odf.NSSVG, "y"))
	w, okW := odf.Length(el.A(odf.NSSVG, "width"))
	h, okH := odf.Length(el.A(odf.NSSVG, "height"))
	if !okW || !okH || w < 0 || h < 0 || (w == 0 && h == 0) {
		return shapeArt{}, false
	}
	box := odf.ShapeBox(el, typeset.Rect{X: x, Y: y, Width: w, Height: h})
	x, y, w, h = box.X, box.Y, box.Width, box.Height
	var g *shape.Geometry
	switch el.Name.Local {
	case "custom-shape":
		eg := el.Child(odf.NSDraw, "enhanced-geometry")
		if eg != nil {
			g = odf.ParseGeometry(limits.BudgetFrom(r.ctx), eg)
		}
		if g != nil && !shape.Known(g) {
			r.warn("custom-geometry", warn.ContentUnsupported, warn.Approximated, "the shape type "+strconv.Quote(g.Preset)+" is drawn as its bounding box")
		}
	case "rect":
		g = odf.RoundRect(el, w, h)
	case "caption":
		// A callout: its box and the line to its caption point.
		g = odf.CaptionGeometry(limits.BudgetFrom(r.ctx), el, w, h, odf.Length)
	case "ellipse", "circle":
		g = odf.Ellipse(el)
	case "polyline", "polygon", "path", "regular-polygon":
		g = odf.Outline(limits.BudgetFrom(r.ctx), el)
		if g == nil {
			r.warn("custom-geometry", warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("the outline of draw:%s is drawn as its bounding box", warn.Shown(el.Name.Local)))
		}
		if el.Name.Local == "polyline" {
			paint = nil
		}
	}
	m := typeset.Translate(x, y)
	if tr := el.A(odf.NSDraw, "transform"); tr != "" {
		t, ok := odf.ParseTransform(tr, odf.Length)
		if !ok {
			r.warn("transform", warn.ContentUnsupported, warn.Approximated, "a draw:transform that does not parse is not applied")
		} else {
			m = m.Then(t)
		}
	}
	m = m.Then(typeset.Translate(dx, dy))
	if g != nil && g.MirrorH != g.MirrorV && (math.Abs(m.B) > turnEpsilon || math.Abs(m.C) > turnEpsilon) {
		// LibreOffice mirrors a turned custom shape about the page's axis
		// through its centre, after the turn: the geometry's own mirror,
		// undone, then mirrored on the page.
		cx, cy := m.ApplyXY(w/2, h/2)
		local, page := typeset.Matrix{A: -1, D: 1, E: w}, typeset.Matrix{A: -1, D: 1, E: 2 * cx}
		if g.MirrorV {
			local, page = typeset.Matrix{A: 1, D: -1, F: h}, typeset.Matrix{A: 1, D: -1, F: 2 * cy}
		}
		m = local.Then(m).Then(page)
	}
	pts := outlinePoints(r.ctx, g, m, w, h)
	pad := 0.0
	if s != nil {
		pad = s.Width / 2
	}
	local := func(ctx context.Context, box typeset.Rect, _ view) []typeset.Fragment {
		var out []typeset.Fragment
		paths := shape.Paths(ctx, g, box)
		var placed shape.Paint
		if paint != nil {
			placed = paint.Placed(ctx, m, paths)
		}
		for _, path := range paths {
			if ctx.Err() != nil {
				return nil
			}
			if path.Fill && paint != nil {
				out = append(out, shape.Fill(path.Ops, box, placed.Shaded(path.Mode))...)
			}
			if path.Fill && hatch != nil {
				out = append(out, hatch(ctx, path.Ops, box, m)...)
			}
			if path.Stroke {
				out = append(out, stroke(limits.BudgetFrom(ctx), path.Ops, s)...)
			}
		}
		return out
	}
	lin := m
	lin.E, lin.F = 0, 0
	return shapeArt{
		bounds: bounds(pts, pad),
		ends:   lineEndsArt(s, func(ctx context.Context) []shape.Path { return shape.Paths(ctx, g, typeset.Rect{Width: w, Height: h}) }),
		draw: func(ctx context.Context, v view) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: local(ctx, typeset.Rect{Width: w, Height: h}, v.in(m))}}
		},
		logic: &logicBox{x: m.E, y: m.F, w: w, h: h, lin: lin, local: local},
	}, true
}

// outlinePoints returns the points of the outline of g in a box w by h,
// through m: the box's corners for no geometry, else the ends and control
// points of its paths. Their bounds are the box Calc gives the shape on
// the sheet (its bound rectangle), which it mirrors on a right-to-left
// sheet ([sheet.Drawing.Painted]): a turned polyline's own extent, not
// that of the turned box its points are fitted to.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf137081_RTL_page_anchored.ods prints its
//     turned polyline with the left edge of its points where its turned
//     box's left edge lies, where the polyline of the same sheet left to
//     right ends at its box's right edge.
//   - probe, ods: that polyline, and a rectangle of its box and turn, on
//     a sheet left to right and right to left with a value in A1: the
//     right-to-left polyline lies 19 points left of where mirroring its
//     turned box puts it; the rectangles lie where litho puts them.
func outlinePoints(ctx context.Context, g *shape.Geometry, m typeset.Matrix, w, h float64) [][2]float64 {
	var pts [][2]float64
	if g != nil {
		var drawn limits.Drawn
		defer drawn.Release(limits.BudgetFrom(ctx))
		for _, path := range shape.Paths(limits.WithDrawn(ctx, &drawn), g, typeset.Rect{Width: w, Height: h}) {
			for _, op := range path.Ops {
				for _, p := range op.P[:op.Kind.Points()] {
					px, py := m.ApplyXY(p.X, p.Y)
					pts = append(pts, [2]float64{px, py})
				}
			}
		}
	}
	if len(pts) == 0 {
		for _, c := range [][2]float64{{0, 0}, {w, 0}, {0, h}, {w, h}} {
			px, py := m.ApplyXY(c[0], c[1])
			pts = append(pts, [2]float64{px, py})
		}
	}
	return pts
}

// drawStyles returns the document's gradients, dashes and markers, read
// once.
func (r *reader) drawStyles() *odf.DrawStyles {
	if r.draw == nil {
		r.draw = odf.NewDrawStyles(limits.BudgetFrom(r.ctx), r.pkg)
	}
	return r.draw
}

// colHidden reports a hidden column c of the table read.
func (ts *tableState) colHidden(c int) bool {
	for _, col := range ts.sh.Columns {
		if col.First <= c && c <= col.Last {
			return col.Hidden
		}
	}
	return false
}

// transformedPicture adds the picture pic of the frame el, of size w by h,
// drawn under the draw:transform tr (ODF 1.3, Part 3, 19.228) from the
// corner of its anchor cell at, or the sheet's origin when at is nil.
func (r *reader) transformedPicture(ts *tableState, el *odf.Element, at *sheet.Anchor, pic *layout.Picture, tr string, w, h float64) {
	m, ok := odf.ParseTransform(tr, odf.Length)
	if !ok {
		r.warn("transform", warn.ContentUnsupported, warn.Approximated, "a draw:transform that does not parse is not applied")
		m = typeset.Identity
	}
	x, _ := odf.Length(el.A(odf.NSSVG, "x"))
	y, _ := odf.Length(el.A(odf.NSSVG, "y"))
	m = typeset.Translate(x, y).Then(m)
	if at != nil {
		m = m.Then(typeset.Translate(ts.colLeft(at.Column), ts.rowY))
	}
	pts := make([][2]float64, 0, 4)
	for _, c := range [][2]float64{{0, 0}, {w, 0}, {0, h}, {w, h}} {
		px, py := m.ApplyXY(c[0], c[1])
		pts = append(pts, [2]float64{px, py})
	}
	lin := m
	lin.E, lin.F = 0, 0
	r.place(ts, el, at, shapeArt{
		bounds: bounds(pts, 0),
		draw: func(ctx context.Context, _ view) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: pic.Paint(ctx, typeset.Rect{Width: w, Height: h})}}
		},
		logic: &logicBox{x: m.E, y: m.F, w: w, h: h, lin: lin, local: func(ctx context.Context, box typeset.Rect, _ view) []typeset.Fragment {
			return pic.Paint(ctx, box)
		}},
		picture: true,
	})
}
