package layout

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/textdeco"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// inkGaps returns the gaps, as left and right edges in page coordinates
// in increasing order, that an underline or overline from top to bottom
// leaves where it crosses the glyphs of runs of line l, moved by dx and
// dy (CSS Text Decoration 4, 2.10.5): from the leftmost to the rightmost
// point of each glyph's outline inside the line, widened on each side by
// the line's thickness up to [textdeco.MaxInkDilation]. A run whose
// text-decoration-skip-ink is none adds no gap. Auto, which lets the user
// agent choose, skips as Chromium does with [Options.BrowserRules], every
// glyph but those of Han, kana, Bopomofo and Hangul characters, and
// skips none without, as Word and LibreOffice draw underlines.
func (p *painter) inkGaps(runs []*lineItem, l *lineBox, dx, dy, top, bottom float64) [][2]float64 {
	widen := min(bottom-top, textdeco.MaxInkDilation)
	var gaps [][2]float64
	var ops []typeset.PathOp
	for _, it := range runs {
		t := it.text
		mode := it.box.st.TextDecorationSkipInk
		if t == nil || t.Face == nil || mode == css.SkipInkNone || mode == css.SkipInkAuto && !p.blink() {
			continue
		}
		f := p.outlineFace(t.Face)
		if f == nil || f.Upem() == 0 {
			continue
		}
		k := t.Size / float64(f.Upem())
		hs := hscale(t)
		x0, y0 := l.x+t.Origin.X+dx, l.y+t.Origin.Y+dy
		for i, g := range t.Glyphs {
			if mode == css.SkipInkAuto && textdeco.Ideographic(t.GlyphText(i)) {
				continue
			}
			y := y0 + t.GlyphY(i)
			if o := f.outline(g.GID); y-float64(o.yMin*k) <= top || y-float64(o.yMax*k) >= bottom {
				// Most letters end above the line under them.
				continue
			}
			ops = appendGlyph(ops[:0], f, g.GID, x0+float64(g.X*hs), y, k, hs, t.Skew)
			if lo, hi, ok := textdeco.Crossing(ops, top, bottom); ok {
				gaps = append(gaps, [2]float64{lo - widen, hi + widen})
			}
		}
	}
	textdeco.SortGaps(gaps)
	return gaps
}
