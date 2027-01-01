package sheet

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// tableRows are the rows of a table a structured reference names.
type tableRows struct{ headers, data, totals, this bool }

// table returns the table named name, nil for none.
func (e *formulaEval) table(name string) *Table {
	if len(e.doc.Tables) == 0 {
		return nil
	}
	if e.tables == nil {
		e.tables = make(map[string]*Table, len(e.doc.Tables))
		for i := range e.doc.Tables {
			t := &e.doc.Tables[i]
			if k := strings.ToLower(t.Name); e.tables[k] == nil {
				e.tables[k] = t
			}
		}
	}
	return e.tables[strings.ToLower(name)]
}

// tableAround returns the table that holds the cell of the formula, which a
// structured reference without the name of a table reads, nil for none.
func (p *fparser) tableAround() *Table {
	p.moved()
	for i := range p.e.doc.Tables {
		if !p.e.live() {
			return nil
		}
		if t := &p.e.doc.Tables[i]; t.holds(p.sheet, [2]int{p.row, p.col}) {
			return t
		}
	}
	return nil
}

// tableColumn returns the place of the column of t named name, false for none.
func (e *formulaEval) tableColumn(t *Table, name string) (int, bool) {
	places := e.tableColumns[t]
	if places == nil {
		places = make(map[string]int, len(t.Columns))
		for i := len(t.Columns) - 1; i >= 0; i-- {
			places[strings.ToLower(t.Columns[i])] = i
		}
		if e.tableColumns == nil {
			e.tableColumns = map[*Table]map[string]int{}
		}
		e.tableColumns[t] = places
	}
	i, ok := places[strings.ToLower(name)]
	return i, ok
}

// tableRef reads the brackets of a structured reference to the table t (ECMA-376
// Part 1, 18.17.2.4, structure-reference): a column, "[Amount]"; the row of the
// formula, "[@Price]"; a part of the table, "[#Totals]"; or a list of parts and
// a column or a range of columns, "[[#Headers],[Amount]:[Total]]". A "'" stands
// before a bracket, a "#" or a "'" of a column's name. Without a part it reads
// the rows of data. It is false for a table or a column the book does not have,
// and for the brackets of another workbook, "[1]Sheet1!A1".
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates, saved by Excel
//     2007, holds the results of [Budget]-[Actual] in FamilyBudget_TP10188408.xltx
//     and of SUBTOTAL(109,[Hotel]) in ExpenseReport_TP10073879.xltx, each in a
//     cell of the table it reads: a column where one value goes is the cell of it
//     on the row of the formula.
//   - litho/xlsx: tables/tables.xlsx, saved by Excel, holds those of the parts of
//     a table and of its row.
func (p *fparser) tableRef(t *Table) (fval, bool) {
	p.pos++
	var rows tableRows
	first, last := -1, -1
	// column reads the name of a column to the end of its brackets.
	column := func() (int, bool) {
		name, ok := p.columnName()
		if !ok || t == nil {
			return 0, false
		}
		i, ok := p.e.tableColumn(t, name)
		if !ok {
			i, ok = p.e.tableColumn(t, strings.TrimSpace(name))
		}
		return i, ok
	}
	ok := true
	// A column may be named by spaces alone: those before a list are none.
	if list := strings.TrimLeft(p.src[p.pos:], " \r\n\t"); strings.HasPrefix(list, "[") {
		p.space()
	}
	switch rest := p.src[p.pos:]; {
	case strings.HasPrefix(rest, "]"):
		p.pos++
		rows.data = true
	case strings.HasPrefix(rest, "@"):
		p.pos++
		rows.this = true
		if !strings.HasPrefix(p.src[p.pos:], "[") {
			if !p.eat("]") {
				first, ok = column()
				last = first
			}
			break
		}
		first, last, ok = p.columnRange(column)
		ok = ok && p.eat("]")
	case strings.HasPrefix(rest, "#"):
		ok = p.tablePart(&rows)
	case strings.HasPrefix(rest, "["):
		for more := true; ok && more; more = p.eat(",") {
			if p.space(); strings.HasPrefix(p.src[p.pos:], "[#") {
				p.pos++
				ok = first < 0 && p.tablePart(&rows)
				continue
			}
			if ok = first < 0; ok {
				first, last, ok = p.columnRange(column)
			}
		}
		ok = ok && p.eat("]")
	default:
		first, ok = column()
		last = first
	}
	next, _ := utf8.DecodeRuneInString(p.src[p.pos:])
	book := p.pos < len(p.src) && (next == '!' || next == '[' || next == '\'' || next == '_' || unicode.IsLetter(next) || unicode.IsDigit(next))
	if !ok || t == nil || book {
		if !book && p.e.why == "" {
			p.e.why = "it reads a table, or a column, the workbook does not define"
		}
		return fval{}, false
	}
	if first < 0 {
		first, last = 0, len(t.Columns)-1
	}
	if rows == (tableRows{}) {
		rows.data = true
	}
	return p.tableCells(t, rows, first, last)
}

// columnRange reads one column in its brackets, or two joined by ":".
func (p *fparser) columnRange(column func() (int, bool)) (first, last int, ok bool) {
	if !p.eat("[") {
		return 0, 0, false
	}
	if first, ok = column(); !ok || !p.eat(":") {
		return first, first, ok
	}
	if !p.eat("[") {
		return 0, 0, false
	}
	last, ok = column()
	return min(first, last), max(first, last), ok
}

// columnName reads the name of a column and the bracket that ends it.
func (p *fparser) columnName() (string, bool) {
	var name strings.Builder
	for ; p.pos < len(p.src); p.pos++ {
		switch c := p.src[p.pos]; c {
		case ']':
			p.pos++
			return name.String(), true
		case '[':
			return "", false
		case '\'':
			if p.pos++; p.pos == len(p.src) {
				return "", false
			}
			name.WriteByte(p.src[p.pos])
		default:
			name.WriteByte(c)
		}
	}
	return "", false
}

// tablePart reads the name of a part of a table and the bracket that ends it,
// and adds the part to rows.
func (p *fparser) tablePart(rows *tableRows) bool {
	end := strings.IndexByte(p.src[p.pos:], ']')
	if end < 0 {
		return false
	}
	part := p.src[p.pos : p.pos+end]
	p.pos += end + 1
	switch strings.ToLower(part) {
	case "#all":
		*rows = tableRows{headers: true, data: true, totals: true}
	case "#data":
		rows.data = true
	case "#headers":
		rows.headers = true
	case "#totals":
		rows.totals = true
	case "#this row":
		rows.this = true
	default:
		return false
	}
	return true
}

// tableCells returns the reference to the columns first to last of t in rows:
// #REF! for a header row or totals the table does not have, and #VALUE! for the
// row of a formula beside none of its rows of data.
func (p *fparser) tableCells(t *Table, rows tableRows, first, last int) (fval, bool) {
	top, bottom := t.Area.FirstRow, t.Area.LastRow
	from, to := top, bottom-t.Totals
	if t.Header {
		from++
	}
	if from > to || first > last || t.Area.FirstColumn+last > t.Area.LastColumn {
		return fval{}, false
	}
	switch {
	case rows.this:
		if p.moved(); p.row < from || p.row > to {
			return errorValue(errValue), true
		}
		from, to = p.row, p.row
	case rows.headers && rows.data && rows.totals:
		from, to = top, bottom
	case rows.headers && !t.Header, rows.totals && t.Totals == 0:
		if rows.data {
			// The part the table does not have adds no row.
			break
		}
		return errorValue(errRef), true
	case rows.headers && rows.data:
		from = top
	case rows.totals && rows.data:
		to = bottom
	case rows.headers && rows.totals:
		return fval{}, false
	case rows.headers:
		from, to = top, top
	case rows.totals:
		from, to = to+1, bottom
	}
	return p.reference(t.Sheet, from, t.Area.FirstColumn+first, to, t.Area.FirstColumn+last), true
}
