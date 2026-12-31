package effect

import (
	"context"
	"errors"
	"image"
	"math"
	"slices"
	"testing"
)

// convolved returns the alpha of src under k.
func convolved(t *testing.T, src *Surface, k Convolution) []uint8 {
	t.Helper()
	dst := newSurface(t, RGBA, src.W, src.H)
	if err := Convolve(context.Background(), dst, src, image.Rect(0, 0, src.W, src.H), k); err != nil {
		t.Fatal(err)
	}
	var out []uint8
	for i := 3; i < len(dst.Pix); i += 4 {
		out = append(out, dst.Pix[i])
	}
	return out
}

// TestConvolve_KnownValues weighs one pixel of 60 by the kernel 1 2 3, which
// is applied turned (Filter Effects 1, 9.8), over its sum.
func TestConvolve_KnownValues(t *testing.T) {
	dot := func(at int) func(x, y int) uint8 {
		return func(x, y int) uint8 {
			if x+y == at {
				return 60
			}
			return 0
		}
	}
	for name, tc := range map[string]struct {
		at, target int
		edge       Edge
		want       []uint8
	}{
		"in the middle":            {2, 1, EdgeNone, []uint8{0, 10, 20, 30, 0}},
		"another target":           {2, 0, EdgeNone, []uint8{10, 20, 30, 0, 0}},
		"nothing past the edge":    {0, 1, EdgeNone, []uint8{20, 30, 0, 0, 0}},
		"the edge itself past it":  {0, 1, EdgeDuplicate, []uint8{50, 30, 0, 0, 0}},
		"the other edge past it":   {0, 1, EdgeWrap, []uint8{20, 30, 0, 0, 10}},
		"the last pixel, repeated": {4, 1, EdgeDuplicate, []uint8{0, 0, 0, 10, 30}},
	} {
		k := Convolution{Columns: 3, Rows: 1, Weights: []float64{1, 2, 3}, TargetX: tc.target, Divisor: 6, Edge: tc.edge}
		if got := convolved(t, heights(t, 5, 1, dot(tc.at)), k); !slices.Equal(got, tc.want) {
			t.Errorf("%s: along a row %v, want %v", name, got, tc.want)
		}
		k.Columns, k.Rows, k.TargetX, k.TargetY = 1, 3, 0, tc.target
		if got := convolved(t, heights(t, 1, 5, dot(tc.at)), k); !slices.Equal(got, tc.want) {
			t.Errorf("%s: down a column %v, want %v", name, got, tc.want)
		}
	}
}

func TestConvolve_BiasAndAlpha(t *testing.T) {
	// Half-transparent (200, 100, 0), premultiplied.
	src := surfaceOf2D(t, []uint8{100, 50, 0, 128}, 1, 1)
	for name, tc := range map[string]struct {
		k    Convolution
		want [4]uint8
	}{
		"as it is":                {Convolution{Divisor: 1}, [4]uint8{100, 50, 0, 128}},
		"halved":                  {Convolution{Divisor: 2}, [4]uint8{50, 25, 0, 64}},
		"a bias is on alpha too":  {Convolution{Divisor: 1, Bias: 0.25}, [4]uint8{164, 114, 64, 192}},
		"no colour past alpha":    {Convolution{Divisor: -1, Bias: 0.5}, [4]uint8{0, 0, 0, 0}},
		"alpha kept":              {Convolution{Divisor: 2, KeepAlpha: true}, [4]uint8{50, 25, 0, 128}},
		"alpha kept under a bias": {Convolution{Divisor: 1, Bias: 1, KeepAlpha: true}, [4]uint8{128, 128, 128, 128}},
	} {
		tc.k.Columns, tc.k.Rows, tc.k.Weights = 1, 1, []float64{1}
		dst := newSurface(t, RGBA, 1, 1)
		if err := Convolve(context.Background(), dst, src, image.Rect(0, 0, 1, 1), tc.k); err != nil {
			t.Fatal(err)
		}
		if [4]uint8(dst.Pix) != tc.want {
			t.Errorf("%s: %v, want %v", name, dst.Pix, tc.want)
		}
	}
}

// TestConvolve_Hostile refuses a kernel that does not hold what it states,
// before it reads a pixel, and draws the numbers no pixel can hold.
func TestConvolve_Hostile(t *testing.T) {
	ctx := context.Background()
	src, dst := newSurface(t, RGBA, 4, 4), newSurface(t, RGBA, 4, 4)
	r := image.Rect(-5, -5, 50, 50)
	for _, k := range []Convolution{
		{Divisor: 1},
		{Columns: 1000, Rows: 1000, Weights: []float64{1}, Divisor: 1},
		{Columns: math.MaxInt, Rows: math.MaxInt, Weights: []float64{1}, Divisor: 1},
		{Columns: -1, Rows: -1, Weights: []float64{1}, Divisor: 1},
		{Columns: 1, Rows: 1, Weights: []float64{1}, TargetX: 1, Divisor: 1},
		{Columns: 1, Rows: 1, Weights: []float64{1}},
	} {
		if err := Convolve(ctx, dst, src, r, k); !errors.Is(err, ErrFormat) {
			t.Errorf("%d by %d of %d weights: %v, want a refusal", k.Columns, k.Rows, len(k.Weights), err)
		}
	}
	k := Convolution{Columns: 2, Rows: 2, Weights: []float64{math.NaN(), math.Inf(1), 1e300, -1e300}, Divisor: 1e-300, Bias: 1e300, Edge: EdgeWrap}
	if err := Convolve(ctx, dst, src, r, k); err != nil {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := Convolve(ctx, dst, src, r, k); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context gives %v", err)
	}
}
