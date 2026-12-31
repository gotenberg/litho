package effect

import (
	"context"
	"fmt"
	"image"
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// LightKind is the kind of a [Light].
type LightKind uint8

const (
	// DistantLight shines from one direction on every pixel.
	DistantLight LightKind = iota
	// PointLight shines from a point in every direction.
	PointLight
	// SpotLight shines from a point towards another.
	SpotLight
)

// Light is a light source of Filter Effects 1, 9.9, its places in pixels: x to
// the right and y down from the surface's top left corner, z towards the
// viewer.
type Light struct {
	Kind LightKind
	// Azimuth and Elevation are where a distant light stands, in degrees.
	Azimuth, Elevation float64
	// X, Y and Z are where the others stand, and AtX, AtY and AtZ what a
	// spot light points at.
	X, Y, Z       float64
	AtX, AtY, AtZ float64
	// Focus is the exponent that gathers a spot light around its axis,
	// and Cone the angle in degrees around it past which nothing is lit,
	// 0, or over 90, for none.
	Focus, Cone float64
}

// Reflection is how a surface returns light (Filter Effects 1, 9.10
// feDiffuseLighting and 9.19 feSpecularLighting).
type Reflection struct {
	// Specular is a mirror's highlight; without it the surface is matt.
	Specular bool
	// Height is how high a pixel fully covered stands, in pixels.
	Height float64
	// Constant scales the light returned, and Exponent, for a specular
	// reflection, narrows its highlight.
	Constant, Exponent float64
	// Color is the light's, its alpha ignored.
	Color Color
}

// coneSoftness is over how much of the cosine past its edge the cone of a spot
// light fades, so that the edge is smooth.
//
// # Corpus evidence
//
//   - probe, html: the edge of the cone of Chromium's feSpotLight spans a
//     pixel or two and not a step.
const coneSoftness = 0.016

// Relight draws into dst, from the pixels of r, the light l reflected by the
// surface whose height is the alpha of src, and leaves the other pixels of dst
// alone. A matt surface is opaque; the alpha of a highlight is its largest
// channel. The two surfaces are RGBA surfaces of one size, r lies within them,
// and what lies outside r has no part in the slopes of the surface.
func Relight(ctx context.Context, dst, src *Surface, r image.Rectangle, l Light, m Reflection) error {
	if err := want("light", src, RGBA); err != nil {
		return err
	}
	if err := same("light", dst, src); err != nil {
		return err
	}
	if r = r.Intersect(image.Rect(0, 0, src.W, src.H)); r.Empty() {
		return nil
	}
	b, ok := newBeam(l, m)
	if !ok {
		return fmt.Errorf("light: %w", ErrGrid)
	}
	stride := src.stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		if y%16 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		up, down := max(y-1, r.Min.Y), min(y+1, r.Max.Y-1)
		// The rows above, here and below, and what each weighs in the slope
		// along x: 1, 2 and 1, none for a row past the edge.
		rows := [3][]uint8{src.Pix[up*stride:], src.Pix[y*stride:], src.Pix[down*stride:]} // fits int: rows of src.Pix
		wu, wd := y-up, down-y
		out := dst.Pix[y*stride:]
		for x := r.Min.X; x < r.Max.X; x++ {
			left, right := max(x-1, r.Min.X), min(x+1, r.Max.X-1)
			wl, wr := x-left, right-x
			at := func(row, x int) int { return int(rows[row][4*x+3]) }
			gx := wu*(at(0, right)-at(0, left)) + 2*(at(1, right)-at(1, left)) + wd*(at(2, right)-at(2, left))
			gy := wl*(at(2, left)-at(0, left)) + 2*(at(2, x)-at(0, x)) + wr*(at(2, right)-at(0, right))
			nx := float64(-float64(gx) * b.slope[wu+wd][wl+wr])
			ny := float64(-float64(gy) * b.slope[wl+wr][wu+wd])
			p := out[4*x : 4*x+4 : 4*x+4]
			b.shade(p, nx, ny, float64(x)+0.5, float64(y)+0.5, float64(at(1, x))/255)
		}
	}
	return nil
}

// beam is a light on a surface, made ready to shade pixels.
type beam struct {
	l Light
	m Reflection
	// slope[a][b] turns a sum of differences of alpha bytes into a slope,
	// for a rows of neighbours beside the pixel's own and b neighbours along
	// the slope: the mean difference between two pixels a pixel apart,
	// twice over, as Filter Effects 1, 9.10 weighs its nine kernels.
	slope [3][3]float64
	// dir is the direction to a distant light, axis that of a spot light.
	dir, axis [3]float64
	// outer is the cosine at the edge of a spot light's cone.
	outer  float64
	coned  bool
	colour [3]float64
}

// newBeam returns the beam of l on m, false for one that is not finite.
func newBeam(l Light, m Reflection) (*beam, bool) {
	for _, v := range []float64{l.Azimuth, l.Elevation, l.X, l.Y, l.Z, l.AtX, l.AtY, l.AtZ, l.Focus, l.Cone, m.Height, m.Constant, m.Exponent} {
		if !numeric.Finite(v) {
			return nil, false
		}
	}
	b := &beam{l: l, m: m, colour: [3]float64{float64(m.Color.R), float64(m.Color.G), float64(m.Color.B)}}
	for beside := range b.slope {
		for along := 1; along < 3; along++ {
			b.slope[beside][along] = float64(2*m.Height) / float64(255*(2+beside)*along)
		}
	}
	switch l.Kind {
	case DistantLight:
		sa, ca := detmath.SincosDegrees(l.Azimuth)
		se, ce := detmath.SincosDegrees(l.Elevation)
		b.dir = [3]float64{float64(ca * ce), float64(sa * ce), se}
	case SpotLight:
		b.axis = unit(l.AtX-l.X, l.AtY-l.Y, l.AtZ-l.Z)
		if a := math.Abs(l.Cone); a > 0 && a <= 90 {
			b.coned = true
			_, b.outer = detmath.SincosDegrees(a)
		}
	case PointLight:
	}
	return b, true
}

// unit returns the vector (x, y, z) made one long, none for the zero vector.
func unit(x, y, z float64) [3]float64 {
	n := math.Sqrt(dot([3]float64{x, y, z}, [3]float64{x, y, z}))
	if !(n > 0) || math.IsInf(n, 0) {
		return [3]float64{}
	}
	return [3]float64{x / n, y / n, z / n}
}

func dot(a, b [3]float64) float64 {
	return float64(a[0]*b[0]) + float64(a[1]*b[1]) + float64(a[2]*b[2])
}

// shade writes into p the light a pixel at (x, y) returns whose normal is (nx,
// ny, 1) and whose alpha is a.
func (b *beam) shade(p []uint8, nx, ny, x, y, a float64) {
	to, strength := b.dir, 1.0
	if b.l.Kind != DistantLight {
		to = unit(b.l.X-x, b.l.Y-y, b.l.Z-float64(b.m.Height*a))
		if b.l.Kind == SpotLight {
			strength = b.spot(-dot(to, b.axis))
		}
	}
	if b.m.Specular {
		// The normal of the mirror that would show the light to a viewer
		// straight above lies halfway between the two.
		to = unit(to[0], to[1], to[2]+1)
	}
	v := dot([3]float64{nx, ny, 1}, to) / math.Sqrt(float64(nx*nx)+float64(ny*ny)+1)
	v = max(v, 0)
	if b.m.Specular {
		v = power(v, b.m.Exponent)
	}
	v = float64(float64(v*b.m.Constant) * strength)
	var c [3]uint8
	for i := range c {
		c[i] = byteOf(float64(v*b.colour[i]) / 255)
	}
	alpha := uint8(255)
	if b.m.Specular {
		alpha = max(c[0], c[1], c[2])
	}
	p[0], p[1], p[2], p[3] = c[0], c[1], c[2], alpha
}

// spot returns how much of a spot light reaches a pixel the cosine c away from
// its axis (Filter Effects 1, 9.9.3).
func (b *beam) spot(c float64) float64 {
	if !(c > 0) || b.coned && c < b.outer {
		return 0
	}
	v := power(c, b.l.Focus)
	if b.coned && c < b.outer+coneSoftness {
		v = float64(v * float64((c-b.outer)/coneSoftness))
	}
	return v
}

// power returns v, in [0, 1], to the exponent e.
func power(v, e float64) float64 {
	switch {
	case e == 1 || v <= 0:
		return v
	case v >= 1:
		return 1
	}
	return detmath.Pow(v, e)
}
