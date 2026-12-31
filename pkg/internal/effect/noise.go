package effect

import (
	"context"
	"math"
)

// Noise is the noise of Filter Effects 1, 9.21 feTurbulence, on the pixels of
// a surface.
type Noise struct {
	// Fractal sums the octaves as they are, which gives clouds; without it
	// their absolute values are summed, which gives ripples.
	Fractal bool
	// FX and FY are the base frequencies along x and y, in cycles a pixel. A
	// negative one, or one that is not finite, draws nothing.
	FX, FY float64
	// X and Y are where the noise is read for the surface's first pixel, in
	// pixels: the noise lies fixed there, whatever the surface shows of it.
	X, Y float64
	// Octaves is how many octaves are summed; the ones past [maxOctaves] are
	// left out, as each byte has them.
	Octaves int
	// Seed starts the generator of the lattice.
	Seed int64
	// Stitch, when it has an area, is the tile, in the pixels of X and Y,
	// whose opposite edges the noise joins: the frequencies are adjusted so
	// that it holds a whole number of cycles.
	Stitch struct{ X, Y, W, H float64 }
}

// maxOctaves is how many octaves of noise [Noise.Draw] sums. Anti-DoS guard,
// not spec-mandated: each octave is half as strong as the one before, so all
// those past the ninth move a channel by one level of 255 at most.
//
// # Corpus evidence
//
//   - probe, html: Chromium draws numOctaves="1000000000" at once, as it
//     draws 9.
const maxOctaves = 9

// latticeSize is how many points the lattice of the noise repeats after along
// each axis (Filter Effects 1, 9.21, BSize).
const latticeSize = 256

// noiseBias keeps the coordinates of the noise positive (Filter Effects 1,
// 9.21, PerlinN).
const noiseBias = 4096

// maxNoiseCoordinate bounds the coordinates of the noise. Overflow guard, not
// spec-mandated: past it a float64 leaves under eleven bits to the fraction of
// a lattice cell, and what is drawn is noise either way.
const maxNoiseCoordinate = 1 << 42

// lattice is what a seed makes of the noise: a permutation of its points and,
// for each channel, a unit gradient at each point.
type lattice struct {
	points    [latticeSize]uint8
	gradients [4][latticeSize][2]float64
}

// random is the last number of the generator of Filter Effects 1, 9.21, that of
// Park and Miller: each is the one before times 16807 modulo 2^31 - 1.
type random int64

const (
	randomFactor  = 16807
	randomModulus = 1<<31 - 1
)

func (r *random) next() int64 {
	*r = *r * randomFactor % randomModulus // fits int64: 2^31 times 2^15
	return int64(*r)
}

// newLattice returns the lattice of seed (Filter Effects 1, 9.21, init): the
// gradients of each channel are drawn in turn, two numbers each, then the
// points are shuffled with the numbers that follow.
func newLattice(seed int64) *lattice {
	if seed <= 0 {
		seed = -(seed % (randomModulus - 1)) + 1
	}
	x := random(min(seed, randomModulus-1))
	l := &lattice{}
	for c := range l.gradients {
		for i := range l.gradients[c] {
			gx := float64(x.next()%(2*latticeSize)-latticeSize) / latticeSize
			gy := float64(x.next()%(2*latticeSize)-latticeSize) / latticeSize
			if n := math.Sqrt(float64(gx*gx) + float64(gy*gy)); n > 0 {
				gx, gy = gx/n, gy/n
			}
			l.gradients[c][i] = [2]float64{gx, gy}
		}
	}
	for i := range l.points {
		l.points[i] = uint8(i) //nolint:gosec // below latticeSize
	}
	for i := latticeSize - 1; i > 0; i-- {
		j := x.next() % latticeSize
		l.points[i], l.points[j] = l.points[j], l.points[i]
	}
	return l
}

// at returns the point of the lattice at column x and row y.
func (l *lattice) at(x, y int) uint8 {
	return l.points[(int(l.points[x&(latticeSize-1)])+y)&(latticeSize-1)]
}

// wrap is where an octave of stitched noise starts again: a lattice line at or
// past at lies size lines before.
type wrap struct{ at, size float64 }

// octave is one octave of the noise along a row of pixels. Within a cell of
// the lattice the noise is a cubic of the column alone, whose coefficients
// load computes when the row enters the cell.
type octave struct {
	l      *lattice
	fx, fy float64
	weight float64
	wx, wy *wrap
	// row is the lattice row, cell the lattice column loaded, fy0 the
	// place of the row of pixels in its cell and sy its ease.
	row, cell float64
	fy0, sy   float64
	// At fx0 from the cell's left edge, a channel is a[0] + a[1] fx0 on that
	// edge's side and b[0] + b[1] (fx0 - 1) on the other's.
	a, b [4][2]float64
}

// ease is the s-curve that blends the corners of a cell.
func ease(t float64) float64 { return float64(float64(t*t) * float64(3-float64(2*t))) }

// cellOf returns the lattice line before v and how far v is past it.
func cellOf(v float64) (line, frac float64) {
	v = min(max(v+noiseBias, -maxNoiseCoordinate), maxNoiseCoordinate)
	line = math.Floor(v)
	return line, v - line
}

// index returns the lattice line v, wrapped by w, as an index.
func (w *wrap) index(v float64) int {
	if w != nil && v >= w.at {
		v -= w.size
	}
	return int(min(max(v, -2*maxNoiseCoordinate), 2*maxNoiseCoordinate)) & (latticeSize - 1) // fits int: a line of the lattice modulo its size
}

// startRow places the octave on the row of noise y.
func (o *octave) startRow(y float64) {
	o.row, o.fy0 = cellOf(float64(y * o.fy))
	o.sy = ease(o.fy0)
	o.cell = math.Inf(-1)
}

// load computes the coefficients of the cell at column line.
func (o *octave) load(line float64) {
	o.cell = line
	x0, x1 := o.wx.index(line), o.wx.index(line+1)
	y0, y1 := o.wy.index(o.row), o.wy.index(o.row+1)
	p00, p10, p01, p11 := o.l.at(x0, y0), o.l.at(x1, y0), o.l.at(x0, y1), o.l.at(x1, y1)
	up, down := o.fy0, o.fy0-1
	mix := func(top, bottom *[2]float64) [2]float64 {
		t, b := float64(up*top[1]), float64(down*bottom[1])
		return [2]float64{
			float64((t + float64(o.sy*(b-t))) * o.weight),
			float64((top[0] + float64(o.sy*(bottom[0]-top[0]))) * o.weight),
		}
	}
	for c := range o.l.gradients {
		g := &o.l.gradients[c]
		o.a[c], o.b[c] = mix(&g[p00], &g[p01]), mix(&g[p10], &g[p11])
	}
}

// Draw fills s, an RGBA surface, with the noise in the pixels from (x0, y0) to
// (x1, y1), which lie within s, and leaves the others. Every channel, alpha
// too, is noise in [0, 1], its colour not premultiplied until it is written.
func (n Noise) Draw(ctx context.Context, s *Surface, x0, y0, x1, y1 int) error {
	if err := want("noise", s, RGBA); err != nil {
		return err
	}
	x0, y0, x1, y1 = max(x0, 0), max(y0, 0), min(x1, s.W), min(y1, s.H)
	if !(n.FX >= 0) || !(n.FY >= 0) || math.IsInf(n.FX, 0) || math.IsInf(n.FY, 0) || x0 >= x1 || y0 >= y1 {
		return nil
	}
	octaves := n.octaves()
	base := 0.0
	if n.Fractal {
		base = 0.5
	}
	stride := s.stride()
	for y := y0; y < y1; y++ {
		if y%16 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		for i := range octaves {
			octaves[i].startRow(n.Y + float64(y))
		}
		row := s.Pix[y*stride : (y+1)*stride]
		for x := x0; x < x1; x++ {
			sum := [4]float64{base, base, base, base}
			at := n.X + float64(x)
			for i := range octaves {
				o := &octaves[i]
				line, fx := cellOf(float64(at * o.fx))
				if line != o.cell {
					o.load(line)
				}
				sx := ease(fx)
				for c := range sum {
					a, b := &o.a[c], &o.b[c]
					l, r := a[0]+float64(a[1]*fx), b[0]+float64(b[1]*float64(fx-1))
					v := l + float64(sx*(r-l))
					if !n.Fractal {
						v = math.Abs(v)
					}
					sum[c] += v
				}
			}
			p := row[4*x : 4*x+4 : 4*x+4]
			a := byteOf(sum[3])
			p[0], p[1], p[2], p[3] = premultiply(byteOf(sum[0]), a), premultiply(byteOf(sum[1]), a), premultiply(byteOf(sum[2]), a), a
		}
	}
	return nil
}

// octaves returns the octaves of n: each has twice the frequency of the one
// before and half its weight, and those of clouds, whose sum lies in [-1, 1],
// half of that again.
func (n Noise) octaves() []octave {
	l := newLattice(n.Seed)
	fx, fy := n.FX, n.FY
	var wx, wy *wrap
	if n.Stitch.W > 0 && n.Stitch.H > 0 {
		fx, wx = stitched(fx, n.Stitch.X, n.Stitch.W)
		fy, wy = stitched(fy, n.Stitch.Y, n.Stitch.H)
	}
	weight := 1.0
	if n.Fractal {
		weight = 0.5
	}
	out := make([]octave, min(max(n.Octaves, 0), maxOctaves))
	for i := range out {
		out[i] = octave{l: l, fx: fx, fy: fy, weight: weight, wx: wx, wy: wy}
		fx, fy, weight = 2*fx, 2*fy, weight/2
		wx, wy = wx.next(), wy.next()
	}
	return out
}

// stitched returns the frequency nearest f, in ratio, of which size pixels
// hold a whole number of cycles, and where its lattice wraps for a tile that
// starts at start (Filter Effects 1, 9.21, stitchTiles).
func stitched(f, start, size float64) (float64, *wrap) {
	if f == 0 {
		return f, nil
	}
	cycles := float64(size * f)
	lo, hi := math.Floor(cycles)/size, math.Ceil(cycles)/size
	if lo > 0 && f/lo < hi/f {
		f = lo
	} else {
		f = hi
	}
	cycles = math.Round(float64(size * f))
	return f, &wrap{at: math.Floor(float64(start*f)) + noiseBias + cycles, size: cycles}
}

// next returns the wrap of the octave after w's, of twice the frequency.
func (w *wrap) next() *wrap {
	if w == nil {
		return nil
	}
	return &wrap{at: 2*w.at - noiseBias, size: 2 * w.size}
}
