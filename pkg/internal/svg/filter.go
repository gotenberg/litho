package svg

import (
	"context"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/cssfilter"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// colourMatrixValues is the count a matrix of feColorMatrix holds (Filter
// Effects 1, 9.6).
const colourMatrixValues = 20

// primNames are the filter primitives' names by their lower case: an
// HTML parser lowercases the names its table of SVG elements does not
// list, feDropShadow among them (HTML Standard, 13.2.6.5).
var primNames = map[string]string{}

func init() {
	for name := range filterPrims {
		primNames[strings.ToLower(name)] = name
	}
}

// primName returns the name of the filter primitive n, as Filter Effects
// 1 spells it, "" for an element that is none.
func primName(n *html.Node) string {
	return primNames[strings.ToLower(n.Data)]
}

// filterPrims are the filter primitives the renderer draws.
var filterPrims = map[string]bool{
	"feGaussianBlur": true, "feOffset": true, "feFlood": true, "feColorMatrix": true,
	"feComponentTransfer": true, "feComposite": true, "feBlend": true, "feMerge": true,
	"feMorphology": true, "feTile": true, "feDropShadow": true,
	"feTurbulence": true, "feConvolveMatrix": true, "feDisplacementMap": true,
	"feDiffuseLighting": true, "feSpecularLighting": true, "feImage": true,
}

// filterGraph is a filter element resolved for one element: its region
// and its primitives, in the user space of the element it filters.
type filterGraph struct {
	r  *renderer
	el *html.Node
	// x, y, w, h are the filter region (Filter Effects 1, 7.2).
	x, y, w, h float64
	// box is the filtered element's bounding box, and obb reports
	// primitiveUnits objectBoundingBox, whose lengths are fractions of
	// it.
	box   bbox
	obb   bool
	prims []*html.Node
	// steps are those of prims the renderer draws, and last what [stepsOf]
	// returns with them.
	steps []filterStep
	last  []int
	st    *style
	// ctm maps the user space to the root's.
	ctm typeset.Matrix
}

// filterGraph returns the filter element of id resolved for an element
// whose bounding box is box (Filter Effects 1, 7): its region, x, y,
// width and height in filterUnits, objectBoundingBox by default at -10%,
// -10%, 120% and 120%. found reports an id that names a filter element; a
// graph with an empty region, or one in bounding box units of an element
// without area, draws nothing.
func (r *renderer) filterGraph(id string, box bbox) (g *filterGraph, found bool) {
	fe := r.d.byID(id)
	if fe == nil || fe.Data != "filter" {
		return nil, false
	}
	fs := r.styleOf(fe)
	g = &filterGraph{r: r, el: fe, box: box, st: fs, ctm: r.ctm, obb: attrOf(fe, "primitiveUnits") == "objectBoundingBox"}
	bw, bh := box.x1-box.x0, box.y1-box.y0
	hasBox := box.ok && numeric.Positive(bw) && numeric.Positive(bh)
	user := attrOf(fe, "filterUnits") == "userSpaceOnUse"
	region := func(k string, a axis, def string) float64 {
		l, ok := parseLength(attrOf(fe, k))
		if _, set := attrOK(fe, k); !set || !ok {
			l, _ = parseLength(def)
		}
		if user {
			return l.resolve(r.lc(fs), a)
		}
		v := l.v
		if l.u == unitPercent {
			v /= 100
		}
		if a == axisX {
			return v * bw
		}
		return v * bh
	}
	if !user && !hasBox || g.obb && !hasBox {
		return g, true
	}
	g.x, g.y = region("x", axisX, "-10%"), region("y", axisY, "-10%")
	g.w, g.h = region("width", axisX, "120%"), region("height", axisY, "120%")
	if !user {
		g.x, g.y = box.x0+g.x, box.y0+g.y
	}
	for c := fe.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Namespace != "svg" {
			continue
		}
		g.prims = append(g.prims, c)
	}
	g.steps, g.last = stepsOf(g.prims)
	return g, true
}

// empty reports a graph that draws nothing: a region without area.
func (g *filterGraph) empty() bool {
	return !(g.w > 0) || !(g.h > 0) || !numeric.Finite(g.x) || !numeric.Finite(g.y)
}

// sigma returns the smallest standard deviation of the graph's blurs in
// user units, 0 for a graph that blurs nothing: what sets its resolution. A
// graph of a primitive that depends on the pixels counts as the sharpest.
func (g *filterGraph) sigma() float64 {
	if g.pixelated() {
		return sharpest
	}
	s := 0.0
	for _, p := range g.prims {
		name := primName(p)
		if name != "feGaussianBlur" && name != "feDropShadow" {
			continue
		}
		sx, sy := g.deviation(p)
		for _, v := range []float64{sx, sy} {
			if v > 0 && (s == 0 || v < s) {
				s = v
			}
		}
	}
	return s
}

// pixelated reports whether the graph holds a primitive of [pixelPrims].
func (g *filterGraph) pixelated() bool {
	return slices.ContainsFunc(g.prims, func(p *html.Node) bool { return pixelPrims[primName(p)] })
}

// deviation returns the stdDeviation of p in user units along x and y.
func (g *filterGraph) deviation(p *html.Node) (float64, float64) {
	v, ok := parseNumberList(attrOf(p, "stdDeviation"), 2)
	if !ok || len(v) == 0 {
		return 0, 0
	}
	sx, sy := v[0], v[0]
	if len(v) == 2 {
		sy = v[1]
	}
	return g.length(sx, axisX), g.length(sy, axisY)
}

// blurEdge returns what the feGaussianBlur p reads past the edge of its input
// (Filter Effects 1, 9.14).
func blurEdge(p *html.Node) effect.Edge {
	switch attrOf(p, "edgeMode") {
	case "duplicate":
		return effect.EdgeDuplicate
	case "wrap":
		return effect.EdgeWrap
	}
	return effect.EdgeNone
}

// length returns v, a number of primitiveUnits along a, in user units.
func (g *filterGraph) length(v float64, a axis) float64 {
	if !g.obb {
		return v
	}
	if a == axisX {
		return float64(v * (g.box.x1 - g.box.x0))
	}
	return float64(v * (g.box.y1 - g.box.y0))
}

// subregion returns the primitive subregion of p in pixels (Filter
// Effects 1, 8.2): its x, y, width and height in primitiveUnits, each
// absent one taken from def, the union of its inputs' subregions or the
// filter region; within the filter region.
func (g *filterGraph) subregion(p *html.Node, def image.Rectangle, pass *filterPass) image.Rectangle {
	region := pass.region
	if def.Empty() {
		def = region
	}
	if !slices.ContainsFunc([]string{"x", "y", "width", "height"}, func(key string) bool {
		_, has := attrOK(p, key)
		return has
	}) {
		return def.Intersect(region)
	}
	k := float64(region.Dx()) / g.w
	ox, oy := g.x-float64(region.Min.X)/k, g.y-float64(region.Min.Y)/k
	// The default edges in user units.
	dx0, dy0 := ox+float64(def.Min.X)/k, oy+float64(def.Min.Y)/k
	dx1, dy1 := ox+float64(def.Max.X)/k, oy+float64(def.Max.Y)/k
	x, y, w, h := g.place(p, dx0, dy0, dx1-dx0, dy1-dy0)
	if !(w > 0) || !(h > 0) {
		return image.Rectangle{}
	}
	return pass.px(x, y, w, h).Intersect(region)
}

// place returns the x, y, width and height of the primitive p in user units,
// those it does not state as they are given.
func (g *filterGraph) place(p *html.Node, x, y, w, h float64) (px, py, pw, ph float64) {
	at := func(key string, a axis, def float64) float64 {
		l, ok := parseLength(attrOf(p, key))
		if !ok {
			return def
		}
		if !g.obb {
			return l.resolve(g.r.lc(g.st), a)
		}
		v := l.v
		if l.u == unitPercent {
			v /= 100
		}
		if a == axisX {
			if key == "x" {
				return g.box.x0 + float64(v*(g.box.x1-g.box.x0))
			}
			return float64(v * (g.box.x1 - g.box.x0))
		}
		if key == "y" {
			return g.box.y0 + float64(v*(g.box.y1-g.box.y0))
		}
		return float64(v * (g.box.y1 - g.box.y0))
	}
	return at("x", axisX, x), at("y", axisY, y), at("width", axisX, w), at("height", axisY, h)
}

// primitive applies the filter primitive p of name, styled ps, in the colour
// space linear asks, and returns its result and the union of its inputs'
// subregions, empty for a primitive with none.
func (g *filterGraph) primitive(ctx context.Context, p *html.Node, name string, ps *style, linear bool, pass *filterPass) (*effect.Surface, image.Rectangle, error) {
	k := pass.k
	// num reads a number attribute of p, 0 when it is absent or invalid,
	// the default of every one the primitives read here.
	num := func(key string) float64 {
		v, _ := parseNumber(attrOf(p, key)) // an invalid number reads as absent: 0
		return v
	}
	switch name {
	case "feFlood":
		s, err := pass.fresh(ctx)
		if err != nil {
			return nil, image.Rectangle{}, err
		}
		c, ok := g.r.colorOf(ps.floodColor, ps)
		if !ok && ps.floodColor.kind != paintCurrent {
			return s, image.Rectangle{}, nil
		}
		ec := effect.ColorOf(typeset.Color{R: c.R, G: c.G, B: c.B, A: float64(c.A * ps.floodAlpha)})
		if linear {
			ec.R, ec.G, ec.B = toLinear[ec.R], toLinear[ec.G], toLinear[ec.B]
		}
		return s, image.Rectangle{}, effect.Flood(ctx, s, ec)
	case "feMerge":
		s, err := pass.fresh(ctx)
		if err != nil {
			return nil, image.Rectangle{}, err
		}
		var union image.Rectangle
		for i := range pass.at.in {
			node, rect, err := pass.in(ctx, i, linear, true)
			if err != nil {
				return nil, image.Rectangle{}, err
			}
			union = union.Union(rect)
			if err := effect.Composite(ctx, s, node, effect.Over); err != nil {
				return nil, image.Rectangle{}, err
			}
			pass.done(node)
		}
		return s, union, nil
	}
	// These only read their input: they draw into another surface.
	read := name == "feComposite" || name == "feBlend" || name == "feTile" || name == "feDropShadow"
	s, rect, err := pass.in(ctx, 0, linear, read)
	if err != nil {
		return nil, image.Rectangle{}, err
	}
	switch name {
	case "feGaussianBlur":
		sx, sy := g.deviation(p)
		if sx < 0 || sy < 0 || sx == 0 && sy == 0 {
			// A negative or zero deviation disables the blur: the result
			// is the input (Filter Effects 1, 9.14).
			return s, rect, nil
		}
		return s, rect, effect.Gaussian(ctx, s, float64(sx*k), float64(sy*k), blurEdge(p))
	case "feOffset":
		return s, rect, effect.Offset(ctx, s, float64(g.length(num("dx"), axisX)*k), float64(g.length(num("dy"), axisY)*k))
	case "feColorMatrix":
		return s, rect, effect.ColorMatrix(ctx, s, colourMatrix(p))
	case "feComponentTransfer":
		var luts [4]effect.LUT
		for i, name := range []string{"feFuncR", "feFuncG", "feFuncB", "feFuncA"} {
			luts[i] = transferOf(p, name).Table()
		}
		return s, rect, effect.Transfer(ctx, s, &luts[0], &luts[1], &luts[2], &luts[3])
	case "feMorphology":
		v, ok := parseNumberList(attrOf(p, "radius"), 2)
		if !ok || len(v) == 0 {
			return s, rect, nil
		}
		rx, ry := v[0], v[0]
		if len(v) == 2 {
			ry = v[1]
		}
		if !(rx > 0) || !(ry > 0) {
			// A radius that is not positive disables the primitive
			// (Filter Effects 1, 9.17).
			return s, rect, nil
		}
		x, y := pixels(float64(g.length(rx, axisX)*k)), pixels(float64(g.length(ry, axisY)*k))
		if attrOf(p, "operator") == "dilate" {
			return s, rect, effect.Dilate(ctx, s, x, y)
		}
		return s, rect, effect.Erode(ctx, s, x, y)
	case "feTile":
		out, err := pass.fresh(ctx)
		if err != nil {
			return nil, image.Rectangle{}, err
		}
		return out, image.Rectangle{}, effect.Tile(ctx, out, s, rect.Min.X, rect.Min.Y, rect.Max.X, rect.Max.Y)
	case "feComposite", "feBlend":
		dst, rect2, err := pass.in(ctx, 1, linear, false)
		if err != nil {
			return nil, image.Rectangle{}, err
		}
		union := rect.Union(rect2)
		if name == "feBlend" {
			mode, ok := blendModes[strings.ToLower(attrOf(p, "mode"))]
			if !ok {
				mode = typeset.BlendNormal
			}
			return dst, union, effect.Blend(ctx, dst, s, effect.BlendMode(mode))
		}
		switch op := attrOf(p, "operator"); op {
		case "arithmetic":
			return dst, union, effect.Arithmetic(ctx, dst, s, num("k1"), num("k2"), num("k3"), num("k4"))
		case "in", "out", "atop", "xor", "lighter":
			ops := map[string]effect.Operator{"in": effect.In, "out": effect.Out, "atop": effect.Atop, "xor": effect.Xor, "lighter": effect.Lighter}
			return dst, union, effect.Composite(ctx, dst, s, ops[op])
		}
		return dst, union, effect.Composite(ctx, dst, s, effect.Over)
	case "feDropShadow":
		return g.dropShadow(ctx, p, ps, linear, s, rect, pass)
	}
	return s, rect, nil
}

// isMergeNode reports whether c is an input of an feMerge.
func isMergeNode(c *html.Node) bool {
	return c.Type == html.ElementNode && strings.EqualFold(c.Data, "feMergeNode")
}

// dropShadow applies feDropShadow (Filter Effects 1, 9.10): the input's
// alpha blurred by stdDeviation, moved by dx and dy, flooded with
// flood-color and flood-opacity, under the input.
func (g *filterGraph) dropShadow(ctx context.Context, p *html.Node, ps *style, linear bool, s *effect.Surface, rect image.Rectangle, pass *filterPass) (*effect.Surface, image.Rectangle, error) {
	k := pass.k
	cov, err := effect.AlphaOf(ctx, s)
	if err != nil {
		return nil, image.Rectangle{}, err
	}
	defer cov.Release()
	sx, sy := g.deviation(p)
	if sx > 0 || sy > 0 {
		if err := effect.Gaussian(ctx, cov, float64(sx*k), float64(sy*k), effect.EdgeNone); err != nil {
			return nil, image.Rectangle{}, err
		}
	}
	dx, dy := 2.0, 2.0
	if v, ok := parseNumber(attrOf(p, "dx")); ok {
		dx = v
	}
	if v, ok := parseNumber(attrOf(p, "dy")); ok {
		dy = v
	}
	if err := effect.Offset(ctx, cov, float64(g.length(dx, axisX)*k), float64(g.length(dy, axisY)*k)); err != nil {
		return nil, image.Rectangle{}, err
	}
	c, _ := g.r.colorOf(ps.floodColor, ps)
	ec := effect.ColorOf(typeset.Color{R: c.R, G: c.G, B: c.B, A: float64(c.A * ps.floodAlpha)})
	if linear {
		ec.R, ec.G, ec.B = toLinear[ec.R], toLinear[ec.G], toLinear[ec.B]
	}
	shadow, err := effect.Tint(ctx, cov, ec)
	if err != nil {
		return nil, image.Rectangle{}, err
	}
	pass.own = append(pass.own, shadow)
	return shadow, rect, effect.Composite(ctx, shadow, s, effect.Over)
}

// colourMatrix returns the matrix of the feColorMatrix p (Filter Effects
// 1, 9.6): its type, matrix by default, and its values; a matrix that
// does not hold 20 numbers is the identity.
func colourMatrix(p *html.Node) effect.Matrix {
	vals, ok := parseNumberList(attrOf(p, "values"), colourMatrixValues)
	_, set := attrOK(p, "values")
	switch attrOf(p, "type") {
	case "saturate":
		if !set {
			return effect.SaturateMatrix(1)
		}
		if !ok || len(vals) != 1 {
			return effect.IdentityMatrix
		}
		return effect.SaturateMatrix(vals[0])
	case "hueRotate":
		if !set || !ok || len(vals) != 1 {
			return effect.HueRotateMatrix(0)
		}
		return effect.HueRotateMatrix(vals[0])
	case "luminanceToAlpha":
		return effect.LuminanceToAlphaMatrix()
	}
	if !ok || len(vals) != colourMatrixValues {
		return effect.IdentityMatrix
	}
	var m effect.Matrix
	copy(m[:], vals)
	return m
}

// transferOf returns the transfer function of the child name of the
// feComponentTransfer p (Filter Effects 1, 9.7), the identity when it
// has none.
func transferOf(p *html.Node, name string) effect.TransferFunc {
	var fn *html.Node
	for c := p.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, name) {
			// The last child of a kind wins.
			fn = c
		}
	}
	if fn == nil {
		return effect.TransferFunc{}
	}
	num := func(key string, def float64) float64 {
		if v, ok := parseNumber(attrOf(fn, key)); ok {
			return v
		}
		return def
	}
	vals, ok := parseNumberList(attrOf(fn, "tableValues"), math.MaxInt)
	if !ok {
		vals = nil
	}
	switch attrOf(fn, "type") {
	case "table":
		return effect.TransferFunc{Kind: effect.TransferTable, Values: vals}
	case "discrete":
		return effect.TransferFunc{Kind: effect.TransferDiscrete, Values: vals}
	case "linear":
		return effect.TransferFunc{Kind: effect.TransferLinear, Slope: num("slope", 1), Intercept: num("intercept", 0)}
	case "gamma":
		return effect.TransferFunc{Kind: effect.TransferGamma, Amplitude: num("amplitude", 1), Exponent: num("exponent", 1), Offset: num("offset", 0)}
	}
	return effect.TransferFunc{}
}

// pixels returns v rounded to a whole number of pixels, within
// [0, effect.MaxKernelRadius].
func pixels(v float64) int {
	return int(min(max(math.Round(v), 0), effect.MaxKernelRadius)) // fits int: within [0, MaxKernelRadius]
}

// clearOutside makes the pixels of s outside r transparent.
func clearOutside(s *effect.Surface, r image.Rectangle) {
	for y := range s.H {
		row := s.Pix[y*s.W*4 : (y+1)*s.W*4]
		if y < r.Min.Y || y >= r.Max.Y {
			clear(row)
			continue
		}
		clear(row[:max(r.Min.X, 0)*4])
		clear(row[min(r.Max.X, s.W)*4:])
	}
}

// convertSpace converts the colours of s from linearRGB to sRGB or back,
// as from and to say (Filter Effects 1, 17): eight bits a channel lose
// the darkest steps of sRGB, so a round trip moves a colour by up to 6
// levels, most of them under 2.
func convertSpace(ctx context.Context, s *effect.Surface, from, to bool) error {
	switch {
	case from == to:
		return nil
	case to:
		return effect.Transfer(ctx, s, &toLinear, &toLinear, &toLinear, &effect.IdentityLUT)
	}
	return effect.Transfer(ctx, s, &toSRGB, &toSRGB, &toSRGB, &effect.IdentityLUT)
}

// filtered returns the content of the element n, styled st, whose
// bounding box is box, drawn through the filter element of id as an
// image in n's user space, an artifact, and the text of the element as
// invisible text: the source graphic drawn by effect.Paint over the filter
// region at the resolution of package effect, the graph run on it, even over
// no content. It returns the content itself for an id that names no filter
// element and, with a warning, for a filter past what [effect.Page] allows, and
// no image for a filter region without area.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws an element whose filter names no
//     element, or one that is no filter, as if it had none (Filter Effects
//     1, 6), and nothing of one whose filter has no area or no primitive.
//   - resvg filters/filter/on-an-empty-group-1: resvg floods the region of a
//     filter on an empty group.
func (r *renderer) filtered(id string, box bbox, content []typeset.Fragment) []typeset.Fragment {
	g, found := r.filterGraph(id, box)
	if !found {
		return content
	}
	if g.empty() {
		return hiddenText(content)
	}
	r.filterPixels.Bind(r.ctx)
	img, reduced, err := g.draw(r.ctx, content, &r.filterPixels)
	if err != nil {
		r.d.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("a filter is not drawn: %v; the content is drawn unfiltered", err))
		return content
	}
	if reduced {
		r.d.warn(warn.LimitReached, warn.Approximated, cssfilter.Lowered("a filtered element"))
	}
	if img == nil {
		return hiddenText(content)
	}
	return append([]typeset.Fragment{img}, hiddenText(content)...)
}

// hiddenText returns the text of content, painting nothing: what a filtered
// element shows is an image, and its text still extracts.
func hiddenText(content []typeset.Fragment) []typeset.Fragment {
	return cssfilter.Hidden(content, func(f typeset.Fragment) bool {
		_, ok := f.(*typeset.Text)
		return ok
	})
}

// draw draws content through g over its region at the resolution package
// effect plans for its smallest blur, a user unit taken as a CSS pixel. reduced
// reports an image drawn at a lower one ([cssfilter.Take]).
func (g *filterGraph) draw(ctx context.Context, content []typeset.Fragment, pixels *effect.Page) (img *typeset.Image, reduced bool, err error) {
	res, ok := effect.Plan(float64(g.sigma()*ptPerPx), float64(g.w*ptPerPx), float64(g.h*ptPerPx))
	if !ok {
		return nil, false, nil
	}
	reduced = res.Reduced
	if n := math.Floor(float64(res.Scale * ptPerPx)); n >= 1 && !reduced {
		// A whole number of pixels a user unit keeps the edges of shapes
		// on whole units between pixels, and a tile of whole units a
		// whole number of pixels, so its copies do not drift.
		res = cssfilter.Grid(res, float64(g.w*ptPerPx), float64(g.h*ptPerPx))
	}
	work := g.work()
	res, lowered, ok := cssfilter.Take(pixels, res, float64(g.w*ptPerPx), float64(g.h*ptPerPx), 1, g.pixelated(), func(k float64) int64 { return work.passes(k * ptPerPx) })
	if reduced = reduced || lowered; !ok {
		return nil, reduced, cssfilter.ErrPixels
	}
	k := float64(res.Scale * ptPerPx)
	grid := effect.Grid{X: g.x, Y: g.y, Scale: k}
	ss, err := effect.Paint(ctx, []effect.Content{{Fragments: content, Transform: identity, Grid: grid, W: res.W, H: res.H}})
	if err != nil {
		return nil, reduced, err
	}
	src := ss[0]
	defer src.Release()
	out, err := g.run(ctx, src, k, g.x, g.y)
	if err != nil {
		return nil, reduced, err
	}
	defer out.Release()
	img, err = effect.Encode(ctx, out)
	return img, reduced, err
}
