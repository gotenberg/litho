package slides

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestShape_FarBoxesInAGroup checks that a group whose shapes are placed on the
// slide draws each that lies in reach, as far as they lie from each other, and
// leaves out the others alone; and one of no height, a level line, too.
func TestShape_FarBoxesInAGroup(t *testing.T) {
	t.Parallel()
	red := css.Color{R: 1, A: 1}
	group := func(kids ...*Shape) *Shape {
		b := kids[0].Box
		for _, k := range kids {
			x1, y1 := max(b.X+b.Width, k.Box.X+k.Box.Width), max(b.Y+b.Height, k.Box.Y+k.Box.Height)
			b.X, b.Y = min(b.X, k.Box.X), min(b.Y, k.Box.Y)
			b.Width, b.Height = x1-b.X, y1-b.Y
		}
		return &Shape{Kind: KindGroup, Box: b, Child: b, Kids: kids}
	}
	at := func(x, height float64) *Shape {
		return &Shape{Name: "Band", Box: typeset.Rect{X: x, Y: 10, Width: 10, Height: height}, Fill: Fill{Kind: FillSolid, Color: red}, Line: Line{Color: red, Width: 1}}
	}
	for name, tc := range map[string]struct {
		shape           *Shape
		painted, warned int
	}{
		"far apart":    {group(at(-160_000, 10), at(5, 10), at(160_000, 10)), 6, 0},
		"one too far":  {group(group(at(1e9, 10)), at(5, 10)), 2, 1},
		"a level line": {group(at(5, 0)), 1, 0},
	} {
		out := convertBuilt(t, deck(&Slide{Shapes: []*Shape{tc.shape}}), office.Options{})
		var all []placed
		flatten(out.Pages[0].Content, typeset.Identity, 1, &all)
		if len(all) != tc.painted || len(out.Warnings) != tc.warned {
			t.Errorf("%s: %d paths, warnings %+v; want %d and %d", name, len(all), out.Warnings, tc.painted, tc.warned)
		}
	}
}

// TestShape_LinkOfAFarGroup checks that the link of a group with shapes too far
// from its slide covers those drawn alone, at any depth, and that a group with
// none drawn has no link.
func TestShape_LinkOfAFarGroup(t *testing.T) {
	t.Parallel()
	at := func(x, y float64) *Shape {
		return &Shape{Box: typeset.Rect{X: x, Y: y, Width: 10, Height: 10}, Fill: Fill{Kind: FillSolid, Color: css.Color{R: 1, A: 1}}}
	}
	group := func(kids ...*Shape) *Shape {
		b := kids[0].Box
		for _, k := range kids {
			b = b.Union(k.Box)
		}
		return &Shape{Kind: KindGroup, Box: b, Child: b, Kids: kids}
	}
	for name, tc := range map[string]struct {
		group *Shape
		links []typeset.Rect
	}{
		"near":              {group(at(100, 50), at(200, 90)), []typeset.Rect{{X: 100, Y: 50, Width: 110, Height: 50}}},
		"one too far":       {group(at(1e9, 50), at(100, 50), at(200, 90)), []typeset.Rect{{X: 100, Y: 50, Width: 110, Height: 50}}},
		"one in a group":    {group(at(300, 300), group(at(1e9, 50), at(200, 90))), []typeset.Rect{{X: 200, Y: 90, Width: 110, Height: 220}}},
		"a group of others": {group(at(300, 300), group(at(1e9, 50), at(-1e9, 90))), []typeset.Rect{{X: 300, Y: 300, Width: 10, Height: 10}}},
		"all too far":       {group(at(1e9, 50), at(-1e9, 90)), nil},
	} {
		tc.group.Href = "https://example.com/"
		var got []typeset.Rect
		for _, l := range convert(t, deck(&Slide{Shapes: []*Shape{tc.group}}), office.Options{}).Pages[0].Links {
			got = append(got, l.Rect)
		}
		if !slices.Equal(got, tc.links) {
			t.Errorf("%s: links over %+v, want %+v", name, got, tc.links)
		}
	}
}

// TestShape_FarBox checks that a shape as large as PowerPoint writes one is
// drawn, and that one no box holds is left out with a warning.
func TestShape_FarBox(t *testing.T) {
	t.Parallel()
	red := css.Color{R: 1, A: 1}
	for width, drawn := range map[float64]bool{720: true, 169_000: true, 1e9: false, -10: false} {
		sh := &Shape{Name: "Band", Box: typeset.Rect{Width: width, Height: 10}, Fill: Fill{Kind: FillSolid, Color: red}}
		out := convertBuilt(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{})
		warned := false
		for _, w := range out.Warnings {
			warned = warned || w.Effect == warn.Omitted
		}
		if got := hasFill(out.Pages[0].Content, typeset.Color(red)); got != drawn || warned == drawn {
			t.Errorf("a shape %v points wide: drawn %v, warnings %+v, want it drawn: %v", width, got, out.Warnings, drawn)
		}
	}
}
