package effect

import (
	"context"
	"fmt"
	"image"
	"math"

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
// The work is that of every weight at every pixel: a caller bounds it.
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
	taps := k.taps()
	var sc scratch
	defer sc.release()
	if err := sc.take(ctx, int64(len(taps))*tapBytes+int64(r.Dx()+k.Columns)*8); err != nil {
		return err
	}
	// cols[i] is where the column i-TargetX of r starts in a row, -1 for none.
	cols := make([]int, r.Dx()+k.Columns-1)
	for i := range cols {
		cols[i] = -1
		if c, ok := edgeIndex(i-k.TargetX, r.Dx(), k.Edge); ok {
			cols[i] = 4 * (r.Min.X + c)
		}
	}
	bias := float64(k.Bias * 255)
	stride := src.stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		out := dst.Pix[y*stride:]
		for i := range taps {
			taps[i].row = -1
			if c, ok := edgeIndex(y-r.Min.Y+taps[i].dy, r.Dy(), k.Edge); ok {
				taps[i].row = (r.Min.Y + c) * stride // fits int: a row of src
			}
		}
		for x := range r.Dx() {
			if x%256 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			var sum [4]float64
			for i := range taps {
				t := &taps[i]
				col := cols[x+t.dx]
				if col < 0 || t.row < 0 {
					continue
				}
				q := src.Pix[t.row+col : t.row+col+4 : t.row+col+4]
				if k.KeepAlpha {
					a := q[3]
					sum[0] += float64(t.w * float64(unpremultiply(q[0], a)))
					sum[1] += float64(t.w * float64(unpremultiply(q[1], a)))
					sum[2] += float64(t.w * float64(unpremultiply(q[2], a)))
					continue
				}
				sum[0] += float64(t.w * float64(q[0]))
				sum[1] += float64(t.w * float64(q[1]))
				sum[2] += float64(t.w * float64(q[2]))
				sum[3] += float64(t.w * float64(q[3]))
			}
			p := out[4*(r.Min.X+x) : 4*(r.Min.X+x)+4 : 4*(r.Min.X+x)+4]
			var c [4]uint8
			for i := range c {
				c[i] = byteOf((float64(sum[i]/k.Divisor) + bias) / 255)
			}
			if k.KeepAlpha {
				a := src.Pix[y*stride+4*(r.Min.X+x)+3]
				p[0], p[1], p[2], p[3] = premultiply(c[0], a), premultiply(c[1], a), premultiply(c[2], a), a
				continue
			}
			p[0], p[1], p[2], p[3] = min(c[0], c[3]), min(c[1], c[3]), min(c[2], c[3]), c[3]
		}
	}
	return nil
}

// tap is a weight of a kernel that is not 0: the column of the kernel it
// reads, turned, how many rows below the pixel made, and where that row
// starts in the source, -1 for none.
type tap struct {
	dx, dy, row int
	w           float64
}

// tapBytes is what a tap holds.
const tapBytes = 32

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
