package slides

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// ahem returns the repository's own test font, whose every glyph is a square.
func ahem(t testing.TB) *text.Fonts {
	t.Helper()
	f, err := text.NewFonts(t.Context(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil {
		t.Fatalf("NewFonts: %v", err)
	}
	return f
}

// drawnCount returns the glyphs of the texts of frags and their paths.
func drawnCount(frags []typeset.Fragment) (glyphs, paths int) {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			glyphs += len(v.Glyphs)
		case *typeset.Path:
			paths++
		case *typeset.Group:
			g, p := drawnCount(v.Content)
			glyphs, paths = glyphs+g, paths+p
		}
	}
	return glyphs, paths
}

// TestConvert_IsWhole draws slides that hold more than any slide shows:
// nothing of them is left out.
func TestConvert_IsWhole(t *testing.T) {
	t.Parallel()
	st := RunStyle{Families: []string{"Ahem"}, Size: 1, Color: css.Color{A: 1}}
	square := &Shape{Box: typeset.Rect{X: 1, Y: 1, Width: 10, Height: 10}, Fill: Fill{Kind: FillSolid, Color: css.Color{R: 1, A: 1}}}
	flood := &Slide{}
	for range 20_000 {
		flood.Shapes = append(flood.Shapes, square)
	}
	nested := square
	for range 100 {
		nested = &Shape{Kind: KindGroup, Box: typeset.Rect{Width: 100, Height: 100}, Child: typeset.Rect{Width: 100, Height: 100}, Kids: []*Shape{nested}}
	}
	var lines, runs Paragraph
	lines, runs = para("x", st), Paragraph{Style: st}
	for range 5000 {
		runs.Runs = append(runs.Runs, lines.Runs[0])
	}
	paras := make([]Paragraph, 5000)
	for i := range paras {
		paras[i] = lines
	}
	table := &Table{ColumnWidths: make([]float64, 100)}
	for i := range table.ColumnWidths {
		table.ColumnWidths[i] = 5
	}
	for range 200 {
		row := TableRow{Height: 1}
		for range table.ColumnWidths {
			row.Cells = append(row.Cells, TableCell{Fill: square.Fill})
		}
		table.Rows = append(table.Rows, row)
	}
	dash := make([]float64, 100)
	for i := range dash {
		dash[i] = float64(i + 1)
	}
	for _, tc := range []struct {
		name          string
		slide         *Slide
		glyphs, paths int
	}{
		{"shapes", flood, 0, 20_000},
		{"nested groups", &Slide{Shapes: []*Shape{nested}}, 0, 1},
		{"table cells", &Slide{Shapes: []*Shape{{Kind: KindTable, Box: typeset.Rect{Width: 500, Height: 200}, Table: table}}}, 0, 20_000},
		{"paragraphs", &Slide{Shapes: []*Shape{box(0, 0, 700, 500, paras...)}}, 5000, 0},
		{"runs", &Slide{Shapes: []*Shape{box(0, 0, 700, 500, runs)}}, 5000, 0},
		{"characters", &Slide{Shapes: []*Shape{box(0, 0, 700, 500, para(strings.Repeat("x", 300_000), st))}}, 300_000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := Convert(t.Context(), deck(tc.slide), ahem(t), office.Options{})
			if err != nil {
				t.Fatalf("Convert: %v", err)
			}
			if g, p := drawnCount(out.Pages[0].Content); g != tc.glyphs || p != tc.paths {
				t.Errorf("%d glyphs and %d paths, want %d and %d", g, p, tc.glyphs, tc.paths)
			}
			for _, w := range out.Warnings {
				if w.Effect != warn.Approximated {
					t.Errorf("warning %+v", w)
				}
			}
		})
	}
	t.Run("dashes", func(t *testing.T) {
		b := &builder{ctx: t.Context(), warned: map[string]bool{}}
		out := b.stroke(&Line{Width: 1, Color: css.Color{A: 1}, Dash: dash}, typeset.LineOps(0, 0, 500, 0))
		if p, ok := out[0].(*typeset.Path); !ok || p.Stroke == nil || len(p.Stroke.Dash) != len(dash) {
			t.Errorf("a line of %d dashes drew %+v", len(dash), out)
		}
	})
}

// TestConvert_PastTheMemory refuses a table whose cells the memory budget
// cannot hold, before they are laid out.
func TestConvert_PastTheMemory(t *testing.T) {
	t.Parallel()
	s := &Shape{Kind: KindTable, Box: typeset.Rect{Width: 500, Height: 200}, Table: &Table{ColumnWidths: make([]float64, 1<<17), Rows: make([]TableRow, 1<<17)}}
	ctx, _, end := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 24})
	defer end()
	if _, err := Convert(ctx, deck(&Slide{Shapes: []*Shape{s}}), ahem(t), office.Options{}); err == nil || !errors.Is(context.Cause(ctx), limits.ErrMemoryBudget) {
		t.Errorf("error %v, want the budget's refusal", err)
	}
}

// TestConvert_PastTheGeometry refuses a text taller than a page's geometry
// holds, which no setting raises: the error says so and names what holds it.
func TestConvert_PastTheGeometry(t *testing.T) {
	t.Parallel()
	st := RunStyle{Families: []string{"Ahem"}, Size: 1000, Color: css.Color{A: 1}}
	s := box(0, 0, 500, 200, Paragraph{Style: st, Runs: []Run{{Text: strings.Repeat("x ", 1100), Style: st}}})
	s.Name = "Body"
	ctx, _, end := limits.WithBudget(t.Context(), models.Limits{})
	defer end()
	_, err := Convert(ctx, deck(&Slide{}, &Slide{Shapes: []*Shape{s}}), ahem(t), office.Options{})
	if err != nil {
		err = context.Cause(ctx)
	}
	if !errors.Is(err, limits.ErrInputTooLarge) || limits.Field(err) != "" {
		t.Fatalf("error %v, want one of no setting", err)
	}
	for _, want := range []string{`shape "Body" on slide 2`, "no setting raises"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %q in it", err, want)
		}
	}
}

// TestParagraph_ChargesItsTree builds the layout trees of paragraphs: the
// nodes of each and the styles they do not share are charged to the memory
// budget.
func TestParagraph_ChargesItsTree(t *testing.T) {
	t.Parallel()
	latin := RunStyle{Families: []string{"Ahem", "East"}, EastAsian: 2, Size: 10, Color: css.Color{A: 1}, Lang: "en-US"}
	hebrew := latin
	hebrew.Lang = "he-IL"
	symbol := latin
	symbol.Families, symbol.EastAsian = []string{"Wingdings"}, 0
	units := Run{Text: strings.Repeat("\u05e9 (abc) 12, ", 300), Style: hebrew, Embedding: EmbedRightToLeft}
	each := func(rs ...Run) []Run { return slices.Repeat(rs, 100) }
	for name, p := range map[string]Paragraph{
		"runs":                         {Runs: each(Run{Text: "x", Style: latin})},
		"breaks":                       {Runs: each(Run{Break: true, Style: latin})},
		"numbers and letters of a run": {Runs: []Run{units}},
		"rows":                         {Runs: each(Run{Text: "\u05e9", Style: hebrew, Embedding: EmbedRightToLeft}, Run{Text: "a", Style: latin, Embedding: EmbedLeftToRight})},
		"East Asian and other":         {Runs: []Run{{Text: strings.Repeat("a\u5b57", 300), Style: latin}}},
		"symbols":                      {Runs: each(Run{Text: "\uf0a7", Style: symbol})},
		"a bullet":                     {Runs: []Run{{Text: "x", Style: latin}}, Bullet: &Bullet{Kind: BulletChar, Char: "-"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, mem, end := limits.WithBudget(t.Context(), models.Limits{})
			defer end()
			b := &builder{ctx: ctx, mem: mem, doc: &Document{}, fonts: ahem(t), symbols: office.NewSymbolCodes(), warned: map[string]bool{}, metrics: map[string]faceEntry{}, recode: map[string]recoded{}}
			p.Style = latin
			root := b.paragraph(&p, 0, 1, &TextBody{}, noFit, 1)
			styles := map[*css.Style]bool{}
			var held int64
			var walk func(n *layout.Node)
			walk = func(n *layout.Node) {
				held += int64(unsafe.Sizeof(*n))
				if !styles[n.Style] {
					styles[n.Style] = true
					held += int64(unsafe.Sizeof(*n.Style))
				}
				for _, k := range n.Children {
					walk(k)
				}
			}
			walk(root)
			if b.flow < held {
				t.Errorf("%d bytes charged for a tree of %d with %d styles", b.flow, held, len(styles))
			}
			if name == "numbers and letters of a run" && len(styles) > 5 {
				t.Errorf("%d styles for one run", len(styles))
			}
		})
	}
}

// bareAhem writes to dir the font Ahem as the family Bare: half as tall, and
// with no character past ASCII.
func bareAhem(t *testing.T, dir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "layout", "testdata", "Ahem.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	halve := func(b []byte) { be.PutUint16(b, uint16(int16(be.Uint16(b))/2)) } // fits int: half of a 16-bit field
	for i := range be.Uint16(data[4:]) {
		rec := data[12+16*int(i):]
		table := data[be.Uint32(rec[8:]):][:be.Uint32(rec[12:])]
		switch string(rec[:4]) {
		case "name":
			copy(table, bytes.ReplaceAll(table, []byte("Ahem"), []byte("Bare")))
			copy(table, bytes.ReplaceAll(table, []byte("\x00A\x00h\x00e\x00m"), []byte("\x00B\x00a\x00r\x00e")))
		case "hhea":
			halve(table[4:])
			halve(table[6:])
		case "OS/2":
			for _, at := range []int{68, 70, 74, 76} {
				halve(table[at:])
			}
		case "cmap":
			// One subtable of format 12 with one group, the ASCII letters.
			copy(table, []byte{0, 0, 0, 1, 0, 3, 0, 10, 0, 0, 0, 12, 0, 12, 0, 0, 0, 0, 0, 28, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, ' ', 0, 0, 0, '~', 0, 0, 0, 5})
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "Bare.ttf"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestBuilder_MeasuresTheStartOfALongText checks that a line takes the height
// of the faces that draw the start of its text ([maxMeasuredText]): a
// character far into it that another face draws grows no line.
func TestBuilder_MeasuresTheStartOfALongText(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bareAhem(t, dir)
	fonts, err := text.NewFonts(t.Context(), nil, []string{dir, filepath.Join("..", "..", "layout", "testdata")})
	if err != nil {
		t.Fatal(err)
	}
	st := RunStyle{Families: []string{"Bare", "Ahem"}, Size: 10, Color: css.Color{A: 1}}
	for _, tc := range []struct {
		text string
		want float64
	}{
		{strings.Repeat("x", 1200), 5},
		{strings.Repeat("x", 1200) + "\u00e9", 5},
		{"\u00e9" + strings.Repeat("x", 1200), 10},
	} {
		b := &builder{ctx: t.Context(), fonts: fonts, doc: &Document{}, metrics: map[string]faceEntry{}}
		if m, _ := b.measureDrawn([]Run{{Text: tc.text, Style: st}}, b.textStyle(&st, 1), 1); math.Abs(m.Ascent+m.Descent-tc.want) > 0.1 {
			t.Errorf("%.3q: lines %g points tall, want %g", tc.text, m.Ascent+m.Descent, tc.want)
		}
	}
}

// TestBuilder_WarnsOfASimplerDrawing checks that an outline, a pattern or a
// picture fill past the bounds of its drawing is drawn simpler with a
// warning, and one under them without.
func TestBuilder_WarnsOfASimplerDrawing(t *testing.T) {
	t.Parallel()
	black := css.Color{A: 1}
	box := typeset.Rect{Width: 500, Height: 500}
	// zigzag is a closed outline of n points on a circle.
	zigzag := func(n int) []typeset.PathOp {
		ops := make([]typeset.PathOp, 0, n+1)
		for i := range n {
			s, c := math.Sincos(2 * math.Pi * float64(i) / float64(n))
			kind := typeset.LineTo
			if i == 0 {
				kind = typeset.MoveTo
			}
			ops = append(ops, typeset.PathOp{Kind: kind, P: [3]typeset.Point{{X: 250 + 200*c, Y: 250 + 200*s}}})
		}
		return append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	}
	warp := func(lines int) *shape.TextWarp {
		var d shape.DrawingML
		for i := range lines {
			d.Path(0, 0, shape.FillNorm, true)
			y := strconv.Itoa(i * 1000)
			d.Command(shape.CmdMove, "l", y)
			d.Command(shape.CmdLine, "r", y)
		}
		return &shape.TextWarp{Custom: d.Custom()}
	}
	bevelled := &Shape{Fill: Fill{Kind: FillSolid, Color: black}, Scene: &shape.Scene{Camera: "orthographicFront", Top: &shape.Bevel{Preset: "circle", Width: 6, Height: 6}}}
	for _, tc := range []struct {
		name string
		draw func(b *builder, past bool) []typeset.Fragment
	}{
		{"compound line", func(b *builder, past bool) []typeset.Fragment {
			n := 1000
			if past {
				n = 20_000
			}
			return b.stroke(&Line{Width: 6, Color: black, Compound: shape.CompoundDouble}, zigzag(n))
		}},
		{"pattern", func(b *builder, past bool) []typeset.Fragment {
			r := box
			if past {
				r.Width, r.Height = 1e7, 1e7
			}
			return b.patternFill(&Fill{Kind: FillPattern, Pattern: "ltDnDiag", Color: black}, r, typeset.RectOps(r))
		}},
		{"tiles", func(b *builder, past bool) []typeset.Fragment {
			pic := &layout.Picture{Vector: func(context.Context, typeset.Rect) []typeset.Fragment {
				return []typeset.Fragment{&typeset.Path{}}
			}}
			return b.pictureFill(pic, &Fill{Kind: FillPicture, Picture: pic, Stretched: func(typeset.Rect) (bool, bool) { return false, past }}, box)
		}},
		{"bevel", func(b *builder, past bool) []typeset.Fragment {
			n := 1000
			if past {
				n = 20_000
			}
			bands, _, _ := b.bevel(bevelled, []shape.Path{{Ops: zigzag(n), Fill: true}}, box)
			return bands
		}},
		{"warp", func(b *builder, past bool) []typeset.Fragment {
			n := 51
			if past {
				n = 71
			}
			out, _ := b.warpText(&TextBody{Warp: warp(n)}, box, typeset.Identity, 0, nil)
			return append(out, &typeset.Path{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, past := range []bool{false, true} {
				b := &builder{ctx: t.Context(), doc: &Document{}, warned: map[string]bool{}}
				if out := tc.draw(b, past); len(out) == 0 {
					t.Errorf("past %v: nothing is drawn", past)
				}
				got := len(b.warnings) == 1 && b.warnings[0].Code == warn.LimitReached && b.warnings[0].Effect == warn.Approximated
				if got != past || !past && len(b.warnings) > 0 {
					t.Errorf("past %v: warnings %+v", past, b.warnings)
				}
			}
		})
	}
}
