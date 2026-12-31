package svg

import (
	"fmt"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxPatternChain caps the patterns one pattern's content reaches through
// the fills and strokes of its own content: what is painted with a deeper
// one is painted in one of its colours, with a warning. Anti-DoS guard, not
// spec-mandated: each pattern nests the groups of a page deeper, which the
// typeset model bounds ([limits.MaxGroupDepth]), and a pattern painted with
// another pattern is rare.
const maxPatternChain = 4

// patternAttrs are the attributes a pattern inherits through its href
// chain (SVG 2, 14.3.4).
var patternAttrs = []string{
	"patternUnits", "patternContentUnits", "patternTransform",
	"x", "y", "width", "height", "viewBox", "preserveAspectRatio",
}

// patternSource is a resolved pattern element: its own attributes merged
// with those its href chain gives, and the element whose children are
// its content, the first of the chain that has element children.
type patternSource struct {
	el      *html.Node
	attrs   map[string]string
	content *html.Node
}

// resolvePattern follows the href chain of the pattern element of id,
// nil when id names no pattern element.
func (r *renderer) resolvePattern(id string) *patternSource {
	el := r.d.server(id)
	if el == nil || el.Data != "pattern" {
		return nil
	}
	ps := &patternSource{el: el, attrs: map[string]string{}}
	seen := map[*html.Node]bool{}
	for cur := el; cur != nil && cur.Data == "pattern" && !seen[cur] && r.tick(1); {
		seen[cur] = true
		for _, k := range patternAttrs {
			if _, done := ps.attrs[k]; done {
				continue
			}
			if v, ok := attrOK(cur, k); ok && (k != "patternTransform" || statesTransform(v)) {
				ps.attrs[k] = v
			}
		}
		if ps.content == nil && hasElementChild(cur) {
			ps.content = cur
		}
		ref, ok := strings.CutPrefix(strings.TrimSpace(href(cur)), "#")
		if !ok {
			r.hrefOutside(cur, warn.Approximated, templateOutside)
			break
		}
		cur = r.d.server(ref)
	}
	return ps
}

// hasElementChild reports whether n has an SVG element among its children.
func hasElementChild(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Namespace == "svg" {
			return true
		}
	}
	return false
}

// patternFill returns the fill that a pattern paint server p paints for a
// shape styled st whose bounding box is box (SVG 2, 14.3): a tiling
// pattern whose cell is the pattern tile, x, y, width and height in
// patternUnits, objectBoundingBox by default; its content in
// patternContentUnits, userSpaceOnUse by default, or fitted by its viewBox
// and preserveAspectRatio, from the tile's top left; the tiles placed by
// patternTransform. It reports false when p names no pattern element. A
// tile of no area, or a bounding box of none for objectBoundingBox units,
// paints nothing, and so does a pattern without content, one reached
// again from its own content: the fill is nil, and the shape paints the
// reference's fallback. One whose tiles over the shape's box pass
// [typeset.MaxTilingCells] paints one colour ([renderer.patternColor]).
func (r *renderer) patternFill(p paint, st *style, box bbox) (*typeset.Fill, bool) {
	defer r.within(p.doc)()
	ps := r.resolvePattern(p.url)
	if ps == nil {
		return nil, false
	}
	lc := r.lc(st)
	bw, bh := box.x1-box.x0, box.y1-box.y0
	hasBox := box.ok && numeric.Positive(bw) && numeric.Positive(bh)
	bboxUnits := ps.attrs["patternUnits"] != "userSpaceOnUse"
	if bboxUnits && !hasBox {
		return nil, true
	}
	coord := func(k string, a axis) float64 {
		l, ok := parseLength(ps.attrs[k])
		if !ok {
			// An absent or invalid attribute is 0 (SVG 2, 14.3.4).
			l = length{}
		}
		if !bboxUnits {
			return l.resolve(lc, a)
		}
		v := l.v
		if l.u == unitPercent {
			v /= 100
		}
		switch k {
		case "x":
			return box.x0 + float64(v*bw)
		case "y":
			return box.y0 + float64(v*bh)
		case "width":
			return v * bw
		}
		return v * bh
	}
	x, y, w, h := coord("x", axisX), coord("y", axisY), coord("width", axisX), coord("height", axisY)
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) || ps.content == nil {
		// A width or height of zero disables the pattern, which paints
		// nothing (SVG 2, 14.3.4).
		return nil, true
	}
	if r.loops(r.patterning[ps.content]) {
		return nil, true
	}
	if r.loops(len(r.patterning) >= maxPatternChain) {
		r.d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("patterns nested deeper than %d are painted in one of their colours", maxPatternChain))
		return r.patternColor(p, ps, st), true
	}
	cm := identity
	if vb := parseViewBox(ps.attrs["viewBox"]); vb.ok {
		m, ok := viewBoxTransform(vb, parseAspect(ps.attrs["preserveAspectRatio"]), w, h)
		if !ok {
			return nil, true
		}
		cm = m
	} else if ps.attrs["patternContentUnits"] == "objectBoundingBox" {
		if !hasBox {
			return nil, true
		}
		cm = scale(bw, bh)
	}
	tm := typeset.Translate(x, y).Then(r.serverTransform(ps.el, ps.attrs["patternTransform"]))
	if !invertible(tm) {
		return nil, true
	}
	t := &typeset.Tiling{Width: w, Height: h, XStep: w, YStep: h, Transform: tm}
	if hasBox && !(typeset.TilingCells(t, bw, bh) <= typeset.MaxTilingCells) {
		r.d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("a pattern repeated more than %d times over its shape is painted in one of its colours", typeset.MaxTilingCells))
		return r.patternColor(p, ps, st), true
	}
	if r.patterning == nil {
		r.patterning = map[*html.Node]bool{}
	}
	r.patterning[ps.content] = true
	cs := r.styleOf(ps.content)
	// The content's own groups take the room the drawing's groups leave
	// once the cell is one more level: what nests deeper folds into
	// colours.
	t.Content = r.contentOf(ps.content, cs, cm, 1, maxGroupNesting-1, cm)
	delete(r.patterning, ps.content)
	if len(t.Content) == 0 {
		return nil, true
	}
	// The alpha of Color, which a tiling does not paint with, carries the
	// opacity the pattern paints at ([withAlpha], [renderer.emitPaint]).
	return &typeset.Fill{Color: typeset.Black, Tiling: t}, true
}

// patternColor returns the fill of one colour that stands for the pattern ps
// a paint p names: the reference's fallback, else the first colour the
// pattern's content is filled with, else black.
func (r *renderer) patternColor(p paint, ps *patternSource, st *style) *typeset.Fill {
	if f := r.fallbackFill(p, st); f != nil {
		return f
	}
	for c := ps.content.FirstChild; c != nil && !r.stop(); c = c.NextSibling {
		if c.Type != html.ElementNode || !shapes[c.Data] {
			continue
		}
		cs := r.styleOf(c)
		if k, ok := r.colorOf(cs.fill, cs); ok && k.A > 0 {
			return &typeset.Fill{Color: k}
		}
	}
	return &typeset.Fill{Color: typeset.Black}
}

// emitPaint adds the path p to the sink. A path a translucent pattern
// fills, whose opacity the alpha of its fill colour carries, paints under
// a group of that opacity: group opacity applies to the pattern's result
// as a whole (SVG 2, 13.2; ISO 32000-1, 11.6.7), and a group outside the
// pattern keeps the pattern itself opaque, which PDF/A-1 asks of a
// pattern's content. Past the nesting cap the opacity goes into the cell
// instead, as one group of the cell's content.
func (r *renderer) emitPaint(s sink, p *typeset.Path) {
	if p.Fill == nil || p.Fill.Tiling == nil || p.Fill.Color.A >= 1 {
		r.emit(s, p)
		return
	}
	a := p.Fill.Color.A
	c := *p
	fl := *p.Fill
	fl.Color.A = 1
	c.Fill = &fl
	if s.nest >= maxGroupNesting {
		t := *fl.Tiling
		t.Content = []typeset.Fragment{&typeset.Group{Opacity: a, Content: t.Content, Transform: identity}}
		fl.Tiling = &t
		r.emit(s, &c)
		return
	}
	inner, done := r.openGroup(s, a, nil, effects{})
	r.emit(inner, &c)
	done()
}
