package sheet

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// ShownCell is a cell of a sheet that shows its formulas ([Sheet.ShowFormulas])
// which prints another text than its value.
type ShownCell struct {
	Row, Column int32
	// Formula is the index of its text in [Sheet.Formulas], [ShowsNothing] or
	// [ShowsValue].
	Formula int32
	// Rows and Columns are how far the relative references of the text move,
	// for a cell that shares the formula of another
	// ([Document.FormulaOffsets]).
	Rows, Columns int32
	// Days is what the reader added to the number of the cell for it to count
	// days from another date than the file does, which the number it shows
	// leaves out.
	Days int32
}

// The [ShownCell.Formula] of a cell that shows none.
const (
	// ShowsNothing is that of a cell a dynamic array fills, whose formula shows
	// in the first of them alone, and of one a protected sheet hides.
	ShowsNothing = -1
	// ShowsValue is that of a cell which shows its value.
	ShowsValue = -2
)

// ShownFormula is a text of the cells of [Sheet.Shown].
type ShownFormula struct {
	// Text is the formula as the file writes it, without the "=".
	Text string
	// Array reports one entered as an array, and a data table.
	Array bool

	// unnamed marks one that reads a workbook the file does not name, whose
	// cells print their values.
	unnamed bool
}

// shownCellCost and shownFormulaCost are what a [ShownCell] and a
// [ShownFormula] cost the conversion's budget, with the room their lists grow
// by and, for the second, its text apart.
const (
	shownCellCost    = 48
	shownFormulaCost = 64
)

// AddShownFormula adds f to the texts of sh and returns its index, within the
// memory of mem.
func (sh *Sheet) AddShownFormula(mem *limits.Budget, f ShownFormula) int32 {
	if !mem.Take(1, shownFormulaCost+int64(len(f.Text)), "formulas") {
		return ShowsNothing // the refusal stops the conversion
	}
	sh.Formulas = append(sh.Formulas, f)
	return int32(len(sh.Formulas) - 1) //nolint:gosec // fits int32: fewer than the bytes of a part
}

// AddShownCell adds c to the cells of sh, within the memory of mem.
func (sh *Sheet) AddShownCell(mem *limits.Budget, c ShownCell) {
	if mem.Take(1, shownCellCost, "formulas") {
		sh.Shown = append(sh.Shown, c)
	}
}

// before reports whether c comes before the cell at row and column.
func (c *ShownCell) before(row, column int) bool {
	return int(c.Row) < row || int(c.Row) == row && int(c.Column) < column
}

// showFormulas returns doc with the texts of the printed sheets that show their
// formulas as Excel writes them ([formulaWriter.shown]), and doc itself when
// there is no such sheet. It reports the formulas that print their stored
// results, those the file holds no text for and those that read a workbook it
// does not name, and apart those of them that print nothing.
func (b *builder) showFormulas(doc *Document, printed []bool) (*Document, error) {
	shows := func(i int) bool { return printed[i] && doc.Sheets[i] != nil && doc.Sheets[i].ShowFormulas }
	first := 0
	for first < len(doc.Sheets) && !shows(first) {
		first++
	}
	if first == len(doc.Sheets) {
		return doc, nil
	}
	e := newFormulaEval(b.ctx, doc)
	defer e.release()
	w := &formulaWriter{e: e, builtIn: doc.BuiltInFunction, books: doc.Books}
	out := *doc
	out.Sheets = slices.Clone(doc.Sheets)
	textless, unnamed, empty, missing := 0, 0, 0, int64(0)
	for i := first; i < len(doc.Sheets); i++ {
		if !shows(i) {
			continue
		}
		sh := doc.Sheets[i]
		ns := *sh
		out.Sheets[i] = &ns
		textless += sh.TextlessFormulas - sh.EmptyFormulas
		empty += sh.EmptyFormulas
		missing += sh.MissingCells
		ns.Formulas = slices.Clone(sh.Formulas)
		for k := range ns.Formulas {
			f := &ns.Formulas[k]
			if e.passed(1 + len(f.Text)/workPerStep); e.err != nil {
				return nil, e.err
			}
			// A longer formula than Excel holds shows no more than its start.
			text, named := w.shown(firstRunes(f.Text, MaxFormulaLen), i, f.Array)
			if text != f.Text && !e.mem.Take(int64(len(text)), 1, "formulas") {
				return nil, e.mem.Err()
			}
			f.Text, f.unnamed = text, !named
		}
		for _, c := range ns.Shown {
			if c.Formula >= 0 && ns.Formulas[c.Formula].unnamed {
				unnamed++
			}
		}
		without := ns.fillShown()
		unnamed -= without
		empty += without
	}
	e.table("") // lists them
	out.tables = e.tables
	for _, left := range []struct {
		n      int64
		effect warn.Effect
		msg    string
	}{
		{int64(textless), warn.Approximated, "%d formulas print their stored results, as the file holds no text to show for them"},
		{int64(unnamed), warn.Approximated, "%d formulas print their stored results, as they read a workbook the file does not name"},
		{int64(empty), warn.Omitted, "%d formulas print empty, as the file holds no result for them, nor their text or the name of the workbook they read"},
		{missing, warn.Omitted, "%d cells that a formula fills print empty, as the file does not hold them"},
	} {
		if left.n > 0 {
			b.warn(warn.ContentUnsupported, left.effect, fmt.Sprintf(left.msg, left.n))
		}
	}
	return &out, b.ctx.Err()
}

// OrderShown puts the cells of sh.Shown in the order the sheet reads them in.
func (sh *Sheet) OrderShown() {
	slices.SortFunc(sh.Shown, func(a, c ShownCell) int {
		switch {
		case a.before(int(c.Row), int(c.Column)):
			return -1
		case c.before(int(a.Row), int(a.Column)):
			return 1
		}
		return 0
	})
}

// shownAt returns what the cell at row and column prints in place of its value,
// nil for one that prints it.
func (sh *Sheet) shownAt(row, column int) *ShownCell {
	k := sort.Search(len(sh.Shown), func(k int) bool { return !sh.Shown[k].before(row, column) })
	if k == len(sh.Shown) || int(sh.Shown[k].Row) != row || int(sh.Shown[k].Column) != column {
		return nil
	}
	return &sh.Shown[k]
}

// showsFormulaAt reports whether the cell at row and column has a formula to
// show, or nothing, in place of its value.
func (sh *Sheet) showsFormulaAt(row, column int) bool {
	at := sh.shownAt(row, column)
	return at != nil && at.Formula != ShowsValue
}

// fillShown marks the cells of sh that hold no value and show a formula as
// cells that hold something, for the range the sheet prints to count them
// ([Cell.EmptyText]), and returns how many of them have a formula that does not
// show. The rows it changes are its own.
func (sh *Sheet) fillShown() (unnamed int) {
	own, at := false, 0
	for i := range sh.Rows {
		row := &sh.Rows[i]
		for at < len(sh.Shown) && int(sh.Shown[at].Row) < row.Index {
			at++
		}
		cloned := false
		for j := range row.Cells {
			c := &row.Cells[j]
			for at < len(sh.Shown) && sh.Shown[at].before(row.Index, c.Column) {
				at++
			}
			if at == len(sh.Shown) || int(sh.Shown[at].Row) != row.Index || int(sh.Shown[at].Column) != c.Column || hasContent(c) || c.EmptyText {
				continue
			}
			if !own {
				sh.Rows, own = slices.Clone(sh.Rows), true
				row = &sh.Rows[i]
			}
			if !cloned {
				row.Cells, cloned = slices.Clone(row.Cells), true
			}
			row.Cells[j].EmptyText = true
			if f := sh.Shown[at].Formula; f >= 0 && sh.Formulas[f].unnamed {
				unnamed++
			}
		}
	}
	return unnamed
}

// showFormulas makes g the grid of a sheet that shows its formulas, when it is
// one: from here on a column has twice its width, and a cell prints what it was
// typed as ([pageBuilder.typed]) within its own box. The rows keep the heights
// they have with the values ([builder.optimalHeights]), which is called before.
//
// # Corpus evidence
//
//   - probe, xlsx: showf-basics prints its columns of the default width, of
//     widths of their own and of defaultColWidth 12 twice as wide as without
//     the setting, breaks its pages and fits them to one on those widths, and
//     keeps the height of the row of three wrapped lines.
func (g *grid) showFormulas() {
	if !g.sh.ShowFormulas {
		return
	}
	g.formulas = true
	g.need = nil // no text runs over the next cell
	g.colPrefix, g.layoutColPrefix = nil, nil
}

// typed returns u as a sheet that shows its formulas prints it, nil for a cell
// that shows no text: its formula, or its constant as it was typed, a number in
// full whatever its format, the zero a view hides included. A number takes the
// decimal sign of the conversion's locale, and the text of a formula keeps the
// "." and the "," the file writes it with. Its font and its fill stay. All
// starts at the left but a constant text whose cell is aligned right or centred;
// a constant still shrinks and turns as its style says, and wraps when it is a
// text; a formula does none of them.
//
// # Corpus evidence
//
//   - probe, xlsx: showf-basics prints 45000 for a date, 0.25 for 25%,
//     12345678.9 and 1E+21 whole, TRUE and #N/A, and a 0 under showZeros="0",
//     its numbers and its formulas at the left of cells aligned right and
//     centred; a wrapped constant on three lines and a wrapped formula, a
//     shrunk and a turned one on one line, level, at its size; a turned
//     constant as its sheet without the setting. Nothing runs over an empty
//     cell beside it.
//   - litho/xlsx: show_formulas prints a constant text at the right of a cell
//     aligned right, and =SUM(D2:D4)*(1+B6) at the left of a centred one. No
//     page shows a centred constant text, which follows that on the right.
//   - probe, xlsx: showf-formulas prints the text of an array formula and of a
//     data table in each of their cells, and that of a dynamic array in the
//     first alone.
//   - probe, xlsx: showf-hidden and showf-hidden2 print no text in the cells of
//     a hidden format of their protected sheets, formulas and constants, locked
//     or not, and keep their fill, their borders, the color, the bar and the
//     icon of a rule, the height of their rows and their place in the printed
//     range. Excel for the web prints the text of merged ones, which stays
//     hidden here.
func (b *pageBuilder) typed(u *unit) *unit {
	if u.cell == nil {
		return nil
	}
	sh := b.g.sh
	c := Cell{Column: u.cell.Column, Href: u.cell.Href, Value: Value{Kind: Text}}
	number, formula := u.cell.Value.Number, false
	if at := sh.shownAt(u.r, u.c); at != nil {
		if at.Formula == ShowsNothing {
			return nil
		}
		number -= float64(at.Days)
		if at.Formula >= 0 && !sh.Formulas[at.Formula].unnamed {
			formula = true
			c.Value.Text = placedFormula(sh.Formulas[at.Formula].Text, b.p.sp.idx, [2]int{u.r, u.c}, int(at.Rows), int(at.Columns), b.doc.tables)
		}
	}
	if !formula {
		if !hasContent(u.cell) {
			return nil
		}
		switch u.cell.Value.Kind {
		case Number:
			decimal, _ := numfmt.Separators(b.opts.Locale)
			c.Value.Text = strings.Replace(excelNumber(number), ".", decimal, 1)
		case Text, Empty, Bool, Error:
			c.Value.Text, c.Runs = textOfValue(u.cell.Value), u.cell.Runs
		}
	}
	st := *u.st
	st.Format = ""
	al := &st.Align
	whole := !formula && u.cell.Value.Kind != Text // a text alone is broken
	al.Wrap = al.Wrap && !whole
	switch {
	case formula:
		*al = Alignment{Horizontal: al.Horizontal, Indent: al.Indent, RightToLeft: al.RightToLeft}
	case al.Rotation != 0 || al.Stacked:
	case (al.Horizontal == HJustify || al.Horizontal == HDistributed) && !whole:
		al.Wrap = true
	}
	placed := !formula && !whole && (al.Horizontal == HRight || al.Horizontal == HCenter)
	if al.Rotation == 0 && !al.Stacked && !placed {
		if al.Horizontal != HGeneral && al.Horizontal != HLeft {
			al.Indent = 0 // from another edge
		}
		al.Horizontal = HLeft
		f := resolveFont(st.Font, b.doc.Default.Font)
		f.zoom = b.g.printZoom()
		left, _, _ := b.excelInsets(f)
		al.Indent += b.iconRoom(u, left) // right of its icon
	}
	out := *u
	out.cell, out.st = &c, &st
	return &out
}
