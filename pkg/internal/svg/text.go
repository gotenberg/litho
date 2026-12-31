package svg

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxFontSize is the largest font size text is laid out at; a run of a
// larger one is laid out at it and drawn scaled up, as a drawing whose view
// box counts in small units asks.
const maxFontSize = text.MaxFontSize

// posCtx is the positioning attributes of a text or tspan element (SVG
// 1.1, 10.5): its x, y, dx and dy lists, the angles of its rotate, in radians,
// and how many of its characters have been placed.
type posCtx struct {
	lists  [4][]length
	angles []float64
	n      int
}

// textChar is one character of a text element with the style of the
// element it sits in and the positioning elements it sits under, outermost
// first.
type textChar struct {
	r     rune
	st    *style
	chain []*posCtx
	keep  bool
	// pre marks a character under xml:space="preserve", never collapsed.
	pre bool
	// path is the path the character is set along, nil for none.
	path *textPath
	// link is the region of the a element the character sits in, nil
	// for none.
	link *region
	// rise is how far below its line the character's alphabetic baseline
	// lies ([textLine]).
	rise float64
	// fit is that of the innermost element with a textLength it sits in, nil
	// for none.
	fit *textFit
}

// textCtx collects the characters of one text element.
type textCtx struct {
	chars []textChar
	// fits are those of its elements, an element after those inside it, and
	// fit that of the element being collected.
	fits []*textFit
	fit  *textFit
	// link is the region of the a element being collected, nil for none.
	link *region
	// line places the characters of the element being collected.
	line textLine
}

// text draws a text element styled st (SVG 1.1, 10): its characters and
// those of its tspan and a descendants, white space handled as xml:space
// asks (10.15), positioned by the x, y, dx and dy lists of the elements
// they sit in (10.5), shaped run by run with the text package, and
// anchored chunk by chunk by text-anchor (10.9.1), or set along the path
// of a textPath (SVG 2, 11.8). A textLength fits the text of its element
// ([renderer.fitPieces]), and a rotate turns its characters
// ([renderer.cells]).
func (r *renderer) text(n *html.Node, st *style, s sink) {
	if r.d.opts.Fonts == nil {
		r.d.warn(warn.TextNotLaidOut, warn.Omitted, "text is not drawn: no fonts are available")
		return
	}
	pieces, chars := r.textPieces(n, st, identity)
	// The characters that paint are charged with the content that keeps them.
	defer func() { r.visited(chars) }()
	grouped := st.clipPath != "" || st.grouped()
	// The box of the whole element is the one the paint servers of its
	// tspans resolve in too (SVG 1.1, 7.11).
	var box bbox
	if grouped || slices.ContainsFunc(pieces, (*piece).serverPaints) {
		box = r.textBBox(pieces, identity)
	}
	if grouped {
		inner, done := r.open(s, n, st, &box)
		defer done()
		s = inner
	} else {
		s.alpha *= st.opacity
	}
	if s.alpha <= 0 {
		return
	}
	for _, p := range pieces {
		if r.drawPiece(p, box, s) {
			chars -= len(p.text)
		}
	}
}

// measureText is [renderer.textPieces] for a text that is measured, not
// drawn: it starts no link, warns of no missing font and counts its
// characters as visited ([renderer.visited]).
func (r *renderer) measureText(n *html.Node, st *style, m typeset.Matrix) []*piece {
	if r.d.opts.Fonts == nil {
		return nil
	}
	links := len(r.links)
	pieces, chars := r.textPieces(n, st, m)
	r.links = r.links[:links]
	r.visited(chars)
	return pieces
}

// textBBox returns the bounding box, in the coordinates m maps their user
// space to, of the cells of the characters of pieces: their advances by the
// ascent and descent of their fonts (SVG 2, 8.10).
func (r *renderer) textBBox(pieces []*piece, m typeset.Matrix) bbox {
	var b bbox
	for _, p := range pieces {
		if !p.celled() {
			b.addRect(m, p.x, p.y-p.ascent, p.advance(), p.ascent+p.descent)
			continue
		}
		for _, g := range r.cells(p) {
			b.addRect(g.m.Then(m), -g.half, -p.ascent, 2*g.half, p.ascent+p.descent)
		}
	}
	return b
}

// textPieces collects, positions and shapes the characters of the text
// element n styled st, and returns its pieces anchored and how many
// characters it read, white space included. m maps its user space to that of
// the element being drawn.
func (r *renderer) textPieces(n *html.Node, st *style, m typeset.Matrix) ([]*piece, int) {
	tc := &textCtx{line: textLine{root: st, unit: r.unitOf(m)}}
	r.collectText(n, st, nil, tc, attrNS(n, "xml", "space") == "preserve", 0, nil)
	collapseSpaces(tc.chars)
	return r.layoutText(tc), len(tc.chars)
}

// textOutline returns the outlines of the glyphs of the text element n
// styled st, in its user space, to be filled with the nonzero rule: the
// shape text gives a clip path (SVG 1.1, 14.3.5), whose user space m maps
// to that of the element it clips. Characters that are not visible add
// nothing.
func (r *renderer) textOutline(n *html.Node, st *style, m typeset.Matrix) []typeset.PathOp {
	if r.d.opts.Fonts == nil {
		r.d.warn(warn.TextNotLaidOut, warn.Omitted, "text is not drawn: no fonts are available")
		return nil
	}
	var runs [][]typeset.PathOp
	pieces, chars := r.textPieces(n, st, m)
	if r.visited(chars) {
		return nil
	}
	for _, p := range pieces {
		if !p.st.visible {
			continue
		}
		add := func(m typeset.Matrix, outlines ...[]typeset.PathOp) {
			for _, ops := range outlines {
				runs = append(runs, mapped(ops, m))
			}
		}
		if p.celled() {
			for _, g := range r.cells(p) {
				add(g.m, r.scaledOutline(g.run, p.scale))
				add(g.m, r.decorationOutlines(p, &g)...)
			}
			continue
		}
		for _, t := range p.runs {
			c := p.placed(t)
			add(p.fitted(), r.scaledOutline(&c, p.scale))
		}
		if p.lined() {
			for _, g := range r.cells(p) {
				add(g.m, r.decorationOutlines(p, &g)...)
			}
		} else {
			add(p.fitted(), r.decorationOutlines(p, nil)...)
		}
	}
	if len(runs) == 1 {
		return runs[0]
	}
	// The glyphs of two fonts may turn opposite ways, and overlap, as a glyph
	// and a line of its decorations do.
	var out uniter
	for _, ops := range runs {
		out.add(ops, r.turnOf(ops))
	}
	return out.ops
}

// attrNS returns the value of n's attribute key in namespace ns.
func attrNS(n *html.Node, ns, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == ns && a.Key == key {
			return a.Val
		}
	}
	return ""
}

// collectText appends the characters of the element n, styled st, under
// the positioning chain chain, set along path when it is not nil.
func (r *renderer) collectText(n *html.Node, st *style, chain []*posCtx, tc *textCtx, preserve bool, depth int, path *textPath) {
	if depth > maxDepth {
		return
	}
	outer, outerFit := tc.line, tc.fit
	tc.line = r.enterBox(outer, st)
	tc.fit = r.fitOf(n, st, outerFit)
	defer func() {
		if tc.fit != outerFit {
			tc.fits = append(tc.fits, tc.fit)
		}
		tc.line, tc.fit = outer, outerFit
	}()
	pc := &posCtx{angles: r.rotateOf(n)}
	for i, k := range [4]string{"x", "y", "dx", "dy"} {
		// A textPath has no positioning attributes (SVG 2, 11.8.1).
		if v, ok := attrOK(n, k); ok && n.Data != "textPath" {
			if len(v) >= chargeStep && !r.pass(len(v), lengthCost) {
				return
			}
			pc.lists[i], _ = parseLengthList(v)
		}
	}
	chain = append(chain[:len(chain):len(chain)], pc)
	if v := attrNS(n, "xml", "space"); v != "" {
		preserve = v == "preserve"
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == html.TextNode:
			if !r.pass(utf8.RuneCountInString(c.Data), textCharCost) {
				return
			}
			for _, ch := range c.Data {
				switch ch {
				case '\n', '\r', '\t':
					ch = ' '
				}
				tc.chars = append(tc.chars, textChar{r: ch, st: st, chain: chain, keep: true, pre: preserve, path: path, link: tc.link, rise: tc.line.rise, fit: tc.fit})
			}
		case c.Type == html.ElementNode && c.Namespace == "svg" && (c.Data == "tspan" || c.Data == "a"):
			cs := r.computeStyle(c, st)
			if !cs.displayed {
				continue
			}
			outer := tc.link
			if c.Data == "a" {
				if g := r.anchorOf(c); g != nil {
					tc.link = g
				}
			}
			r.collectText(c, cs, chain, tc, preserve, depth+1, path)
			tc.link = outer
		case c.Type == html.ElementNode && c.Namespace == "svg" && c.Data == "textPath" && path == nil:
			cs := r.computeStyle(c, st)
			if !cs.displayed {
				continue
			}
			// A textPath that names no path draws nothing (SVG 2, 11.8.1).
			if tp := r.resolveTextPath(c, cs); tp != nil {
				r.collectText(c, cs, chain, tc, preserve, depth+1, tp)
			}
		}
	}
}

// collapseSpaces applies xml:space="default": runs of spaces collapse to
// one, and leading and trailing spaces go. Line ends and tabs were turned
// into spaces as the characters were collected.
//
// SVG 1.1, 10.15 removes line ends, which joins the words of two lines; CSS
// Text 3, 4.1.3 makes one a space.
//
// # Corpus evidence
//
//   - probe, svg: Chromium 156 counts a space for a line end between two
//     words, between two tspans and between Chinese characters.
func collapseSpaces(chars []textChar) {
	prevSpace := true
	for i := range chars {
		if chars[i].pre {
			prevSpace = chars[i].r == ' '
			continue
		}
		if chars[i].r == ' ' {
			chars[i].keep = !prevSpace
			prevSpace = true
			continue
		}
		prevSpace = false
	}
	for i := len(chars) - 1; i >= 0; i-- {
		if !chars[i].keep {
			continue
		}
		if chars[i].r != ' ' || chars[i].pre {
			break
		}
		chars[i].keep = false
	}
}

// piece is a run of characters drawn together: one style, positioned at
// its first character.
type piece struct {
	text []rune
	st   *style
	x, y float64
	// runs are its glyph runs, in user units divided by scale, which is
	// above 1 for a font size past [maxFontSize] alone.
	runs   []*typeset.Text
	scale  float64
	width  float64
	chunk  int
	anchor anchor
	// path is the path the piece is set along, nil for none: x is then
	// its distance along the path from the path's start, and y its
	// distance off the path.
	path *textPath
	// ascent and descent are the largest extent of its faces above and
	// below the baseline; link is the region of the a element it sits
	// in, nil for none.
	ascent, descent float64
	link            *region
	// rise is that of its characters, which y holds already.
	rise float64
	// unit is that of its [textLine], and underline the thickness its font
	// gives an underline, 0 for none.
	unit, underline float64
	// setX and setY report that its first character has an x and a y of its
	// own, those of at; dx and dy move it from there, or from the end of the
	// piece before.
	setX, setY bool
	at         typeset.Point
	dx, dy     float64
	// fit is that of its characters, and lead the room it adds before the
	// piece. fittedBy is the last fit it went through ([renderer.fitPieces]).
	fit, fittedBy *textFit
	lead          float64
	// stretch scales it along its line, 1 for none.
	stretch float64
	// angles are those of its characters, for a piece one of whose is turned.
	angles []float64
	// clusters are its clusters in visual order, kept for a piece a path
	// carries, a textLength spaces or a rotate turns alone; spaced reports
	// that they have been moved.
	clusters []textCluster
	spaced   bool
}

// celled reports a piece whose clusters are drawn each on its own
// ([renderer.cells]).
func (p *piece) celled() bool { return p.path != nil || p.angles != nil }

// lined reports a piece not celled each of whose clusters has decoration lines
// of its own, as Chromium draws those a textLength moves apart.
func (p *piece) lined() bool { return p.spaced && p.st.decorations != nil && !p.celled() }

// serverPaints reports a piece a paint server fills or strokes, or the lines
// of whose decorations one does.
func (p *piece) serverPaints() bool {
	of := func(v *values) bool { return v.fill.kind == paintURL || v.stroke.kind == paintURL }
	return of(p.st.values) || p.st.decorations != nil && of(p.st.decorations.by)
}

// layoutText shapes the kept characters of tc and returns their pieces placed
// and anchored.
func (r *renderer) layoutText(tc *textCtx) []*piece {
	chars := tc.chars
	var pieces []*piece
	var cur *piece
	chunk := 0
	var path *textPath
	flush := func() {
		if cur == nil {
			return
		}
		r.shapePiece(cur)
		pieces = append(pieces, cur)
		cur = nil
	}
	first := true
	for i := range chars {
		c := &chars[i]
		if !c.keep {
			continue
		}
		if !r.tick(len(c.chain)) {
			break
		}
		if c.path != path {
			flush()
			if path = c.path; path != nil {
				chunk++
			}
		}
		var v [4]float64
		var has [4]bool
		for k := range 4 {
			for _, pc := range slices.Backward(c.chain) {
				if pc.n < len(pc.lists[k]) {
					v[k], has[k] = pc.lists[k][pc.n].resolve(r.lc(c.st), [4]axis{axisX, axisY, axisX, axisY}[k]), true
					break
				}
			}
		}
		angle := 0.0
		for _, pc := range slices.Backward(c.chain) {
			if n := len(pc.angles); n > 0 {
				angle = pc.angles[min(pc.n, n-1)]
				break
			}
		}
		for _, pc := range c.chain {
			pc.n++
		}
		if path != nil {
			// Along a path, x is a distance along it and y has no
			// meaning (SVG 2, 11.8.3).
			has[1] = false
		}
		moved := has[0] || has[1] || has[2] || has[3]
		if moved || cur == nil || !sameText(cur.st, c.st) || cur.link != c.link || cur.rise != c.rise || cur.fit != c.fit {
			flush()
		}
		if (has[0] || has[1]) && path == nil {
			if !first {
				chunk++
			}
		}
		first = false
		if cur == nil {
			cur = &piece{
				st: c.st, chunk: chunk, anchor: c.st.anchor, path: path, link: c.link, rise: c.rise, unit: tc.line.unit,
				setX: has[0], setY: has[1], at: typeset.Point{X: v[0], Y: v[1]}, dx: v[2], dy: v[3], fit: c.fit, stretch: 1,
			}
			for f := c.fit; f != nil && r.tick(1); f = f.up {
				if f.last < 0 {
					f.first = len(pieces)
				}
				f.last = len(pieces)
			}
		}
		if angle != 0 && cur.angles == nil {
			cur.angles = make([]float64, len(cur.text))
		}
		if cur.angles != nil {
			cur.angles = append(cur.angles, angle)
		}
		cur.text = append(cur.text, c.r)
	}
	flush()
	if len(tc.fits) > 0 {
		r.fitPieces(pieces, tc.fits)
	}
	place(pieces)
	r.anchor(pieces)
	return pieces
}

// place puts each piece at its x and y, or where the one before it ends, moved
// by its dx and dy (SVG 1.1, 10.5), and anchors each path's run.
func place(pieces []*piece) {
	x, y := 0.0, 0.0
	var path *textPath
	// leave ends the run on path: the run is anchored at its start, and
	// what follows continues where its text ends, the path's end at most.
	leave := func() {
		if path == nil {
			return
		}
		switch path.anchor {
		case anchorMiddle:
			path.shift = -x / 2
		case anchorEnd:
			path.shift = -x
		case anchorStart:
		}
		d := min(max(path.start+path.shift+x, 0), path.length)
		if pt, _, ok := path.at(d); ok {
			x, y = pt.X, pt.Y
		}
		path = nil
	}
	for _, p := range pieces {
		lead := p.lead
		if p.path != path {
			leave()
			if p.path != nil {
				path, x, y, lead = p.path, 0, 0, 0
			}
		}
		if p.setX {
			x, lead = p.at.X, 0
		}
		if p.setY {
			y = p.at.Y
		}
		x += p.dx
		x += lead
		y += p.dy
		p.x, p.y = x, y+p.rise
		x += p.advance()
	}
	leave()
}

// sameText reports whether two styles draw text alike, so that their
// characters shape as one run, with the kerning and ligatures across them
// that a split would lose.
func sameText(a, b *style) bool {
	if a == b {
		return true
	}
	return slices.Equal(a.families, b.families) && a.fontSize == b.fontSize && a.weight == b.weight &&
		a.italic == b.italic && a.lang == b.lang && samePaint(a.fill, b.fill) && samePaint(a.stroke, b.stroke) &&
		a.fillOpacity == b.fillOpacity && a.strokeOpacity == b.strokeOpacity && a.strokeWidth == b.strokeWidth &&
		a.visible == b.visible && a.color == b.color && a.opacity == b.opacity &&
		a.letterSpacing == b.letterSpacing && a.wordSpacing == b.wordSpacing && a.decorations == b.decorations
}

// samePaint reports whether two paints are the same.
func samePaint(a, b paint) bool {
	if a.kind != b.kind || a.color != b.color || a.url != b.url || a.doc != b.doc || (a.fallback == nil) != (b.fallback == nil) {
		return false
	}
	return a.fallback == nil || *a.fallback == *b.fallback
}

// anchor shifts each text chunk by its text-anchor (SVG 1.1, 10.9.1): the
// anchor of a chunk's first character decides, and the chunk's advance is
// from its first piece's start to its last piece's end.
func (r *renderer) anchor(pieces []*piece) {
	for i := 0; i < len(pieces); {
		if pieces[i].path != nil {
			// A path anchors its own run.
			i++
			continue
		}
		j := i
		for j < len(pieces) && pieces[j].chunk == pieces[i].chunk && pieces[j].path == nil {
			j++
		}
		a := pieces[i].anchor
		if a != anchorStart {
			w := pieces[j-1].x + pieces[j-1].advance() - pieces[i].x
			if a == anchorMiddle {
				w /= 2
			}
			for _, p := range pieces[i:j] {
				p.x -= w
			}
		}
		i = j
	}
}

// textStyle returns the text package style of an element styled st,
// drawn with fonts under the fallback rule fb.
func textStyle(st *style, fonts *text.Fonts, fb text.Fallback) text.Style {
	familyLang := ""
	if fb == text.FallbackChromium {
		familyLang = st.lang
	}
	k := max(st.fontSize/maxFontSize, 1)
	lc := st.lc(st.fontSize, 0)
	spacing := func(l length) float64 {
		return min(max(l.resolve(lc, axisX)/k, -maxFontSize), maxFontSize)
	}
	ts := text.Style{
		Families: text.BrowserFamilies(fonts.OwnFacesFirst(st.families), familyLang),
		Weight:   st.weight,
		Italic:   st.italic,
		Size:     min(st.fontSize, maxFontSize),
		Lang:     st.lang,
		Fallback: fb,
		Color:    typeset.Black,

		LetterSpacing: spacing(st.letterSpacing),
		WordSpacing:   spacing(st.wordSpacing),
	}
	if ts.LetterSpacing != 0 {
		ts.Settings = noOptionalLigatures
	}
	return ts
}

// noOptionalLigatures are the font settings of spaced letters, as those of
// HTML text (CSS Text 3, 8.2).
var noOptionalLigatures = &text.FontSettings{Features: []text.Feature{{Tag: "liga"}, {Tag: "clig"}, {Tag: "calt"}}}

// placed returns the run t of p at its place in the drawing, in the units of
// p's runs.
func (p *piece) placed(t *typeset.Text) typeset.Text {
	c := *t
	c.Origin = typeset.Point{X: p.x/p.scale + t.Origin.X, Y: p.y/p.scale + t.Origin.Y}
	return c
}

// shapePiece shapes p with the text package and records its glyph runs
// and advance.
func (r *renderer) shapePiece(p *piece) {
	p.scale = max(p.st.fontSize/maxFontSize, 1)
	if !numeric.Positive(p.st.fontSize) || len(p.text) == 0 {
		return
	}
	str := string(p.text)
	if !utf8.ValidString(str) {
		str = strings.ToValidUTF8(str, "�")
	}
	para, _, err := r.d.opts.Fonts.Shape(r.ctx, []text.ParagraphRun{{Text: str, Style: textStyle(p.st, r.d.opts.Fonts, r.d.opts.Fallback)}}, text.ParagraphOptions{})
	if limits.Stops(err) {
		r.fail(err)
		return
	}
	if err != nil {
		r.d.warn(warn.TextNotLaidOut, warn.Omitted, fmt.Sprintf("text was left out: %v", err))
		return
	}
	// The paragraph is dropped once its line is read: its items' charge
	// goes back, the line's glyph runs keeping theirs.
	defer para.Release()
	line := para.Line(0, para.Len(), false)
	clusters := p.celled() || p.fit.spaces()
	for i := range line.Spans {
		sp := &line.Spans[i]
		p.ascent, p.descent = max(p.ascent, sp.Ascent*p.scale), max(p.descent, sp.Descent*p.scale)
		if p.underline == 0 {
			p.underline = sp.UnderlineThickness * p.scale
		}
		if sp.Text != nil {
			t := *sp.Text
			p.runs = append(p.runs, &t)
			if clusters {
				r.addClusters(p, para, sp)
			}
		}
	}
	p.width = line.Width * p.scale
	for k := range p.clusters {
		end := p.width
		if k+1 < len(p.clusters) {
			end = p.clusters[k+1].x
		}
		p.clusters[k].adv = end - p.clusters[k].x
	}
}

// drawPiece draws the glyph runs of p with its fill, then its stroke (SVG
// 1.1, 10.10), each run stroked first under a paint-order that asks for
// it (SVG 2, 13.8). A stroke of the fill's colour and opacity, solid, strokes
// the glyph runs themselves, which keeps the text one object; any other
// stroke, a gradient's included, strokes the glyphs' outlines as paths. box
// is the bounding box of the text element, read for a paint server alone. It
// reports whether p paints.
func (r *renderer) drawPiece(p *piece, box bbox, s sink) bool {
	st := p.st
	if !st.visible || len(p.runs) == 0 {
		return false
	}
	fill, ok := r.flatPaint(st.fill, st, box, "text fill")
	if st.fill.kind == paintNone {
		ok = false
	}
	fill.A *= st.fillOpacity * s.alpha
	ok = ok && fill.A > 0
	stroke, strokeSh := r.strokeOf(st, box)
	var outline *typeset.Fill
	if strokeSh != nil {
		outline = withAlpha(strokeSh, s.alpha)
		if outline == nil {
			stroke = nil
		}
	} else {
		stroke = strokeAlpha(stroke, s.alpha)
	}
	same := ok && stroke != nil && strokeSh == nil && len(stroke.Dash) == 0 && stroke.Color == fill
	lines := r.decorationPaint(st, box, s.alpha)
	if !ok && stroke == nil && lines == nil {
		return false
	}
	// m maps the units of a run to those of the text element.
	paint := func(c typeset.Text, m typeset.Matrix) {
		c.Color = fill
		stroke := stroke
		if same {
			// The pen that emboldens the glyphs of a face with no bold
			// widens that of the stroke.
			if w := stroke.Width/p.scale + c.Stroke; w <= typeset.MaxOutlineWidth {
				pen := *stroke
				pen.Width = w
				c.Outline, c.Stroke, stroke = &pen, 0, nil
			}
		}
		ts := s.with(m)
		if p.scale != 1 {
			ts = ts.with(scale(p.scale, p.scale))
		}
		if ok && !st.strokeFirst {
			r.emit(ts, &c)
		}
		if stroke != nil {
			r.strokeRun(r.scaledOutline(&c, p.scale), stroke, outline, s, m)
		}
		if ok && st.strokeFirst {
			r.emit(ts, &c)
		}
	}
	if p.celled() {
		for _, g := range r.cells(p) {
			r.mark(s.with(g.m), bbox{x0: -g.half, y0: -p.ascent, x1: g.half, y1: p.descent, ok: true}, p.link)
			r.decorate(p, &g, lines, css.Underline|css.Overline, s, g.m)
			paint(*g.run, g.m)
			r.decorate(p, &g, lines, css.LineThrough, s, g.m)
		}
		return true
	}
	r.mark(s, bbox{x0: p.x, y0: p.y - p.ascent, x1: p.x + p.advance(), y1: p.y + p.descent, ok: true}, p.link)
	m := p.fitted()
	decorate := func(which css.TextDecoration) { r.decorate(p, nil, lines, which, s, m) }
	if lines != nil && p.lined() {
		cells := r.cells(p)
		decorate = func(which css.TextDecoration) {
			for _, g := range cells {
				r.decorate(p, &g, lines, which, s, g.m)
			}
		}
	}
	decorate(css.Underline | css.Overline)
	for _, t := range p.runs {
		paint(p.placed(t), m)
	}
	decorate(css.LineThrough)
	return true
}

// scaledOutline returns the outlines of the glyphs of the run t scaled up by
// k.
func (r *renderer) scaledOutline(t *typeset.Text, k float64) []typeset.PathOp {
	ops := r.runOutline(t)
	if k != 1 {
		return typeset.MapOps(ops, scale(k, k))
	}
	return ops
}

// strokeRun strokes the glyph outlines ops with stroke, or fills the outline
// of that stroke with outline when the stroke paints a gradient. m maps their
// units to those of s, which the gradient is in.
func (r *renderer) strokeRun(ops []typeset.PathOp, stroke *typeset.Stroke, outline *typeset.Fill, s sink, m typeset.Matrix) {
	if len(ops) == 0 {
		return
	}
	if outline != nil {
		r.emitStrokeOutline(s, ops, stroke, outline, m)
		return
	}
	r.emit(s.with(m), &typeset.Path{Ops: ops, Stroke: stroke})
}
