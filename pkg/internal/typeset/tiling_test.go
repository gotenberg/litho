package typeset_test

import (
	"bytes"
	"errors"
	"image/color"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// checker returns a path over r filled with a pattern of 10-point cells
// whose top-left quarter is red, the first cell's corner at (x0, y0).
func checker(r typeset.Rect, x0, y0 float64) *typeset.Path {
	return &typeset.Path{Ops: rect(r.X, r.Y, r.Width, r.Height), Fill: &typeset.Fill{Tiling: &typeset.Tiling{
		Content:   []typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 5, 5), Fill: &typeset.Fill{Color: red}}},
		Width:     10,
		Height:    10,
		XStep:     10,
		YStep:     10,
		Transform: typeset.Matrix{A: 1, D: 1, E: x0, F: y0},
	}}}
}

func TestWriteTiling_RepeatsTheCellWhereTheTransformPlacesIt(t *testing.T) {
	t.Parallel()
	page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{
		checker(typeset.Rect{X: 20, Y: 20, Width: 60, Height: 40}, 20, 20),
		// A group's transform moves the pattern with the path: the
		// pattern's matrix carries the CTM.
		&typeset.Group{Transform: typeset.Matrix{A: 2, D: 2, E: 100, F: 100}, Content: []typeset.Fragment{
			checker(typeset.Rect{Width: 40, Height: 40}, 0, 0),
		}},
		// So does a transparency group, written as a form XObject.
		&typeset.Group{Transform: typeset.Matrix{A: 1, D: 1, F: 120}, Opacity: 0.999, Transparency: &typeset.TransparencyGroup{}, Content: []typeset.Fragment{
			checker(typeset.Rect{X: 20, Width: 40, Height: 40}, 20, 0),
		}},
	}}
	doc := &typeset.Document{Pages: []*typeset.Page{page}}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	out := write(t, doc)
	img := render(t, open(t, out), 1)
	white := color.NRGBA{R: 255, G: 255, B: 255}
	for _, c := range []struct {
		x, y int
		want color.NRGBA
		what string
	}{
		{22, 22, color.NRGBA{R: 255}, "first cell"},
		{27, 22, white, "first cell's empty quarter"},
		{72, 52, color.NRGBA{R: 255}, "last cell"},
		{77, 57, white, "last cell's empty quarter"},
		{12, 12, white, "outside the path"},
		{85, 22, white, "past the path's right edge"},
		{104, 104, color.NRGBA{R: 255}, "scaled cell"},
		{114, 104, white, "scaled cell's empty quarter"},
		{124, 124, color.NRGBA{R: 255}, "scaled second cell"},
		{22, 122, color.NRGBA{R: 255}, "cell in a form"},
		{27, 127, white, "empty quarter in a form"},
		{52, 152, color.NRGBA{R: 255}, "last cell in a form"},
	} {
		if !near(img, c.x, c.y, c.want, 40) {
			t.Errorf("%s: pixel (%d, %d) = %v, want %v", c.what, c.x, c.y, img.At(c.x, c.y), c.want)
		}
	}
	if n := bytes.Count(objects(t, out), []byte("/PatternType 1")); n != 3 {
		t.Errorf("%d patterns, want one a fill", n)
	}
	if n := bytes.Count(inflated(t, out), []byte(" re")) + bytes.Count(inflated(t, out), []byte(" l\n")); n == 0 {
		t.Error("no cell content written")
	}
}

func TestWriteTiling_PaintsTheCellOnceForEveryTile(t *testing.T) {
	t.Parallel()
	small := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{checker(typeset.Rect{Width: 20, Height: 20}, 0, 0)}}
	large := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{checker(typeset.Rect{Width: 200, Height: 200}, 0, 0)}}
	a := write(t, &typeset.Document{Pages: []*typeset.Page{small}})
	b := write(t, &typeset.Document{Pages: []*typeset.Page{large}})
	// The two files differ by the digits of the path's corners alone.
	if len(b) > len(a)+16 {
		t.Errorf("400 tiles write %d bytes, 4 tiles %d", len(b), len(a))
	}
}

// TestWriteTiling_WritesADrawnCellOnce checks that the fills of one
// [typeset.Tiling.Key] draw and write their cell once, wherever they place it
// and on every page, as a form of the whole file, that one less than opaque or
// blended is a transparency group, whose overlaps fade as one, and that what a
// cell draws is checked.
func TestWriteTiling_WritesADrawnCellOnce(t *testing.T) {
	t.Parallel()
	drawn := 0
	c := red
	// fill returns a square of 20 at x of a cell whose left half is red over
	// blue, the cell twice its size.
	fill := func(x float64, key any) *typeset.Path {
		return &typeset.Path{Ops: rect(x, 0, 20, 20), Fill: &typeset.Fill{Tiling: &typeset.Tiling{
			Width: 10, Height: 10, XStep: 10, YStep: 10, Transform: typeset.Matrix{A: 2, D: 2, E: x}, Key: key,
			Draw: func(int) typeset.Cell {
				drawn++
				return typeset.Cell{Content: []typeset.Fragment{
					&typeset.Path{Ops: rect(0, 0, 10, 10), Fill: &typeset.Fill{Color: blue}},
					&typeset.Path{Ops: rect(0, 0, 5, 10), Fill: &typeset.Fill{Color: c}},
				}}
			},
		}}}
	}
	half := func(f typeset.Fragment) typeset.Fragment {
		return &typeset.Group{Opacity: 0.5, Content: []typeset.Fragment{f}}
	}
	even := fill(80, "a")
	even.Ops = append(even.Ops, rect(80, 0, 5, 20)...)
	even.Fill.Rule = typeset.EvenOdd
	page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{
		fill(0, "a"), fill(20, "a"), half(fill(40, "a")), half(fill(60, "a")), even, fill(100, "b"),
		&typeset.Group{Transform: typeset.Translate(0, 100), Content: []typeset.Fragment{fill(0, "a")}},
		&typeset.Path{Ops: rect(20, 100, 20, 20), Fill: &typeset.Fill{Color: blue}},
		&typeset.Group{Transform: typeset.Translate(0, 100), Blend: typeset.BlendMultiply, Content: []typeset.Fragment{fill(20, "a"), fill(40, "a")}},
	}}
	doc := &typeset.Document{Pages: []*typeset.Page{page, {Width: 200, Height: 200, Content: []typeset.Fragment{fill(0, "a"), half(fill(20, "a"))}}}}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	out := write(t, doc)
	if n := bytes.Count(objects(t, out), []byte("/Form")); n != 3 || drawn != 3 {
		t.Errorf("%d forms of cells drawn %d times, want one opaque and one group of a, and one of b", n, drawn)
	}
	if bytes.Contains(objects(t, out), []byte("/Fm4 ")) {
		t.Error("a page names a form again for each fill, want three names")
	}
	img := render(t, open(t, out), 1)
	for _, p := range []struct {
		x, y int
		want color.NRGBA
	}{
		{5, 10, color.NRGBA{R: 255}}, {15, 10, color.NRGBA{B: 255}}, {25, 10, color.NRGBA{R: 255}},
		{45, 10, color.NRGBA{R: 255, G: 128, B: 128}}, {55, 10, color.NRGBA{R: 128, G: 128, B: 255}}, {65, 10, color.NRGBA{R: 255, G: 128, B: 128}},
		{82, 10, color.NRGBA{R: 255, G: 255, B: 255}}, {87, 10, color.NRGBA{R: 255}}, {105, 10, color.NRGBA{R: 255}},
		{5, 110, color.NRGBA{R: 255}}, {25, 110, color.NRGBA{}}, {35, 110, color.NRGBA{B: 255}},
		// On the paper, whose white leaves the cell's own colors: the red over
		// the blue one, not times it.
		{45, 110, color.NRGBA{R: 255}}, {55, 110, color.NRGBA{B: 255}},
	} {
		if !near(img, p.x, p.y, p.want, 2) {
			t.Errorf("pixel (%d, %d) = %v, want %v", p.x, p.y, img.At(p.x, p.y), p.want)
		}
	}
	c.R = 2
	if err := typeset.Write(t.Context(), doc, io.Discard, typeset.Options{}); !errors.Is(err, typeset.ErrInvalidColor) {
		t.Errorf("a cell of a color out of range: %v", err)
	}
}

// TestWriteTiling_FillsWithTheShadingOfACell checks a cell that comes down to a
// shading: the file holds no form for it, the shading fills each path from the
// coordinates of the cell, as opaque as the path, and the warning of a cell is
// added to those of the document once.
func TestWriteTiling_FillsWithTheShadingOfACell(t *testing.T) {
	t.Parallel()
	var held []int
	fill := func(x float64, key int) *typeset.Path {
		return &typeset.Path{Ops: rect(x, 0, 20, 20), Fill: &typeset.Fill{Tiling: &typeset.Tiling{
			Width: 10, Height: 10, XStep: 10, YStep: 10, Transform: typeset.Matrix{A: 2, D: 2, E: x}, Key: key,
			Draw: func(n int) typeset.Cell {
				held = append(held, n)
				if n < 2 {
					return typeset.Cell{Content: []typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 10, 10), Fill: &typeset.Fill{Color: blue}}}}
				}
				// Red up to the middle of the cell, blue from there on.
				return typeset.Cell{Near: "near", Shading: &typeset.Shading{To: typeset.Point{X: 10}, Stops: []typeset.ColorStop{
					{Color: red}, {Offset: 0.5, Color: red}, {Offset: 0.5, Color: blue}, {Offset: 1, Color: blue},
				}}}
			},
		}}}
	}
	page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{
		fill(0, 0), fill(20, 1), fill(40, 2), &typeset.Group{Opacity: 0.5, Content: []typeset.Fragment{fill(60, 3)}}, fill(80, 0),
	}}
	s, err := typeset.NewStream(t.Context(), typeset.Options{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Page(t.Context(), page); err != nil {
		t.Fatal(err)
	}
	tail := &typeset.Document{Warnings: []typeset.Warning{{Code: warn.ContentUnsupported, Effect: warn.Omitted, Message: "first"}}}
	var buf bytes.Buffer
	if err := s.Close(t.Context(), tail, &buf); err != nil {
		t.Fatal(err)
	}
	if want := []int{0, 1, 2, 2}; !slices.Equal(held, want) {
		t.Errorf("cells drawn for a file that holds %v others, want %v", held, want)
	}
	if n := bytes.Count(objects(t, buf.Bytes()), []byte("/Form")); n != 2 {
		t.Errorf("%d forms, want those of the first two cells", n)
	}
	if want := (typeset.Warning{Code: warn.LimitReached, Effect: warn.Approximated, Message: "near"}); len(tail.Warnings) != 2 || tail.Warnings[1] != want {
		t.Errorf("warnings %+v, want %+v after the first", tail.Warnings, want)
	}
	img := render(t, open(t, buf.Bytes()), 1)
	for x, want := range map[int]color.NRGBA{
		5: {B: 255}, 45: {R: 255}, 55: {B: 255}, 65: {R: 255, G: 128, B: 128}, 75: {R: 128, G: 128, B: 255}, 85: {B: 255},
	} {
		if !near(img, x, 10, want, 2) {
			t.Errorf("pixel %d = %v, want %v", x, img.At(x, 10), want)
		}
	}
	bad := fill(0, 0)
	bad.Fill.Tiling.Draw = func(int) typeset.Cell {
		return typeset.Cell{Shading: &typeset.Shading{To: typeset.Point{X: 10}, Stops: []typeset.ColorStop{{Color: typeset.Color{R: 2, A: 1}}, {Offset: 1, Color: blue}}}}
	}
	if err := typeset.Write(t.Context(), &typeset.Document{Pages: []*typeset.Page{{Width: 20, Height: 20, Content: []typeset.Fragment{bad}}}}, io.Discard, typeset.Options{}); !errors.Is(err, typeset.ErrInvalidColor) {
		t.Errorf("a shading of a color out of range: %v", err)
	}
}

// TestWriteTiling_CountsItsCells checks that what the cells of patterns and of
// drawn cells cost the memory budget is given back with the file, and that the
// file identifier depends on what they hold.
func TestWriteTiling_CountsItsCells(t *testing.T) {
	t.Parallel()
	id := regexp.MustCompile(`/ID ?\[[^\]]*\]`)
	for name, fill := range map[string]func([]typeset.Fragment) *typeset.Tiling{
		"pattern": func(cell []typeset.Fragment) *typeset.Tiling { return &typeset.Tiling{Content: cell} },
		"cell": func(cell []typeset.Fragment) *typeset.Tiling {
			return &typeset.Tiling{Key: 1, Draw: func(int) typeset.Cell { return typeset.Cell{Content: cell} }}
		},
	} {
		ids := map[string]bool{}
		for _, c := range []typeset.Color{red, blue} {
			ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
			defer done()
			tl := fill([]typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 10, 10), Fill: &typeset.Fill{Color: c}}})
			tl.Width, tl.Height, tl.XStep, tl.YStep = 10, 10, 10, 10
			doc := &typeset.Document{Pages: []*typeset.Page{{Width: 20, Height: 20, Content: []typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 20, 20), Fill: &typeset.Fill{Tiling: tl}}}}}}
			var buf bytes.Buffer
			if err := typeset.Write(ctx, doc, &buf, typeset.Options{}); err != nil {
				t.Fatal(err)
			}
			if n := mem.Held(); n != 0 {
				t.Errorf("%s: the budget still holds %d bytes of a file written", name, n)
			}
			ids[string(id.Find(buf.Bytes()))] = true
		}
		if len(ids) != 2 || ids[""] {
			t.Errorf("%s: the identifiers %v of files of two colors", name, ids)
		}
	}
}

func TestValidate_RefusesABadTiling(t *testing.T) {
	t.Parallel()
	elem := &typeset.StructElem{Role: "Figure"}
	for name, mod := range map[string]func(*typeset.Path){
		"zero step":          func(p *typeset.Path) { p.Fill.Tiling.XStep = 0 },
		"negative height":    func(p *typeset.Path) { p.Fill.Tiling.Height = -1 },
		"singular transform": func(p *typeset.Path) { p.Fill.Tiling.Transform = typeset.Matrix{A: 1} },
		"shading too": func(p *typeset.Path) {
			p.Fill.Shading = &typeset.Shading{To: typeset.Point{X: 1}, Stops: []typeset.ColorStop{{Color: red}, {Offset: 1, Color: blue}}}
		},
		"tagged content": func(p *typeset.Path) {
			p.Fill.Tiling.Content[0].(*typeset.Path).Parent = elem
		},
		"bad content": func(p *typeset.Path) {
			p.Fill.Tiling.Content[0].(*typeset.Path).Fill.Color = typeset.Color{R: 2, A: 1}
		},
	} {
		p := checker(typeset.Rect{Width: 20, Height: 20}, 0, 0)
		mod(p)
		doc := &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 100, Content: []typeset.Fragment{p}}}, Structure: &typeset.StructElem{Role: "Document", Kids: []*typeset.StructElem{elem}}}
		err := doc.Validate(t.Context())
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !errors.Is(err, typeset.ErrInvalidPath) && !errors.Is(err, typeset.ErrInvalidGroup) && !errors.Is(err, typeset.ErrInvalidColor) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCountGlyphs_CountsPatternCells(t *testing.T) {
	t.Parallel()
	face := buildFace("F", 1)
	p := checker(typeset.Rect{Width: 20, Height: 20}, 0, 0)
	p.Fill.Tiling.Content = append(p.Fill.Tiling.Content, run(t, face, 4, typeset.Point{Y: 4}, "ab"))
	if n := typeset.CountGlyphs(&typeset.Page{Content: []typeset.Fragment{p}}); n != 2 {
		t.Errorf("CountGlyphs = %d, want the 2 of the cell", n)
	}
}

// TestWriteTiling_CellSaysNoTransparencyState fills a purple square with a
// green picture under the Multiply blend mode, one cell covering the fill.
// ISO 32000-1, 11.6.7 starts a pattern cell's blend mode, soft mask and
// alpha constant at their defaults, so the cell's stream sets none of them:
// a reader that runs a lone cell in the painting state then keeps the
// fill's blend mode, and the picture multiplies over the purple.
func TestWriteTiling_CellSaysNoTransparencyState(t *testing.T) {
	t.Parallel()
	green := typeset.Color{G: 1, A: 1}
	cell := &typeset.Tiling{
		Content: []typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 100, 100), Fill: &typeset.Fill{Color: green}}},
		Width:   100, Height: 100, XStep: 100, YStep: 100,
		Transform: typeset.Matrix{A: 1, D: 1},
	}
	page := &typeset.Page{Width: 100, Height: 100, Content: []typeset.Fragment{
		&typeset.Path{Ops: rect(0, 0, 100, 100), Fill: &typeset.Fill{Color: typeset.Color{R: 0.5, G: 0.2, B: 0.9, A: 1}}},
		&typeset.Group{Transform: typeset.Matrix{A: 1, D: 1}, Blend: typeset.BlendMultiply, Content: []typeset.Fragment{
			&typeset.Path{Ops: rect(0, 0, 100, 100), Fill: &typeset.Fill{Tiling: cell}},
		}},
	}}
	doc := &typeset.Document{Pages: []*typeset.Page{page}}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	out := write(t, doc)
	streams := inflated(t, out)
	if !bytes.Contains(streams, []byte("/Pattern cs")) {
		t.Fatal("no pattern fill written")
	}
	if !bytes.Contains(streams, []byte("0 1 0 rg")) {
		t.Fatal("no cell content written")
	}
	if bytes.Contains(streams, []byte(" gs\n0 1 0 rg")) {
		t.Error("the cell's stream sets a graphics state before its content")
	}
	img := render(t, open(t, out), 1)
	if want := (color.NRGBA{R: 0, G: 51, B: 0}); !near(img, 50, 50, want, 3) {
		t.Errorf("pixel (50, 50) = %v, want the green multiplied over the purple, %v", img.At(50, 50), want)
	}
}

// TestWriteTiling_StepsBySomethingAtAnySize writes a pattern whose cell is
// smaller than the precision of its steps: its steps stay non-zero (ISO
// 32000-1, 8.7.3.3, Table 75).
func TestWriteTiling_StepsBySomethingAtAnySize(t *testing.T) {
	t.Parallel()
	tiny := &typeset.Path{Ops: rect(0, 0, 100, 100), Fill: &typeset.Fill{Tiling: &typeset.Tiling{
		Content: []typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 5e-8, 5e-8), Fill: &typeset.Fill{Color: red}}},
		Width:   1e-7, Height: 1e-7, XStep: 1e-7, YStep: 1e-7,
	}}}
	doc := &typeset.Document{Pages: []*typeset.Page{{Width: 200, Height: 200, Content: []typeset.Fragment{tiny}}}}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	out := write(t, doc)
	steps := regexp.MustCompile(`/[XY]Step ([-+0-9.eE]+)`).FindAllSubmatch(objects(t, out), -1)
	if len(steps) != 2 {
		t.Fatalf("%d steps written, want 2", len(steps))
	}
	for _, m := range steps {
		if v, err := strconv.ParseFloat(string(m[1]), 64); err != nil || v <= 0 {
			t.Errorf("step %s, want a positive number", m[1])
		}
	}
}

// TestTilingCells counts the cells a fill asks a viewer for: its area over
// a cell's in the space the pattern's transform maps the cells to, and
// +Inf for cells or a transform of no area.
func TestTilingCells(t *testing.T) {
	cell := func(step float64, m typeset.Matrix) *typeset.Tiling {
		return &typeset.Tiling{XStep: step, YStep: step, Transform: m}
	}
	for _, tc := range []struct {
		name string
		t    *typeset.Tiling
		w, h float64
		want float64
	}{
		{"unit cells", cell(1, typeset.Identity), 10, 20, 200},
		{"scaled", cell(1, typeset.Matrix{A: 2, D: 5}), 10, 20, 20},
		{"tiny", cell(1e-6, typeset.Identity), 100, 100, 1e16},
		{"no step", cell(0, typeset.Identity), 1, 1, math.Inf(1)},
		{"flat transform", cell(1, typeset.Matrix{A: 1}), 1, 1, math.Inf(1)},
	} {
		if got := typeset.TilingCells(tc.t, tc.w, tc.h); math.Abs(got-tc.want) > 1e-9*tc.want && got != tc.want {
			t.Errorf("%s: %v cells, want %v", tc.name, got, tc.want)
		}
	}
}
