package sheet

import (
	"context"
	"math"
	"sort"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TextIndex is where the paragraphs of a drawing's text sit, laid out at
// one width: a number a paragraph, so that a page lays out only the
// paragraphs it shows ([TextLines.Lay]) and a drawing whose text runs
// over many pages is not laid out whole on each.
//
// # Corpus evidence
//
//   - probe, xlsx: 4,000 one-row text boxes of 40 paragraphs each, their
//     text over 16 pages, print in 15 s where laying out each page's
//     text whole took 65 s; 200 boxes of 2,000 paragraphs over 22 pages
//     in 3.5 s where it took 74 s.
type TextIndex struct {
	// width is the width the lines wrap at, avail the width they align
	// in.
	width, avail float64
	// at holds, for each paragraph and one past the last, how far below
	// the top of the text its lines start: the paragraph p takes at[p] to
	// at[p+1].
	at []float64
	// Height is the height of the lines, which anchors the text.
	Height float64
	// X0 and X1 are how far the lines reach across from the left inset,
	// Y1 how far down from the top their last descent reaches.
	X0, X1, Y1 float64
	// Inked is Y1 of the last line that is not blank, 0 when all are.
	Inked float64
	// Lines reports whether the text sets a line.
	Lines bool
}

// textIndexCost is what a [TextIndex] costs the budget beside its
// offsets, 8 bytes each.
const textIndexCost = 128

// manyGlyphs is how many glyphs of a paragraph, or of a run, make it long: a
// drawing keeps the lines of a long paragraph larger than a page for the next
// one ([TextLines]), and a page takes the part of a long run it shows
// ([Band.Part]).
const manyGlyphs = 256

// TextLines lays out the text of one drawing for the pages that show it: where
// its paragraphs sit, and the lines of the long ones a page shows a part of,
// charged to the conversion's budget until it ends. So a text drawn on each of
// many pages is laid out about twice, not once a page. Any page may call it.
type TextLines struct {
	mu   sync.Mutex
	idx  *TextIndex
	kept map[int][]text.Line
}

// index returns the index of the text laid out width wide, aligned in
// avail, nil when none is kept.
func (k *TextLines) index(width, avail float64) *TextIndex {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.idx != nil && k.idx.width == width && k.idx.avail == avail {
		return k.idx
	}
	return nil
}

// put keeps idx in place of the last index and of the lines laid out at its
// width.
func (k *TextLines) put(mem *limits.Budget, idx *TextIndex) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, ls := range k.kept {
		mem.Release(linesCost(ls))
	}
	k.idx, k.kept = idx, nil
}

// lines returns the lines kept of paragraph p of the text of idx.
func (k *TextLines) lines(idx *TextIndex, p int) []text.Line {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.idx != idx {
		return nil
	}
	return k.kept[p]
}

// keep keeps the lines ls of paragraph p of the text of idx.
func (k *TextLines) keep(mem *limits.Budget, idx *TextIndex, p int, ls []text.Line) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.idx != idx || k.kept[p] != nil || !mem.Take(1, linesCost(ls), "the text of drawings") {
		return
	}
	if k.kept == nil {
		k.kept = map[int][]text.Line{}
	}
	k.kept[p] = ls
}

// linesCost returns what the lines ls cost the budget.
func linesCost(ls []text.Line) int64 {
	runs, glyphs := int64(len(ls)), 0
	for _, l := range ls {
		runs += int64(len(l.Runs))
		glyphs += lineGlyphs(l)
	}
	return limits.TextCost(runs, int64(glyphs))
}

// lineGlyphs returns how many glyphs l holds.
func lineGlyphs(l text.Line) int {
	n := 0
	for _, r := range l.Runs {
		n += len(r.Glyphs)
	}
	return n
}

// Band is the stretch of a text's lines a page needs, in the text's own
// coordinates, unturned: the paragraphs that reach from Y0 to Y1 are laid
// out, the others left out, and the page shows them from X0 to X1. All lays
// out every paragraph.
type Band struct {
	X0, Y0, X1, Y1 float64
	All            bool
}

// EveryLine is the band of a layout that sets every line, NoLine that of
// one that sets none but the index's.
var (
	EveryLine = Band{All: true}
	NoLine    = Band{X0: math.Inf(1), Y0: math.Inf(1), X1: math.Inf(-1), Y1: math.Inf(-1)}
)

// BandOf returns the band of a text whose lines map onto the page through
// m, for a page region that shows area, in the page's coordinates:
// [EveryLine] when m does not invert or area is not finite.
func BandOf(area typeset.Rect, m typeset.Matrix) Band {
	det := float64(m.A*m.D) - float64(m.B*m.C)
	if det == 0 || !numeric.Finite(det) || !finiteRect(area) {
		return EveryLine
	}
	a, b, c, d := m.D/det, -m.B/det, -m.C/det, m.A/det
	inv := typeset.Matrix{A: a, B: b, C: c, D: d, E: -(float64(m.E*a) + float64(m.F*c)), F: -(float64(m.E*b) + float64(m.F*d))}
	r := inv.Bounds(area)
	if !(r.Width >= 0 && r.Height >= 0) {
		return EveryLine
	}
	return Band{X0: r.X, Y0: r.Y, X1: r.X + r.Width, Y1: r.Y + r.Height}
}

// finiteRect reports a rectangle of finite numbers.
func finiteRect(r typeset.Rect) bool {
	return numeric.Finite(r.X) && numeric.Finite(r.Y) && numeric.Finite(r.Width) && numeric.Finite(r.Height)
}

// Part returns the glyph runs of the line l whose baseline starts at (x, y),
// as [text.Line.At] does, without the glyphs of a long run that lie more than
// two ems past the sides of b: a line over many pages writes on each what the
// page shows of it.
func (b Band) Part(l *text.Line, x, y float64) []typeset.Fragment {
	runs := l.At(x, y)
	if b.All {
		return runs
	}
	out := runs[:0]
	for _, f := range runs {
		t, ok := f.(*typeset.Text)
		if !ok || len(t.Glyphs) <= manyGlyphs || t.HScale != 0 && t.HScale != 1 {
			out = append(out, f)
			continue
		}
		first, last, past := len(t.Glyphs), -1, 2*t.Size
		for i, g := range t.Glyphs {
			if at := t.Origin.X + g.X; at >= b.X0-past && at <= b.X1+past {
				first, last = min(first, i), i
			}
		}
		if last >= 0 {
			t.SliceGlyphs(first, last+1)
			out = append(out, t)
		}
	}
	return out
}

// TextLayout is a text [TextLines.Lay] lays out: what its lines are and where
// they start.
type TextLayout struct {
	// Paras is how many paragraphs the text has.
	Paras int
	// Width is the width the lines wrap at, Avail the width they align in.
	Width, Avail float64
	// Lines lays out paragraph p, none when it does not lay out.
	Lines func(p int) []text.Line
	// Shift is how far right of the left inset a line of paragraph p starts,
	// width wide; nil starts every line there.
	Shift func(p int, width float64) float64
	// Top is where lines height high start.
	Top func(height float64) float64
	// Reach is how far past its lines' box a paragraph draws.
	Reach float64
	// Whole sets every line of a paragraph that reaches the band, those that
	// do not themselves included.
	Whole bool
}

// TextLine is a line of a drawing's text where [TextLines.Lay] sets it: the
// paragraph it belongs to and its baseline.
type TextLine struct {
	text.Line
	Para int
	Y    float64
}

// Lay returns the lines of the paragraphs of t that reach b, the text's index
// and the top its lines start from. The index is nil once ctx ends before the
// text is laid out.
//
// The first layout at a width lays every paragraph out and indexes where
// each sits ([TextIndex]); a later one lays out only the paragraphs that
// reach b, each from where the index puts it, and a long one the page shows a
// part of once. Every layout places a paragraph's lines from its indexed start,
// so a page sets the lines it shares with another alike.
func (k *TextLines) Lay(ctx context.Context, t TextLayout, b Band) ([]TextLine, *TextIndex, float64) {
	type laid struct {
		para  int
		lines []text.Line
	}
	var paras []laid
	mem := limits.BudgetFrom(ctx)
	idx := k.index(t.Width, t.Avail)
	first, last := 0, t.Paras
	if idx == nil {
		idx = &TextIndex{width: t.Width, avail: t.Avail, at: make([]float64, t.Paras+1), X0: math.Inf(1), X1: math.Inf(-1)}
		cursor := 0.0
		for p := range t.Paras {
			if ctx.Err() != nil {
				return nil, nil, 0
			}
			idx.at[p] = cursor
			ls := t.Lines(p)
			for _, l := range ls {
				idx.Height += l.Ascent + l.Descent + l.LineGap
				x := 0.0
				if t.Shift != nil {
					x = t.Shift(p, l.Width)
				}
				idx.X0, idx.X1 = min(idx.X0, x), max(idx.X1, x+l.Width)
				idx.Y1 = cursor + l.Ascent + l.Descent
				if len(l.Runs) > 0 {
					idx.Inked = idx.Y1
				}
				cursor += l.Ascent + l.Descent + l.LineGap
				idx.Lines = true
			}
			if b != NoLine {
				paras = append(paras, laid{p, ls})
			}
		}
		idx.at[t.Paras] = cursor
		if mem.Take(int64(len(idx.at)), 8, "shape text index") && mem.Take(1, textIndexCost, "shape text index") {
			k.put(mem, idx)
		}
		last = 0
	}
	top := t.Top(idx.Height)
	if last > 0 && !b.All {
		// The paragraphs that reach the band, found by where the index
		// puts them: their starts grow down the text.
		first = sort.Search(t.Paras, func(p int) bool { return top+idx.at[p+1]+t.Reach >= b.Y0 })
		last = first + sort.Search(t.Paras-first, func(p int) bool { return !(top+idx.at[first+p]-t.Reach <= b.Y1) })
	}
	for p := first; p < last; p++ {
		if ctx.Err() != nil {
			return nil, idx, top
		}
		ls := k.lines(idx, p)
		if ls == nil {
			ls = t.Lines(p)
			glyphs, widest := 0, 0.0
			for _, l := range ls {
				glyphs += lineGlyphs(l)
				widest = max(widest, l.Width)
			}
			if glyphs > manyGlyphs && (widest > b.X1-b.X0 || idx.at[p+1]-idx.at[p] > b.Y1-b.Y0) {
				k.keep(mem, idx, p, ls)
			}
		}
		paras = append(paras, laid{p, ls})
	}
	n := 0
	for _, pl := range paras {
		n += len(pl.lines)
	}
	out := make([]TextLine, 0, n)
	for _, pl := range paras {
		y := top + idx.at[pl.para]
		for _, l := range pl.lines {
			y += l.Ascent
			if t.Whole || b.All || y+t.Reach >= b.Y0 && y-t.Reach <= b.Y1 {
				out = append(out, TextLine{Line: l, Para: pl.para, Y: y})
			}
			y += l.Descent + l.LineGap
		}
	}
	return out, idx, top
}
