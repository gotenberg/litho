package slides

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// skewedAboutCentre returns the transform that mirrors, then shears by
// skew degrees, the top edge moving right for a positive angle, then
// turns clockwise by deg degrees, about the center of r (ECMA-376 Part 1,
// 20.1.7.6 xfrm: the flips apply before the rotation; ODF 1.3 Part 3,
// 19.228 draw:transform, whose skewX applies before its rotate).
func skewedAboutCentre(r typeset.Rect, deg, skew float64, flipH, flipV bool) typeset.Matrix {
	deg = math.Mod(deg, 360)
	if math.IsNaN(deg) {
		deg = 0
	}
	if math.IsNaN(skew) || math.Abs(skew) > maxSkew {
		skew = 0
	}
	if deg == 0 && skew == 0 && !flipH && !flipV {
		return typeset.Identity
	}
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	f := typeset.Identity
	if flipH {
		f.A = -1
	}
	if flipV {
		f.D = -1
	}
	// With y down, a point above the center has a negative y: the shear
	// moves it right for a positive angle.
	sh := typeset.Matrix{A: 1, C: -detmath.Tan(skew * math.Pi / 180), D: 1}
	// In page coordinates, y down, a clockwise turn maps the x axis onto
	// (cos, sin).
	s, c := detmath.Sincos(deg * math.Pi / 180)
	rot := typeset.Matrix{A: c, B: s, C: -s, D: c}
	return typeset.Translate(-cx, -cy).Then(f).Then(sh).Then(rot).Then(typeset.Translate(cx, cy))
}

// maxSkew bounds a shear's angle, in degrees: a shear of 90 degrees
// flattens the shape to a line and has no finite matrix.
const maxSkew = 89

// group wraps frags in a group under m, or returns them as they are under
// the identity.
func group(m typeset.Matrix, frags []typeset.Fragment) []typeset.Fragment {
	if len(frags) == 0 {
		return nil
	}
	if m == typeset.Identity {
		return frags
	}
	return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: frags}}
}

// within reports whether the position and size of r are finite numbers of at
// most limit either way, its size not negative.
func within(r typeset.Rect, limit float64) bool {
	for _, v := range [4]float64{r.X, r.Y, r.Width, r.Height} {
		if !numeric.Finite(v) || math.Abs(v) > limit {
			return false
		}
	}
	return r.Width >= 0 && r.Height >= 0
}

// InReach reports whether a shape of the box r, at its place on the slide, is
// drawn: one of no size or too far from its slide is left out with a warning.
func InReach(r typeset.Rect) bool { return within(r, maxCoordinate) }

// farthest is [maxCoordinate] on the slide being drawn, or how far the
// coordinates of a longer slide go.
func (b *builder) farthest() float64 { return max(maxCoordinate, b.reach) }

// inReach is [InReach] on the slide being drawn.
func (b *builder) inReach(r typeset.Rect) bool { return within(r, b.farthest()) }

// maxCoordinate bounds the coordinates of a box drawn, in points, on a slide
// no longer than it ([builder.slideContent]).
// Anti-DoS guard, not spec-mandated: it keeps the arithmetic finite, and
// holds every coordinate PowerPoint writes, a 32-bit count of EMU.
const maxCoordinate = (1 << 31) / 12700.0
