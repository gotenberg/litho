package sheet

import (
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// textOf returns a layout of paras paragraphs of rows lines each, high points
// high and wide points wide, of glyphs glyphs, and counts in laid the
// paragraphs it lays out.
func textOf(paras, rows, glyphs int, wide, high float64, laid *int) TextLayout {
	return TextLayout{
		Paras: paras,
		Lines: func(int) []text.Line {
			*laid++
			r := &typeset.Text{Size: high, Color: typeset.Color{A: 1}}
			for i := range glyphs {
				r.AddGlyph(1, wide*float64(i)/float64(glyphs), 0, "a")
			}
			return slices.Repeat([]text.Line{{Runs: []*typeset.Text{r}, Width: wide, Ascent: high}}, rows)
		},
		Top:   func(float64) float64 { return 0 },
		Reach: high,
	}
}

// TestTextLines_LaysOutOnce lays the text of one drawing out for the pages it
// runs over: a long paragraph, across or down, is laid out to be measured and
// once to be drawn, and each of many paragraphs about as often.
func TestTextLines_LaysOutOnce(t *testing.T) {
	const pages = 200
	for _, tt := range []struct {
		name                string
		paras, rows, glyphs int
		wide, high, dx, dy  float64
		most, lines         int
	}{
		{name: "a line across the pages", paras: 1, rows: 1, glyphs: 5000, wide: 100 * pages, high: 10, dx: 100, most: 2, lines: 1},
		{name: "a paragraph down the pages", paras: 1, rows: 10 * pages, glyphs: 5, wide: 50, high: 10, dy: 100, most: 2, lines: 13},
		{name: "many paragraphs", paras: 10 * pages, rows: 1, glyphs: 5, wide: 50, high: 10, dy: 100, most: 10*pages + 15*pages, lines: 13},
	} {
		laid := 0
		var k TextLines
		l := textOf(tt.paras, tt.rows, tt.glyphs, tt.wide, tt.high, &laid)
		if _, idx, _ := k.Lay(t.Context(), l, NoLine); idx == nil || idx.X1 != tt.wide || idx.Inked != tt.high*float64(tt.paras*tt.rows) {
			t.Fatalf("%s: index %+v", tt.name, idx)
		}
		for p := range pages {
			b := BandOf(typeset.Rect{X: tt.dx * float64(p), Y: tt.dy * float64(p), Width: 100, Height: 100}, typeset.Identity)
			lines, _, _ := k.Lay(t.Context(), l, b)
			if len(lines) == 0 || len(lines) > tt.lines {
				t.Fatalf("%s: page %d has %d lines, want 1 to %d", tt.name, p, len(lines), tt.lines)
			}
		}
		if laid > tt.most {
			t.Errorf("%s: laid out %d paragraphs, want %d at most", tt.name, laid, tt.most)
		}
	}
}

// TestTextLines_Charged checks that the lines a drawing keeps are charged to
// the budget, given back when its text is laid out at another width, and that a
// text too long for it is refused.
func TestTextLines_Charged(t *testing.T) {
	laid := 0
	l := textOf(1, 1, 5000, 10000, 10, &laid)
	page := BandOf(typeset.Rect{Width: 100, Height: 100}, typeset.Identity)
	cost := limits.TextCost(2, 5000)
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 2 * cost})
	defer done()
	var k TextLines
	k.Lay(ctx, l, NoLine)
	before := mem.Held()
	k.Lay(ctx, l, page)
	if held := mem.Held() - before; held != cost {
		t.Errorf("the lines kept charge %d bytes, want %d", held, cost)
	}
	l.Width = 7
	k.Lay(ctx, l, NoLine)
	if held := mem.Held() - 2*before; held != 0 {
		t.Errorf("%d bytes stay charged for the lines of another width", held)
	}
	short, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: cost})
	defer done()
	var none TextLines
	none.Lay(short, l, NoLine)
	if none.Lay(short, l, page); mem.Err() == nil {
		t.Error("lines past the budget are kept")
	}
}

// TestBand_Part checks what a page writes of a line: a run of few glyphs whole,
// and of a long one the glyphs the page shows and a few beside them.
func TestBand_Part(t *testing.T) {
	laid := 0
	b := BandOf(typeset.Rect{X: 500, Width: 100, Height: 100}, typeset.Translate(0, 20))
	if b.Y0 != -20 || b.Y1 != 80 {
		t.Fatalf("band %+v", b)
	}
	for _, tt := range []struct{ glyphs, first, last int }{{200, 0, 199}, {1000, 48, 62}} {
		line := textOf(1, 1, tt.glyphs, 10*float64(tt.glyphs), 10, &laid).Lines(0)[0]
		frags := b.Part(&line, 0, 30)
		if len(frags) != 1 {
			t.Fatalf("%d runs, want 1", len(frags))
		}
		r := frags[0].(*typeset.Text)
		if first, last := r.Glyphs[0].X, r.Glyphs[len(r.Glyphs)-1].X; first != float64(10*tt.first) || last != float64(10*tt.last) || r.GlyphText(0) != "a" {
			t.Errorf("%d glyphs: from %g to %g, want %d to %d", tt.glyphs, first, last, 10*tt.first, 10*tt.last)
		}
		if len(line.Runs[0].Glyphs) != tt.glyphs {
			t.Errorf("the line lost glyphs: %d of %d", len(line.Runs[0].Glyphs), tt.glyphs)
		}
	}
	line := textOf(1, 1, 1000, 10000, 10, &laid).Lines(0)[0]
	if frags := b.Part(&line, 20000, 30); len(frags) != 0 {
		t.Errorf("%d runs of a line past the page", len(frags))
	}
	for _, a := range []typeset.Rect{{Width: math.Inf(1)}, {X: math.NaN()}} {
		if got := BandOf(a, typeset.Identity); got != EveryLine {
			t.Errorf("area %+v: band %+v, want every line", a, got)
		}
	}
	if got := BandOf(typeset.Rect{Width: 1, Height: 1}, typeset.Matrix{A: 1, B: 1, C: 1, D: 1}); got != EveryLine {
		t.Errorf("a flat matrix: band %+v, want every line", got)
	}
}
