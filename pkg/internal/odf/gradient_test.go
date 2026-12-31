package odf

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestGradient_Paint locks the paint of each style of gradient: where its
// stops and its border lie, its direction, its centre, and what is said of one
// drawn as another kind.
func TestGradient_Paint(t *testing.T) {
	t.Parallel()
	red, green, blue := typeset.Color{R: 1, A: 0.5}, typeset.Color{G: 1, A: 0.5}, typeset.Color{B: 1, A: 0.5}
	three := []GradientStop{{0, Color{R: 255}}, {0.25, Color{G: 255}}, {1, Color{B: 255}}}
	inward := []typeset.ColorStop{{Offset: 0, Color: blue}, {Offset: 0.375, Color: green}, {Offset: 0.5, Color: red}, {Offset: 1, Color: red}}
	for _, tt := range []struct {
		name string
		g    Gradient
		want shape.Paint
		near string
	}{
		{"two colours", Gradient{Style: "linear", Start: Color{R: 255}, End: Color{B: 255}}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: blue}}}, ""},
		{"linear", Gradient{Style: "linear", Angle: 135, Border: 0.5, Stops: three}, shape.Paint{Angle: 315, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 0.5, Color: red}, {Offset: 0.625, Color: green}, {Offset: 1, Color: blue}}}, ""},
		{"all border", Gradient{Style: "linear", Border: 1, Stops: three[:2]}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: red}, {Offset: 1, Color: green}}}, ""},
		{"axial", Gradient{Style: "axial", Border: 0.5, Stops: three}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{
			{Offset: 0, Color: blue}, {Offset: 0.25, Color: blue}, {Offset: 0.4375, Color: green}, {Offset: 0.5, Color: red},
			{Offset: 0.5625, Color: green}, {Offset: 0.75, Color: blue}, {Offset: 1, Color: blue},
		}}, ""},
		{"radial", Gradient{Style: "radial", CX: 0.25, CY: 1, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Circle: true, Tile: [4]float64{-0.25, 0.5, 0.25, -0.5}, Stops: inward}, ""},
		{"ellipsoid", Gradient{Style: "ellipsoid", CX: 0.25, CY: 1, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Off: [2]float64{-0.5, 1}, Stops: inward}, ""},
		{"turned ellipsoid", Gradient{Style: "ellipsoid", CX: 0.5, CY: 0.5, Angle: 30, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Stops: inward}, "turned ellipsoid gradients are drawn upright"},
		{"square", Gradient{Style: "square", CX: 0.5, CY: 0.5, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Circle: true, Stops: inward}, "square gradients are drawn radial"},
		{"rectangular", Gradient{Style: "rectangular", CX: 0.5, CY: 0.5, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Stops: inward}, "rectangular gradients are drawn ellipsoid"},
		{"unknown", Gradient{Style: "conical", Start: Color{R: 255}, End: Color{B: 255}}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: blue}}}, "conical gradients are drawn linear"},
	} {
		got, near := tt.g.Paint(0.5)
		if got.Kind != shape.PaintGradient || got.Page != shape.PageFitShape || got.Angle != tt.want.Angle || got.Radial != tt.want.Radial || got.Circle != tt.want.Circle || got.Off != tt.want.Off || got.Tile != tt.want.Tile || !slices.Equal(got.Stops, tt.want.Stops) || near != tt.near {
			t.Errorf("%s: %+v, %q, want %+v, %q", tt.name, got, near, tt.want, tt.near)
		}
	}
}

// TestGradient_Fade checks that an opacity gradient fades a color along the
// paint of its style, and that a radial one's border counts from the edge and
// from the center.
func TestGradient_Fade(t *testing.T) {
	t.Parallel()
	at := func(offset, alpha float64) typeset.ColorStop {
		return typeset.ColorStop{Offset: offset, Color: typeset.Color{G: 1, A: alpha}}
	}
	fades := []FadeStop{{0, 0}, {1, 1}}
	for _, tt := range []struct {
		style string
		want  []typeset.ColorStop
	}{
		{"linear", []typeset.ColorStop{at(0, 0), at(0.5, 0), at(1, 0.5)}},
		{"ellipsoid", []typeset.ColorStop{at(0, 0.5), at(0.5, 0), at(1, 0)}},
		{"radial", []typeset.ColorStop{at(0.25, 0.5), at(0.5, 0), at(1, 0)}},
	} {
		g := &Gradient{Style: tt.style, CX: 0.5, CY: 0.5, Border: 0.5, Fades: fades}
		if got, near := g.Fade(typeset.Color{G: 1, A: 0.5}); !slices.Equal(got.Stops, tt.want) || got.Page != shape.PageFitOutline || near != "" {
			t.Errorf("%s: %+v %q, want the stops %+v", tt.style, got, near, tt.want)
		}
	}
}

// TestDrawStyles_Opacity checks which of its attributes decides how opaque a
// fill is.
func TestDrawStyles_Opacity(t *testing.T) {
	t.Parallel()
	d := &DrawStyles{Opacities: map[string]*Gradient{
		"fade": {Fades: []FadeStop{{0, 0}, {1, 1}}},
		"flat": {Fades: []FadeStop{{0, 0.4}, {0.5, 0.4}, {1, 0.4}}},
	}}
	for _, tt := range []struct {
		name string
		p    map[string]string
		flat float64
		fade bool
	}{
		{"none", nil, 1, false},
		{"opacity", map[string]string{"draw:opacity": "30%"}, 0.3, false},
		{"transparency", map[string]string{"draw:transparency": "30%"}, 0.7, false},
		{"opacity over transparency", map[string]string{"draw:opacity": "100%", "draw:transparency": "30%"}, 1, false},
		{"gradient", map[string]string{"draw:opacity-name": "fade"}, 1, true},
		{"gradient of one opacity", map[string]string{"draw:opacity-name": "flat"}, 0.4, false},
		{"unknown gradient", map[string]string{"draw:opacity-name": "?"}, 1, false},
		{"opacity over gradient", map[string]string{"draw:opacity-name": "fade", "draw:opacity": "99%"}, 0.99, false},
		{"gradient over full opacity", map[string]string{"draw:opacity-name": "fade", "draw:opacity": "100%"}, 1, true},
		{"gradient over transparency", map[string]string{"draw:opacity-name": "fade", "draw:transparency": "40%"}, 1, true},
	} {
		if flat, fade := d.Opacity(Props{attrs: tt.p}); flat != tt.flat || (fade != nil) != tt.fade {
			t.Errorf("%s: %g, gradient %v; want %g, %v", tt.name, flat, fade != nil, tt.flat, tt.fade)
		}
	}
}
