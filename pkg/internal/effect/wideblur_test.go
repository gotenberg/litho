package effect

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// TestGaussian_WideAsItsKernel holds a blur drawn on cells to the one its
// kernel draws, at every edge and with one deviation of the two wide.
func TestGaussian_WideAsItsKernel(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, f := range []Format{Coverage, RGBA} {
		for _, edge := range []Edge{EdgeNone, EdgeDuplicate, EdgeWrap, EdgeMirror} {
			for _, d := range [][2]float64{{17, 17}, {40, 25}, {0, 60}, {33, 2}, {16, 16}, {120, 90}} {
				s := newSurface(t, f, 211, 163)
				// Blocks of 32 pixels, each of one color, edges off the cells.
				var color [64]uint8
				for i := range color {
					color[i] = uint8(rng.UintN(256))
				}
				for i := range s.Pix {
					x, y := i/int(f)%s.W, i/int(f)/s.W
					s.Pix[i] = color[(x/32*7+y/32*3+i%int(f)*5)%64]
				}
				want := newSurface(t, f, s.W, s.H)
				copy(want.Pix, s.Pix)
				if err := Gaussian(context.Background(), s, d[0], d[1], edge); err != nil {
					t.Fatal(err)
				}
				if err := Blur(context.Background(), want, GaussianKernel(d[0]), GaussianKernel(d[1]), edge); err != nil {
					t.Fatal(err)
				}
				worst := 0
				for i, v := range s.Pix {
					worst = max(worst, abs(int(v)-int(want.Pix[i])))
				}
				if worst > 1 {
					t.Errorf("format %d, edge %d, deviations %v: %d levels from the kernel", f, edge, d, worst)
				}
			}
		}
	}
}

// TestBlurPasses counts a pass, and one for each five pixels of a radius of
// three deviations, up to the deviation drawn on cells.
func TestBlurPasses(t *testing.T) {
	for _, tc := range []struct {
		sx, sy float64
		edge   Edge
		want   int64
	}{
		{0, 0, EdgeNone, 1},
		{-3, math.NaN(), EdgeNone, 1},
		{5, 5, EdgeNone, 7},
		{5, 0, EdgeNone, 4},
		{16, 16, EdgeNone, 19},
		{17, 17, EdgeNone, 4},
		{17, 3, EdgeNone, 5},
		{100, 100, EdgeDuplicate, 2},
		{1e300, math.Inf(1), EdgeNone, 2},
		{100, 100, EdgeWrap, 121},
		{1e300, math.Inf(1), EdgeWrap, 409},
	} {
		if got := BlurPasses(tc.sx, tc.sy, tc.edge); got != tc.want {
			t.Errorf("deviations %v and %v, edge %d: %d passes, want %d", tc.sx, tc.sy, tc.edge, got, tc.want)
		}
	}
}

func BenchmarkGaussian(b *testing.B) {
	for _, d := range []float64{5, 16, 17, 40, 1000} {
		b.Run(fmt.Sprint(d), func(b *testing.B) {
			s := newSurface(b, RGBA, 1000, 1000)
			for i := range s.Pix {
				s.Pix[i] = uint8(i * 7)
			}
			for b.Loop() {
				if err := Gaussian(context.Background(), s, d, d, EdgeNone); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestCell_OfADeviationWithoutEnd checks that the cells of a deviation no surface
// has stay those of the largest one.
func TestCell_OfADeviationWithoutEnd(t *testing.T) {
	want, sigma := cell(maxBlur)
	for _, v := range []float64{2 * maxBlur, 1e300, math.Inf(1)} {
		if f, c := cell(v); f != want || c != sigma {
			t.Errorf("a deviation of %v: cells of %d pixels and %v of them, want %d and %v", v, f, c, want, sigma)
		}
	}
}

// TestGaussian_Canceled checks that both passes over the pixels of a wide blur
// end with the context.
func TestGaussian_Canceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s, small := newSurface(t, RGBA, 8, 8), newSurface(t, RGBA, 6, 6)
	if err := average(ctx, small, s, 2, 2, EdgeNone); !errors.Is(err, context.Canceled) {
		t.Errorf("averaging gives %v", err)
	}
	if err := enlarge(ctx, s, small, 2, 2); !errors.Is(err, context.Canceled) {
		t.Errorf("drawing between cells gives %v", err)
	}
}
