package svg

import (
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/textdeco"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// thickness says what a text-decoration-thickness measures a line by.
type thickness uint8

const (
	thicknessAuto thickness = iota
	thicknessFromFont
	thicknessLength
)

// decoration is the text-decoration of an element. Its color is read
// nowhere: the lines take the fill and the stroke of the element.
type decoration struct {
	lines css.TextDecoration
	style css.DecorationStyle
	kind  thickness
	thick length
}

// apply sets the longhand prop of d to v, and reports whether v is valid.
func (d *decoration) apply(prop, v string) bool {
	switch prop {
	case "text-decoration-line":
		lines, ok := css.ParseDecorationLine(v)
		if ok {
			d.lines = lines
		}
		return ok
	case "text-decoration-style":
		s, ok := css.ParseDecorationStyle(v)
		if ok {
			d.style = s
		}
		return ok
	}
	switch strings.ToLower(v) {
	case "auto":
		d.kind = thicknessAuto
		return true
	case "from-font":
		d.kind = thicknessFromFont
		return true
	}
	l, ok := css.ParseLength(v)
	if ok {
		d.kind, d.thick = thicknessLength, length{u: unitCSS, css: l}
	}
	return ok
}

// decorations are the decorations the text of an element shows: that of the
// element, or of its nearest ancestor that has one, and those further up (CSS
// Text Decoration 3, 2.1). by is the values of the element it is of, whose
// fill and stroke paint them all.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 paints a line-through a red group declares
//     and the underline of a blue tspan inside it both blue, on the tspan
//     alone; a tspan of text-decoration: none keeps the lines and the paint
//     of its text. It reads text-decoration-color, text-underline-offset,
//     text-underline-position and text-decoration-skip-ink on no SVG text.
type decorations struct {
	decoration
	by *values
	up *decorations
}

// spacingOf returns the length of a letter-spacing or a word-spacing of an
// HTML element.
func spacingOf(d css.Dimension) length {
	if !d.IsLength() {
		return length{}
	}
	return length{u: unitCSS, css: css.LengthOf(d)}
}

// linePaint paints the lines of decorations: fill, nil for none, and stroke,
// nil for none, whose outline a paint server fills when it is not nil, first
// under the fill where strokeFirst says so.
type linePaint struct {
	fill, outline *typeset.Fill
	stroke        *typeset.Stroke
	strokeFirst   bool
}

// decorationPaint returns what paints the lines of the text styled st, nil
// when it has none, or none that shows. box is the bounding box of the text
// element, and alpha the opacity its sink carries.
func (r *renderer) decorationPaint(st *style, box bbox, alpha float64) *linePaint {
	if st.decorations == nil {
		return nil
	}
	by := &style{values: st.decorations.by, node: st.node}
	stroke, outline := r.strokeOf(by, box)
	out := &linePaint{fill: withAlpha(r.fillOf(by, box), alpha), strokeFirst: by.strokeFirst}
	if outline == nil {
		out.stroke = strokeAlpha(stroke, alpha)
	} else if out.outline = withAlpha(outline, alpha); out.outline != nil {
		out.stroke = stroke
	}
	if out.fill == nil && out.stroke == nil {
		return nil
	}
	return out
}

// decorate paints the lines of the decorations of p among which with paint,
// nil for none, along its cell g, or along the whole piece when g is nil. m
// maps the units of g or of p to those of s, which the paint is in.
func (r *renderer) decorate(p *piece, g *textCell, paint *linePaint, which css.TextDecoration, s sink, m typeset.Matrix) {
	if paint == nil {
		return
	}
	r.eachLine(p, g, which, func(l textLineShape) {
		s := s
		if len(l.clip) > 0 {
			inner, done := r.openGroup(s, 1, &typeset.Path{Ops: mapped(l.clip, m), Fill: &typeset.Fill{Rule: typeset.NonZero}}, effects{})
			defer done()
			s = inner
		}
		fill := func() {
			switch {
			case paint.fill == nil:
			case l.pen == nil:
				r.emitPaint(s, &typeset.Path{Ops: mapped(l.ops, m), Fill: paint.fill})
			case paint.fill.Shading == nil && paint.fill.Tiling == nil:
				pen := *l.pen
				pen.Color = paint.fill.Color
				r.emit(s.with(m), &typeset.Path{Ops: l.ops, Stroke: &pen})
			default:
				r.emitStrokeOutline(s, l.ops, l.pen, paint.fill, m)
			}
		}
		if !paint.strokeFirst {
			fill()
		}
		if paint.stroke != nil {
			r.strokeRun(r.lineOutline(l), paint.stroke, paint.outline, s, m)
		}
		if paint.strokeFirst {
			fill()
		}
	})
}

// decorationOutlines returns the outlines of the lines of the decorations of
// p, along g or the whole piece ([renderer.decorate]). A dashed or wavy one
// does not stop at the glyphs it crosses, which are of the same outline.
func (r *renderer) decorationOutlines(p *piece, g *textCell) [][]typeset.PathOp {
	var out [][]typeset.PathOp
	r.eachLine(p, g, css.Underline|css.Overline|css.LineThrough, func(l textLineShape) {
		out = append(out, r.lineOutline(l))
	})
	return out
}

// textLineShape is one line of a decoration: ops filled when pen is nil, else
// stroked with it, inside clip where it holds anything.
type textLineShape struct {
	ops, clip []typeset.PathOp
	pen       *typeset.Stroke
}

// lineOutline returns the outline of l.
func (r *renderer) lineOutline(l textLineShape) []typeset.PathOp {
	if l.pen == nil {
		return l.ops
	}
	out, err := strokeOutline(r.d.mem, l.ops, l.pen)
	if err != nil {
		r.err, r.full = err, true
	}
	return out
}

// eachLine calls draw with each line of the decorations of p among which, in
// the coordinates p is drawn in, or those of g when it is not nil.
//
// Chromium places the lines in the pixels the text is shown at, at the font
// size and the ascent of the text they decorate, whatever element declares
// them; a thickness that is no percentage is in pixels too, unscaled.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws the lines of Liberation Sans of 7 to
//     50 px at these places, under transforms of 0.5 to 3 times: at 24 px,
//     an underline 2.4 px thick from 2 px below the baseline, an overline
//     down from 24 px above it, a line-through down from 8.53 px above it;
//     10 px text scaled by 2 has a line of 1px a pixel thick, and one of 10%
//     two pixels thick.
//   - probe, html: Chromium 156 draws the underline of a text on its central
//     baseline, horizontal or vertical, 3 px below the alphabetic one at 16
//     px and 7 at 40, and its overline a pixel higher where its height is
//     odd: 33 vertical texts of Liberation Sans and Serif and DejaVu Sans, of
//     9 to 40 px. The two trade places in a text of ja or ko. On the middle
//     baseline the overline is a pixel higher at each of seven sizes.
func (r *renderer) eachLine(p *piece, g *textCell, which css.TextDecoration, draw func(textLineShape)) {
	if p.st.decorations == nil || p.width <= 0 {
		return
	}
	// The lines depend on the size the drawing is shown at.
	r.hostUsed = true
	unit := p.unit
	if !numeric.PositiveFinite(unit) {
		unit = 1
	}
	_, ascent, descent := r.lineMetrics(p.st, unit)
	t := &decoratedText{r: r, p: p, g: g, k: unit * css.Pt, x: p.x, y: p.y, w: p.width, ascent: ascent, descent: descent}
	if g != nil {
		t.x, t.y, t.w = -g.half, 0, 2*g.half
	} else if p.mode != css.HorizontalTB {
		// Blink turns the text about the corner of its box, and draws the
		// patterns between the pixels from there.
		left, top := -p.y-descent, p.x
		if p.mode == css.SidewaysLR {
			left, top = p.y-ascent, -p.x-p.width
		}
		t.sx, t.sy = (left-p.x)*t.k, (top-p.y+ascent)*t.k
	}
	t.x, t.y, t.w, t.ascent, t.descent = t.x*t.k, t.y*t.k, t.w*t.k, t.ascent*t.k, t.descent*t.k
	dominant := p.st.dominantIn(p.mode)
	t.central = dominant == baselineCentral
	if dominant == baselineCentral || dominant == baselineMiddle {
		above := float64((ascent - r.baselineOf(p.st, dominant, unit)) * unit)
		t.raised = above-math.Floor(above) > pixelSlack
	}
	t.over = t.central && eastAsian(p.st.lang)
	for d := p.st.decorations; d != nil && !r.stop(); d = d.up {
		thick := r.thicknessOf(d.decoration, p, unit)
		if thick <= 0 {
			continue
		}
		for _, line := range [...]css.TextDecoration{css.Underline, css.Overline, css.LineThrough} {
			if d.lines&which&line != 0 {
				t.line(line, d.style, thick, draw)
			}
		}
	}
}

// thicknessOf returns the thickness, in points of the text shown, of the
// lines of d on p, unit pixels a user unit.
func (r *renderer) thicknessOf(d decoration, p *piece, unit float64) float64 {
	size := float64(p.st.fontSize * unit)
	switch {
	case d.kind == thicknessLength:
		lc := r.lc(p.st)
		lc.vw = size
		return math.Floor(d.thick.resolve(lc, axisX)+0.5) * css.Pt
	case d.kind == thicknessFromFont && p.underline > 0:
		return p.underline * unit * css.Pt
	}
	return size / 10 * css.Pt
}

// eastAsian reports a language Chromium draws the underline of a text on the
// central baseline above it for, on the right of a vertical one, and its
// overline below: Japanese and Korean.
func eastAsian(lang string) bool {
	primary, _, _ := strings.Cut(lang, "-")
	return strings.EqualFold(primary, "ja") || strings.EqualFold(primary, "ko")
}

// decoratedText is a text the lines of a decoration run along, from x to x+w
// on the baseline y, all in points of the text shown, k of them a user unit.
type decoratedText struct {
	r                        *renderer
	p                        *piece
	g                        *textCell
	k                        float64
	x, y, w, ascent, descent float64
	// central reports a text whose dominant baseline is the central one, and
	// over one whose underline and overline trade places ([eastAsian]).
	central, over bool
	// raised reports a text whose overline lies a pixel higher: one whose
	// ascent above that baseline, or the middle one, is no whole number of
	// pixels.
	raised bool
	// sx and sy move a point to where whole pixels are those the patterns
	// start and end on.
	sx, sy float64
	// gaps are those the glyphs leave between top and bottom, wider by
	// widen, kept for the line of another decoration at the same place.
	gaps               [][2]float64
	top, bottom, widen float64
	crossed            bool
}

// line calls draw with the line of a decoration of style, thick points thick.
func (t *decoratedText) line(line css.TextDecoration, style css.DecorationStyle, thick float64, draw func(textLineShape)) {
	const px = css.Pt
	px0 := func(v float64) float64 { return float64(math.Floor(v/px+pixelSlack) * px) }
	var top float64
	second := thick + px
	if t.over && line != css.LineThrough {
		line = css.Underline + css.Overline - line
	}
	switch line {
	case css.Underline:
		top = t.y + float64(max(math.Ceil(float64(thick/px/2)-pixelSlack), 1)*px)
		if t.central {
			// It lies a pixel under the em box, in whole pixels from the
			// top of the text.
			top = t.y - t.ascent + px0(float64((t.ascent+t.descent)/2)+float64(t.p.st.fontSize*t.k/2)+px)
		}
	case css.Overline:
		top, second = t.y-t.ascent-px0(thick), -second
		if t.raised {
			top -= px
		}
	case css.LineThrough:
		top = t.y - t.ascent + float64(t.ascent*2/3) - float64(thick/2)
	}
	b0, b1 := top, top+thick
	var wave textdeco.Wave
	switch style {
	case css.DecorationDouble:
		b0, b1 = min(b0, b0+second), max(b1, b1+second)
	case css.DecorationWavy:
		wave = textdeco.WaveOf(thick, line == css.Underline, line == css.LineThrough)
		b0, b1 = top+wave.Offset-wave.Reach(thick), top+wave.Offset+wave.Reach(thick)
	case css.DecorationSolid, css.DecorationDotted, css.DecorationDashed:
	}
	x0, x1 := t.x, t.x+t.w
	keep := [][2]float64{{x0, x1}}
	whole := true
	switch line {
	case css.Underline:
		if gaps := t.inkGaps(b0, b1, thick); len(gaps) > 0 {
			keep, whole = textdeco.Pieces(x0, x1, gaps), false
		}
	case css.Overline:
		// Chromium tests the glyphs a pixel above the line, as in HTML.
		if gaps := t.inkGaps(b0-px, b1-px, thick); len(gaps) > 0 {
			keep, whole = textdeco.Pieces(x0, x1, gaps), false
		}
	case css.LineThrough:
	}
	if len(keep) == 0 || !t.r.pass(len(keep), typeset.PathOpsCost(5)) {
		return
	}
	back := scale(1/t.k, 1/t.k)
	rects := func(y, h float64) []typeset.PathOp {
		out := make([]typeset.PathOp, 0, 5*len(keep))
		for _, k := range keep {
			out = append(out, typeset.RectOps(typeset.Rect{X: k[0], Y: y, Width: k[1] - k[0], Height: h})...)
		}
		return typeset.MapOps(out, back)
	}
	if style == css.DecorationSolid || style == css.DecorationDouble {
		draw(textLineShape{ops: rects(top, thick)})
		if style == css.DecorationDouble {
			draw(textLineShape{ops: rects(top+second, thick)})
		}
		return
	}
	l := textLineShape{pen: &typeset.Stroke{Width: thick / t.k}}
	if style == css.DecorationWavy {
		l.ops = wave.Ops(x0, x0, x1, top+wave.Offset)
		// The last wave runs past the end.
		whole = false
	} else {
		// Blink strokes a pattern between whole pixels, with a pen of a
		// whole number of them.
		pen := px0(thick + float64(px)/2)
		x0, x1 = px0(x0+t.sx)-t.sx, px0(x1+t.sx)-t.sx
		mid := px0(top+float64(thick/2)+t.sy) - t.sy
		if math.Mod(pen/px, 2) == 1 {
			mid += px / 2
		}
		var dash []float64
		switch {
		case style == css.DecorationDashed:
			dash = textdeco.Dashes(x1-x0, pen)
		case pen > 3*px:
			dash = []float64{0, textdeco.Dots(x1-x0, pen)}
			l.pen.Cap = typeset.RoundCap
			x0 += float64(pen / 2)
		default:
			dash = []float64{pen, pen}
		}
		if x1 <= x0 {
			return
		}
		for i := range dash {
			dash[i] /= t.k
		}
		l.pen.Dash = dash
		l.ops = []typeset.PathOp{
			{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x0, Y: mid}}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x1, Y: mid}}},
		}
	}
	l.ops = typeset.MapOps(l.ops, back)
	if !whole {
		l.clip = rects(b0-thick, b1-b0+float64(2*thick))
	}
	draw(l)
}

// pixelSlack is what a place in pixels may miss a whole number by and still
// count as it.
const pixelSlack = 1e-6

// inkGaps returns the gaps a line from top to bottom leaves where it crosses
// the glyphs of t, as an underline of HTML does: wider by thick, its
// thickness, on each side.
func (t *decoratedText) inkGaps(top, bottom, thick float64) [][2]float64 {
	widen := min(thick, textdeco.MaxInkDilation)
	if t.crossed && t.top == top && t.bottom == bottom && t.widen == widen {
		return t.gaps
	}
	t.gaps, t.top, t.bottom, t.widen, t.crossed = t.gaps[:0], top, bottom, widen, true
	k := t.p.scale * t.k
	cross := func(run *typeset.Text) {
		for i := range run.Glyphs {
			if !t.r.tick(1) {
				return
			}
			if textdeco.Ideographic(run.GlyphText(i)) {
				continue
			}
			ops, err := t.r.glyphOutline(run, i)
			if err != nil {
				continue
			}
			if lo, hi, ok := textdeco.Crossing(typeset.MapOps(ops, scale(k, k)), top, bottom); ok {
				t.gaps = append(t.gaps, [2]float64{lo - widen, hi + widen})
			}
		}
	}
	if t.g != nil {
		cross(t.g.run)
	} else {
		for _, run := range t.p.runs {
			c := t.p.placed(run)
			cross(&c)
		}
	}
	textdeco.SortGaps(t.gaps)
	return t.gaps
}
