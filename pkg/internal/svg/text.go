package svg

import (
	"cmp"
	"fmt"
	"math"
	"slices"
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

// textChar is one character of a text element, of the text node it is written
// in.
type textChar struct {
	*textNode

	r    rune
	keep bool
}

// textNode is what the characters of a text node share: the style of the
// innermost element containing them and the positioning chain from the text
// element down to it.
type textNode struct {
	st    *style
	chain []*posCtx
	// pre marks characters under xml:space="preserve", never collapsed.
	pre bool
	// path is the path the characters are set along, nil for none.
	path *textPath
	// link is the region of the a element the characters sit in, nil for
	// none.
	link *region
	// rise is how far below its line the characters' alphabetic baseline lies
	// ([textLine]).
	rise float64
	// fit is that of the innermost element with a textLength they sit in, nil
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
// asks (10.15), shaped chunk by chunk with the text package, positioned and
// anchored by the x, y, dx and dy lists of the elements they sit in (10.5)
// and by text-anchor (10.9.1), or set along the path of a textPath (SVG 2,
// 11.8). A textLength fits the text of its element ([renderer.fitPieces]),
// and a rotate turns its characters ([renderer.cells]).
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
// ascent and descent of the first fonts of their elements (SVG 2, 8.10),
// rounded as [renderer.lineMetrics] rounds them.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 takes such a box for the region of a filter
//     on a text of 13 and 24 px, horizontal and vertical, whose characters
//     its first font or another one draws.
func (r *renderer) textBBox(pieces []*piece, m typeset.Matrix) bbox {
	var b bbox
	for _, p := range pieces {
		_, ascent, descent := r.lineMetrics(p.st, p.unit)
		if !p.celled() {
			b.addRect(lineTurn(p.mode).Then(m), p.x, p.y-ascent, p.advance(), ascent+descent)
			continue
		}
		for _, g := range r.cells(p) {
			b.addRect(g.m.Then(m), -g.half, -ascent, 2*g.half, ascent+descent)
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
			count := utf8.RuneCountInString(c.Data)
			if !r.pass(count, textCharCost) {
				return
			}
			tc.chars = slices.Grow(tc.chars, count)
			of := &textNode{st: st, chain: chain, pre: preserve, path: path, link: tc.link, rise: tc.line.rise, fit: tc.fit}
			for _, ch := range c.Data {
				switch ch {
				case '\n', '\r', '\t':
					ch = ' '
				}
				tc.chars = append(tc.chars, textChar{textNode: of, r: ch, keep: true})
			}
		case c.Type == html.ElementNode && c.Namespace == "svg" && (c.Data == "tspan" || c.Data == "a"):
			cs := r.computeStyle(c, st)
			if !cs.displayed {
				continue
			}
			r.keepsMode(cs, tc)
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
			r.keepsMode(cs, tc)
			if tp := r.resolveTextPath(c, cs); tp != nil {
				r.collectText(c, cs, chain, tc, preserve, depth+1, tp)
			}
		}
	}
}

// keepsMode warns of a part of the text tc styled st whose writing-mode is not
// that of the text, which it is drawn in.
func (r *renderer) keepsMode(st *style, tc *textCtx) {
	if st.writing != tc.line.root.writing {
		r.d.warn(warn.CSSUnsupported, warn.Approximated, `property "writing-mode" is not drawn on a part of an SVG text`)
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

// piece is a run of characters drawn together: of one style, and next to one
// another on their line.
type piece struct {
	text []rune
	st   *style
	// mode is the writing mode of its text, which is laid out as a horizontal
	// line that [lineTurn] puts on the drawing.
	mode css.WritingMode
	// x is the left edge of its glyphs, and y their baseline.
	x, y float64
	// runs are its glyph runs, in user units divided by scale, which is
	// above 1 for a font size past [maxFontSize] alone.
	runs  []*typeset.Text
	scale float64
	width float64
	// chunk numbers the text chunk it sits in (SVG 2, 11.5): the text a place
	// of its own, an x or a y, or a path starts, shaped as one line.
	chunk int
	// off is the distance of its glyphs from the start of the line all the
	// chunks make, one after another, as their fonts set them, and line that
	// from there once every dx and textLength has moved them.
	off, line float64
	// start is the place of its first character in the text of its chunk,
	// and from that of the first character angles holds.
	start, from int
	// lead is the room on the left of the characters its first one is shaped
	// with, those of the text's other direction.
	lead float64
	// path is the path the piece is set along, nil for none: x is then
	// its distance along the path from the path's start, and y its
	// distance off the path.
	path *textPath
	// link is the region of the a element it sits in, nil for none.
	link *region
	// rise is that of its characters, which y holds already.
	rise float64
	// unit is that of its [textLine], and underline the thickness its font
	// gives an underline, 0 for none.
	unit, underline float64
	// setX and setY report that its first character has an x and a y of its
	// own, those of at; dx and dy move it, and all that follows, from there.
	setX, setY bool
	at         typeset.Point
	dx, dy     float64
	// fit is that of its characters, and fittedBy the last one it went
	// through ([renderer.fitPieces]).
	fit, fittedBy *textFit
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
	chunk, mode := 0, tc.line.root.writing
	var path *textPath
	for i := range chars {
		c := &chars[i]
		if !c.keep {
			continue
		}
		if !r.tick(len(c.chain)) {
			break
		}
		if c.path != path {
			path, cur = c.path, nil
			chunk++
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
		if mode != css.HorizontalTB {
			v[0], v[1] = alongLine(mode, v[0], v[1])
			v[2], v[3] = alongLine(mode, v[2], v[3])
			has = [4]bool{has[1], has[0], has[3], has[2]}
		}
		if len(pieces) == 0 {
			// The first character is at 0 by default (SVG 2, 11.4.2), which a
			// text that runs from right to left ends at.
			has[0], has[1] = has[0] || path == nil, true
		}
		if path != nil {
			// Along a path, x is a distance along it and y has no
			// meaning (SVG 2, 11.8.3).
			has[1] = false
		}
		if has[0] || has[1] {
			chunk++
		}
		moved := has[0] || has[1] || has[2] || has[3]
		if moved || cur == nil || !sameText(cur.st, c.st) || cur.link != c.link || cur.rise != c.rise || cur.fit != c.fit {
			cur = &piece{
				st: c.st, mode: mode, chunk: chunk, path: path, link: c.link, rise: c.rise, unit: tc.line.unit,
				setX: has[0], setY: has[1], at: typeset.Point{X: v[0], Y: v[1]}, dx: v[2], dy: v[3], fit: c.fit, stretch: 1,
			}
			pieces = append(pieces, cur)
		}
		if angle != 0 && cur.angles == nil {
			cur.angles = make([]float64, len(cur.text))
		}
		if cur.angles != nil {
			cur.angles = append(cur.angles, angle)
		}
		cur.text = append(cur.text, c.r)
	}
	pieces = r.shapeChunks(pieces, tc.line.root.rtl)
	if len(tc.fits) > 0 {
		r.fitPieces(pieces, tc.fits)
	}
	place(pieces, tc.line.root.rtl)
	return pieces
}

// eachChunk calls do with the pieces of each chunk of pieces, in order.
func eachChunk(pieces []*piece, do func(chunk []*piece)) {
	for i := 0; i < len(pieces); {
		j := i + 1
		for j < len(pieces) && pieces[j].chunk == pieces[i].chunk {
			j++
		}
		do(pieces[i:j])
		i = j
	}
}

// place moves the chunks of pieces from the line they make to their places:
// the first character of each goes to its x and y (SVG 1.1, 10.5), or stays
// where the text before it leaves it, and anchors the chunk there: by the
// text-anchor of that character, for the room from the leftmost character of
// the chunk to the rightmost, whatever moved them (SVG 2, 11.5). Its start is
// its right edge where the direction of that character is rtl.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws "AB" of an x of 95 and a dx of "0 -50"
//     with the left edge of the B at 95, and anchors each chunk that an x
//     starts along a textPath on its own. The characters run in the direction
//     of the text element, and the anchor takes that of the tspan of the
//     character. From right to left, or in a vertical text, the text after a
//     textPath starts at the end of the path, whatever its anchor.
func place(pieces []*piece, rtl bool) {
	// origin is what the line moves by after the last chunk, whose baseline
	// is y, and end where its text ends.
	origin, y, end := 0.0, 0.0, 0.0
	var path *textPath
	eachChunk(pieces, func(chunk []*piece) {
		first := chunk[0]
		x, anchored := origin+first.line, true
		if first.path != path {
			if path != nil {
				// What follows a path continues where its text ends, the
				// path's end at most, or from right to left at the path's end,
				// where its own direction would lay it over that text, and so
				// after vertical text.
				d := min(max(path.start+end, 0), path.length)
				vertical := first.mode != css.HorizontalTB
				if rtl || vertical {
					d = path.length
				}
				if pt, _, ok := path.at(d); ok {
					pt.X, pt.Y = alongLine(first.mode, pt.X, pt.Y)
					x, y = pt.X+first.dx, pt.Y
					switch {
					case rtl:
						x, anchored = pt.X-float64(first.lead*first.stretch), first.setX
					case vertical:
						anchored = first.setX
					}
				}
			}
			if path = first.path; path != nil {
				x, y = first.dx, 0
			}
		}
		if first.setX {
			x = first.at.X + first.dx
		}
		if first.setY {
			y = first.at.Y
		}
		origin = x - first.line
		left, right := math.Inf(1), math.Inf(-1)
		for _, p := range chunk {
			y += p.dy
			p.x, p.y = x+(p.line-first.line), y+p.rise
			if len(p.runs) > 0 {
				left, right = min(left, p.x), max(right, p.x+p.advance())
			}
		}
		if left > right {
			left, right = x, x
		}
		move := x - left
		switch {
		case !anchored:
			move = 0
		case first.st.anchor == anchorMiddle:
			move -= float64((right - left) / 2)
		case (first.st.anchor == anchorEnd) != first.st.rtl:
			move -= right - left
		}
		for _, p := range chunk {
			p.x += move
		}
		end = right + move
	})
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
		a.stands == b.stands && a.letterSpacing == b.letterSpacing && a.wordSpacing == b.wordSpacing && a.decorations == b.decorations
}

// samePaint reports whether two paints are the same.
func samePaint(a, b paint) bool {
	if a.kind != b.kind || a.color != b.color || a.url != b.url || a.doc != b.doc || (a.fallback == nil) != (b.fallback == nil) {
		return false
	}
	return a.fallback == nil || *a.fallback == *b.fallback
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

// shapeChunks shapes the text of pieces and puts them on the line their chunks
// make, from right to left where rtl, the direction of their text element, says
// so. It returns them in the order of their characters, one whose characters do
// not lie next to one another there as one for each part of it.
func (r *renderer) shapeChunks(pieces []*piece, rtl bool) []*piece {
	out := make([]*piece, 0, len(pieces))
	pen := 0.0
	eachChunk(pieces, func(chunk []*piece) {
		n := len(out)
		out = r.shapeChunk(chunk, out, rtl)
		width := 0.0
		for _, p := range out[n:] {
			width += p.width
		}
		if rtl {
			pen -= width
		}
		for _, p := range out[n:] {
			p.off += pen
		}
		if !rtl {
			pen += width
		}
	})
	moved := 0.0
	for _, p := range out {
		moved += p.dx
		p.line = p.off + moved
	}
	return out
}

// shapeChunk shapes the pieces of chunk as one paragraph with the text package,
// its base direction from right to left when rtl is set, so that a dx, a color
// or a link between two letters parts neither a ligature nor a kerned pair,
// records the glyph runs, the advance and the place on the line of each, and
// appends them to out.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws "AVAVA" in Liberation Sans at 20px, with
//     a dx of "0 0 0 5" and with its last letters in a tspan of another color,
//     with the kerning of the word; a dx on the second letter of "file" moves
//     what follows its ligature. An x between two letters parts them.
func (r *renderer) shapeChunk(chunk, out []*piece, rtl bool) []*piece {
	placed := len(out)
	out = append(out, chunk...)
	runs, of := make([]text.ParagraphRun, 0, len(chunk)), make([]*piece, 0, len(chunk))
	n := 0
	for _, p := range chunk {
		p.start, p.from = n, n
		p.scale = max(p.st.fontSize/maxFontSize, 1)
		if !numeric.Positive(p.st.fontSize) {
			continue
		}
		var ts text.Style
		if k := len(of); k > 0 && of[k-1].st == p.st {
			ts = runs[k-1].Style
		} else {
			ts = textStyle(p.st, r.d.opts.Fonts, r.d.opts.Fallback)
			if ts.Orientation = p.st.orientation(p.mode); ts.Orientation != text.OrientNone {
				set := text.FontSettings{PixelsPerUnit: p.unit * p.scale}
				if ts.Settings != nil {
					set.Features = ts.Settings.Features
				}
				ts.Settings = &set
			}
		}
		runs, of = append(runs, text.ParagraphRun{Text: string(p.text), Style: ts}), append(of, p)
		n += len(p.text)
	}
	if len(runs) == 0 {
		return out
	}
	opts := text.ParagraphOptions{Direction: text.LeftToRight}
	if rtl {
		opts.Direction = text.RightToLeft
	}
	para, _, err := r.d.opts.Fonts.Shape(r.ctx, runs, opts)
	if limits.Stops(err) {
		r.fail(err)
		return out
	}
	if err != nil {
		r.d.warn(warn.TextNotLaidOut, warn.Omitted, fmt.Sprintf("text was left out: %v", err))
		return out
	}
	// The paragraph is dropped once its line is read: its items' charge
	// goes back, the line's glyph runs keeping theirs.
	defer para.Release()
	line := para.Line(0, para.Len(), false)
	by, more := parted(line.Spans, of)
	if len(more) > 0 {
		out = append(out, more...)
		slices.SortStableFunc(out[placed:], func(a, b *piece) int { return cmp.Compare(a.start, b.start) })
	}
	x, base, first := 0.0, 0.0, 0
	for i := range line.Spans {
		sp, p := &line.Spans[i], by[i]
		if i == 0 || by[i-1] != p {
			p.off, base, first = x, sp.X, sp.Start
		}
		if sp.Start < first {
			p.lead, first = p.width, sp.Start
		}
		if p.underline == 0 {
			p.underline = sp.UnderlineThickness * p.scale
		}
		if sp.Text != nil {
			t := *sp.Text
			t.Origin.X -= base
			if t.Upright {
				grid := p.unit * p.scale
				t.Origin.Y += text.CentreUpright(onGrid(sp.Ascent, grid), onGrid(sp.Descent, grid), sp.EmAscent, sp.EmDescent)
			}
			p.runs = append(p.runs, &t)
			if p.celled() || p.fit.spaces() {
				r.addClusters(p, para, sp)
			}
		}
		w := float64(sp.Width * p.scale)
		p.width += w
		x += w
	}
	for i, p := range out[placed:] {
		if i > 0 && !numeric.Positive(p.st.fontSize) {
			before := out[placed+i-1]
			p.off = before.off + before.width
		}
		for k := range p.clusters {
			end := p.width
			if k+1 < len(p.clusters) {
				end = p.clusters[k+1].x
			}
			p.clusters[k].adv = end - p.clusters[k].x
		}
	}
	return out
}

// parted returns the piece each of spans, those of a line in visual order,
// belongs to, of being that of each run: a run whose spans do not follow one
// another gives a piece for each part of it, all but the one of its first
// characters in more.
func parted(spans []text.Span, of []*piece) (by, more []*piece) {
	type part struct{ run, start int }
	parts, at := make([]part, 0, len(of)), make([]int, len(spans))
	for i := range spans {
		sp := &spans[i]
		if i == 0 || spans[i-1].Run != sp.Run {
			parts = append(parts, part{sp.Run, sp.Start})
		}
		at[i] = len(parts) - 1
		parts[at[i]].start = min(parts[at[i]].start, sp.Start)
	}
	first := make([]int, len(of))
	for k, q := range parts {
		if f := first[q.run]; parts[f].run != q.run || q.start < parts[f].start {
			first[q.run] = k
		}
	}
	pieces := make([]*piece, len(parts))
	for k, q := range parts {
		pieces[k] = of[q.run]
		if first[q.run] != k {
			c := *of[q.run]
			// The characters of the run are counted once, on its first part.
			c.start, c.text, c.dx, c.dy, c.setX, c.setY = q.start, nil, 0, 0, false, false
			pieces[k] = &c
			more = append(more, &c)
		}
	}
	by = make([]*piece, len(spans))
	for i, k := range at {
		by[i] = pieces[k]
	}
	return by, more
}

// drawPiece draws the glyph runs of p with its fill, then its stroke (SVG
// 1.1, 10.10), each run stroked first under a paint-order that asks for
// it (SVG 2, 13.8). A solid stroke of the fill's colour and opacity, or an
// opaque one of a text without a fill, strokes the glyph runs themselves,
// which keeps the text one object; any other stroke, a gradient's included,
// strokes the glyphs' outlines as paths, over an invisible run where no fill
// shows the text: its words are found and copied as Chromium's are. box is the
// bounding box of the text element, read for a paint server alone. It reports
// whether p paints.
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
	flat := stroke != nil && strokeSh == nil && len(stroke.Dash) == 0
	same := ok && flat && stroke.Color == fill
	// The strokes of glyphs that overlap show through one another in a run,
	// and not in one path.
	hollow := !ok && flat && stroke.Color.A == 1
	if !ok {
		fill = typeset.Color{}
	}
	lines := r.decorationPaint(st, box, s.alpha)
	if !ok && stroke == nil && lines == nil {
		return false
	}
	// m maps the units of a run to those of the text element.
	paint := func(c typeset.Text, m typeset.Matrix) {
		c.Color = fill
		stroke := stroke
		if same || hollow && c.Stroke == 0 {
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
		if (ok || c.Outline != nil) && !st.strokeFirst {
			r.emit(ts, &c)
		}
		if stroke != nil {
			ops := r.scaledOutline(&c, p.scale)
			if !ok {
				c.Invisible, c.Stroke, c.Color = true, 0, typeset.Color{A: 1}
				r.emit(ts, &c)
			}
			r.strokeRun(ops, stroke, outline, s, m)
		}
		if (ok || c.Outline != nil) && st.strokeFirst {
			r.emit(ts, &c)
		}
	}
	var ascent, descent float64
	if p.link != nil || len(r.opened) > 0 {
		_, ascent, descent = r.lineMetrics(p.st, p.unit)
	}
	if p.celled() {
		for _, g := range r.cells(p) {
			r.mark(s.with(g.m), bbox{x0: -g.half, y0: -ascent, x1: g.half, y1: descent, ok: true}, p.link)
			r.decorate(p, &g, lines, css.Underline|css.Overline, s, g.m)
			paint(*g.run, g.m)
			r.decorate(p, &g, lines, css.LineThrough, s, g.m)
		}
		return true
	}
	r.mark(s.with(lineTurn(p.mode)), bbox{x0: p.x, y0: p.y - ascent, x1: p.x + p.advance(), y1: p.y + descent, ok: true}, p.link)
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
