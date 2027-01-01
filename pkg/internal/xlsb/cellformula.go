package xlsb

import (
	"encoding/xml"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// cellPlace is a cell by its row and its column.
type cellPlace struct{ row, col uint32 }

// name returns the cell as a reference names it.
func (c cellPlace) name() string {
	return sheet.CellName(intconv.Clamp(c.row), intconv.Clamp(c.col))
}

// cellFormula adds to the cell open, which stands at at, the formula f begins
// with, after the flags of its record ([MS-XLSB] 2.5.70 GrbitFmla). One whose
// tokens make no text ([part.formula]) is an f without one: the cell has a
// formula, which no reader of it computes, and shows its stored result.
//
// The cells of an array formula, of a data table and of a shared formula name
// the cell that holds it ([MS-XLSB] 2.5.98.40 PtgExp), which comes first, and
// whose record says after it what it is. An .xlsx names the last in each cell,
// and the first two in the cell that holds them alone (ECMA-376 Part 1,
// 18.3.1.40).
func (p *part) cellFormula(f *fields, at cellPlace) {
	f.skip(2)
	tokens, extra := f.formula()
	if len(tokens) == 0 || tokens[0] != ptgExp {
		text, _ := p.formula(tokens, extra, place{})
		p.begin("f", noEnd)
		p.formulaEl, p.formulaAt = p.open[len(p.open)-1].el, at
		p.text(text)
		p.end()
		return
	}
	row, column := fields{b: tokens[1:]}, fields{b: extra}
	holder := cellPlace{row.u32(), column.u32()}
	if holder != at {
		if el, ok := p.shared[holder]; ok {
			if el != nil {
				p.kids = append(p.kids, el)
			}
			return
		}
	}
	p.begin("f", noEnd)
	p.formulaEl, p.formulaAt = p.open[len(p.open)-1].el, at
	p.end()
}

// follows reports whether a record that says what the formula of a cell is
// comes after one, and keeps what the other cells that name it have. The entry
// it adds to the map is not charged: it takes less than a tenth of what the
// three elements of its cell are charged.
func (p *part) follows(others *ooxml.Element) bool {
	if p.formulaEl == nil {
		return false
	}
	if p.shared == nil {
		p.shared = map[cellPlace]*ooxml.Element{}
	}
	p.shared[p.formulaAt] = others
	return true
}

// tell gives the last formula its text and what its attributes say.
func (p *part) tell(text string, attrs ...xml.Attr) {
	size := len(text) + len(attrs)*attrBytes
	for _, a := range attrs {
		size += len(a.Value)
	}
	p.fail(p.charge.Text(size))
	p.formulaEl.Text, p.formulaEl.Attrs = text, attrs
	p.formulaEl = nil
}

// attr returns the attribute local of no namespace.
func attr(local, value string) xml.Attr {
	return xml.Attr{Name: xml.Name{Local: local}, Value: value}
}

// arrayFormula reads the formula whose results the cells of a range hold
// ([MS-XLSB] 2.4.6 BrtArrFmla).
func (p *part) arrayFormula(f *fields) {
	area := f.area()
	f.skip(1)
	tokens, extra := f.formula()
	if f.short || !p.follows(nil) {
		return
	}
	text, _ := p.formula(tokens, extra, place{})
	p.tell(text, attr("t", "array"), attr("ref", area))
}

// dataTable reads the table whose results the cells of a range hold
// ([MS-XLSB] 2.4.846 BrtTable): its formula has no text, and names the cells it
// takes its input from, those the sheet still has.
func (p *part) dataTable(f *fields) {
	area := f.area()
	first := cellPlace{f.u32(), f.u32()}
	second := cellPlace{f.u32(), f.u32()}
	flags := f.u8()
	if f.short || !p.follows(nil) {
		return
	}
	attrs := []xml.Attr{attr("t", "dataTable"), attr("ref", area)}
	flag := func(name string, bit uint8) bool {
		on := flags>>bit&1 != 0
		if on {
			attrs = append(attrs, attr(name, "1"))
		}
		return on
	}
	flag("dtr", 0)
	both := flag("dt2D", 1)
	if !flag("del1", 2) {
		attrs = append(attrs, attr("r1", first.name()))
	}
	if both && !flag("del2", 3) {
		attrs = append(attrs, attr("r2", second.name()))
	}
	p.tell("", attrs...)
}

// sharedFormula reads the formula the cells of a range share ([MS-XLSB]
// 2.4.798 BrtShrFmla). The one that holds it has its text, as that cell reads
// it, and the others name it: they have one element between them.
func (p *part) sharedFormula(f *fields) {
	area := f.area()
	tokens, extra := f.formula()
	if f.short || p.formulaEl == nil {
		return
	}
	text, ok := p.formula(tokens, extra, place{row: p.formulaAt.row, col: p.formulaAt.col})
	if !ok {
		p.formulaEl = nil
		return
	}
	kind, group := attr("t", "shared"), attr("si", integer(p.groups))
	p.groups++
	p.follows(&ooxml.Element{Space: ooxml.NSSpreadsheet, Local: "f", Attrs: []xml.Attr{kind, group}})
	p.fail(p.charge.Text(elementBytes + 2*attrBytes))
	p.tell(text, kind, attr("ref", area), group)
}
