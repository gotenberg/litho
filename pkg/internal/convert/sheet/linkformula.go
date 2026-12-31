package sheet

import (
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// LinkFormula is the formula of a cell that calls HYPERLINK.
type LinkFormula struct {
	Sheet, Row, Column int
	Formula            string
	// Rows and Columns are how far its relative references move, for a cell
	// that shares the formula of another ([Document.FormulaOffsets]).
	Rows, Columns int
}

// linkFormulaCost is what a [LinkFormula] costs the conversion's budget, its
// text apart, which the cells of a column share.
const linkFormulaCost = 96

// AddLinkFormula lists l for the builder to link its cell, within the memory
// of mem.
func (d *Document) AddLinkFormula(mem *limits.Budget, l LinkFormula) {
	if mem.Take(1, linkFormulaCost, "hyperlinks") {
		d.LinkFormulas = append(d.LinkFormulas, l)
	}
}

// applyLinks returns doc with the cells of its LinkFormulas linked to the
// place the call of HYPERLINK their formula's value comes from gives, computed
// ([fval.link]), and doc itself when there are none. A cell that has a link of
// its own keeps it; one whose formula is not computed has none, and so has one
// that shows nothing.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 links the cells of
//     HYPERLINK("#"&"Data!A5","computed"), IF(TRUE,HYPERLINK("#Data!A5","in
//     if"),"") and HYPERLINK(B1,"by cell"), B1 holding #Data!A5, to the page of
//     that cell, and HYPERLINK("#Spot","a name") to the area of the name Spot.
func (b *builder) applyLinks(doc *Document) (*Document, error) {
	if len(doc.LinkFormulas) == 0 {
		return doc, nil
	}
	e := newFormulaEval(b.ctx, doc)
	defer e.release()
	out := *doc
	out.LinkFormulas = nil
	out.Sheets = append([]*Sheet(nil), doc.Sheets...)
	// own are the rows of out that are no longer those of doc.
	own := map[[2]int]*Row{}
	for _, l := range doc.LinkFormulas {
		if l.Sheet >= len(doc.Sheets) || doc.Sheets[l.Sheet] == nil {
			continue
		}
		cell := e.grid(l.Sheet).cell(l.Row, l.Column)
		if cell == nil || cell.Href != "" || !hasContent(cell) {
			continue
		}
		v, ok := e.evalAt(l.Formula, l.Sheet, l.Row, l.Column, l.Rows, l.Columns)
		if e.err != nil {
			return nil, e.err
		}
		if !ok || v.link == "" {
			continue
		}
		row := own[[2]int{l.Sheet, l.Row}]
		if row == nil {
			sh := out.Sheets[l.Sheet]
			if sh == doc.Sheets[l.Sheet] {
				ns := *sh
				ns.Rows = append([]Row(nil), sh.Rows...)
				sh = &ns
				out.Sheets[l.Sheet] = sh
			}
			row = &sh.Rows[sort.Search(len(sh.Rows), func(i int) bool { return sh.Rows[i].Index >= l.Row })]
			row.Cells = append([]Cell(nil), row.Cells...)
			own[[2]int{l.Sheet, l.Row}] = row
		}
		row.Cells[sort.Search(len(row.Cells), func(i int) bool { return row.Cells[i].Column >= l.Column })].Href = e.linkPlace(l, v.link)
	}
	return &out, nil
}

// OwnPlace returns target, a place a cell of the sheet sh links to, with the
// name of sh when it names a cell alone: "#A9" as "#Data!A9".
func OwnPlace(sh *Sheet, target string) string {
	ref, ok := strings.CutPrefix(target, "#")
	if !ok || sh == nil {
		return target
	}
	p := &fparser{src: ref}
	if r, c, ok := p.cellRef(); !ok || r >= maxRows || c >= maxColumns || p.pos != len(ref) && ref[p.pos] != ':' {
		return target
	}
	return "#" + sh.Name + "!" + ref
}

// linkPlace returns target, the place a formula links to, with the cell of a
// defined name in place of the name, "#Spot" as "#Data!A5", and the sheet of
// one that names a cell alone ([OwnPlace]).
func (e *formulaEval) linkPlace(l LinkFormula, target string) string {
	name, ok := strings.CutPrefix(target, "#")
	if !ok || e.sheetIndex(name) >= 0 {
		return target
	}
	if own := OwnPlace(e.doc.Sheets[l.Sheet], target); own != target {
		return own
	}
	f, ok := e.definedName(l.Sheet, name)
	if !ok {
		return target
	}
	v, ok := e.evalAt(f, l.Sheet, 0, 0, 0, 0)
	if !ok {
		return target
	}
	at, ok := v.ref()
	if !ok || at.sheet < 0 || at.sheet >= len(e.doc.Sheets) || e.doc.Sheets[at.sheet] == nil {
		return target
	}
	return "#" + e.doc.Sheets[at.sheet].Name + "!" + CellName(at.rg.FirstRow, at.rg.FirstColumn)
}
