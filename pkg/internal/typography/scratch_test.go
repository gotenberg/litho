package typography

import (
	"bytes"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/models"
)

// TestScratchReadsAlike reads pages of several lengths, some with text drawn
// twice, one after another in one [Scratch]: each reads as it does alone.
func TestScratchReadsAlike(t *testing.T) {
	t.Parallel()
	doc, page := scratchPage(t)
	scratch := &Scratch{}
	for _, lines := range []int{40, 3, 0, 60, 1, 40} {
		ops := scratchOps(lines)
		config := ExtractionConfig{StripInvisible: true, DropOverdrawn: true}
		want, err := ExtractText(t.Context(), doc, graphics.NewMachine([4]float64{0, 0, 600, 800}), page, ops, config)
		if err != nil {
			t.Fatal(err)
		}
		config.Scratch = scratch
		got, err := ExtractText(t.Context(), doc, graphics.NewMachine([4]float64{0, 0, 600, 800}), page, ops, config)
		if err != nil {
			t.Fatal(err)
		}
		if got != want || strings.Count(got, "line") != lines {
			t.Errorf("%d lines read %q in the scratch, want %q", lines, got, want)
		}
	}
}

// TestScratchServesEveryPage pins that a page read after another in one
// [Scratch] makes none of the slices that hold an entry for each glyph, and that
// a page past [maxElementCapacity] leaves none.
func TestScratchServesEveryPage(t *testing.T) {
	doc, page := scratchPage(t)
	read := func(lines int, scratch *Scratch) {
		if _, err := ExtractShownText(t.Context(), doc, graphics.NewMachine([4]float64{0, 0, 600, 800}), page, scratchOps(lines), ExtractionConfig{DropOverdrawn: true, Scratch: scratch}); err != nil {
			t.Fatal(err)
		}
	}
	scratch := &Scratch{}
	read(60, scratch)
	elements, cells, kept := &scratch.elements[:1][0], &scratch.overdrawn.index.cells[:1][0], &scratch.overdrawn.kept[0]
	read(50, scratch)
	if &scratch.elements[:1][0] != elements || &scratch.overdrawn.index.cells[:1][0] != cells || &scratch.overdrawn.kept[0] != kept {
		t.Error("the second page was read in slices of its own")
	}
	read(maxElementCapacity/8, scratch)
	if cap(scratch.elements) != 0 || cap(scratch.pageOps) != 0 || cap(scratch.runFonts) != 0 || cap(scratch.overdrawn.kept) != 0 || cap(scratch.overdrawn.index.cells) != 0 {
		t.Errorf("the scratch keeps %d elements of a page past its bound", cap(scratch.elements))
	}
}

// scratchPage opens a page with a font.
func scratchPage(t *testing.T) (*document.Document, *document.Page) {
	t.Helper()
	data := programPitchPDF(10, "TrueType", "FontFile2", "", nil, "/FirstChar 32 /LastChar 126 /Widths ["+strings.Repeat("600 ", 95)+"]", "/Encoding /WinAnsiEncoding")
	doc, err := document.NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := document.ResolveCatalog(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := document.ResolvePages(t.Context(), doc, catalog)
	if err != nil {
		t.Fatal(err)
	}
	return doc, pages[0]
}

// scratchOps shows lines of text, each drawn again a fraction of a point away.
func scratchOps(lines int) []content.Operation {
	ops := []content.Operation{{Operator: "BT"}, {Operator: "Tf", Operands: []ast.PdfObject{ast.PdfName("F1"), ast.PdfInt(10)}}}
	for i := range lines {
		for _, off := range []float64{0, 0.3} {
			ops = append(ops,
				content.Operation{Operator: "Tm", Operands: []ast.PdfObject{ast.PdfInt(1), ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(1), ast.PdfReal(50 + off), ast.PdfReal(780 - 12*float64(i))}},
				content.Operation{Operator: "Tj", Operands: []ast.PdfObject{ast.PdfString(fmt.Sprintf("line %d", i))}})
		}
	}
	return append(ops, content.Operation{Operator: "ET"})
}

// TestOverdrawIndexHoldsEveryCell fills an [overdrawIndex] twice with glyphs
// spread over few cells, and compares what it holds of each with a map of
// slices.
func TestOverdrawIndexHoldsEveryCell(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a test needs no secret
	var x overdrawIndex
	for _, n := range []int{3000, 700} {
		x.reset(n)
		want := make(map[overdrawCell][]int)
		for j := range n {
			c := overdrawCell{text: string(rune('a' + r.IntN(3))), size: int64(r.IntN(2)), x: int64(r.IntN(5) - 2), y: int64(r.IntN(3) - 1)}
			if len(want[c]) < maxOverdrawCell {
				want[c] = append(want[c], j)
			}
			x.add(c, x.hashText(c), j)
		}
		for c, glyphs := range want {
			var got []int
			for i := x.first(c, x.hashText(c)); i >= 0; i = x.next[i] {
				got = append(got, i)
			}
			if !slices.Equal(got, glyphs) {
				t.Fatalf("cell %v holds %v, want %v", c, got, glyphs)
			}
		}
		none := overdrawCell{text: "z"}
		if i := x.first(none, x.hashText(none)); i != -1 {
			t.Errorf("an empty cell holds glyph %d", i)
		}
	}
}

// BenchmarkDropOverdrawn reads a page of text drawn once.
func BenchmarkDropOverdrawn(b *testing.B) {
	var els []models.TextElement
	for i := range 60 {
		els = append(els, overdrawText(i, "a line of a page of text as a report sets it in one column", 50, 780-12*float64(i))...)
	}
	b.ReportAllocs()
	s := &overdrawScratch{}
	for b.Loop() {
		if _, err := dropOverdrawn(b.Context(), els, s); err != nil {
			b.Fatal(err)
		}
	}
}
