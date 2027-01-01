package shape

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func TestPresetDash(t *testing.T) {
	tests := []struct {
		name  string
		width float64
		want  []float64
	}{
		{"dot", 2, []float64{2, 6}},
		{"lgDashDotDot", 1, []float64{8, 3, 1, 3, 1, 3}},
		{"sysDash", 3, []float64{9, 3}},
		{"dash", 0, []float64{4, 3}},
		{"solid", 1, nil},
		{"nonsense", 1, nil},
	}
	for _, tt := range tests {
		got := PresetDash(tt.name, tt.width)
		if len(got) != len(tt.want) {
			t.Fatalf("%s: %v, want %v", tt.name, got, tt.want)
		}
		for i := range got {
			if math.Abs(got[i]-tt.want[i]) > 1e-9 {
				t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
			}
		}
	}
}

// line returns a horizontal line from (0, 0) to (100, 0).
func line() []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 0, Y: 0}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 100, Y: 0}}},
	}
}

// TestStroke_Arrowheads checks a triangle at the end of a 2 pt line: the
// tip at the end, the base 6 pt back and 6 pt wide (medium: 3 line
// widths), the line stopping a fifteenth of the width short of the base;
// and a diamond centred on the start, the line stopping short of its
// centre.
func TestStroke_Arrowheads(t *testing.T) {
	frags := Stroke(t.Context(), line(), Line{
		Width: 2, Color: typeset.Color{A: 1},
		Head: Arrowhead{Kind: ArrowDiamond}, Tail: Arrowhead{Kind: ArrowTriangle},
	})
	if len(frags) != 3 {
		t.Fatalf("%d fragments", len(frags))
	}
	body := frags[0].(*typeset.Path)
	if got := body.Ops[1].P[0].X; math.Abs(got-(94+0.4)) > 1e-9 {
		t.Errorf("the line ends at %g, want 94.4", got)
	}
	if got := body.Ops[0].P[0].X; math.Abs(got-(3-0.4)) > 1e-9 {
		t.Errorf("the line starts at %g, want 2.6", got)
	}
	tri := frags[2].(*typeset.Path)
	want := []typeset.Point{{X: 100, Y: 0}, {X: 94, Y: 3}, {X: 94, Y: -3}}
	for i, w := range want {
		if p := tri.Ops[i].P[0]; math.Abs(p.X-w.X) > 1e-9 || math.Abs(p.Y-w.Y) > 1e-9 {
			t.Errorf("triangle point %d: %v, want %v", i, p, w)
		}
	}
	dia := frags[1].(*typeset.Path)
	if p := dia.Ops[0].P[0]; math.Abs(p.X+3) > 1e-9 {
		t.Errorf("the diamond's tip %v, want 3 pt past the start", p)
	}
	// A thin line's arrowhead is sized from 0.7 mm.
	thin := Stroke(t.Context(), line(), Line{Width: 0.5, Tail: Arrowhead{Kind: ArrowTriangle, Width: ArrowLarge, Length: ArrowSmall}})
	tri = thin[1].(*typeset.Path)
	base := 70.0 * 72 / 2540
	if p := tri.Ops[1].P[0]; math.Abs(p.X-(100-2*base)) > 1e-9 || math.Abs(p.Y-2.5*base) > 1e-9 {
		t.Errorf("thin triangle %v", p)
	}
	// A closed outline has none.
	closed := append(line(), typeset.PathOp{Kind: typeset.ClosePath})
	if got := Stroke(t.Context(), closed, Line{Width: 1, Tail: Arrowhead{Kind: ArrowOval}}); len(got) != 1 {
		t.Errorf("closed outline: %d fragments", len(got))
	}
	if Stroke(t.Context(), line(), Line{}) != nil {
		t.Error("a zero width stroked")
	}
}

// TestStroke_ArrowheadsPastTheLine checks a line shorter than its arrowheads:
// each arrowhead is drawn at its own end, whatever the other covers, and the
// line stays between its ends, or is gone when they cover it.
//
// # Corpus evidence
//
//   - probe, pptx: the pinned image's PDF draws both arrowheads of 4 pt lines 5
//     and 12 pt long under triangles of 20 pt, and nothing past them.
func TestStroke_ArrowheadsPastTheLine(t *testing.T) {
	t.Parallel()
	pt := func(x, y float64) [3]typeset.Point { return [3]typeset.Point{{X: x, Y: y}} }
	short := []typeset.PathOp{{Kind: typeset.MoveTo, P: pt(0, 0)}, {Kind: typeset.LineTo, P: pt(5, 0)}}
	bent := []typeset.PathOp{{Kind: typeset.MoveTo, P: pt(-50, 0)}, {Kind: typeset.LineTo, P: pt(0, 0)}, {Kind: typeset.LineTo, P: pt(0, 5)}}
	curved := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: pt(0, 0)},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: 1}, {X: 4}, {X: 5}}},
	}
	big := func(k ArrowKind) Arrowhead { return Arrowhead{Kind: k, Width: ArrowLarge, Length: ArrowLarge} }
	for _, tc := range []struct {
		name string
		ops  []typeset.PathOp
		line Line
		// tips are the arrowheads' tips; body is whether a line is left, and
		// end its last point.
		tips []typeset.Point
		body bool
		end  typeset.Point
	}{
		{"one arrowhead", short, Line{Width: 4, Tail: big(ArrowTriangle)}, []typeset.Point{{X: 5}}, false, typeset.Point{}},
		{"two arrowheads", short, Line{Width: 4, Head: big(ArrowTriangle), Tail: big(ArrowTriangle)}, []typeset.Point{{}, {X: 5}}, false, typeset.Point{}},
		{"the bands of a line", short, Line{Width: 4, Compound: CompoundDouble, Head: big(ArrowOpen), Tail: big(ArrowOpen)}, []typeset.Point{{}, {X: 5}}, false, typeset.Point{}},
		{"a last segment", bent, Line{Width: 4, Tail: big(ArrowTriangle)}, []typeset.Point{{Y: 5}}, true, typeset.Point{}},
		{"a curve", curved, Line{Width: 4, Tail: big(ArrowTriangle)}, []typeset.Point{{X: 5}}, true, typeset.Point{}},
	} {
		tc.line.Color = typeset.Color{A: 1}
		frags := Stroke(t.Context(), tc.ops, tc.line)
		if tc.body {
			ops := frags[0].(*typeset.Path).Ops
			if end := pathEnd(ops[len(ops)-1]); math.Abs(end.X-tc.end.X) > 1e-9 || math.Abs(end.Y-tc.end.Y) > 1e-9 {
				t.Errorf("%s: the line ends at %v, want %v", tc.name, end, tc.end)
			}
			frags = frags[1:]
		}
		if len(frags) != len(tc.tips) {
			t.Errorf("%s: %d arrowheads, want %d", tc.name, len(frags), len(tc.tips))
			continue
		}
		for i, want := range tc.tips {
			if p := frags[i].(*typeset.Path); p.Fill == nil || p.Ops[0].P[0] != want {
				t.Errorf("%s: arrowhead %d at %v, want %v", tc.name, i, p.Ops[0].P[0], want)
			}
		}
	}
	// A line of no length keeps the dot its caps draw.
	if got := Stroke(t.Context(), []typeset.PathOp{short[0], {Kind: typeset.LineTo, P: pt(0, 0)}}, Line{Width: 4, Cap: typeset.RoundCap, Tail: big(ArrowOval)}); len(got) != 1 {
		t.Errorf("a line of no length: %d fragments, want 1", len(got))
	}
}

func TestFill_Gradient(t *testing.T) {
	box := typeset.Rect{X: 0, Y: 0, Width: 200, Height: 100}
	stops := []typeset.ColorStop{{Offset: 0.8, Color: typeset.Color{B: 1, A: 1}}, {Offset: 0.2, Color: typeset.Color{R: 1, A: 1}}}
	f := Fill(typeset.RectOps(box), box, Paint{Kind: PaintGradient, Stops: stops, Angle: 90})
	sh := f[0].(*typeset.Path).Fill.Shading
	if sh.Kind != typeset.Axial || math.Abs(sh.From.X-100) > 1e-9 || math.Abs(sh.From.Y) > 1e-9 || math.Abs(sh.To.Y-100) > 1e-9 {
		t.Errorf("axial %v to %v", sh.From, sh.To)
	}
	if len(sh.Stops) != 4 || sh.Stops[0].Offset != 0 || sh.Stops[0].Color.R != 1 || sh.Stops[3].Offset != 1 || sh.Stops[3].Color.B != 1 {
		t.Errorf("stops %v", sh.Stops)
	}
	// At 0 degrees the axis spans the width.
	sh = Fill(typeset.RectOps(box), box, Paint{Kind: PaintGradient, Stops: stops})[0].(*typeset.Path).Fill.Shading
	if sh.From != (typeset.Point{X: 0, Y: 50}) || sh.To != (typeset.Point{X: 200, Y: 50}) {
		t.Errorf("0 degrees: %v to %v", sh.From, sh.To)
	}
	sh = Fill(typeset.RectOps(box), box, Paint{Kind: PaintGradient, Stops: stops, Radial: true})[0].(*typeset.Path).Fill.Shading
	if sh.Kind != typeset.Radial || sh.Transform.E != 100 || sh.Transform.F != 50 {
		t.Errorf("radial %+v", sh)
	}
	// The ellipses keep their size about another centre; the circle goes
	// through the corners of its tile rectangle, of the box for none.
	for name, tt := range map[string]struct {
		p    Paint
		want typeset.Matrix
	}{
		"ellipse off the middle": {Paint{Radial: true, Off: [2]float64{-0.5, 1}}, typeset.Matrix{A: box.Width / math.Sqrt2, D: box.Height / math.Sqrt2, E: box.X + box.Width/4, F: box.Y + box.Height}},
		"circle":                 {Paint{Radial: true, Circle: true, Off: [2]float64{1, 1}}, typeset.Matrix{A: math.Hypot(box.Width, box.Height) / 2, D: math.Hypot(box.Width, box.Height) / 2, E: 100, F: 50}},
		"circle of a tile":       {Paint{Radial: true, Circle: true, Tile: [4]float64{-1, -1, 0, 0}}, typeset.Matrix{A: math.Hypot(box.Width, box.Height), D: math.Hypot(box.Width, box.Height), E: box.X, F: box.Y}},
		"circle of no tile":      {Paint{Radial: true, Circle: true, Tile: [4]float64{0.5, 0, 0.5, 0}}, typeset.Matrix{A: math.Hypot(box.Width, box.Height) / 2, D: math.Hypot(box.Width, box.Height) / 2, E: 100, F: 50}},
	} {
		tt.p.Kind, tt.p.Stops = PaintGradient, stops
		m := Fill(typeset.RectOps(box), box, tt.p)[0].(*typeset.Path).Fill.Shading.Transform
		if math.Abs(m.A-tt.want.A) > 1e-9 || math.Abs(m.D-tt.want.D) > 1e-9 || math.Abs(m.E-tt.want.E) > 1e-9 || math.Abs(m.F-tt.want.F) > 1e-9 {
			t.Errorf("%s: %+v, want %+v", name, m, tt.want)
		}
	}
	// A box without a length along the gradient: the first stop, flat.
	flat := Fill(typeset.RectOps(box), typeset.Rect{Height: 10}, Paint{Kind: PaintGradient, Stops: stops})
	if p := flat[0].(*typeset.Path); p.Fill.Shading != nil || p.Fill.Color.R != 1 {
		t.Errorf("flat %+v", p.Fill)
	}
}

func TestFill_Kinds(t *testing.T) {
	box := typeset.Rect{Width: 60, Height: 30}
	ops := typeset.RectOps(box)
	if f := Fill(ops, box, Paint{Kind: PaintSolid, Color: typeset.Color{G: 1, A: 1}}); len(f) != 1 || f[0].(*typeset.Path).Fill.Rule != FillRule {
		t.Errorf("solid %v", f)
	}
	if f := Fill(line(), box, Paint{Kind: PaintSolid}); f != nil {
		t.Errorf("a line filled: %v", f)
	}
	if f := Fill(ops, box, Paint{Kind: PaintNone}); f != nil {
		t.Errorf("none %v", f)
	}
	// The writer refuses a paint that is transparent throughout.
	clear := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1}}, {Offset: 1, Color: typeset.Color{B: 1}}}
	for _, p := range []Paint{
		{Kind: PaintSolid, Color: typeset.Color{R: 1}},
		{Kind: PaintGradient, Stops: clear},
		{Kind: PaintGradient, Stops: clear, Rect: true},
	} {
		if f := Fill(ops, box, p); f != nil {
			t.Errorf("a transparent paint of kind %d filled: %v", p.Kind, f)
		}
	}
	half := []typeset.ColorStop{clear[0], {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}
	if f := Fill(ops, typeset.Rect{Width: 60}, Paint{Kind: PaintGradient, Stops: half, Angle: 90}); f != nil {
		t.Errorf("a gradient of no length from a transparent stop: %v", f)
	}
	src := &typeset.ImageSource{}
	pic := Fill(ops, box, Paint{Kind: PaintPicture, Picture: src})[0].(*typeset.Group)
	if pic.Clip == nil || len(pic.Content) != 1 {
		t.Errorf("picture %+v", pic)
	}
	tiled := Fill(ops, box, Paint{Kind: PaintPicture, Picture: src, TileWidth: 20, TileHeight: 20})[0].(*typeset.Group)
	if len(tiled.Content) != 6 {
		t.Errorf("%d tiles, want 6", len(tiled.Content))
	}
	ink, paper := typeset.Color{A: 1}, typeset.Color{R: 1, G: 1, B: 1, A: 1}
	lines := Fill(ops, box, Paint{Kind: PaintPattern, Pattern: "horz", Color: ink, Background: paper})
	g, ok := lines[1].(*typeset.Group)
	if len(lines) != 2 || !ok || g.Clip == nil || g.Content[0].(*typeset.Path).Stroke == nil {
		t.Fatalf("horz pattern %v", lines)
	}
	if n := len(g.Content[0].(*typeset.Path).Ops); n != 2*5 {
		t.Errorf("horz: %d ops, want 5 lines 6 pt apart", n)
	}
	blend := Fill(ops, box, Paint{Kind: PaintPattern, Pattern: "pct25", Color: ink, Background: paper})
	if g := blend[1].(*typeset.Group); g.Opacity != 0.25 {
		t.Errorf("pct25 opacity %g", g.Opacity)
	}
	// A transparent background or foreground paints nothing.
	if clear := Fill(ops, box, Paint{Kind: PaintPattern, Pattern: "horz", Color: ink}); len(clear) != 1 {
		t.Errorf("transparent background: %d fragments, want the lines alone", len(clear))
	}
	if clear := Fill(ops, box, Paint{Kind: PaintPattern, Pattern: "horz", Background: paper}); len(clear) != 1 {
		t.Errorf("transparent foreground: %d fragments, want the background alone", len(clear))
	}
}

// TestFill_Fade checks that a fill under a gradient of opacities is a group
// masked by that gradient in gray, over all the outline covers.
func TestFill_Fade(t *testing.T) {
	box := typeset.Rect{Width: 60, Height: 30}
	ops := typeset.RectOps(typeset.Rect{X: -10, Width: 60, Height: 30})
	fade := &Paint{Kind: PaintGradient, Stops: []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.25}}, {Offset: 1, Color: typeset.Color{}}}}
	f := Fill(ops, box, Paint{Kind: PaintSolid, Color: typeset.Color{G: 1, A: 1}, Fade: fade})
	if len(f) != 1 {
		t.Fatalf("%d fragments, want the faded fill", len(f))
	}
	g, ok := f[0].(*typeset.Group)
	if !ok || g.Transparency == nil || g.Transparency.Mask == nil || g.Transparency.Mask.Kind != typeset.MaskLuminosity {
		t.Fatalf("%+v, want a group under a luminosity mask", f[0])
	}
	if p := g.Content[0].(*typeset.Path); p.Fill.Color != (typeset.Color{G: 1, A: 1}) {
		t.Errorf("content %+v, want the solid fill", p.Fill)
	}
	m := g.Transparency.Mask.Content[0].(*typeset.Path)
	if area, _ := typeset.OpsBounds(m.Ops); area.X != -10 || area.Width != 60 {
		t.Errorf("the mask covers %+v, want the outline", area)
	}
	gray := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 0.25, G: 0.25, B: 0.25, A: 1}}, {Offset: 1, Color: typeset.Color{A: 1}}}
	if sh := m.Fill.Shading; !slices.Equal(sh.Stops, gray) || sh.From.X != 0 || sh.To.X != 60 {
		t.Errorf("mask %+v, want the opacities in gray across the box", sh)
	}
	if fade.Stops[0].Color.R != 1 {
		t.Error("the fade's own stops changed")
	}
	if f := Faded(ops, box, *fade, nil); f != nil {
		t.Errorf("nothing faded: %v", f)
	}
}

func TestShade(t *testing.T) {
	c := typeset.Color{R: 0.5, G: 0.5, B: 0.5, A: 1}
	tests := []struct {
		m    FillMode
		want float64
	}{{FillDarken, 0.3}, {FillDarkenLess, 0.4}, {FillLighten, 0.7}, {FillLightenLess, 0.6}, {FillNorm, 0.5}}
	for _, tt := range tests {
		if got := Shade(c, tt.m); math.Abs(got.R-tt.want) > 1e-9 || got.A != 1 {
			t.Errorf("%d: %v", tt.m, got)
		}
	}
}

func TestSplitOpen(t *testing.T) {
	ops := slices.Concat(typeset.RectOps(typeset.Rect{Width: 1, Height: 1}), line())
	got := splitOpen(Path{Ops: ops, Fill: true, Stroke: true})
	if len(got) != 2 || len(got[0].Ops) != 5 || got[0].Stroke || got[1].Fill || len(got[1].Ops) != 7 {
		t.Errorf("%+v", got)
	}
}

// TestFill_FarFromOrigin fills a box so far from the origin that adding a
// tile or a pattern's pitch to its coordinates leaves them unchanged: the
// tiles and the lines stop where a step does not move, instead of looping
// for ever.
func TestFill_FarFromOrigin(t *testing.T) {
	box := typeset.Rect{X: 1e18, Y: 1e18, Width: 1000, Height: 1000}
	ink, paper := typeset.Color{A: 1}, typeset.Color{R: 1, G: 1, B: 1, A: 1}
	paints := map[string]Paint{
		"tiled picture": {Kind: PaintPicture, Picture: &typeset.ImageSource{}, TileWidth: 20, TileHeight: 20},
		"horz":          {Kind: PaintPattern, Pattern: "horz", Color: ink, Background: paper},
		"diagCross":     {Kind: PaintPattern, Pattern: "diagCross", Color: ink, Background: paper},
	}
	for name, p := range paints {
		done := make(chan []typeset.Fragment, 1)
		go func() { done <- Fill(typeset.RectOps(box), box, p) }()
		select {
		case f := <-done:
			if len(f) == 0 {
				t.Errorf("%s: nothing painted", name)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: Fill did not return", name)
		}
	}
}

// TestFill_RectGradient checks a rectangle path gradient: four triangles
// from the box's centre, each shaded from the centre to its edge, under
// the shape's clip.
func TestFill_RectGradient(t *testing.T) {
	box := typeset.Rect{X: 10, Y: 20, Width: 100, Height: 50}
	ops := Paths(t.Context(), nil, box)[0].Ops
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}
	frags := Fill(ops, box, Paint{Kind: PaintGradient, Stops: stops, Rect: true})
	g, ok := frags[0].(*typeset.Group)
	if len(frags) != 1 || !ok || g.Clip == nil || len(g.Content) != 4 {
		t.Fatalf("%+v", frags)
	}
	top := g.Content[0].(*typeset.Path).Fill.Shading
	if top.From != (typeset.Point{X: 60, Y: 45}) || top.To != (typeset.Point{X: 60, Y: 20}) {
		t.Errorf("top triangle shades %v to %v, want the centre to the top edge", top.From, top.To)
	}
	// From the bottom left corner two triangles are left, one shaded up and
	// one to the right.
	g = Fill(ops, box, Paint{Kind: PaintGradient, Stops: stops, Rect: true, Off: [2]float64{-1, 1}})[0].(*typeset.Group)
	corner := typeset.Point{X: 10, Y: 70}
	if len(g.Content) != 2 {
		t.Fatalf("%d triangles from a corner, want 2", len(g.Content))
	}
	for i, to := range []typeset.Point{{X: 10, Y: 20}, {X: 110, Y: 70}} {
		if sh := g.Content[i].(*typeset.Path).Fill.Shading; sh.From != corner || sh.To != to {
			t.Errorf("triangle %d shades %v to %v, want %v to %v", i, sh.From, sh.To, corner, to)
		}
	}
}

// TestGradientStroke checks that a gradient line fills its stroke's
// outline with the gradient: a 4-point line along x has an outline 4
// points tall.
func TestGradientStroke(t *testing.T) {
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 0, Y: 10}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 100, Y: 10}}}}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}
	frags := GradientStroke(t.Context(), ops, Line{Width: 4}, Paint{Kind: PaintGradient, Stops: stops}, typeset.Rect{Width: 100, Height: 20})
	if len(frags) != 1 {
		t.Fatalf("%d fragments", len(frags))
	}
	p := frags[0].(*typeset.Path)
	if p.Fill == nil || p.Fill.Shading == nil || p.Stroke != nil {
		t.Fatalf("not a shaded fill: %+v", p)
	}
	y0, y1 := math.Inf(1), math.Inf(-1)
	for _, op := range p.Ops {
		if op.Kind != typeset.ClosePath {
			y0, y1 = math.Min(y0, op.P[0].Y), math.Max(y1, op.P[0].Y)
		}
	}
	if math.Abs(y0-8) > 1e-6 || math.Abs(y1-12) > 1e-6 {
		t.Errorf("outline spans y %v..%v, want 8..12", y0, y1)
	}
	if GradientStroke(t.Context(), ops, Line{}, Paint{}, typeset.Rect{}) != nil {
		t.Error("a line of no width painted")
	}
}

// TestFill_GradientAxis checks the axis of a linear gradient scaled to its
// box, and of one that does not follow the turn of its box.
func TestFill_GradientAxis(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{X: 10, Y: 20, Width: 90, Height: 50}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}
	for _, tc := range []struct {
		name string
		p    Paint
		// page is the direction on the page of box turned by turn, length
		// the axis's.
		turn, page, length float64
	}{
		{"unscaled", Paint{Angle: 45}, 0, 45, 140 / math.Sqrt2},
		// Across the diagonal: tan = 90/50.
		{"scaled", Paint{Angle: 45, Scaled: true}, 0, 60.945395900922854, 2 * 90 * 50 / math.Hypot(90, 50)},
		{"scaled along a side", Paint{Angle: 180, Scaled: true}, 0, 180, 90},
		{"turned", Paint{Angle: 90}, 30, 120, 50},
		{"upright", Paint{Angle: 90, Upright: 30}, 30, 90, 45 + 25*math.Sqrt(3)},
		{"upright, a quarter", Paint{Angle: 45, Scaled: true, Upright: 90}, 90, 29.054604099077146, 2 * 90 * 50 / math.Hypot(90, 50)},
	} {
		tc.p.Kind, tc.p.Stops = PaintGradient, stops
		sh := Fill(typeset.RectOps(box), box, tc.p)[0].(*typeset.Path).Fill.Shading
		dx, dy := sh.To.X-sh.From.X, sh.To.Y-sh.From.Y
		page := math.Atan2(dy, dx)*180/math.Pi + tc.turn
		if math.Abs(math.Remainder(page-tc.page, 360)) > 1e-9 || math.Abs(math.Hypot(dx, dy)-tc.length) > 1e-9 {
			t.Errorf("%s: %v degrees, %v long, want %v and %v", tc.name, page, math.Hypot(dx, dy), tc.page, tc.length)
		}
		if x, y := (sh.From.X+sh.To.X)/2, (sh.From.Y+sh.To.Y)/2; math.Abs(x-55) > 1e-9 || math.Abs(y-45) > 1e-9 {
			t.Errorf("%s: about (%v, %v), want the centre (55, 45)", tc.name, x, y)
		}
	}
}

// TestFill_UprightPicture stretches a picture that does not turn with its
// box over the bounding box of the turned box, turned back about its
// centre, so that the owner's turn sets it upright.
func TestFill_UprightPicture(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{X: 10, Y: 20, Width: 100, Height: 50}
	ops := rectOps(box.X, box.Y, box.Width, box.Height)
	src := &typeset.ImageSource{}
	pic := Fill(ops, box, Paint{Kind: PaintPicture, Picture: src, Upright: 90})[0].(*typeset.Group)
	if len(pic.Content) != 1 {
		t.Fatalf("picture %+v", pic)
	}
	g, ok := pic.Content[0].(*typeset.Group)
	if !ok || len(g.Content) != 1 {
		t.Fatalf("no turned group: %+v", pic.Content[0])
	}
	img := g.Content[0].(*typeset.Image)
	if r := img.Rect; math.Abs(r.X-35) > 1e-9 || math.Abs(r.Y-(-5)) > 1e-9 || math.Abs(r.Width-50) > 1e-9 || math.Abs(r.Height-100) > 1e-9 {
		t.Errorf("picture over %+v, want the 50 by 100 bounding box about (60, 45)", r)
	}
	// Turned back a quarter, then turned by its owner a quarter
	// clockwise, the corner (35, -5) lands at the bounding box's top left.
	m := g.Transform
	x, y := m.A*35+m.C*-5+m.E, m.B*35+m.D*-5+m.F
	// A clockwise quarter turn about (60, 45): (x, y) to (60-(y-45), 45+(x-60)).
	if px, py := 60-(y-45), 45+(x-60); math.Abs(px-35) > 1e-9 || math.Abs(py-(-5)) > 1e-9 {
		t.Errorf("the picture's top left corner lands at (%v, %v) on the page, want (35, -5)", px, py)
	}
	// A picture that turns with its box, and a tiled one, are not turned back.
	for _, p := range []Paint{{Kind: PaintPicture, Picture: src}, {Kind: PaintPicture, Picture: src, Upright: 90, TileWidth: 20, TileHeight: 20}} {
		for _, f := range Fill(ops, box, p)[0].(*typeset.Group).Content {
			if _, turned := f.(*typeset.Group); turned {
				t.Errorf("%+v: turned back", p)
			}
		}
	}
}

// TestGradientStrokeOfManyDashes checks that a gradient line of 840,000 dashes,
// whose outline takes 4.2 million points, is painted with its gradient.
func TestGradientStrokeOfManyDashes(t *testing.T) {
	const dashes = 840_000
	ops := []typeset.PathOp{{Kind: typeset.MoveTo}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 2 * dashes}}}}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	frags := GradientStroke(ctx, ops, Line{Width: 1, Dash: []float64{1}}, Paint{Kind: PaintGradient, Stops: stops}, typeset.Rect{Width: 2 * dashes, Height: 1})
	if len(frags) != 1 || mem.Err() != nil {
		t.Fatalf("%d fragments, %v", len(frags), mem.Err())
	}
	if n := len(frags[0].(*typeset.Path).Ops); n <= 1<<22 {
		t.Errorf("%d operations, want more than %d", n, 1<<22)
	}
}

// TestPaint_Shaded checks that a fill mode shades every color of a paint, on a
// copy of its stops, and leaves the opacity of its fade.
func TestPaint_Shaded(t *testing.T) {
	t.Parallel()
	white, black := typeset.Color{R: 1, G: 1, B: 1, A: 0.5}, typeset.Color{A: 1}
	fade := &Paint{Kind: PaintGradient, Stops: []typeset.ColorStop{{Color: white}}}
	p := Paint{Color: white, Background: black, Stops: []typeset.ColorStop{{Offset: 0.25, Color: white}}, Fade: fade}
	got := p.Shaded(FillDarken)
	want := typeset.Color{R: 0.6, G: 0.6, B: 0.6, A: 0.5}
	if got.Color != want || got.Background != black || got.Stops[0] != (typeset.ColorStop{Offset: 0.25, Color: want}) || got.Fade != fade || fade.Stops[0].Color != white {
		t.Errorf("darkened: %+v", got)
	}
	if p.Stops[0].Color != white || p.Shaded(FillNorm).Color != white {
		t.Errorf("the paint itself changes: %+v", p)
	}
}
