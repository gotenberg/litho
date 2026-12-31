package svg

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// textFit is the textLength of an element of a text (SVG 2, 11.5): the length
// its characters are fitted to, by the room between them or, for a
// lengthAdjust of spacingAndGlyphs, by scaling them too.
type textFit struct {
	length float64
	glyphs bool
	// up is that of the nearest element around it that has one, nil for none.
	up *textFit
	// first and last are the first and the last piece of its characters, last
	// -1 before one is made.
	first, last int
}

// fitOf returns the fit of the element n styled st, up when it has none of
// its own: a textLength that is not above zero is none.
func (r *renderer) fitOf(n *html.Node, st *style, up *textFit) *textFit {
	v, ok := attrOK(n, "textLength")
	if !ok || n.Data == "a" {
		return up
	}
	l, ok := parseCSSLength(v)
	if !ok {
		return up
	}
	w := l.resolve(r.lc(st), axisX)
	if !numeric.PositiveFinite(w) {
		return up
	}
	return &textFit{length: w, glyphs: strings.TrimSpace(attrOf(n, "lengthAdjust")) == "spacingAndGlyphs", up: up, last: -1}
}

// spaces reports whether f, or a fit around it, moves characters apart.
func (f *textFit) spaces() bool {
	for ; f != nil; f = f.up {
		if !f.glyphs {
			return true
		}
	}
	return false
}

// textCluster is what a textLength moves and a rotate turns as one: the glyphs
// [i, j) of run, those of a character with its marks or of a ligature. x is
// its distance from the start of its piece as its font sets it, in user units,
// adv its advance and angle its turn, in radians. by is how much further a
// textLength moves it.
type textCluster struct {
	run               *typeset.Text
	i, j              int
	x, adv, angle, by float64
	// pen is its distance from the origin of run, in the units of run.
	pen float64
}

// addClusters records the clusters of the glyphs of sp, a span of para, which
// p.runs ends with, in their visual order.
func (r *renderer) addClusters(p *piece, para *text.Paragraph, sp *text.Span) {
	run := p.runs[len(p.runs)-1]
	if !r.pass(len(run.Glyphs), clusterCost) {
		return
	}
	var starts []int
	for i := sp.Start; i < sp.End; i++ {
		if para.ClusterStart(i) {
			starts = append(starts, i)
		}
	}
	if sp.RTL {
		slices.Reverse(starts)
	}
	g, pen := 0, 0.0
	for _, c := range starts {
		// A control character has no glyph.
		if !unicode.IsControl(para.Rune(c)) && g < len(run.Glyphs) {
			tc := textCluster{run: run, i: g, pen: pen, x: float64((run.Origin.X + pen) * p.scale)}
			for g++; g < len(run.Glyphs) && !run.Glyphs[g].HasText(); g++ {
			}
			tc.j = g
			if k := c - p.from; k < len(p.angles) {
				tc.angle = p.angles[k]
			}
			p.clusters = append(p.clusters, tc)
		}
		pen += para.Advance(c)
	}
}

// advance returns the advance of p, scaled by its stretch.
func (p *piece) advance() float64 { return float64(p.width * p.stretch) }

// fitted returns the transform that draws p, laid out as a horizontal line in
// the widths of its font, at its stretch and in its writing mode.
func (p *piece) fitted() typeset.Matrix {
	m := typeset.Matrix{A: p.stretch, D: 1, E: float64(p.x * (1 - p.stretch))}
	if p.mode != css.HorizontalTB {
		m = m.Then(lineTurn(p.mode))
	}
	return m
}

// fitPieces fits the pieces of the elements of fits, an element after those
// inside it, to their textLength, by the algorithm of SVG 2, 11.5: it sets
// their stretch, moves their clusters apart, and moves each piece along the
// line.
//
// The text is fitted before its x attributes place it, as if it had none, and
// what an inner element with a textLength holds counts as one character of the
// outer one.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 sets "HHH", 43.34 px wide, with a textLength
//     of 100 at 0, 42.77 and 85.55. The room each character of an element
//     takes stays after its last one, before the text that follows it. An
//     outer element adds its own room after the first character of an inner
//     one, and scales the places of its characters, not their glyphs. A
//     ligature moves as one character, and so do the letters of an Arabic
//     word, away from those they join.
func (r *renderer) fitPieces(pieces []*piece, fits []*textFit) {
	// steps holds the distance of each piece from the one before, on a line
	// that no x breaks, and places those of the pieces of one element from
	// its first.
	if !r.pass(len(pieces), 16) {
		return
	}
	steps, places := make([]float64, len(pieces)), make([]float64, len(pieces))
	last := 0.0
	for i, p := range pieces {
		steps[i], last = p.line-last, p.line
		for f := p.fit; f != nil && r.tick(1); f = f.up {
			if f.last < 0 {
				f.first = i
			}
			f.last = i
		}
	}
	for _, f := range fits {
		if f.last < 0 {
			continue
		}
		in, at := pieces[f.first:f.last+1], places[:f.last+1-f.first]
		if !r.tick(len(in)) {
			return
		}
		start, end, x := 0.0, 0.0, 0.0
		for i, p := range in {
			if i > 0 {
				x += steps[f.first+i]
			}
			at[i] = x
			start, end = min(start, x), max(end, x+p.advance())
		}
		order := visual(in)
		n := 0
		var inner *textFit
		for _, i := range order {
			p := in[i]
			switch {
			case p.fittedBy == nil:
				n += len(p.clusters)
			case p.fittedBy != inner:
				n++
			}
			inner = p.fittedBy
		}
		moved := 0.0
		if f.glyphs {
			k := f.length / (end - start)
			if !(k > 0 && k <= maxStretch) {
				continue
			}
			for i, p := range in {
				at[i] = start + float64((at[i]-start)*k)
				if p.fittedBy == nil {
					p.stretch = k
				} else if p.spaced {
					r.moveClusters(p, func(_ int, x float64) float64 { return x * k })
				}
			}
			moved = float64((end - start) * (k - 1))
		} else {
			room := 0.0
			if n > 1 {
				room = (f.length - (end - start)) / float64(n-1)
			}
			inner = nil
			for _, i := range order {
				p := in[i]
				at[i] += moved
				if p.fittedBy == nil {
					r.moveClusters(p, func(k int, x float64) float64 { return x + float64(float64(k)*room) })
					moved += float64(float64(len(p.clusters)) * room)
				} else if p.fittedBy != inner {
					r.moveClusters(p, func(k int, x float64) float64 {
						if k > 0 {
							x += room / p.stretch
						}
						return x
					})
					moved += room
				}
				inner = p.fittedBy
			}
		}
		for i, p := range in {
			p.fittedBy = f
			if i > 0 {
				steps[f.first+i] = at[i] - at[i-1]
			}
		}
		if f.first > 0 {
			steps[f.first] += at[0]
		}
		if f.last+1 < len(steps) {
			steps[f.last+1] += moved - (at[len(in)-1] - x)
		}
	}
	last = 0
	for i, p := range pieces {
		last += steps[i]
		p.line = last
		r.spread(p)
	}
}

// visual returns the indexes of pieces in the order they lie in along their
// line.
func visual(pieces []*piece) []int {
	out := make([]int, len(pieces))
	for i := range out {
		out[i] = i
	}
	slices.SortStableFunc(out, func(a, b int) int { return cmp.Compare(pieces[a].off, pieces[b].off) })
	return out
}

// maxStretch bounds how much a textLength widens glyphs. Anti-DoS guard, not
// spec-mandated: past it a line of the smallest glyphs a page shows is wider
// than any page, and the coordinates of what is drawn stay finite.
const maxStretch = 1e6

// moveClusters moves each cluster of p to where to puts it, given its index
// and its distance from the start of p.
func (r *renderer) moveClusters(p *piece, to func(k int, x float64) float64) {
	if len(p.clusters) == 0 || !r.tick(len(p.clusters)) {
		return
	}
	p.spaced = true
	for k := range p.clusters {
		c := &p.clusters[k]
		c.by = to(k, c.x+c.by) - c.x
	}
	last := p.clusters[len(p.clusters)-1]
	p.width = last.x + last.by + last.adv
}

// spread moves the glyphs of p to where its clusters are.
func (r *renderer) spread(p *piece) {
	if !p.spaced {
		return
	}
	var run *typeset.Text
	for _, c := range p.clusters {
		if c.run != run {
			run = c.run
			if !r.hold(len(run.Glyphs), glyphCost) {
				return
			}
			run.CloneGlyphs()
		}
		for i := c.i; i < c.j; i++ {
			run.Glyphs[i].X += c.by / p.scale
		}
	}
}

// textCell is a cluster of a piece drawn on its own: a run of its glyphs, in
// the units of the piece's runs, the middle of its advance at 0 on its
// baseline, half its advance in user units, and the transform that puts it in
// its place.
type textCell struct {
	run  *typeset.Text
	half float64
	m    typeset.Matrix
}

// cells returns the clusters of p, each turned by its rotate about its origin.
//
// Those of a piece a path carries are set upright on it (SVG 2, 11.8.3): the
// midpoint of a cluster's advance at its distance along the path, turned to the
// path's direction there and moved off it by the piece's y. One whose midpoint
// falls off the path is not drawn. Its rotate turns it about that midpoint.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 scales a turned character of a text of
//     spacingAndGlyphs along the line, which slants it, and one on a path
//     along its own baseline before it turns it.
func (r *renderer) cells(p *piece) []textCell {
	if !r.hold(len(p.clusters), textCellCost) {
		return nil
	}
	var out []textCell
	for _, c := range p.clusters {
		half := float64(c.adv / 2)
		x := c.x + c.by
		turn := typeset.Matrix{A: 1, D: 1}
		if c.angle != 0 {
			turn = r.charTurn(p, c.angle, half)
		}
		var m typeset.Matrix
		if p.path == nil {
			m = typeset.Translate(half, 0).Then(turn).Then(typeset.Matrix{A: p.stretch, D: 1, E: p.x + float64(x*p.stretch), F: p.y})
			if p.mode != css.HorizontalTB {
				m = m.Then(lineTurn(p.mode))
			}
		} else {
			pt, angle, ok := p.path.at(p.path.start + p.x + float64(x*p.stretch) + float64(half*p.stretch))
			if !ok {
				continue
			}
			m = typeset.Translate(0, p.y).Then(rotation(angle).Then(typeset.Translate(pt.X, pt.Y)))
			if p.stretch != 1 || c.angle != 0 {
				m = scale(p.stretch, 1).Then(turn).Then(m)
			}
		}
		run := *c.run
		y := c.run.GlyphY(c.i)
		run.Origin = typeset.Point{X: -half / p.scale, Y: y + c.run.Origin.Y}
		run.DropGlyphs()
		run.AppendGlyphs(c.run, c.i, c.j)
		pen := c.pen + c.by/p.scale
		for i := range run.Glyphs {
			run.Glyphs[i].X -= pen
			run.SetGlyphY(i, run.GlyphY(i)-y)
		}
		out = append(out, textCell{run: &run, half: half, m: m})
	}
	return out
}

// charTurn returns the turn of a character of p by its rotate, angle, in the
// coordinates of its [textCell], half its advance from its origin.
//
// A character turns about its origin on its baseline. Chromium turns one of a
// vertical text about the point that is its origin when the box of its element,
// as it lies on the drawing, holds a horizontal text: on the left edge of the
// box, the ascent of the font below its top.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 turns the A of Liberation Sans at 16px, whose
//     sideways baseline starts at (54.5, 20), about (51.5, 34), in vertical-rl
//     and sideways-rl, with a rotate of 30 and of 90, the ascent being 14px
//     and the descent 3px, and 日 about the point as far from its own box; in
//     sideways-lr about (46, 63.33), its baseline from (60, 60) to (60,
//     49.33).
func (r *renderer) charTurn(p *piece, angle, half float64) typeset.Matrix {
	turn := rotation(angle)
	if p.mode == css.HorizontalTB || p.path != nil {
		return turn
	}
	_, ascent, descent := r.lineMetrics(p.st, p.unit)
	x, y := ascent, descent
	if p.mode == css.SidewaysLR {
		x, y = float64(half*2)-ascent, -ascent
	}
	// The cell is turned about its origin before it is moved there.
	return typeset.Translate(-x, -y).Then(turn).Then(typeset.Translate(x, y))
}

// rotation returns the turn by angle, in radians.
func rotation(angle float64) typeset.Matrix {
	cos, sin := detmath.Cos(angle), detmath.Sin(angle)
	return typeset.Matrix{A: cos, B: sin, C: -sin, D: cos}
}

// rotateOf returns the angles of the rotate attribute of n, in radians, those
// of its characters in order, the last for every one that follows (SVG 2,
// 11.4.2). A list that holds anything but numbers is none.
func (r *renderer) rotateOf(n *html.Node) []float64 {
	v, ok := attrOK(n, "rotate")
	// Neither element has positioning attributes (SVG 2, 11.8.1).
	if !ok || n.Data == "textPath" || n.Data == "a" {
		return nil
	}
	if len(v) >= chargeStep && !r.pass(len(v), lengthCost) {
		return nil
	}
	l, ok := parseNumberList(v, len(v))
	if !ok {
		return nil
	}
	for i := range l {
		l[i] = l[i] * math.Pi / 180
	}
	return l
}
