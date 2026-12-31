// Package textdeco draws the lines of text-decoration as Blink does: the
// dashes and the waves of its styles, and the gaps an underline or an overline
// leaves around the glyphs it crosses (CSS Text Decoration 3, 2.3; CSS Text
// Decoration 4, 2.10.5). Packages layout and svg place the lines. Every length
// is in points.
package textdeco

import (
	"cmp"
	"math"
	"slices"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Dashes returns the dash array of a dashed decoration line w long
// and thick thick, as Blink strokes it (StyledStrokeData): dashes of three
// thicknesses and gaps of two, or of two and one from 3px up; the gap
// stretched or shrunk so the line starts and ends on a whole dash; two
// dashes scaled to fit a line too short for more, and a solid line for one
// too short for two.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 draws 200px
//     dashed underlines of 1, 2, 3, 4, 6 and 8px as 40, 20, 23, 17, 11 and
//     9 dashes of 3, 6, 6, 8, 12 and 16px, the first and last at the ends.
func Dashes(w, thick float64) []float64 {
	t := thick / css.Pt
	length, gap := 3*t, 2*t
	if t >= 3 {
		length, gap = 2*t, t
	}
	n := w / css.Pt
	switch {
	case n <= 2*length:
		return nil
	case n <= float64(2*length)+gap:
		k := n / (float64(2*length) + gap)
		return []float64{float64(length*k) * css.Pt, float64(gap*k) * css.Pt}
	}
	return []float64{length * css.Pt, fitGap(n, length, gap) * css.Pt}
}

// fitGap returns the gap nearest to gap that starts and ends a line of n on
// a whole dash of length.
func fitGap(n, length, gap float64) float64 {
	fewer := math.Floor((n + gap) / (length + gap))
	shortGap := (n - float64(fewer*length)) / (fewer - 1)
	longGap := (n - float64((fewer+1)*length)) / fewer
	if longGap <= 0 || math.Abs(shortGap-gap) < math.Abs(longGap-gap) {
		return shortGap
	}
	return longGap
}

// Dots returns the distance between the centers of the round dots of a dotted
// line w long and thick thick, of more than 3px, as Blink strokes it: the dots
// stand a thickness apart, the gap fitted as that of [Dashes] is. A line too
// short for two holds one.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws a dotted underline 43px long and 5px
//     thick as 5 discs 9.49px apart, and one 75px long and 4px thick as 10
//     discs 7.88px apart, the first and last at the ends.
func Dots(w, thick float64) float64 {
	n, t := w/css.Pt, thick/css.Pt
	if n < float64(2*t) {
		return 2 * w
	}
	return (fitGap(n, t, t) + t - dotSlack) * css.Pt
}

// dotSlack is what Blink takes off the distance of two dots, in pixels, for
// the last one not to be lost to rounding.
const dotSlack = 0.01

// Wave is the curve of a wavy decoration line: one cubic Bézier a
// wavelength, both control points at its middle, Control above and below
// its axis, the axis Offset from the line's top.
type Wave struct {
	Length, Control, Offset float64
}

// waveCrest is how far a [Wave] reaches from its axis, as a fraction of
// its control distance: the extremum of 3t(1-t)(1-2t), at t = (3-√3)/6.
const waveCrest = 0.28867513459481287

// WaveOf returns the wave of a decoration line thick thick, as Blink
// draws it (MakeWave): a wavelength of 1 + 2·round(2t + 0.5) pixels and a
// control distance of 0.5 + round(3t + 0.5) for a thickness of t pixels,
// at least 1; the axis half a pixel below the line's top, moved a
// thickness and a pixel down for an underline and up for an overline.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 draws wavy
//     underlines of 1, 2, 3, 4 and 6px with wavelengths of 7, 11, 15, 19
//     and 27px and crests 2.4, 4.2, 5.8, 7.7 and 11.1px apart, the first
//     half wave below its axis.
func WaveOf(thick float64, under, through bool) Wave {
	t := max(1, thick/css.Pt)
	w := Wave{
		Length:  (1 + float64(2*math.Round(float64(2*t)+0.5))) * css.Pt,
		Control: (0.5 + math.Round(float64(3*t)+0.5)) * css.Pt,
		Offset:  0.5 * css.Pt,
	}
	switch {
	case through:
	case under:
		w.Offset += thick + css.Pt
	default:
		w.Offset -= thick + css.Pt
	}
	return w
}

// Reach returns how far the wave, stroked thick thick, paints from its axis.
func (w Wave) Reach(thick float64) float64 {
	return float64(waveCrest*w.Control) + float64(thick/2)
}

// Ops returns the curves of w from x0 to x1 about the axis at mid, whole
// wavelengths counted from origin, where a wave starts on its axis bound
// down: the caller clips them to x0 and x1.
func (w Wave) Ops(origin, x0, x1, mid float64) []typeset.PathOp {
	first := 0
	if x0 > origin {
		first = numeric.ClampInt((x0-origin)/w.Length, 0, MaxSegments)
	}
	x := origin + float64(float64(first)*w.Length)
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: mid}}}}
	for n := 0; n < MaxSegments && x < x1; n++ {
		c := x + float64(w.Length/2)
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: c, Y: mid + w.Control}, {X: c, Y: mid - w.Control}, {X: x + w.Length, Y: mid}}})
		x += w.Length
	}
	return ops
}

// MaxSegments bounds the segments of one wavy decoration line. Anti-DoS
// guard, not spec-mandated: a line item is at most a page wide, and 10,000
// segments draw a wave of one-point thickness 20,000 points long.
const MaxSegments = 10_000

// MaxInkDilation is the most an underline or overline stops short of a
// glyph it skips, in points: Chromium widens each gap by the line's
// thickness up to 13 CSS pixels.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) leaves 1, 4, 10 and 13px
//     between an Ahem glyph and underlines 1, 4, 10 and 20px thick.
const MaxInkDilation = 13 * css.Pt

// slack is the depth below which a glyph that enters a line does not count as
// crossing it.
const slack = 0.01

// curveSteps is the number of chords a glyph's curve is cut into to find
// where it crosses a decoration line.
const curveSteps = 8

// Ideographic reports characters that are all Han, Hiragana, Katakana,
// Bopomofo or Hangul, whose glyphs an underline of skip-ink auto crosses
// in Chromium; false for none.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) draws an auto underline
//     through Han, kana and Hangul glyphs, and skips Latin, Cyrillic and
//     Arabic ones, a Latin letter between two Han ones and a Latin letter
//     a CJK face draws included; skip-ink all skips them all.
func Ideographic(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo, unicode.Hangul) {
			return false
		}
	}
	return true
}

// Crossing returns the leftmost and rightmost points of the outline ops
// strictly between top and bottom, false when it does not enter that
// band.
func Crossing(ops []typeset.PathOp, top, bottom float64) (float64, float64, bool) {
	lo, hi, ok := 0.0, 0.0, false
	seg := func(a, b typeset.Point) {
		if max(a.Y, b.Y) <= top+slack || min(a.Y, b.Y) >= bottom-slack {
			return
		}
		xs := [2]float64{a.X, b.X}
		if a.Y != b.Y {
			at := func(y float64) float64 { return a.X + (b.X-a.X)*(y-a.Y)/(b.Y-a.Y) }
			ya, yb := min(max(a.Y, top), bottom), min(max(b.Y, top), bottom)
			xs = [2]float64{at(ya), at(yb)}
		}
		for _, x := range xs {
			if !ok {
				lo, hi, ok = x, x, true
				continue
			}
			lo, hi = min(lo, x), max(hi, x)
		}
	}
	var start, cur typeset.Point
	for _, op := range ops {
		switch op.Kind {
		case typeset.MoveTo:
			start, cur = op.P[0], op.P[0]
		case typeset.LineTo:
			seg(cur, op.P[0])
			cur = op.P[0]
		case typeset.CurveTo:
			prev := cur
			for i := 1; i <= curveSteps; i++ {
				u := float64(float64(i) / curveSteps)
				v := 1 - u
				q := typeset.Point{
					X: float64(v*v*v*cur.X) + float64(3*v*v*u*op.P[0].X) + float64(3*v*u*u*op.P[1].X) + float64(u*u*u*op.P[2].X),
					Y: float64(v*v*v*cur.Y) + float64(3*v*v*u*op.P[0].Y) + float64(3*v*u*u*op.P[1].Y) + float64(u*u*u*op.P[2].Y),
				}
				seg(prev, q)
				prev = q
			}
			cur = op.P[2]
		case typeset.ClosePath:
			seg(cur, start)
			cur = start
		}
	}
	return lo, hi, ok
}

// SortGaps sorts gaps by their left edge, as [Pieces] reads them.
func SortGaps(gaps [][2]float64) {
	slices.SortFunc(gaps, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
}

// Pieces returns the parts of [x0, x1] outside gaps, sorted by their left
// edge.
func Pieces(x0, x1 float64, gaps [][2]float64) [][2]float64 {
	out := make([][2]float64, 0, len(gaps)+1)
	at := x0
	for _, g := range gaps {
		if g[1] <= at {
			continue
		}
		if g[0] >= x1 {
			break
		}
		if g[0] > at {
			out = append(out, [2]float64{at, g[0]})
		}
		at = g[1]
	}
	if at < x1 {
		out = append(out, [2]float64{at, x1})
	}
	return out
}
