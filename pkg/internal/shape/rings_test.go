package shape

import (
	"bytes"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// nearly reports whether a and b are the same but for rounding.
func nearly(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// cellOf returns the cell that fills frags, one path, and its opacity.
func cellOf(t *testing.T, frags []typeset.Fragment) (cell *typeset.Tiling, opacity float64) {
	t.Helper()
	opacity = 1
	if len(frags) == 1 {
		if g, ok := frags[0].(*typeset.Group); ok {
			frags, opacity = g.Content, g.Opacity
		}
	}
	if len(frags) != 1 || frags[0].(*typeset.Path).Fill.Tiling == nil {
		t.Fatalf("%+v, want a path filled with a cell", frags)
	}
	return frags[0].(*typeset.Path).Fill.Tiling, opacity
}

// nearTo reports whether a and b lie within a thousandth of a point.
func nearTo(a, b typeset.Point) bool { return math.Hypot(a.X-b.X, a.Y-b.Y) < 1e-3 }

// TestFill_RectangleRings checks where the ramps of square and rectangular
// gradients run: to the long sides over the whole area, then to the short ones
// from the ends of the innermost ring, its length what the outermost is longer
// than wide.
func TestFill_RectangleRings(t *testing.T) {
	t.Parallel()
	red, blue := typeset.Color{R: 1, A: 1}, typeset.Color{B: 1, A: 1}
	box := typeset.Rect{X: 10, Y: 20, Width: 40, Height: 20}
	for name, tt := range map[string]struct {
		rings Rings
		box   typeset.Rect
		// at is where the point 1 right of the center in the rings' own
		// coordinates lands from there, long and short half the sides.
		at          typeset.Point
		long, short float64
	}{
		"rectangular": {Rings{CenterX: 0.5, CenterY: 0.5}, box, typeset.Point{X: 1}, 20, 10},
		"border":      {Rings{CenterX: 0.25, CenterY: 1, Border: 0.25}, box, typeset.Point{X: 1}, 15, 7.5},
		"upright":     {Rings{CenterX: 0.5, CenterY: 0.5}, typeset.Rect{Width: 20, Height: 40}, typeset.Point{Y: 1}, 20, 10},
		"quarter":     {Rings{CenterX: 0.5, CenterY: 0.5, Angle: 90}, box, typeset.Point{X: 1}, 20, 10},
		"turned":      {Rings{CenterX: 0.5, CenterY: 0.5, Angle: 30}, box, typeset.Point{X: math.Sqrt(3) / 2, Y: -0.5}, 10*math.Sqrt(3)*2/2 + 5, 5*math.Sqrt(3) + 10},
		"square":      {Rings{Kind: RingSquare, CenterX: 0.5, CenterY: 0.5}, box, typeset.Point{X: 1}, 20, 20},
	} {
		p := Paint{Kind: PaintGradient, Rings: &tt.rings, Stops: []typeset.ColorStop{{Offset: 0, Color: blue}, {Offset: 1, Color: red}}}
		cell, _ := cellOf(t, Fill(typeset.RectOps(tt.box), tt.box, p))
		content := cell.Draw(0).Content
		c := typeset.Point{X: tt.box.X + tt.box.Width*tt.rings.CenterX, Y: tt.box.Y + tt.box.Height*tt.rings.CenterY}
		// on returns where along and across the rings' own axes lie.
		on := func(along, across float64) typeset.Point {
			return typeset.Point{X: c.X + along*tt.at.X - across*tt.at.Y, Y: c.Y + along*tt.at.Y + across*tt.at.X}
		}
		if len(content) != 3 {
			t.Fatalf("%s: %d ramps, want 3", name, len(content))
		}
		across := content[0].(*typeset.Path).Fill.Shading
		if from, to := cell.Transform.Apply(across.From), cell.Transform.Apply(across.To); !nearTo(from, on(0, -tt.short)) || !nearTo(to, on(0, tt.short)) || across.Stops[0].Color != red || across.Stops[1].Color != blue {
			t.Errorf("%s: from %v to %v across, want red to blue and back from %v to %v", name, from, to, on(0, -tt.short), on(0, tt.short))
		}
		for i, side := range []float64{-1, 1} {
			along := content[1+i].(*typeset.Path)
			s := along.Fill.Shading
			from, to := cell.Transform.Apply(s.From), cell.Transform.Apply(s.To)
			if !nearTo(from, on(side*(tt.long-tt.short), 0)) || !nearTo(to, on(side*tt.long, 0)) || s.Stops[0].Color != blue || along.Ops[0].P[0] != s.From {
				t.Errorf("%s: from %v to %v along, want blue to red from %v to %v", name, from, to, on(side*(tt.long-tt.short), 0), on(side*tt.long, 0))
			}
			// Its edges are the diagonals of the corners.
			if e := cell.Transform.Apply(along.Ops[1].P[0]); math.Abs(math.Abs((e.X-from.X)*tt.at.X+(e.Y-from.Y)*tt.at.Y)-math.Abs((e.Y-from.Y)*tt.at.X-(e.X-from.X)*tt.at.Y)) > 1e-3 {
				t.Errorf("%s: an edge from %v to %v, want a diagonal", name, from, e)
			}
		}
	}
}

// TestFill_EllipseRings checks the ellipses of an ellipsoid gradient: the
// outermost through the corners of the box, the inner ones as much smaller on
// each side, each in the color of the middle of its band.
func TestFill_EllipseRings(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 400, Height: 200}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{B: 1, A: 1}}, {Offset: 1, Color: typeset.Color{R: 1, A: 1}}}
	p := Paint{Kind: PaintGradient, Stops: stops, Rings: &Rings{Kind: RingEllipse, CenterX: 0.5, CenterY: 0.5}}
	cell, _ := cellOf(t, Fill(typeset.RectOps(box), box, p))
	content := cell.Draw(0).Content
	if len(content) != 1+maxRingBands-1 {
		t.Fatalf("%d fragments, want the ground and an ellipse a level", len(content))
	}
	if ground := content[0].(*typeset.Path).Fill.Color; ground != stops[1].Color {
		t.Errorf("ground %+v, want red", ground)
	}
	size := func(f typeset.Fragment) typeset.Rect {
		r, _ := typeset.OpsBounds(typeset.MapOps(f.(*typeset.Path).Ops, cell.Transform))
		return r
	}
	a, b := 200*math.Sqrt2, 100*math.Sqrt2
	if r := size(content[1]); !nearly(r.Width, 2*a) || !nearly(r.Height, 2*b) {
		t.Errorf("outermost %+v, want %g by %g", r, 2*a, 2*b)
	}
	inner := content[len(content)-1].(*typeset.Path)
	if r := size(inner); math.Abs(r.Width-r.Height-2*(a-b)) > 1e-3 || r.Height > 2*b/200 {
		t.Errorf("innermost %+v, want a line %g long", r, 2*(a-b))
	}
	if c := inner.Fill.Color; !nearly(c.R, 0.5/255) || !nearly(c.B, 254.5/255) {
		t.Errorf("innermost %+v, want blue", c)
	}
	// A small one takes a band an eighth to a quarter point.
	small := typeset.Rect{Width: 20, Height: 10}
	if cell, _ := cellOf(t, Fill(typeset.RectOps(small), small, p)); len(cell.Draw(0).Content) != 1+32 {
		t.Errorf("%d fragments, want the ground and 32 ellipses", len(cell.Draw(0).Content))
	}
}

// TestFill_RectangleRingsMeetAtTheEdge checks that no ramp of square and
// rectangular gradients lies under another but beside each diagonal, where
// their colors are near, and that the cell ends well past the area it fills: a
// viewer that smooths edges shows at the edge of the shape a ramp under another
// of a color far from it, and along a diagonal two ramps that only touch.
func TestFill_RectangleRingsMeetAtTheEdge(t *testing.T) {
	t.Parallel()
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{B: 1, A: 1}}, {Offset: 1, Color: typeset.Color{R: 1, A: 1}}}
	box := typeset.Rect{X: 10, Y: 20, Width: 400, Height: 100}
	for _, kind := range []RingKind{RingRectangle, RingSquare} {
		for _, angle := range []float64{0, 90, 30} {
			p := Paint{Kind: PaintGradient, Stops: stops, Rings: &Rings{Kind: kind, CenterX: 0.5, CenterY: 0.5, Angle: angle}}
			cell, _ := cellOf(t, Fill(typeset.RectOps(box), box, p))
			back, _ := cell.Transform.Invert()
			if on := back.Bounds(box); min(on.X, on.Y, cell.Width-on.X-on.Width, cell.Height-on.Y-on.Height) < cell.Width/5 {
				t.Errorf("%d at %g: the cell of %g ends at the area %+v", kind, angle, cell.Width, on)
			}
			content := cell.Draw(0).Content
			// apart is the widest difference of the colors of two ramps in
			// each quarter of the cell, which one diagonal crosses.
			apart := [2][2]float64{}
			const n = 60
			for i := range n * n {
				at := back.Apply(typeset.Point{X: box.X + box.Width*(float64(i%n)+0.5)/n, Y: box.Y + box.Height*(float64(i/n)+0.5)/n})
				var levels []float64
				for _, f := range content {
					if path := f.(*typeset.Path); within(path.Ops, at) {
						s := path.Fill.Shading
						v := ((at.X-s.From.X)*(s.To.X-s.From.X) + (at.Y-s.From.Y)*(s.To.Y-s.From.Y)) / (math.Pow(s.To.X-s.From.X, 2) + math.Pow(s.To.Y-s.From.Y, 2))
						levels = append(levels, typeset.StopColor(s.Stops, min(max(v, 0), 1)).R)
					}
				}
				if len(levels) == 0 || slices.Max(levels)-slices.Min(levels) > 0.1 {
					t.Fatalf("%d at %g: the ramps at %v are %.3f red", kind, angle, at, levels)
				}
				quarter := &apart[int(2*at.X/cell.Width)][int(2*at.Y/cell.Height)]
				*quarter = max(*quarter, slices.Max(levels)-slices.Min(levels))
			}
			if least := min(apart[0][0], apart[0][1], apart[1][0], apart[1][1]); least < 0.02 {
				t.Errorf("%d at %g: the ramps lie over one another as far as colors %.3f red apart, want 0.02 along each diagonal", kind, angle, apart)
			}
		}
	}
}

// within reports whether p lies in the convex or star shaped outline ops, by
// its crossings to the right of p.
func within(ops []typeset.PathOp, p typeset.Point) bool {
	in := false
	var from []typeset.Point
	for _, op := range ops {
		if op.Kind != typeset.ClosePath {
			from = append(from, op.P[0])
		}
	}
	for i, a := range from {
		b := from[(i+1)%len(from)]
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < a.X+(p.Y-a.Y)/(b.Y-a.Y)*(b.X-a.X) {
			in = !in
		}
	}
	return in
}

// TestFill_RingsPastTheirCount checks what a document that holds many rings
// draws the next ones in: ellipses of fewer bands, then a radial gradient
// through the corners of the outermost ring, each with its warning.
func TestFill_RingsPastTheirCount(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 400, Height: 200}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{B: 1, A: 1}}, {Offset: 1, Color: typeset.Color{R: 1, A: 1}}}
	for kind, tt := range map[RingKind]struct {
		full, low int
		near      [2]string
		// corner is where the radial gradient ends.
		corner typeset.Point
	}{
		RingEllipse:   {256, 1 + lowRingBands, [2]string{"ellipsoid gradients past the first 512 of different proportions or colors are drawn in 16 bands", "ellipsoid gradients past the first 2048 of different proportions or colors are drawn in ellipses of one shape"}, typeset.Point{X: 400, Y: 200}},
		RingRectangle: {3, 3, [2]string{"", "rectangular gradients past the first 2048 of different proportions or colors are drawn ellipsoid"}, typeset.Point{X: 400, Y: 200}},
		RingSquare:    {3, 3, [2]string{"", "square gradients past the first 2048 of different proportions or colors are drawn radial"}, typeset.Point{X: 400, Y: 300}},
	} {
		cell, _ := cellOf(t, Fill(typeset.RectOps(box), box, Paint{Kind: PaintGradient, Stops: stops, Rings: &Rings{Kind: kind, CenterX: 0.5, CenterY: 0.5}}))
		for held, want := range map[int]struct {
			n    int
			near string
		}{fullRingCells - 1: {tt.full, ""}, fullRingCells: {tt.low, tt.near[0]}, maxRingCells - 1: {tt.low, tt.near[0]}, maxRingCells: {0, tt.near[1]}} {
			c := cell.Draw(held)
			if len(c.Content) != want.n || c.Near != want.near || (c.Shading != nil) != (want.n == 0) {
				t.Errorf("%d after %d others: %d fragments, a shading %v, %q, want %d, %q", kind, held, len(c.Content), c.Shading != nil, c.Near, want.n, want.near)
			}
			if sh := c.Shading; sh != nil {
				back, _ := cell.Transform.Invert()
				if at := back.Apply(tt.corner); !nearly(math.Hypot(at.X-sh.From.X, at.Y-sh.From.Y), sh.ToRadius) || sh.Kind != typeset.Radial || sh.FromRadius != 0 || sh.Stops[0].Color != stops[0].Color {
					t.Errorf("%d: the shading %+v does not end at %v", kind, sh, at)
				}
			}
		}
	}
	// A small one is not drawn in more bands, nor said to be in fewer.
	small := typeset.Rect{Width: 2, Height: 1}
	cell, _ := cellOf(t, Fill(typeset.RectOps(small), small, Paint{Kind: PaintGradient, Stops: stops, Rings: &Rings{Kind: RingEllipse, CenterX: 0.5, CenterY: 0.5}}))
	if c := cell.Draw(fullRingCells); len(c.Content) != len(cell.Draw(0).Content) || c.Near != "" {
		t.Errorf("a small one takes %d ellipses, %q", len(c.Content), c.Near)
	}
}

// TestFill_RingsNamedOnAPage checks that the dictionary in which a page names
// the cells it paints stays within the 4,095 entries of ISO 19005-1, 6.1.12,
// however many proportions its shapes have, with room for other forms.
func TestFill_RingsNamedOnAPage(t *testing.T) {
	t.Parallel()
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{B: 1, A: 1}}, {Offset: 1, Color: typeset.Color{R: 1, A: 1}}}
	page := &typeset.Page{Width: 1000, Height: 1000}
	for i := range 2*maxRingCells + 8 {
		box := typeset.Rect{Width: 100, Height: 20 + float64(i)/64}
		page.Content = append(page.Content, Fill(typeset.RectOps(box), box, Paint{Kind: PaintGradient, Stops: stops, Rings: &Rings{Kind: RingRectangle, CenterX: 0.5, CenterY: 0.5}})...)
	}
	var out bytes.Buffer
	// PDF 1.4 writes dictionaries in clear.
	if err := typeset.Write(t.Context(), &typeset.Document{Pages: []*typeset.Page{page}}, &out, typeset.Options{Version: typeset.Version14}); err != nil {
		t.Fatal(err)
	}
	most := 0
	for _, after := range bytes.Split(out.Bytes(), []byte("/XObject <<"))[1:] {
		names, _, _ := bytes.Cut(after, []byte(">>"))
		most = max(most, bytes.Count(names, []byte(" 0 R")))
	}
	if most < 1000 || most > 3000 {
		t.Errorf("a page names %d forms, want the cells drawn and at most 3000", most)
	}
}

// TestFill_RingsShareTheirCell checks that the outlines of a shape, and
// shapes of its proportions and of equal stops, whatever their place, their
// size and which side is the longer, fill with one cell, each placed on its
// middle, and those of other proportions, other stops, another kind or rings
// that leave more about them with another.
func TestFill_RingsShareTheirCell(t *testing.T) {
	t.Parallel()
	type shape struct {
		ops   []typeset.PathOp
		box   typeset.Rect
		rings Rings
		stops []typeset.ColorStop
	}
	for _, kind := range []RingKind{RingEllipse, RingRectangle} {
		one := func() shape {
			box := typeset.Rect{X: 10, Y: 20, Width: 400, Height: 200}
			return shape{typeset.RectOps(box), box, Rings{Kind: kind, CenterX: 0.5, CenterY: 0.5}, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{B: 1, A: 0.5}}, {Offset: 1, Color: typeset.Color{R: 1, A: 0.5}}}}
		}
		cell := func(s shape) *typeset.Tiling {
			c, opacity := cellOf(t, Fill(s.ops, s.box, Paint{Kind: PaintGradient, Stops: s.stops, Rings: &s.rings}))
			if opacity != s.stops[0].Color.A {
				t.Errorf("opacity %g, want %g", opacity, s.stops[0].Color.A)
			}
			if at, want := c.Transform.Apply(typeset.Point{X: c.Width / 2, Y: c.Height / 2}), (typeset.Point{X: s.box.X + s.box.Width/2, Y: s.box.Y + s.box.Height/2}); !nearTo(at, want) {
				t.Errorf("the rings stand about %v, want %v", at, want)
			}
			return c
		}
		first := cell(one())
		for i, f := range first.Draw(0).Content {
			if fl := f.(*typeset.Path).Fill; fl.Shading == nil && fl.Color.A != 1 || fl.Shading != nil && fl.Shading.Stops[0].Color.A != 1 {
				t.Errorf("fragment %d of a half opaque gradient is not drawn opaque", i)
			}
		}
		whole := func(s *shape, box typeset.Rect) { s.box, s.ops = box, typeset.RectOps(box) }
		for name, tt := range map[string]struct {
			change func(*shape)
			same   bool
		}{
			"another outline": {func(s *shape) { s.ops = typeset.RectOps(typeset.Rect{X: 300, Y: 100, Width: 20, Height: 10}) }, true},
			"another place":   {func(s *shape) { whole(s, typeset.Rect{X: 31.7, Y: 502.3, Width: 400, Height: 200}) }, true},
			"another size":    {func(s *shape) { whole(s, typeset.Rect{X: 10, Y: 20, Width: 300, Height: 150}) }, true},
			"upright":         {func(s *shape) { whole(s, typeset.Rect{X: 10, Y: 20, Width: 200, Height: 400}) }, true},
			"stops elsewhere": {func(s *shape) { s.stops = slices.Clone(s.stops) }, true},
			"another opacity": {func(s *shape) { s.stops[0].Color.A, s.stops[1].Color.A = 1, 1 }, true},
			"another color":   {func(s *shape) { s.stops[1].Color.G = 0.1 }, false},
			"another offset": {func(s *shape) {
				s.stops = append(s.stops[:1:1], typeset.ColorStop{Offset: 0.5, Color: typeset.Color{A: 0.5}}, s.stops[1])
			}, false},
			"wider":        {func(s *shape) { whole(s, typeset.Rect{X: 10, Y: 20, Width: 410, Height: 200}) }, false},
			"another kind": {func(s *shape) { s.rings.Kind = RingEllipse + RingRectangle - kind }, false},
			"a border":     {func(s *shape) { s.rings.Border = 0.9 }, false},
		} {
			s := one()
			tt.change(&s)
			c := cell(s)
			if same := c.Key == first.Key; same != tt.same {
				t.Errorf("%s: the same cell %v, want %v", name, same, tt.same)
			}
			if c.Key == first.Key && (c.Width != first.Width || !reflect.DeepEqual(c.Draw(0).Content, first.Draw(0).Content)) {
				t.Errorf("%s: cells of one key draw differently", name)
			}
		}
	}
}

// TestFill_EllipseRingsNearProportions checks that the cell of near proportions
// puts no ring further than a level of eight bits from where it belongs: the
// line within is as long as the shape asks, to a 256th of its height's share.
func TestFill_EllipseRingsNearProportions(t *testing.T) {
	t.Parallel()
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{B: 1, A: 1}}, {Offset: 1, Color: typeset.Color{R: 1, A: 1}}}
	keys := map[any]bool{}
	for i := range 500 {
		box := typeset.Rect{Width: 200 + float64(i), Height: 200}
		cell, _ := cellOf(t, Fill(typeset.RectOps(box), box, Paint{Kind: PaintGradient, Stops: stops, Rings: &Rings{Kind: RingEllipse, CenterX: 0.5, CenterY: 0.5}}))
		keys[cell.Key] = true
		content := cell.Draw(0).Content
		a, b := box.Width/math.Sqrt2, box.Height/math.Sqrt2
		n := len(content) - 1
		for _, k := range []int{1, n / 2, n} {
			at := float64(n+1-k) / float64(n)
			r, _ := typeset.OpsBounds(typeset.MapOps(content[k].(*typeset.Path).Ops, cell.Transform))
			if off := math.Abs(r.Width/2-(a-b*(1-at))) / b; off > 1.0/255 || !nearly(r.Height/2, b*at) {
				t.Fatalf("%g by %g: ring %d of %g by %g, %g of a level off", box.Width, box.Height, k, r.Width, r.Height, 255*off)
			}
		}
	}
	if len(keys) > ratioSteps*2 {
		t.Errorf("%d cells for 500 widths, want at most %d", len(keys), ratioSteps*2)
	}
}

// TestFill_RingsEdges checks rings of colors of several opacities, painted
// opaque under a mask, and those too small to see beside what they fill, whose
// border color is all there is.
func TestFill_RingsEdges(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 40, Height: 20}
	stops := func(a, b float64) []typeset.ColorStop {
		return []typeset.ColorStop{{Offset: 0, Color: typeset.Color{B: 1, A: a}}, {Offset: 1, Color: typeset.Color{R: 1, A: b}}}
	}
	fill := func(stops []typeset.ColorStop, border float64) []typeset.Fragment {
		return Fill(typeset.RectOps(box), box, Paint{Kind: PaintGradient, Stops: stops, Rings: &Rings{CenterX: 0.5, CenterY: 0.5, Border: border}})
	}
	g := fill(stops(0, 1), 0)[0].(*typeset.Group)
	if g.Transparency == nil || g.Transparency.Mask == nil {
		t.Fatalf("%+v, want a mask", g)
	}
	start := func(frags []typeset.Fragment) typeset.Color {
		cell, opacity := cellOf(t, frags)
		if opacity != 1 {
			t.Errorf("opacity %g under or in a mask, want 1", opacity)
		}
		return cell.Draw(0).Content[1].(*typeset.Path).Fill.Shading.Stops[0].Color
	}
	if c := start(g.Transparency.Mask.Content); c != (typeset.Color{A: 1}) {
		t.Errorf("the mask starts at %+v, want black", c)
	}
	if c := start(g.Content); c != (typeset.Color{B: 1, A: 1}) {
		t.Errorf("the masked colors start at %+v, want opaque blue", c)
	}
	for _, border := range []float64{1, 1 - 1e-6} {
		if p, ok := fill(stops(0.5, 0.5), border)[0].(*typeset.Path); !ok || p.Fill.Color != (typeset.Color{R: 1, A: 0.5}) {
			t.Errorf("a border of %g: %+v, want half opaque red", border, p)
		}
	}
	cell, _ := cellOf(t, fill(stops(1, 1), 0.999))
	if cell.Width >= 1<<15 || len(cell.Draw(0).Content) != 3 {
		t.Errorf("a border of 0.999: a cell %g wide, want rings within what PDF 1.4 holds", cell.Width)
	}
}

// TestFill_Page checks that a gradient of a turned shape runs down the page
// over the bounds of its outlines there, all of them or the one it fills.
func TestFill_Page(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 100, Height: 100}
	one := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 10, Y: 10}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 50, Y: 10}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 10, Y: 30}}}, {Kind: typeset.ClosePath}}
	paths := []Path{{Ops: one, Fill: true}, {Ops: typeset.RectOps(typeset.Rect{X: 60, Y: 60, Width: 20, Height: 30})}}
	quarter := typeset.Matrix{B: 1, C: -1, E: 500, F: 7}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{A: 1}}, {Offset: 1, Color: typeset.Color{R: 1, A: 1}}}
	for name, tt := range map[string]struct {
		page     PageFit
		place    typeset.Matrix
		from, to float64
	}{
		"shape":          {PageFitShape, typeset.Identity, 10, 90},
		"outline":        {PageFitOutline, typeset.Identity, 10, 30},
		"turned shape":   {PageFitShape, quarter, 10, 80},
		"turned outline": {PageFitOutline, quarter, 10, 50},
		"none":           {PageFitNone, quarter, 0, 100},
	} {
		p := Paint{Kind: PaintGradient, Angle: 90, Stops: stops, Page: tt.page}.Placed(t.Context(), tt.place, paths)
		f := Fill(one, box, p)
		m := typeset.Identity
		if g, ok := f[0].(*typeset.Group); ok {
			m, f = g.Transform, g.Content
		}
		s := f[0].(*typeset.Path).Fill.Shading
		if !nearly(s.From.Y, tt.from) || !nearly(s.To.Y, tt.to) || !nearly(s.From.X, s.To.X) {
			t.Errorf("%s: from %v to %v, want down the page from %g to %g", name, s.From, s.To, tt.from, tt.to)
		}
		if at := m.Apply(f[0].(*typeset.Path).Ops[1].P[0]); !nearPoint(at, one[1].P[0]) {
			t.Errorf("%s: the outline moves to %v", name, at)
		}
		// Placed again, it runs over the new outlines alone.
		if again := p.Placed(t.Context(), typeset.Identity, paths[:1]); tt.page == PageFitShape && again.span.Height != 20 {
			t.Errorf("%s: placed again over %+v", name, again.span)
		}
		// As a mask, it lies as it does as a fill.
		solid := Paint{Kind: PaintSolid, Color: typeset.Color{A: 1}, Fade: &p}
		mask := Fill(one, box, solid)[0].(*typeset.Group).Transparency.Mask.Content
		if g, ok := mask[0].(*typeset.Group); ok {
			mask = g.Content
		}
		if s := mask[0].(*typeset.Path).Fill.Shading; !nearly(s.From.Y, tt.from) || !nearly(s.To.Y, tt.to) {
			t.Errorf("%s: the mask runs from %v to %v, want %g to %g", name, s.From, s.To, tt.from, tt.to)
		}
	}
	// A mask covers the bounds of the outline, whose own bounds, turned, are
	// larger than the outline's: it runs over the latter.
	sin, cos := math.Sincos(math.Pi / 6)
	turned := typeset.Matrix{A: cos, B: sin, C: -sin, D: cos}
	fade := Paint{Kind: PaintGradient, Angle: 90, Stops: stops, Page: PageFitOutline}
	mask := Fill(one, box, Paint{Kind: PaintSolid, Color: typeset.Color{A: 1}, Fade: &fade}.Placed(t.Context(), turned, paths))[0].(*typeset.Group).Transparency.Mask.Content
	on, _ := typeset.OpsBounds(typeset.MapOps(one, turned))
	if s := mask[0].(*typeset.Group).Content[0].(*typeset.Path).Fill.Shading; !nearly(s.From.Y, on.Y) || !nearly(s.To.Y, on.Y+on.Height) {
		t.Errorf("the turned mask runs from %v to %v, want over %+v", s.From, s.To, on)
	}
	if got := Fill(one, box, Paint{Kind: PaintGradient, Stops: stops, Page: PageFitOutline}.Placed(t.Context(), typeset.Matrix{A: 1}, nil)); got != nil {
		t.Errorf("flat on the page: %+v, want nothing", got)
	}
}
