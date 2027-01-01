package odf

import (
	"reflect"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestGradient_Paint locks the paint of each style of gradient: where its
// stops and its border lie, its direction, its centre, and what is said of one
// drawn as another kind.
func TestGradient_Paint(t *testing.T) {
	t.Parallel()
	red, green, blue := typeset.Color{R: 1, A: 0.5}, typeset.Color{G: 1, A: 0.5}, typeset.Color{B: 1, A: 0.5}
	three := []GradientStop{{0, Color{R: 255}}, {0.25, Color{G: 255}}, {1, Color{B: 255}}}
	inward := []typeset.ColorStop{{Offset: 0, Color: blue}, {Offset: 0.375, Color: green}, {Offset: 0.5, Color: red}, {Offset: 1, Color: red}}
	rings := []typeset.ColorStop{{Offset: 0, Color: blue}, {Offset: 0.75, Color: green}, {Offset: 1, Color: red}}
	for _, tt := range []struct {
		name string
		g    *Gradient
		want shape.Paint
		near string
	}{
		{"two colours", &Gradient{Style: "linear", Start: Color{R: 255}, End: Color{B: 255}}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: blue}}}, ""},
		{"linear", &Gradient{Style: "linear", Angle: 135, Border: 0.5, Stops: three}, shape.Paint{Angle: 315, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 0.5, Color: red}, {Offset: 0.625, Color: green}, {Offset: 1, Color: blue}}}, ""},
		{"all border", &Gradient{Style: "linear", Border: 1, Stops: three[:2]}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: red}, {Offset: 1, Color: green}}}, ""},
		{"axial", &Gradient{Style: "axial", Border: 0.5, Stops: three}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{
			{Offset: 0, Color: blue}, {Offset: 0.25, Color: blue}, {Offset: 0.4375, Color: green}, {Offset: 0.5, Color: red},
			{Offset: 0.5625, Color: green}, {Offset: 0.75, Color: blue}, {Offset: 1, Color: blue},
		}}, ""},
		{"radial", &Gradient{Style: "radial", CX: 0.25, CY: 1, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Circle: true, Tile: [4]float64{-0.25, 0.5, 0.25, -0.5}, Stops: inward}, ""},
		{"ellipsoid", &Gradient{Style: "ellipsoid", CX: 0.25, CY: 1, Angle: 30, Border: 0.5, Stops: three}, shape.Paint{Rings: &shape.Rings{Kind: shape.RingEllipse, CenterX: 0.25, CenterY: 1, Angle: 30, Border: 0.5}, Stops: rings}, ""},
		{"square", &Gradient{Style: "square", CX: 0.5, CY: 0.5, Stops: three}, shape.Paint{Rings: &shape.Rings{Kind: shape.RingSquare, CenterX: 0.5, CenterY: 0.5}, Stops: rings}, ""},
		{"rectangular", &Gradient{Style: "rectangular", CX: 0.5, CY: 0.5, Stops: three}, shape.Paint{Rings: &shape.Rings{CenterX: 0.5, CenterY: 0.5}, Stops: rings}, ""},
		{"unknown", &Gradient{Style: "conical", Start: Color{R: 255}, End: Color{B: 255}}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: blue}}}, "conical gradients are drawn linear"},
	} {
		got, near, sampled := tt.g.Paint(nil, 0.5)
		if got.Kind != shape.PaintGradient || got.Page != shape.PageFitShape || got.Angle != tt.want.Angle || got.Radial != tt.want.Radial || got.Circle != tt.want.Circle || !reflect.DeepEqual(got.Rings, tt.want.Rings) || got.Tile != tt.want.Tile || !slices.Equal(got.Stops, tt.want.Stops) || near != tt.near || sampled {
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
		{"ellipsoid", []typeset.ColorStop{at(0, 0.5), at(1, 0)}},
		{"radial", []typeset.ColorStop{at(0, 0.5), at(0.25, 0.5), at(0.5, 0), at(1, 0)}},
	} {
		g := &Gradient{Style: tt.style, CX: 0.5, CY: 0.5, Border: 0.5, Fades: fades}
		if got, near, sampled := g.Fade(nil, typeset.Color{G: 1, A: 0.5}); !slices.Equal(got.Stops, tt.want) || got.Page != shape.PageFitOutline || near != "" || sampled {
			t.Errorf("%s: %+v %q, want the stops %+v", tt.style, got, near, tt.want)
		}
	}
}

// TestGradient_PaintsShareTheirStops checks that the paints of one opacity, or
// of one color of an opacity gradient, hold one list of stops, charged once,
// and that a gradient of more stops than a shading holds has them fitted, which
// is said.
func TestGradient_PaintsShareTheirStops(t *testing.T) {
	t.Parallel()
	colors, fades := &Gradient{Style: "linear"}, &Gradient{Style: "linear"}
	for i := range 3000 {
		at := float64(i) / 2999
		colors.Stops = append(colors.Stops, GradientStop{Offset: at, Color: Color{R: uint8(i % 2 * 255)}})
		fades.Fades = append(fades.Fades, FadeStop{Offset: at, Opacity: float64(i % 2)})
	}
	for name, paint := range map[string]func(mem *limits.Budget, alpha float64) (shape.Paint, string, bool){
		"paint": colors.Paint,
		"fade": func(mem *limits.Budget, alpha float64) (shape.Paint, string, bool) {
			return fades.Fade(mem, typeset.Color{R: 1, A: alpha})
		},
	} {
		// Room for the stops of two opacities.
		_, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 5 * typeset.StopsCost(typeset.MaxShadingStops) / 2})
		defer done()
		first, _, _ := paint(mem, 0.5)
		for range 100 {
			p, _, sampled := paint(mem, 0.5)
			if len(p.Stops) != typeset.MaxShadingStops || !sampled {
				t.Fatalf("%s: %d stops of a gradient of 3000, sampled %v, %v", name, len(p.Stops), sampled, mem.Err())
			}
			if &p.Stops[0] != &first.Stops[0] {
				t.Fatalf("%s: two paints of one opacity hold two lists of stops", name)
			}
		}
		if p, _, _ := paint(mem, 1); &p.Stops[0] == &first.Stops[0] || p.Stops[500].Color.A != 2*first.Stops[500].Color.A {
			t.Errorf("%s: two opacities share their stops", name)
		}
		if p, _, _ := paint(mem, 0.25); p.Stops != nil || mem.Err() == nil {
			t.Errorf("%s: the stops of a third opacity are not charged", name)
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
