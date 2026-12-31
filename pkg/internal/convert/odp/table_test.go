package odp

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
)

// TestRead_TableGrid reads every cell of a table whose rows are padded to the
// widest: rows of no cells, and short rows under more columns.
func TestRead_TableGrid(t *testing.T) {
	t.Parallel()
	for name, table := range map[string]string{
		"empty rows": `<table:table-column/>` +
			`<table:table-row table:number-rows-repeated="100000"/><table:table-row table:number-rows-repeated="100000"/>`,
		"short rows": `<table:table-column table:number-columns-repeated="2"/>` +
			`<table:table-row table:number-rows-repeated="100000"><table:table-cell/></table:table-row>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc, warnings := read(t, flat{body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><table:table>` + table + `</table:table></draw:frame>`)}.bytes())
			if len(doc.Slides) != 1 || len(doc.Slides[0].Shapes) != 1 {
				t.Fatalf("slides = %+v", doc.Slides)
			}
			s := doc.Slides[0].Shapes[0]
			tb := s.Table
			if s.Kind != slides.KindTable || tb == nil {
				t.Fatal("no table read")
			}
			cells := 0
			for _, row := range tb.Rows {
				cells += len(row.Cells)
			}
			if cells != 200_000 || len(warnings) != 0 {
				t.Errorf("the grid holds %d cells, want 200000; warnings %+v", cells, warnings)
			}
			if tb.Rows[0].Cells[0].Covered || tb.Rows[0].Cells[0].ColSpan != 1 {
				t.Errorf("first cell = %+v", tb.Rows[0].Cells[0])
			}
		})
	}
}

// TestRead_TableCellPadding checks that the fo:padding of a cell's table-cell
// properties insets its text, one side over it, and that of its graphic
// properties does not.
func TestRead_TableCellPadding(t *testing.T) {
	t.Parallel()
	style := func(name, graphic, cell string) string {
		return `<style:style style:name="` + name + `" style:family="table-cell"><style:graphic-properties ` + graphic + `/><style:table-cell-properties ` + cell + `/></style:style>`
	}
	const all = `fo:padding="0.6cm"`
	s := firstShape(t, flat{
		auto: style("cell", "", all) + style("side", `fo:padding-left="0.1cm"`, all) + style("graphic", all, ""),
		body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><table:table><table:table-row>` +
			`<table:table-cell table:style-name="cell"><text:p>x</text:p></table:table-cell>` +
			`<table:table-cell table:style-name="side"><text:p>x</text:p></table:table-cell>` +
			`<table:table-cell table:style-name="graphic"><text:p>x</text:p></table:table-cell>` +
			`</table:table-row></table:table></draw:frame>`),
	})
	in := cm(0.6)
	for i, want := range [][4]float64{{in, in, in, in}, {in, in, in, cm(0.1)}, {}} {
		got := s.Table.Rows[0].Cells[i].Text.Insets
		for side := range want {
			if !near(got[side], want[side]) {
				t.Errorf("cell %d: insets %v, want %v", i, got, want)
				break
			}
		}
	}
}

// TestRead_TableHeaderFlags locks the header row and column of a table to
// the flags that select its template's first row and first column (ODF 1.3,
// Part 3, 9.1.2 table:use-first-row-styles and
// table:use-first-column-styles), as tblPr firstRow and firstCol set them
// for a PresentationML table.
func TestRead_TableHeaderFlags(t *testing.T) {
	t.Parallel()
	const grid = `<table:table-column table:number-columns-repeated="2"/>` +
		`<table:table-row><table:table-cell/><table:table-cell/></table:table-row>`
	for _, tc := range []struct {
		attrs       string
		row, column bool
	}{
		{``, false, false},
		{` table:use-first-row-styles="true"`, true, false},
		{` table:use-first-column-styles="true"`, false, true},
		{` table:use-first-row-styles="true" table:use-first-column-styles="true"`, true, true},
		{` table:use-first-row-styles="false"`, false, false},
	} {
		doc, _ := read(t, flat{body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><table:table` + tc.attrs + `>` + grid + `</table:table></draw:frame>`)}.bytes())
		tb := doc.Slides[0].Shapes[0].Table
		if tb == nil {
			t.Fatalf("%q: no table read", tc.attrs)
		}
		if tb.HeaderRow != tc.row || tb.HeaderColumn != tc.column {
			t.Errorf("%q: header row %v, column %v; want %v, %v", tc.attrs, tb.HeaderRow, tb.HeaderColumn, tc.row, tc.column)
		}
	}
}
