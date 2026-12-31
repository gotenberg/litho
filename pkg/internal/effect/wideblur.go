package effect

import (
	"context"
	"math"
)

// wideBlur is the deviation in pixels past which [Gaussian] blurs a smaller
// copy, and cellsPerSigma the pixels of that copy a deviation spans at least,
// above the [pixelsPerSigma] past which the picture of a blur gains nothing.
const (
	wideBlur      = 16
	cellsPerSigma = 8
)

// maxBlur is the widest deviation [Gaussian] draws, in pixels: the longest side
// of a surface, past which it spreads any content to nothing.
const maxBlur = maxSide

// cells returns the sides fx and fy in pixels of the cells [Gaussian] averages
// for deviations of sx and sy pixels, 1 for a blur it draws on the pixels
// themselves, and those deviations in cells. An edge that is wrapped or
// mirrored, whose period is no whole number of cells, takes the pixels.
func cells(sx, sy float64, edge Edge) (fx, fy int, cx, cy float64) {
	fx, fy, cx, cy = 1, 1, sx, sy
	if edge == EdgeWrap || edge == EdgeMirror {
		return fx, fy, cx, cy
	}
	if sx > wideBlur {
		fx, cx = cell(sx)
	}
	if sy > wideBlur {
		fy, cy = cell(sy)
	}
	return fx, fy, cx, cy
}

// cell returns the side f of a cell for a deviation of sigma pixels, and the
// deviation in cells that leaves that blur once the average over a cell, whose
// variance is that of f equal weights, (f^2-1)/12, and the line drawn from a
// cell to the next, twice that, have spread the picture.
func cell(sigma float64) (f int, cells float64) {
	sigma = min(sigma, maxBlur)
	n := math.Floor(sigma / cellsPerSigma)
	return int(n), math.Sqrt(float64(sigma*sigma)-float64((float64(n*n)-1)/4)) / n // fits int: at most 2^13
}

// Gaussian blurs s in place by the Gaussian of deviation sx pixels along rows
// and sy along columns, reading past its edge by edge: [Blur] with the
// [GaussianKernel] of each, whose work grows with the deviation. A deviation
// over [wideBlur] pixels blurs the averages of cells of pixels instead, and
// draws every pixel between the four around it, for the same picture within a
// level in work that does not grow.
func Gaussian(ctx context.Context, s *Surface, sx, sy float64, edge Edge) error {
	fx, fy, sx, sy := cells(sx, sy, edge)
	if fx == 1 && fy == 1 {
		return Blur(ctx, s, GaussianKernel(sx), GaussianKernel(sy), edge)
	}
	// A cell more on every side is what the first and the last pixels are drawn
	// towards.
	small, err := New(ctx, s.F, (s.W+fx-1)/fx+2, (s.H+fy-1)/fy+2, Grid{Scale: 1})
	if err != nil {
		return err
	}
	defer small.Release()
	if err := average(ctx, small, s, fx, fy, edge); err != nil {
		return err
	}
	if err := Blur(ctx, small, GaussianKernel(sx), GaussianKernel(sy), edge); err != nil {
		return err
	}
	return enlarge(ctx, s, small, fx, fy)
}

// cellSpan returns the pixels from to before of a line of n that the cell i of f
// pixels holds, the first one ending where the line starts, and how many places
// of it past the start and the end of the line read the pixel there by edge.
func cellSpan(i, f, n int, edge Edge) (from, before, under, over int) {
	from, before = (i-1)*f, i*f // fits int: within a cell of the line
	if edge == EdgeDuplicate {
		under, over = min(before, 0)-min(from, 0), max(before, n)-max(from, n)
	}
	return min(max(from, 0), n), min(max(before, 0), n), under, over
}

// average sets each pixel of small to the average of its cell of fx by fy
// pixels of s, the cell at (1, 1) of small the one at the corner of s, reading
// past the edge of s by edge.
func average(ctx context.Context, small, s *Surface, fx, fy int, edge Edge) error {
	ch := int(s.F)
	n := s.W * ch                      // fits int: W*H <= effect.MaxPixels (2^24), ch <= 4, checked by effect.New
	sums := make([]uint64, small.W*ch) // fits int: as above
	// add adds the row y of s to the sums, times over.
	add := func(y, times int) {
		if times == 0 {
			return
		}
		t := uint64(times)          //nolint:gosec // a side of a cell, positive
		row := s.Pix[y*n : (y+1)*n] // fits int: y < H: y*n < W*H*F <= 2^26, checked by effect.New
		for cx := range small.W {
			from, before, under, over := cellSpan(cx, fx, s.W, edge)
			for c := range ch {
				var v uint64
				for x := from*ch + c; x < before*ch; x += ch { // fits int: within a row
					v += uint64(row[x])
				}
				v += uint64(under)*uint64(row[c]) + uint64(over)*uint64(row[n-ch+c]) //nolint:gosec // counts of pixels
				sums[cx*ch+c] += v * t
			}
		}
	}
	area := uint64(fx) * uint64(fy) //nolint:gosec // sides of a cell, positive
	for cy := range small.H {
		clear(sums)
		from, before, under, over := cellSpan(cy, fy, s.H, edge)
		add(0, under)
		add(s.H-1, over)
		for y := from; y < before; y++ {
			if y%64 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			add(y, 1)
		}
		dst := small.Pix[cy*len(sums) : (cy+1)*len(sums)] // fits int: cy < H
		for i, v := range sums {
			dst[i] = uint8((v + area/2) / area) //nolint:gosec // an average of bytes
		}
	}
	return nil
}

// enlarge draws small, the cells [average] makes, over s: each pixel between the
// centers of the four cells around its own.
func enlarge(ctx context.Context, s, small *Surface, fx, fy int) error {
	ch := int(s.F)
	n, m := s.W*ch, small.W*ch // fits int: W*H <= effect.MaxPixels (2^24), ch <= 4, checked by effect.New
	line := make([]uint64, m)
	half := uint64(fx) * uint64(fy) * 2 //nolint:gosec // sides of a cell, positive
	for y := range s.H {
		if y%64 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		// The center of the pixel, in halves of a pixel from that of the first
		// cell.
		at := 2*y + 1 + fy                                                     // fits int: y < 2^16
		cy, ty := at/(2*fy), uint64(at%(2*fy))                                 //nolint:gosec // positive
		above, below := small.Pix[cy*m:(cy+1)*m], small.Pix[(cy+1)*m:(cy+2)*m] // fits int: rows of small
		for i := range line {
			line[i] = uint64(above[i])*(2*uint64(fy)-ty) + uint64(below[i])*ty //nolint:gosec // ty is under 2 fy
		}
		row := s.Pix[y*n : (y+1)*n] // fits int: y < H
		for x := range s.W {
			at := 2*x + 1 + fx                        // fits int: x < 2^16
			cx, tx := at/(2*fx)*ch, uint64(at%(2*fx)) //nolint:gosec // positive
			for c := range ch {
				v := line[cx+c]*(2*uint64(fx)-tx) + line[cx+ch+c]*tx //nolint:gosec // tx is under 2 fx
				row[x*ch+c] = uint8((v + half) / (2 * half))         //nolint:gosec // an average of bytes
			}
		}
	}
	return nil
}

// blurTapsPerPass is how many pixels of a [GaussianKernel]'s radii take as long
// as a pass over an RGBA surface ([Page.TakePasses]), and cellPasses the passes
// that averaging the cells and drawing between them take.
//
// # Corpus evidence
//
//   - probe, svg: over a million pixels a blur of deviation 5 takes 75
//     nanoseconds a pixel and one of 16 takes 210: 13, and 2 for each pixel of
//     its two radii. One of 17, on cells of two pixels a side, takes 25, one of
//     40 takes 6 and one of 1,000 takes 3.
const (
	blurTapsPerPass = 5
	cellPasses      = 1
)

// BlurPasses returns how many passes the [Gaussian] blur of an RGBA surface
// counts for.
func BlurPasses(sx, sy float64, edge Edge) int64 {
	fx, fy, sx, sy := cells(sx, sy, edge)
	if fx == 1 && fy == 1 {
		return 1 + kernelTaps(sx) + kernelTaps(sy)
	}
	return 1 + cellPasses + (kernelTaps(sx)+kernelTaps(sy))/int64(fx*fy) // fits int: cells of 2^13 pixels a side at most
}

// kernelTaps returns the passes the radius of the kernel of sigma counts for.
func kernelTaps(sigma float64) int64 {
	return min((3*quantize(sigma)+sigmaUnit-1)/sigmaUnit, MaxKernelRadius) / blurTapsPerPass
}
