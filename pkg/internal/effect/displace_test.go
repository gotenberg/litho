package effect

import (
	"context"
	"errors"
	"math"
	"testing"
)

// TestDisplace_KnownValues moves a row of pixels by a map of one colour, four
// pixels for the range of a channel: a full channel reads two pixels on, an
// empty one two back, and the middle, 128, the pixel itself.
func TestDisplace_KnownValues(t *testing.T) {
	ctx := context.Background()
	src := heights(t, 5, 5, func(x, y int) uint8 { return uint8(10*x + y + 1) }) //nolint:gosec // at most 45
	by := newSurface(t, RGBA, 5, 5)
	if err := Flood(ctx, by, Color{255, 128, 0, 128}); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		scale  float64
		cx, cy uint8
		dx, dy int
	}{
		"a full red, not premultiplied": {4, 0, 1, 2, 0},
		"an empty blue":                 {4, 1, 2, 0, -2},
		"half an alpha":                 {4, 3, 3, 0, 0},
		"backwards":                     {-4, 0, 2, -2, 2},
		"no scale":                      {0, 0, 0, 0, 0},
		"past everything":               {1e300, 0, 0, 99, 99},
		"not a number":                  {math.NaN(), 0, 0, 0, 0},
		"without end":                   {math.Inf(1), 0, 0, 0, 0},
	} {
		dst := newSurface(t, RGBA, 5, 5)
		if err := Displace(ctx, dst, src, by, tc.scale, tc.scale, tc.cx, tc.cy); err != nil {
			t.Fatal(err)
		}
		for i := 3; i < len(dst.Pix); i += 4 {
			x, y, want := i/4%5+tc.dx, i/4/5+tc.dy, uint8(0)
			if x >= 0 && y >= 0 && x < 5 && y < 5 {
				want = src.Pix[4*(5*y+x)+3]
			}
			if dst.Pix[i] != want {
				t.Errorf("%s: pixel %d is %d, want %d", name, i/4, dst.Pix[i], want)
				break
			}
		}
	}
	if err := Displace(ctx, newSurface(t, RGBA, 5, 5), src, newSurface(t, RGBA, 5, 4), 1, 1, 0, 0); !errors.Is(err, ErrFormat) {
		t.Errorf("a map of another size gives %v", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := Displace(ctx, newSurface(t, RGBA, 5, 5), src, by, 1, 1, 0, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context gives %v", err)
	}
}
