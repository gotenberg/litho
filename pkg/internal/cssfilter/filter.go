// Package cssfilter draws content through a list of CSS filter functions
// (Filter Effects 1, 6 and 13.1) as Chromium prints it: one image of the
// content with every function applied in order. The layout filters the
// boxes of a page with it, and package svg the elements of a drawing.
//
// Lengths are in points, and so are coordinates.
package cssfilter

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// ErrPixels reports filters past the pixels a page or a drawing may take.
var ErrPixels = errors.New("filters past " + effect.Caps())

// maxArgument bounds the argument of a filter function. Overflow guard, not
// spec-mandated: it is the longest length a style holds, in points, and
// changes no picture for a factor.
const maxArgument = 1 << 20

// Scaled returns fs with its lengths k times as long.
func Scaled(fs []css.Filter, k float64) []css.Filter {
	fs = slices.Clone(fs)
	for i := range fs {
		switch f := &fs[i]; f.Kind { //nolint:exhaustive // the color functions take no length
		case css.FilterBlur:
			f.Amount *= k
		case css.FilterDropShadow:
			f.Shadow.X *= k
			f.Shadow.Y *= k
			f.Shadow.Blur *= k
		}
	}
	return fs
}

// Ref is the SVG filter element a filter list names, resolved for
// the element it filters (Filter Effects 1, 7).
type Ref struct {
	// Region is where the filter draws, in the coordinates of the content;
	// one without area draws nothing.
	Region typeset.Rect
	// Sigma is the smallest standard deviation of the filter's blurs, in
	// points, 0 for none: it sets the resolution of the element's image.
	Sigma float64
	// Pixelated reports a filter whose primitives work on the pixels of the
	// page, noise and kernels among them.
	Pixelated bool
	// Passes returns how many passes over an image of k pixels a point the
	// filter's primitives take ([effect.Page.TakePasses]).
	Passes func(k float64) int64
	// Reads returns the area the image has to cover for what the filter draws in
	// area to be right, at pixels of at most pixel points a side: its primitives
	// read past it, each as far as it reaches. nil reads no farther.
	Reads func(area typeset.Rect, pixel float64) typeset.Rect
	// Apply filters s, the element's rendering on a grid in the content's
	// coordinates, and returns the result: a new surface of s's size and
	// grid, which the caller releases.
	Apply func(ctx context.Context, s *effect.Surface) (*effect.Surface, error)
}

// Content is what [Render] draws through a filter list.
type Content struct {
	Filters []css.Filter
	// Refs holds the filter element of each url() of Filters, at its
	// index, nil at the others.
	Refs []*Ref
	// Fragments are the content, Transform the map from their coordinates
	// to those the image is placed in.
	Fragments []typeset.Fragment
	Transform typeset.Matrix
	// At is where content that draws nothing lies.
	At typeset.Point
	// Window, when not nil, is what the page can show of the content: the
	// image covers no more of it than that and what the filter reads for it
	// ([Reach], [Ref.Reads]). One of no width bounds the height alone.
	Window *typeset.Rect
	// Zoom is how much the page enlarges the image: the resolution is
	// chosen for the content as the page shows it.
	Zoom float64
}

// Render draws c as an image, nil when the filter leaves nothing to see.
// pixels counts what the filters of a page may take: past it, Render draws
// the image at a lower resolution, and returns [ErrPixels] where none is left
// (see [Take]). reduced reports an image drawn at a lower resolution, because it
// would pass that or [effect.MaxPixels].
func Render(ctx context.Context, c Content, pixels *effect.Page) (img *typeset.Image, reduced bool, err error) {
	b, ok := typeset.NewMeasurer(ctx).Bounds([]typeset.Fragment{&typeset.Group{Transform: c.Transform, Opacity: 1, Content: c.Fragments}})
	if !ok {
		b = typeset.Rect{X: c.At.X, Y: c.At.Y}
	}
	reach, sigma := Reach(c.Filters)
	// A point more holds the ink a glyph puts past its advance.
	reach++
	x0, y0, x1, y1 := b.X-reach, b.Y-reach, b.X+b.Width+reach, b.Y+b.Height+reach
	for _, ref := range c.Refs {
		if ref == nil {
			continue
		}
		r := ref.Region
		x0, y0, x1, y1 = min(x0, r.X-reach), min(y0, r.Y-reach), max(x1, r.X+r.Width+reach), max(y1, r.Y+r.Height+reach)
		if s := ref.Sigma; s > 0 && (sigma == 0 || s < sigma) {
			sigma = s
		}
	}
	if !pixels.Holds(Passes(c.Filters, c.Refs, 0)) {
		return nil, false, ErrPixels
	}
	if w := c.Window; w != nil {
		shown := typeset.Rect{X: x0, Y: w.Y - reach, Width: x1 - x0, Height: w.Height + float64(2*reach)}
		if w.Width > 0 {
			shown.X, shown.Width = w.X-reach, w.Width+float64(2*reach)
		}
		covers := func(r typeset.Rect) bool { return r.X <= x0 && r.Y <= y0 && r.X+r.Width >= x1 && r.Y+r.Height >= y1 }
		for i := len(c.Refs) - 1; i >= 0 && !covers(shown); i-- {
			if ref := c.Refs[i]; ref != nil && ref.Reads != nil {
				shown = ref.Reads(shown, css.Pt/coarsest(c.Zoom))
			}
		}
		x0, y0, x1, y1 = max(x0, shown.X), max(y0, shown.Y), min(x1, shown.X+shown.Width), min(y1, shown.Y+shown.Height)
	}
	// The region starts and ends on whole CSS pixels, so a last bit of
	// the bounds does not move it (see Grid).
	x0, y0 = float64(math.Floor(x0/css.Pt)*css.Pt), float64(math.Floor(y0/css.Pt)*css.Pt)
	x1, y1 = float64(math.Ceil(x1/css.Pt)*css.Pt), float64(math.Ceil(y1/css.Pt)*css.Pt)
	if !(x1 > x0) || !(y1 > y0) {
		return nil, false, nil
	}
	res, ok := effect.Plan(float64(sigma*c.Zoom), float64((x1-x0)*c.Zoom), float64((y1-y0)*c.Zoom))
	if !ok {
		return nil, false, nil
	}
	res.Scale = float64(res.Scale * c.Zoom)
	reduced = res.Reduced
	res = Grid(res, x1-x0, y1-y0)
	res, lowered, ok := Take(pixels, res, x1-x0, y1-y0, c.Zoom, Pixelated(c.Refs), func(k float64) int64 { return Passes(c.Filters, c.Refs, k) })
	if reduced = reduced || lowered; !ok {
		return nil, reduced, ErrPixels
	}
	s, err := Paint(ctx, effect.Content{Fragments: c.Fragments, Transform: c.Transform, Grid: effect.Grid{X: x0, Y: y0, Scale: res.Scale}, W: res.W, H: res.H})
	if err != nil {
		return nil, reduced, err
	}
	s, err = Apply(ctx, s, c.Filters, c.Refs, effect.EdgeNone)
	if err != nil {
		return nil, reduced, err
	}
	defer s.Release()
	img, err = effect.Encode(ctx, s)
	return img, reduced, err
}

// Paint draws the one content c as [effect.Paint] does, the source a filter
// works on. Content over an area larger than package effect draws is past
// [ErrPixels], as one of too many pixels is: it is left unfiltered, and ends no
// conversion.
func Paint(ctx context.Context, c effect.Content) (*effect.Surface, error) {
	ss, err := effect.Paint(ctx, []effect.Content{c})
	switch {
	case errors.Is(err, effect.ErrTooLarge):
		return nil, ErrPixels
	case err != nil:
		return nil, err
	}
	return ss[0], nil
}

// Take accounts in pixels the image of w by h points at res, a grid [Grid]
// returned, that takes passes(k) passes over its pixels at k pixels a point, and
// returns its grid. Where the page or the document has not as many left, it
// lowers the scale by whole pixels a CSS pixel until it has, down to the lowest
// that text is read at, [effect.MinScale] on a page that shows the image zoom
// times as large: a filtered element drawn coarser still shows what it
// says, and its shadow. At that scale a filter takes from the reserve of
// [effect.Page.TakeCoarse] too, unless it is pixelated, whose cost is the
// largest and whose loss leaves the content sharp. lowered reports a grid at a
// lower scale, and ok false that none fits.
func Take(pixels *effect.Page, res effect.Resolution, w, h, zoom float64, pixelated bool, passes func(k float64) int64) (grid effect.Resolution, lowered, ok bool) {
	if pixels.TakePasses(res, passes(res.Scale)) {
		return res, false, true
	}
	n := math.Floor(float64(res.Scale * css.Pt))
	least := coarsest(zoom)
	for n > least {
		n = max(math.Floor(float64(n*3)/4), least)
		res, lowered = Grid(effect.Resolution{Scale: n / css.Pt}, w, h), true
		if pixels.TakePasses(res, passes(res.Scale)) {
			return res, lowered, true
		}
	}
	return res, lowered, !pixelated && pixels.TakeCoarse(res, passes(res.Scale))
}

// coarsest returns the fewest pixels a CSS pixel [Take] lowers a filtered image
// to that the page shows zoom times as large.
func coarsest(zoom float64) float64 {
	return max(math.Ceil(float64(effect.MinScale*zoom*css.Pt)), 1)
}

// Pixelated reports whether a filter element of refs is [Ref.Pixelated].
func Pixelated(refs []*Ref) bool {
	return slices.ContainsFunc(refs, func(r *Ref) bool { return r != nil && r.Pixelated })
}

// Lowered is the warning of what, an element drawn through its filter at a lower
// resolution.
func Lowered(what string) string {
	return what + " past " + effect.Caps() + " is drawn at a lower resolution"
}

// Passes returns how many passes over an image of k pixels a point the filter
// list fs takes, whose url() entries refs resolves ([effect.Page.TakePasses]).
//
// # Corpus evidence
//
//   - probe, html: over a million pixels a color function takes 2 to 7
//     nanoseconds a pixel, and three box blurs 24 to 56, a quarter of it for
//     the shadow of drop-shadow(), of one channel.
func Passes(fs []css.Filter, refs []*Ref, k float64) int64 {
	n := int64(0)
	for i, f := range fs {
		switch {
		case f.Kind == css.FilterBlur:
			n += 4
		case f.Kind == css.FilterDropShadow:
			n += 3
		case f.Kind != css.FilterURL:
			n++
		case i < len(refs) && refs[i] != nil && refs[i].Passes != nil:
			n += refs[i].Passes(k)
		}
	}
	return n
}

// Grid returns res at a whole number of pixels a CSS pixel, over
// w by h points: the largest at or under its scale, and at least one. An
// edge of the content on a whole CSS pixel then falls between two of the
// image's pixels, so the image paints nothing past it, as the element's
// own vector edge would not, and two contents that differ only past such
// an edge draw the same pixels. A grid that would pass the surface cap
// stays as res. A grid the surface cap lowered snaps too, down to one
// pixel a CSS pixel: a lower whole number keeps the edges sharp where a
// fraction blurs them all.
func Grid(res effect.Resolution, w, h float64) effect.Resolution {
	n := max(math.Floor(float64(res.Scale*css.Pt)), 1)
	k := n / css.Pt
	out := effect.Resolution{Scale: k, W: numeric.ClampInt(math.Ceil(float64(w*k)-1e-9), 1, math.MaxInt), H: numeric.ClampInt(math.Ceil(float64(h*k)-1e-9), 1, math.MaxInt)}
	if out.W > maxSide || out.H > maxSide || int64(out.W)*int64(out.H) > effect.MaxPixels {
		return res
	}
	return out
}

// maxSide is the longest side of a filtered element's image, in
// pixels: the longest side package effect covers. Anti-DoS guard, not
// spec-mandated: 65,536 pixels outrun any page.
const maxSide = 1 << 16

// Reach returns how far the filter list fs spreads content past its
// own bounds, in points, and the smallest deviation of its blur()
// functions, 0 for none: a blur spreads by three deviations, a drop
// shadow by its offset and three deviations (see dropShadow).
func Reach(fs []css.Filter) (reach, sigma float64) {
	for _, f := range fs {
		switch f.Kind { //nolint:exhaustive // the colour functions spread nothing
		case css.FilterBlur:
			s := Deviation(bounded(f.Amount))
			if s > 0 {
				reach += float64(3*s) + 1
				if sigma == 0 || s < sigma {
					sigma = s
				}
			}
		case css.FilterDropShadow:
			sh := f.Shadow
			reach += max(math.Abs(bounded(sh.X)), math.Abs(bounded(sh.Y))) + float64(3*Deviation(bounded(sh.Blur))) + 1
		}
	}
	return reach, sigma
}

// bounded returns v within [-maxArgument, maxArgument], 0 when it is not
// finite.
func bounded(v float64) float64 {
	if !numeric.Finite(v) {
		return 0
	}
	return min(max(v, -maxArgument), maxArgument)
}

// Apply applies fs, whose url() entries refs resolves, to the RGBA surface
// s in order; a blur reads past s's edge by edge. It takes s over: the
// caller releases the surface it returns, none when it fails.
func Apply(ctx context.Context, s *effect.Surface, fs []css.Filter, refs []*Ref, edge effect.Edge) (*effect.Surface, error) {
	for i, f := range fs {
		var next *effect.Surface
		var err error
		switch {
		case f.Kind != css.FilterURL:
			next, err = apply(ctx, s, f, edge)
		case i < len(refs) && refs[i] != nil:
			next, err = refs[i].Apply(ctx, s)
		default:
			continue
		}
		if err != nil {
			s.Release()
			return nil, err
		}
		if next != s {
			s.Release()
			s = next
		}
	}
	return s, nil
}

// apply applies the filter function f to the RGBA surface s, in
// place or into a new surface it returns (Filter Effects 1, 13.1); a
// blur reads past s's edge by edge.
func apply(ctx context.Context, s *effect.Surface, f css.Filter, edge effect.Edge) (*effect.Surface, error) {
	a := max(bounded(f.Amount), 0)
	k := s.Grid.Scale
	lut := func(t effect.TransferFunc, alpha bool) error {
		tab := t.Table()
		if alpha {
			return effect.Transfer(ctx, s, &effect.IdentityLUT, &effect.IdentityLUT, &effect.IdentityLUT, &tab)
		}
		return effect.Transfer(ctx, s, &tab, &tab, &tab, &effect.IdentityLUT)
	}
	switch f.Kind {
	case css.FilterBlur:
		return s, blur(ctx, s, Deviation(a), edge)
	case css.FilterBrightness:
		return s, lut(effect.BrightnessTransfer(a), false)
	case css.FilterContrast:
		return s, lut(effect.ContrastTransfer(a), false)
	case css.FilterInvert:
		return s, lut(effect.InvertTransfer(a), false)
	case css.FilterOpacity:
		return s, lut(effect.OpacityTransfer(a), true)
	case css.FilterGrayscale:
		return s, effect.ColorMatrix(ctx, s, effect.GrayscaleMatrix(a))
	case css.FilterSepia:
		return s, effect.ColorMatrix(ctx, s, effect.SepiaMatrix(a))
	case css.FilterSaturate:
		return s, effect.ColorMatrix(ctx, s, effect.SaturateMatrix(a))
	case css.FilterHueRotate:
		return s, effect.ColorMatrix(ctx, s, effect.HueRotateMatrix(bounded(f.Amount)))
	case css.FilterDropShadow:
		return dropShadow(ctx, s, f.Shadow, k)
	case css.FilterURL:
	}
	return s, nil
}

// dropShadow returns s over its drop shadow sh (Filter Effects 1, 13.1):
// s's alpha moved by the shadow's offsets, blurred, in its colour. The
// blur's deviation is the third length itself, as feDropShadow's
// stdDeviation takes it, not half of it as a box shadow's: Chromium draws
// it so.
//
// # Corpus evidence
//
//   - probe, html: the edge of Chromium's drop-shadow(10px 10px 4px)
//     fits a Gaussian of deviation 4px (root mean square 2.6 levels) and
//     not one of 2px (20.9).
func dropShadow(ctx context.Context, s *effect.Surface, sh css.Shadow, k float64) (*effect.Surface, error) {
	if !(sh.Color.A > 0) {
		return s, nil
	}
	cov, err := effect.AlphaOf(ctx, s)
	if err != nil {
		return nil, err
	}
	defer cov.Release()
	if err := effect.Offset(ctx, cov, float64(bounded(sh.X)*k), float64(bounded(sh.Y)*k)); err != nil {
		return nil, err
	}
	if err := blur(ctx, cov, Deviation(max(bounded(sh.Blur), 0)), effect.EdgeNone); err != nil {
		return nil, err
	}
	out, err := effect.Tint(ctx, cov, effect.ColorOf(typeset.Color(sh.Color)))
	if err != nil {
		return nil, err
	}
	if err := effect.Composite(ctx, out, s, effect.Over); err != nil {
		out.Release()
		return nil, err
	}
	return out, nil
}

// blur blurs s by the three box blurs whose deviation is nearest sigma
// points at s's scale, reading past its edge by edge; nothing for 0.
func blur(ctx context.Context, s *effect.Surface, sigma float64, edge effect.Edge) error {
	if !(sigma > 0) {
		return nil
	}
	kern := effect.BoxKernel(BoxWidth(float64(sigma*s.Grid.Scale)), 3)
	return effect.Blur(ctx, s, kern, kern, edge)
}

// Hidden returns the fragments of frags that keep reports, painting
// nothing: a text run as invisible text, in text
// rendering mode 3, which neither fills nor strokes (ISO 32000-1, 9.3.6);
// a picture or a path inside an empty clip, a clipping path of no area
// ("x y m x y l h W n"), which leaves nothing to paint (8.5.4). A group
// keeps its transform and clip and loses its opacity, blend mode and
// transparency group: nothing in it paints, and no transparency is
// written for it. The fragments keep their marked-content sequences and
// their structure: what the filtered image shows stays real content.
func Hidden(frags []typeset.Fragment, keep func(typeset.Fragment) bool) []typeset.Fragment {
	return hidden(frags, keep, 0)
}

// hidden is [Hidden] of the content of depth groups.
func hidden(frags []typeset.Fragment, keep func(typeset.Fragment) bool, depth int) []typeset.Fragment {
	var out []typeset.Fragment
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if keep(v) {
				c := *v
				c.Invisible, c.Stroke, c.Outline = true, 0, nil
				out = append(out, &c)
			}
		case *typeset.Image:
			if keep(v) {
				out = append(out, unpainted(v))
			}
		case *typeset.Path:
			if keep(v) {
				out = append(out, unpainted(v))
			}
		case *typeset.Group:
			if depth >= limits.MaxSourceGroupDepth {
				continue
			}
			if kids := hidden(v.Content, keep, depth+1); len(kids) > 0 {
				out = append(out, &typeset.Group{Transform: v.Transform, Clip: v.Clip, Opacity: 1, Content: kids})
			}
		}
	}
	return out
}

// unpainted returns f inside an empty clip: a group whose clipping path,
// one point at the origin, has no area.
func unpainted(f typeset.Fragment) typeset.Fragment {
	clip := &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo},
		{Kind: typeset.LineTo},
		{Kind: typeset.ClosePath},
	}, Fill: &typeset.Fill{}}
	return &typeset.Group{Transform: typeset.Identity, Clip: clip, Opacity: 1, Content: []typeset.Fragment{f}}
}
