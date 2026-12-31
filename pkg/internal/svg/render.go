package svg

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Transforms become typeset groups rather than being applied to the
// points: a group transforms a gradient, a dash pattern, a stroke's width
// and a glyph run exactly as the SVG user space does (SVG 1.1, 7.4), which
// moving the points alone would not. Consecutive shapes under one
// transform share one group, and a group opened for opacity or a clip
// carries the transform in force, so the nesting stays shallow.

// container collects the fragments of one typeset group.
type container struct {
	out []typeset.Fragment
	// last is the transform group appended last, lastM its transform, so
	// consecutive shapes under one transform share it.
	last  *typeset.Group
	lastM typeset.Matrix
}

// sink is where an element paints: a container, the transform from the
// element's user space to the container's coordinates, the groups open
// above it and the opacity folded into its colours.
type sink struct {
	c       *container
	pending typeset.Matrix
	nest    int
	alpha   float64
	// ctm is the transform from the element's user space to the root's,
	// which a groups' content shares with the element that opened it.
	ctm typeset.Matrix
}

// with returns the sink of a child whose transform is local.
func (s sink) with(local typeset.Matrix) sink {
	s.pending = local.Then(s.pending)
	s.ctm = local.Then(s.ctm)
	return s
}

// renderer draws one Document at one viewport size.
type renderer struct {
	// ctx is the context of the one rendering the renderer serves: it
	// lives within [Document.render] and never past it.
	ctx context.Context
	// drawn is the document drawn, and d the one of the elements being
	// drawn, which a use element changes ([renderer.within]).
	drawn, d *Document
	// vw and vh are the viewport percentages resolve against, in user
	// units.
	vw, vh float64
	// active holds the elements uses are drawing, boxing those a bounding
	// box is being computed through.
	active, boxing map[*html.Node]bool
	// full ends the drawing, err is why when that fails the conversion.
	full bool
	err  error
	// depth is how deep the element drawn nests, count the elements
	// visited, ticks the operations [renderer.tick] counted since it last
	// looked at the context, and passing what the budget holds until the
	// rendering ends.
	depth, count, ticks int
	// held is what the budget holds for what the drawing keeps.
	held int64
	// settled is how many of count [renderer.settleVisits] settled.
	settled int64
	passing int64
	// outlines holds the glyph outlines of each face by key, nil for a
	// face whose outlines cannot be read.
	outlines map[string]*outlineFont
	// strokeBoxes holds the stroke bounding boxes of the shapes measured,
	// which each group around them that clips asks for.
	strokeBoxes map[strokeKey]bbox
	// masking holds the mask elements whose content is being drawn, so a
	// mask reached again from its own content is dropped; blends reports
	// a group drawn under a blend mode.
	masking map[*html.Node]bool
	blends  bool
	// marking holds the marker elements whose content is being drawn.
	marking map[*html.Node]bool
	// patterning holds the patterns whose content is being drawn.
	patterning map[*html.Node]bool
	// imaging holds the elements the feImage primitives being applied draw.
	imaging map[*html.Node]bool
	// gradients holds the gradients the shapes drawn refer to.
	gradients map[gradientKey]*gradient
	// contents holds what markers, patterns and masks drew of their
	// children, and looped reports a reference left out since it was last
	// cleared because it leads back to an element being drawn, or nests past
	// a cap ([renderer.contentOf]).
	contents map[contentKey]*content
	looped   bool
	// filterPixels counts the pixels of the filtered elements drawn.
	filterPixels effect.Page
	// host maps the root's user space to the host coordinate space, the
	// CSS pixels of the viewport the drawing fills (SVG 2, 13.6), and
	// hostUsed reports a stroke drawn in it, or a text placed on its pixels
	// ([renderer.enterBox]), whose drawing then depends on the viewport's
	// size.
	host     typeset.Matrix
	hostUsed bool
	// view is the viewport the drawing fills in CSS pixels, empty for
	// content that is no drawing. draft reports the drawing at the default
	// size that looks for images and warnings: it draws no filter list, and
	// unfiltered reports that it left one out.
	view              typeset.Rect
	draft, unfiltered bool
	// ctm maps the user space of the element being drawn to the root's.
	ctm typeset.Matrix
	// xHeights holds the x-height of the faces measured.
	xHeights map[*text.Face]xHeight
	// links are the link regions of the rendering in the order their
	// elements are drawn, opened the regions of the a elements being
	// drawn.
	links, opened []*region
}

func newRenderer(ctx context.Context, d *Document, vw, vh float64, host typeset.Matrix) *renderer {
	return &renderer{ctx: ctx, drawn: d, d: d, vw: vw, vh: vh, active: map[*html.Node]bool{}, boxing: map[*html.Node]bool{}, host: host, ctm: identity, depth: 1}
}

// styleOf is [Document.styleOf].
func (r *renderer) styleOf(n *html.Node) *style {
	r.tick(1)
	return r.d.styleOf(r.ctx, n)
}

// computeStyle is [Document.computeStyle], what the budget holds for it given
// back once the drawing ends: the elements under it take its custom
// properties.
func (r *renderer) computeStyle(n *html.Node, parent *style) *style {
	r.tick(1)
	st, held := r.d.computeStyle(r.ctx, n, parent)
	r.passing += held
	return st
}

// lc returns the length context of an element styled st.
func (r *renderer) lc(st *style) lengthCtx {
	return st.lc(r.vw, r.vh)
}

// length reads the length key of n in user units, its geometry property
// or its attribute, def when it is absent or invalid.
func (r *renderer) length(n *html.Node, key string, st *style, a axis, def float64) float64 {
	l, ok := parseCSSLength(geometryOf(n, st, key))
	if !ok {
		return def
	}
	return l.resolve(r.lc(st), a)
}

// root draws the root element and returns its fragments in user units.
func (r *renderer) root() []typeset.Fragment {
	c := &container{}
	st := r.styleOf(r.d.root)
	if !st.displayed {
		return nil
	}
	s := sink{c: c, pending: identity, alpha: 1, ctm: identity}
	inner, done := r.open(s, r.d.root, st, nil)
	r.children(r.d.root, st, inner)
	done()
	if r.blends && len(c.out) > 0 {
		// What blends inside the drawing blends with the drawing alone:
		// an SVG root is an isolated group (CSS Compositing 1, 3.3).
		return []typeset.Fragment{&typeset.Group{Opacity: 1, Transparency: &typeset.TransparencyGroup{Isolated: true}, Content: c.out}}
	}
	return c.out
}

// stop counts an element visited and reports whether drawing must end: the
// context is done, or the budget refused what the drawing holds.
func (r *renderer) stop() bool { return r.visited(1) }

// visited is [renderer.stop] for n elements, or for as much work as they are.
func (r *renderer) visited(n int) bool {
	before := r.count / 256
	if r.count += n; r.count/256 != before {
		r.full = !r.settleVisits() || r.ctx.Err() != nil
	}
	return r.full
}

// read counts the reading of the outline ops of a shape of which nothing keeps
// ops, so that nothing charges them, and reports whether drawing goes on.
func (r *renderer) read(ops []typeset.PathOp) bool { return !r.visited(len(ops) / opsPerVisit) }

// children draws the element children of n, styled parent.
func (r *renderer) children(n *html.Node, parent *style, s sink) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Namespace == "svg" {
			r.element(c, parent, s)
		}
	}
}

// containers are the elements that draw their children (SVG 1.1, 1.6).
var containers = map[string]bool{"g": true, "a": true, "svg": true, "switch": true}

// shapes are the basic shapes and path (SVG 1.1, 8 and 9).
var shapes = map[string]bool{
	"rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true,
	"polygon": true, "path": true,
}

// unsupported names the elements left out with a warning, and why.
var unsupported = map[string]string{
	"video":  "video is not drawn",
	"audio":  "audio is not drawn",
	"iframe": "embedded documents are not drawn",
	"canvas": "canvas is not drawn",
}

// element draws the element n, a child of an element styled parent. Any
// element the renderer does not draw is skipped with its subtree, as SVG
// 1.1, 1.6 and 19.1 ask of unknown elements and of definitions such as
// defs, symbol, gradients and clipPath.
func (r *renderer) element(n *html.Node, parent *style, s sink) {
	name := n.Data
	if msg, ok := unsupported[name]; ok {
		r.d.warn(warn.ContentUnsupported, warn.Omitted, msg)
		return
	}
	if name == "foreignObject" && r.d.opts.Foreign == nil {
		r.d.warn(warn.ContentUnsupported, warn.Omitted, "foreign objects are not drawn")
		return
	}
	if !containers[name] && !shapes[name] && name != "use" && name != "text" && name != "image" && name != "foreignObject" {
		return
	}
	if r.stop() || !r.enter() {
		return
	}
	defer r.leave()
	if !passes(n) {
		return
	}
	st := r.computeStyle(n, parent)
	if !st.displayed {
		return
	}
	r.unsupportedProps(st)
	s = s.with(r.transformOf(n, st))
	outer := r.ctm
	r.ctm = s.ctm
	defer func() { r.ctm = outer }()
	switch {
	case name == "svg":
		r.viewport(r.viewportOf(n, st, nil, nil), s)
	case name == "use":
		r.use(n, st, s)
	case name == "switch":
		inner, done := r.open(s, n, st, nil)
		if c := r.switched(n); c != nil {
			r.element(c, st, inner)
		}
		done()
	case name == "a":
		inner, done := r.open(s, n, st, nil)
		g := r.anchorOf(n)
		if g != nil {
			r.opened = append(r.opened, g)
		}
		r.children(n, st, inner)
		if g != nil {
			r.opened = r.opened[:len(r.opened)-1]
		}
		done()
	case containers[name]:
		inner, done := r.open(s, n, st, nil)
		r.children(n, st, inner)
		done()
	case shapes[name]:
		r.shape(n, st, s)
	case name == "text":
		r.text(n, st, s)
	case name == "image":
		r.image(n, st, s)
	case name == "foreignObject":
		r.foreign(n, st, s)
	}
}

// switched returns the child the switch element n draws, the first that
// passes, nil for none. A foreign object that cannot be drawn fails, so that
// the fallback after it draws (SVG 2, 5.7.1 and 5.9).
func (r *renderer) switched(n *html.Node) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Namespace == "svg" && passes(c) && (c.Data != "foreignObject" || r.d.opts.Foreign != nil) {
			return c
		}
	}
	return nil
}

// unsupportedProps warns of the properties of st the renderer does not
// draw: clip paths outside the drawing, masks that name no mask element,
// plus-lighter and filters outside the drawing (SVG 1.1, 14.3 to 15).
func (r *renderer) unsupportedProps(st *style) {
	r.clipOutside(st)
	if st.maskBad {
		r.d.warn(warn.ContentUnsupported, warn.Approximated, "a mask that is not a reference to a mask element of the drawing is not drawn; the content is drawn unmasked")
	}
	if st.plusLighter {
		// PDF has no additive blend mode (ISO 32000-1, 11.3.5).
		r.d.warn(warn.ContentUnsupported, warn.Approximated, "mix-blend-mode plus-lighter is drawn as normal")
	}
	if st.filterBad {
		r.d.warn(warn.ContentUnsupported, warn.Approximated, "a filter outside the SVG drawing is not loaded; the content is drawn without it")
	}
}

// clipOutside warns of a clip-path of st that names another document.
func (r *renderer) clipOutside(st *style) {
	if st.clipBad {
		r.d.warn(warn.ContentUnsupported, warn.Approximated, "a clip-path outside the SVG drawing is not loaded; the content is drawn unclipped")
	}
}

// hrefOutside warns with msg and the effect of its loss when the href of
// n names something outside the drawing.
func (r *renderer) hrefOutside(n *html.Node, effect warn.Effect, msg string) {
	if namesOutside(href(n)) {
		r.d.warn(warn.ContentUnsupported, effect, msg)
	}
}

// passes evaluates the conditional processing attributes of n (SVG 1.1,
// 5.8): requiredExtensions names no extension litho supports, so any
// value fails; requiredFeatures is always true, as SVG 2 made it; and
// systemLanguage passes when it lists English, the language litho
// assumes.
func passes(n *html.Node) bool {
	if _, ok := attrOK(n, "requiredExtensions"); ok {
		return false
	}
	if v, ok := attrOK(n, "systemLanguage"); ok {
		for l := range strings.SplitSeq(v, ",") {
			l = strings.ToLower(strings.TrimSpace(l))
			if l == "en" || strings.HasPrefix(l, "en-") {
				return true
			}
		}
		return false
	}
	return true
}

// open starts the typeset group of an element styled st, for its
// opacity, its clip-path, its mask, its blend mode and its isolation, and
// returns the sink of its content and the function that closes the group.
// Without any of them it opens nothing. The bounding box, for an
// objectBoundingBox clip or mask or a filter, comes from box when given,
// else from the element's geometry, read once, where one of them asks it.
func (r *renderer) open(s sink, n *html.Node, st *style, box *bbox) (sink, func()) {
	if st.opacity >= 1 && !st.clipped() && !st.grouped() {
		return s, func() {}
	}
	return r.openBoxed(s, n, st, box, func(stroked bool) bbox { return r.bboxOf(n, st, identity, stroked) })
}

// openBoxed is [renderer.open] of an element whose bounding boxes measure
// returns.
func (r *renderer) openBoxed(s sink, n *html.Node, st *style, known *bbox, measure clipBox) (sink, func()) {
	op := st.opacity
	boxOf := func() bbox {
		if known == nil {
			b := measure(false)
			known = &b
		}
		return *known
	}
	regions, empty := r.clipOf(n, st, func(stroked bool) bbox {
		if stroked {
			return measure(true)
		}
		return boxOf()
	}, nil)
	if empty {
		// An empty clip path clips everything away (SVG 1.1, 14.3.5).
		op = 0
	}
	fx := effects{blend: st.blend, isolate: st.isolate}
	if st.mask != "" && op > 0 {
		m, found := r.mask(st.mask, boxOf)
		switch {
		case !found:
			// CSS Masking 1, 6.1 makes a mask that names no mask element
			// a layer of transparent black, which masks everything out;
			// Chromium draws the element unmasked, and so does litho.
		case len(m.Content) == 0:
			op = 0
		default:
			fx.mask = m
		}
	}
	if op <= 0 {
		s.alpha = 0
		return s, func() {}
	}
	if fx.blend != typeset.BlendNormal {
		r.blends = true
	}
	if len(regions) > 1 {
		if inner, done, ok := r.openUnion(s, op, regions, fx); ok {
			return inner, done
		}
		// One of the regions alone would leave out what the others show.
		regions = nil
	}
	if op >= 1 && len(regions) == 0 && !fx.any() && !st.filtered() {
		return s, func() {}
	}
	var first *typeset.Path
	var clips []*typeset.Path
	if len(regions) > 0 {
		first, clips = regions[0][0], regions[0][1:]
	}
	inner, done := r.openGroup(s, op, first, fx)
	// Clips that intersect, a clip path's own or its child's, nest.
	for _, c := range clips {
		var d2 func()
		inner, d2 = r.openGroup(inner, 1, c, effects{})
		outer := done
		done = func() { d2(); outer() }
	}
	if st.filtered() {
		// The filter applies to the element's rendering before its clip,
		// mask and opacity (Filter Effects 1, 6; CSS Masking 1, 4): its
		// content collects apart and becomes the filter's result.
		fc := &container{}
		outer, closeOuter := inner, done
		inner = sink{c: fc, pending: identity, nest: outer.nest, alpha: outer.alpha, ctm: outer.ctm}
		done = func() {
			if st.filters != nil || r.pixelated(st.filter) {
				r.filterList(n, st, outer, boxOf, fc.out)
			} else {
				for _, f := range r.filtered(st.filter, boxOf(), fc.out) {
					r.emit(outer, f)
				}
			}
			closeOuter()
		}
	}
	return inner, done
}

// effects are the compositing of an element's group beyond its opacity
// and its clip: its blend mode, whether it is isolated, and its mask.
type effects struct {
	blend   typeset.BlendMode
	isolate bool
	mask    *typeset.SoftMask
}

// any reports effects that need a group.
func (fx effects) any() bool {
	return fx.blend != typeset.BlendNormal || fx.isolate || fx.mask != nil
}

// openUnion opens the groups of content of opacity op clipped to the
// union of regions: the content is painted once in each region, which a
// single clipping path cannot unite. Where regions overlap, translucent
// content is painted twice. It reports false, opening nothing, with a
// warning, when the groups would nest past the cap.
func (r *renderer) openUnion(s sink, op float64, regions []clipRegion, fx effects) (sink, func(), bool) {
	depth := 0
	for _, reg := range regions {
		depth = max(depth, len(reg))
	}
	if op < 1 || fx.any() {
		depth++
	}
	if s.nest+depth > maxGroupNesting {
		r.d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("opacity and clipping nested deeper than %d levels are approximated", maxGroupNesting))
		return s, nil, false
	}
	c := &container{}
	inner := sink{c: c, pending: identity, nest: s.nest + depth, alpha: s.alpha, ctm: s.ctm}
	return inner, func() {
		if len(c.out) == 0 {
			return
		}
		// Each region paints the content again, and whoever walks the
		// drawing meets it as often.
		if !r.hold(len(regions)-1, typeset.ContentCost(c.out)) {
			return
		}
		var out []typeset.Fragment
		for _, reg := range regions {
			content := c.out
			for i, clip := range slices.Backward(reg) {
				r.hold(1, groupHeld(clip))
				m := identity
				if i == 0 && op >= 1 && !fx.any() {
					m = s.pending
				}
				content = []typeset.Fragment{&typeset.Group{Transform: m, Clip: clip, Opacity: 1, Content: content}}
			}
			out = append(out, content...)
		}
		if op < 1 || fx.any() {
			out = []typeset.Fragment{composite(&typeset.Group{Transform: s.pending, Opacity: op, Content: out}, fx)}
		}
		s.c.out = append(s.c.out, out...)
		s.c.last = nil
	}, true
}

// openGroup opens a typeset group of opacity op clipped to clip, in
// the coordinates of the sink's element, and returns the sink of its
// content and the function that closes it. Past the nesting cap it opens
// nothing: the opacity folds into the colours and the clip is dropped,
// with a warning.
func (r *renderer) openGroup(s sink, op float64, clip *typeset.Path, fx effects) (sink, func()) {
	if s.nest >= maxGroupNesting {
		r.d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("opacity, clipping, masks and blending nested deeper than %d levels are approximated", maxGroupNesting))
		s.alpha *= op
		return s, func() {}
	}
	g := &typeset.Group{Transform: s.pending, Clip: clip, Opacity: op}
	c := &container{}
	inner := sink{c: c, pending: identity, nest: s.nest + 1, alpha: s.alpha, ctm: s.ctm}
	return inner, func() {
		// A transform that collapses the group leaves nothing of it to see.
		if len(c.out) == 0 || !invertible(g.Transform) {
			return
		}
		r.hold(1, groupHeld(clip))
		g.Content = c.out
		s.c.out = append(s.c.out, composite(g, fx))
		s.c.last = nil
	}
}

// composite returns g under the effects fx, made one isolated
// transparency group when it is masked or isolated, or when its opacity
// is below 1 or it blends and its content paints more than one object:
// group opacity and blending apply to the group's result as a whole, so
// overlapping children do not show through each other (SVG 2, 3.2; CSS
// Color 4, 4.1; CSS Compositing 1, 3.2). One object composites alike
// under its own alpha and blend mode and costs no form XObject.
func composite(g *typeset.Group, fx effects) *typeset.Group {
	g.Blend = fx.blend
	if fx.isolate || fx.mask != nil || (g.Opacity < 1 || g.Blend != typeset.BlendNormal) && !typeset.OneObject(g.Content) {
		g.Transparency = &typeset.TransparencyGroup{Isolated: true, Mask: fx.mask}
	}
	return g
}

// emit adds a leaf fragment to the sink in its container's coordinates:
// moved there exactly when the transform in force allows (see
// [transformLeaf]), else under a group for that transform.
func (r *renderer) emit(s sink, f typeset.Fragment) {
	if !r.hold(1, typeset.FragmentCost(f)) {
		return
	}
	c := s.c
	if !isIdentity(s.pending) {
		if !invertible(s.pending) {
			return
		}
		if t, ok := transformLeaf(f, s.pending); ok {
			f = t
		} else {
			if c.last != nil && c.lastM == s.pending && len(c.out) > 0 && c.out[len(c.out)-1] == typeset.Fragment(c.last) {
				c.last.Content = append(c.last.Content, f)
				return
			}
			r.hold(1, groupHeld(nil))
			g := &typeset.Group{Transform: s.pending, Opacity: 1, Content: []typeset.Fragment{f}}
			c.out = append(c.out, g)
			c.last, c.lastM = g, s.pending
			return
		}
	}
	c.out = append(c.out, f)
	c.last = nil
}

// transformLeaf returns f with the transform m applied to its own
// coordinates, when that draws exactly what f under a group of m would: a
// path's points and its shading's transform move under any transform, its
// stroke's width and dashes scale under a similarity (rotation, uniform
// scale, translation); an image's rectangle under a positive axis-aligned
// scale; a glyph run under a positive uniform scale without rotation; a
// group absorbs m into its own transform. It reports false otherwise.
func transformLeaf(f typeset.Fragment, m typeset.Matrix) (typeset.Fragment, bool) {
	switch v := f.(type) {
	case *typeset.Group:
		g := *v
		g.Transform = v.Transform.Then(m)
		return &g, true
	case *typeset.Path:
		p := *v
		if v.Stroke != nil {
			k, ok := similarity(m)
			if !ok {
				return nil, false
			}
			st := *v.Stroke
			st.Width *= k
			st.DashPhase *= k
			if len(st.Dash) > 0 {
				st.Dash = append([]float64(nil), st.Dash...)
				for i := range st.Dash {
					st.Dash[i] *= k
				}
			}
			p.Stroke = &st
		}
		if v.Fill != nil && v.Fill.Shading != nil {
			fl := *v.Fill
			sh := *fl.Shading
			sh.Transform = sh.Transform.Then(m)
			fl.Shading = &sh
			p.Fill = &fl
		}
		if v.Fill != nil && v.Fill.Tiling != nil {
			fl := *v.Fill
			t := *fl.Tiling
			t.Transform = t.Transform.Then(m)
			fl.Tiling = &t
			p.Fill = &fl
		}
		p.Ops = typeset.MapOps(v.Ops, m)
		return &p, true
	case *typeset.Image:
		if m.B != 0 || m.C != 0 || !numeric.Positive(m.A) || !numeric.Positive(m.D) {
			return nil, false
		}
		im := *v
		im.Rect = typeset.Rect{X: float64(m.A*v.Rect.X) + m.E, Y: float64(m.D*v.Rect.Y) + m.F, Width: m.A * v.Rect.Width, Height: m.D * v.Rect.Height}
		return &im, true
	case *typeset.Text:
		if m.B != 0 || m.C != 0 || m.A != m.D || !numeric.Positive(m.A) || v.Size*m.A > maxFontSize {
			return nil, false
		}
		k := m.A
		t := *v
		if v.Outline != nil {
			o := *v.Outline
			if o.Width *= k; o.Width > typeset.MaxOutlineWidth {
				return nil, false
			}
			t.Outline = &o
		}
		t.Size *= k
		t.Stroke *= k
		t.Origin = m.Apply(v.Origin)
		t.CloneGlyphs()
		for i := range t.Glyphs {
			t.Glyphs[i].X *= k
			t.SetGlyphY(i, t.GlyphY(i)*k)
		}
		return &t, true
	}
	return nil, false
}

// similarity reports whether m is a similarity, a rotation or reflection
// with a uniform scale and a translation, and its scale factor.
func similarity(m typeset.Matrix) (float64, bool) {
	const eps = 1e-9
	k := detmath.Hypot(m.A, m.B)
	if !numeric.Positive(k) {
		return 0, false
	}
	rot := math.Abs(m.A-m.D) <= eps*k && math.Abs(m.B+m.C) <= eps*k
	refl := math.Abs(m.A+m.D) <= eps*k && math.Abs(m.B-m.C) <= eps*k
	return k, rot || refl
}

// viewport is a viewport inside the drawing (SVG 1.1, 7.9): the svg or
// symbol element whose children it shows, styled st, at (x, y) of w by h.
type viewport struct {
	n          *html.Node
	st         *style
	x, y, w, h float64
}

// viewportOf returns the viewport of the svg or symbol element n styled st,
// 100% wide and high by default. The width and height of use, the use
// element styled us that instantiates n, nil for none, replace those n
// states (SVG 2, 5.5).
//
// # Corpus evidence
//
//   - probe, svg: Chromium 156 places a symbol at its own x and y, sizes it
//     by its own width and height where the use states none, and resolves
//     the percentages in it against that size, whether or not it has a
//     viewBox.
func (r *renderer) viewportOf(n *html.Node, st *style, use *html.Node, us *style) viewport {
	v := viewport{n: n, st: st, x: r.length(n, "x", st, axisX, 0), y: r.length(n, "y", st, axisY, 0)}
	v.w, v.h = r.length(n, "width", st, axisX, r.vw), r.length(n, "height", st, axisY, r.vh)
	if use != nil {
		v.w, v.h = r.length(use, "width", us, axisX, v.w), r.length(use, "height", us, axisY, v.h)
	}
	return v
}

// enterViewport makes v the viewport percentages resolve against, and
// returns the transform of its viewBox and the function that restores the
// outer viewport. It reports false, changing nothing, for a viewport that
// shows nothing: a zero width or height disables rendering (SVG 1.1, 7.9).
func (r *renderer) enterViewport(v viewport) (typeset.Matrix, func(), bool) {
	m, vw, vh, ok := v.space()
	if !ok {
		return identity, nil, false
	}
	ovw, ovh := r.vw, r.vh
	r.vw, r.vh = vw, vh
	return m, func() { r.vw, r.vh = ovw, ovh }, true
}

// space returns the transform of v's viewBox and the size of v in the user
// space it opens, false for a viewport that shows nothing.
func (v viewport) space() (m typeset.Matrix, w, h float64, ok bool) {
	if !numeric.Positive(v.w) || !numeric.Positive(v.h) {
		return identity, 0, 0, false
	}
	vb := parseViewBox(attrOf(v.n, "viewBox"))
	if !vb.ok {
		return identity, v.w, v.h, true
	}
	m, ok = viewBoxTransform(vb, parseAspect(attrOf(v.n, "preserveAspectRatio")), v.w, v.h)
	return m, vb.w, vb.h, ok
}

// viewport draws v, its content clipped to it unless overflow is visible. The
// lengths of its filter and of the shape that clips it are of the user space
// it opens.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws drop-shadow(4px 4px red) of a nested
//     svg whose viewBox scales by a half 2 CSS pixels away.
func (r *renderer) viewport(v viewport, s sink) {
	if !numeric.Positive(v.w) || !numeric.Positive(v.h) {
		return
	}
	var clip *typeset.Path
	if !v.st.overflowOK {
		clip = &typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: v.x, Y: v.y, Width: v.w, Height: v.h}), Fill: &typeset.Fill{}}
	}
	own := v.st.filters != nil || v.st.clipShape != nil
	inv := identity
	if own {
		m, _, _, ok := v.space()
		if !ok {
			return
		}
		m = m.Then(typeset.Translate(v.x, v.y))
		if inv, ok = invert(m); !ok {
			return
		}
		if clip != nil {
			clip.Ops = typeset.MapOps(clip.Ops, inv)
		}
		s = s.with(m)
	}
	outer := r.ctm
	r.ctm = s.ctm
	defer func() { r.ctm = outer }()
	inner, done := r.openBoxed(s, v.n, v.st, nil, func(stroked bool) bbox { return r.viewportBBox(v, inv, stroked) })
	if clip != nil && inner.alpha > 0 {
		// The viewport's clip goes inside the element's own opacity and clip.
		opened, closeClip := r.openGroup(inner, 1, clip, effects{})
		inner = opened
		defer done()
		done = closeClip
	}
	defer done()
	m, leave, ok := r.enterViewport(v)
	if !ok {
		return
	}
	defer leave()
	if !own {
		inner = inner.with(typeset.Translate(v.x, v.y)).with(m)
	}
	r.children(v.n, v.st, inner)
}

// useOutside is the warning of a use element that names another document the
// drawing loads none of.
const useOutside = "a use element was left out: the document it references is not loaded"

// use draws the element a use references (SVG 1.1, 5.6), styled as the use's
// child. A symbol, or an svg, becomes a
// viewport of the use's width and height, 100% by default, under its own
// transform (SVG 2, 5.5; SVG 1.1 gives a symbol none). A reference that does
// not resolve, or that leads back to itself, draws nothing. One to an element of
// another document ([Options.Use]) draws it as it does one of the drawing,
// styled by the rules of its own document.
//
// # Corpus evidence
//
//   - probe, svg: Chromium 159 applies the transform of a symbol after the x
//     and y of the use and before the symbol's own x, y, clip and viewBox. Its
//     percentages and its origin are those of the viewport around the use.
//   - resvg/svg: structure/symbol/with-transform.svg expects the transform
//     ignored, as SVG 1.1 has it.
func (r *renderer) use(n *html.Node, st *style, s sink) {
	d, target := r.used(n)
	if target == nil || r.loops(r.active[target]) || isAncestor(target, n) {
		return
	}
	r.active[target] = true
	defer delete(r.active, target)
	inner, done := r.open(s, n, st, nil)
	defer done()
	st = r.handed(st, d)
	defer r.within(d)()
	switch target.Data {
	case "symbol", "svg":
		if !r.enter() {
			return
		}
		defer r.leave()
		ts := r.computeStyle(target, st)
		if !ts.displayed {
			return
		}
		r.viewport(r.viewportOf(target, ts, n, st), inner.with(r.transformOf(target, ts)))
	default:
		r.element(target, st, inner)
	}
}

// loops notes and returns back, whether a reference leads back to an element
// being drawn or nests past a cap: what holds it then draws elsewhere what
// it does not draw here.
func (r *renderer) loops(back bool) bool {
	r.looped = r.looped || back
	return back
}

// isAncestor reports whether a is n or one of its ancestors: a use inside
// what it references is a circular reference (SVG 1.1, 5.6).
func isAncestor(a, n *html.Node) bool {
	for p := n; p != nil; p = p.Parent {
		if p == a {
			return true
		}
	}
	return false
}
