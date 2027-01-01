package xlsb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// parsedFormula returns the fields of a formula.
func parsedFormula(tokens, extra []byte) []byte {
	return bytes.Join([][]byte{le(uint32(len(tokens))), tokens, le(uint32(len(extra))), extra}, nil) //nolint:gosec // test data
}

// str is a token of a string.
func str(s string) []byte {
	return append([]byte{0x17, byte(len(s)), 0}, le(utf16.Encode([]rune(s)))...)
}

// The relative rows and columns of a cell.
const (
	relRow = 1 << 15
	relCol = 1 << 14
	rel    = relRow | relCol
)

func ref(row uint32, col uint16) []byte { return le(uint8(0x44), row, col) }

func area(row1, row2 uint32, col1, col2 uint16) []byte {
	return le(uint8(0x25), row1, row2, col1, col2)
}

func num(v uint16) []byte { return le(uint8(0x1E), v) }

func toks(parts ...any) []byte {
	var out []byte
	for _, p := range parts {
		switch p := p.(type) {
		case int:
			out = append(out, byte(p)) //nolint:gosec // a token
		case []byte:
			out = append(out, p...)
		}
	}
	return out
}

func call(n uint16, arguments uint8) []byte { return le(uint8(0x42), arguments, n) }

// formulaPackage returns a package whose workbook has two sheets that other
// formulas name, names, tables and links, its parts those of an .xlsb.
func formulaPackage(t testing.TB) (*ooxml.Package, *Workbook) {
	t.Helper()
	pkg := ooxml.NewPackage(nil)
	part := func(name string, records ...[]byte) {
		pkg.AddPart(name, func() io.Reader { return bytes.NewReader(bytes.Join(records, nil)) })
	}
	relate := func(source, id, typ, target string) {
		pkg.Relate(source, ooxml.Relationship{ID: id, Type: "http://schemas.openxmlformats.org/officeDocument/2006/relationships/" + typ, Target: target})
	}
	sheets := []string{"Data", "My Sheet", "Bob's", "A1", "R1C1", "true", "Q3.x", "_é", "2024", "XFE1"}
	book := [][]byte{record(brtBeginBook), record(brtBeginBundleShs)}
	for i, name := range sheets {
		id := "rId" + string(rune('A'+i))
		book = append(book, record(brtBundleSh, uint32(0), uint32(i+1), id, name)) //nolint:gosec // test data
		relate("xl/workbook.bin", id, "worksheet", "xl/worksheets/"+name+".bin")
	}
	xti := func(link uint32, first, last int32) []byte { return le(link, first, last) }
	var xtis []byte
	for i := range sheets {
		xtis = append(xtis, xti(1, int32(i), int32(i))...) //nolint:gosec // test data
	}
	xtis = append(xtis, bytes.Join([][]byte{
		xti(1, 0, 1), xti(1, -1, -1), xti(1, 0, 99), xti(9, 0, 0), // 10 to 13
		xti(0, 0, 0), xti(0, 1, 1), xti(0, -2, -2), xti(3, 0, 1), xti(2, -2, -2), xti(4, 0, 0), xti(1, 1, 0), xti(0, -1, -1), xti(5, -2, -2), xti(6, -2, -2), // 14 to 23
	}, nil)...)
	name := func(flags, scope uint32, name string, tokens []byte) []byte {
		return record(brtName, flags, uint8(0), scope, name, parsedFormula(tokens, nil), uint32(nullString))
	}
	const whole = math.MaxUint32
	book = append(book, record(brtEndBundleShs), record(353),
		record(brtSupBookSrc, "rIdX"), record(brtSupSelf), record(brtSupAddin), record(brtSupBookSrc, "rIdY"), record(brtSupBookSrc, "rIdZ"), record(brtSupSame), record(brtSupBookSrc, "rIdW"),
		record(brtExternSheet, uint32(len(xtis)/12), xtis), record(354), //nolint:gosec // test data
		name(0, whole, "Rate", toks(0x1F, le(0.5))),
		name(0, 1, "rate", num(2)),
		name(0, 1, "Local", num(3)),
		name(0, 0, "Mine", num(4)),
		name(1|2|8|1<<17, whole, "_xlfn.CONCAT", []byte{0x1C, 0x1D}),
		name(0, whole, "", num(9)),
		name(0, 77, "Lost", num(5)),
		name(1<<5, 0, "Print_Area", toks(0x3B, le(uint16(1), uint32(0), uint32(9), uint16(0), uint16(3)), 0x3A, le(uint16(1), uint32(1<<20-1), uint16(1<<14-1|rel)), 0x10)),
		name(0, whole, "Later", toks(0x23, le(uint32(10)))),
		name(0, whole, "Last", num(6)),
		name(0, whole, "Unknown", nil),
		name(0, whole, "Broken", []byte{0x7F}),
		record(brtEndBook))
	part("xl/workbook.bin", book...)
	relate("xl/workbook.bin", "rIdX", "externalLink", "xl/link1.bin")
	relate("xl/workbook.bin", "rIdY", "externalLink", "xl/link2.bin")
	relate("xl/workbook.bin", "rIdW", "externalLink", "xl/link3.bin")
	part("xl/link3.bin", record(brtBeginSupBook, uint16(1), "Excel", "topic"), record(brtSupNameStart, "item"), record(587), record(brtEndSupBook))
	part("xl/link1.bin", record(brtBeginSupBook, uint16(0), "rId1", uint32(nullString)), record(brtSupTabs, uint32(2), "Far", "Far away"),
		record(brtSupNameStart, "There"), record(587), record(brtSupNameStart, "Fn"), record(587), record(brtEndSupBook))
	part("xl/link2.bin", record(brtBeginSupBook, uint16(0), "rId1", uint32(nullString)), record(brtSupTabs, uint32(2), "S1", "S 2"), record(brtEndSupBook))
	// What a formula names of another part is never a sheet, whose own
	// formulas would be read amid it.
	relate("xl/worksheets/My Sheet.bin", "rId0", "table", "xl/worksheets/inner.bin")
	part("xl/worksheets/inner.bin", record(brtBeginSheet), record(brtBeginSheetData), rowOf(0),
		record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(num(1), nil)), record(brtEndSheetData), record(brtEndSheet))
	relate("xl/worksheets/My Sheet.bin", "rId1", "table", "xl/table.bin")
	column := func(id uint32, caption string) []byte {
		return record(brtBeginListCol, id, make([]byte, 20), uint32(nullString), caption, uint32(nullString))
	}
	part("xl/table.bin", record(brtBeginList, uint32(0), uint32(9), uint32(1), uint32(4), uint32(0), uint32(7), uint32(1), uint32(1), uint32(0), make([]byte, 28), "T", "Sales", uint32(nullString)),
		record(brtBeginListCols, uint32(4)), column(1, "Year"), column(2, "Net [%] #1's"), column(3, "Sum"), column(4, "Total "), record(brtEndListCols), record(brtEndList))

	w := NewWorkbook(pkg)
	pkg.ReadBinary(w.Reader())
	return pkg, w
}

// TestFormula writes the tokens of formulas as an .xlsx holds them, in a cell
// of the first sheet of [formulaPackage].
func TestFormula(t *testing.T) {
	t.Parallel()
	space := func(kind, n uint8) []byte { return []byte{0x19, 0x40, kind, n} }
	name := func(n uint32) []byte { return le(uint8(0x43), n) }
	nameX := func(x uint16, n uint32) []byte { return le(uint8(0x39), x, n) }
	ref3d := func(x uint16) []byte { return le(uint8(0x5A), x, uint32(1), uint16(2|rel)) }
	list := func(id uint32, flags, first, last uint16) []byte {
		return le(uint8(0x18), uint8(0x19), uint16(0), flags, id, first, last)
	}
	array := append([]byte{0x60}, make([]byte, 14)...)
	b2 := ref(1, 1|rel)
	for name, tc := range map[string]struct {
		tokens, extra []byte
		want          string
	}{
		"values":                {toks(num(7), str(`a"b`), 0x08, 0x1F, le(-1.5e300), 0x08, 0x1D, 1, 0x08, 0x1D, 0, 0x08, 0x1C, 0x2A, 0x08), nil, `7&"a""b"&-1.5E+300&TRUE&FALSE&#N/A`},
		"operators":             {toks(num(1), num(2), 0x03, num(3), 0x04, num(4), num(5), 0x05, num(6), 0x06, 0x0B), nil, `1+2-3=4*5/6`},
		"comparisons":           {toks(num(1), num(2), 0x09, num(3), 0x0A, num(4), 0x0C, num(5), 0x0D, num(6), 0x0E), nil, `1<2<=3>=4>5<>6`},
		"signs":                 {toks(num(1), 0x13, 0x12, 0x14, num(2), 0x07), nil, `+-1%^2`},
		"kept parentheses":      {toks(num(1), num(2), 0x03, 0x15, 0x15, num(3), 0x05), nil, `((1+2))*3`},
		"lost parentheses":      {toks(num(1), num(2), 0x03, num(3), 0x05), nil, `(1+2)*3`},
		"lost on the right":     {toks(num(1), num(2), num(3), 0x04, 0x04), nil, `1-(2-3)`},
		"references":            {toks(ref(0, 0), ref(9, 26|relRow), 0x03, ref(1<<20-1, 1<<14-1|relCol), 0x03, b2, 0x03), nil, `$A$1+$AA10+XFD$1048576+B2`},
		"areas":                 {toks(area(0, 1, 0|rel, 1), area(0, 1<<20-1, 2|rel, 3), 0x0F, area(4, 5, 0|rel, 1<<14-1), 0x11), nil, `(A1:$B$2 C:$D):5:$6`},
		"every cell":            {toks(area(0, 1<<20-1, 0, 1<<14-1)), nil, `$1:$1048576`},
		"union in a call":       {toks(0x29, le(uint16(15)), b2, b2, 0x10, call(4, 1)), nil, `SUM((B2,B2))`},
		"kept union":            {toks(b2, b2, 0x10, 0x15, call(4, 1)), nil, `SUM((B2,B2))`},
		"memory":                {toks(0x26, make([]byte, 6), b2, b2, 0x10, 0x27, make([]byte, 6), 0x28, make([]byte, 6), array, 0x08), slicesConcat(le(uint32(1)), make([]byte, 16), le(uint32(1), uint32(1), uint8(2), uint8(1))), `(B2,B2)&{TRUE}`},
		"deleted":               {toks(0x2A, make([]byte, 6), 0x2B, make([]byte, 12), 0x03), nil, `#REF!+#REF!`},
		"sum by attribute":      {toks(b2, 0x19, 0x10, 0, 0), nil, `SUM(B2)`},
		"fixed arguments":       {toks(0x41, le(uint16(0x13)), str("a"), 0x41, le(uint16(0x20)), 0x03), nil, `PI()+LEN("a")`},
		"missing arguments":     {toks(num(1), 0x16, 0x16, call(1, 3)), nil, `IF(1,,)`},
		"jumps":                 {toks(num(1), 0x19, 2, 9, 0, num(2), 0x19, 8, 3, 0, call(1, 2), 0x19, 1, 0, 0, num(3), 0x19, 4, 1, 0, 0, 0, 0, 0, num(4), 0x19, 0x80, 0, 0, call(100, 2), 0x05), nil, `IF(1,2)*CHOOSE(3,4)`},
		"white space":           {toks(space(0, 2), num(1), space(1, 1), num(2), space(0, 1), 0x03, space(2, 1), space(4, 2), 0x15, space(0, 1), space(5, 1), call(4, 1)), nil, " SUM( (  1 +\n2  )\n)"},
		"array":                 {toks(array), slicesConcat(le(uint32(2), uint32(2), uint8(0), 1.5, uint8(1), uint16(1)), le([]uint16{'"'}), le(uint8(2), uint8(0), uint8(4), uint8(7), make([]byte, 3))), `{1.5,"""";FALSE,#DIV/0!}`},
		"sheets":                {toks(ref3d(0), ref3d(1), 0x08, ref3d(2), 0x08, ref3d(3), 0x08, ref3d(4), 0x08), nil, `Data!C2&'My Sheet'!C2&'Bob''s'!C2&'A1'!C2&'R1C1'!C2`},
		"more sheets":           {toks(ref3d(5), ref3d(6), 0x08, ref3d(7), 0x08, ref3d(8), 0x08, ref3d(9), 0x08), nil, `'true'!C2&Q3.x!C2&_é!C2&'2024'!C2&XFE1!C2`},
		"sheets in a row":       {toks(ref3d(10)), nil, `'Data:My Sheet'!C2`},
		"deleted sheet":         {toks(ref3d(11)), nil, `#REF!`},
		"deleted cells":         {toks(0x3C, le(uint16(0)), make([]byte, 6), 0x3D, le(uint16(14)), make([]byte, 12), 0x03), nil, `Data!#REF!+[1]Far!#REF!`},
		"the active sheet":      {toks(ref3d(22), 0x3B, le(uint16(22), make([]byte, 12)), 0x11), nil, `!C2:!$A$1:$A$1`},
		"plain numbers":         {toks(0x1F, le(1e6), 0x1F, le(0.00001001), 0x08, 0x1F, le(1e21), 0x08, 0x1F, le(-1e-11), 0x08), nil, `1000000&0.00001001&1E+21&-1E-11`},
		"linked sheets":         {toks(ref3d(14), ref3d(15), 0x08, ref3d(17), 0x08), nil, `[1]Far!C2&'[1]Far away'!C2&'[2]S1:S 2'!C2`},
		"linked names":          {toks(nameX(16, 1), nameX(14, 1), 0x08, nameX(16, 2), num(1), call(0xFF, 2), 0x08, nameX(21, 1), 0x08), nil, `[1]!There&[1]Far!There&[1]!Fn(1)&#REF!`},
		"names":                 {toks(name(1), name(2), 0x08, name(3), 0x08, name(4), 0x08), nil, `Rate&'My Sheet'!rate&'My Sheet'!Local&Mine`},
		"a newer function":      {toks(name(5), str("a"), call(0xFF, 2)), nil, `_xlfn.CONCAT("a")`},
		"a function of a value": {toks(name(5), num(1), 0x15, call(0xFF, 2), num(2), call(0xFF, 2)), nil, `_xlfn.CONCAT((1))(2)`},
		"tables":                {toks(list(7, 0, 0, 0), list(7, 1, 2, 0), 0x08, list(7, 2, 0, 2), 0x08, list(7, 1<<2, 0, 0), 0x08, list(7, 1|0x10<<2, 1, 0), 0x08), nil, `Sales[]&Sales[Sum]&Sales[[Year]:[Sum]]&Sales[#All]&Sales[[#This Row],[Net '[%'] '#1''s]]`},
		"rows of a table":       {toks(list(7, 6<<2, 0, 0), list(7, 2|0xC<<2|1<<7|1<<8, 0, 1), 0x08, list(7, 1|4<<2, 0, 0), 0x08, list(7, 1, 3, 0), 0x08, list(7, 1<<12, 0, 0), 0x08), nil, `Sales[[#Headers],[#Data]]&Sales[ [#Data], [#Totals], [Year]:[Net '[%'] '#1''s] ]&Sales[[#Data],[Year]]&Sales[[Total ]]&#REF!`},

		"no tokens":                     {nil, nil, ``},
		"two values":                    {toks(num(1), num(2)), nil, ``},
		"an operator alone":             {toks(num(1), 0x03), nil, ``},
		"too few arguments":             {toks(num(1), call(1, 2)), nil, ``},
		"no function":                   {toks(call(0x7FFF, 0)), nil, ``},
		"no fixed function":             {toks(num(1), 0x41, le(uint16(4))), nil, ``},
		"a command":                     {toks(call(0x8000, 0)), nil, ``},
		"a function of no name":         {toks(call(0xFF, 0)), nil, ``},
		"no token":                      {toks(0x7F), nil, ``},
		"no token at all":               {toks(0x00), nil, ``},
		"a high bit":                    {toks(0x9E, 1, 0), nil, ``},
		"no attribute":                  {toks(num(1), 0x19, 0x7F, 0, 0), nil, ``},
		"an error of no name":           {toks(0x1C, 0x99), nil, ``},
		"an infinite number":            {toks(0x1F, le(math.Inf(1))), nil, ``},
		"a cut token":                   {toks(0x44, 1, 2), nil, ``},
		"a cut string":                  {toks(0x17, 9, 0, 'a'), nil, ``},
		"an array without values":       {toks(array), nil, ``},
		"an array of no row":            {toks(array), le(uint32(0), uint32(1)), ``},
		"an array of another kind":      {toks(array), le(uint32(1), uint32(1), uint8(9), 1.0), ``},
		"an array without end":          {toks(array), le(uint32(math.MaxUint32), uint32(math.MaxUint32), uint8(2), uint8(1)), ``},
		"no row":                        {toks(ref(1<<20, 0)), nil, ``},
		"no sheet":                      {toks(ref3d(12)), nil, ``},
		"no link":                       {toks(ref3d(13)), nil, ``},
		"no range of sheets":            {toks(ref3d(999)), nil, ``},
		"sheets out of order":           {toks(ref3d(20)), nil, ``},
		"an add-in":                     {toks(nameX(18, 1), num(1), call(0xFF, 2)), nil, ``},
		"a link without a part":         {toks(ref3d(19)), nil, ``},
		"no name":                       {toks(name(0)), nil, ``},
		"a name past the last":          {toks(name(99)), nil, ``},
		"a name of no text":             {toks(name(6)), nil, ``},
		"a name of no sheet":            {toks(name(7)), nil, ``},
		"no linked name":                {toks(nameX(16, 9)), nil, ``},
		"an item of another program":    {toks(nameX(23, 1)), nil, ``},
		"no table":                      {toks(list(8, 0, 0, 0)), nil, ``},
		"a table of another workbook":   {toks(list(7, 1<<13, 0, 0)), nil, ``},
		"no column":                     {toks(list(7, 1, 4, 0)), nil, ``},
		"columns out of order":          {toks(list(7, 2, 1, 0)), nil, ``},
		"columns of no kind":            {toks(list(7, 3, 0, 0)), nil, ``},
		"rows of no kind":               {toks(list(7, 3<<2, 0, 0)), nil, ``},
		"a value of a pivot table":      {toks(0x18, 0x1D, le(uint32(0))), nil, ``},
		"more tokens than Excel writes": {append(bytes.Repeat([]byte{0x19, 1, 0, 0}, maxTokens/4), num(1)...), nil, ``},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pkg, w := formulaPackage(t)
			if _, err := pkg.ParseXML(context.Background(), "xl/workbook.bin", nil); err != nil {
				t.Fatal(err)
			}
			cell := record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(tc.tokens, tc.extra))
			if len(tc.tokens) > 0x7F {
				cell = append(header(brtFmlaNum, 18+len(parsedFormula(tc.tokens, tc.extra))), le(uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(tc.tokens, tc.extra))...)
			}
			part := bytes.Join([][]byte{record(brtBeginSheet), record(brtBeginSheetData), rowOf(0), cell, record(brtEndSheetData), record(brtEndSheet)}, nil)
			root, err := w.read(context.Background(), "/xl/worksheets/Data.bin", office.NewTokenReader(bytes.NewReader(part), nil), ooxml.NewTreeCharge(nil, new(int)), false)
			if err != nil {
				t.Fatal(err)
			}
			want := `<worksheet><sheetData><row r="1" ht="15"><c><f>` + tc.want + `</f><v>1</v></c></row></sheetData></worksheet>`
			if tc.want == "" {
				want = strings.Replace(want, "<f></f>", "<f/>", 1)
			}
			if got := show(root); got != want {
				t.Errorf("read as\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func slicesConcat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// TestFormula_HiddenName checks that a name of the workbook that one of the
// sheet hides is told apart from it there, and there alone.
func TestFormula_HiddenName(t *testing.T) {
	t.Parallel()
	pkg, w := formulaPackage(t)
	if _, err := pkg.ParseXML(context.Background(), "xl/workbook.bin", nil); err != nil {
		t.Fatal(err)
	}
	for part, want := range map[string]string{"xl/worksheets/My Sheet.bin": "<f>[0]!Rate+rate</f>", "xl/worksheets/Data.bin": "<f>Rate+&#39;My Sheet&#39;!rate</f>"} {
		tokens := toks(0x23, le(uint32(1)), 0x23, le(uint32(2)), 0x03)
		records := slicesConcat(record(brtBeginSheet), record(brtBeginSheetData), rowOf(0), record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(tokens, nil)), record(brtEndSheet))
		root, err := w.read(context.Background(), part, office.NewTokenReader(bytes.NewReader(records), nil), ooxml.NewTreeCharge(nil, new(int)), false)
		if err != nil {
			t.Fatal(err)
		}
		if got := show(root); !strings.Contains(got, strings.ReplaceAll(want, "&#39;", "'")) {
			t.Errorf("%s reads as %s, want %s", part, got, want)
		}
	}
}

// TestWorkbook_Names reads the defined names and the links of
// [formulaPackage].
func TestWorkbook_Names(t *testing.T) {
	t.Parallel()
	pkg, _ := formulaPackage(t)
	root, err := pkg.ParseXML(context.Background(), "xl/workbook.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `<externalReferences><externalReference id="rIdX"/><externalReference id="rIdY"/><externalReference id="rIdZ"/><externalReference id="rIdW"/></externalReferences>` +
		`<definedNames><definedName name="Rate">0.5</definedName><definedName name="rate" localSheetId="1">2</definedName><definedName name="Local" localSheetId="1">3</definedName>` +
		`<definedName name="Mine" localSheetId="0">4</definedName><definedName name="Lost" localSheetId="77">5</definedName>` +
		`<definedName name="_xlnm.Print_Area" localSheetId="0">'My Sheet'!$A$1:$D$10,'My Sheet'!XFD1048576</definedName>` +
		`<definedName name="Later">Last</definedName><definedName name="Last">6</definedName><definedName name="Broken"/></definedNames></workbook>`
	if got := show(root); !strings.HasSuffix(got, "</sheets>"+want) {
		t.Errorf("read as\n%s\nwant\n%s", got, want)
	}
}

// lastBytes cancels the context of a part as it gives the last of its bytes.
type lastBytes struct {
	in     *bytes.Reader
	cancel context.CancelFunc
}

func (r lastBytes) Read(b []byte) (int, error) {
	n, err := r.in.Read(b)
	if r.in.Len() == 0 {
		r.cancel()
	}
	return n, err //nolint:wrapcheck // a test reader
}

// TestWorkbook_NamesCanceled checks that the formulas of the names, which come
// after the last byte of the part, end with the context.
func TestWorkbook_NamesCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	part := slicesConcat(record(brtBeginBook), record(brtName, uint32(0), uint8(0), uint32(math.MaxUint32), "Rate", parsedFormula(num(7), nil)), record(brtEndBook))
	w := testWorkbook()
	_, err := w.read(ctx, "", office.NewTokenReader(lastBytes{bytes.NewReader(part), cancel}, nil), ooxml.NewTreeCharge(nil, new(int)), false)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("the names of a canceled reading: %v", err)
	}
}

// TestFormula_PartsNamedAgain checks that the work of a formula does not grow
// with how many sheets and links name the part it reads.
func TestFormula_PartsNamedAgain(t *testing.T) {
	const names = 3000
	relation := func(id, typ, target string) ooxml.Relationship {
		return ooxml.Relationship{ID: id, Type: "http://schemas.openxmlformats.org/officeDocument/2006/relationships/" + typ, Target: target}
	}
	took := func(times int) time.Duration {
		least := time.Duration(math.MaxInt64)
		for range 3 {
			pkg := ooxml.NewPackage(nil)
			pkg.Relate("xl/workbook.bin", relation("rId1", "worksheet", "xl/sheet1.bin"))
			pkg.Relate("xl/workbook.bin", relation("rId2", "externalLink", "xl/link.bin"))
			for range names {
				pkg.Relate("xl/sheet1.bin", relation("rId", "table", "xl/table.bin"))
			}
			link := record(brtBeginSupBook, uint16(0), "rId1", uint32(nullString))
			link = append(link, bytes.Repeat(slicesConcat(record(brtSupNameStart, "n"), record(587)), names)...)
			link = append(link, record(brtEndSupBook)...)
			pkg.AddPart("xl/link.bin", func() io.Reader { return bytes.NewReader(link) })
			w := NewWorkbook(pkg)
			pkg.ReadBinary(w.Reader())
			book := slicesConcat(record(brtBeginBook), record(brtBeginBundleShs), bytes.Repeat(record(brtBundleSh, uint32(0), uint32(1), "rId1", "S"), times), record(brtEndBundleShs))
			sheet := slicesConcat(record(brtBeginSheet), record(brtBeginSheetData), rowOf(0),
				record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(le(uint8(0x18), uint8(0x19), uint32(0), uint32(1), uint32(0)), nil)))
			var xtis []byte
			for i := range uint32(times) { //nolint:gosec // test data
				book = append(book, record(brtSupBookSrc, "rId2")...)
				xtis = append(xtis, le(i, int32(anySheet), int32(anySheet))...)
				sheet = append(sheet, record(brtFmlaNum, i+1, uint32(0), 1.0, uint16(0), parsedFormula(le(uint8(0x39), uint16(i), uint32(1)), nil))...) //nolint:gosec // test data
			}
			fields := le(uint32(times), xtis) //nolint:gosec // test data
			book = slicesConcat(book, header(brtExternSheet, len(fields)), fields, record(brtEndBook))
			if _, err := w.read(context.Background(), "xl/workbook.bin", office.NewTokenReader(bytes.NewReader(book), nil), ooxml.NewTreeCharge(nil, new(int)), false); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			root, err := readPart(context.Background(), w, sheet, record(brtEndSheet))
			if err != nil {
				t.Fatal(err)
			}
			least = min(least, time.Since(start))
			if got, want := show(root.Children[0].Children[0].Children[times]), fmt.Sprintf("<f>[%d]!n</f>", times); !strings.Contains(got, want) {
				t.Fatalf("the last link reads as %s, want %s", got, want)
			}
		}
		return least
	}
	const times = 20
	if a, b := took(1), took(names); b > times*a {
		t.Errorf("%v for a part named once, %v for one named %d times", a, b, names)
	}
}

// TestFormula_LongPart checks that the work of a formula of many names does not
// grow with the name of the part that holds it.
func TestFormula_LongPart(t *testing.T) {
	name := le(uint8(0x23), uint32(1))
	tokens := slicesConcat(name, bytes.Repeat(slicesConcat(name, toks(0x03)), maxTokens/8))
	fields := le(uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(tokens, nil))
	cell := append(header(brtFmlaNum, len(fields)), fields...)
	part := slicesConcat(record(brtBeginSheet), record(brtBeginSheetData), rowOf(0), bytes.Repeat(cell, 20), record(brtEndSheet))
	took := func(length int) time.Duration {
		pkg := ooxml.NewPackage(nil)
		var sheets []byte
		for i := range uint32(20) {
			id := fmt.Sprintf("rId%d", i+1)
			pkg.Relate("", ooxml.Relationship{ID: id, Type: ooxml.RelOfficeDocument, Target: id})
			sheets = append(sheets, record(brtBundleSh, uint32(0), i+1, id, id)...)
		}
		w := NewWorkbook(pkg)
		name := func(name string, sheet uint32) []byte {
			return record(brtName, uint32(0), uint8(0), sheet, name, parsedFormula(nil, nil))
		}
		if _, err := readPart(context.Background(), w, record(brtBeginBook), record(brtBeginBundleShs), sheets, record(brtEndBundleShs), name("n", math.MaxUint32), name("of a sheet", 0), record(brtEndBook)); err != nil {
			t.Fatal(err)
		}
		least := time.Duration(math.MaxInt64)
		for range 3 {
			start := time.Now()
			if _, err := w.read(context.Background(), strings.Repeat("n", length), office.NewTokenReader(bytes.NewReader(part), nil), ooxml.NewTreeCharge(nil, new(int)), false); err != nil {
				t.Fatal(err)
			}
			least = min(least, time.Since(start))
		}
		return least
	}
	const longest, times = 1<<16 - 1, 5
	if a, b := took(1), took(longest); b > times*a {
		t.Errorf("%v in a part whose name has a character, %v in one of %d", a, b, longest)
	}
}

// TestSheet_Formulas reads the formulas several cells have together.
func TestSheet_Formulas(t *testing.T) {
	t.Parallel()
	held := func(col, holderRow, holderCol uint32) []byte {
		return record(brtFmlaNum, col, uint32(0), 1.0, uint16(0), parsedFormula(toks(0x01, le(holderRow)), le(holderCol)))
	}
	rfx := func(v ...uint32) []byte { return le(v) }
	// The cell above and to the left of the one that reads it.
	relative := parsedFormula(toks(0x2C, le(uint32(1<<20-1), uint16(1<<14-1|rel)), 0x2D, le(uint32(1), uint32(0), uint16(0|rel), uint16(2)), 0x03), nil)
	broken := parsedFormula([]byte{0x7F}, nil)
	sheet := func(name, want string, records ...[]byte) partCase {
		return partCase{name, slicesOf(append([][]byte{height, record(brtBeginSheetData)}, records...), record(brtEndSheetData)), heightXML + `<sheetData>` + want + `</sheetData>`}
	}
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", []partCase{
		sheet("shared", `<row r="1"><c r="B1"><f t="shared" ref="B1:B3" si="0">A1048576+B2:$C$1</f><v>1</v></c><c><f>7</f><v>1</v></c></row><row r="2"><c r="B2"><f t="shared" si="0"/><v>1</v></c><c><f t="shared" ref="C2" si="1">B1+C3:$C$1</f><v>1</v></c></row><row r="3"><c r="B3"><f t="shared" si="0"/><v>1</v></c><c><f t="shared" si="1"/><v>1</v></c></row>`,
			rowOf(0), held(1, 0, 1), record(brtShrFmla, rfx(0, 2, 1, 1), relative), record(brtFmlaNum, uint32(2), uint32(0), 1.0, uint16(0), parsedFormula(num(7), nil)),
			rowOf(1), held(1, 0, 1), held(2, 1, 2), record(brtShrFmla, rfx(1, 1, 2, 2), relative), rowOf(2), held(1, 0, 1), held(2, 1, 2)),
		sheet("shared at the first cell", `<row r="1"><c><f t="shared" ref="A1" si="0">XFD1048576+A2:$C$1</f><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtShrFmla, rfx(0, 0, 0, 0), relative)),
		sheet("shared of no token", `<row r="1"><c><f/><v>1</v></c><c><f/><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtShrFmla, rfx(0, 0, 0, 1), broken), held(1, 0, 0)),
		sheet("array", `<row r="1"><c><f t="array" ref="A1:B1">7</f><v>1</v></c><c><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtArrFmla, rfx(0, 0, 0, 1), uint8(0), parsedFormula(num(7), nil)), held(1, 0, 0)),
		sheet("data table of a column input cell", `<row r="1"><c><f t="dataTable" ref="A1:B1" r1="B2"/><v>1</v></c><c><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtTable, rfx(0, 0, 0, 1), []uint32{1, 1, 2, 2}, uint8(0)), held(1, 0, 0)),
		sheet("data table of a row input cell", `<row r="1"><c><f t="dataTable" ref="A1:B1" dtr="1" r1="B2"/><v>1</v></c><c><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtTable, rfx(0, 0, 0, 1), []uint32{1, 1, 2, 2}, uint8(1)), held(1, 0, 0)),
		sheet("data table of two input cells", `<row r="1"><c><f t="dataTable" ref="A1:B1" dt2D="1" r1="B2" r2="C3"/><v>1</v></c><c><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtTable, rfx(0, 0, 0, 1), []uint32{1, 1, 2, 2}, uint8(2)), held(1, 0, 0)),
		sheet("data table of an input cell that is gone", `<row r="1"><c><f t="dataTable" ref="A1:B1" del1="1"/><v>1</v></c><c><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtTable, rfx(0, 0, 0, 1), []uint32{1, 1, 2, 2}, uint8(4)), held(1, 0, 0)),
		sheet("data table of two that are gone", `<row r="1"><c><f t="dataTable" ref="A1:B1" dt2D="1" del1="1" del2="1"/><v>1</v></c><c><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtTable, rfx(0, 0, 0, 1), []uint32{1, 1, 2, 2}, uint8(14)), held(1, 0, 0)),
		sheet("held by no cell", `<row r="1"><c><f/><v>1</v></c><c><f/><v>1</v></c></row>`, rowOf(0), held(0, 5, 5), held(1, 0, 1)),
		sheet("cut short", `<row r="1"><c><f/><v>1</v></c><c><f/><v>1</v></c><c><f/><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtShrFmla, rfx(0, 0)), held(1, 0, 1), record(brtArrFmla), held(2, 0, 2), record(brtTable)),
		sheet("of no cell", `<row r="1"><c><v>7</v></c></row>`, rowOf(0), record(brtCellRk, uint32(0), uint32(0), uint32(7<<2|2)), record(brtShrFmla, rfx(0, 0, 0, 0), relative), record(brtArrFmla, rfx(0, 0, 0, 0), uint8(0), relative), record(brtTable, rfx(0, 0, 0, 0))),
		sheet("told twice", `<row r="1"><c><f t="shared" ref="A1" si="0">7</f><v>1</v></c></row>`, rowOf(0), held(0, 0, 0), record(brtShrFmla, rfx(0, 0, 0, 0), parsedFormula(num(7), nil)), record(brtArrFmla, rfx(0, 0, 0, 0), uint8(0), relative)),
		sheet("without a formula", `<row r="1"><c><f/><v>1</v></c></row>`, rowOf(0), record(brtFmlaNum, uint32(0), uint32(0), 1.0)),
	})
}

func slicesOf(all [][]byte, more ...[]byte) [][]byte { return append(all, more...) }

// growthWorkbook returns a workbook whose every name has n characters or more:
// those of its sheets, of a defined name, of a table and of its columns, and of
// the sheet and the name of a linked workbook. Those of its sheets have four
// times as many, since comparing two takes little time.
func growthWorkbook(t *testing.T, n int) *Workbook {
	t.Helper()
	pkg := ooxml.NewPackage(nil)
	part := func(name string, records ...[]byte) {
		pkg.AddPart(name, func() io.Reader { return bytes.NewReader(bytes.Join(records, nil)) })
	}
	relate := func(source, id, typ, target string) {
		pkg.Relate(source, ooxml.Relationship{ID: id, Type: "http://schemas.openxmlformats.org/officeDocument/2006/relationships/" + typ, Target: target})
	}
	field := func(typ recordType, fields ...any) []byte {
		b := le(fields...)
		return append(header(typ, len(b)), b...)
	}
	long, longer := strings.Repeat("n", n), strings.Repeat("n", 4*n)
	part("xl/workbook.bin", record(brtBeginBook), record(brtBeginBundleShs),
		field(brtBundleSh, uint32(0), uint32(1), "rId1", longer+"1"), field(brtBundleSh, uint32(0), uint32(2), "rId2", longer+"2"), record(brtEndBundleShs),
		record(brtSupSelf), record(brtSupBookSrc, "rId3"), record(brtExternSheet, uint32(3), [9]int32{0, 0, 0, 0, 0, 1, 1, 0, 0}),
		field(brtName, uint32(0), uint8(0), uint32(math.MaxUint32), long, parsedFormula(nil, nil)), record(brtEndBook))
	relate("xl/workbook.bin", "rId1", "worksheet", "xl/worksheets/sheet1.bin")
	relate("xl/workbook.bin", "rId3", "externalLink", "xl/link.bin")
	part("xl/link.bin", record(brtBeginSupBook, uint16(0), "rId1", uint32(nullString)), field(brtSupTabs, uint32(1), long), field(brtSupNameStart, long), record(brtEndSupBook))
	relate("xl/worksheets/sheet1.bin", "rId1", "table", "xl/table.bin")
	part("xl/worksheets/sheet1.bin")
	column := func(name string) []byte {
		return field(brtBeginListCol, uint32(1), make([]byte, 20), uint32(nullString), name, uint32(nullString))
	}
	part("xl/table.bin", field(brtBeginList, [4]uint32{0, 9, 0, 2}, uint32(0), uint32(1), make([]byte, 40), "T", long, uint32(nullString)),
		record(brtBeginListCols, uint32(3)), column(long), column(strings.Repeat("#", n)), column(strings.Repeat(" ", n)), record(brtEndListCols), record(brtEndList))

	w := NewWorkbook(pkg)
	pkg.ReadBinary(w.Reader())
	if _, err := pkg.ParseXML(context.Background(), "xl/workbook.bin", nil); err != nil {
		t.Fatal(err)
	}
	return w
}

// TestFormula_Growth checks that the text of a formula is bounded whatever
// its tokens say again and again, and counted before the ones after it are
// made, and that the work it takes does not grow with the names it says, past
// what there is room for.
func TestFormula_Growth(t *testing.T) {
	const long, longest = sheet.MaxFormulaLen + 1, 1 << 20
	some, most := growthWorkbook(t, long), growthWorkbook(t, longest)
	name := le(uint8(0x23), uint32(1))
	tokens := append([]byte{}, str("a")...)
	for len(tokens)+len(str("a"))+1 <= maxTokens {
		tokens = append(append(tokens, str("a")...), 0x03)
	}
	sheets := func(x uint16) []byte { return le(uint8(0x5A), x, uint32(1), uint16(2|rel)) }
	columns := func(n, first, last uint16) []byte {
		return le(uint8(0x18), uint8(0x19), uint16(0), n, uint32(1), first, last)
	}
	quotes := append([]byte{0x17}, le(uint16(maxTokens/2-2), bytes.Repeat([]byte{'"', 0}, maxTokens/2-2))...)
	for _, tc := range []struct {
		what   string
		tokens []byte
		// named says that it writes a name, whose length its work may depend
		// on, and endless that it makes its text in a way of its own, which a
		// part without end repeats.
		named, endless bool
	}{
		{what: "strings", tokens: tokens, endless: true},
		{what: "spaces", tokens: append(bytes.Repeat([]byte{0x19, 0x40, 0, 255}, maxTokens/4-1), num(1)...), endless: true},
		{what: "parentheses", tokens: append(num(1), bytes.Repeat([]byte{0x15}, maxTokens-3)...)},
		{what: "signs", tokens: append(num(1), bytes.Repeat([]byte{0x13}, maxTokens-3)...)},
		{what: "a string of quotes", tokens: quotes, endless: true},
		{what: "a name", tokens: name, named: true},
		{what: "a sheet", tokens: sheets(0), named: true},
		{what: "sheets", tokens: sheets(1), named: true},
		{what: "a linked sheet", tokens: sheets(2), named: true},
		{what: "a linked name", tokens: le(uint8(0x39), uint16(2), uint32(1)), named: true},
		{what: "a table", tokens: columns(0, 0, 0), named: true},
		{what: "a column", tokens: columns(1, 0, 0), named: true},
		{what: "an escaped column", tokens: columns(1, 1, 1), named: true, endless: true},
		{what: "a column of white space", tokens: columns(1, 2, 2), named: true},
		{what: "columns", tokens: columns(2, 1, 2), named: true},
	} {
		what, tokens := tc.what, tc.tokens
		if len(tokens) > maxTokens {
			t.Fatalf("%s: %d bytes of tokens", what, len(tokens))
		}
		fields := le(uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(tokens, nil))
		cell := append(header(brtFmlaNum, len(fields)), fields...)
		open, shut := slicesConcat(record(brtBeginSheet), record(brtBeginSheetData), rowOf(0)), record(brtEndSheet)
		took := func(w *Workbook) time.Duration {
			const cells = 10
			part := slicesConcat(open, bytes.Repeat(cell, cells), shut)
			least := time.Duration(math.MaxInt64)
			for range 3 {
				start := time.Now()
				if _, err := readPart(context.Background(), w, part); err != nil {
					t.Fatal(err)
				}
				least = min(least, time.Since(start))
			}
			return least
		}
		root, err := readPart(context.Background(), most, open, cell, shut)
		if err != nil {
			t.Fatal(err)
		}
		text := root.Children[0].Children[0].Children[0].Children[0].Text
		if n := utf8.RuneCountInString(text); n != sheet.MaxFormulaLen+1 {
			t.Errorf("%s: a text of %d characters", what, n)
		}
		const times = 8
		if tc.named {
			if a, b := took(some), took(most); b > times*a {
				t.Errorf("%s: %v with names of %d characters, %v with %d", what, a, long, b, longest)
			}
		}
		if !tc.endless {
			continue
		}
		ctx, mem := budget(t, 2<<20)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = most.read(ctx, "", office.NewTokenReader(repeated(open, cell, shut, 1<<20), mem), ooxml.NewTreeCharge(mem, new(int)), false)
		runtime.ReadMemStats(&after)
		if err == nil || !strings.Contains(err.Error(), "memory") {
			t.Errorf("%s without end in 2 MiB: %v", what, err)
		}
		// The texts, and the string each is made in.
		if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
			t.Errorf("%s refused at 2 MiB took %d bytes", what, got)
		}
	}
}
