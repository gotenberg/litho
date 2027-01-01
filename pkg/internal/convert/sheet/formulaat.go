package sheet

// taken is what an argument of a function takes, for the "@" of a formula
// ([formulaWriter.shown]).
type taken byte

const (
	// valueTaken is one value: what may give several has an "@".
	valueTaken taken = '1'
	// rangeTaken is a range, of which what is computed is one value.
	rangeTaken taken = 'r'
	// arrayTaken is an array: what is computed of a range has all its values.
	arrayTaken taken = 'a'
	// valueGiven is what the function gives back, which then has the "@" in
	// place of its argument where it may give several values.
	valueGiven taken = 'v'
	// placeGiven is a reference whose place or kind the function tells, which
	// has an "@" wherever it takes no array when that may give several values.
	placeGiven taken = 'p'
)

// givesSeveral are the functions that give an array, or a reference the formula
// does not hold.
var givesSeveral = map[string]bool{
	"AGGREGATE": true, "CELL": true, "FILTER": true, "FREQUENCY": true, "GROWTH": true, "IFS": true, "INDIRECT": true, "LINEST": true, "LOGEST": true,
	"MINVERSE": true, "MMULT": true, "MODE.MULT": true, "MUNIT": true, "RANDARRAY": true, "SEQUENCE": true, "SORT": true, "SORTBY": true, "SWITCH": true,
	"TRANSPOSE": true, "TREND": true, "UNIQUE": true,
}

// argumentsTaken are what the arguments of a function take, one [taken] each,
// the last for those after it too, where the computation of formulas does not
// tell ([formulaWriter.argument]).
var argumentsTaken = map[string]string{
	"IF": "1v", "CHOOSE": "1v", "IFERROR": "1v", "IFNA": "1v", "XLOOKUP": "1rv1",
	"ROW": "p", "COLUMN": "p", "ISFORMULA": "p", "FORMULATEXT": "p",

	"AND": "r", "OR": "r", "XOR": "r", "AREAS": "r", "COLUMNS": "r", "CONCAT": "r", "COUNTA": "r", "COUNTBLANK": "r", "ISREF": "r", "KURT": "r", "N": "r",
	"PHONETIC": "r", "ROWS": "r", "SHEET": "r", "SHEETS": "r", "SKEW": "r", "SKEW.P": "r", "T": "r",
	"DAVERAGE": "r", "DCOUNT": "r", "DCOUNTA": "r", "DGET": "r", "DMAX": "r", "DMIN": "r", "DPRODUCT": "r", "DSTDEV": "r", "DSTDEVP": "r", "DSUM": "r", "DVAR": "r", "DVARP": "r",
	"CELL": "1r", "CUBEVALUE": "1r", "IFS": "1r", "MATCH": "1r", "NPV": "1r", "SUBTOTAL": "1r", "SWITCH": "11r", "XMATCH": "1r",
	"CUBEMEMBER": "1r1", "HLOOKUP": "1r1", "RANK": "1r1", "RANK.AVG": "1r1", "RANK.EQ": "1r1", "TEXTJOIN": "r1r", "VLOOKUP": "1r1",
	"LARGE": "r1", "MIRR": "r1", "OFFSET": "r1", "PERCENTILE": "r1", "PERCENTILE.EXC": "r1", "PERCENTILE.INC": "r1", "PERCENTRANK": "r1", "PERCENTRANK.EXC": "r1",
	"PERCENTRANK.INC": "r1", "QUARTILE": "r1", "QUARTILE.EXC": "r1", "QUARTILE.INC": "r1", "SMALL": "r1", "TRIMMEAN": "r1", "Z.TEST": "r1", "ZTEST": "r1",

	"CHISQ.TEST": "a", "CHITEST": "a", "F.TEST": "a", "FILTER": "a", "FTEST": "a", "GROWTH": "a", "LINEST": "a", "LOGEST": "a", "MDETERM": "a", "MINVERSE": "a",
	"MODE.MULT": "a", "SORT": "a", "SORTBY": "a", "TREND": "a", "UNIQUE": "a",
	"IRR": "a1", "PROB": "aa1", "T.TEST": "aa1", "TRANSPOSE": "1", "TTEST": "aa1",

	// No page shows where these newer ones take one value.
	"BYCOL": "a", "BYROW": "a", "CHOOSECOLS": "a", "CHOOSEROWS": "a", "DROP": "a", "EXPAND": "a", "GROUPBY": "a", "HSTACK": "a", "LAMBDA": "a", "LET": "a",
	"MAKEARRAY": "a", "MAP": "a", "PIVOTBY": "a", "REDUCE": "a", "SCAN": "a", "TAKE": "a", "TOCOL": "a", "TOROW": "a", "TRIMRANGE": "a", "VSTACK": "a",
	"WRAPCOLS": "a", "WRAPROWS": "a",
}

// argument returns what the argument the call c has come to takes. The
// functions of the user take ranges, and so do those of the Analysis ToolPak,
// even for a number: Excel holds them as functions of an add-in.
//
// # Corpus evidence
//
//   - probe, xlsx: showf-fn-3 and showf-fn-4a print =HEX2BIN(D1:D3,1),
//     =EOMONTH(D1:D3,1) and =NETWORKDAYS(1,D1:D3) without an "@". Some sixty of
//     their family, as IMSUM, CUMIPMT and YIELD, are in no page and follow it.
func (w *formulaWriter) argument(c *openCall) taken {
	if takes := argumentsTaken[c.fn]; takes != "" {
		return taken(takes[min(c.arg, len(takes)-1)])
	}
	_, conditional := conditionalFunctions[c.fn]
	switch {
	case w.e.takesComputed(c.fn, c.arg):
		return arrayTaken
	case c.ranges || aggregateNames[c.fn] != "" || textAggregates[c.fn] != "" || conditional && !w.e.takesOne(c.fn, c.arg):
		return rangeTaken
	}
	return valueTaken
}

// severalValues reports whether the call c, closed, may give several values.
// INDEX does unless it reads a reference and each position it is given is a
// number other than 0, which stands for all of them, or a call of MATCH, and
// OFFSET unless it moves one cell, or gives a height and a width of 1. XLOOKUP
// gives one value of a range it looks up by another.
func (w *formulaWriter) severalValues(c *openCall) bool {
	switch c.fn {
	case "INDEX":
		return !c.single || c.arg == 0
	case "OFFSET":
		return !c.single || c.arg == 3
	case "XLOOKUP":
		return c.single && c.gives
	}
	return c.gives
}
