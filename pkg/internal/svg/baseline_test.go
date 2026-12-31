package svg

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// shownRun is a run of glyphs as it lands on the page: its origin, and the
// size and the angle its glyphs are drawn at, in CSS pixels and degrees.
type shownRun struct{ x, y, size, angle float64 }

// shownRuns returns the glyph runs of src drawn over w by h CSS pixels, in
// the order they are drawn.
func shownRuns(t *testing.T, src string, w, h float64) []shownRun {
	t.Helper()
	var out []shownRun
	var walk func(fs []typeset.Fragment, m typeset.Matrix)
	walk = func(fs []typeset.Fragment, m typeset.Matrix) {
		for _, f := range fs {
			switch f := f.(type) {
			case *typeset.Group:
				walk(f.Content, f.Transform.OrIdentity().Then(m))
			case *typeset.Text:
				p := m.Apply(typeset.Point{X: f.Origin.X + f.Glyphs[0].X, Y: f.Origin.Y + f.GlyphY(0)})
				k := math.Hypot(m.A, m.B)
				out = append(out, shownRun{x: p.X, y: p.Y, size: f.Size * k, angle: math.Atan2(m.B, m.A) * 180 / math.Pi})
			}
		}
	}
	k := 1 / ptPerPx
	walk(parse(t, src).Draw(context.Background(), typeset.Rect{Width: w * ptPerPx, Height: h * ptPerPx}), typeset.Matrix{A: k, D: k})
	return out
}

// sameRuns reports whether a and b lie at the same places, at the same sizes
// and angles.
func sameRuns(a, b []shownRun) bool {
	same := func(v, w float64) bool { return math.Abs(v-w) < 1e-6 }
	return slices.EqualFunc(a, b, func(a, b shownRun) bool {
		return same(a.x, b.x) && same(a.y, b.y) && same(a.size, b.size) && same(a.angle, b.angle)
	})
}

// TestDraw_Baselines holds where dominant-baseline, alignment-baseline and
// baseline-shift set each run of a text (SVG 2, 11.10.2 and 11.10.3; CSS
// Inline 3, 4), by the metrics of Ahem: at 10 px an ascent of 8, a descent of
// 2 and an x-height of 8; at 11 px, rounded, 9, 2 and 8.8.
func TestDraw_Baselines(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, text string
		ys         []float64
	}{
		{"alphabetic", `<text dominant-baseline="alphabetic">X</text>`, []float64{0}},
		{"middle", `<text dominant-baseline="middle">X</text>`, []float64{4}},
		{"central", `<text dominant-baseline="CENTRAL">X</text>`, []float64{3}},
		{"hanging", `<text style="dominant-baseline:hanging">X</text>`, []float64{6.4}},
		{"mathematical", `<text dominant-baseline="mathematical">X</text>`, []float64{4}},
		{"ideographic", `<text dominant-baseline="ideographic">X</text>`, []float64{-2}},
		{"text-before-edge", `<text dominant-baseline="text-before-edge">X</text>`, []float64{8}},
		{"text-after-edge", `<text dominant-baseline="text-after-edge">X</text>`, []float64{-2}},
		{"text-top is not read", `<text dominant-baseline="text-top">X</text>`, []float64{0}},
		{"inherited", `<g dominant-baseline="central"><text>X</text></g>`, []float64{3}},
		{"no-change", `<g dominant-baseline="central"><text dominant-baseline="no-change">X</text></g>`, []float64{3}},
		{"initial", `<g dominant-baseline="central"><text style="dominant-baseline:initial">X</text></g>`, []float64{0}},
		{"alignment is not inherited", `<g alignment-baseline="central"><text>X</text></g>`, []float64{0}},
		{"alignment over dominant", `<text dominant-baseline="hanging" alignment-baseline="central">X</text>`, []float64{3}},
		{"shift is not inherited", `<g baseline-shift="5"><text>X</text></g>`, []float64{0}},
		{"alignment of a tspan", `<text>X<tspan alignment-baseline="before-edge">X</tspan>X</text>`, []float64{0, 8, 0}},
		{"each in its own font", `<text dominant-baseline="text-before-edge">X<tspan font-size="11">X</tspan></text>`, []float64{8, 9}},
		{"shift", `<text>X<tspan baseline-shift="sub">X</tspan><tspan baseline-shift="super">X</tspan><tspan baseline-shift="3">X</tspan><tspan baseline-shift="-20%">X</tspan></text>`, []float64{0, 5, -5, -3, 2}},
		{"shifts add up", `<text>X<tspan baseline-shift="3">X<tspan baseline-shift="1em">X<tspan baseline-shift="baseline">X</tspan></tspan></tspan></text>`, []float64{0, -3, -13}},
		{"a box lies on whole pixels", `<text baseline-shift="0.3">X<tspan baseline-shift="3">X</tspan></text>`, []float64{-0.3, -3}},
		{"its own dominant baseline does not", `<text>X<tspan font-size="11" dominant-baseline="central">X</tspan></text>`, []float64{0, 3.5}},
		{"rounded from the line's", `<text dominant-baseline="central">X<tspan font-size="11">X</tspan></text>`, []float64{3, 4}},
		{"after x and dy", `<text>X<tspan x="0" dy="2" baseline-shift="sub">X</tspan>X</text>`, []float64{0, 7, 2}},
		{"past the largest font size", fmt.Sprintf(`<g transform="scale(%g)"><text font-size="%d" dominant-baseline="central">X</text></g>`, 10.0/20000, 20000), []float64{3}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src := `<svg width="100" height="100" font-family="Ahem" font-size="10"><g transform="translate(0 50)">` + tt.text + `</g></svg>`
			var ys []float64
			for _, r := range shownRuns(t, src, 100, 100) {
				ys = append(ys, r.y-50)
			}
			if !slices.EqualFunc(ys, tt.ys, func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }) {
				t.Errorf("runs at %v, want %v", ys, tt.ys)
			}
			if ws := parse(t, src).Warnings(); len(ws) != 0 {
				t.Errorf("warnings %+v", ws)
			}
		})
	}
}

// TestDraw_BaselinesOnThePixelsShown holds that a box is rounded to the
// pixels its drawing is shown at: 10 units shown at half their size have an
// ascent of 4 px and a descent of 1, at twice, of 16 and 4.
func TestDraw_BaselinesOnThePixelsShown(t *testing.T) {
	t.Parallel()
	d := `<svg viewBox="0 0 100 100" font-family="Ahem" font-size="10"><text y="50">X<tspan baseline-shift="2.6">X</tspan></text></svg>`
	for size, want := range map[float64]float64{50: 24, 100: 47, 200: 95} {
		if rs := shownRuns(t, d, size, size); len(rs) != 2 || math.Abs(rs[1].y-want) > 1e-6 {
			t.Errorf("over %g px: %+v, want the second run at %g", size, rs, want)
		}
	}
}

// TestDraw_BaselinesReachEveryUseOfText holds that a moved baseline moves
// what the text clips, the box its paint, its clip and its links take, and
// the glyphs set along a path.
func TestDraw_BaselinesReachEveryUseOfText(t *testing.T) {
	t.Parallel()
	const head = `<svg width="100" height="100" font-family="Ahem" font-size="20">`
	for _, tt := range []struct {
		name, src string
		probes    []probe
	}{
		{"clip path", `<clipPath id="c"><text y="50" dominant-baseline="text-before-edge">X</text></clipPath><rect width="100" height="100" fill="lime" clip-path="url(#c)"/>`,
			[]probe{{10, 55, lime}, {10, 65, lime}, {10, 45, white}}},
		{"bounding box", `<clipPath id="c" clipPathUnits="objectBoundingBox"><rect width="1" height=".5"/></clipPath><text y="50" dominant-baseline="text-before-edge" clip-path="url(#c)">X</text>`,
			[]probe{{10, 55, black}, {10, 65, white}, {10, 45, white}}},
		{"path", `<path id="p" d="M50 10 V90"/><text><textPath href="#p" dominant-baseline="text-before-edge">X</textPath></text>`,
			[]probe{{45, 20, black}, {35, 20, black}, {55, 20, white}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkProbes(t, draw(t, head+tt.src+`</svg>`, 100, 100), 40, tt.probes)
		})
	}
}
