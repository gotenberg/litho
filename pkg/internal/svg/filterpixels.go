package svg

import (
	"context"
	"math"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// pixelPrims are the filter primitives whose result depends on the pixels they
// work on: a kernel weighs one pixel with the next, a slope runs from one to
// the next, and noise changes at each. A graph that holds one is drawn on the
// pixels of the page, at the resolution Chromium prints at.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.18.1 prints a filtered
//     element at 300 pixels an inch of the page, and its feConvolveMatrix
//     weighs those pixels, not user units, whatever the view box: the edges a
//     kernel finds are as thick under a viewBox that scales by 10 as under
//     none. Noise and slopes scale with the user units, and are as fine as
//     those pixels. kernelUnitLength changes nothing.
var pixelPrims = map[string]bool{
	"feTurbulence": true, "feConvolveMatrix": true, "feDisplacementMap": true,
	"feDiffuseLighting": true, "feSpecularLighting": true, "feImage": true,
}

// sharpest is the deviation, in user units, a graph of a primitive that depends
// on the pixels states for its resolution: package effect draws so small a blur
// at its finest.
const sharpest = 1.0 / 1024

// maxImageChain caps the elements the feImage primitives of a filter reach
// through the filters of what they draw: what nests deeper is not drawn.
// Anti-DoS guard, not spec-mandated: two images a level double the work at each,
// and an image inside an image is rare.
const maxImageChain = 4

// imageVisits is how many elements visited the drawing of an feImage counts as
// ([renderer.visited]): however small, what it draws is written as a page and
// read back. The default memory budget allows 32,000 of them past those the
// source pays for.
//
// # Corpus evidence
//
//   - probe, svg: 7,000 images of a rectangle take 1.3 seconds.
const imageVisits = 32

// The passes over its pixels a primitive counts for besides its first
// ([effect.Page.TakePasses]): one for each octave of noise, for each
// weightsPerPass weights of a kernel, for the slopes of a surface and for the
// drawing of a picture.
//
// # Corpus evidence
//
//   - probe, svg: a blur takes 74 nanoseconds a pixel, an octave of noise 9 to
//     19, a weight of a kernel 2, a surface 8 to 50.
const weightsPerPass = 4

// maxKernelWeights is the most weights a kernel of an feConvolveMatrix applies:
// a larger one leaves its input as it is. Anti-DoS guard, not spec-mandated: each
// weight is read at every pixel.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.18.1 applies a kernel of 16
//     by 16 and one of 128 by 2, and draws the input unchanged for 17 by 17,
//     129 by 2 and 257 by 1.
const maxKernelWeights = 256

// pixelated reports whether id names a filter element that holds a primitive of
// [pixelPrims].
func (r *renderer) pixelated(id string) bool {
	fe := r.d.byID(id)
	if fe == nil || fe.Data != "filter" {
		return false
	}
	for c := fe.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Namespace == "svg" && pixelPrims[primName(c)] {
			return true
		}
	}
	return false
}

// passes returns how many passes over its pixels the graph takes.
func (g *filterGraph) passes() int64 {
	n := int64(0)
	for _, p := range g.prims {
		n++
		switch primName(p) {
		case "feTurbulence":
			n += int64(octavesOf(p))
		case "feConvolveMatrix":
			if w, h := orderOf(p); w*h <= maxKernelWeights {
				n += int64(w * h / weightsPerPass)
			}
		case "feDiffuseLighting", "feSpecularLighting", "feImage":
			n++
		}
	}
	return n
}

// pixelPrimitive applies the primitive p of [pixelPrims] as
// [filterGraph.primitive] applies the others. An attribute out of range makes
// it transparent where Chromium draws nothing, and reads as absent elsewhere.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.18.1 draws nothing for an
//     order of 0, a kernelMatrix that does not hold order values, a target
//     outside the kernel and a lighting primitive of no light source. A
//     negative baseFrequency makes both 0, a divisor of 0 is the sum of the
//     weights, an order that is negative 3, a numOctaves that is no integer 1,
//     a specularExponent under 1 is 1 and one over 128 is 128, a negative
//     diffuseConstant 0, and a negative specularConstant makes an opaque black.
func (g *filterGraph) pixelPrimitive(ctx context.Context, p *html.Node, name string, ps *style, linear bool, pass *filterPass) (*fresult, error) {
	if name == "feImage" {
		s, err := g.image(ctx, p, pass)
		return &fresult{s: s}, err
	}
	out, err := pass.fresh()
	if err != nil {
		return nil, err
	}
	res := &fresult{s: out, linear: linear}
	if name == "feTurbulence" {
		area := g.subregion(p, pass.region, pass.region, pass.px)
		return res, g.noise(p, pass).Draw(ctx, out, area.Min.X, area.Min.Y, area.Max.X, area.Max.Y)
	}
	src, err := pass.input(attrOf(p, "in"))
	if err != nil {
		return nil, err
	}
	res.rect = src.rect
	if name == "feDisplacementMap" {
		// The colours of in are moved as they are: color-interpolation-filters
		// says what those of in2 are read in (Filter Effects 1, 9.11).
		by, rect, err := pass.in(attrOf(p, "in2"), linear, true)
		if err != nil {
			return nil, err
		}
		res.rect, res.linear = src.rect.Union(rect), src.linear
		scale := attrNumber(p, "scale", 0)
		return res, effect.Displace(ctx, out, src.s, by,
			float64(g.length(scale, axisX)*pass.k), float64(g.length(scale, axisY)*pass.k),
			channelOf(p, "xChannelSelector"), channelOf(p, "yChannelSelector"))
	}
	if name == "feConvolveMatrix" {
		if w, h := orderOf(p); w*h > maxKernelWeights {
			if len(attrOf(p, "kernelMatrix")) < 2*w*h-1 {
				// Too short to hold as many weights as order states.
				return res, nil
			}
			copy(out.Pix, src.s.Pix)
			res.linear = src.linear
			return res, nil
		}
		k, ok := kernelOf(p)
		if !ok {
			return res, nil
		}
		in, rect, err := pass.in(attrOf(p, "in"), linear, true)
		if err != nil {
			return nil, err
		}
		return res, effect.Convolve(ctx, out, in, g.subregion(p, rect, pass.region, pass.px), k)
	}
	light, ok := g.light(p, pass)
	if !ok {
		return res, nil
	}
	c, _ := g.r.colorOf(ps.lightingColor, ps) // a color of no alpha is still the light's
	m := effect.Reflection{Height: float64(attrNumber(p, "surfaceScale", 1) * pass.k), Color: effect.ColorOf(c)}
	if linear {
		m.Color.R, m.Color.G, m.Color.B = toLinear[m.Color.R], toLinear[m.Color.G], toLinear[m.Color.B]
	}
	if name == "feDiffuseLighting" {
		m.Constant = max(attrNumber(p, "diffuseConstant", 1), 0)
	} else if m.Constant = attrNumber(p, "specularConstant", 1); m.Constant >= 0 {
		m.Specular, m.Exponent = true, min(max(attrNumber(p, "specularExponent", 1), 1), 128)
	} else {
		m.Constant = 0
	}
	return res, effect.Relight(ctx, out, src.s, g.subregion(p, src.rect, pass.region, pass.px), light, m)
}

// attrNumber returns the number the attribute key of p holds, def when it is
// absent or invalid.
func attrNumber(p *html.Node, key string, def float64) float64 {
	if v, ok := parseNumber(attrOf(p, key)); ok {
		return v
	}
	return def
}

// octavesOf returns the numOctaves of the feTurbulence p, 1 by default, within
// [0, 9]: package effect draws no more.
func octavesOf(p *html.Node) int {
	v := attrNumber(p, "numOctaves", 1)
	if v != math.Trunc(v) {
		return 1
	}
	return numeric.ClampInt(v, 0, 9)
}

// noise returns the noise of the feTurbulence p (Filter Effects 1, 9.21).
func (g *filterGraph) noise(p *html.Node, pass *filterPass) effect.Noise {
	f, ok := parseNumberList(attrOf(p, "baseFrequency"), 2)
	if !ok || len(f) == 0 || slices.Min(f) < 0 {
		f = []float64{0}
	}
	seed := attrNumber(p, "seed", 0)
	n := effect.Noise{
		Fractal: attrOf(p, "type") == "fractalNoise",
		FX:      f[0] / pass.k, FY: f[len(f)-1] / pass.k,
		X: float64(pass.ox*pass.k) + noiseOrigin, Y: float64(pass.oy*pass.k) + noiseOrigin,
		Octaves: octavesOf(p),
		Seed:    int64(min(max(math.Trunc(seed), -math.MaxInt32), math.MaxInt32)), // fits int64: clamped
	}
	if attrOf(p, "stitchTiles") == "stitch" {
		x, y, w, h := g.place(p, g.x, g.y, g.w, g.h)
		n.Stitch.X, n.Stitch.Y = float64(x*pass.k), float64(y*pass.k)
		n.Stitch.W, n.Stitch.H = float64(w*pass.k), float64(h*pass.k)
	}
	return n
}

// noiseOrigin is where a pixel reads the noise, in pixels past its corner.
//
// # Corpus evidence
//
//   - probe, html: the noise of Chromium of gotenberg/gotenberg:9.18.1 lies two
//     pixels, two thirds of a CSS pixel, up and to the left of the point Filter
//     Effects 1, 9.21 reads: eleven patches of either type, stitched and not,
//     differ from it by 2.7 levels on average there, and by 4.6 at half a pixel.
const noiseOrigin = 2

// orderOf returns the columns and the rows of the kernel of the feConvolveMatrix
// p, 3 by default (Filter Effects 1, 9.8), each cut a weight past
// [maxKernelWeights].
func orderOf(p *html.Node) (columns, rows int) {
	v, ok := parseNumberList(attrOf(p, "order"), 2)
	if !ok || len(v) == 0 || slices.Min(v) < 0 {
		return 3, 3
	}
	return numeric.ClampInt(v[0], 0, maxKernelWeights+1), numeric.ClampInt(v[len(v)-1], 0, maxKernelWeights+1)
}

// kernelOf returns the kernel of the feConvolveMatrix p, false for one that draws
// nothing.
func kernelOf(p *html.Node) (effect.Convolution, bool) {
	k := effect.Convolution{Bias: attrNumber(p, "bias", 0), Edge: effect.EdgeDuplicate, KeepAlpha: attrOf(p, "preserveAlpha") == "true"}
	k.Columns, k.Rows = orderOf(p)
	n := k.Columns * k.Rows
	if n < 1 || n > maxKernelWeights {
		return k, false
	}
	var ok bool
	if k.Weights, ok = parseNumberList(attrOf(p, "kernelMatrix"), n); !ok || len(k.Weights) != n {
		return k, false
	}
	if k.Divisor = attrNumber(p, "divisor", 0); k.Divisor == 0 {
		for _, w := range k.Weights {
			k.Divisor += w
		}
		if k.Divisor == 0 {
			k.Divisor = 1
		}
	}
	k.TargetX = numeric.ClampInt(attrNumber(p, "targetX", float64(k.Columns/2)), -1, k.Columns)
	k.TargetY = numeric.ClampInt(attrNumber(p, "targetY", float64(k.Rows/2)), -1, k.Rows)
	switch attrOf(p, "edgeMode") {
	case "wrap":
		k.Edge = effect.EdgeWrap
	case "none":
		k.Edge = effect.EdgeNone
	}
	return k, k.TargetX >= 0 && k.TargetX < k.Columns && k.TargetY >= 0 && k.TargetY < k.Rows
}

// channelOf returns the channel the attribute key of p selects, from 0 for red
// to 3 for alpha, the default (Filter Effects 1, 9.11).
func channelOf(p *html.Node, key string) uint8 {
	switch attrOf(p, key) {
	case "R":
		return 0
	case "G":
		return 1
	case "B":
		return 2
	}
	return 3
}

// light returns the light source of the lighting primitive p, its first child
// that is one, in pixels, false for none (Filter Effects 1, 9.9).
func (g *filterGraph) light(p *html.Node, pass *filterPass) (effect.Light, bool) {
	at := func(n *html.Node, keys [3]string) (x, y, z float64) {
		x, y, z = attrNumber(n, keys[0], 0), attrNumber(n, keys[1], 0), attrNumber(n, keys[2], 0)
		if g.obb {
			w, h := g.box.x1-g.box.x0, g.box.y1-g.box.y0
			x, y = g.box.x0+float64(x*w), g.box.y0+float64(y*h)
			z = float64(z * math.Sqrt((float64(w*w)+float64(h*h))/2))
		}
		return float64((x - pass.ox) * pass.k), float64((y - pass.oy) * pass.k), float64(z * pass.k)
	}
	for n := p.FirstChild; n != nil; n = n.NextSibling {
		if n.Type != html.ElementNode {
			continue
		}
		var l effect.Light
		switch strings.ToLower(n.Data) {
		case "fedistantlight":
			l.Kind = effect.DistantLight
			l.Azimuth, l.Elevation = attrNumber(n, "azimuth", 0), attrNumber(n, "elevation", 0)
		case "fepointlight":
			l.Kind = effect.PointLight
			l.X, l.Y, l.Z = at(n, [3]string{"x", "y", "z"})
		case "fespotlight":
			l.Kind = effect.SpotLight
			l.X, l.Y, l.Z = at(n, [3]string{"x", "y", "z"})
			l.AtX, l.AtY, l.AtZ = at(n, [3]string{"pointsAtX", "pointsAtY", "pointsAtZ"})
			l.Focus = min(max(attrNumber(n, "specularExponent", 1), 1), 128)
			l.Cone = attrNumber(n, "limitingConeAngle", 0)
		default:
			continue
		}
		return l, true
	}
	return effect.Light{}, false
}

// image returns what the feImage p draws (Filter Effects 1, 9.15): a picture,
// loaded as that of an image element is, fitted into the subregion of p by its
// preserveAspectRatio, or an element of the drawing, moved to the corner of
// that subregion. What is not found, or leads back to an element an feImage is
// drawing, draws nothing.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.18.1 draws an element with
//     its own transform, style and opacity, as large as in the drawing, its
//     origin at the corner of the subregion in either primitiveUnits. A symbol,
//     an id that names nothing and the element being filtered draw nothing.
func (g *filterGraph) image(ctx context.Context, p *html.Node, pass *filterPass) (*effect.Surface, error) {
	r := g.r
	var content []typeset.Fragment
	x, y, w, h := g.place(p, g.x, g.y, g.w, g.h)
	if ref := strings.TrimSpace(href(p)); ref != "" && numeric.PositiveFinite(w) && numeric.PositiveFinite(h) && !r.visited(imageVisits) {
		c := &container{}
		s := sink{c: c, pending: identity, alpha: 1, ctm: g.ctm}
		if id, ok := strings.CutPrefix(ref, "#"); ok {
			r.imageElement(id, s.with(typeset.Translate(x, y)))
		} else if pic := r.picture(ref, "an image of a filter"); pic != nil {
			r.placePicture(s, pic, x, y, w, h, parseAspect(attrOf(p, "preserveAspectRatio")))
		}
		content = c.out
	}
	if r.err != nil {
		return nil, r.err
	}
	if len(content) == 0 {
		return pass.fresh()
	}
	// The surface lies in points of the page, k pixels of it a user unit.
	grid := pass.src.Grid
	m := scale(pass.k/grid.Scale, pass.k/grid.Scale)
	m.E, m.F = grid.X-float64(pass.ox*m.A), grid.Y-float64(pass.oy*m.D)
	ss, err := effect.Paint(ctx, []effect.Content{{Fragments: content, Transform: m, Grid: grid, W: pass.src.W, H: pass.src.H}})
	if err != nil {
		return nil, err
	}
	pass.own(ss[0])
	return ss[0], nil
}

// imageElement draws the element of id into s for an feImage.
func (r *renderer) imageElement(id string, s sink) {
	el := r.d.byID(id)
	if el == nil || el.Parent == nil || el.Parent.Namespace != "svg" || r.loops(r.imaging[el] || len(r.imaging) >= maxImageChain) {
		return
	}
	if r.imaging == nil {
		r.imaging = map[*html.Node]bool{}
	}
	r.imaging[el] = true
	defer delete(r.imaging, el)
	r.element(el, r.styleOf(el.Parent), s)
}
