package sheet

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// MaxFormulaLen is the longest formula evaluated, in characters: Excel's own
// bound, whose format holds no longer one.
const MaxFormulaLen = 8192

// maxFormulaDepth caps the formulas that references reach from one another
// before the rest is evaluated apart ([formulaEval.settle]), with what they
// nest, and maxFormulaNesting what one formula nests. Anti-DoS guards, not
// spec-mandated: Excel stops at 64 functions one in another, the parentheses
// between them aside.
const (
	maxFormulaDepth   = 64
	maxFormulaNesting = 256
)

// maxFormulaCells is the cells the formulas of one conversion read through
// their ranges past which a formula whose cell holds its result in the file
// prints that one instead of being computed: ten million reads take well
// under a second. Anti-DoS guard, not spec-mandated: Calc and Excel open a
// workbook with the results it holds, and a formula without one is computed
// whatever was read, as is a conditional format's.
const maxFormulaCells = 10_000_000

// The error values a formula evaluates to, as Calc shows them.
const (
	errDiv0  = "#DIV/0!"
	errValue = "#VALUE!"
	errRef   = "#REF!"
)

// fval is a value during a formula's evaluation: a Value, a range, or the
// number format a percent literal gives the result.
type fval struct {
	v Value
	// rng is set for a reference to more than one cell, and arr for an array
	// computed of them.
	rng *frange
	arr *array
	// percent marks a result a percent literal took part in, which Calc
	// shows in a percent format.
	percent bool
	// format is the number format of the first cell a sum or a lone
	// reference read, which Calc's result takes when its cell has none.
	format string
	// row and col are, for the value of a one-cell reference, the cell's
	// row and column plus one, which ROW and COLUMN read, and sheet its
	// sheet; zero for any other value.
	row, col, sheet int
	// link is the place a call of HYPERLINK that gave the value links to.
	link string
}

// ref returns the cells the value v is a reference to, false for a value
// that is none.
func (v fval) ref() (frange, bool) {
	switch {
	case v.rng != nil:
		return *v.rng, true
	case v.row > 0 && v.col > 0:
		return frange{sheet: v.sheet, rg: Range{FirstRow: v.row - 1, FirstColumn: v.col - 1, LastRow: v.row - 1, LastColumn: v.col - 1}}, true
	}
	return frange{}, false
}

// multiple reports whether v is a range or an array, not one value.
func (v fval) multiple() bool { return v.rng != nil || v.arr != nil }

// frange is a rectangle of cells of a sheet.
type frange struct {
	sheet int
	rg    Range
}

// evalState is where a formula cell stands in its evaluation: a cell met
// again before it is evaluated is a circular reference.
type evalState uint8

// The evaluation states.
const (
	evaluating evalState = iota
	evaluated
)

// formulaCell is a formula cell the evaluator has met.
type formulaCell struct {
	state evalState
	// ok reports a result computed here; without one val is the value the
	// file holds, and missing says that it holds none.
	ok, missing bool
	// order is, until the cell is evaluated, its index in
	// [formulaEval.open].
	order int
	val   fval
}

// formulaVisit is a formula cell being evaluated.
type formulaVisit struct {
	k [3]int
	// low is the lowest order of the cells still open that this one leads
	// to, its own to begin with, and loop reports that it met one.
	low  int
	loop bool
	// refused marks a formula that would be answered in part: it reads a
	// formula without a result. Its cell keeps the value the file holds.
	refused bool
	// rg is the range the formula was reading when its evaluation stopped,
	// nil for none, whose cells are evaluated before it is read again, from
	// the cell col of the row row, indexes in the sheet's lists.
	rg       *frange
	row, col int
}

// formulaEval evaluates the formulas of a document's cells.
type formulaEval struct {
	// ctx is the conversion's context, and mem its budget: an evaluator does
	// not outlive the conversion it serves.
	ctx   context.Context
	mem   *limits.Budget
	doc   *Document
	grids []*grid
	// cells holds the formula cells met, by sheet, row and column.
	cells map[[3]int]*formulaCell
	// path lists the cells being evaluated, each read by the one before,
	// and open those not evaluated yet: the cells of path, and the cells
	// that lead back to one of them. The cells that lead to one another
	// are found together, in one walk (Tarjan's strongly connected
	// components).
	path []formulaVisit
	open [][3]int
	// circular counts the cells evaluated that lead back to themselves.
	circular int
	reads    int
	// steps counts the rows and cells the ranges visit, read or not, for
	// the checks of ctx; err is ctx's error once a check met it, after
	// which every range reads empty.
	steps int
	err   error
	// unsupported records the functions met that are not evaluated, and
	// direct those of the formulas evalAt was given, not of the cells
	// they read.
	unsupported, direct map[string]bool
	// whole computes every formula of a book whose cached results are old
	// ([Document.Recalculated]).
	whole bool
	// deep is the cell a chain of formulas reached at [maxFormulaDepth]:
	// every formula of path stops where it stands, and settle evaluates
	// that cell, then those of path again, from the last.
	deep *[3]int
	// now is the moment NOW() and TODAY() read under Calc's rules, the
	// conversion's print date; zero leaves them unevaluated.
	now time.Time
	// locale picks the formats of their results.
	locale models.Locale
	// fileName is the name CELL("filename") gives, the conversion's
	// ([office.Options.SourceFileName]); empty leaves it unevaluated.
	fileName string
	// names holds the formulas of the document's defined names by sheet, -1
	// for the book, and name in lower case, nil until the first is read.
	names map[nameKey]string
	// named holds the value of each defined name read, and ranged the result
	// of each function of one range that visited [keptSteps] cells: the cells
	// that read them again share them. bound counts what a value depends on
	// besides the document: the place of the cell that reads it, or a cell
	// whose evaluation is not over. A value that added to it is not shared.
	named  map[readName]fval
	ranged map[rangedKey]fval
	bound  int
	// indexes holds the index of each range a criterion was looked up in, nil
	// for one met once, notIndexed those that are to have none, and
	// indexedCells counts the cells of all ([formulaEval.index]).
	indexes      map[frange]*rangeIndex
	sortedRanges map[frange]*numberList
	notIndexed   map[frange]bool
	indexedCells int
	// rangeArrays holds the array of each range read again as one, nil for one
	// met once, and keptElements counts the elements of all; arrayBytes is what
	// the arrays of the formulas being evaluated hold of the budget
	// ([fparser.matrix]).
	rangeArrays  map[frange]*array
	keptElements int
	arrayBytes   int64
	// runTexts holds the text of each cell of formatted runs read.
	runTexts map[*Cell]string
	// spares are the values of arrays no longer read, for the next ones
	// ([formulaEval.drop]).
	spares [][]Value
	// sortedOf is the last array sorted, and sortedArray its numbers
	// ([fparser.sorted]).
	sortedOf    *array
	sortedArray numberList
	// tables holds the tables by name in lower case, and tableColumns the
	// places of their columns, nil until the first is read ([fparser.table]).
	tables       map[string]*Table
	tableColumns map[*Table]map[string]int
	// matched counts the characters compared with a pattern
	// ([formulaEval.matches]).
	matched int
	// functions holds the functions of single values met, by name.
	functions map[string]function
	// why says what stopped the last formula that did not evaluate, empty
	// for a syntax the evaluator does not read.
	why string
}

// nameKey is a defined name in its scope, or the formula of one and the sheet
// of the cell that reads it.
type nameKey struct {
	sheet int
	name  string
}

// readName is the formula of a defined name and how it is read: ROW of a range is
// one number in a cell and an array in an argument of SUMPRODUCT.
type readName struct {
	nameKey
	arrays, lifts, whole bool
}

// rangedKey is a function of one range.
type rangedKey struct {
	fn string
	rg frange
}

// keptSteps is how many cells a function of one range visits before its result
// is kept, and sharedValueCost what a kept value holds, its key and its map
// entry with the map's share of buckets, its text apart.
const (
	keptSteps       = 64
	sharedValueCost = 512
)

// sharedValue returns the value of values at k, computed and kept by compute the
// first time: again each time while it fails, visits under least cells, or
// depends on more than the document ([formulaEval.bound]).
func sharedValue[K comparable](e *formulaEval, values *map[K]fval, k K, least int, compute func() (fval, bool)) (fval, bool) {
	if v, ok := (*values)[k]; ok {
		return v, true
	}
	bound, steps := e.bound, e.steps
	v, ok := compute()
	if !ok || v.arr != nil || e.bound != bound || e.steps-steps < least || e.deep != nil || e.err != nil ||
		!e.mem.Take(1, sharedValueCost+int64(len(v.v.Text)), "formula results") {
		return v, ok
	}
	if *values == nil {
		*values = map[K]fval{}
	}
	(*values)[k] = v
	return v, true
}

// newFormulaEval returns an evaluator over doc, which the formulas of its
// cells and of its conditional formats read.
func newFormulaEval(ctx context.Context, doc *Document) *formulaEval {
	grids := doc.grids
	if grids == nil {
		grids = make([]*grid, len(doc.Sheets))
	}
	e := &formulaEval{ctx: ctx, mem: limits.BudgetFrom(ctx), doc: doc, grids: grids, cells: map[[3]int]*formulaCell{}, unsupported: map[string]bool{}, direct: map[string]bool{}}
	return e
}

// grid returns the grid of the sheet s, made the first time a formula reads the
// sheet, nil for a sheet the document does not have.
func (e *formulaEval) grid(s int) *grid {
	if s < 0 || s >= len(e.grids) || e.doc.Sheets[s] == nil {
		return nil
	}
	if e.grids[s] == nil {
		e.grids[s] = newPlainGrid(e.ctx, e.doc, e.doc.Sheets[s])
	}
	return e.grids[s]
}

// cellValue returns the value of the cell (r, c) of sheet s as a formula
// reads it: its formula's result when it has one that evaluates, else the
// value the file holds. While deep is set it returns nothing: what reads the
// cell is evaluated again.
func (e *formulaEval) cellValue(s, r, c, depth int) fval {
	if e.grid(s) == nil || r < 0 || c < 0 || r >= maxRows || c >= maxColumns {
		return fval{v: Value{Kind: Error, Text: errRef}}
	}
	if e.deep != nil {
		return fval{}
	}
	g := e.grid(s)
	cell := g.cell(r, c)
	if cell == nil {
		return fval{}
	}
	if cell.Formula == "" || e.doc.computed {
		if cell.NoResult && e.why == "" {
			e.why = "it reads a formula that is not computed"
		}
		if cell.NoResult {
			e.bound++
		}
		return e.stored(g, r, c, cell)
	}
	k := [3]int{s, r, c}
	if fc := e.cells[k]; fc != nil {
		return e.read(fc)
	}
	if e.exhausted() && !cell.NoResult {
		fc := &formulaCell{state: evaluated, val: e.stored(g, r, c, cell)}
		e.cells[k] = fc
		return e.read(fc)
	}
	if depth >= maxFormulaDepth {
		e.deep = &k
		return fval{}
	}
	fc := &formulaCell{order: len(e.open)}
	e.cells[k] = fc
	e.open = append(e.open, k)
	e.path = append(e.path, formulaVisit{k: k, low: fc.order})
	if !e.evaluateLast(depth) {
		return fval{}
	}
	return e.read(fc)
}

// read returns the value of the formula cell fc to the formula being
// evaluated, the last of path, and marks there what that value makes of its
// result.
func (e *formulaEval) read(fc *formulaCell) fval {
	if len(e.path) == 0 {
		return fc.val
	}
	by := &e.path[len(e.path)-1]
	if fc.state == evaluating {
		e.bound++
		by.low, by.loop = min(by.low, fc.order), true
		return fval{}
	}
	if fc.missing {
		e.bound++
		by.refused = true
	}
	return fc.val
}

// evaluateLast evaluates the formula of the last cell of path, at depth, and
// takes the cell off path; false, the cell left there, when the evaluation
// stopped at a cell too deep. A cell that leads back to one still open waits
// for it, and all the cells that lead to one another keep the values the file
// holds: none has a result the others do not change.
func (e *formulaEval) evaluateLast(depth int) bool {
	last := len(e.path) - 1
	k := e.path[last].k
	g := e.grid(k[0])
	cell := g.cell(k[1], k[2])
	move := e.doc.FormulaOffsets[k]
	held := e.arrayBytes
	res, ok := e.eval(cell.Formula, k[0], k[1], k[2], move[0], move[1], depth+1, new(int))
	e.dropSince(held)
	if e.deep != nil {
		return false
	}
	v := e.path[last]
	e.path = e.path[:last]
	fc := e.cells[k]
	if fc.ok = ok && !v.refused && res.rng == nil; fc.ok {
		if f := g.baseStyle(k[1], k[2], cell).Format; !generalCode(f) {
			// A reference to the cell reads the format the cell shows its
			// result in.
			res.format = f
		}
		// A cell that reads a linked one shows its text alone.
		res.link = ""
		if e.doc.ExcelRules && res.v.Kind == Empty {
			// A formula that reads an empty cell is 0 in Excel.
			res.v = Value{Kind: Number}
		}
		fc.val = res
		if n := len(res.v.Text); res.row == 0 && n > 0 && !e.mem.Take(1, int64(n), "formula results") {
			e.err = context.Cause(e.ctx)
		}
	}
	if v.low < fc.order && last > 0 {
		by := &e.path[last-1]
		by.low = min(by.low, v.low)
		return true
	}
	members := e.open[fc.order:]
	e.open = e.open[:fc.order]
	circular := v.loop || len(members) > 1
	if circular {
		e.circular += len(members)
	}
	for _, m := range members {
		mc, g := e.cells[m], e.grid(m[0])
		if mc.state = evaluated; circular {
			mc.ok = false
		}
		if !mc.ok {
			cell := g.cell(m[1], m[2])
			mc.val, mc.missing = e.stored(g, m[1], m[2], cell), cell.NoResult
		}
	}
	return true
}

// compute evaluates the formula of the cell k, however long the chain of
// formulas it reads, and returns its value and whether it is a result
// computed here.
func (e *formulaEval) compute(k [3]int) (fval, bool) {
	e.cellValue(k[0], k[1], k[2], 0)
	e.settle()
	fc := e.cells[k]
	if fc == nil || fc.state != evaluated {
		return fval{}, false
	}
	return fc.val, fc.ok
}

// settle evaluates the cells of path that stopped at a cell too deep: that
// cell, with the rest of its chain, then those of path from the last, each
// reading results. A chain so takes the memory of a list, not of the stack,
// and evaluates each formula twice, once more for each other chain it reads.
func (e *formulaEval) settle() {
	for e.err == nil {
		if d := e.deep; d != nil {
			e.deep = nil
			if e.cells[*d] == nil {
				e.cellValue(d[0], d[1], d[2], 0)
				continue
			}
		}
		if len(e.path) == 0 {
			return
		}
		if k, ok := e.nextUnread(); ok {
			e.cellValue(k[0], k[1], k[2], 0)
			continue
		}
		e.evaluateLast(0)
	}
}

// nextUnread returns the next formula cell not met yet of the range the last
// cell of path was reading, false when none is left. Each cell passed counts
// as a read.
func (e *formulaEval) nextUnread() ([3]int, bool) {
	v := &e.path[len(e.path)-1]
	if v.rg == nil {
		return [3]int{}, false
	}
	rg := v.rg.rg
	g := e.grid(v.rg.sheet)
	for ; v.row < len(g.rowOrder) && g.rowOrder[v.row] <= rg.LastRow; v.row, v.col = v.row+1, 0 {
		r := g.rowOrder[v.row]
		cells := g.rows[r].Cells
		if v.col == 0 {
			v.col = sort.Search(len(cells), func(i int) bool { return cells[i].Column >= rg.FirstColumn })
		}
		for v.col < len(cells) && cells[v.col].Column <= rg.LastColumn {
			c := &cells[v.col]
			v.col++
			if !e.live() {
				v.rg = nil
				return [3]int{}, false
			}
			e.reads++
			if k := [3]int{v.rg.sheet, r, c.Column}; c.Formula != "" && e.cells[k] == nil {
				return k, true
			}
		}
	}
	v.rg = nil
	return [3]int{}, false
}

// stored returns the value the file holds for a cell.
func (e *formulaEval) stored(g *grid, r, c int, cell *Cell) fval {
	v := cell.Value
	if v.Kind == Text && v.Text == "" && len(cell.Runs) > 0 {
		v.Text = e.runText(cell)
	}
	if e.doc.ExcelRules && cell.EmptyText {
		v = Value{Kind: Text}
	}
	if v.Kind == Number && !numeric.Finite(v.Number) {
		// No cell holds one, and the functions count on finite numbers.
		v = Value{Kind: Error, Text: errNum}
	}
	return fval{v: v, format: g.baseStyle(r, c, cell).Format}
}

// runText returns the text of the runs of cell, joined once for all the formulas
// that read it.
func (e *formulaEval) runText(cell *Cell) string {
	if s, ok := e.runTexts[cell]; ok {
		return s
	}
	n := 0
	for _, run := range cell.Runs {
		n += len(run.Text)
	}
	if !e.mem.Take(1, sharedValueCost+int64(n), "formula results") {
		return ""
	}
	var sb strings.Builder
	sb.Grow(n)
	for _, run := range cell.Runs {
		sb.WriteString(run.Text)
	}
	if e.runTexts == nil {
		e.runTexts = map[*Cell]string{}
	}
	e.runTexts[cell] = sb.String()
	return e.runTexts[cell]
}

// evalAt evaluates the formula f as the cell (r, c) of sheet s reads it,
// its relative references moved dr rows and dc columns. Once the context
// ends it computes nothing.
func (e *formulaEval) evalAt(f string, s, r, c, dr, dc int) (fval, bool) {
	return e.evalPart(f, s, r, c, dr, dc, new(int))
}

// evalPart is evalAt for a formula that is a part of another, which has read
// *read characters through names ([formulaEval.charge]).
func (e *formulaEval) evalPart(f string, s, r, c, dr, dc int, read *int) (fval, bool) {
	if !e.live() {
		return fval{}, false
	}
	for {
		held := e.arrayBytes
		v, ok := e.eval(f, s, r, c, dr, dc, 0, read)
		e.dropSince(held)
		if e.deep == nil {
			return v, ok
		}
		if e.settle(); e.err != nil {
			return fval{}, false
		}
	}
}

// exhausted reports an evaluator that has read [maxFormulaCells] cells,
// past which the formulas the file holds a result for are not computed.
func (e *formulaEval) exhausted() bool {
	return e.reads > maxFormulaCells
}

// keepsResult reports a formula whose cell holds its result in the file, which
// prints that one instead of being computed at the cost n, past most; what
// says what it costs. A formula without a result is computed at any cost the
// memory budget bears.
func (e *formulaEval) keepsResult(n, most int64, what string) bool {
	if n <= most || e.whole || len(e.path) == 0 {
		return false
	}
	k := e.path[len(e.path)-1].k
	if cell := e.grid(k[0]).cell(k[1], k[2]); cell == nil || cell.NoResult {
		return false
	}
	if e.why == "" {
		e.why = fmt.Sprintf("it computes more than %d %s", most, what)
	}
	return true
}

// eval evaluates the formula f of the cell (r, c) of sheet s, its
// relative references moved dr rows and dc columns, false when it holds
// what the evaluator does not compute: a function it does not know, a
// reference it cannot resolve, a syntax it does not read.
func (e *formulaEval) eval(f string, s, r, c, dr, dc, depth int, read *int) (fval, bool) {
	if tooLong(f) {
		e.why = longFormula
		return fval{}, false
	}
	f = strings.TrimSpace(f)
	for _, p := range []string{"of:", "msoxl:", "oooc:"} {
		f = strings.TrimPrefix(f, p)
	}
	f = strings.TrimPrefix(f, "=")
	p := &fparser{e: e, src: f, sheet: s, row: r, col: c, dr: dr, dc: dc, depth: depth, start: depth, given: depth == 0, read: read}
	if depth > 0 {
		cell := e.grid(s).cell(r, c)
		if cell != nil && cell.Spread {
			e.unsupported["array formulas that fill several cells"] = true
			return fval{}, false
		}
		p.arrays = cell != nil && cell.Array
		p.meets = cell != nil && !cell.Array
		p.lifts, p.whole = p.arrays, p.arrays
	}
	v, ok := p.comparison()
	p.space()
	if !ok || p.pos != len(p.src) {
		return fval{}, false
	}
	if p.one(&v) || !p.whole {
		return v, v.arr == nil
	}
	return p.first(v)
}

// first returns the first element of v, the result of an array formula, which
// its cell shows; false for the results that fill other cells too.
func (p *fparser) first(v fval) (fval, bool) {
	cell := p.e.grid(p.sheet).cell(p.row, p.col)
	switch {
	case v.arr != nil && (!cell.Spills || v.arr.rows == 1 && v.arr.columns == 1):
		first := v.arr.at(0, 0)
		return first, true
	case v.rng != nil && !cell.Spills:
		at := v.rng.rg
		return p.reference(v.rng.sheet, at.FirstRow, at.FirstColumn, at.FirstRow, at.FirstColumn), true
	}
	return fval{}, false
}

// one makes v, a range where one value is read, its cell on the row or the
// column of the formula, #VALUE! when it crosses neither: the implicit
// intersection of Excel and Calc. It reports whether v is one value: a
// range stands for all its cells where [fparser.meets] is not set.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: LoanAmortization, saved by Excel, computes each row of
//     its schedule by names of whole columns, IF(Pay_Num<>"",Total_Pay-Int,"").
func (p *fparser) one(v *fval) bool {
	switch {
	case !v.multiple():
		return true
	case !p.meets || p.placing:
		return false
	case v.arr != nil:
		// An array gives its first element.
		first := v.arr.at(0, 0)
		p.e.drop(*v, first)
		*v = first
		return true
	}
	p.moved()
	r, c := v.rng.rg.FirstRow, v.rng.rg.FirstColumn
	if v.rng.rg.LastRow > r {
		r = p.row
	}
	if v.rng.rg.LastColumn > c {
		c = p.col
	}
	if !inRange(v.rng.rg, [2]int{r, c}) || r == p.row && c == p.col && v.rng.sheet == p.sheet {
		*v = errorValue(errValue)
		return true
	}
	*v = p.reference(v.rng.sheet, r, c, r, c)
	return true
}

// fparser reads and evaluates one formula as it goes.
type fparser struct {
	e        *formulaEval
	src      string
	pos      int
	sheet    int
	row, col int
	dr, dc   int
	depth    int
	// start is the depth the formula is read at, 1 for the formula of a
	// cell nothing else is waiting for.
	start int
	// given marks the formula evalAt was given, not one of the cells it
	// reads.
	given bool
	// placing gives a reference the place of its cells alone, unread
	// ([fparser.refSheet]).
	placing bool
	// meets marks the formula of a cell that is no array formula, outside
	// the arguments that take arrays, where a range is read as one of its
	// cells ([fparser.one]).
	meets bool
	// arrays marks what is read as an array, an array formula, an argument of
	// SUMPRODUCT or one of a function that reads a range whole: a function of
	// one value gives it one result for each cell of its range.
	arrays bool
	// lifts computes with the arrays the ranges are, element by element, as
	// an array formula and the arguments that are arrays do, and whole marks an
	// array formula, all of whose functions do ([fparser.liftsArguments]).
	lifts, whole bool
	// named marks the formula of a defined name, whose relative references
	// wrap around the edges of the sheet ([fparser.defined]).
	named bool
	// read counts the characters read through names and INDIRECT for the
	// formula, shared by the parsers it takes ([formulaEval.charge]).
	read *int
}

// space skips white space.
func (p *fparser) space() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\n' || p.src[p.pos] == '\r' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

// eat consumes s when the input continues with it.
func (p *fparser) eat(s string) bool {
	p.space()
	if strings.HasPrefix(p.src[p.pos:], s) {
		p.pos += len(s)
		return true
	}
	return false
}

// comparison reads a = <> < > <= >= comparison, the loosest binding
// operators.
func (p *fparser) comparison() (fval, bool) {
	a, ok := p.concat()
	if !ok {
		return a, false
	}
	for _, op := range []string{"<>", "<=", ">=", "=", "<", ">"} {
		if p.eat(op) {
			b, ok := p.concat()
			if !ok {
				return b, false
			}
			return p.binary(a, b, func(a, b fval) fval { return p.e.compare(op, a.v, b.v) })
		}
	}
	return a, true
}

// concat reads & concatenations.
func (p *fparser) concat() (fval, bool) {
	a, ok := p.additive()
	if !ok {
		return a, false
	}
	for p.eat("&") {
		b, ok := p.additive()
		if !ok {
			return b, false
		}
		if a, ok = p.binary(a, b, p.e.joinedText); !ok {
			return a, false
		}
	}
	return a, true
}

// joinedText returns the text of a and of b, one after the other.
func (e *formulaEval) joinedText(a, b fval) fval {
	switch {
	case a.v.Kind == Error:
		return fval{v: a.v}
	case b.v.Kind == Error:
		return fval{v: b.v}
	}
	x, y := e.text(a.v), e.text(b.v)
	if len(x)+len(y) > maxCellText {
		// A text past what a cell holds is an error, as Excel answers it: a
		// chain of cells each joining the one before to itself would
		// otherwise double its text a cell.
		return errorValue(errValue)
	}
	e.worked(len(x) + len(y))
	return fval{v: Value{Kind: Text, Text: x + y}}
}

// additive reads + and - operations.
func (p *fparser) additive() (fval, bool) {
	a, ok := p.multiplicative()
	if !ok {
		return a, false
	}
	for {
		var op byte
		switch {
		case p.eat("+"):
			op = '+'
		case p.eat("-"):
			op = '-'
		default:
			return a, true
		}
		b, ok := p.multiplicative()
		if !ok {
			return b, false
		}
		if a, ok = p.arith(op, a, b); !ok {
			return a, false
		}
	}
}

// multiplicative reads * and / operations.
func (p *fparser) multiplicative() (fval, bool) {
	a, ok := p.power()
	if !ok {
		return a, false
	}
	for {
		var op byte
		switch {
		case p.eat("*"):
			op = '*'
		case p.eat("/"):
			op = '/'
		default:
			return a, true
		}
		b, ok := p.power()
		if !ok {
			return b, false
		}
		if a, ok = p.arith(op, a, b); !ok {
			return a, false
		}
	}
}

// power reads ^ operations, left to right as Calc evaluates them.
func (p *fparser) power() (fval, bool) {
	a, ok := p.unary()
	if !ok {
		return a, false
	}
	for p.eat("^") {
		b, ok := p.unary()
		if !ok {
			return b, false
		}
		if a, ok = p.arith('^', a, b); !ok {
			return a, false
		}
	}
	return a, true
}

// joined reads a reference made of references joined by ":", the smallest
// range that holds them all (ECMA-376 Part 1, 18.17.2.2, the reference
// operator ":"), or a value alone.
func (p *fparser) joined() (fval, bool) {
	a, ok := p.primary()
	for ok && strings.HasPrefix(p.src[p.pos:], ":") {
		p.pos++
		b, bok := p.primary()
		x, xok := a.ref()
		y, yok := b.ref()
		if !bok || !xok || !yok || x.sheet != y.sheet {
			return fval{}, false
		}
		a = p.reference(x.sheet, min(x.rg.FirstRow, y.rg.FirstRow), min(x.rg.FirstColumn, y.rg.FirstColumn), max(x.rg.LastRow, y.rg.LastRow), max(x.rg.LastColumn, y.rg.LastColumn))
	}
	return a, ok
}

// unary reads signs, however many, then a value and its postfix percents. Two
// minus signs cancel, but still make a number of the value.
func (p *fparser) unary() (fval, bool) {
	minus := 0
	for {
		if p.eat("-") {
			minus++
		} else if !p.eat("+") {
			break
		}
	}
	v, ok := p.joined()
	if !ok {
		return v, false
	}
	for p.eat("%") {
		if v, ok = p.arith('/', v, numberValue(100)); !ok {
			return v, false
		}
		v.percent = v.arr == nil
	}
	if minus > 2 {
		minus = 2 - minus%2
	}
	for range minus {
		if v, ok = p.arith('-', numberValue(0), v); !ok {
			return v, false
		}
	}
	return v, true
}

// primary reads a number, a string, a parenthesised expression, a
// function call, a boolean or a reference.
func (p *fparser) primary() (fval, bool) {
	p.depth++
	defer func() { p.depth-- }()
	if p.start > 1 && p.depth > maxFormulaDepth {
		if p.e.deep == nil {
			p.e.deep = &[3]int{p.sheet, p.row, p.col}
		}
		return fval{}, false
	}
	if p.depth > maxFormulaNesting {
		p.e.why = fmt.Sprintf("it nests more than %d deep, or a name in it refers to itself", maxFormulaNesting)
		return fval{}, false
	}
	p.space()
	if p.pos >= len(p.src) {
		return fval{}, false
	}
	c := p.src[p.pos]
	switch {
	case c == '(':
		p.pos++
		v, ok := p.comparison()
		if !ok || !p.eat(")") {
			return v, false
		}
		return v, true
	case c == '"':
		return p.str()
	case c >= '0' && c <= '9' && p.wholeRows():
		return p.wholeRef(p.sheet)
	case c >= '0' && c <= '9' || c == '.' && p.pos+1 < len(p.src) && p.src[p.pos+1] >= '0' && p.src[p.pos+1] <= '9':
		return p.number()
	case c == '[' && len(p.e.doc.Tables) > 0:
		return p.tableRef(p.tableAround())
	case c == '[':
		return p.odfRef()
	case c == '{':
		p.pos++
		return p.constant()
	case c == '#':
		return p.errorCode()
	}
	return p.name()
}

// errorCode reads an error value.
func (p *fparser) errorCode() (fval, bool) {
	for _, code := range errorCodes {
		if strings.HasPrefix(p.src[p.pos:], code) {
			p.pos += len(code)
			return errorValue(code), true
		}
	}
	return fval{}, false
}

// errorCodes are the error values, in the order ERROR.TYPE numbers them.
var errorCodes = []string{"#NULL!", errDiv0, errValue, errRef, "#NAME?", errNum, errNA}

// str reads a string literal, a doubled quote standing for one.
func (p *fparser) str() (fval, bool) {
	var sb strings.Builder
	p.pos++
	for p.pos < len(p.src) {
		if p.src[p.pos] == '"' {
			if p.pos+1 < len(p.src) && p.src[p.pos+1] == '"' {
				sb.WriteByte('"')
				p.pos += 2
				continue
			}
			p.pos++
			return fval{v: Value{Kind: Text, Text: sb.String()}}, true
		}
		sb.WriteByte(p.src[p.pos])
		p.pos++
	}
	return fval{}, false
}

// number reads a number literal.
func (p *fparser) number() (fval, bool) {
	start := p.pos
	for p.pos < len(p.src) && (p.src[p.pos] >= '0' && p.src[p.pos] <= '9' || p.src[p.pos] == '.') {
		p.pos++
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'E' || p.src[p.pos] == 'e') {
		q := p.pos + 1
		if q < len(p.src) && (p.src[q] == '+' || p.src[q] == '-') {
			q++
		}
		if q < len(p.src) && p.src[q] >= '0' && p.src[q] <= '9' {
			for q < len(p.src) && p.src[q] >= '0' && p.src[q] <= '9' {
				q++
			}
			p.pos = q
		}
	}
	n, err := strconv.ParseFloat(p.src[start:p.pos], 64)
	if err != nil {
		return fval{}, false
	}
	return fval{v: Value{Kind: Number, Number: n}}, true
}

// name reads a function call, TRUE or FALSE, a defined name, or an A1
// reference, the last two with their optional sheet ("Sheet2!A1",
// "'My sheet'!$A$1:B3").
func (p *fparser) name() (fval, bool) {
	start := p.pos
	sheet := p.sheet
	if p.src[p.pos] == '\'' {
		end := strings.Index(p.src[p.pos+1:], "'!")
		for end >= 0 && strings.HasPrefix(p.src[p.pos+1+end:], "''") {
			next := strings.Index(p.src[p.pos+1+end+2:], "'!")
			if next < 0 {
				end = -1
				break
			}
			end += 2 + next
		}
		if end < 0 {
			return fval{}, false
		}
		name := strings.ReplaceAll(p.src[p.pos+1:p.pos+1+end], "''", "'")
		p.pos += end + 3
		if external(name) {
			return fval{}, false
		}
		if sheet = p.e.sheetIndex(name); sheet < 0 {
			return fval{v: Value{Kind: Error, Text: errRef}}, true
		}
	}
	idStart := p.pos
	word := p.word()
	if word == "" {
		return fval{}, false
	}
	if p.pos < len(p.src) && p.src[p.pos] == '!' && sheet == p.sheet && start == idStart {
		if sheet = p.e.sheetIndex(word); sheet < 0 {
			return fval{v: Value{Kind: Error, Text: errRef}}, true
		}
		p.pos++
		return p.cellsOrName(sheet, p.word())
	}
	if len(p.e.doc.Tables) > 0 && p.pos < len(p.src) && p.src[p.pos] == '[' {
		return p.tableRef(p.e.table(word))
	}
	end := p.pos
	if p.eat("(") {
		return p.call(p.e.calledFunction(word))
	}
	p.pos = end // the word is read again as a reference
	switch strings.ToUpper(word) {
	case "TRUE":
		return fval{v: Value{Kind: Bool, Number: 1}}, true
	case "FALSE":
		return fval{v: Value{Kind: Bool}}, true
	}
	return p.cellsOrName(sheet, word)
}

// calledFunction returns the name of the function word names, in capitals,
// without the namespace of a later one: OpenFormula writes
// COM.MICROSOFT.SWITCH (ODF 1.3 Part 4, 4.15), and Excel _xlfn.SWITCH and
// _xlfn._xlws.SORT.
//
// CEILING and FLOOR of an OpenDocument book are its own, which round a negative
// number up and down (ODF 1.3 Part 4, CEILING and FLOOR), and those of Excel
// are in the namespace.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/functions.ods holds -12 for FLOOR(-11;-2) and -10 for
//     CEILING(-11;-2), where COM.MICROSOFT.FLOOR(-2.5;-2) is -2.
func (e *formulaEval) calledFunction(word string) string {
	word = strings.ToUpper(word)
	if !e.doc.ExcelRules && (word == "CEILING" || word == "FLOOR") {
		return word + ".ODF"
	}
	for _, space := range []string{"COM.MICROSOFT.", "_XLFN.", "_XLWS."} {
		word = strings.TrimPrefix(word, space)
	}
	return word
}

// word reads the letters, digits and signs that names, functions and
// references are made of.
func (p *fparser) word() string {
	start := p.pos
	for p.pos < len(p.src) {
		r, size := utf8.DecodeRuneInString(p.src[p.pos:])
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' && r != '$' {
			break
		}
		p.pos += size
	}
	return p.src[start:p.pos]
}

// cellsOrName reads the word just read, of the sheet s, as the defined name
// it is, else as the A1 reference it starts: no name of an Excel book looks
// like a reference (ECMA-376 Part 1, 18.17.2.5). One of an OpenDocument book
// may, num1 say, which is a cell where a range starts with it, as Calc reads
// num1:num2.
func (p *fparser) cellsOrName(s int, word string) (fval, bool) {
	cells := p.pos < len(p.src) && p.src[p.pos] == ':' && isCell(word)
	if f, ok := p.e.definedName(s, word); ok && !cells {
		if p.placing {
			return p.defined(f)
		}
		return sharedValue(p.e, &p.e.named, readName{nameKey{p.sheet, f}, p.arrays, p.lifts, p.whole}, 0, func() (fval, bool) { return p.defined(f) })
	}
	if t := p.e.table(word); t != nil {
		return p.tableCells(t, tableRows{data: true}, 0, len(t.Columns)-1)
	}
	p.pos -= len(word)
	v, ok := p.a1Ref(s)
	if !ok && p.e.why == "" && word != "" {
		p.e.why = fmt.Sprintf("the workbook does not define the name %q", warn.Shown(word))
	}
	return v, ok
}

// definedName returns the formula of the document's name of the sheet s, or
// of the book, false for none.
func (e *formulaEval) definedName(s int, name string) (string, bool) {
	if e.names == nil {
		e.names = make(map[nameKey]string, len(e.doc.Names))
		for _, n := range e.doc.Names {
			k := nameKey{max(n.Sheet, -1), strings.ToLower(n.Name)}
			if _, ok := e.names[k]; !ok {
				e.names[k] = n.Formula
			}
		}
	}
	if len(e.names) == 0 {
		return "", false
	}
	name = strings.ToLower(name)
	f, ok := e.names[nameKey{s, name}]
	if !ok {
		f, ok = e.names[nameKey{-1, name}]
	}
	return f, ok
}

// defined evaluates the formula f of a defined name, whose relative
// references are written as the cell A1 reads them.
func (p *fparser) defined(f string) (fval, bool) {
	if !p.e.charge(f, p.read) {
		return fval{}, false
	}
	q := &fparser{e: p.e, src: strings.TrimPrefix(strings.TrimSpace(f), "="), sheet: p.sheet, row: p.row, col: p.col, dr: p.row, dc: p.col, depth: p.depth, start: p.start, given: p.given, placing: p.placing, arrays: p.arrays, lifts: p.lifts, whole: p.whole, named: true, read: p.read}
	v, ok := q.comparison()
	q.space()
	return v, ok && q.pos == len(q.src)
}

// maxNamedChars caps the characters one formula reads through the names it
// uses and the texts it gives INDIRECT, each counted every time it is read.
// Anti-DoS guard, not spec-mandated: names that each read another twice are
// otherwise read without end, and a formula holds [MaxFormulaLen] itself. Past
// it the formula is not computed, as one that calls an unknown function.
const maxNamedChars = 1 << 20

// longFormula says why a formula past [MaxFormulaLen] is not computed.
var longFormula = fmt.Sprintf("it is longer than %d characters", MaxFormulaLen)

// tooLong reports a formula past [MaxFormulaLen].
func tooLong(f string) bool {
	return len(f) > MaxFormulaLen && utf8.RuneCountInString(f) > MaxFormulaLen
}

// charge adds to *read the bytes of f, which a formula reads through a
// name or INDIRECT, and reports whether the evaluation goes on.
func (e *formulaEval) charge(f string, read *int) bool {
	if *read += 1 + len(f); tooLong(f) {
		e.why = longFormula
		return false
	}
	if *read > maxNamedChars {
		e.why = fmt.Sprintf("the names it uses are read for more than %d characters", maxNamedChars)
		return false
	}
	return e.live()
}

// cellInfo computes CELL("filename") and CELL("filename";reference), its
// name read: the name of the file and that of the sheet of the reference, of
// the formula without one, as each application writes them (ECMA-376 Part 1,
// 18.17.7 CELL; ODF 1.3 Part 4, 6.13.3). Both put the folder first, which
// the conversion does not know. It reads no cell: the reference may be the
// formula's own cell. It is false for other information, without a file name,
// and for a reference it does not read.
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.3.1 prints =CELL("filename") of the sheet
//     Budget of "Report v2.fods" as 'Report v2.fods'#$Budget.
func (p *fparser) cellInfo() (fval, bool) {
	p.space()
	if p.e.fileName == "" || p.pos >= len(p.src) || p.src[p.pos] != '"' {
		return fval{}, false
	}
	info, ok := p.str()
	if !ok || !strings.EqualFold(info.v.Text, "filename") {
		return fval{}, false
	}
	s := p.sheet
	if p.eat(",") || p.eat(";") {
		if s, ok = p.refSheet(); !ok {
			return fval{}, false
		}
	}
	if !p.eat(")") || s < 0 || s >= len(p.e.doc.Sheets) || p.e.doc.Sheets[s] == nil {
		return fval{}, false
	}
	name := p.e.doc.Sheets[s].Name
	if p.e.doc.ExcelRules {
		return fval{v: Value{Kind: Text, Text: "[" + p.e.fileName + "]" + name}}, true
	}
	return fval{v: Value{Kind: Text, Text: "'" + p.e.fileName + "'#$" + name}}, true
}

// refSheet reads a reference and returns the index of its sheet, not the
// value of its cells.
func (p *fparser) refSheet() (int, bool) {
	p.placing = true
	v, ok := p.primary()
	p.placing = false
	if !ok || v.rng == nil {
		return 0, false
	}
	return v.rng.sheet, true
}

// external reports a quoted sheet name that names another workbook's
// sheet ("[1]Sheet1", "C:\dir\[book.xlsx]Sheet1"): the formula grammar
// brackets the workbook of an external reference (ECMA-376 Part 1,
// 18.17.2, book-prefix). Such a formula keeps its stored result: a
// computation reads nothing outside the file.
func external(name string) bool {
	return strings.ContainsAny(name, "[]")
}

// sheetIndex returns the index of the sheet named name, -1 for none.
func (e *formulaEval) sheetIndex(name string) int {
	for i, sh := range e.doc.Sheets {
		if sh != nil && strings.EqualFold(sh.Name, name) {
			return i
		}
	}
	return -1
}

// a1Ref reads an A1 cell or range reference on sheet s, or one of whole
// columns or rows.
func (p *fparser) a1Ref(s int) (fval, bool) {
	start := p.pos
	r0, c0, ok := p.cellRef()
	if !ok {
		p.pos = start
		return p.wholeRef(s)
	}
	r1, c1 := r0, c0
	if end := p.pos; p.pos < len(p.src) && p.src[p.pos] == ':' {
		p.pos++
		if r1, c1, ok = p.cellRef(); !ok {
			// Another kind of reference ends the range ([fparser.joined]).
			p.pos, r1, c1 = end, r0, c0
		}
	}
	return p.reference(s, r0, c0, r1, c1), true
}

// wholeRef reads a reference to whole columns or rows of the sheet s,
// "$A:$C" or "$1:$3" (ECMA-376 Part 1, 18.17.2.3).
func (p *fparser) wholeRef(s int) (fval, bool) {
	part := func() (at int, column, ok bool) {
		abs := p.pos < len(p.src) && p.src[p.pos] == '$'
		if abs {
			p.pos++
		}
		start := p.pos
		word := p.word()
		q := &fparser{src: word + "$1"}
		if _, at, ok = q.cellRef(); ok && q.pos == len(q.src) {
			if !abs {
				p.moved()
				at += p.dc
			}
			return at, true, at >= 0 && at < maxColumns
		}
		q = &fparser{src: "$A$" + p.src[start:p.pos]}
		if at, _, ok = q.cellRef(); ok && q.pos == len(q.src) {
			if !abs {
				p.moved()
				at += p.dr
			}
			return at, false, at >= 0 && at < maxRows
		}
		return 0, false, false
	}
	first, column, ok := part()
	if !ok || !strings.HasPrefix(p.src[p.pos:], ":") {
		return fval{}, false
	}
	p.pos++
	last, too, ok := part()
	if !ok || too != column {
		return fval{}, false
	}
	if column {
		return p.reference(s, 0, first, maxRows-1, last), true
	}
	return p.reference(s, first, 0, last, maxColumns-1), true
}

// wholeRows reports whether the digits the input goes on with start a reference
// to whole rows, "1:3".
func (p *fparser) wholeRows() bool {
	rest := strings.TrimLeft(p.src[p.pos:], "0123456789")
	if !strings.HasPrefix(rest, ":") {
		return false
	}
	rest = strings.TrimPrefix(rest[1:], "$")
	return rest != "" && rest[0] >= '0' && rest[0] <= '9'
}

// maxRefLetters and maxRefDigits are the most letters of a column and digits
// of a row a reference is read with, so that neither number overflows an
// int. Anti-DoS guard, not spec-mandated: an Excel sheet ends at XFD1048576.
const (
	maxRefLetters = 4
	maxRefDigits  = 8
)

// cellRef reads one A1 cell reference, its relative parts moved by the
// parser's offset.
func (p *fparser) cellRef() (row, col int, ok bool) {
	absC := p.pos < len(p.src) && p.src[p.pos] == '$'
	if absC {
		p.pos++
	}
	col = 0
	n := 0
	for p.pos < len(p.src) && n < maxRefLetters {
		ch := p.src[p.pos] | 0x20
		if ch < 'a' || ch > 'z' {
			break
		}
		col = col*26 + int(ch-'a') + 1
		p.pos++
		n++
	}
	if n == 0 {
		return 0, 0, false
	}
	absR := p.pos < len(p.src) && p.src[p.pos] == '$'
	if absR {
		p.pos++
	}
	row, n = 0, 0
	for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' && n < maxRefDigits {
		row = row*10 + int(p.src[p.pos]-'0')
		p.pos++
		n++
	}
	if n == 0 || row == 0 {
		return 0, 0, false
	}
	row, col = row-1, col-1
	if !absR || !absC {
		p.moved()
	}
	if !absR {
		row += p.dr
	}
	if !absC {
		col += p.dc
	}
	if p.named {
		row, col = row%maxRows, col%maxColumns
	}
	return row, col, true
}

// isCell reports whether the whole of word names a cell.
func isCell(word string) bool {
	q := fparser{src: word}
	_, _, ok := q.cellRef()
	return ok && q.pos == len(word)
}

// moved notes that the value read depends on the place of the cell that reads
// it ([formulaEval.bound]).
func (p *fparser) moved() {
	if p.e != nil {
		p.e.bound++
	}
}

// odfRef reads an OpenFormula reference ("[.A1]", "[.A1:.B2]",
// "[$Sheet2.A1]", "['My sheet'.A1]"; ODF 1.3 Part 4, 5.8).
func (p *fparser) odfRef() (fval, bool) {
	end := strings.IndexByte(p.src[p.pos:], ']')
	if end < 0 {
		return fval{}, false
	}
	body := p.src[p.pos+1 : p.pos+end]
	p.pos += end + 1
	if p.named {
		// An address without a "$" before both its row and its column, or
		// one this does not tell, is relative.
		for part := range strings.SplitSeq(body, ":") {
			if at := part[strings.LastIndexByte(part, '.')+1:]; strings.Count(at, "$") != 2 {
				p.moved()
			}
		}
	}
	s0, r0, c0, r1, c1, ok := odfAddress(body, p.sheet, p.dr, p.dc, p.e.sheetIndex)
	if !ok {
		return fval{}, false
	}
	if s0 < 0 {
		return fval{v: Value{Kind: Error, Text: errRef}}, true
	}
	return p.reference(s0, r0, c0, r1, c1), true
}

// odfAddress reads the address between an OpenFormula reference's
// brackets (ODF 1.3 Part 4, 5.8) written in a cell of sheet s, its
// relative parts moved dr rows and dc columns: the sheet, -1 for a sheet
// sheetIndex does not know, and the corners. It is false for an address
// it does not read or one of another document.
func odfAddress(body string, s, dr, dc int, sheetIndex func(string) int) (s0, r0, c0, r1, c1 int, ok bool) {
	first, second, two := strings.Cut(body, ":")
	part := func(a string, sheet int) (_, row, col int, ok bool) {
		dot := strings.LastIndexByte(a, '.')
		if dot < 0 {
			return 0, 0, 0, false
		}
		if strings.Contains(a[:dot], "'#") {
			// Another document's sheet (ODF 1.3 Part 4, 5.8: an IRI in
			// quotes, '#', then the sheet), which the formula keeps
			// its stored result for.
			return 0, 0, 0, false
		}
		if name := strings.TrimPrefix(a[:dot], "$"); name != "" {
			name = strings.Trim(name, "'")
			if sheet = sheetIndex(name); sheet < 0 {
				return -1, 0, 0, true
			}
		}
		q := &fparser{src: a[dot+1:], dr: dr, dc: dc}
		row, col, ok = q.cellRef()
		return sheet, row, col, ok && q.pos == len(q.src)
	}
	s0, r0, c0, ok = part(first, s)
	if !ok || s0 < 0 {
		return s0, 0, 0, 0, 0, ok
	}
	r1, c1 = r0, c0
	if two {
		// A second address that names no sheet is on the first one's (ODF
		// 1.3 Part 4, 5.8).
		s1, rr, cc, ok := part(second, s0)
		if !ok || s1 != s0 {
			return 0, 0, 0, 0, 0, false
		}
		r1, c1 = rr, cc
	}
	return s0, r0, c0, r1, c1, true
}

// reference returns the value of a reference as [formulaEval.reference]
// does, its place alone when placing is set.
func (p *fparser) reference(s, r0, c0, r1, c1 int) fval {
	if p.placing && r0 >= 0 && c0 >= 0 && r1 >= 0 && c1 >= 0 {
		return fval{rng: &frange{sheet: s}}
	}
	return p.e.reference(s, r0, c0, r1, c1, p.depth)
}

// reference returns the value of a reference: the cell's for one cell,
// else the range.
func (e *formulaEval) reference(s, r0, c0, r1, c1, depth int) fval {
	if r0 < 0 || c0 < 0 || r1 < 0 || c1 < 0 {
		return fval{v: Value{Kind: Error, Text: errRef}}
	}
	if r0 == r1 && c0 == c1 {
		v := e.cellValue(s, r0, c0, depth)
		v.row, v.col, v.sheet = r0+1, c0+1, s
		return v
	}
	return fval{rng: &frange{sheet: s, rg: Range{FirstRow: min(r0, r1), FirstColumn: min(c0, c1), LastRow: max(r0, r1), LastColumn: max(c0, c1)}}}
}

// call reads the arguments of the function fn, separated by commas or
// OpenFormula's semicolons, and computes it ([fparser.applied]); false for
// arguments that do not read and for a function that is not computed.
func (p *fparser) call(fn string) (fval, bool) {
	if fn == "CELL" {
		start := p.pos
		if v, ok := p.cellInfo(); ok {
			return v, true
		}
		p.pos = start
	}
	meets, arrays, lifts := p.meets, p.arrays, p.lifts
	defer func() { p.meets, p.arrays, p.lifts = meets, arrays, lifts }()
	var args []fval
	// omitted marks a call with an argument that is not given, between two
	// separators, and lifted one with an argument to read element by element.
	omitted, lifted := false, false
	// texts counts the bytes of the texts computed for the arguments, held
	// until the call returns.
	texts := int64(0)
	if !p.eat(")") {
		for {
			var v fval
			if p.space(); p.pos < len(p.src) && strings.IndexByte(",;)", p.src[p.pos]) >= 0 {
				omitted = true
			} else {
				i := len(args)
				one := p.e.takesOne(fn, i)
				p.lifts = lifts || p.e.takesComputed(fn, i)
				p.meets = meets && !p.lifts && !takesArray(fn, i)
				p.arrays = arrays || p.lifts || !one && fn != "IF" && fn != "ROW" && fn != "COLUMN"
				var ok bool
				if v, ok = p.comparison(); !ok {
					return v, false
				}
				if one && !p.several(v) {
					p.one(&v)
				}
				lifted = lifted || one && p.several(v)
				if n := int64(len(v.v.Text)); n > 0 && v.row == 0 {
					if texts += n; !p.e.hold(n) {
						return v, false
					}
				}
			}
			args = append(args, v)
			if p.eat(")") {
				break
			}
			if !p.eat(",") && !p.eat(";") {
				return fval{}, false
			}
		}
	}
	p.meets, p.arrays, p.lifts = meets, arrays, lifts
	v, ok := p.applied(fn, args, omitted, lifted)
	for _, arg := range args {
		p.e.drop(arg, v)
	}
	p.e.give(texts)
	return v, ok
}

// applied computes the function fn of args, one of which is read element by
// element when lifted is set.
func (p *fparser) applied(fn string, args []fval, omitted, lifted bool) (fval, bool) {
	if lifted && p.liftsArguments(fn) {
		return p.lift(args, func(i int) bool { return fn == "IF" || p.e.takesOne(fn, i) }, func(args []fval) (fval, bool) { return p.apply(fn, args, omitted) })
	}
	if len(args) == 1 && args[0].rng != nil && !omitted {
		return sharedValue(p.e, &p.e.ranged, rangedKey{fn, *args[0].rng}, keptSteps, func() (fval, bool) { return p.apply(fn, args, false) })
	}
	return p.apply(fn, args, omitted)
}

// liftsArguments reports whether the function fn of an array where it takes one
// value gives the array of its results. IF does in the arguments of SUMPRODUCT
// for Calc alone: Excel reads one cell of its range there.
func (p *fparser) liftsArguments(fn string) bool {
	switch fn {
	case "CHOOSE", "INDEX", "OFFSET":
		return false
	case "IF":
		return p.whole || !p.e.doc.ExcelRules
	}
	return true
}

// takesArray reports whether the argument i of the function fn is an array: a
// range in it stands for all its cells, whatever is computed of them.
func takesArray(fn string, i int) bool {
	switch fn {
	case "INDEX":
		return i == 0
	case "LOOKUP", "XLOOKUP":
		return i == 1 || i == 2
	case "HLOOKUP", "MATCH", "VLOOKUP", "XMATCH":
		return i == 1
	}
	return false
}

// takesComputed reports whether the argument i of the function fn is an array
// whatever cell the formula is in: what is computed of a range in it is computed
// of each of its cells.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes the last row in which a
//     condition holds for LOOKUP(2,1/(A1:A5>2),D1:D5), and 4 for
//     AGGREGATE(14,6,A1:A5/(D1:D5>2),1), in cells that hold no array formula.
//   - libreoffice/ods: sc/tdf129681.ods holds the results of AGGREGATE over a
//     quotient of comparisons.
func (e *formulaEval) takesComputed(fn string, i int) bool {
	switch fn {
	case "SUMPRODUCT", "MMULT", "FREQUENCY", "TRANSPOSE":
		return true
	case "FORECAST", "FORECAST.LINEAR":
		return i > 0
	case "LOOKUP":
		return i == 1 || i == 2
	case "INDEX":
		return i == 0 && e.doc.ExcelRules
	case "HLOOKUP", "MATCH", "VLOOKUP":
		return i == 1 && !e.doc.ExcelRules
	case "AGGREGATE":
		return i == 2
	}
	return pairFunctions[fn]
}

// takesOne reports whether the argument i of the function fn is one value.
func (e *formulaEval) takesOne(fn string, i int) bool {
	switch fn {
	case "IF", "CHOOSE":
		return i == 0
	case "INDEX", "OFFSET":
		return i > 0
	case "ISREF", "N", "T", "TYPE", "XOR", "ROW", "COLUMN":
		// These read a range.
		return false
	case "LARGE", "SMALL", "PERCENTILE", "PERCENTILE.INC", "PERCENTILE.EXC", "QUARTILE", "QUARTILE.INC", "QUARTILE.EXC":
		return i == 1
	case "RANK", "RANK.EQ", "RANK.AVG", "FORECAST", "FORECAST.LINEAR":
		return i == 0
	case "PERCENTRANK", "PERCENTRANK.INC", "PERCENTRANK.EXC":
		return i == 1
	case "AGGREGATE":
		return i == 0 || i == 1
	}
	return lookupFunctions[fn] && i == 0 || e.elementwise(fn, i)
}

// apply computes the function fn of args, omitted marking a call with an
// argument that is not given.
func (p *fparser) apply(fn string, args []fval, omitted bool) (fval, bool) {
	// refused says that litho does not read the arguments of fn.
	refused := func() (fval, bool) {
		if p.e.why == "" {
			p.e.why = "it calls " + fn + " with arguments litho does not read"
		}
		p.e.unsupported[fn] = true
		return fval{}, false
	}
	if referenceFunctions[fn] {
		return p.referenceFunction(fn, args)
	}
	if lookupFunctions[fn] {
		v, ok := p.lookupFunction(fn, args)
		if !ok && p.e.deep == nil {
			return refused()
		}
		return v, ok
	}
	if f := p.e.function(fn); f.compute != nil {
		v, ok := p.callFunction(f, args)
		if !ok {
			return refused()
		}
		return v, true
	}
	if v, known, ok := p.rangeFunction(fn, args); known {
		if !ok && p.e.deep == nil {
			return refused()
		}
		return v, ok
	}
	if omitted && fn != "IF" {
		return fval{}, false
	}
	if name := aggregateNames[fn]; name != "" {
		return p.aggregateOf(name, args, numbersOf{errors: name == "COUNT"})
	}
	if name := textAggregates[fn]; name != "" {
		return p.aggregateOf(name, args, numbersOf{texts: true})
	}
	if _, ok := conditionalFunctions[fn]; ok {
		v, ok := p.conditionalFunction(fn, args)
		if !ok && p.e.deep == nil {
			return refused()
		}
		return v, ok
	}
	if fn == "AND" || fn == "OR" || fn == "XOR" {
		return p.logical(fn, args)
	}
	if v, ok := p.scalarFunction(fn, args); ok {
		return v, true
	}
	p.e.unsupported[fn] = true
	if p.given {
		p.e.direct[fn] = true
	}
	p.e.why = "it calls " + warn.Shown(fn)
	return fval{}, false
}

// function returns what [functionOf] does, kept for the next call.
func (e *formulaEval) function(fn string) function {
	f, ok := e.functions[fn]
	if ok {
		return f
	}
	f = functionOf(fn)
	if len(e.functions) < maxKeptFunctions {
		if e.functions == nil {
			e.functions = map[string]function{}
		}
		e.functions[fn] = f
	}
	return f
}

// maxKeptFunctions caps the names [formulaEval.function] keeps, more than the
// functions there are: a name past them is looked up at each call.
const maxKeptFunctions = 1 << 10

// logical computes AND, OR or XOR of args (ECMA-376 Part 1, 18.17.7, AND and
// OR; ODF 1.3 Part 4, 6.15, AND, OR and XOR): a number or a logical value of a
// reference counts, its text and empty cells do not; another value counts
// as a number, text that holds none failing with #VALUE!. The first error
// met is the result, and so is #VALUE! when nothing counts.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf153767.xlsx fills, by the rule AND(A2:H2)
//     over A2:H19, the cells of columns G and H in the rows whose G holds
//     1 and H TRUE: the range moves with each cell, its text is passed
//     over, and F's 0 makes the cells left of G false.
func (p *fparser) logical(fn string, args []fval) (fval, bool) {
	if len(args) == 0 {
		return fval{}, false
	}
	and := fn == "AND"
	out, counted := and, false
	take := func(n float64, times int) {
		counted = true
		switch {
		case and:
			out = out && n != 0
		case fn == "XOR":
			out = out != (n != 0 && times%2 == 1)
		default:
			out = out || n != 0
		}
	}
	for _, a := range args {
		if a.multiple() {
			var errV *Value
			p.eachOf(a, func(v fval, times int) bool {
				switch v.v.Kind {
				case Number, Bool:
					take(v.v.Number, times)
				case Error:
					e := v.v
					errV = &e
					return false
				case Text, Empty:
				}
				return true
			})
			if errV != nil {
				return fval{v: *errV}, true
			}
			continue
		}
		if p.e.doc.ExcelRules && a.row > 0 && a.v.Kind == Text {
			// A reference to one cell counts as one to many.
			continue
		}
		switch a.v.Kind {
		case Error:
			return fval{v: a.v}, true
		case Empty:
			continue
		case Number, Text, Bool:
		}
		n, errV := p.e.condition(a.v)
		if errV != nil {
			return fval{v: *errV}, true
		}
		take(n, 1)
	}
	if !counted {
		return fval{v: Value{Kind: Error, Text: errValue}}, true
	}
	if out {
		return fval{v: Value{Kind: Bool, Number: 1}}, true
	}
	return fval{v: Value{Kind: Bool}}, true
}

// eachOf calls fn with each cell of the range v that holds something, or with
// each element of the array v, and the number of times it comes
// ([array.each]).
func (p *fparser) eachOf(v fval, fn func(v fval, times int) bool) {
	if v.arr != nil {
		v.arr.each(p.e, fn)
		return
	}
	p.e.eachCell(v.rng, p.depth, func(v fval) bool { return fn(v, 1) })
}

// eachCell calls fn with the value of each cell of rg holding something and
// its place, row by row, until fn returns false. It
// starts at the range's first row: a walk from the sheet's first row for
// each range is quadratic in a column of formulas over short ranges. Once
// ctx is done it reads nothing and records ctx's error in e.err.
func (e *formulaEval) eachCell(rg *frange, depth int, fn func(fval) bool) {
	if e.grid(rg.sheet) == nil {
		fn(fval{v: Value{Kind: Error, Text: errRef}})
		return
	}
	g := e.grid(rg.sheet)
	by := len(e.path) - 1
	for i := sort.SearchInts(g.rowOrder, rg.rg.FirstRow); i < len(g.rowOrder) && g.rowOrder[i] <= rg.rg.LastRow; i++ {
		r := g.rowOrder[i]
		cells := g.rows[r].Cells
		ci := sort.Search(len(cells), func(i int) bool { return cells[i].Column >= rg.rg.FirstColumn })
		if !e.live() {
			return
		}
		for ; ci < len(cells) && cells[ci].Column <= rg.rg.LastColumn; ci++ {
			c := &cells[ci]
			if !e.live() {
				return
			}
			e.reads++
			v := e.cellValue(rg.sheet, r, c.Column, depth)
			if e.deep != nil {
				if by >= 0 {
					e.path[by].rg, e.path[by].row, e.path[by].col = rg, i, ci
				}
				return
			}
			v.row, v.col, v.sheet = r+1, c.Column+1, rg.sheet
			if !fn(v) {
				return
			}
		}
	}
}

// formulaStepsPerCheck is how many rows and cells the ranges of the
// formulas visit, and formulas evalAt is given, between two checks of the
// context.
const formulaStepsPerCheck = 4096

// live counts one step of a range's walk, or one formula given, and
// reports whether the evaluation goes on: false once a check of ctx found
// it done.
func (e *formulaEval) live() bool {
	if e.err != nil {
		return false
	}
	if e.steps++; e.steps%formulaStepsPerCheck == 0 {
		e.err = e.ctx.Err()
	}
	return e.err == nil
}

// workPerStep is how many bytes of text a function reads or writes in the
// time of one step.
const workPerStep = 32

// worked counts the steps of a function that read or wrote n bytes of text.
func (e *formulaEval) worked(n int) { e.passed(n / workPerStep) }

// passed counts n steps at once.
func (e *formulaEval) passed(n int) {
	before := e.steps
	if e.steps += n; e.err == nil && before/formulaStepsPerCheck != e.steps/formulaStepsPerCheck {
		e.err = e.ctx.Err()
	}
}

// stored reports whether the file holds a result for the cell the formula is
// read for, which the conversion keeps where the application would read the
// formula by the clock or the language of its user.
func (p *fparser) stored() bool {
	p.moved()
	if p.e.whole || p.e.grid(p.sheet) == nil {
		return false
	}
	c := p.e.grid(p.sheet).cell(p.row, p.col)
	return c == nil || !c.NoResult
}

// zero reports whether v is the cell of a formula that reads an empty cell,
// which counts among the numbers as 0.
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.3.1 computes 1 for COUNT and 0 for PRODUCT(…;4)
//     of a cell =[.Z50], Z50 empty, and FALSE for its ISBLANK.
func (e *formulaEval) zero(v fval) bool {
	if v.v.Kind != Empty || v.row == 0 {
		return false
	}
	fc := e.cells[[3]int{v.sheet, v.row - 1, v.col - 1}]
	return fc != nil && fc.ok
}

// scalar returns the value of v, #VALUE! for a range or an array.
func scalar(v fval) Value {
	if v.multiple() {
		return Value{Kind: Error, Text: errValue}
	}
	return v.v
}

// number converts a value for arithmetic: a number or a boolean as is, the
// empty value as 0, a text holding a number as that number, any other text
// as #VALUE!.
func number(v Value) (float64, *Value) {
	switch v.Kind {
	case Number, Bool:
		return v.Number, nil
	case Empty:
		return 0, nil
	case Text:
		if n, ok := typedNumber(v.Text); ok {
			return n, nil
		}
		return 0, &Value{Kind: Error, Text: errValue}
	case Error:
	}
	// The copy keeps v off the heap for the numbers.
	failed := v
	return 0, &failed
}

// condition converts a value to the truth of a condition, false for 0. By
// Excel's rules a text counts only when it reads TRUE or FALSE, in any case,
// and a number written as a text is #VALUE!; Calc takes it as the number.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel,
//     caches A for IF("tRue", "A", "B") and #VALUE! for AND("1",1).
func (e *formulaEval) condition(v Value) (float64, *Value) {
	if e.doc.ExcelRules && v.Kind == Text {
		switch {
		case strings.EqualFold(v.Text, "TRUE"):
			return 1, nil
		case strings.EqualFold(v.Text, "FALSE"):
			return 0, nil
		}
		return 0, &Value{Kind: Error, Text: errValue}
	}
	return number(v)
}

// arith is [formulaEval.arith] for operands that may be arrays.
func (p *fparser) arith(op byte, a, b fval) (fval, bool) {
	return p.binary(a, b, func(a, b fval) fval { return p.e.arith(op, a, b) })
}

// arith applies the arithmetic operator op to a and b. The result keeps
// a percent literal's mark and, for a sum or a difference, the first
// operand's number format, and is 0, by Calc's rules, where the operands
// cancel ([approxSum]).
func (e *formulaEval) arith(op byte, a, b fval) fval {
	e.worked(len(a.v.Text) + len(b.v.Text))
	x, errA := number(scalar(a))
	if errA != nil {
		return fval{v: *errA}
	}
	y, errB := number(scalar(b))
	if errB != nil {
		return fval{v: *errB}
	}
	out := fval{percent: a.percent || b.percent}
	if op == '+' || op == '-' {
		out.format = a.format
		if out.format == "" {
			out.format = b.format
		}
	}
	var r float64
	switch op {
	case '+', '-':
		if op == '-' {
			y = -y
		}
		if r = x + y; !e.doc.ExcelRules {
			r = approxSum(x, y)
		}
	case '*':
		r = x * y
	case '/':
		if y == 0 {
			return fval{v: Value{Kind: Error, Text: errDiv0}}
		}
		r = x / y
	case '^':
		r = e.power(x, y)
		if x == 0 && y < 0 && e.doc.ExcelRules {
			return errorValue(errDiv0)
		}
	}
	if !numeric.Finite(r) {
		return fval{v: Value{Kind: Error, Text: "#NUM!"}}
	}
	out.v = Value{Kind: Number, Number: r}
	return out
}

// power returns x to the power y, NaN for none: Calc has an odd root of a
// negative number, and gives 1 for 0 to the power 0, where Excel has none.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes -2 for POWER(-8,1/3) and 1 for
//     0^0.
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel,
//     holds #NUM! for 0 to the power 0.
func (e *formulaEval) power(x, y float64) float64 {
	if e.doc.ExcelRules {
		if x == 0 && y == 0 {
			return math.NaN()
		}
		return detmath.Pow(x, y)
	}
	if root := math.Round(1 / y); x < 0 && math.Abs(root) < 1<<53 && math.Mod(root, 2) != 0 && 1/root == y {
		return -detmath.Pow(-x, y)
	}
	return detmath.Pow(x, y)
}

// compareValues compares a and b by op as Calc does: numbers by value,
// in the order the function numbers gives them ([cmpFloat] in Calc), texts
// case-insensitively, a number before a text before a boolean, the empty
// value as 0 or "".
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/VendorRatingCriteriaWorkbook_TP10192758.xltx
//     shades none of its subtotals under the rule D40 <> 1, D40 caching
//     the sum 0.99999999999999989.
func compareValues(op string, a, b Value, numbers func(x, y float64) int) fval {
	if a.Kind == Error {
		return fval{v: a}
	}
	if b.Kind == Error {
		return fval{v: b}
	}
	rank := func(v Value) int {
		switch v.Kind {
		case Text:
			return 1
		case Bool:
			return 2
		case Number, Empty, Error:
		}
		return 0
	}
	if a.Kind == Empty && b.Kind == Text {
		a = Value{Kind: Text}
	}
	if b.Kind == Empty && a.Kind == Text {
		b = Value{Kind: Text}
	}
	order := rank(a) - rank(b)
	if order == 0 {
		if rank(a) == 1 {
			order = compareTexts(a.Text, b.Text)
		} else {
			order = numbers(a.Number, b.Number)
		}
	}
	var r bool
	switch op {
	case "=":
		r = order == 0
	case "<>":
		r = order != 0
	case "<":
		r = order < 0
	case ">":
		r = order > 0
	case "<=":
		r = order <= 0
	case ">=":
		r = order >= 0
	}
	n := 0.0
	if r {
		n = 1
	}
	return fval{v: Value{Kind: Bool, Number: n}}
}

// compare compares a and b by op, by Calc's rules ([compareValues]) or by
// Excel's: there an empty cell equals FALSE, and two numbers are equal when
// their 15 significant digits are.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel,
//     caches TRUE for FALSE=D7, D7 empty, and FALSE for
//     1.11111111111111=1.1111111111111.
func (e *formulaEval) compare(op string, a, b Value) fval {
	e.worked(min(len(a.Text), len(b.Text)))
	if !e.doc.ExcelRules {
		return compareValues(op, a, b, cmpFloat)
	}
	if a.Kind == Empty && b.Kind == Bool {
		a = Value{Kind: Bool}
	}
	if b.Kind == Empty && a.Kind == Bool {
		b = Value{Kind: Bool}
	}
	return compareValues(op, a, b, compareDigits)
}

// compareDigits compares two numbers by their 15 significant digits.
func compareDigits(x, y float64) int {
	if x == y || math.Abs(x-y) > 2e-14*max(math.Abs(x), math.Abs(y)) {
		// Rounding, by 5e-15 of a number at most, changes no order.
		return cmp.Compare(x, y)
	}
	return cmp.Compare(excelDigits(x), excelDigits(y))
}

// excelDigits returns x to the 15 significant digits Excel holds a number in.
func excelDigits(x float64) float64 {
	if d, err := strconv.ParseFloat(strconv.FormatFloat(x, 'g', 15, 64), 64); err == nil {
		return d
	}
	return x
}

// excelRound rounds x to a multiple of 1/f, a half away from zero, as Excel's
// ROUND does: x counts in the 15 significant digits Excel holds a number in
// (ECMA-376 Part 1, 18.17.7, ROUND), so that 2.675, whose nearest double is
// lower, rounds to 2.68. x is its own result where the product passes what a
// number holds, and 0 where the multiple does.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/56315.xlsx, saved by Excel, caches 0.1 for
//     ROUND(A1,1), A1 caching 4.9999999999999975E-2.
func excelRound(x, f float64) float64 {
	if f == 0 {
		return 0
	}
	n := float64(x * f)
	if !numeric.Finite(n) {
		return x
	}
	return math.Round(excelDigits(n)) / f
}

// calcRound rounds x to places decimals, a half away from zero, as Calc's ROUND
// does (rtl::math::round): the scaled number loses its binary error before it
// is cut, so that 1.005, whose nearest double is lower, rounds to 1.01. A
// number of 2^52 or more has no decimals to round.
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.4.1 computes 1.01 for =ROUND(1.005;2),
//     -1.01 for =ROUND(-1.005;2) and 0 for =ROUND(2.5;-400).
//   - probe, ods: LibreOffice 26.8.3.1 computes 101 for =ROUND(1.005*100;0), a
//     product just under 100.5.
func calcRound(x, places float64) float64 {
	if places >= 0 && x == math.Trunc(x) {
		return x
	}
	p := detmath.Pow(10, math.Abs(places))
	n := float64(math.Abs(x) * p)
	if places < 0 {
		n = math.Abs(x) / p
	}
	if !numeric.Finite(n) {
		return x
	}
	r := n
	if n < 1<<52 {
		r = approxFloor(n + 0.5)
	}
	switch {
	case r == 0:
		return 0
	case places < 0:
		r = float64(r * p)
	default:
		r /= p
	}
	return math.Copysign(r, x)
}

// approxFloor returns the floor of x rounded to 15 significant digits, and of x
// itself where its fraction takes 11 bits or fewer, as every one does past 2^41
// (rtl::math::approxFloor).
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.4.1 computes 1999 for =INT(19.99*100), a
//     product just under it, and 0 for =MOD(0.3;0.1).
//   - probe, ods: LibreOffice 26.8.3.1 computes 2199023255551 for
//     =INT(2199023255551.9995).
func approxFloor(x float64) float64 {
	if n := float64(x * (1 << 11)); n == math.Trunc(n) {
		return math.Floor(x)
	}
	return math.Floor(excelDigits(x))
}

// approxSum returns x + y, and 0 where the two cancel but for their last few
// bits (rtl::math::approxAdd, approxSub).
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.4.1 computes 0 for =0.1+0.2-0.3, and 1 for
//     =123456789012345-123456789012344.
func approxSum(x, y float64) float64 {
	if approxEqual(x, -y) {
		return 0
	}
	return x + y
}

// sum returns the sum of the numbers of l. By Calc's rules it carries what each addition
// loses, and the last number but the zeros may cancel the others ([approxSum]):
// a column that balances sums to 0 (KahanSum).
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.3.1 computes 0 for =SUM(0.1;0.2;-0.3;0).
func (e *formulaEval) sum(l *numberList) float64 {
	total, lost, last := 0.0, 0.0, 0.0
	for i, n := range l.nums {
		if l.times != nil {
			n = float64(n * l.times[i])
		}
		if e.doc.ExcelRules {
			total += n
			continue
		}
		if n == 0 {
			continue
		}
		t := total + last
		if math.Abs(total) >= math.Abs(last) {
			lost += (total - t) + last
		} else {
			lost += (last - t) + total
		}
		total, last = t, n
	}
	if numeric.Finite(lost) {
		total += lost
	}
	return approxSum(total, last)
}

// textOfValue returns the text a value concatenates as: a number in
// Calc's standard format, a boolean as TRUE or FALSE.
func textOfValue(v Value) string {
	switch v.Kind {
	case Number:
		// Adding 0 drops the sign of a negative zero.
		return strconv.FormatFloat(v.Number+0, 'g', 15, 64)
	case Bool:
		if v.Number != 0 {
			return "TRUE"
		}
		return "FALSE"
	case Text, Error, Empty:
	}
	return v.Text
}

// percentFormat is the format Calc gives a formula's result that a percent
// literal took part in.
//
// # Corpus evidence
//
//   - probe, xlsx: in LibreOffice 26.8.2.2, a workbook cell =-A1+10%
//     without a result, A1 holding 2, prints -190.00%.
const percentFormat = "0.00%"

// applyFormulas returns doc with the cells whose formula Calc computes as it
// loads the file holding the results computed here: the cells the evaluator
// does not compute keep their stored value, with a warning naming the functions
// it left out, unless they show their formula. A result in a General cell takes
// the format a percent literal or its first reference gives it. doc is not
// changed. ctx's error, checked every [formulaStepsPerCheck] formula cells and
// range steps, stops it.
//
// # Corpus evidence
//
//   - probe, xlsx: in LibreOffice 26.8.2.2, a workbook's uncached =A1+2,
//     =SUM(A1:A3), =AVERAGE(A1:A3), =MAX(A1:A3)-MIN(A1:A3), =COUNT(A1:A3),
//     =A1/0, =A1>1, ="x"&A1 print 4, 9, 3, 2, 3, #DIV/0!, TRUE and x2
//     over 2, 3, 4, and a cached =A1+2 saved as 5 prints 5.
//   - probe, ods: in LibreOffice 26.8.2.2, a cell =[.A1]+2 saved as 5
//     prints 4, whatever program wrote the file.
func (b *builder) applyFormulas(doc *Document) (*Document, error) {
	if doc.KeptFormulas == 0 && !doc.HasFormulas() {
		return doc, nil
	}
	e := newFormulaEval(b.ctx, doc)
	defer e.release()
	e.whole, e.fileName = doc.Recalculated, b.opts.SourceFileName
	e.now, e.locale = b.opts.PrintDate, b.opts.Locale
	out := *doc
	out.Sheets = append([]*Sheet(nil), doc.Sheets...)
	// What reads the cells next finds their results.
	out.computed = true
	if e.whole {
		out.Recalculated, out.FormulaOffsets, out.KeptFormulas, out.KeptMissing = false, nil, 0, 0
	}
	left, missing := doc.KeptFormulas, doc.KeptMissing
	for s, sh := range doc.Sheets {
		if sh == nil {
			continue
		}
		var rows []Row
		for ri, row := range sh.Rows {
			changed := false
			for ci := range row.Cells {
				c := &row.Cells[ci]
				if c.Formula == "" {
					continue
				}
				if !e.live() {
					return nil, e.err
				}
				res, ok := e.compute([3]int{s, row.Index, c.Column})
				if e.err != nil {
					return nil, e.err
				}
				if !ok {
					if !sh.showsFormulaAt(row.Index, c.Column) {
						if left++; c.NoResult {
							missing++
						}
					}
					if !e.whole {
						continue
					}
				}
				if !changed {
					if rows == nil {
						rows = append([]Row(nil), sh.Rows...)
					}
					rows[ri].Cells = append([]Cell(nil), row.Cells...)
					changed = true
				}
				nc := &rows[ri].Cells[ci]
				nc.NoResult = nc.NoResult && !ok
				if e.whole {
					// The format of a cell stays as Excel keeps it.
					if nc.Formula = ""; ok {
						nc.Value, nc.Runs, nc.EmptyText = res.v, nil, false
						if res.v.Kind == Text && res.v.Text == "" {
							nc.Value, nc.EmptyText = Value{}, true
						}
					}
					continue
				}
				nc.Value, nc.Runs = res.v, nil
				st := e.grid(s).baseStyle(row.Index, c.Column, c)
				if code := strings.TrimSpace(st.Format); res.v.Kind == Number && (code == "" || strings.EqualFold(code, "General")) {
					format := res.format
					if res.percent {
						format = percentFormat
					}
					if format != "" && !strings.EqualFold(format, "General") {
						ns := *st
						ns.Format = format
						nc.Style = &ns
					}
				}
			}
		}
		if rows != nil {
			ns := *sh
			ns.Rows = rows
			out.Sheets[s] = &ns
		}
	}
	if left > 0 {
		b.warn(warn.ContentUnsupported, warn.Approximated, e.leftMessage(left, missing))
	}
	return &out, nil
}

// leftMessage says that left formulas are not computed, missing of them
// without a result in the file, and why.
func (e *formulaEval) leftMessage(left, missing int) string {
	var msg string
	switch missing {
	case 0:
		msg = fmt.Sprintf("%d formulas are not computed and print their stored results", left)
	case left:
		msg = fmt.Sprintf("%d formulas are not computed and print nothing, as the file stores no result for them", left)
	default:
		msg = fmt.Sprintf("%d formulas are not computed: %d print their stored results, and %d print nothing, as the file stores no result for them", left, left-missing, missing)
	}
	why := make([]string, 0, len(e.unsupported))
	for n := range e.unsupported {
		why = append(why, n)
	}
	sort.Strings(why)
	if e.circular > 0 {
		why = append(why, "circular references")
	}
	if e.exhausted() {
		why = append(why, fmt.Sprintf("more than %d cells read", maxFormulaCells))
	}
	if len(why) > 0 {
		msg += " (" + strings.Join(why, ", ") + ")"
	}
	return msg
}

// volatile returns what Calc's NOW() and TODAY() give as it loads a file,
// which it computes again whatever result the file holds: the moment the
// document prints, a serial number of days since 1899-12-30 with the
// time of day as its fraction, NOW() in the locale's date and time
// format and TODAY() in its date format when the cell sets none; false
// with arguments or without a print date.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf126116.fods prints the year of its =TODAY(),
//     saved in 2021, as the year its reference was printed;
//     sc/cachedValue.ods prints its =NOW() and a reference to it as
//     MM/DD/YY HH:MM AM/PM at the moment of printing.
func (e *formulaEval) volatile(fn string, args int) (fval, bool) {
	if args != 0 || e.now.IsZero() {
		return fval{}, false
	}
	loc := e.formatLocale()
	y, m, d := e.now.Date()
	days := float64(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(nullDate) / (24 * time.Hour))
	if fn == "TODAY" {
		return fval{v: Value{Kind: Number, Number: days}, format: numfmt.Code(loc, numfmt.CodeDateDDMMYY)}, true
	}
	h, mi, sec := e.now.Clock()
	return fval{v: Value{Kind: Number, Number: days + float64(h*3600+mi*60+sec)/86400}, format: numfmt.Code(loc, numfmt.CodeDateTime)}, true
}

// formatLocale returns the locale whose formats the results take, en-US for
// none.
func (e *formulaEval) formatLocale() models.Locale {
	if numfmt.IsDefault(e.locale) {
		return models.LocaleEnUS
	}
	return e.locale
}

// scalarFunction computes the functions of scalar arguments the
// evaluator knows besides the aggregates: ROW and COLUMN of the cell or of
// a reference, ABS, INT, MOD, ROUND, ISEVEN, ISODD, IF, NOT, TRUE, FALSE,
// SWITCH, HYPERLINK, NOW, TODAY, DAY, MONTH, YEAR, WEEKDAY, HOUR, MINUTE and
// SECOND, as Calc defines them; false for another function or a wrong count
// of arguments.
//
// ROW and COLUMN of a reference read its first cell's position, a
// one-cell reference's included (ECMA-376 Part 1, 18.17.7, ROW and
// COLUMN).
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf130583.ods, SWITCH matches the number 1
//     with the text "1".
//   - poi/xlsx: NewStyleConditionalFormattings.xlsx fills the cells of the
//     odd rows of T2:T17 in purple by the rule MOD(ROW($T2),2)=1.
func (p *fparser) scalarFunction(fn string, args []fval) (fval, bool) {
	for i, a := range args {
		if a.multiple() && fn != "ROW" && fn != "COLUMN" && (fn != "IF" || i == 0) {
			// A range as a scalar argument reads as an array; IF gives
			// back the one it picks.
			return fval{}, false
		}
	}
	num := func(i int) (float64, *Value) {
		if i >= len(args) {
			return 0, nil
		}
		return number(scalar(args[i]))
	}
	val := func(x float64) (fval, bool) {
		if !numeric.Finite(x) {
			return fval{v: Value{Kind: Error, Text: "#NUM!"}}, true
		}
		return fval{v: Value{Kind: Number, Number: x}}, true
	}
	boolean := func(b bool) (fval, bool) {
		if b {
			return fval{v: Value{Kind: Bool, Number: 1}}, true
		}
		return fval{v: Value{Kind: Bool}}, true
	}
	switch fn {
	case "NOW", "TODAY":
		if p.e.doc.ExcelRules && p.e.grid(p.sheet) != nil && p.stored() {
			// The workbook shows the moment it was saved.
			return fval{}, false
		}
		return p.e.volatile(fn, len(args))
	case "ROW", "COLUMN":
		if len(args) > 1 {
			return fval{}, false
		}
		r, c := p.row, p.col
		if len(args) == 0 {
			p.moved()
		}
		if len(args) == 1 {
			switch a := args[0]; {
			case a.rng != nil:
				rows, columns := a.rng.size()
				if p.lifts {
					return p.numbered(*a.rng, fn == "ROW")
				}
				if p.arrays && (fn == "ROW" && rows > 1 || fn == "COLUMN" && columns > 1) {
					// It gives one number for each.
					return fval{}, false
				}
				r, c = a.rng.rg.FirstRow, a.rng.rg.FirstColumn
			case a.row > 0 && a.col > 0:
				r, c = a.row-1, a.col-1
			default:
				// No reference: no position to read.
				return fval{}, false
			}
		}
		if r < 0 || c < 0 {
			return fval{}, false
		}
		if fn == "ROW" {
			return val(float64(r + 1))
		}
		return val(float64(c + 1))
	case "ABS", "INT", "ISEVEN", "ISODD":
		if len(args) != 1 {
			return fval{}, false
		}
		x, err := num(0)
		if err != nil {
			return fval{v: *err}, true
		}
		switch fn {
		case "ABS":
			return val(math.Abs(x))
		case "INT":
			if !p.e.doc.ExcelRules {
				return val(approxFloor(x))
			}
			return val(math.Floor(x))
		case "ISEVEN":
			return boolean(math.Mod(math.Trunc(x), 2) == 0)
		}
		return boolean(math.Mod(math.Trunc(x), 2) != 0)
	case "MOD", "ROUND":
		if len(args) != 2 {
			return fval{}, false
		}
		x, err := num(0)
		if err != nil {
			return fval{v: *err}, true
		}
		y, err := num(1)
		if err != nil {
			return fval{v: *err}, true
		}
		if fn == "MOD" {
			if y == 0 {
				return fval{v: Value{Kind: Error, Text: errDiv0}}, true
			}
			if !p.e.doc.ExcelRules {
				return val(approxSum(x, -float64(y*approxFloor(x/y))))
			}
			return val(x - float64(y*math.Floor(x/y)))
		}
		if !p.e.doc.ExcelRules {
			return val(calcRound(x, math.Trunc(y)))
		}
		return val(excelRound(x, detmath.Pow(10, math.Trunc(y))))
	case "HOUR", "MINUTE", "SECOND":
		// The time of day, rounded to the second first, as Calc's
		// time functions read a serial (ScInterpreter::ScGetHour).
		if len(args) != 1 {
			return fval{}, false
		}
		x, err := num(0)
		if err != nil {
			return fval{v: *err}, true
		}
		secs := math.Round((x - math.Floor(x)) * 86400)
		switch fn {
		case "HOUR":
			return val(math.Mod(math.Floor(secs/3600), 24))
		case "MINUTE":
			return val(math.Mod(math.Floor(secs/60), 60))
		}
		return val(math.Mod(secs, 60))
	case "DAY", "MONTH", "YEAR", "WEEKDAY":
		return p.dateFunction(fn, args)
	case "SWITCH":
		// SWITCH(expression; value1; result1; ...; default): the result
		// of the first value equal to the expression, else the default,
		// else #N/A.
		if len(args) < 3 {
			return fval{}, false
		}
		e := scalar(args[0])
		for i := 1; i+1 < len(args); i += 2 {
			x := scalar(args[i])
			// A number and a text compare as texts, as Calc's SWITCH
			// matches 1 with "1"; Excel's does not.
			if !p.e.doc.ExcelRules && (e.Kind == Text) != (x.Kind == Text) && e.Kind != Error && x.Kind != Error {
				if strings.EqualFold(textOfValue(e), textOfValue(x)) {
					return args[i+1], true
				}
				continue
			}
			if c := p.e.compare("=", e, x); c.v.Kind == Bool && c.v.Number != 0 {
				return args[i+1], true
			}
		}
		if len(args)%2 == 0 {
			return args[len(args)-1], true
		}
		return fval{v: Value{Kind: Error, Text: "#N/A"}}, true
	case "NOT":
		if len(args) != 1 {
			return fval{}, false
		}
		x, err := p.e.condition(scalar(args[0]))
		if err != nil {
			return fval{v: *err}, true
		}
		return boolean(x == 0)
	case "TRUE", "FALSE":
		if len(args) > 0 {
			return fval{}, false
		}
		return boolean(fn == "TRUE")
	case "HYPERLINK":
		// ECMA-376 Part 1, 18.17.7, HYPERLINK: the friendly
		// name, or the place itself without one.
		if len(args) < 1 || len(args) > 2 {
			return fval{}, false
		}
		at := scalar(args[0])
		if at.Kind == Error {
			return fval{v: at}, true
		}
		link := strings.TrimSpace(textOfValue(at))
		if len(args) == 2 {
			v := args[1]
			v.link = link
			return v, true
		}
		return fval{v: Value{Kind: Text, Text: textOfValue(at)}, link: link}, true
	case "IF":
		if len(args) < 1 || len(args) > 3 {
			return fval{}, false
		}
		x, err := p.e.condition(scalar(args[0]))
		if err != nil {
			return fval{v: *err}, true
		}
		switch {
		case x != 0 && len(args) >= 2:
			return given(args[1]), true
		case x != 0:
			return boolean(true)
		case len(args) == 3:
			return given(args[2]), true
		}
		return boolean(false)
	}
	return fval{}, false
}

// given returns the argument v as a result, 0 when it is not given.
func given(v fval) fval {
	if !v.multiple() && v.row == 0 && v.v.Kind == Empty {
		return numberValue(0)
	}
	return v
}

// dateFunction computes DAY, MONTH, YEAR and WEEKDAY of a serial number
// (ECMA-376 Part 1, 18.17.7, DAY, MONTH, WEEKDAY and YEAR; OpenFormula's
// functions of the same names): its date, the time of day left out,
// counted from Calc's null date or under Excel's rules from January 0,
// 1900. WEEKDAY's second argument numbers the days from Sunday (1, the
// default, and 17), from Monday (2 and 11, 3 from 0) or from Tuesday to
// Saturday (12 to 16). Under Excel's rules a negative serial number, or
// one past [maxSerialDay], is #NUM!, as is a type of weekday that names
// none. A date given as text is not computed.
func (p *fparser) dateFunction(fn string, args []fval) (fval, bool) {
	if len(args) < 1 || len(args) > 2 || (len(args) == 2 && fn != "WEEKDAY") {
		return fval{}, false
	}
	if scalar(args[0]).Kind == Text {
		// A date written as text reads in the locale's date formats,
		// which the evaluator does not parse: the cell keeps its result.
		return fval{}, false
	}
	x, err := number(scalar(args[0]))
	if err != nil {
		return fval{v: *err}, true
	}
	excel := p.e.doc.ExcelRules
	bad := fval{v: Value{Kind: Error, Text: "#NUM!"}}
	if excel && (x < 0 || x >= maxSerialDay+1) {
		return bad, true
	}
	y, m, d, wd, ok := numfmt.CalendarDay(x, excel)
	if !ok {
		return bad, true
	}
	var n int
	switch fn {
	case "DAY":
		n = d
	case "MONTH":
		n = int(m)
	case "YEAR":
		n = y
	default:
		kind := 1.0
		if len(args) == 2 {
			k, err := number(scalar(args[1]))
			if err != nil {
				return fval{v: *err}, true
			}
			kind = math.Trunc(k)
		}
		first, from := time.Sunday, 1
		switch kind {
		case 1, 17:
		case 2, 11:
			first = time.Monday
		case 3:
			first, from = time.Monday, 0
		case 12, 13, 14, 15, 16:
			first = time.Weekday(kind - 10) // fits int: 2 to 6
		default:
			return bad, true
		}
		n = (int(wd)-int(first)+7)%7 + from
	}
	return fval{v: Value{Kind: Number, Number: float64(n)}}, true
}
