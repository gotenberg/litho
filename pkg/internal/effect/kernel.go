package effect

import (
	"context"
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// Convolution is the kernel of Filter Effects 1, 9.8 feConvolveMatrix, applied
// pixel by pixel.
type Convolution struct {
	// Columns and Rows are the size of the kernel, and Weights its values
	// row after row, as the document states them: the first weighs the
	// pixel below and to the right.
	Columns, Rows int
	Weights       []float64
	// TargetX and TargetY are the place in the kernel of the pixel made.
	TargetX, TargetY int
	// Divisor divides the weighted sum, and Bias is added to it, 1 for a
	// channel that is full.
	Divisor, Bias float64
	// Edge says what a pixel past the edge reads.
	Edge Edge
	// KeepAlpha leaves the alpha as it is and weighs colours that are not
	// premultiplied.
	KeepAlpha bool
}

// Convolve draws into dst, in the pixels of r, those of src weighed by the
// kernel k, r's edge being the edge [Convolution.Edge] speaks of, and leaves
// the others alone. The two surfaces are RGBA surfaces of one size. It fails
// for a kernel that does not hold its weights or its target.
//
// The work a pixel is a read for each row and each column of a kernel that
// [Convolution.split] splits, two for a side of equal weights, and one for each
// weight of another: a caller bounds it by [Convolution.Reads].
func Convolve(ctx context.Context, dst, src *Surface, r image.Rectangle, k Convolution) error {
	if err := want("convolution", src, RGBA); err != nil {
		return err
	}
	if err := same("convolution", dst, src); err != nil {
		return err
	}
	n, ok := intconv.Mul(k.Columns, k.Rows)
	if !ok || k.Columns < 1 || k.Rows < 1 || n != len(k.Weights) || k.TargetX < 0 || k.TargetX >= k.Columns || k.TargetY < 0 || k.TargetY >= k.Rows || k.Divisor == 0 {
		return fmt.Errorf("convolution of %d by %d: %w", k.Columns, k.Rows, ErrFormat)
	}
	if r = r.Intersect(image.Rect(0, 0, src.W, src.H)); r.Empty() {
		return nil
	}
	var sc scratch
	defer sc.release()
	side := int64(r.Dx() + k.Columns)
	if err := sc.take(ctx, int64(n)*tapBytes+side*(8+4*8+4*8)); err != nil {
		return err
	}
	pix := src.Pix
	if k.KeepAlpha {
		if err := sc.take(ctx, int64(len(pix))); err != nil {
			return err
		}
		pix = straight(src, r)
	}
	// cols[i] is where the column i-TargetX of r starts in a row, -1 for none.
	cols := make([]int, r.Dx()+k.Columns-1)
	for i := range cols {
		cols[i] = -1
		if c, ok := edgeIndex(i-k.TargetX, r.Dx(), k.Edge); ok {
			cols[i] = 4 * (r.Min.X + c)
		}
	}
	// row returns where the row y of src, r's edge applied, starts, -1 for none.
	stride := src.stride()
	row := func(y int) int {
		if c, ok := edgeIndex(y-r.Min.Y, r.Dy(), k.Edge); ok {
			return (r.Min.Y + c) * stride // fits int: a row of src
		}
		return -1
	}
	sums := make([]float64, 4*r.Dx())
	weigh := k.weighTaps(pix, row, cols, sums)
	if f, ok := k.split(); ok {
		weigh = k.weighSplit(f, pix, row, cols, sums, r)
	}
	bias := float64(k.Bias * 255)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		if err := weigh(ctx, y); err != nil {
			return err
		}
		out := dst.Pix[y*stride+4*r.Min.X : y*stride+4*r.Max.X]
		alpha := src.Pix[y*stride+4*r.Min.X : y*stride+4*r.Max.X]
		for x := 0; x < len(out); x += 4 {
			var c [4]uint8
			for i := range c {
				c[i] = byteOf((float64(sums[x+i]/k.Divisor) + bias) / 255)
			}
			p := out[x : x+4 : x+4]
			if k.KeepAlpha {
				a := alpha[x+3]
				p[0], p[1], p[2], p[3] = premultiply(c[0], a), premultiply(c[1], a), premultiply(c[2], a), a
				continue
			}
			p[0], p[1], p[2], p[3] = min(c[0], c[3]), min(c[1], c[3]), min(c[2], c[3]), c[3]
		}
	}
	return nil
}

// straight returns the pixels of s, those of r not premultiplied.
func straight(s *Surface, r image.Rectangle) []uint8 {
	pix := make([]uint8, len(s.Pix))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		from := s.Pix[y*s.stride()+4*r.Min.X : y*s.stride()+4*r.Max.X]
		to := pix[y*s.stride()+4*r.Min.X:]
		for i := 0; i < len(from); i += 4 {
			p, q := from[i:i+4:i+4], to[i:i+4:i+4]
			q[0], q[1], q[2] = unpremultiply(p[0], p[3]), unpremultiply(p[1], p[3]), unpremultiply(p[2], p[3])
		}
	}
	return pix
}

// weighTaps returns the function that sets sums to the sums of a row, each
// weight of the kernel read at each pixel.
func (k *Convolution) weighTaps(pix []uint8, row func(int) int, cols []int, sums []float64) func(context.Context, int) error {
	taps := k.taps()
	w := len(sums) / 4
	inside := make([]tap, 0, len(taps)) // those of a row of src
	// Between these pixels every column is one of r.
	from, to := k.TargetX, w-(k.Columns-1-k.TargetX)
	return func(ctx context.Context, y int) error {
		inside = inside[:0]
		for _, t := range taps {
			if t.row = row(y + t.dy); t.row >= 0 {
				inside = append(inside, t)
			}
		}
		for x := range w {
			if x%256 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			var a, b, c, d float64
			if x >= from && x < to {
				at := pix[cols[x]:]
				for i := range inside {
					t := &inside[i]
					q := at[t.row+4*t.dx:][:4]
					a += float64(t.w * float64(q[0]))
					b += float64(t.w * float64(q[1]))
					c += float64(t.w * float64(q[2]))
					d += float64(t.w * float64(q[3]))
				}
			} else {
				for _, t := range inside {
					col := cols[x+t.dx]
					if col < 0 {
						continue
					}
					q := pix[t.row+col:][:4]
					a += float64(t.w * float64(q[0]))
					b += float64(t.w * float64(q[1]))
					c += float64(t.w * float64(q[2]))
					d += float64(t.w * float64(q[3]))
				}
			}
			sum := sums[4*x:][:4]
			sum[0], sum[1], sum[2], sum[3] = a, b, c, d
		}
		return nil
	}
}

// weighSplit is [Convolution.weighTaps] for a kernel of the factors f: the rows
// of a pixel are weighed by the column, then those sums by the row. A factor of
// equal weights moves from a pixel to the next by the one that comes in and the
// one that goes out.
func (k *Convolution) weighSplit(f factors, pix []uint8, row func(int) int, cols []int, sums []float64, r image.Rectangle) func(context.Context, int) error {
	stride := 4 * r.Dx()
	down := make([]int64, stride) // the sums of the column at each pixel
	add := func(y int, w int64) {
		at := row(y - k.TargetY)
		if at < 0 || w == 0 {
			return
		}
		q := pix[at+4*r.Min.X : at+4*r.Max.X][:len(down)]
		for i := range down {
			down[i] += w * int64(q[i])
		}
	}
	flatColumn, flatRow := even(f.column), even(f.row)
	line := make([]int64, 4*len(cols)) // down, with what lies past its edges
	return func(ctx context.Context, y int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if flatColumn && y > r.Min.Y {
			add(y-1, -f.column[0])
			add(y+k.Rows-1, f.column[0])
		} else {
			clear(down)
			for i, w := range f.column {
				add(y+i, w)
			}
		}
		for i, c := range cols {
			if c >= 0 {
				copy(line[4*i:4*i+4], down[c-4*r.Min.X:])
			}
		}
		var sum [4]int64
		for x := 0; x < len(sums); x += 4 {
			switch {
			case flatRow && x > 0:
				in, out := line[x+4*len(f.row)-4:][:4], line[x-4:][:4]
				for c := range sum {
					sum[c] += f.row[0] * (in[c] - out[c])
				}
			default:
				sum = [4]int64{}
				at := line[x:]
				for i, w := range f.row {
					q := at[4*i:][:4]
					sum[0] += w * q[0]
					sum[1] += w * q[1]
					sum[2] += w * q[2]
					sum[3] += w * q[3]
				}
			}
			for c, v := range sum {
				sums[x+c] = float64(v) * f.unit // exact: at most 2^53
			}
		}
		return nil
	}
}

// factors are a row and a column of whole weights whose products, times unit,
// are the weights of a kernel, turned.
type factors struct {
	column, row []int64
	unit        float64
}

// split returns the factors of a kernel that is a column times a row, and false
// for one that is not or whose sums float64 would round: read in another order,
// those of a splitting kernel must be the ones of [Convolution.weighTaps].
func (k *Convolution) split() (factors, bool) {
	// The weights in the largest unit that makes them whole, a power of 2.
	const finest = 1.0 / (1 << 20)
	f := factors{column: make([]int64, k.Rows), row: make([]int64, k.Columns), unit: 1}
	for _, w := range k.Weights {
		for f.unit > finest && float64(w/f.unit) != math.Trunc(float64(w/f.unit)) {
			f.unit /= 2
		}
	}
	turned := make([]int64, len(k.Weights))
	total, first := 0.0, -1
	for i, w := range k.Weights {
		w /= f.unit
		total += math.Abs(w)
		if !(total <= (1<<53)/255) || w != math.Trunc(w) {
			return f, false
		}
		at := len(turned) - 1 - i
		turned[at] = int64(w) // fits int64: whole, at most 2^53
		if w != 0 {
			first = at
		}
	}
	if first < 0 {
		return f, true
	}
	// The row is the first that is not 0 over its divisor, and the column what
	// each row is of it.
	top := first / k.Columns * k.Columns // fits int: first at most
	var divisor int64
	for _, w := range turned[top : top+k.Columns] {
		for divisor, w = w, divisor; w != 0; {
			divisor, w = w, divisor%w
		}
	}
	for i := range f.row {
		f.row[i] = turned[top+i] / divisor
	}
	for i := range f.column {
		f.column[i] = turned[i*k.Columns+first-top] / f.row[first-top]
		for j, w := range f.row {
			if f.column[i]*w != turned[i*k.Columns+j] {
				return f, false
			}
		}
	}
	return f, true
}

// even reports whether the weights of a factor are equal.
func even(w []int64) bool {
	return !slices.ContainsFunc(w, func(v int64) bool { return v != w[0] })
}

// Reads returns how many pixels k reads for each it makes ([Convolve]).
func (k *Convolution) Reads() int {
	f, ok := k.split()
	if !ok {
		return len(k.taps())
	}
	n := 0
	for _, side := range [2][]int64{f.column, f.row} {
		if even(side) {
			n += min(len(side), 2)
		} else {
			n += len(side)
		}
	}
	return n
}

// tap is a weight of a kernel that is not 0: the column of the kernel it
// reads, turned, how many rows below the pixel made, and where that row
// starts in the source, -1 for none.
type tap struct {
	dx, dy, row int
	w           float64
}

// tapBytes is what a tap holds, and a weight of the factors of a kernel.
const tapBytes = 32 + 8

// taps returns the weights of k that are not 0. The kernel is applied turned
// by half a turn (Filter Effects 1, 9.8): its first weight reads the pixel
// Columns-1-TargetX to the right and Rows-1-TargetY down.
func (k *Convolution) taps() []tap {
	var out []tap
	for i, w := range k.Weights {
		if w == 0 || math.IsNaN(w) || math.IsInf(w, 0) {
			continue
		}
		col, row := i%k.Columns, i/k.Columns
		out = append(out, tap{dx: k.Columns - 1 - col, dy: k.Rows - 1 - row - k.TargetY, w: w})
	}
	return out
}
