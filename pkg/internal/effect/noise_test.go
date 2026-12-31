package effect

import (
	"context"
	"errors"
	"math"
	"testing"
)

// TestRandom_ParkMiller checks the generator against the value Park and Miller
// publish for it: from 1, the ten-thousandth number is 1043618065.
func TestRandom_ParkMiller(t *testing.T) {
	r := random(1)
	var v int64
	for range 10000 {
		v = r.next()
	}
	if v != 1043618065 {
		t.Errorf("the ten-thousandth number is %d, want 1043618065", v)
	}
}

// drawnNoise returns a w by h surface of n.
func drawnNoise(t *testing.T, n Noise, w, h int) *Surface {
	t.Helper()
	s := newSurface(t, RGBA, w, h)
	if err := n.Draw(context.Background(), s, 0, 0, w, h); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNoise_KnownValues(t *testing.T) {
	// The noise is 0 on the lines of its lattice, whatever the seed: a ripple
	// is then transparent, and a cloud half of everything.
	for name, tc := range map[string]struct {
		n    Noise
		want [4]uint8
	}{
		"ripples on the lattice":    {Noise{FX: 1, FY: 1, Octaves: 3, Seed: 7}, [4]uint8{}},
		"clouds on the lattice":     {Noise{Fractal: true, FX: 1, FY: 1, Octaves: 3, Seed: 7}, [4]uint8{64, 64, 64, 128}},
		"clouds of no frequency":    {Noise{Fractal: true, Octaves: 1}, [4]uint8{64, 64, 64, 128}},
		"clouds of no octave":       {Noise{Fractal: true, FX: 0.3, FY: 0.3}, [4]uint8{64, 64, 64, 128}},
		"ripples of no octave":      {Noise{FX: 0.3, FY: 0.3}, [4]uint8{}},
		"a negative frequency":      {Noise{Fractal: true, FX: 0.3, FY: -0.3, Octaves: 1}, [4]uint8{}},
		"a frequency not a number":  {Noise{Fractal: true, FX: math.NaN(), FY: 1, Octaves: 1}, [4]uint8{}},
		"a frequency without bound": {Noise{Fractal: true, FX: math.Inf(1), FY: 1, Octaves: 1}, [4]uint8{}},
	} {
		s := drawnNoise(t, tc.n, 9, 5)
		for i := 0; i < len(s.Pix); i += 4 {
			if [4]uint8(s.Pix[i:]) != tc.want {
				t.Errorf("%s: pixel %d is %v, want %v", name, i/4, s.Pix[i:i+4], tc.want)
				break
			}
		}
	}
}

// TestNoise_MiddleOfACell compares the middle of a cell with the mean of what
// its four corners give there: half the sum or the difference of the two parts
// of each gradient.
func TestNoise_MiddleOfACell(t *testing.T) {
	s := drawnNoise(t, Noise{FX: 1, FY: 1, X: 5.5, Y: 9.5, Octaves: 1, Seed: 1}, 1, 1)
	l := newLattice(1)
	var want [4]float64
	for c := range want {
		for i, corner := range [4][2]int{{5, 9}, {6, 9}, {5, 10}, {6, 10}} {
			// 4096 lines, a whole number of lattices, lie before the first.
			g := l.gradients[c][l.at(corner[0], corner[1])]
			want[c] += (g[0]*(0.5-float64(i%2)) + g[1]*(0.5-float64(i/2))) / 4
		}
		want[c] = math.Abs(want[c])
	}
	a := byteOf(want[3])
	if got := [4]uint8(s.Pix); got != [4]uint8{premultiply(byteOf(want[0]), a), premultiply(byteOf(want[1]), a), premultiply(byteOf(want[2]), a), a} || a == 0 {
		t.Errorf("the middle is %v, want %v", got, want)
	}
}

func TestNoise_OctavesHalve(t *testing.T) {
	// At 1/2 along both axes the second octave is on its lattice and adds
	// nothing; at 1/4 it is in the middle of a cell and adds half as much as a
	// first octave there would.
	one := drawnNoise(t, Noise{Fractal: true, FX: 1, FY: 1, X: 0.5, Y: 0.5, Octaves: 1}, 40, 40)
	two := drawnNoise(t, Noise{Fractal: true, FX: 1, FY: 1, X: 0.5, Y: 0.5, Octaves: 2}, 40, 40)
	if string(one.Pix) != string(two.Pix) {
		t.Error("an octave on its lattice adds to the noise")
	}
	a := drawnNoise(t, Noise{Fractal: true, FX: 1, FY: 1, X: 0.25, Y: 0.25, Octaves: 1}, 40, 40)
	b := drawnNoise(t, Noise{Fractal: true, FX: 1, FY: 1, X: 0.25, Y: 0.25, Octaves: 2}, 40, 40)
	c := drawnNoise(t, Noise{Fractal: true, FX: 2, FY: 2, X: 0.25, Y: 0.25, Octaves: 1}, 40, 40)
	for i := 3; i < len(a.Pix); i += 4 {
		want := float64(a.Pix[i]) + (float64(c.Pix[i])-127.5)/2
		if d := float64(b.Pix[i]) - want; math.Abs(d) > 1 {
			t.Fatalf("alpha %d is %d, want %v", i/4, b.Pix[i], want)
		}
	}
}

func TestNoise_StitchedTilesMeet(t *testing.T) {
	// 40 by 30 pixels hold 4.4 and 3.9 cycles: stitched, the tile beside is
	// the same as the tile, and without, it is not.
	n := Noise{FX: 0.11, FY: 0.13, X: 12.5, Y: 7.5, Octaves: 3, Seed: 5}
	n.Stitch.X, n.Stitch.Y, n.Stitch.W, n.Stitch.H = 12, 7, 40, 30
	edge := func(n Noise) (worst int) {
		s := drawnNoise(t, n, 41, 31)
		diff := func(a, b int) {
			for c := range 4 {
				d := int(s.Pix[4*a+c]) - int(s.Pix[4*b+c])
				worst = max(worst, d, -d)
			}
		}
		for y := range 30 {
			diff(y*41, y*41+40)
		}
		for x := range 40 {
			diff(x, 30*41+x)
		}
		return worst
	}
	// The pixel past the edge of the tile reads the lattice of its start.
	if d := edge(n); d > 1 {
		t.Errorf("the edges of a stitched tile differ by %d levels", d)
	}
	n.Stitch.W = 0
	if d := edge(n); d < 20 {
		t.Errorf("the edges of a tile not stitched differ by %d levels alone", d)
	}
}

func TestNoise_StaysInItsArea(t *testing.T) {
	n := Noise{Fractal: true, FX: 0.1, FY: 0.1, X: 3, Y: 4, Octaves: 2}
	whole, part := drawnNoise(t, n, 20, 20), newSurface(t, RGBA, 20, 20)
	if err := n.Draw(context.Background(), part, 5, -3, 12, 99); err != nil {
		t.Fatal(err)
	}
	for i := range part.Pix {
		want := whole.Pix[i]
		if x := i / 4 % 20; x < 5 || x >= 12 {
			want = 0
		}
		if part.Pix[i] != want {
			t.Fatalf("byte %d is %d, want %d", i, part.Pix[i], want)
		}
	}
}

// TestNoise_Hostile checks that a billion octaves cost those that show, and
// that frequencies past any lattice draw noise.
func TestNoise_Hostile(t *testing.T) {
	n := Noise{Fractal: true, FX: 0.01, FY: 0.02, Octaves: 9}
	want := drawnNoise(t, n, 60, 60)
	n.Octaves = math.MaxInt32
	if got := drawnNoise(t, n, 60, 60); string(got.Pix) != string(want.Pix) {
		t.Error("the octaves past the ninth change the noise")
	}
	for _, f := range []float64{1e18, 1e300, math.SmallestNonzeroFloat64} {
		n := Noise{FX: f, FY: f, X: -1e6, Octaves: math.MaxInt32, Seed: math.MinInt64 + 1}
		n.Stitch.W, n.Stitch.H = 1e-3, 1e9
		drawnNoise(t, n, 8, 8)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := n.Draw(ctx, newSurface(t, RGBA, 4, 4), 0, 0, 4, 4); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context gives %v", err)
	}
	if err := n.Draw(context.Background(), newSurface(t, Coverage, 4, 4), 0, 0, 4, 4); !errors.Is(err, ErrFormat) {
		t.Errorf("a coverage surface gives %v", err)
	}
}
