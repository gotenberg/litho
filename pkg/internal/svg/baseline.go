package svg

import (
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// baseline is a baseline of a font that dominant-baseline or
// alignment-baseline names (SVG 2, 11.10.2; CSS Inline 3, 4.2).
type baseline uint8

const (
	// baselineAuto is the alphabetic baseline as a dominant baseline, and
	// the element's dominant one as its alignment.
	baselineAuto baseline = iota
	baselineAlphabetic
	baselineMiddle
	baselineCentral
	baselineHanging
	baselineMathematical
	baselineIdeographic
	baselineBeforeEdge
	baselineAfterEdge
)

// dominantBaselines and alignmentBaselines are the values Chromium reads
// of each property, its names of SVG 1.1, 10.9.2: text-top and text-bottom,
// which CSS Inline 3 has in their place, are invalid there. no-change and
// reset-size keep the parent's baseline.
var (
	dominantBaselines = map[string]baseline{
		"auto": baselineAuto, "use-script": baselineAlphabetic, "alphabetic": baselineAlphabetic, "middle": baselineMiddle,
		"central": baselineCentral, "hanging": baselineHanging, "mathematical": baselineMathematical,
		"ideographic": baselineIdeographic, "text-before-edge": baselineBeforeEdge, "text-after-edge": baselineAfterEdge,
	}
	alignmentBaselines = map[string]baseline{
		"auto": baselineAuto, "baseline": baselineAuto, "alphabetic": baselineAlphabetic, "middle": baselineMiddle,
		"central": baselineCentral, "hanging": baselineHanging, "mathematical": baselineMathematical,
		"ideographic": baselineIdeographic, "before-edge": baselineBeforeEdge, "text-before-edge": baselineBeforeEdge,
		"after-edge": baselineAfterEdge, "text-after-edge": baselineAfterEdge,
	}
)

// shiftKind says what a baseline-shift moves the text by (SVG 2, 11.10.3).
type shiftKind uint8

const (
	// shiftLength is the length the shift holds, 0 for baseline.
	shiftLength shiftKind = iota
	shiftSub
	shiftSuper
)

// baselineShift is the baseline-shift property.
type baselineShift struct {
	kind shiftKind
	by   length
}

// applyBaseline sets the baseline property prop of st to v, and reports
// whether v is valid.
func (st *style) applyBaseline(prop, v string, parent *style) bool {
	k := strings.ToLower(v)
	switch prop {
	case "dominant-baseline":
		if k == "no-change" || k == "reset-size" {
			st.dominant = baselineAuto
			if parent != nil {
				st.dominant = parent.dominant
			}
			return true
		}
		b, ok := dominantBaselines[k]
		if ok {
			st.dominant = b
		}
		return ok
	case "alignment-baseline":
		b, ok := alignmentBaselines[k]
		if ok {
			st.alignment = b
		}
		return ok
	}
	switch k {
	case "baseline":
		st.shift = baselineShift{}
	case "sub":
		st.shift = baselineShift{kind: shiftSub}
	case "super":
		st.shift = baselineShift{kind: shiftSuper}
	default:
		l, ok := parseCSSLength(v)
		if !ok {
			return false
		}
		st.shift = baselineShift{by: l}
	}
	return true
}

// textLine is what places the inline boxes of a text element across its
// line: the elements inside it that hold characters (SVG 2, 11.4).
type textLine struct {
	// root is the style of the text element, and unit the number of CSS
	// pixels of the drawing's viewport a user unit covers, 0 for unknown.
	root *style
	unit float64
	// shift is the sum of the baseline shifts of the elements entered,
	// downward, and rise how far below the line the alphabetic baseline of
	// the characters of the last one lies.
	shift, rise float64
}

// dominantIn returns the dominant baseline of an element styled st in a text of
// the writing mode m: that of auto is the central one where the characters of a
// vertical text may stand upright (SVG 2, 11.10.2).
func (st *style) dominantIn(m css.WritingMode) baseline {
	if st.dominant == baselineAuto && st.orientation(m) != text.OrientNone {
		return baselineCentral
	}
	return st.dominant
}

// enterBox returns l for the characters of the element styled st, inside the
// ones entered already.
//
// Each element aligns on its own baselines, in its own font: its
// alignment-baseline, else its dominant-baseline, which it inherits. A
// parent's alignment moves no child, its baseline shift does. Chromium sets
// the text element itself at its exact place, and rounds the place of each
// box inside it to whole pixels, measured from the dominant baseline of the
// text element; what the box's own dominant baseline adds to that is not
// rounded, and nothing is in a vertical text.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 places 250 texts of Liberation Sans, Serif
//     and Mono, DejaVu Sans and Serif, Carlito and Noto Sans, of 7 to 40 px,
//     under view boxes and transforms of 0.1 to 4 times, at these baselines:
//     a tspan of 15 px under a central text at 6 px where its own metrics
//     give 5.5, and at 5.5 under an alphabetic text; one shifted by 3.3 at
//     3, and by 3.3 twice at 7.
func (r *renderer) enterBox(l textLine, st *style) textLine {
	plain := func(b baseline) bool { return b == baselineAuto || b == baselineAlphabetic }
	dominant, root := st.dominantIn(l.root.writing), l.root.dominantIn(l.root.writing)
	if plain(root) && plain(dominant) && plain(st.alignment) && st.shift == (baselineShift{}) && l.shift == 0 {
		l.rise = 0
		return l
	}
	// The place depends on the size the drawing is shown at.
	r.hostUsed = true
	switch st.shift.kind {
	case shiftSub:
		_, ascent, descent := r.lineMetrics(st, l.unit)
		l.shift += float64((ascent + descent) / 2)
	case shiftSuper:
		_, ascent, descent := r.lineMetrics(st, l.unit)
		l.shift -= float64((ascent + descent) / 2)
	case shiftLength:
		// A percentage is of the font size, as a length in em is.
		lc := r.lc(st)
		lc.vw = st.fontSize
		l.shift -= st.shift.by.resolve(lc, axisX)
	}
	own := r.baselineOf(st, dominant, l.unit)
	align := own
	if st.alignment != baselineAuto {
		align = r.baselineOf(st, st.alignment, l.unit)
	}
	if st == l.root {
		l.rise = align + l.shift
		return l
	}
	if l.root.writing != css.HorizontalTB {
		l.rise = align + l.shift
		return l
	}
	line := r.baselineOf(st, root, l.unit)
	l.rise = onGrid(line+align-own+l.shift, l.unit) + own - line
	return l
}

// onGrid rounds v user units to whole CSS pixels, unit of them a user unit.
func onGrid(v, unit float64) float64 {
	if !numeric.PositiveFinite(unit) {
		return v
	}
	return math.Floor(float64(v*unit)+0.5) / unit
}

// minHintedPx is the font size from which Chromium hints the glyph it
// measures the x-height of a font by.
const minHintedPx = 8

// lineMetrics returns the first font of st, and its ascent and descent in
// user units, rounded to the pixels unit gives as Blink rounds them
// ([onGrid]); nil and 0 without a font.
func (r *renderer) lineMetrics(st *style, unit float64) (fc *text.Face, ascent, descent float64) {
	fonts := r.d.opts.Fonts
	if fonts == nil || !numeric.PositiveFinite(st.fontSize) {
		return nil, 0, 0
	}
	fc = fonts.Match(textStyle(st, fonts, r.d.opts.Fallback))
	if fc == nil {
		return nil, 0, 0
	}
	m := fc.Metrics(st.fontSize)
	return fc, onGrid(m.Ascent, unit), onGrid(m.Descent, unit)
}

// xHeight is the x-height of a face, a fraction of its em, and whether its
// tables record it.
type xHeight struct {
	em       float64
	recorded bool
}

// xHeightOf returns the x-height of fc at size, in user units.
//
// Where the face records none, Chromium measures its x, which hinting grows
// to whole pixels.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 sets dominant-baseline: middle at half of 7,
//     8, 9, 10 and 11 px for DejaVu Sans of 13, 14, 15, 18 and 20 px, whose x
//     is 0.547 em high, at half of 5 px for 8 and 9 px, and at half of 3.83
//     px for 7 px; 38 of 40 sizes of DejaVu Sans and Serif follow this rule.
func (r *renderer) xHeightOf(fc *text.Face, size, unit float64) float64 {
	x, ok := r.xHeights[fc]
	if !ok {
		x.em, x.recorded = fc.XHeight()
		if r.xHeights == nil {
			r.xHeights = map[*text.Face]xHeight{}
		}
		r.xHeights[fc] = x
	}
	h := float64(x.em * size)
	if !x.recorded && numeric.PositiveFinite(unit) && size*unit >= minHintedPx {
		return math.Ceil(float64(h*unit)-0.2) / unit
	}
	return h
}

// baselineOf returns how far below its place the alphabetic baseline of text
// styled st lies when its baseline b is there, in user units: b's distance
// above the alphabetic one. Chromium takes every one from the ascent, the
// descent and the x-height, not from the font's own baseline table.
func (r *renderer) baselineOf(st *style, b baseline, unit float64) float64 {
	if b == baselineAuto || b == baselineAlphabetic {
		return 0
	}
	fc, ascent, descent := r.lineMetrics(st, unit)
	if fc == nil {
		return 0
	}
	switch b {
	case baselineMiddle:
		return r.xHeightOf(fc, st.fontSize, unit) / 2
	case baselineCentral:
		return (ascent - descent) / 2
	case baselineHanging:
		return float64(ascent * 0.8)
	case baselineMathematical:
		return ascent / 2
	case baselineBeforeEdge:
		return ascent
	case baselineIdeographic, baselineAfterEdge:
		return -descent
	case baselineAuto, baselineAlphabetic:
	}
	return 0
}

// unitOf returns how many CSS pixels of the drawing's viewport a unit of a
// user space covers, which m maps to that of the element being drawn: the
// root of the mean square of what its transform does to a unit along x and
// along y, as Chromium scales a font to draw it.
func (r *renderer) unitOf(m typeset.Matrix) float64 {
	m = m.Then(r.ctm).Then(r.host)
	return math.Sqrt((float64(m.A*m.A) + float64(m.B*m.B) + float64(m.C*m.C) + float64(m.D*m.D)) / 2)
}
