package svg

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// fillOf returns the fill of a shape styled st whose bounding box is box,
// nil for none (SVG 1.1, 11.3).
func (r *renderer) fillOf(st *style, box bbox) *typeset.Fill {
	if st.fillOpacity <= 0 {
		return nil
	}
	p := st.fill
	if p.kind == paintURL {
		if f, ok := r.patternFill(p, st, box); ok {
			if f == nil {
				return r.fallbackFill(p, st)
			}
			f.Rule = st.fillRule
			return withAlpha(f, st.fillOpacity)
		}
		sh, fb, ok := r.shading(p, st, box)
		if ok {
			if sh == nil {
				return nil
			}
			f := &typeset.Fill{Rule: st.fillRule, Shading: sh}
			return withAlpha(f, st.fillOpacity)
		}
		if fb == nil {
			return nil
		}
		p = *fb
	}
	c, ok := r.colorOf(p, st)
	if !ok {
		return nil
	}
	c.A *= st.fillOpacity
	if c.A <= 0 {
		return nil
	}
	return &typeset.Fill{Color: c, Rule: st.fillRule}
}

// fallbackFill returns the fill of the fallback of the paint server
// reference p, for a pattern that paints nothing: none without one (SVG
// 2, 13.2; Chromium paints the fallback of a pattern of no tile).
func (r *renderer) fallbackFill(p paint, st *style) *typeset.Fill {
	if p.fallback == nil {
		return nil
	}
	c, ok := r.colorOf(*p.fallback, st)
	if !ok {
		return nil
	}
	c.A *= st.fillOpacity
	if c.A <= 0 {
		return nil
	}
	return &typeset.Fill{Color: c, Rule: st.fillRule}
}

// colorOf returns the flat colour of a paint: a colour, or currentColor
// resolved to st's color. It reports false for none.
func (r *renderer) colorOf(p paint, st *style) (typeset.Color, bool) {
	switch p.kind {
	case paintColor:
		return p.color, p.color.A > 0
	case paintCurrent:
		return st.color, st.color.A > 0
	case paintNone, paintURL:
	}
	return typeset.Color{}, false
}

// flatPaint returns one colour for a paint the typeset model cannot
// draw with a shading, a stroke's or a glyph run's: a gradient becomes the
// colour of its middle, with a warning.
func (r *renderer) flatPaint(p paint, st *style, box bbox, what string) (typeset.Color, bool) {
	if p.kind != paintURL {
		return r.colorOf(p, st)
	}
	defer r.within(p.doc)()
	if el := r.d.server(p.url); el != nil && el.Data == "pattern" {
		r.d.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("a pattern %s is drawn in its fallback colour", what))
		if p.fallback == nil {
			return typeset.Color{}, false
		}
		return r.colorOf(*p.fallback, st)
	}
	sh, fb, ok := r.shading(p, st, box)
	if ok {
		if sh == nil {
			return typeset.Color{}, false
		}
		r.d.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("a gradient %s is drawn in the gradient's middle colour", what))
		return middleColor(sh.Stops), true
	}
	if fb == nil {
		return typeset.Color{}, false
	}
	return r.colorOf(*fb, st)
}

// middleColor returns the colour a stop list reaches at offset 0.5.
func middleColor(stops []typeset.ColorStop) typeset.Color { return typeset.StopColor(stops, 0.5) }

// gradientAttrs are the attributes a gradient inherits through its href
// chain (SVG 1.1, 13.2.2 and 13.2.3).
var gradientAttrs = []string{
	"gradientUnits", "gradientTransform", "spreadMethod",
	"x1", "y1", "x2", "y2", "cx", "cy", "r", "fx", "fy", "fr",
}

// gradient is a resolved gradient element: its own attributes merged with
// those its href chain gives, its stop elements and the colors they give
// ([renderer.stops]), which every shape it paints shares.
type gradient struct {
	el     *html.Node
	radial bool
	attrs  map[string]string
	stops  []*html.Node
	colors []typeset.ColorStop
}

// gradientKey is a gradient a shape refers to: its id and the document it is
// in.
type gradientKey struct {
	d  *Document
	id string
}

// gradientOf returns the gradient a paint server reference names, resolved
// once in a rendering however many shapes refer to it. It reports false when
// the reference does not name a gradient.
func (r *renderer) gradientOf(id string) (*gradient, bool) {
	k := gradientKey{r.d, id}
	if g := r.gradients[k]; g != nil {
		return g, true
	}
	g, ok := r.resolveGradient(id)
	if !ok || !r.pass(1, gradientCost) || !r.pass(len(g.stops), gradientStopCost) {
		return g, ok
	}
	g.colors = r.stops(g)
	if r.gradients == nil {
		r.gradients = map[gradientKey]*gradient{}
	}
	r.gradients[k] = g
	return g, true
}

// resolveGradient follows a paint server reference to a gradient, merging
// the attributes and stops of its href chain. It reports false when the
// reference does not name a gradient.
func (r *renderer) resolveGradient(id string) (*gradient, bool) {
	el := r.d.server(id)
	if el == nil || el.Data != "linearGradient" && el.Data != "radialGradient" {
		return nil, false
	}
	g := &gradient{el: el, radial: el.Data == "radialGradient", attrs: map[string]string{}}
	seen := map[*html.Node]bool{}
	for cur := el; cur != nil && !seen[cur] && r.tick(1); {
		seen[cur] = true
		if cur.Data == "linearGradient" || cur.Data == "radialGradient" {
			for _, k := range gradientAttrs {
				if _, done := g.attrs[k]; done {
					continue
				}
				// The geometry attributes only carry over between
				// gradients of the same kind.
				geom := k != "gradientUnits" && k != "gradientTransform" && k != "spreadMethod"
				if geom && (cur.Data == "radialGradient") != g.radial {
					continue
				}
				if v, ok := attrOK(cur, k); ok && (k != "gradientTransform" || statesTransform(v)) {
					g.attrs[k] = v
				}
			}
			if g.stops == nil {
				for c := cur.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == html.ElementNode && c.Namespace == "svg" && c.Data == "stop" {
						g.stops = append(g.stops, c)
					}
				}
			}
		}
		ref, ok := strings.CutPrefix(strings.TrimSpace(href(cur)), "#")
		if !ok {
			r.hrefOutside(cur, warn.Approximated, templateOutside)
			break
		}
		cur = r.d.server(ref)
	}
	return g, true
}

// templateOutside is the warning of a gradient or a pattern whose href
// names another document.
const templateOutside = "the paint server a gradient or a pattern of an SVG drawing takes over from is outside the drawing and is not loaded: what the element states itself is painted"

// focalInside is the fraction of the end circle's radius that a focal
// point outside the circle moves to: just inside it, where the cone the
// two circles make is still a full disc.
const focalInside = 0.999

// shading returns the shading of the gradient paint p for a shape styled
// st whose bounding box is box (SVG 1.1, 13.2). It reports ok false when
// the reference names no gradient, with the fallback to use instead; ok
// true with a nil shading when the gradient paints nothing.
func (r *renderer) shading(p paint, st *style, box bbox) (*typeset.Shading, *paint, bool) {
	defer r.within(p.doc)()
	g, ok := r.gradientOf(p.url)
	if !ok {
		if p.url == "" {
			r.d.warn(warn.ContentUnsupported, warn.Approximated, "a paint server outside the SVG drawing is not loaded: its fallback is painted, if it has one")
		}
		return nil, p.fallback, false
	}
	stops := g.colors
	if len(stops) == 0 {
		// No stop paints nothing (SVG 1.1, 13.2.4).
		return nil, nil, true
	}
	units := g.attrs["gradientUnits"]
	bboxUnits := units != "userSpaceOnUse"
	m := r.serverTransform(g.el, g.attrs["gradientTransform"])
	lc := r.lc(st)
	if bboxUnits {
		w, h := box.x1-box.x0, box.y1-box.y0
		if !box.ok || !numeric.Positive(w) || !numeric.Positive(h) {
			// A bounding box without area cannot carry a gradient in its
			// units: the gradient is not drawn (SVG 1.1, 7.11).
			return nil, nil, true
		}
		m = m.Then(typeset.Matrix{A: w, D: h, E: box.x0, F: box.y0})
		lc = st.lc(1, 1)
	}
	if !invertible(m) {
		return nil, nil, true
	}
	coord := func(k string, a axis, def string) float64 {
		v, ok := g.attrs[k]
		if !ok {
			v = def
		}
		l, good := parseLength(v)
		if !good {
			l, _ = parseLength(def)
		}
		if bboxUnits && l.u == unitPercent {
			return l.v / 100
		}
		return l.resolve(lc, a)
	}
	if sm := g.attrs["spreadMethod"]; sm == "reflect" || sm == "repeat" {
		r.d.warn(warn.ContentUnsupported, warn.Approximated, "gradient spreadMethod "+sm+" is drawn as pad")
	}
	sh := &typeset.Shading{Stops: stops, Transform: m}
	last := stops[len(stops)-1].Color
	solid := func() (*typeset.Shading, *paint, bool) {
		// A degenerate gradient paints the last stop's colour (SVG 1.1,
		// 13.2.2 and 13.2.3).
		c := last
		if c.A <= 0 {
			return nil, nil, true
		}
		return &typeset.Shading{
			Kind: typeset.Axial, From: typeset.Point{}, To: typeset.Point{X: 1},
			Stops:     []typeset.ColorStop{{Offset: 0, Color: c}, {Offset: 1, Color: c}},
			Transform: identity,
		}, nil, true
	}
	if !g.radial {
		sh.Kind = typeset.Axial
		sh.From = typeset.Point{X: coord("x1", axisX, "0%"), Y: coord("y1", axisY, "0%")}
		sh.To = typeset.Point{X: coord("x2", axisX, "100%"), Y: coord("y2", axisY, "0%")}
		if sh.From == sh.To || len(stops) == 1 {
			return solid()
		}
		return sh, nil, true
	}
	cx, cy := coord("cx", axisX, "50%"), coord("cy", axisY, "50%")
	rad := coord("r", axisDiag, "50%")
	fx, fy := cx, cy
	if _, ok := g.attrs["fx"]; ok {
		fx = coord("fx", axisX, "50%")
	}
	if _, ok := g.attrs["fy"]; ok {
		fy = coord("fy", axisY, "50%")
	}
	fr := max(coord("fr", axisDiag, "0%"), 0)
	if !numeric.Positive(rad) || len(stops) == 1 {
		return solid()
	}
	// SVG 1.1, 13.2.3: a focal point outside the end circle moves onto it.
	if d := detmath.Hypot(fx-cx, fy-cy); d > rad*focalInside {
		k := rad * focalInside / d
		fx, fy = cx+float64((fx-cx)*k), cy+float64((fy-cy)*k)
	}
	if fx == cx && fy == cy && fr == rad {
		return solid()
	}
	sh.Kind = typeset.Radial
	sh.From, sh.FromRadius = typeset.Point{X: fx, Y: fy}, fr
	sh.To, sh.ToRadius = typeset.Point{X: cx, Y: cy}, rad
	return sh, nil, true
}

// stops returns the colour stops of g (SVG 1.1, 13.2.4): each offset a
// number or a percentage clamped to [0, 1] and to at least the previous
// one, each colour its stop-color and stop-opacity, padded so that the
// list starts at 0 and ends at 1 as the typeset model asks. A list of
// fully transparent stops paints nothing and yields nil.
func (r *renderer) stops(g *gradient) []typeset.ColorStop {
	var out []typeset.ColorStop
	prev := 0.0
	for _, n := range g.stops {
		ss := r.styleOf(n)
		off := 0.0
		if v, ok := attrOK(n, "offset"); ok {
			if a, good := parseAlpha(v); good {
				off = a
			}
		}
		off = max(off, prev)
		prev = off
		c, ok := r.colorOf(ss.stopColor, ss)
		if !ok {
			c = typeset.Color{R: ss.stopColor.color.R, G: ss.stopColor.color.G, B: ss.stopColor.color.B}
		}
		c.A *= ss.stopAlpha
		out = append(out, typeset.ColorStop{Offset: off, Color: c})
	}
	if len(out) == 0 || !anyOpaque(out) {
		return nil
	}
	if out[0].Offset > 0 {
		out = append([]typeset.ColorStop{{Offset: 0, Color: out[0].Color}}, out...)
	}
	if out[len(out)-1].Offset < 1 {
		out = append(out, typeset.ColorStop{Offset: 1, Color: out[len(out)-1].Color})
	}
	out, sampled := typeset.FitStops(out)
	if sampled {
		r.d.warn(warn.LimitReached, warn.Approximated, typeset.SampledStops)
	}
	return out
}

// anyOpaque reports whether a stop is not fully transparent.
func anyOpaque(stops []typeset.ColorStop) bool {
	for _, s := range stops {
		if s.Color.A > 0 {
			return true
		}
	}
	return false
}

// clipRegion is one region of a clip path: the intersection of its paths,
// which nest as clipping groups.
type clipRegion []*typeset.Path

// clipMember is one child of a clip path: its outline in the clip path's
// coordinates and its clip rule, and the element el styled st it is, which may
// be clipped itself, in the document d, with the transform and the bounding box its clip resolves
// in.
type clipMember struct {
	ops  []typeset.PathOp
	rule typeset.FillRule
	el   *html.Node
	d    *Document
	st   *style
	m    typeset.Matrix
	box  bbox
	// merges marks a member that merges with others into one region
	// ([renderer.unite]).
	merges bool
}

// clipBox returns the bounding box of an element a clip path resolves in, its
// stroke bounding box when stroked asks for it.
type clipBox func(stroked bool) bbox

// clipOf returns the regions the clip-path of the element n styled st clips it
// to, in its user space, as [renderer.clipPath] does.
func (r *renderer) clipOf(n *html.Node, st *style, box clipBox, seen []*html.Node) ([]clipRegion, bool) {
	switch {
	case st.clipShape != nil:
		p := r.clipShape(n, st, box)
		return []clipRegion{{p}}, p == nil
	case st.clipPath != "":
		return r.clipPath(st.clipPath, box, seen)
	}
	return nil, false
}

// clipShape returns the outline of the basic shape or of the reference box
// that clips the element n styled st, in its user space, nil for one of no
// area, which hides it (CSS Masking 1, 5.1; CSS Shapes 1, 3 and 4.1). On an
// SVG element the content and the padding boxes are the bounding box, and the
// border and the margin boxes the stroke bounding box, the default; the
// view-box is as large as the nearest viewport and lies at the origin of the
// user space. The root is a box of CSS pixels, all of its boxes the viewport.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 clips each reference box as above, and
//     measures the view-box from the origin whatever the viewBox starts at.
//     A nested svg is clipped in the space its viewBox opens, to its
//     content's boxes. The root of an SVG image is clipped to circle(20px)
//     20 CSS pixels wide on each side, whatever its viewBox scales by.
//   - probe, html: the shape of a clipPath element takes the boxes of the
//     element that names it, that of a child of it the child's own.
func (r *renderer) clipShape(n *html.Node, st *style, box clipBox) *typeset.Path {
	c := st.clipShape.Compute(r.lc(st).css())
	b, m := bbox{x1: r.vw, y1: r.vh}, identity
	switch {
	case n == r.drawn.root:
		inv, ok := invert(r.host)
		if !ok {
			return nil
		}
		r.hostUsed = true
		b, m = bbox{x1: r.view.Width, y1: r.view.Height}, inv
	case !st.clipShape.ViewBox():
		b = box(c.Box == css.GeoBorder || c.Box == css.GeoMargin)
	}
	// A computed shape is in points.
	rect := typeset.Rect{X: float64(b.x0 * ptPerPx), Y: float64(b.y0 * ptPerPx), Width: float64((b.x1 - b.x0) * ptPerPx), Height: float64((b.y1 - b.y0) * ptPerPx)}
	var p *typeset.Path
	if c.Shape == nil {
		if rect.Width <= 0 || rect.Height <= 0 {
			return nil
		}
		p = &typeset.Path{Ops: typeset.RectOps(rect), Fill: &typeset.Fill{}}
	} else if p, _ = BasicShape(c.Shape, rect); p == nil {
		return nil
	}
	if len(p.Ops) >= chargeStep && !r.pass(len(p.Ops), 2*typeset.PathOpsCost(1)) {
		return nil
	}
	p.Ops = typeset.MapOps(p.Ops, scale(1/ptPerPx, 1/ptPerPx).Then(m))
	return p
}

// clipPath returns the clip path id names for an element whose bounding box
// is what box returns (SVG 1.1, 14.3.5), in its user space, as regions whose
// union it is: each child
// shape's or text's outline under its transform and the clip path's, in
// bounding box units when clipPathUnits asks, intersected with the clip
// path that child names; the regions then intersect the clip path the
// clip path itself names. Children without a clip path of their own and
// with the nonzero rule merge into one region, the union of their outlines
// ([renderer.unite]); a child with the evenodd rule or its own clip path
// stands alone, since a single path cannot unite them. Glyphs clip with
// the nonzero rule, as they fill.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 clips to the union of two shapes drawn in
//     opposite directions, and of a text and such a shape. It leaves a hole
//     where a child mirrored by its transform overlaps another, and where one
//     of two rules does: the union is drawn there too (SVG 1.1, 14.3.5).
//
// It reports empty for a clip path that has nothing to clip with, which
// hides the element; a reference that does not name a clipPath, or that leads back
// into the chain, returns no region and clips nothing. seen holds the clip
// paths of the chain so far.
func (r *renderer) clipPath(id string, box clipBox, seen []*html.Node) ([]clipRegion, bool) {
	cp := r.d.server(id)
	if cp == nil || cp.Data != "clipPath" {
		return nil, false
	}
	if slices.Contains(seen, cp) {
		// A reference back into the chain is an error (SVG 1.1, 14.3.5);
		// the link is dropped and the rest of the chain clips, as resvg
		// draws it.
		return nil, false
	}
	if !r.enter() {
		return nil, true
	}
	defer r.leave()
	seen = append(seen, cp)
	cs := r.styleOf(cp)
	m := r.transformOf(cp, cs)
	if attrOf(cp, "clipPathUnits") == "objectBoundingBox" {
		b := box(false)
		if !b.hasArea() {
			return nil, true
		}
		m = m.Then(typeset.Matrix{A: b.x1 - b.x0, D: b.y1 - b.y0, E: b.x0, F: b.y0})
	}
	var members []clipMember
	for c := cp.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Namespace != "svg" {
			continue
		}
		if r.stop() {
			return nil, true
		}
		if mb, ok := r.clipChild(c, m); ok {
			if len(mb.ops) >= chargeStep && !r.pass(len(mb.ops), 2*typeset.PathOpsCost(1)) {
				return nil, true
			}
			members = append(members, mb)
		}
	}
	var regions []clipRegion
	if merged := r.unite(members); len(merged) > 0 {
		regions = append(regions, clipRegion{{Ops: merged, Fill: &typeset.Fill{Rule: typeset.NonZero}}})
	}
	for _, mb := range members {
		if mb.merges {
			continue
		}
		own := &typeset.Path{Ops: mb.ops, Fill: &typeset.Fill{Rule: mb.rule}}
		if !mb.st.clipped() {
			regions = append(regions, clipRegion{own})
			continue
		}
		// The child's clip path is in the child's user space.
		el, est, box := mb.el, mb.st, mb.box // the closure would else allocate mb on every turn
		leave := r.within(mb.d)
		sub, empty := r.clipOf(el, est, func(stroked bool) bbox {
			if stroked || est.clipShape != nil {
				return r.bboxOf(el, est, identity, stroked)
			}
			return box
		}, seen)
		leave()
		if empty {
			continue
		}
		if len(sub) == 0 {
			regions = append(regions, clipRegion{own})
			continue
		}
		for _, sr := range sub {
			reg := clipRegion{own}
			if !r.pass(1, clipRegionCost+typeset.ContentCost(asContent(sr))) {
				return nil, true
			}
			for _, p := range sr {
				reg = append(reg, &typeset.Path{Ops: typeset.MapOps(p.Ops, mb.m), Fill: p.Fill})
			}
			regions = append(regions, reg)
		}
	}
	if len(regions) == 0 {
		return nil, true
	}
	r.clipOutside(cs)
	if cs.clipped() {
		sub, empty := r.clipOf(cp, cs, box, seen)
		if empty {
			return nil, true
		}
		if len(sub) > 0 {
			var both []clipRegion
			for _, a := range regions {
				for _, b := range sub {
					if !r.pass(len(a)+len(b), clipRegionCost) {
						return nil, true
					}
					both = append(both, append(slices.Clone(a), b...))
				}
			}
			regions = both
		}
	}
	return regions, false
}

// asContent returns the paths of reg as content.
func asContent(reg clipRegion) []typeset.Fragment {
	out := make([]typeset.Fragment, len(reg))
	for i, p := range reg {
		out[i] = p
	}
	return out
}

// clipChild returns the child c of a clip path whose transform is m as a
// member of its union: a shape, a use referencing a shape directly (SVG
// 1.1, 14.3.5) or a text element. It reports false for anything else, or
// for a child that is not displayed, not visible or empty.
func (r *renderer) clipChild(c *html.Node, m typeset.Matrix) (clipMember, bool) {
	el := c
	local := identity
	var es *style
	if el.Data == "use" {
		d, t := r.used(el)
		if t == nil || !shapes[t.Data] && t.Data != "text" {
			return clipMember{}, false
		}
		us := r.styleOf(el)
		ux := r.length(el, "x", us, axisX, 0)
		uy := r.length(el, "y", us, axisY, 0)
		local = typeset.Translate(ux, uy).Then(r.transformOf(el, us))
		us = r.handed(us, d)
		defer r.within(d)()
		es = r.computeStyle(t, us)
		el = t
	}
	if !shapes[el.Data] && el.Data != "text" {
		return clipMember{}, false
	}
	if es == nil {
		es = r.styleOf(el)
	}
	if !es.displayed {
		return clipMember{}, false
	}
	local = r.transformOf(el, es).Then(local)
	var g []typeset.PathOp
	rule := es.clipRule
	if el.Data == "text" {
		g = r.textOutline(el, es)
		rule = typeset.NonZero
	} else if es.visible {
		g = r.geometry(el, es)
	}
	if len(g) == 0 {
		return clipMember{}, false
	}
	cm := local.Then(m)
	r.clipOutside(es)
	return clipMember{ops: typeset.MapOps(g, cm), rule: rule, el: el, d: r.d, st: es, m: cm, box: opsBBox(g), merges: rule == typeset.NonZero && !es.clipped()}, true
}

// bboxOf returns the bounding box of the element n styled st, in the
// coordinates m maps its user space to (SVG 1.1, 7.11; SVG 2, 8.10): of its
// outline for a shape, of the cells of its characters for a text, of the
// box it is placed in for a picture and a foreign object, and of what they
// draw for the containers and a use, without what clips it. stroked asks for
// the stroke bounding box, which holds the strokes too, dashes and markers
// aside.
//
// # Corpus evidence
//
//   - probe, svg: getBBox in Chromium 156 counts what visibility hides and
//     leaves out what display removes, strokes, the children a switch does
//     not take and those whose conditions fail; it takes the content of a
//     nested svg and of a symbol through their viewBox, whether or not
//     their viewport clips it.
//   - probe, html: the stroke-box of Chromium 156 is that of the stroke's
//     outline, its caps and miters included, as if it had no dashes, no
//     vector-effect and any opacity; that of a text is its cells grown by
//     the whole width of the stroke the text element has; that of a group
//     holds those of its children without what clips them or their markers.
func (r *renderer) bboxOf(n *html.Node, st *style, m typeset.Matrix, stroked bool) bbox {
	if r.stop() || !r.enter() {
		return bbox{}
	}
	defer r.leave()
	switch {
	case shapes[n.Data]:
		ops := r.geometry(n, st)
		if !r.read(ops) {
			return bbox{}
		}
		if stroked {
			return r.outlineBBox(n, ops, st).mapped(m)
		}
		return opsBBox(typeset.MapOps(ops, m))
	case n.Data == "text":
		pieces := r.measureText(n, st)
		if stroked {
			return r.textBBox(pieces, identity).grown(r.strokeWidth(st)).mapped(m)
		}
		return r.textBBox(pieces, m)
	case n.Data == "image":
		var b bbox
		if pl, ok := r.placeImage(n, st); ok {
			b.addRect(m, pl.x, pl.y, pl.w, pl.h)
		}
		return b
	case n.Data == "foreignObject":
		var b bbox
		b.addRect(m, r.length(n, "x", st, axisX, 0), r.length(n, "y", st, axisY, 0),
			r.length(n, "width", st, axisX, 0), r.length(n, "height", st, axisY, 0))
		return b
	case n.Data == "use":
		return r.useBBox(n, st, m, stroked)
	case n.Data == "switch":
		if c := r.switched(n); c != nil {
			return r.childBBox(c, st, m, stroked)
		}
	case n.Data == "svg" && n != r.drawn.root:
		return r.viewportBBox(r.viewportOf(n, st, nil, nil), m, stroked)
	case containers[n.Data]:
		return r.childrenBBox(n, st, m, stroked)
	}
	return bbox{}
}

// useBBox is [renderer.bboxOf] of the use element n.
func (r *renderer) useBBox(n *html.Node, st *style, m typeset.Matrix, stroked bool) bbox {
	d, t := r.used(n)
	if t == nil || r.loops(r.boxing[t]) || isAncestor(t, n) {
		return bbox{}
	}
	r.boxing[t] = true
	defer delete(r.boxing, t)
	m = typeset.Translate(r.length(n, "x", st, axisX, 0), r.length(n, "y", st, axisY, 0)).Then(m)
	st = r.handed(st, d)
	defer r.within(d)()
	if t.Data != "symbol" && t.Data != "svg" {
		return r.childBBox(t, st, m, stroked)
	}
	ts := r.computeStyle(t, st)
	if !ts.displayed {
		return bbox{}
	}
	return r.viewportBBox(r.viewportOf(t, ts, n, st), r.transformOf(t, ts).Then(m), stroked)
}

// viewportBBox returns the bounding box of what the viewport v shows.
func (r *renderer) viewportBBox(v viewport, m typeset.Matrix, stroked bool) bbox {
	vm, leave, ok := r.enterViewport(v)
	if !ok {
		return bbox{}
	}
	defer leave()
	return r.childrenBBox(v.n, v.st, vm.Then(typeset.Translate(v.x, v.y).Then(m)), stroked)
}

// childrenBBox returns the bounding box of the children of n, styled st.
func (r *renderer) childrenBBox(n *html.Node, st *style, m typeset.Matrix, stroked bool) bbox {
	var b bbox
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Namespace == "svg" {
			if cb := r.childBBox(c, st, m, stroked); cb.ok {
				b.add(typeset.Point{X: cb.x0, Y: cb.y0})
				b.add(typeset.Point{X: cb.x1, Y: cb.y1})
			}
		}
	}
	return b
}

// childBBox returns the bounding box of c, a child of an element styled
// parent, under its own transform.
func (r *renderer) childBBox(c *html.Node, parent *style, m typeset.Matrix, stroked bool) bbox {
	if !passes(c) {
		return bbox{}
	}
	cs := r.computeStyle(c, parent)
	if !cs.displayed {
		return bbox{}
	}
	return r.bboxOf(c, cs, r.transformOf(c, cs).Then(m), stroked)
}
