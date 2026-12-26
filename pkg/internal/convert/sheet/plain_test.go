package sheet

import (
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// laidOut returns a copy of cells the layout engine lays out: each text is
// one run of rich text in the font of its cell.
func laidOut(cells []Cell) []Cell {
	out := make([]Cell, len(cells))
	for i, c := range cells {
		font := c.Style.Font
		c.Runs = []Run{{Text: c.Value.Text, Font: &font}}
		out[i] = c
	}
	return out
}

// plainTexts counts the texts of pg that stand alone in a TD, as the page
// builder sets a cell of one line.
func plainTexts(pg *typeset.Page) int {
	n := 0
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Text:
				if v.Parent != nil && v.Parent.Role == "TD" {
					n++
				}
			}
		}
	}
	walk(pg.Content)
	return n
}

// TestConvert_PlainCellsStandWhereTheEngineSetsThem locks the place of the
// text the page builder sets itself against the one the layout engine gives
// the same text as a run, for every alignment, under the rules of both
// applications, in a face of its font and in one it falls back to.
func TestConvert_PlainCellsStandWhereTheEngineSetsThem(t *testing.T) {
	texts := []string{"Total", "1,234.50", "\u00c9t\u00e9", "\u65e5\u672c\u8a9e", "Mixed \u65e5\u672c"}
	fonts := []Font{{Families: []string{"Liberation Sans"}, Size: 10}, {Families: []string{"Carlito"}, Size: 13.5, Bold: true}, {Families: []string{"Liberation Serif"}, Size: 8, Italic: true}}
	for _, excel := range []bool{false, true} {
		for fi, font := range fonts {
			for _, scale := range []int{100, 60} {
				t.Run(fmt.Sprintf("excel %v, font %d, scale %d", excel, fi, scale), func(t *testing.T) {
					var rows []Row
					for _, h := range []HAlign{HGeneral, HLeft, HCenter, HRight} {
						for _, v := range []VAlign{VTop, VMiddle, VBottom} {
							row := Row{Index: len(rows), Height: 24, CustomHeight: true}
							for c, s := range texts {
								row.Cells = append(row.Cells, textCell(c, s, &Style{Font: font, Align: Alignment{Horizontal: h, Vertical: v}}))
							}
							rows = append(rows, row)
						}
					}
					var pages [2]*typeset.Page
					for i := range pages {
						sh := &Sheet{Name: "S", DefaultColumnWidth: 80, Page: a4()}
						sh.Page.Scale = scale
						for _, r := range rows {
							if i == 1 {
								r.Cells = laidOut(r.Cells)
							}
							sh.Rows = append(sh.Rows, r)
						}
						doc := newDoc(sh)
						doc.ExcelRules = excel
						pages[i] = convert(t, doc, office.Options{}).Pages[0]
					}
					if n := plainTexts(pages[0]); n < len(rows) {
						t.Fatalf("%d plain texts, want one a row at least", n)
					}
					got, want := runs(pages[0]), runs(pages[1])
					if len(got) != len(want) {
						t.Fatalf("%d runs, want %d", len(got), len(want))
					}
					for i := range got {
						g, w := got[i], want[i]
						if g.text != w.text || g.size != w.size || !near(g.x, w.x, 1e-3) || !near(g.y, w.y, 1e-3) || !near(g.endX, w.endX, 1e-3) {
							t.Errorf("run %+v, want %+v", g, w)
						}
					}
				})
			}
		}
	}
}

// TestConvert_PlainCellsKeepTheirPlaceAmongLaidOutOnes locks the order of
// the text and of the tags of a page that mixes cells of both kinds.
func TestConvert_PlainCellsKeepTheirPlaceAmongLaidOutOnes(t *testing.T) {
	st := &Style{Font: Font{Families: []string{"Liberation Sans"}, Size: 10}}
	link := textCell(1, "b", st)
	link.Href = "https://example.com/"
	doc := newDoc(&Sheet{Name: "S", Rows: []Row{
		{Index: 0, Cells: []Cell{textCell(0, "a", st), link, textCell(2, "c", st)}},
		{Index: 1, Cells: []Cell{textCell(0, "d", st), textCell(1, "e\nf", st), textCell(2, "g", st)}},
	}})
	doc.Sheets[0].Rows[1].Height, doc.Sheets[0].Rows[1].CustomHeight = 30, true
	out := convert(t, doc, office.Options{})
	pg := out.Pages[0]
	var order string
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Text:
				for gi := range v.Glyphs {
					order += v.GlyphText(gi)
				}
			}
		}
	}
	walk(pg.Content)
	if order != "abcdefg" {
		t.Errorf("text drawn in the order %q, want %q", order, "abcdefg")
	}
	table := lastTable(out)
	if table == nil || len(table.Kids) != 2 {
		t.Fatalf("table %+v, want two rows", table)
	}
	want := [][]string{{"a", "b", "c"}, {"d", "ef", "g"}}
	for r, tr := range table.Kids {
		for c, td := range tr.Kids {
			if got := cellText(pg, td); got != want[r][c] {
				t.Errorf("cell %d,%d tags %q, want %q", r, c, got, want[r][c])
			}
		}
	}
}

// lastTable returns the last Table element of doc, nil without one.
func lastTable(doc *typeset.Document) *typeset.StructElem {
	var table *typeset.StructElem
	var seek func(*typeset.StructElem)
	seek = func(e *typeset.StructElem) {
		if e.Role == "Table" {
			table = e
		}
		for _, k := range e.Kids {
			seek(k)
		}
	}
	seek(doc.Structure)
	return table
}

// TestConvert_PlainCellsKeepTheTableLanguage locks the language of the
// table of a page the layout engine lays nothing out on.
func TestConvert_PlainCellsKeepTheTableLanguage(t *testing.T) {
	doc := newDoc(&Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "a", nil)}}}})
	doc.Meta.Lang = "de-DE"
	if table := lastTable(convert(t, doc, office.Options{})); table == nil || table.Lang != "de-DE" {
		t.Errorf("table %+v, want one in de-DE", table)
	}
}

// TestConvert_PlainCellsClipWhatRunsOut locks that a cell's own clip is left
// out where its line stands inside it, and kept where the line runs out of
// its row or its column, or leans.
func TestConvert_PlainCellsClipWhatRunsOut(t *testing.T) {
	font := Font{Families: []string{"Liberation Sans"}, Size: 10}
	tall, italic := font, font
	tall.Size, italic.Italic = 30, true
	doc := newDoc(&Sheet{Name: "S", DefaultColumnWidth: 60, Rows: []Row{{Index: 0, Height: 14, CustomHeight: true, Cells: []Cell{
		textCell(0, "in", &Style{Font: font}),
		textCell(1, "Ay", &Style{Font: tall}),
		textCell(2, "lean", &Style{Font: italic}),
		textCell(3, "cut by the next cell", &Style{Font: font}),
		textCell(4, "in", &Style{Font: font}),
	}}}})
	clips := map[string]int{}
	var walk func(fs []typeset.Fragment, depth int)
	walk = func(fs []typeset.Fragment, depth int) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				if v.Clip != nil {
					walk(v.Content, depth+1)
				} else {
					walk(v.Content, depth)
				}
			case *typeset.Text:
				clips[v.GlyphText(0)] = depth
			}
		}
	}
	walk(convert(t, doc, office.Options{}).Pages[0].Content, 0)
	in := clips["i"]
	for _, first := range []string{"A", "l", "c"} {
		if clips[first] != in+1 {
			t.Errorf("the text that starts with %q is under %d clips, want %d", first, clips[first], in+1)
		}
	}
}
