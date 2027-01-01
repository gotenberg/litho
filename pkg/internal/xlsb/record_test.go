package xlsb

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRecords_Next reads records of every length of type and size, and a
// source that gives a byte at a time.
func TestRecords_Next(t *testing.T) {
	t.Parallel()
	data := bytes.Join([][]byte{
		{0x01, 0x02, 0xAA, 0xBB}, // a type of one byte
		{0x83, 0x01, 0x00},       // BrtBeginBook: 131 in two bytes, without fields
		append([]byte{0x05, 0x80, 0x01}, make([]byte, 128)...), // a size of two bytes
		{0x06, 0x81, 0x80, 0x80, 0x00, 0xCC},                   // a size of four bytes that needs one
	}, nil)
	for _, src := range []io.Reader{bytes.NewReader(data), iotest.OneByteReader(bytes.NewReader(data))} {
		r := &records{in: office.NewTokenReader(src, nil)}
		for _, want := range []struct {
			typ  recordType
			size int
		}{{1, 2}, {131, 0}, {5, 128}, {6, 1}} {
			typ, f, err := r.next()
			if err != nil || typ != want.typ || len(f.b) != want.size {
				t.Fatalf("record %d of %d bytes, %v, want %d of %d", typ, len(f.b), err, want.typ, want.size)
			}
		}
		if _, _, err := r.next(); err != io.EOF { //nolint:errorlint // must stay unwrapped
			t.Errorf("the end of the part is %v", err)
		}
	}
}

// TestRecords_Damaged checks that a part cut anywhere is malformed, and that
// a size past it holds no more than the bytes it has.
func TestRecords_Damaged(t *testing.T) {
	whole := bytes.Join([][]byte{record(brtBeginBook), record(brtBeginBundleShs), record(brtBundleSh, uint32(0), uint32(1), "rId1", "S"), record(brtEndBundleShs), record(brtEndBook)}, nil)
	for n := range len(whole) {
		if _, err := readPart(context.Background(), testWorkbook(), whole[:n]); !errors.Is(err, office.ErrMalformed) {
			t.Fatalf("the first %d bytes: %v", n, err)
		}
	}
	for _, size := range []int{100, 1<<28 - 1} {
		part := append(record(brtBeginSheet), append(header(brtCellReal, size), 1, 2, 3)...)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := readPart(context.Background(), testWorkbook(), part)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, office.ErrMalformed) || !strings.Contains(err.Error(), "ends within a record") {
			t.Errorf("a record of %d bytes of which 3 are there: %v", size, err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
			t.Errorf("a record of %d bytes of which 3 are there took %d bytes", size, got)
		}
	}
}

// budget returns a context whose conversion may hold n bytes.
func budget(t *testing.T, n int64) (context.Context, *limits.Budget) {
	t.Helper()
	l := limits.Default()
	l.MaxConvertMemoryBytes = n
	ctx, mem, end := limits.WithBudget(context.Background(), l)
	t.Cleanup(end)
	return ctx, mem
}

// repeated is a source of n times a record between the records that begin and
// end a part.
func repeated(begin, rec, end []byte, n int) io.Reader {
	return io.MultiReader(bytes.NewReader(begin), &repeater{b: rec, n: n}, bytes.NewReader(end))
}

type repeater struct {
	b     []byte
	n, at int
}

func (r *repeater) Read(p []byte) (int, error) {
	if r.n == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.at:])
	if r.at += n; r.at == len(r.b) {
		r.at, r.n = 0, r.n-1
	}
	return n, nil
}

// TestRecords_LongRecordCharged checks that a long record counts against the
// memory budget before it is held, and is given back after.
func TestRecords_LongRecordCharged(t *testing.T) {
	const size = 64 << 20
	ctx, mem := budget(t, 32<<20)
	src := io.MultiReader(bytes.NewReader(record(brtBeginSheet)), bytes.NewReader(header(brtCellSt, size)), &repeater{b: make([]byte, 4096), n: size / 4096})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := testWorkbook().read(ctx, "", office.NewTokenReader(src, mem), ooxml.NewTreeCharge(mem, new(int)), false)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("a record of 64 MiB in 32: %v", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 32<<20 {
		t.Errorf("a record refused at 32 MiB took %d bytes", got)
	}
}

// many stands for how many records a part has, in those that say it before.
const many = uint32(0xC0C0C0C0)

// saying returns records that say n for [many].
func saying(n uint32, records []byte) []byte { return bytes.ReplaceAll(records, le(many), le(n)) }

// TestRecords_LongRecordLeft checks that a long record leaves its buffer to none
// after it: the budget no longer counts it.
func TestRecords_LongRecordLeft(t *testing.T) {
	t.Parallel()
	r := &records{in: office.NewTokenReader(bytes.NewReader(slicesConcat(record(brtCellSt, make([]byte, 2*keptRecord)), record(brtCellSt))), nil)}
	for range 2 {
		if _, _, err := r.next(); err != nil {
			t.Fatal(err)
		}
	}
	if got := cap(r.buf); got > keptRecord {
		t.Errorf("a record of no bytes holds %d", got)
	}
}

// TestRead_ManyRecords checks the tree many small records make against what
// it is charged: an element costs more than the bytes of its record, so what
// it takes must be counted, and before the elements after it are made.
func TestRead_ManyRecords(t *testing.T) {
	row := record(brtRowHdr, uint32(0), uint32(0), uint16(300), uint16(0), uint8(0), uint32(0))
	open := bytes.Join([][]byte{record(brtBeginSheet), record(brtBeginSheetData), row}, nil)
	shut := bytes.Join([][]byte{record(brtEndSheetData), record(brtEndSheet)}, nil)
	sheet, sheetEnd := record(brtBeginSheet), record(brtEndSheet)
	styles, stylesEnd := bytes.Join([][]byte{record(brtBeginStyleSheet), record(brtBeginCellXFs)}, nil), bytes.Join([][]byte{record(brtEndCellXFs), record(brtEndStyleSheet)}, nil)
	// White space of 510 characters, in eight bytes.
	spaces := bytes.Repeat([]byte{0x19, 0x40, 0, 255}, 2)
	for name, tc := range map[string]struct{ begin, rec, end []byte }{
		"blank cells that follow":  {open, record(shortCells, uint32(0)), shut},
		"blank cells of one place": {open, record(brtCellBlank, uint32(16000), uint32(70000)), shut},
		"cells with metadata":      {open, bytes.Join([][]byte{record(brtCellMeta, int32(1)), record(brtValueMeta, int32(1)), record(brtCellIsst, uint32(16000), uint32(70000), uint32(1))}, nil), shut},
		"rows":                     {bytes.Join([][]byte{record(brtBeginSheet), record(brtBeginSheetData)}, nil), record(brtRowHdr, uint32(1), uint32(9), uint16(300), uint16(0xFFFF)), shut},
		"page setups":              {sheet, record(brtPageSetup, make([]byte, 32), uint16(0xFFFF)), sheetEnd},
		"formats":                  {styles, record(brtXF, uint16(1), uint16(1), uint16(1), uint16(1), uint16(1), uint8(1), uint8(1), uint32(0xFFF)), stylesEnd},
		"shared strings":           {record(brtBeginSst), record(brtSSTItem, uint8(0), "a"), record(brtEndSst)},
		"formulas":                 {open, record(brtFmlaNum, uint32(1), uint32(0), 1.0, uint16(0), parsedFormula(num(1), nil)), shut},
		"formulas of two cells": {open, slicesConcat(record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(toks(0x01, le(uint32(0))), le(uint32(0)))),
			record(brtShrFmla, make([]byte, 16), parsedFormula(num(1), nil)), record(brtFmlaNum, uint32(1), uint32(0), 1.0, uint16(0), parsedFormula(toks(0x01, le(uint32(0))), le(uint32(0))))), shut},
		"shared formulas of a long text": {open, slicesConcat(record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(toks(0x01, le(uint32(0))), le(uint32(0)))),
			record(brtShrFmla, make([]byte, 16), parsedFormula(toks(spaces, num(1)), nil)), record(brtFmlaNum, uint32(1), uint32(0), 1.0, uint16(0), parsedFormula(toks(0x01, le(uint32(0))), le(uint32(0))))), shut},
		"arrays of a long text": {open, slicesConcat(record(brtFmlaNum, uint32(1), uint32(0), 1.0, uint16(0), parsedFormula(toks(0x01, le(uint32(0))), le(uint32(1)))),
			record(brtArrFmla, make([]byte, 16), uint8(0), parsedFormula(toks(spaces, num(1)), nil))), shut},
		"names of a long text":    {record(brtBeginBook), record(brtName, uint32(0), uint8(0), uint32(math.MaxUint32), "n", parsedFormula(toks(spaces, num(1)), nil)), record(brtEndBook)},
		"names of no formula":     {record(brtBeginBook), record(brtName, uint32(1<<17), uint8(0), uint32(math.MaxUint32), "n", parsedFormula([]byte{0x1C, 0x1D}, nil)), record(brtEndBook)},
		"links to the book":       {record(brtBeginBook), record(brtSupSelf), record(brtEndBook)},
		"names":                   {record(brtBeginBook), record(brtName, uint32(0), uint8(0), uint32(math.MaxUint32), "n", parsedFormula(num(1), nil)), record(brtEndBook)},
		"links":                   {record(brtBeginBook), record(brtSupBookSrc, "r"), record(brtEndBook)},
		"sheets":                  {slicesConcat(record(brtBeginBook), record(brtBeginBundleShs)), record(brtBundleSh, uint32(0), uint32(1), "r", "a b"), slicesConcat(record(brtEndBundleShs), record(brtEndBook))},
		"sheets of a quoted name": {slicesConcat(record(brtBeginBook), record(brtBeginBundleShs)), record(brtBundleSh, uint32(0), uint32(1), "r", strings.Repeat("'", 200)), slicesConcat(record(brtEndBundleShs), record(brtEndBook))},
		"linked names":            {record(brtBeginSupBook, uint16(0), "r", ""), record(brtSupNameStart, "n"), record(brtEndSupBook)},
		"columns":                 {slicesConcat(tableOf(many), record(brtBeginListCols, many)), record(brtBeginListCol, make([]byte, 24), uint32(0), "c"), slicesConcat(record(brtEndListCols), record(brtEndList))},
		"filters":                 {sheet, filterOf([4]uint32{}), sheetEnd},
		"filtered columns":        {slicesConcat(sheet, record(brtBeginAFilter, make([]byte, 16))), slicesConcat(record(brtBeginFilterColumn, make([]byte, 6)), record(brtEndFilterColumn)), slicesConcat(record(brtEndAFilter), sheetEnd)},
		"tables":                  {slicesConcat(sheet, record(brtBeginListParts)), record(brtListPart, "r"), slicesConcat(record(brtEndListParts), sheetEnd)},
		"styles of a table":       {tableOf(1), record(brtTableStyleClient, uint16(15), "s"), record(brtEndList)},
		"conditional formats":     {sheet, slicesConcat(formatOf([4]uint32{}), record(brtEndConditionalFormatting)), sheetEnd},
		"rules":                   {slicesConcat(sheet, formatOf([4]uint32{})), slicesConcat(record(brtBeginCFRule, ruleHead(2, 30, 0, 1, 0, 1<<1), noText), record(brtEndCFRule)), slicesConcat(record(brtEndConditionalFormatting), sheetEnd)},
		"rules of a long text":    {slicesConcat(sheet, formatOf([4]uint32{})), slicesConcat(record(brtBeginCFRule, ruleHead(2, 1, 0, 1, 0, 0, 1), noText, parsedFormula(toks(spaces, num(1)), nil)), record(brtEndCFRule)), slicesConcat(record(brtEndConditionalFormatting), sheetEnd)},
		"thresholds":              {slicesConcat(sheet, formatOf([4]uint32{}), record(brtBeginCFRule, ruleHead(3, 2, 0, 1, 0, 0), noText), record(brtBeginColorScale)), record(brtCFVO, uint32(1), 1.0, uint32(0), uint32(0), uint32(0)), slicesConcat(record(brtEndColorScale), record(brtEndCFRule), record(brtEndConditionalFormatting), sheetEnd)},
		"extensions":              {sheet, extensionOf(record(brtBeginConditionalFormattings)), sheetEnd},
		"formats of a rule":       {record(brtBeginStyleSheet), extensionOf(record(brtDXF14, uint32(0), uint16(0), uint16(0), uint16(0))), record(brtEndStyleSheet)},
		"authors":                 {slicesConcat(record(brtBeginComments), record(brtBeginCommentAuthors)), record(brtCommentAuthor, ""), slicesConcat(record(brtEndCommentAuthors), record(brtEndComments))},
		"comments":                {slicesConcat(record(brtBeginComments), record(brtBeginCommentList)), slicesConcat(commentOf(0, 0, 0), record(brtCommentText, uint8(0), "a"), record(brtEndComment)), slicesConcat(record(brtEndCommentList), record(brtEndComments))},
		"blocks of metadata":      {slicesConcat(record(brtBeginMetadata), record(brtBeginEsmdtinfo, uint32(1)), record(brtMdtinfo, uint64(0), "a"), record(brtEndEsmdtinfo), record(brtBeginEsfmd, uint32(1), "a"), record(brtBeginFmd), record(brtEndEsfmd), record(brtBeginEsmdb, many, uint32(0))), record(brtMdb, uint32(1), uint64(1)), slicesConcat(record(brtEndEsmdb), record(brtEndMetadata))},
		"cube functions":          {slicesConcat(record(brtBeginMetadata), record(brtBeginEsstr, uint32(1)), record(brtStr, "a"), record(brtEndEsstr), record(brtBeginEsmdx, many)), slicesConcat(record(brtBeginMdx, uint32(0), uint32(2)), record(brtBeginMdxTuple, make([]byte, 12), uint16(3), "en"), record(brtEndMdx)), slicesConcat(record(brtEndEsmdx), record(brtEndMetadata))},
		"fields of a pivot":       {slicesConcat(viewOf(0, 0), record(brtBeginSXVDs, many)), slicesConcat(record(brtBeginSXVD, make([]byte, 20)), record(brtEndSXVD)), slicesConcat(record(brtEndSXVDs), record(brtEndSXView))},
		"lines of a pivot":        {slicesConcat(viewOf(0, 0), record(brtBeginSXLIRws, many)), slicesConcat(record(brtBeginSXLI, uint32(0), uint32(2), uint32(0)), record(brtBeginISXVIs, uint32(0), uint32(1)), record(brtEndSXLI)), slicesConcat(record(brtEndSXLIRws), record(brtEndSXView))},
		"fields of a cache":       {slicesConcat(record(brtBeginPivotCacheDef), record(brtBeginPCDFields, many)), cacheFieldOf(ofSource, "a"), slicesConcat(record(brtEndPCDFields), record(brtEndPivotCacheDef))},
		"items of a cache": {slicesConcat(record(brtBeginPivotCacheDef), record(brtBeginPCDFields, uint32(1)), record(brtBeginPCDField, uint16(ofSource), make([]byte, 18), "a"), record(brtBeginPCDFAtbl, uint16(1<<3), many)),
			record(brtBeginPCDIRun, uint16(0x10), uint32(1), uint8(0)), slicesConcat(record(brtEndPCDFAtbl), record(brtEndPCDField), record(brtEndPCDFields), record(brtEndPivotCacheDef))},
		"sparklines": {slicesConcat(sheet, record(brtFRTBegin, uint32(0)), record(brtBeginSparklineGroups), record(brtBeginSparklineGroup, uint32(0), uint16(0), bytes.Repeat([]byte{3, 0, 0, 0, 0, 0, 0, 0}, 8), make([]byte, 28)), record(brtBeginSparklines)), record(brtSparkline, ofFormat(rangesOf([4]uint32{}), ref(1, 1))), slicesConcat(record(brtEndSparklines), record(brtEndSparklineGroup), record(brtEndSparklineGroups), record(brtFRTEnd), sheetEnd)},
	} {
		t.Run(name, func(t *testing.T) {
			const n = 100_000
			ctx, mem := budget(t, 1<<30)
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			w := testWorkbook()
			root, err := w.read(ctx, "", office.NewTokenReader(repeated(saying(n, tc.begin), tc.rec, tc.end, n), mem), ooxml.NewTreeCharge(mem, new(int)), false)
			if err != nil {
				t.Fatal(err)
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			runtime.KeepAlive(root)
			runtime.KeepAlive(w)
			live, charged := int64(after.HeapAlloc)-int64(before.HeapAlloc), mem.Peak() //nolint:gosec // fits int64
			t.Logf("%d records of %d bytes: %d bytes live, %d charged", n, len(tc.rec), live/n, charged/n)
			// The strings of a digit or two take eight bytes each.
			if live > charged+charged/20 {
				t.Errorf("a tree of %d bytes is charged %d", live, charged)
			}
			ctx, mem = budget(t, 8<<20)
			_, err = testWorkbook().read(ctx, "", office.NewTokenReader(repeated(saying(1<<30, tc.begin), tc.rec, tc.end, 1<<30), mem), ooxml.NewTreeCharge(mem, new(int)), false)
			if !errors.Is(err, limits.ErrMemoryBudget) {
				t.Errorf("records without end in 8 MiB: %v", err)
			}
		})
	}
}

// TestRead_ManyNames checks what a [Workbook] keeps of its parts for the
// formulas to name, from many small records of each: a budget they do not fit
// refuses them before they take more than it holds.
func TestRead_ManyNames(t *testing.T) {
	const (
		n    = 50_000
		room = 8 << 20
	)
	const whole = uint32(math.MaxUint32)
	named := slicesConcat(record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(toks(0x01, le(uint32(0))), le(uint32(0)))), record(brtShrFmla, make([]byte, 16), parsedFormula(num(1), nil)))
	linked, ofLink := naming(t, "externalLink", ofBook, func() io.Reader {
		return repeated(record(brtBeginSupBook, uint16(0), "r", ""), record(brtSupNameStart, "n"), record(brtEndSupBook), n)
	})
	tables, ofTable := naming(t, "table", ofTables, func() io.Reader {
		return repeated(slicesConcat(tableOf(n), record(brtBeginListCols, uint32(n))), record(brtBeginListCol, make([]byte, 24), uint32(0), "c"), slicesConcat(record(brtEndListCols), record(brtEndList)), n)
	})
	related, ofRelated := naming(t, "table", ofTables, func() io.Reader { return bytes.NewReader(tableOf(1)) })
	related.rels = []string{"other"}
	related.pkg.Relate("xl/workbook.bin", ooxml.Relationship{ID: "other", Type: ooxml.NSR + "/worksheet", Target: "xl/other.bin"})
	related.pkg.AddPart("xl/_rels/other.bin.rels", func() io.Reader {
		return repeated([]byte(`<Relationships>`), []byte(`<Relationship Id="r"/>`), []byte(`</Relationships>`), n)
	})
	for name, tc := range map[string]struct {
		w  *Workbook
		in io.Reader
	}{
		"the tokens of names": {testWorkbook(), repeated(record(brtBeginBook), record(brtName, uint32(0), uint8(0), whole, "n", parsedFormula(make([]byte, 4000), nil)), record(brtEndBook), n)},
		"ranges of sheets":    {testWorkbook(), repeated(record(brtBeginBook), record(brtExternSheet, uint32(100), make([]byte, 1200)), record(brtEndBook), n)},
		"shared formulas":     {testWorkbook(), repeated(slicesConcat(record(brtBeginSheet), record(brtBeginSheetData), rowOf(0)), named, record(brtEndSheet), n)},
		"linked names":        {linked, bytes.NewReader(ofLink)},
		"columns of a table":  {tables, bytes.NewReader(ofTable)},
		"what a sheet names":  {related, bytes.NewReader(ofRelated)},
	} {
		ctx, mem := budget(t, room)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := tc.w.read(ctx, "", office.NewTokenReader(tc.in, mem), ooxml.NewTreeCharge(mem, new(int)), false)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("%s in 8 MiB: %v", name, err)
		}
		// Twice, as a list that grows is copied.
		if got := after.TotalAlloc - before.TotalAlloc; got > 2*room && !raceEnabled {
			t.Errorf("%s refused at 8 MiB took %d bytes", name, got)
		}
	}
}

// ofBook are the tokens of a name of a linked workbook, and ofTables those of a
// reference to a table ([MS-XLSB] 2.2.2).
var (
	ofBook   = toks(0x39, le(uint16(0), uint32(1)))
	ofTables = toks(0x18, 0x19, le(uint16(0), uint16(1), uint32(7), uint16(0), uint16(0)))
)

// naming returns a workbook whose part, related as typ, is read to write the
// formula of tokens, and a sheet with a cell of that formula.
func naming(t *testing.T, typ string, tokens []byte, part func() io.Reader) (*Workbook, []byte) {
	t.Helper()
	pkg := ooxml.NewPackage(nil)
	pkg.AddPart("xl/part.bin", part)
	source := "xl/workbook.bin"
	if typ == "table" {
		source = "xl/sheet.bin"
		pkg.Relate("xl/workbook.bin", ooxml.Relationship{ID: "s", Type: ooxml.NSR + "/worksheet", Target: source})
	}
	pkg.Relate(source, ooxml.Relationship{ID: "r", Type: ooxml.NSR + "/" + typ, Target: "xl/part.bin"})
	w := NewWorkbook(pkg)
	pkg.ReadBinary(w.Reader())
	if _, err := w.read(context.Background(), "xl/workbook.bin", office.NewTokenReader(bytes.NewReader(slicesConcat(record(brtBeginBook), record(brtBeginBundleShs), record(brtBundleSh, uint32(0), uint32(1), "s", "S"), record(brtEndBundleShs),
		record(brtSupBookSrc, "r"), record(brtExternSheet, uint32(1), uint32(0), int32(-2), int32(-2)), record(brtEndBook))), nil), ooxml.NewTreeCharge(nil, new(int)), false); err != nil {
		t.Fatal(err)
	}
	cell := record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(tokens, nil))
	return w, slicesConcat(record(brtBeginSheet), record(brtBeginSheetData), rowOf(0), cell, cell, cell, record(brtEndSheetData), record(brtEndSheet))
}

// TestRead_NamedOnce checks that the parts formulas name are read once, however
// many formulas name them and however often their sheet relates them.
func TestRead_NamedOnce(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		typ          string
		tokens, part []byte
		want         string
	}{
		"a linked workbook": {"externalLink", ofBook, slicesConcat(record(brtBeginSupBook, uint16(0), "r", ""), record(brtSupNameStart, "n"), record(brtEndSupBook)), "<f>[1]!n</f>"},
		"a table":           {"table", ofTables, slicesConcat(tableOf(1), record(brtBeginListCols, uint32(1)), record(brtBeginListCol, make([]byte, 24), uint32(0), "c"), record(brtEndListCols), record(brtEndList)), "<f>T[c]</f>"},
	} {
		opened := 0
		w, sheet := naming(t, tc.typ, tc.tokens, func() io.Reader { opened++; return bytes.NewReader(tc.part) })
		if tc.typ == "table" {
			w.pkg.Relate("xl/sheet.bin", ooxml.Relationship{ID: "again", Type: ooxml.RelTable, Target: "xl/part.bin"})
		}
		root, err := readPart(context.Background(), w, sheet)
		if err != nil {
			t.Fatal(err)
		}
		if got := show(root); strings.Count(got, tc.want) != 3 {
			t.Errorf("%s: %s, want %s three times", name, got, tc.want)
		}
		if opened != 1 {
			t.Errorf("%s is read %d times", name, opened)
		}
	}
}

// TestRead_Cancelled checks that a part without end stops with its context, and
// that so does one that a formula of another names.
func TestRead_Cancelled(t *testing.T) {
	t.Parallel()
	for name, of := range map[string]func(src io.Reader) *Workbook{
		"a part": func(src io.Reader) *Workbook {
			pkg := ooxml.NewPackage(nil)
			pkg.AddPart("sheet.bin", func() io.Reader { return src })
			return NewWorkbook(pkg)
		},
		"a part a formula names": func(src io.Reader) *Workbook {
			w, sheet := naming(t, "externalLink", ofBook, func() io.Reader { return src })
			w.pkg.AddPart("sheet.bin", func() io.Reader { return bytes.NewReader(sheet) })
			return w
		},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		src := &cancelling{r: repeated(record(brtBeginSupBook, uint16(0), "r", ""), record(3000), nil, 1<<30), after: 1 << 20, cancel: cancel}
		w := of(src)
		w.pkg.ReadBinary(w.Reader())
		if _, err := w.pkg.ParseXML(ctx, "sheet.bin", nil); !errors.Is(err, context.Canceled) {
			t.Errorf("%s, cancelled: %v", name, err)
		}
		if src.after < -(1 << 20) {
			t.Errorf("%s, cancelled, went on for %d bytes", name, -src.after)
		}
	}
}

type cancelling struct {
	r      io.Reader
	after  int
	cancel func()
}

func (c *cancelling) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if c.after -= n; c.after < 0 {
		c.cancel()
	}
	return n, err
}

// TestRead_Groups reads the groups of alternate content and of future records
// ([MS-XLSB] 2.1.6): the ones for every Excel from a version on count, those
// of one version alone and the future ones do not, however they nest.
func TestRead_Groups(t *testing.T) {
	t.Parallel()
	later := record(brtACBegin, uint16(1), uint16(0x0E02), uint16(0x8000))
	alone := record(brtACBegin, uint16(1), uint16(0x0C00), uint16(0))
	other := record(brtACBegin, uint16(1), uint16(0x0E02), uint16(0x8001))
	format := func(code string) []byte { return record(brtFmt, uint16(164), code) }
	checkParts(t, brtBeginStyleSheet, brtEndStyleSheet, "styleSheet", []partCase{
		{
			"one of two versions",
			[][]byte{record(brtBeginFmts), alone, format("old"), record(brtACEnd), later, format("new"), record(brtACEnd), record(brtEndFmts)},
			`<numFmts><numFmt numFmtId="164" formatCode="new"/></numFmts>`,
		},
		{
			"another application",
			[][]byte{record(brtBeginFmts), other, format("no"), record(brtACEnd), format("yes"), record(brtEndFmts)},
			`<numFmts><numFmt numFmtId="164" formatCode="yes"/></numFmts>`,
		},
		{
			"future records",
			[][]byte{record(brtBeginFmts), record(brtFRTBegin, uint32(0)), format("a"), later, format("b"), record(brtACEnd), record(brtFRTBegin, uint32(0)), record(brtFRTEnd), format("c"), record(brtFRTEnd), format("d"), record(brtEndFmts)},
			`<numFmts><numFmt numFmtId="164" formatCode="d"/></numFmts>`,
		},
		{
			"ends without begins",
			[][]byte{record(brtFRTEnd), record(brtACEnd), record(brtEndFonts), record(brtBeginFmts), format("a"), record(brtEndFmts)},
			`<numFmts><numFmt numFmtId="164" formatCode="a"/></numFmts>`,
		},
		{
			"a section without its end",
			[][]byte{record(brtBeginFmts), format("a"), record(brtBeginFonts), record(brtEndFonts)},
			`<numFmts><numFmt numFmtId="164" formatCode="a"/></numFmts><fonts/>`,
		},
	})
}

// TestRead_NestedBegins checks that begins without ends take no more depth
// than their elements have.
func TestRead_NestedBegins(t *testing.T) {
	t.Parallel()
	for _, typ := range []recordType{brtBeginSheetData, brtBeginMergeCells, brtFRTBegin, brtACBegin, brtBeginSheet} {
		src := repeated(record(brtBeginSheet), record(typ), record(brtEndSheet), 100_000)
		_, err := testWorkbook().read(context.Background(), "", office.NewTokenReader(src, nil), ooxml.NewTreeCharge(nil, new(int)), false)
		if err != nil && !errors.Is(err, office.ErrMalformed) {
			t.Errorf("record %d again and again: %v", typ, err)
		}
	}
}

// TestBegins tells the parts this package reads from any other.
func TestBegins(t *testing.T) {
	t.Parallel()
	for _, typ := range []recordType{brtBeginBook, brtBeginSst, brtBeginStyleSheet, brtBeginSheet, brtBeginList, brtBeginSupBook, brtBeginComments, brtBeginMetadata, brtBeginSXView, brtBeginPivotCacheDef, brtBeginPivotCacheRecords, brtACBegin} {
		if !begins(record(typ)) {
			t.Errorf("record %d begins no part", typ)
		}
	}
	for _, head := range []string{"", "%", "&\x00", "<", "<?", "<w", "\xEF\xBB", "\xFE\xFF", "\xFF\xFE", "\x00<", "<\x00", "\x83", "\x84\x01", "PK", "\xD0\xCF", "\x89P", "\xFF\xD8"} {
		if begins([]byte(head)) {
			t.Errorf("%q begins a part", head)
		}
	}
}

// TestRead_FuzzParts checks that the parts [FuzzRead] damages are whole, so
// that it reaches what reads each of their records.
func TestRead_FuzzParts(t *testing.T) {
	t.Parallel()
	w := testWorkbook()
	for i, part := range append([][]byte{fuzzCache()}, fuzzParts()...) {
		root, err := readPart(context.Background(), w, part)
		if err != nil {
			t.Errorf("part %d: %v", i, err)
			continue
		}
		if s := show(root); strings.Contains(s, `"expression"`) || strings.Contains(s, "<xm:f/>") {
			t.Errorf("part %d holds what is not read: %s", i, s)
		}
	}
}

// FuzzRead reads damaged parts: whatever they hold, the reading ends, and
// what it makes was charged.
func FuzzRead(f *testing.F) {
	for _, part := range fuzzParts() {
		f.Add(part)
		f.Add(part[:len(part)/2])
		f.Add(part[:len(part)-1])
	}
	f.Fuzz(func(t *testing.T, part []byte) {
		if len(part) > 1<<16 || !begins(part) {
			return
		}
		ctx, _, end := limits.WithBudget(context.Background(), limits.WithDefaults(models.Limits{}))
		defer end()
		pkg, w := formulaPackage(t)
		if _, err := pkg.ParseXML(ctx, "xl/workbook.bin", nil); err != nil {
			t.Fatal(err)
		}
		for _, before := range [][]byte{fuzzStyles(), fuzzCache()} {
			if _, err := readPart(ctx, w, before); err != nil {
				t.Fatal(err)
			}
		}
		root, err := readPart(ctx, w, part)
		if err != nil {
			if !errors.Is(err, office.ErrMalformed) {
				t.Fatalf("unexpected failure: %v", err)
			}
			return
		}
		// A record makes six elements at most but for the runs of a string
		// and the stops of a gradient, which take four bytes or more each.
		if n := count(root); n > 1+6*len(part) {
			t.Fatalf("%d bytes make %d elements", len(part), n)
		}
	})
}

func count(e *ooxml.Element) int {
	n := 1
	for _, k := range e.Children {
		n += count(k)
	}
	return n
}

// TestLink_First checks that the workbook a link leads to is read without what
// comes after it, here a part that is cut there.
func TestLink_First(t *testing.T) {
	t.Parallel()
	begin := record(brtBeginSupBook, uint16(0), "rId1", "")
	for _, first := range []bool{true, false} {
		el, err := testWorkbook().read(t.Context(), "", office.NewTokenReader(bytes.NewReader(begin), nil), ooxml.NewTreeCharge(nil, new(int)), first)
		if first && (err != nil || show(el) != `<externalBook id="rId1"/>`) || !first && !errors.Is(err, office.ErrMalformed) {
			t.Errorf("first %v: %s, %v", first, show(el), err)
		}
	}
}
