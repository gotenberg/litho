package effect

import (
	"context"
	"errors"
	"image"
	"math"
	"testing"
)

// heights returns a w by h surface whose alpha is what f returns.
func heights(t *testing.T, w, h int, f func(x, y int) uint8) *Surface {
	t.Helper()
	s := newSurface(t, RGBA, w, h)
	for i := 3; i < len(s.Pix); i += 4 {
		s.Pix[i] = f(i/4%w, i/4/w)
	}
	return s
}

// lit returns src lit by l.
func lit(t *testing.T, src *Surface, r image.Rectangle, l Light, m Reflection) *Surface {
	t.Helper()
	s := newSurface(t, RGBA, src.W, src.H)
	if err := Relight(context.Background(), s, src, r, l, m); err != nil {
		t.Fatal(err)
	}
	return s
}

var daylight = Color{255, 255, 255, 255}

func TestRelight_FlatSurface(t *testing.T) {
	flat := heights(t, 6, 5, func(int, int) uint8 { return 200 })
	for name, tc := range map[string]struct {
		l    Light
		m    Reflection
		want [4]uint8
	}{
		// 255 sin 40° = 163.9.
		"matt under a distant light": {Light{Azimuth: 235, Elevation: 40}, Reflection{Height: 3, Constant: 1, Color: daylight}, [4]uint8{164, 164, 164, 255}},
		"the alpha of the light":     {Light{Elevation: 90}, Reflection{Height: 3, Constant: 0.5, Color: Color{255, 100, 0, 9}}, [4]uint8{128, 50, 0, 255}},
		"brighter than white":        {Light{Elevation: 90}, Reflection{Constant: 7, Color: Color{255, 100, 0, 255}}, [4]uint8{255, 255, 0, 255}},
		"a light under the surface":  {Light{Elevation: -30}, Reflection{Constant: 1, Color: daylight}, [4]uint8{0, 0, 0, 255}},
		// The mirror of a light at the horizon is at 45°: cos² 45° = 1/2.
		"mirror": {Light{Azimuth: 90}, Reflection{Specular: true, Constant: 1, Exponent: 2, Color: Color{200, 100, 0, 255}}, [4]uint8{100, 50, 0, 100}},
		// 45° from the axis of the mirror, to the 128th: 2^-64.
		"a narrow highlight": {Light{Azimuth: 90}, Reflection{Specular: true, Constant: 1, Exponent: 128, Color: daylight}, [4]uint8{}},
	} {
		s := lit(t, flat, image.Rect(0, 0, 6, 5), tc.l, tc.m)
		for i := 0; i < len(s.Pix); i += 4 {
			if [4]uint8(s.Pix[i:]) != tc.want {
				t.Errorf("%s: pixel %d is %v, want %v", name, i/4, s.Pix[i:i+4], tc.want)
				break
			}
		}
	}
}

// TestRelight_Slope lights a plane that climbs half a pixel a pixel, to the right
// or down, which the kernels of Filter Effects 1, 9.10 count twice: its normal
// leans back by 45°, each of the nine kernels finds it so, and a light at 45°
// behind it falls straight on it.
func TestRelight_Slope(t *testing.T) {
	right := heights(t, 5, 4, func(x, _ int) uint8 { return uint8(51 * x) }) //nolint:gosec // at most 204
	down := heights(t, 4, 5, func(_, y int) uint8 { return uint8(51 * y) })  //nolint:gosec // at most 204
	m := Reflection{Height: 2.5, Constant: 1, Color: daylight}
	for name, tc := range map[string]struct {
		src     *Surface
		azimuth float64
		want    uint8
	}{
		"to the right, from the left":  {right, 180, 255},
		"to the right, from the right": {right, 0, 0},
		"to the right, from below":     {right, 90, 128}, // cos 45° squared
		"down, from above":             {down, 270, 255},
		"down, from below":             {down, 90, 0},
	} {
		s := lit(t, tc.src, image.Rect(0, 0, tc.src.W, tc.src.H), Light{Azimuth: tc.azimuth, Elevation: 45}, m)
		for i := 0; i < len(s.Pix); i += 4 {
			if s.Pix[i] != tc.want {
				t.Errorf("%s: pixel %d is %v, want %d", name, i/4, s.Pix[i:i+4], tc.want)
				break
			}
		}
	}
}

func TestRelight_PlacedLights(t *testing.T) {
	flat := heights(t, 21, 21, func(int, int) uint8 { return 0 })
	m := Reflection{Height: 1, Constant: 1, Color: daylight}
	all := image.Rect(0, 0, 21, 21)
	at := func(s *Surface, x, y int) uint8 { return s.Pix[4*(y*21+x)] }
	// A point one pixel above the middle one: straight there, at 45° beside.
	point := lit(t, flat, all, Light{Kind: PointLight, X: 10.5, Y: 10.5, Z: 1}, m)
	if a, b := at(point, 10, 10), at(point, 11, 10); a != 255 || b != 180 {
		t.Errorf("under a point light %d and %d, want 255 and 180", a, b)
	}
	// Ten pixels above and pointing down, 5 pixels away the cosine is
	// 10/√125, once for the light and once for its focus: 4/5. A cone of 30°
	// ends 5.8 pixels away.
	l := Light{Kind: SpotLight, X: 10.5, Y: 10.5, Z: 10, AtX: 10.5, AtY: 10.5, Focus: 1, Cone: -30}
	spot := lit(t, flat, all, l, m)
	if a, b, c := at(spot, 10, 10), at(spot, 15, 10), at(spot, 16, 10); a != 255 || b != 204 || c != 0 {
		t.Errorf("in a spot %d, %d and %d, want 255, 204 and 0", a, b, c)
	}
	l.Cone = 0
	if c := at(lit(t, flat, all, l, m), 17, 10); c != 171 { // 100/149 of 255
		t.Errorf("in a spot of no cone %d, want 171", c)
	}
	l.AtZ = 20
	if c := at(lit(t, flat, all, l, m), 10, 10); c != 0 {
		t.Errorf("behind a spot %d, want 0", c)
	}
}

// TestRelight_Hostile checks what a document may ask for of no use: an area
// past the surface or of a pixel, and numbers that are not finite.
func TestRelight_Hostile(t *testing.T) {
	src := heights(t, 3, 3, func(x, y int) uint8 { return uint8(100 * (x + y) % 256) })
	m := Reflection{Height: 1e300, Constant: 1e300, Exponent: 128, Specular: true, Color: daylight}
	for _, l := range []Light{{Azimuth: 1e300, Elevation: 1e300}, {Kind: PointLight, X: 1e300, Z: -1e300}, {Kind: SpotLight, X: 1e200, AtZ: 1e200, Focus: 128, Cone: 1e-300}} {
		for _, r := range []image.Rectangle{image.Rect(-9, -9, 99, 99), image.Rect(1, 1, 2, 2), {}} {
			lit(t, src, r, l, m)
		}
	}
	ctx := context.Background()
	r := image.Rect(0, 0, 3, 3)
	if err := Relight(ctx, newSurface(t, RGBA, 3, 3), src, r, Light{Azimuth: math.NaN()}, m); !errors.Is(err, ErrGrid) {
		t.Errorf("an azimuth not a number gives %v", err)
	}
	if err := Relight(ctx, newSurface(t, RGBA, 3, 4), src, r, Light{}, m); !errors.Is(err, ErrFormat) {
		t.Errorf("surfaces of two sizes give %v", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := Relight(ctx, newSurface(t, RGBA, 3, 3), src, r, Light{}, m); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context gives %v", err)
	}
}
