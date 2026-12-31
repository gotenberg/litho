package effect

import (
	"context"
	"errors"
	"image"
	"math"
	"math/rand/v2"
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

// byDefinition returns the pixels Convolve draws over the whole of src, each
// from the sum of every weight at the pixel it reads, in the kernel's order.
func byDefinition(src *Surface, k Convolution) []uint8 {
	out := make([]uint8, len(src.Pix))
	for y := range src.H {
		for x := range src.W {
			var sum [4]float64
			for i, w := range k.Weights {
				col, okX := edgeIndex(x+k.Columns-1-i%k.Columns-k.TargetX, src.W, k.Edge)
				row, okY := edgeIndex(y+k.Rows-1-i/k.Columns-k.TargetY, src.H, k.Edge)
				if !okX || !okY || math.IsNaN(w) || math.IsInf(w, 0) {
					continue
				}
				q := src.Pix[4*(row*src.W+col):][:4]
				for c := range sum {
					v := q[c]
					if k.KeepAlpha {
						v = unpremultiply(v, q[3])
					}
					sum[c] += float64(w * float64(v))
				}
			}
			p := out[4*(y*src.W+x):][:4]
			for c := range sum {
				p[c] = byteOf((float64(sum[c]/k.Divisor) + float64(k.Bias*255)) / 255)
			}
			if k.KeepAlpha {
				p[3] = src.Pix[4*(y*src.W+x)+3]
			}
			for c := range 3 {
				if k.KeepAlpha {
					p[c] = premultiply(p[c], p[3])
				}
				p[c] = min(p[c], p[3])
			}
		}
	}
	return out
}

// checkConvolve compares Convolve with the definition over src.
func checkConvolve(t *testing.T, src *Surface, k Convolution) {
	t.Helper()
	dst := newSurface(t, RGBA, src.W, src.H)
	if err := Convolve(context.Background(), dst, src, image.Rect(0, 0, src.W, src.H), k); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(dst.Pix, byDefinition(src, k)) {
		_, split := k.split()
		t.Errorf("%d by %d weights %v, target %d,%d, edge %d, alpha kept %t, split %t: not the pixels of the definition", k.Columns, k.Rows, k.Weights, k.TargetX, k.TargetY, k.Edge, k.KeepAlpha, split)
	}
}

// TestConvolve_DrawsTheDefinition compares the ways to weigh a kernel, a column
// times a row, equal weights and each weight alone, with the sum the
// definition states, over surfaces smaller and larger than the kernel.
func TestConvolve_DrawsTheDefinition(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	split := 0
	for range 3000 {
		src := newSurface(t, RGBA, 1+rnd.IntN(9), 1+rnd.IntN(9))
		for i := 0; i < len(src.Pix); i += 4 {
			a := rnd.IntN(256)
			for c := range 3 {
				src.Pix[i+c] = uint8(rnd.IntN(a + 1))
			}
			src.Pix[i+3] = uint8(a)
		}
		k := Convolution{Columns: 1 + rnd.IntN(5), Rows: 1 + rnd.IntN(5), Divisor: float64(rnd.IntN(9)) - 3.5, Bias: rnd.Float64() - 0.5, Edge: Edge(rnd.IntN(4)), KeepAlpha: rnd.IntN(2) == 0}
		k.TargetX, k.TargetY = rnd.IntN(k.Columns), rnd.IntN(k.Rows)
		unit, most := []float64{1, 0.25, 0.1}[rnd.IntN(3)], 1+rnd.IntN(4)
		column, row := make([]float64, k.Rows), make([]float64, k.Columns)
		for _, side := range [][]float64{column, row} {
			for i := range side {
				side[i] = float64(rnd.IntN(2*most) - most)
			}
		}
		if rnd.IntN(3) == 0 {
			column, row = slices.Repeat([]float64{2}, k.Rows), slices.Repeat([]float64{-1}, k.Columns)
		}
		for i := range k.Columns * k.Rows {
			k.Weights = append(k.Weights, unit*column[i/k.Columns]*row[i%k.Columns])
		}
		if rnd.IntN(3) == 0 {
			k.Weights[rnd.IntN(len(k.Weights))] += unit
		}
		if _, ok := k.split(); ok {
			split++
		}
		checkConvolve(t, src, k)
	}
	if split < 500 {
		t.Errorf("%d kernels split, want 500 of the 3,000 at least", split)
	}
}

// TestConvolve_WeightsPastWholeSums checks that weights whose sums over a pixel
// float64 rounds are not weighed as whole numbers, which would round otherwise.
func TestConvolve_WeightsPastWholeSums(t *testing.T) {
	src := newSurface(t, RGBA, 5, 1)
	for i := range src.Pix {
		src.Pix[i] = 200
	}
	checkConvolve(t, src, Convolution{Columns: 3, Rows: 1, Weights: []float64{1 << 52, 1, -(1 << 52)}, TargetX: 1, Divisor: 1, Edge: EdgeDuplicate})
}

func TestConvolution_Reads(t *testing.T) {
	for _, tc := range []struct {
		columns int
		weights []float64
		want    int
	}{
		{3, []float64{1, 1, 1, 1, 1, 1, 1, 1, 1}, 4},
		{3, []float64{1, 2, 1, 2, 4, 2, 1, 2, 1}, 6},
		{3, []float64{-1, 0, 1, -2, 0, 2, -1, 0, 1}, 6},
		{2, []float64{0.25, 0.5, 0.75, 1.5}, 4},
		{3, []float64{0, -1, 0, -1, 5, -1, 0, -1, 0}, 5},
		{2, []float64{0.1, 0.2, 0.1, 0.2}, 4},
		{2, []float64{1 << 52, 1, 1 << 52, 1}, 4},
		{2, []float64{math.Inf(1), 1, math.NaN(), 1}, 2},
		{2, []float64{0, 0, 0, 0}, 4},
	} {
		k := Convolution{Columns: tc.columns, Rows: len(tc.weights) / tc.columns, Weights: tc.weights}
		if got := k.Reads(); got != tc.want {
			t.Errorf("%v: %d reads, want %d", tc.weights, got, tc.want)
		}
	}
}
