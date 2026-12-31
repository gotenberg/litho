package blend

import (
	"context"
	"fmt"
	"image"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// Attributes are a transparency group's /I and /K entries (ISO 32000-1,
// Table 147), and the blending colour space its /CS names.
type Attributes struct {
	// Isolated composites the group's elements over a transparent initial
	// backdrop rather than over the group's backdrop (11.4.5).
	Isolated bool
	// Knockout composites each element with the group's initial backdrop
	// rather than with the elements painted before it (11.4.6).
	Knockout bool
	// Space is the blending colour space (11.3.4), nil for sRGB. A
	// non-isolated group whose backdrop is its parent's stack composites
	// with that stack (11.4.5), so it blends in the parent's space and
	// Space is ignored.
	Space *Space
}

// Backdrop is what a non-isolated group starts from: the stack of its parent
// group, or a constant colour. The zero value is a transparent backdrop.
type Backdrop struct {
	parent *Group
	color  Components
	alpha  float32
}

// Opaque returns a fully opaque backdrop of colour c, components of the
// group's blending colour space, the one a luminosity soft mask composites
// its group with (11.5.3).
func Opaque(c Components) Backdrop { return Backdrop{color: c, alpha: 1} }

// Backdrop returns the backdrop a non-isolated child of g starts from: g's
// stack as painted so far, or g's own initial backdrop when g is a knockout
// group. Per ISO 32000-1, 11.4.6, NOTE 6, a non-isolated group nested in a
// knockout group shares the knockout group's initial backdrop.
func (g *Group) Backdrop() Backdrop { return Backdrop{parent: g} }

// maxStride is the most values one pixel of a group's colour plane holds:
// the colour channels of the widest space, then the alpha.
const maxStride = surface.MaxPlaneChannels + 1

// Group is the stack of one transparency group: for every pixel of its
// bounds, the accumulated colour and alpha including the initial backdrop
// (Ci and αi), the group shape fgi and the group alpha αgi, which exclude it,
// and the initial backdrop itself (C0 and α0), the variables of ISO 32000-1,
// 11.4.8. Colours are held in the group's blending colour space, additive
// ([Space.store]).
//
// A Group is not safe for concurrent writes.
type Group struct {
	bounds image.Rectangle
	attrs  Attributes
	space  *Space
	// n is the number of colour channels, stride the values of a pixel.
	n, stride int
	// color holds αi·Ci and αi.
	color *surface.Plane
	// rgb views color as a canvas when the group blends in sRGB, else nil.
	rgb *surface.Canvas
	// shape holds fgi.
	shape *surface.Mask
	// alpha holds αgi. It is nil for an isolated group, whose α0 is 0, so
	// αi = Union(0, αgi) = αgi and color's alpha already holds it.
	alpha *surface.Mask
	// initial holds α0·C0 and α0, laid out as color. It is nil for an
	// isolated group, whose initial backdrop is transparent.
	initial []float32
	// direct marks a group [Group.Direct] handed its colour plane to, whose
	// shape plane misses what was painted there.
	direct bool
	// touched holds the pixels painted so far ([Group.Touch]).
	touched image.Rectangle
	// spots holds the ink of each spot colorant plane premultiplied by the
	// alpha, [MaxSpots] of them a pixel, nil until [Group.EnableSpots].
	spots *surface.Plane
}

// NewPage returns the page group of a width × height page: isolated and
// non-knockout over a transparent backdrop (ISO 32000-1, 11.4.7), blending in
// sRGB. Its [Group.Canvas] is then composited over the medium's colour. A
// size that is not positive, or of more than maxPixels pixels, is refused with
// [surface.ErrTooLarge].
//
// A page group keeps no shape plane: it is composited with the medium, not
// into another group. [Group.Into] would take its shape as its alpha.
func NewPage(width, height int, maxPixels int64) (*Group, error) {
	return NewPageIn(width, height, nil, maxPixels)
}

// NewPageIn returns the page group of [NewPage] blending in space, nil for
// sRGB: the space the page's /Group /CS names (11.4.7).
func NewPageIn(width, height int, space *Space, maxPixels int64) (*Group, error) {
	return NewPageOn(nil, width, height, space, maxPixels)
}

// NewPageOn returns the page group of [NewPageIn], its colour plane taken
// from pool ([surface.Pool]); a nil pool allocates it.
func NewPageOn(pool *surface.Pool, width, height int, space *Space, maxPixels int64) (*Group, error) {
	g := &Group{bounds: image.Rect(0, 0, width, height), attrs: Attributes{Isolated: true, Space: space}}
	if err := g.allocColor(pool, space, maxPixels); err != nil {
		return nil, fmt.Errorf("allocating page group colour: %w", err)
	}
	return g, nil
}

// allocColor sets g's space and allocates its colour plane, on pool when it
// is not nil.
func (g *Group) allocColor(pool *surface.Pool, space *Space, maxPixels int64) error {
	g.space, g.n = space, space.channels()
	g.stride = g.n + 1
	color, err := pool.NewPlane(g.bounds.Dx(), g.bounds.Dy(), g.n, maxPixels)
	if err != nil {
		return err
	}
	g.color, g.rgb = color, color.Canvas()
	return nil
}

// NewGroup returns an empty group covering bounds, in device pixels, with
// attributes attrs. A non-isolated group copies its initial backdrop from
// backdrop now, so painting the parent afterwards does not reach it; an
// isolated group ignores backdrop. Each of the group's planes is refused
// beyond maxPixels.
func NewGroup(bounds image.Rectangle, backdrop Backdrop, attrs Attributes, maxPixels int64) (*Group, error) {
	return NewGroupOn(nil, bounds, backdrop, attrs, maxPixels)
}

// NewGroupOn returns the group of [NewGroup], its planes taken from pool
// ([surface.Pool]); a nil pool allocates them. [Group.Release] hands them back.
func NewGroupOn(pool *surface.Pool, bounds image.Rectangle, backdrop Backdrop, attrs Attributes, maxPixels int64) (*Group, error) {
	w, h := bounds.Dx(), bounds.Dy()
	space := attrs.Space
	if !attrs.Isolated && backdrop.parent != nil {
		space = backdrop.parent.space
	}
	g := &Group{bounds: bounds, attrs: attrs}
	if err := g.allocColor(pool, space, maxPixels); err != nil {
		return nil, fmt.Errorf("allocating group colour: %w", err)
	}
	shape, err := pool.NewMask(w, h, maxPixels)
	if err != nil {
		return nil, fmt.Errorf("allocating group shape: %w", err)
	}
	g.shape = shape
	if attrs.Isolated {
		return g, nil
	}

	if g.alpha, err = pool.NewMask(w, h, maxPixels); err != nil {
		return nil, fmt.Errorf("allocating group alpha: %w", err)
	}
	g.initial = pool.NewValues(len(g.color.Pix))
	g.copyBackdrop(backdrop)
	// Per 11.4.4, the stack starts at C0 and α0: the first element is
	// composited over the backdrop itself.
	copy(g.color.Pix, g.initial)
	return g, nil
}

// Release hands the planes of a group of [NewGroupOn] to pool, once it is
// composited or its mask derived. Nothing may read or paint the group
// afterwards, nor a canvas or a plane it returned.
func (g *Group) Release(pool *surface.Pool) {
	pool.Release(g.color.Pix, g.initial)
	for _, m := range []*surface.Mask{g.shape, g.alpha} {
		if m != nil {
			pool.Release(m.A)
		}
	}
	g.color, g.rgb, g.shape, g.alpha, g.initial, g.spots = nil, nil, nil, nil, nil, nil
}

// copyBackdrop fills g.initial from backdrop over g's bounds.
func (g *Group) copyBackdrop(backdrop Backdrop) {
	p := backdrop.parent
	if p == nil {
		c, a := g.space.store(backdrop.color), backdrop.alpha
		for i := 0; i < len(g.initial); i += g.stride {
			for k := range g.n {
				g.initial[i+k] = c[k] * a
			}
			g.initial[i+g.n] = a
		}
		return
	}
	src := p.color.Pix
	if p.attrs.Knockout {
		src = p.initial
	}
	if src == nil {
		return
	}
	area := g.bounds.Intersect(p.bounds)
	w := g.bounds.Dx()
	pw := p.bounds.Dx()
	s := g.stride
	for y := area.Min.Y; y < area.Max.Y; y++ {
		dst := s * ((y-g.bounds.Min.Y)*w + area.Min.X - g.bounds.Min.X)
		from := s * ((y-p.bounds.Min.Y)*pw + area.Min.X - p.bounds.Min.X)
		copy(g.initial[dst:dst+s*area.Dx()], src[from:from+s*area.Dx()]) // fits int: s <= 5, area.Dx() <= group width; group planes <= MaxRenderPixels
	}
}

// Bounds returns the device pixels the group covers.
func (g *Group) Bounds() image.Rectangle { return g.bounds }

// Knockout reports whether g is a knockout group ([Attributes.Knockout]).
func (g *Group) Knockout() bool { return g.attrs.Knockout }

// Space returns the group's blending colour space, nil for sRGB.
func (g *Group) Space() *Space { return g.space }

// Canvas returns the group's accumulated colour αi·Ci and alpha αi, the
// group's origin at [Group.Bounds].Min, when the group blends in sRGB, and
// nil otherwise: [Group.RGB] converts any group. For the page group it is the
// page before the medium's colour shows through (11.4.7). Painting changes
// it.
func (g *Group) Canvas() *surface.Canvas { return g.rgb }

// Plane returns the group's accumulated colour and alpha in its blending
// colour space, held additive: a CMYK colour as its complement
// ([Group.Components] reads a pixel back as components). Painting changes
// it.
func (g *Group) Plane() *surface.Plane { return g.color }

// Components returns the colour and alpha of pixel (x, y) of the group's
// plane, its origin at [Group.Bounds].Min: the colour as components of the
// blending colour space, unpremultiplied. Both are zero where the alpha is
// and outside the group.
func (g *Group) Components(x, y int) (Components, float32) {
	if x < 0 || y < 0 || x >= g.bounds.Dx() || y >= g.bounds.Dy() {
		return Components{}, 0
	}
	p := g.color.Pix[g.stride*(y*g.bounds.Dx()+x):] // fits int: pixel inside the group: < 5*w*h, w*h <= MaxRenderPixels (MaxInt/16)
	a := p[g.n]
	if a <= 0 {
		return Components{}, 0
	}
	return g.space.load(unpremultiply(p, g.n, a)), a
}

// unpremultiply returns the n colour channels of the premultiplied pixel p,
// whose alpha a is positive, divided by it and clamped to [0, 1].
func unpremultiply(p []float32, n int, a float32) (c Components) {
	for k := range n {
		c[k] = clamp01(p[k] / a)
	}
	return c
}

// ComponentsRow sets out[i] to the colour [Group.Components] returns for
// pixel (x0+i, y), for x0 ≤ x0+i < x0+len(out): a caller reading a row
// pays one call for it rather than one a pixel.
func (g *Group) ComponentsRow(x0, y int, out []Components) {
	w := g.bounds.Dx()
	cmyk := g.space.Kind() == CMYK
	for i := range out {
		x := x0 + i
		if x < 0 || y < 0 || x >= w || y >= g.bounds.Dy() {
			out[i] = Components{}
			continue
		}
		p := g.color.Pix[g.stride*(y*w+x):] // fits int: pixel inside the group: < 5*w*h, w*h <= MaxRenderPixels (MaxInt/16)
		a := p[g.n]
		if a <= 0 {
			out[i] = Components{}
			continue
		}
		c := unpremultiply(p, g.n, a)
		if cmyk {
			// [Space.load], inlined.
			c = Components{1 - c[0], 1 - c[1], 1 - c[2], 1 - c[3]}
		}
		out[i] = c
	}
}

// RGB returns the group's accumulated colour and alpha as an sRGB canvas:
// [Group.Canvas] itself when the group blends in sRGB, otherwise each pixel
// converted through the space's [Converter] into a new canvas, refused
// beyond maxPixels.
func (g *Group) RGB(ctx context.Context, maxPixels int64) (*surface.Canvas, error) {
	if g.rgb != nil {
		return g.rgb, nil
	}
	out, err := surface.NewCanvas(g.bounds.Dx(), g.bounds.Dy(), maxPixels)
	if err != nil {
		return nil, fmt.Errorf("allocating the group's sRGB canvas: %w", err)
	}
	if err := g.convertRGB(ctx, out.Pix); err != nil {
		return nil, err
	}
	return out, nil
}

// TakeRGB is [Group.RGB] for a group its caller is done painting: a CMYK one,
// whose pixels take more room than the canvas's, is converted where it lies, and
// from then on is the sRGB group of that canvas. Nothing may read the group after
// an error.
func (g *Group) TakeRGB(ctx context.Context, maxPixels int64) (*surface.Canvas, error) {
	if g.space.Kind() != CMYK {
		return g.RGB(ctx, maxPixels)
	}
	w, h := g.bounds.Dx(), g.bounds.Dy()
	pix := g.color.Pix[:4*w*h] // fits int: w*h <= MaxRenderPixels (<= MaxInt/16)
	if err := g.convertRGB(ctx, pix); err != nil {
		return nil, err
	}
	g.space, g.n, g.stride = nil, 3, 4
	g.color = &surface.Plane{Width: w, Height: h, Channels: g.n, Pix: pix}
	g.rgb = g.color.Canvas()
	return g.rgb, nil
}

// convertRGB writes the group's pixels to out as those of an sRGB canvas. out may
// be the start of the group's own plane where a pixel of it takes 4 values or
// more: each is then read before its place is written.
func (g *Group) convertRGB(ctx context.Context, out []float32) error {
	w, h := g.bounds.Dx(), g.bounds.Dy()
	var (
		last    Components
		lastRGB [3]float32
		seen    bool
	)
	for y := range h {
		if y%rowsPerContextCheck == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("converting a group to sRGB: %w", err)
			}
		}
		for x := range w {
			i := y*w + x
			p := g.color.Pix[g.stride*i:] // fits int: i < w*h <= MaxRenderPixels (<= MaxInt/16), stride <= 5
			o := out[4*i : 4*i+4]
			a := p[g.n]
			if a <= 0 {
				o[0], o[1], o[2], o[3] = 0, 0, 0, 0
				continue
			}
			// A page repeats its colours pixel after pixel, so the last
			// conversion is kept.
			c := unpremultiply(p, g.n, a)
			if !seen || c != last {
				lastRGB, last, seen = g.space.toRGB(c), c, true
			}
			rgb := lastRGB
			o[0], o[1], o[2], o[3] = rgb[0]*a, rgb[1]*a, rgb[2]*a, a
		}
	}
	return nil
}

// RGBReader reads pixels of a group's sRGB canvas, as [Group.RGB] makes it,
// without making it: a caller that needs a few pixels of a page group in
// another space converts those alone. It keeps the last conversion, as RGB
// does, so it is not safe for concurrent use.
type RGBReader struct {
	g       *Group
	last    Components
	lastRGB [3]float32
	seen    bool
}

// RGBReader returns a reader of the group's sRGB canvas.
func (g *Group) RGBReader() *RGBReader {
	return &RGBReader{g: g}
}

// At returns pixel (x, y) of the canvas [Group.RGB] makes, its origin at
// [Group.Bounds].Min, bit for bit: the colour premultiplied, and zero
// outside the group.
func (r *RGBReader) At(x, y int) (red, green, blue, alpha float32) {
	g := r.g
	if g.rgb != nil {
		return g.rgb.At(x, y)
	}
	if x < 0 || y < 0 || x >= g.bounds.Dx() || y >= g.bounds.Dy() {
		return 0, 0, 0, 0
	}
	p := g.color.Pix[g.stride*(y*g.bounds.Dx()+x):] // fits int: pixel inside the group: < 5*w*h, w*h <= MaxRenderPixels (MaxInt/16)
	a := p[g.n]
	if a <= 0 {
		return 0, 0, 0, 0
	}
	c := unpremultiply(p, g.n, a)
	if !r.seen || c != r.last {
		r.lastRGB, r.last, r.seen = g.space.toRGB(c), c, true
	}
	rgb := r.lastRGB
	return rgb[0] * a, rgb[1] * a, rgb[2] * a, a
}

// Alpha returns the alpha of pixel (x, y), as [RGBReader.At] does, without
// converting its colour.
func (r *RGBReader) Alpha(x, y int) float32 {
	g := r.g
	if g.rgb != nil {
		_, _, _, a := g.rgb.At(x, y)
		return a
	}
	if x < 0 || y < 0 || x >= g.bounds.Dx() || y >= g.bounds.Dy() {
		return 0
	}
	a := g.color.Pix[g.stride*(y*g.bounds.Dx()+x)+g.n] // fits int: pixel inside the group: < 5*w*h, w*h <= MaxRenderPixels (MaxInt/16)
	if a <= 0 {
		return 0
	}
	return a
}

// Paint composites one element's contribution at device pixel (x, y): colour
// cs, components of the group's blending colour space, unpremultiplied, with
// source shape fs and source alpha as (ISO 32000-1, 11.4.8, where fs is the
// product of the object, mask and constant shapes and as the product of the
// object alpha and the mask and constant alphas). [Params.Source] computes
// both. Anti-aliased coverage is object shape (11.3.7.2, NOTE 1).
//
// In a knockout group, an element covers each pixel at most once: a second
// call for the same element replaces the first rather than adding to it, as
// a second element would. Pixels outside the group are ignored.
func (g *Group) Paint(x, y int, mode Mode, cs Components, fs, as float32) {
	g.Touch(image.Rect(x, y, x+1, y+1))
	if x < g.bounds.Min.X || y < g.bounds.Min.Y || x >= g.bounds.Max.X || y >= g.bounds.Max.Y {
		return
	}
	g.paintAt(g.index(x, y), mode, g.space.store(cs), fs, as, 0, Components{})
}

// index returns the local index of device pixel (x, y), inside the group.
func (g *Group) index(x, y int) int {
	return (y-g.bounds.Min.Y)*g.bounds.Dx() + x - g.bounds.Min.X // fits int: pixel inside the group: < w*h <= MaxRenderPixels (<= MaxInt/16)
}

// paintAt is [Group.Paint] at local index i, a pixel inside the group, for a
// colour already stored as the group holds it, leaving the components keep has
// bits for as the backdrop holds them ([Params.Keep]), and painting spot the
// ink of each spot colorant plane ([Params.Spots]) when the group keeps them.
func (g *Group) paintAt(i int, mode Mode, cs Components, fs, as float32, keep uint8, spot Components) {
	fs = clamp01(fs)
	if fs <= 0 {
		// A zero source shape leaves every variable of 11.4.8 unchanged.
		return
	}
	// An alpha cannot exceed its shape: alpha is shape times opacity.
	as = min(clamp01(as), fs)
	if g.rgb != nil {
		g.paintRGB(i, mode, [3]float32{cs[0], cs[1], cs[2]}, fs, as)
		return
	}
	n, s := g.n, g.stride
	p := g.color.Pix[s*i : s*i+s : s*i+s] // fits int: i < w*h <= MaxRenderPixels (<= MaxInt/16), stride <= 5

	// Per 11.4.8, b is 0 in a knockout group and i-1 otherwise: the element
	// composites with the initial backdrop or with the stack so far.
	var b [maxStride]float32
	switch {
	case !g.attrs.Knockout:
		copy(b[:], p)
	case g.initial != nil:
		copy(b[:], g.initial[s*i:s*i+s]) // fits int: i < w*h <= MaxRenderPixels (<= MaxInt/16), stride <= 5
	}
	ab := b[n]

	agPrev := p[n]
	if g.alpha != nil {
		agPrev = g.alpha.A[i]
	}
	// αg0 is 0, so a knockout group's backdrop term αgb vanishes.
	var agb float32
	if !g.attrs.Knockout {
		agb = agPrev
	}
	ag := float32((1-fs)*agPrev) + float32((fs-as)*agb) + as
	var a0 float32
	if g.initial != nil {
		a0 = g.initial[s*i+n]
	}

	blended := cs
	if mode != Normal && ab > 0 {
		var cb Components
		for k := range n {
			cb[k] = b[k] / ab
		}
		blended = mode.blendIn(g.space.Kind(), cb, cs)
	}
	if keep != 0 && ab > 0 && g.space.Kind() == CMYK {
		// ISO 32000-1, 11.7.4.3: an overprinted component blends as
		// B(cb, cs) = cb, which leaves it as the backdrop holds it where the
		// element is opaque. Over no backdrop it takes the source's, no ink.
		for k := range n {
			if keep&(1<<k) != 0 {
				blended[k] = b[k] / ab
			}
		}
	}
	// Ct = (fs - as)·αb·Cb + as·((1 - αb)·Cs + αb·B(Cb, Cs)), and
	// αi·Ci = (1 - fs)·αi-1·Ci-1 + Ct, both premultiplied.
	for k := range n {
		ct := float32((fs-as)*b[k]) + float32(as*(float32((1-ab)*cs[k])+float32(ab*blended[k])))
		p[k] = float32((1-fs)*p[k]) + ct
	}
	if g.spots != nil {
		g.paintSpots(i, mode, spot, fs, as, ab, keep)
	}
	p[n] = union(a0, ag)
	if g.shape != nil {
		g.shape.A[i] = union(g.shape.A[i], fs)
	}
	if g.alpha != nil {
		g.alpha.A[i] = ag
	}
}

// paintSpots composites the spot colorant inks spot of an element into the
// spot planes at local index i, by the formulas [Group.paintAt] applies to the
// process colorants, ab the alpha of the backdrop. A spot plane holds ink,
// not its complement, as a group holds CMYK ([Space.store]): 11.4's weighted
// sums give the same result either way, and a plane allocated after painting
// began then holds no ink at once. ISO 32000-1, 11.7.3: a separable blend
// mode blends each spot colorant on its own, as the subtractive rule of
// 11.3.5 blends a CMYK component, and a non-separable one, defined on the
// process colour as a whole, blends spot colorants as Normal. A component
// keep has the bit for overprints (11.7.4.3), as in [Group.paintAt]. Spot
// planes belong to an isolated group alone ([Group.EnableSpots]): a
// knockout group's backdrop holds no spot ink.
func (g *Group) paintSpots(i int, mode Mode, spot Components, fs, as, ab float32, keep uint8) {
	const s = MaxSpots + 1
	q := g.spots.Pix[s*i : s*i+MaxSpots : s*i+MaxSpots]
	for j := range MaxSpots {
		var bs float32
		if !g.attrs.Knockout {
			bs = q[j]
		}
		blended := spot[j]
		switch {
		case ab <= 0:
		case keep&SpotBit(j) != 0:
			blended = bs / ab
		case mode != Normal && mode.Separable():
			blended = 1 - mode.channel(1-bs/ab, 1-spot[j])
		}
		ct := float32((fs-as)*bs) + float32(as*(float32((1-ab)*spot[j])+float32(ab*blended)))
		q[j] = float32((1-fs)*q[j]) + ct
	}
}

// paintRGB is [Group.paintAt] for a group blending in sRGB, its colour plane a
// canvas: the same arithmetic over three fixed channels, which the compiler
// keeps in registers. fs and as arrive clamped.
func (g *Group) paintRGB(i int, mode Mode, cs [3]float32, fs, as float32) {
	p := g.rgb.Pix[4*i : 4*i+4 : 4*i+4]

	var b [4]float32
	switch {
	case !g.attrs.Knockout:
		b = [4]float32(p)
	case g.initial != nil:
		b = [4]float32(g.initial[4*i : 4*i+4])
	}

	agPrev := p[3]
	if g.alpha != nil {
		agPrev = g.alpha.A[i]
	}
	var agb float32
	if !g.attrs.Knockout {
		agb = agPrev
	}
	ag := float32((1-fs)*agPrev) + float32((fs-as)*agb) + as
	var a0 float32
	if g.initial != nil {
		a0 = g.initial[4*i+3]
	}

	blended := cs
	if mode != Normal && b[3] > 0 {
		cb := [3]float32{b[0] / b[3], b[1] / b[3], b[2] / b[3]}
		blended = mode.Blend(cb, cs)
	}
	for k := range 3 {
		ct := float32((fs-as)*b[k]) + float32(as*(float32((1-b[3])*cs[k])+float32(b[3]*blended[k])))
		p[k] = float32((1-fs)*p[k]) + ct
	}
	p[3] = union(a0, ag)
	if g.shape != nil {
		g.shape.A[i] = union(g.shape.A[i], fs)
	}
	if g.alpha != nil {
		g.alpha.A[i] = ag
	}
}

// alphaAt returns the group alpha α at local index i (11.4.8, Result).
func (g *Group) alphaAt(i int) float32 {
	if g.alpha != nil {
		return g.alpha.A[i]
	}
	return g.color.Pix[g.stride*i+g.n] // fits int: i < w*h <= MaxRenderPixels (<= MaxInt/16), stride <= 5
}

// shapeAt returns the group shape f at local index i (11.4.8, Result).
func (g *Group) shapeAt(i int) float32 {
	var f float32
	if g.shape != nil {
		f = g.shape.A[i]
	}
	if g.direct || g.shape == nil {
		// What was painted straight onto the colour plane covered at least
		// its alpha.
		f = max(f, g.alphaAt(i))
	}
	return f
}

// result returns the group compositing function's colour and alpha at local
// index i (11.4.8, Result): the colour C with the backdrop factored out,
// stored as the group holds it, and the alpha α.
func (g *Group) result(i int) (c Components, a float32) {
	n, s := g.n, g.stride
	p := g.color.Pix[s*i : s*i+s] // fits int: i < w*h <= MaxRenderPixels (<= MaxInt/16), stride <= 5
	a = g.alphaAt(i)
	if a <= 0 {
		return c, a
	}
	// αn = Union(α0, αgn) >= αgn > 0.
	an := p[n]
	for j := range n {
		c[j] = p[j] / an
	}
	if g.initial != nil {
		// C = Cn + (Cn - C0)·(α0/αgn - α0): remove the backdrop's
		// contribution so compositing the group with it counts it once.
		if a0 := g.initial[s*i+n]; a0 > 0 { // fits int: i < w*h <= MaxRenderPixels (<= MaxInt/16), stride <= 5
			k := a0/a - a0
			for j := range n {
				c0 := g.initial[s*i+j] / a0
				c[j] = clamp01(c[j] + float32((c[j]-c0)*k))
			}
		}
	}
	return c, a
}

// Touch records that what is painted next may reach the pixels of r, device
// pixels: outside what was touched the group holds its initial backdrop and
// no shape, so [Group.Into] skips those pixels and a soft mask derived from
// the group takes its outside value there. The Paint methods call it, and a
// caller that paints on [Group.Direct]'s canvas does so itself.
func (g *Group) Touch(r image.Rectangle) {
	g.touched = g.touched.Union(r.Intersect(g.bounds))
}

// Touched returns the pixels painted so far, which compositing the group or
// deriving a mask from it reads.
func (g *Group) Touched() image.Rectangle { return g.touched }

// Into composites the finished group into parent as one element (ISO
// 32000-1, 11.4.4): the group's colour, shape and alpha become the
// element's colour, object shape and object alpha, combined with params'
// mask and constant inputs and blended with params' mode. A group whose
// blending colour space is not its parent's has its colour converted to the
// parent's (Table 147, /CS: the group's space is the colour space of the
// group as a whole when it is painted onto its backdrop).
func (g *Group) Into(ctx context.Context, parent *Group, params Params) error {
	// A pixel nothing was painted on has no shape, and leaves the parent as
	// it is.
	area := g.touched.Intersect(parent.bounds)
	parent.Touch(area)
	same := g.space.Same(parent.space)
	keep := params.Keep & AllSpots
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("compositing group: %w", err)
		}
		source := params.row(y)
		from, to := g.index(area.Min.X, y), parent.index(area.Min.X, y)
		for j := range area.Dx() {
			f := g.shapeAt(from + j)
			if f <= 0 {
				continue
			}
			c, a := g.result(from + j)
			if !same {
				c = convert(c, g.space, parent.space, params.Uncompensated)
			}
			fs, as := params.weigh(source.weight(area.Min.X+j), f, a)
			parent.paintAt(to+j, params.Mode, c, fs, as, keep, Components{})
		}
	}
	return nil
}

// Params are the compositing inputs the graphics state contributes to an
// element: its blend mode, constant alpha and soft mask (ISO 32000-1,
// 11.6.4).
type Params struct {
	Mode Mode
	// Opacity is the constant alpha, CA or ca. The zero value is opaque.
	Opacity surface.Opacity
	// SoftMask is the soft mask, nil for /None.
	SoftMask *Mask
	// AlphaIsShape makes the soft mask and the constant alpha shape rather
	// than opacity (the AIS entry, 11.6.4.3).
	AlphaIsShape bool
	// Keep has bit k set for each component k of a CMYK group the element
	// overprints (ISO 32000-1, 8.6.7): the element leaves it as the
	// backdrop holds it, by the compatible overprint blend function of
	// 11.7.4.3. It applies to a CMYK group alone, where the element's
	// components arrive as the group's own ([Group.PaintCoverage]). Bits 4
	// to 7 ([SpotBit]) name the spot colorant planes of a group that keeps
	// them ([Group.EnableSpots]), which any element may leave.
	Keep uint8
	// Spots is the ink the element paints on each spot colorant plane of
	// a group that keeps them, in [0, 1], as Keep leaves them.
	Spots Components
	// Uncompensated takes the element's sRGB colours into the group's
	// blending colour space without black point compensation, as the
	// graphics state's /UseBlackPtComp /OFF asks (ISO 32000-2, Table 57),
	// where the space's converter can ([UncompensatedConverter]).
	Uncompensated bool
}

// Source returns the source shape and source alpha at device pixel (x, y) of
// an element with the given object shape and object alpha (11.3.7.2, 11.4.8):
// fs = fj·fm·fk and αs = αj·(fm·qm)·(fk·qk). For an elementary object, the
// object shape and object alpha are both its coverage.
func (p Params) Source(x, y int, shape, alpha float32) (fs, as float32) {
	m := float32(1)
	if p.SoftMask != nil {
		m = p.SoftMask.At(x, y)
	}
	return p.weigh(m*p.Opacity.Alpha(), shape, alpha)
}

// weigh returns the source shape and alpha of an object under k, the product
// of the mask's value and the constant alpha there ([Params.Source]).
func (p *Params) weigh(k, shape, alpha float32) (fs, as float32) {
	if p.AlphaIsShape {
		return shape * k, alpha * k
	}
	return shape, alpha * k
}

// rowSource is [Params.Source] along one row of device pixels, what does not
// change along the row read once.
type rowSource struct {
	mask *Mask
	// values are the mask's along the row, the first at device x0 ([Mask.row]).
	values  []float32
	x0, y   int
	opacity float32
}

// row returns [Params.Source] along device row y.
func (p *Params) row(y int) rowSource {
	r := rowSource{mask: p.SoftMask, y: y, opacity: p.Opacity.Alpha()}
	if r.mask != nil {
		r.values, r.x0 = r.mask.row(y)
	}
	return r
}

// weight returns the product of the mask's value and the constant alpha at
// device pixel x of the row, for [Params.weigh].
func (r *rowSource) weight(x int) float32 {
	if r.mask == nil {
		return r.opacity
	}
	return r.maskAt(x) * r.opacity
}

// maskAt is [Mask.At] at device pixel x of the row.
func (r *rowSource) maskAt(x int) float32 {
	if j := x - r.x0; uint(j) < uint(len(r.values)) {
		return r.values[j]
	}
	return r.mask.At(x, r.y)
}

func union(b, s float32) float32 { return b + s - float32(b*s) }

func clamp01(v float32) float32 { return min(max(v, 0), 1) }

// level is [clamp01] for a value that indexes a table or that a mask keeps:
// it reads NaN, which clamp01 passes on, as 0. A function of the file can
// give one, and Go converts it to an int the platform chooses, the most
// negative one on amd64.
func level(v float32) float32 {
	if !numeric.Positive(float64(v)) {
		return 0
	}
	return min(v, 1)
}

// Underlay composites the group over the opaque or partly transparent
// colour bg, components of its blending colour space at alpha a: the medium
// the page group is composited with (ISO 32000-1, 11.4.7).
func (g *Group) Underlay(bg Components, a float32) {
	a = clamp01(a)
	c := g.space.store(bg)
	n, s := g.n, g.stride
	// What a pixel the group leaves bare holds: most of a page's, set whole.
	var paper [len(c) + 1]float32
	for k := range n {
		paper[k] = c[k] * a
	}
	paper[n] = a
	rgb := [4]float32(paper[:])
	for i := 0; i < len(g.color.Pix); i += s {
		p := g.color.Pix[i : i+s]
		switch keep := 1 - p[n]; {
		case keep <= 0:
		case keep >= 1 && s == len(rgb):
			*(*[4]float32)(p) = rgb // one store
		case keep >= 1:
			copy(p, paper[:s])
		default:
			for k := range p {
				p[k] += float32(paper[k] * keep)
			}
		}
	}
}
