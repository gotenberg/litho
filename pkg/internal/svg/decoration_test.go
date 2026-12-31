package svg

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// shownPaint returns what src paints over 200 by 100 CSS pixels, in order:
// "text" for a glyph run, "unseen text" for an invisible one and "hollow text"
// with its pen for one stroked alone, and for a path its box in pixels from (0, 50), the
// number of its parts past one, the thickness and the dashes of its stroke, its
// color, and whether a group clips it inside the drawing.
func shownPaint(t *testing.T, src string) []string {
	t.Helper()
	var out []string
	num := func(v float64) string { return fmt.Sprintf("%g", math.Round(v*100)/100+0) }
	eachShown(t, src, func(f typeset.Fragment, m typeset.Matrix, clipped bool) {
		hex := func(c typeset.Color) string {
			return fmt.Sprintf(" #%02x%02x%02x%02x", int(c.R*255), int(c.G*255), int(c.B*255), int(c.A*255))
		}
		k := math.Hypot(m.A, m.B)
		if t, ok := f.(*typeset.Text); ok {
			switch {
			case t.Invisible:
				out = append(out, "unseen text")
			case t.Outline != nil && t.Color.A == 0:
				out = append(out, "hollow text pen "+num(t.Outline.Width*k)+hex(t.Outline.Color))
			default:
				out = append(out, "text")
			}
		}
		p, ok := f.(*typeset.Path)
		if !ok {
			return
		}
		b := opsBBox(typeset.MapOps(p.Ops, m))
		s := fmt.Sprintf("%s-%s %s-%s", num(b.x0), num(b.x1), num(b.y0-50), num(b.y1-50))
		parts := 0
		for _, op := range p.Ops {
			if op.Kind == typeset.MoveTo {
				parts++
			}
		}
		if parts > 1 {
			s += fmt.Sprintf(" x%d", parts)
		}
		if p.Fill != nil && p.Fill.Shading != nil {
			s += " shaded"
		} else if p.Fill != nil {
			s += hex(p.Fill.Color)
		}
		if p.Stroke != nil {
			s += " pen " + num(p.Stroke.Width*k)
			for _, d := range p.Stroke.Dash {
				s += "," + num(d*k)
			}
			s += hex(p.Stroke.Color)
		}
		if clipped {
			s += " clipped"
		}
		out = append(out, s)
	})
	return out
}

// eachShown calls show with each fragment src draws over 200 by 100 CSS pixels,
// in order, the transform to those pixels, and whether a group clips it inside
// the drawing.
func eachShown(t *testing.T, src string, show func(f typeset.Fragment, m typeset.Matrix, clipped bool)) {
	t.Helper()
	eachShownIn(parse(t, src), show)
}

// eachShownIn is [eachShown] for the drawing d.
func eachShownIn(d *Document, show func(f typeset.Fragment, m typeset.Matrix, clipped bool)) {
	var walk func(fs []typeset.Fragment, m typeset.Matrix, clipped bool)
	walk = func(fs []typeset.Fragment, m typeset.Matrix, clipped bool) {
		for _, f := range fs {
			if g, ok := f.(*typeset.Group); ok {
				walk(g.Content, g.Transform.OrIdentity().Then(m), clipped || g.Clip != nil)
				continue
			}
			show(f, m, clipped)
		}
	}
	k := 1 / ptPerPx
	for _, f := range d.Draw(context.Background(), typeset.Rect{Width: 200 * ptPerPx, Height: 100 * ptPerPx}) {
		g := f.(*typeset.Group) //nolint:forcetypeassert,errcheck // the drawing's own, which clips it to its viewport
		walk(g.Content, g.Transform.OrIdentity().Then(typeset.Matrix{A: k, D: k}), false)
	}
}

// ahemText returns a drawing of text at (0, 50) in Ahem of 10 px, whose É is
// a box above the baseline, 8 px high, p one of 2 px below it, and X both.
func ahemText(text string) string {
	return `<svg width="200" height="100" font-family="Ahem" font-size="10"><g transform="translate(0 50)">` + text + `</g></svg>`
}

// TestDraw_TextDecoration holds the lines of the decorations of a text (CSS
// Text Decoration 3, 2): their places, by the ascent of 8 px of Ahem of 10 px,
// their paint and their order.
func TestDraw_TextDecoration(t *testing.T) {
	t.Parallel()
	const black, red, blue = " #000000ff", " #ff0000ff", " #0000ffff"
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"none", `<text text-decoration="none">É</text>`, []string{"text"}},
		{"underline", `<text text-decoration="underline">ÉÉ</text>`, []string{"0-20 1-2" + black, "text"}},
		{"overline", `<text text-decoration="overline">É</text>`, []string{"0-10 -9--8" + black, "text"}},
		{"line-through", `<text text-decoration="line-through">É</text>`, []string{"text", "0-10 -3.17--2.17" + black}},
		{"all lines", `<text style="text-decoration:underline overline line-through">É</text>`, []string{"0-10 1-2" + black, "0-10 -9--8" + black, "text", "0-10 -3.17--2.17" + black}},
		{"not valid", `<text text-decoration="underline underline">É</text>`, []string{"text"}},
		{"through var()", `<text text-decoration="var(--d)" style="--d:underline 2px">É</text>`, []string{"0-10 1-3" + black, "text"}},
		{"longhands over the attribute", `<text text-decoration="underline" style="text-decoration-thickness:3px">É</text>`, []string{"0-10 2-5" + black, "text"}},
		{"the shorthand resets them", `<text style="text-decoration-thickness:3px;text-decoration:underline">É</text>`, []string{"0-10 1-2" + black, "text"}},
		{"rounded thickness", `<text style="text-decoration:underline 1.5px">É</text>`, []string{"0-10 1-3" + black, "text"}},
		{"no thickness", `<text style="text-decoration:underline .4px">É</text>`, []string{"text"}},
		{"percentage of the text's size", `<g font-size="30" style="text-decoration:underline 20%"><text font-size="10">É</text></g>`, []string{"0-10 1-3" + black, "text"}},
		{"em of the element", `<g font-size="30" style="text-decoration:underline .1em"><text font-size="10">É</text></g>`, []string{"0-10 2-5" + black, "text"}},
		{"double", `<text style="text-decoration:underline double">É</text>`, []string{"0-10 1-2" + black, "0-10 3-4" + black, "text"}},
		{"dotted", `<text style="text-decoration:underline dotted 2px">ÉÉ</text>`, []string{"0-20 2-2 pen 2,2,2" + black, "text"}},
		{"round dots", `<text style="text-decoration:underline dotted 5px">ÉÉÉÉ</text>`, []string{"2.5-40 5.5-5.5 pen 5,0,8.74" + black, "text"}},
		{"dashed", `<text style="text-decoration:underline dashed">ÉÉÉ</text>`, []string{"0-30 1.5-1.5 pen 1,3,2.4" + black, "text"}},
		{"wavy", `<text style="text-decoration:underline wavy">É</text>`, []string{"0-14 2.2-4.8 pen 1" + black + " clipped", "text"}},
		{"of a group, in its paint", `<g text-decoration="underline" fill="red"><text fill="blue">É</text></g>`, []string{"0-10 1-2" + red, "text"}},
		{"in the paint of the nearest", `<g text-decoration="underline" fill="red"><text text-decoration="line-through" fill="blue">É</text></g>`, []string{"0-10 1-2" + blue, "text", "0-10 -3.17--2.17" + blue}},
		{"across a tspan of none", `<text text-decoration="underline">É<tspan text-decoration="none" fill="red">É</tspan></text>`, []string{"0-10 1-2" + black, "text", "10-20 1-2" + black, "text"}},
		{"across a tspan of another size", `<text text-decoration="underline">É<tspan font-size="30">É</tspan></text>`, []string{"0-10 1-2" + black, "text", "10-40 2-5" + black, "text"}},
		{"across a gap", `<text text-decoration="underline">É<tspan dx="10" dy="5">É</tspan></text>`, []string{"0-10 1-2" + black, "text", "20-30 6-7" + black, "text"}},
		{"of a stroked text", `<text text-decoration="underline" fill="none" stroke="red">É</text>`, []string{"0-10 1-2 pen 1" + red, "hollow text pen 1" + red}},
		{"stroked first", `<text text-decoration="underline" stroke="red" paint-order="stroke">É</text>`, []string{"0-10 1-2 pen 1" + red, "0-10 1-2" + black, "0-10 -8-0 pen 1" + red, "text"}},
		{"translucent", `<text opacity=".5" text-decoration="underline">É</text>`, []string{"0-10 1-2 #0000007f", "text"}},
		{"hidden", `<text text-decoration="underline" visibility="hidden">É<tspan visibility="visible">É</tspan></text>`, []string{"10-20 1-2" + black, "text"}},
		{"on the spacing", `<text text-decoration="underline" letter-spacing="5" x="30" text-anchor="end">ÉÉ</text>`, []string{"0-30 1-2" + black, "text"}},
		{"a gradient over the text", `<linearGradient id="g"><stop stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient><g fill="url(#g)" text-decoration="underline"><text fill="red">É</text></g>`, []string{"0-10 1-2 shaded", "text"}},
		{"in the pixels shown", `<g transform="scale(2)"><text style="text-decoration:underline">É<tspan style="text-decoration:line-through 1px" fill="red">É</tspan></text></g>`, []string{"0-20 1-3" + black, "text", "20-40 1-3" + red, "text", "20-40 -5.83--4.83" + red}},
		{"past the largest font size", `<g transform="scale(.005)"><text font-size="2000" text-decoration="underline">É</text></g>`, []string{"0-10 1-2" + black, "text"}},
		{"stops at the glyphs it crosses", `<text text-decoration="underline">ÉÉpÉÉ</text>`, []string{"0-50 1-2 x2" + black, "text"}},
		{"along a path", `<path id="p" d="M50 0V40" fill="none"/><text text-decoration="underline"><textPath href="#p">É</textPath></text>`, []string{"48-49 0-10" + black, "text"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := shownPaint(t, ahemText(tt.text)); !slices.Equal(got, tt.want) {
				t.Errorf("painted\n%q, want\n%q", got, tt.want)
			}
		})
	}
}

// clipOutline returns the outline the text element of src named t gives a clip
// path.
func clipOutline(t *testing.T, src string) []typeset.PathOp {
	t.Helper()
	d := parse(t, src)
	n := elementByID(d.root, "t")
	r := &renderer{ctx: context.Background(), d: d, vw: 200, vh: 100, ctm: identity, host: identity}
	return r.textOutline(n, d.styleOf(context.Background(), n), identity)
}

// TestDraw_TextDecorationClips checks that the lines of a text clip with it,
// and leave no hole where they cross its glyphs.
func TestDraw_TextDecorationClips(t *testing.T) {
	t.Parallel()
	ops := clipOutline(t, ahemText(`<text id="t" text-decoration="line-through underline">É</text>`))
	if b := opsBBox(ops); b.y0 != -8 || b.y1 != 2 {
		t.Errorf("outline from %v to %v, want -8 to 2", b.y0, b.y1)
	}
	// The winding of the point in the glyph and the line.
	wind := 0
	var start, cur typeset.Point
	at := typeset.Point{X: 5.3, Y: -2.5}
	cross := func(a, b typeset.Point) {
		if (a.Y <= at.Y) != (b.Y <= at.Y) && a.X+(at.Y-a.Y)*(b.X-a.X)/(b.Y-a.Y) > at.X {
			if b.Y > a.Y {
				wind++
			} else {
				wind--
			}
		}
	}
	for _, op := range ops {
		switch op.Kind {
		case typeset.MoveTo:
			start, cur = op.P[0], op.P[0]
		case typeset.LineTo:
			cross(cur, op.P[0])
			cur = op.P[0]
		case typeset.ClosePath:
			cross(cur, start)
			cur = start
		case typeset.CurveTo:
			t.Fatal("a curve in a text of boxes")
		}
	}
	if wind == 0 {
		t.Error("the line and the glyph leave a hole where they cross")
	}
}

// TestDraw_TextSpacing holds letter-spacing and word-spacing (CSS Text 3, 8)
// on Ahem of 10 px, by the place of the runs that follow.
func TestDraw_TextSpacing(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, text string
		xs         []float64
	}{
		{"letters", `<text letter-spacing="5">XX<tspan fill="red">X</tspan></text>`, []float64{0, 30}},
		{"em", `<text style="letter-spacing:.2em">XX<tspan fill="red">X</tspan></text>`, []float64{0, 24}},
		{"em of the element that declares it", `<g font-size="20" letter-spacing=".2em"><text font-size="10">XX<tspan fill="red">X</tspan></text></g>`, []float64{0, 28}},
		{"percentage of the text's own size", `<g font-size="20" letter-spacing="20%"><text font-size="10">XX<tspan fill="red">X</tspan></text></g>`, []float64{0, 24}},
		{"negative", `<text letter-spacing="-3">XX<tspan fill="red">X</tspan></text>`, []float64{0, 14}},
		{"normal", `<g letter-spacing="5"><text letter-spacing="normal">XX<tspan fill="red">X</tspan></text></g>`, []float64{0, 20}},
		{"not valid", `<text letter-spacing="wide">XX<tspan fill="red">X</tspan></text>`, []float64{0, 20}},
		{"a tspan without", `<text letter-spacing="5">X<tspan letter-spacing="0">XX</tspan>X</text>`, []float64{0, 15, 35}},
		{"words", `<text word-spacing="7">X X<tspan fill="red">X</tspan></text>`, []float64{0, 37}},
		{"end", `<text x="100" text-anchor="end" letter-spacing="5">XX</text>`, []float64{70}},
		{"middle", `<text x="100" text-anchor="middle" word-spacing="6">X X</text>`, []float64{82}},
		{"past the largest font size", `<g transform="scale(.005)"><text font-size="2000" letter-spacing="1000" word-spacing="400">X X<tspan fill="red">X</tspan></text></g>`, []float64{0, 47}},
		{"along a path", `<path id="p" d="M0 0H100" fill="none"/><text letter-spacing="5"><textPath href="#p">XX</textPath></text>`, []float64{0, 15}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var xs []float64
			for _, r := range shownRuns(t, ahemText(tt.text), 200, 100) {
				xs = append(xs, r.x)
			}
			if !slices.EqualFunc(xs, tt.xs, func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }) {
				t.Errorf("runs at %v, want %v", xs, tt.xs)
			}
		})
	}
}

// TestParse_TextSpacingInherited checks that a drawing takes the letter and
// word spacing of the document it sits in.
func TestParse_TextSpacingInherited(t *testing.T) {
	t.Parallel()
	st := initialStyle(Context{FontSize: 20, LetterSpacing: css.Pts(3), WordSpacing: css.Dimension{Kind: css.Calc, Value: 3, Fraction: 0.1}})
	ts := textStyle(st, ahem(t), 0)
	if ts.LetterSpacing != 4 || math.Abs(ts.WordSpacing-6) > 1e-9 {
		t.Errorf("letter spacing %v and word spacing %v, want 4 and 6", ts.LetterSpacing, ts.WordSpacing)
	}
	if ts.Settings == nil || len(ts.Settings.Features) == 0 {
		t.Error("spaced letters keep their ligatures")
	}
}
