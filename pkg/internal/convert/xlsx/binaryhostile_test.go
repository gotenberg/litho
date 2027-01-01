package xlsx_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/xlsx"
	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
)

// recordEnds returns where each record of a part ends.
func recordEnds(part []byte) []int {
	var out []int
	for at := 0; at < len(part); {
		if at++; part[at-1]&0x80 != 0 {
			at++
		}
		size := 0
		for shift := 0; ; shift += 7 {
			b := part[at]
			at++
			if size |= int(b&0x7F) << shift; b&0x80 == 0 {
				break
			}
		}
		at += size
		out = append(out, at)
	}
	return out
}

// outcome is how the conversion of a workbook ends: its error, or the codes of
// its warnings.
func outcome(data []byte, fonts string, opts ...pdf.SpreadsheetOption) string {
	report, err := pdf.FromXLSX(bytes.NewReader(data), append(opts, pdf.WithConvertFontDirs(fonts))...).WriteTo(context.Background(), io.Discard)
	for _, known := range []error{pdf.ErrConvertMalformed, pdf.ErrConvertMemoryBudget, pdf.ErrConvertInputTooLarge, pdf.ErrConvertTooManyPages, pdf.ErrConvertEncrypted} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	if err != nil {
		return "unknown: " + err.Error()
	}
	codes := map[string]bool{}
	for _, w := range report.Warnings {
		codes[string(w.Code)] = true
	}
	return strings.Join(slices.Sorted(maps.Keys(codes)), " ")
}

// TestConvert_BinaryCut cuts each part of records after each of its records,
// and within the last: the workbook ends as its .xlsx does, its part of XML cut
// in the middle.
func TestConvert_BinaryCut(t *testing.T) {
	t.Parallel()
	fonts := xlsx.FontDir(t)
	for _, name := range []string{"pivot_table", "threaded_comments", "dynamic_arrays"} {
		twin, err := newBinaryTwin(readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/"+name))
		if err != nil {
			t.Fatal(err)
		}
		for bin, part := range twin.names {
			t.Run(name+"/"+bin, func(t *testing.T) {
				t.Parallel()
				cut := func(files map[string][]byte, name string, n int) []byte {
					files = maps.Clone(files)
					files[name] = files[name][:n]
					return packFiles(t, files)
				}
				want := outcome(cut(twin.xml, part, len(twin.xml[part])/2), fonts)
				ends := recordEnds(twin.binary[bin])
				if last := len(ends) - 1; ends[last] != len(twin.binary[bin]) {
					t.Fatalf("the records end at %d of %d", ends[last], len(twin.binary[bin]))
				} else {
					ends[last]--
				}
				// The cuts of a long part stand apart.
				for i := 0; i < len(ends); i += 1 + len(ends)/40 {
					if got := outcome(cut(twin.binary, bin, ends[i]), fonts); got != want {
						t.Errorf("cut at %d of %d: %q, want %q", ends[i], len(twin.binary[bin]), got, want)
					}
				}
				if got := outcome(cut(twin.binary, bin, ends[len(ends)-1]), fonts); got != want {
					t.Errorf("cut in the last record: %q, want %q", got, want)
				}
			})
		}
	}
}

// TestConvert_BinaryCycles converts workbooks whose parts and names refer to
// themselves and to each other, as their .xlsx does.
func TestConvert_BinaryCycles(t *testing.T) {
	t.Parallel()
	const (
		rels       = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">%s</Relationships>`
		rel        = `<Relationship Id="%s" Type="` + relOffice + `%s" Target="%s"/>`
		sheetRels  = "xl/worksheets/_rels/sheet1.xml.rels"
		definition = "xl/pivotCache/pivotCacheDefinition1.xml"
		definedAs  = `<definedNames><definedName name="a">b+1</definedName><definedName name="b">a+b</definedName><definedName name="c">c</definedName></definedNames>`
		tableOf    = `<table xmlns="` + nsWorkbook + `" id="%[1]d" name="T%[1]d" displayName="T%[1]d" ref="%[2]s"><tableColumns count="1"><tableColumn id="1" name="x"><calculatedColumnFormula>T%[3]d[x]</calculatedColumnFormula></tableColumn></tableColumns></table>`
		cell       = `<c r="%s"><f>%s</f><v>7</v></c>`
	)
	fonts := xlsx.FontDir(t)
	for name, tc := range map[string]struct {
		of   string
		edit func(files map[string][]byte)
	}{
		"names of themselves": {"rich_text", func(files map[string][]byte) {
			files["xl/workbook.xml"] = bytes.Replace(files["xl/workbook.xml"], []byte("</sheets>"), []byte("</sheets>"+definedAs), 1)
			files["xl/worksheets/sheet1.xml"] = []byte(`<worksheet xmlns="` + nsWorkbook + `"><sheetData><row r="1">` + fmt.Sprintf(cell+cell+cell, "A1", "a", "B1", "c*2", "C1", "C1+1") + `</row></sheetData></worksheet>`)
		}},
		"tables of each other": {"rich_text", func(files map[string][]byte) {
			files["xl/worksheets/sheet1.xml"] = []byte(`<worksheet xmlns="` + nsWorkbook + `" xmlns:r="` + strings.TrimSuffix(relOffice, "/") + `"><sheetData><row r="1"><c r="A1" t="str"><v>x</v></c><c r="B1" t="str"><v>x</v></c></row><row r="2">` +
				fmt.Sprintf(cell+cell+cell, "A2", "SUM(T2[x])", "B2", "SUM(T1[x])", "C2", "1+2+3") + `</row></sheetData><tableParts count="2"><tablePart r:id="t1"/><tablePart r:id="t2"/></tableParts></worksheet>`)
			files[sheetRels] = fmt.Appendf(nil, rels, fmt.Sprintf(rel+rel, "t1", "table", "../tables/table1.xml", "t2", "table", "../tables/table2.xml"))
			files["xl/tables/table1.xml"] = fmt.Appendf(nil, tableOf, 1, "A1:A2", 2)
			files["xl/tables/table2.xml"] = fmt.Appendf(nil, tableOf, 2, "B1:B2", 1)
		}},
		"a cache whose records are itself": {"pivot_table", func(files map[string][]byte) {
			files[definition] = bytes.Replace(files[definition], []byte(`sheet="Data"`), []byte(`sheet="Gone"`), 1)
			files["xl/pivotCache/_rels/pivotCacheDefinition1.xml.rels"] = fmt.Appendf(nil, rels, fmt.Sprintf(rel, "rId1", "pivotCacheRecords", "pivotCacheDefinition1.xml"))
		}},
		"a pivot table whose cache is itself": {"pivot_table", func(files map[string][]byte) {
			files["xl/workbook.xml"] = bytes.Replace(files["xl/workbook.xml"], []byte(`cacheId="1"`), []byte(`cacheId="9"`), 1)
			files["xl/pivotTables/_rels/pivotTable1.xml.rels"] = fmt.Appendf(nil, rels, fmt.Sprintf(rel, "rId1", "pivotCacheDefinition", "pivotTable1.xml"))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/"+tc.of)
			tc.edit(files)
			twin, err := newBinaryTwin(files)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range recalculations {
				if diff := sameBook(t, twin, fonts, pdf.WithFormulaRecalculation(r.when)); diff != "" {
					t.Errorf("computed %s: %s", r.name, diff)
				}
			}
			if diff := samePivots(t, twin); diff != "" {
				t.Error(diff)
			}
			if name == "tables of each other" {
				// The reader of each form finds the sheet in the place of a table,
				// whose formulas are not read amid the one that names the table.
				twin.xml[sheetRels] = bytes.Replace(twin.xml[sheetRels], []byte("../tables/table1.xml"), []byte("sheet1.xml"), 1)
				binRels := relsName(binaryName("xl/worksheets/sheet1.xml"))
				itself := bytes.Replace(twin.binary[binRels], []byte("tables/table1.bin"), []byte("worksheets/sheet1.bin"), 1)
				if bytes.Equal(itself, twin.binary[binRels]) {
					t.Fatalf("no table in %s", itself)
				}
				twin.binary[binRels] = itself
				for _, r := range recalculations {
					if diff := sameBook(t, twin, fonts, pdf.WithFormulaRecalculation(r.when)); diff != "" {
						t.Errorf("a table that is its sheet, computed %s: %s", r.name, diff)
					}
				}
			}
		})
	}
}

// bookOf packs files with the part name of the bytes in gives.
func bookOf(t *testing.T, files map[string][]byte, name string, in io.Reader) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range slices.Sorted(maps.Keys(files)) {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		from := io.Reader(bytes.NewReader(files[n]))
		if n == name {
			from = in
		}
		if _, err := io.Copy(w, from); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// times reads b n times over.
func times(b string, n int) io.Reader {
	const chunk = 1 << 12
	many := strings.Repeat(b, chunk)
	readers := make([]io.Reader, 0, n/chunk+1)
	for ; n > 0; n -= chunk {
		readers = append(readers, strings.NewReader(many))
	}
	return io.MultiReader(readers...)
}

// TestConvert_BinaryCancelled checks that the conversion of an .xlsb ends with
// its context.
func TestConvert_BinaryCancelled(t *testing.T) {
	t.Parallel()
	twin, err := newBinaryTwin(readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/pivot_table"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	// The parts are read after the source is.
	src := &endingReader{r: bytes.NewReader(packFiles(t, twin.binary)), end: cancel}
	if _, err := pdf.FromXLSX(src, pdf.WithConvertFontDirs(xlsx.FontDir(t))).WriteTo(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled conversion: %v", err)
	}
}

// endingReader calls end at the end of r.
type endingReader struct {
	r   io.Reader
	end func()
}

func (e *endingReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil {
		e.end()
	}
	return n, err
}

// TestConvert_BinaryBombs converts workbooks whose sheet is small in the
// package and long once inflated: each fails as its .xlsx does.
func TestConvert_BinaryBombs(t *testing.T) {
	t.Parallel()
	const (
		part    = "xl/worksheets/sheet1.xml"
		million = 1 << 20
	)
	twin, err := newBinaryTwin(readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/rich_text"))
	if err != nil {
		t.Fatal(err)
	}
	fonts := xlsx.FontDir(t)
	var begin recordWriter
	begin.rec(129)
	begin.rec(145)
	begin.rec(0, uint32(0), uint32(0), uint16(300), uint16(0), byte(0), uint32(0))
	const sheetOf = `<worksheet xmlns="` + nsWorkbook + `"><sheetData>`
	for name, tc := range map[string]struct {
		limits        models.Limits
		records, text io.Reader
		want          error
	}{
		"past what a part may inflate to": {
			models.Limits{MaxConvertMemoryBytes: 64 * million}, times("\x01\x00", 33*million), times("  ", 33*million), pdf.ErrConvertMemoryBudget,
		},
		"a record as long": {
			models.Limits{MaxConvertMemoryBytes: 64 * million}, io.MultiReader(strings.NewReader("\x06\x80\x80\x80\x10"), times("\x00\x00", 33*million)), io.MultiReader(strings.NewReader(`<row x="`), times("  ", 33*million)), pdf.ErrConvertMemoryBudget,
		},
		"cells without end": {
			models.Limits{MaxConvertMemoryBytes: 64 * million}, times("\x01\x08\x00\x00\x00\x00\x00\x00\x00\x00", million), times("<c/>", million), pdf.ErrConvertMemoryBudget,
		},
	} {
		t.Run(name, func(t *testing.T) {
			for form, data := range map[string][]byte{
				".xlsx": bookOf(t, twin.xml, part, io.MultiReader(strings.NewReader(sheetOf), tc.text)),
				".xlsb": bookOf(t, twin.binary, binaryName(part), io.MultiReader(bytes.NewReader(begin.Bytes()), tc.records)),
			} {
				if got := outcome(data, fonts, pdf.WithConvertLimits(tc.limits)); got != tc.want.Error() {
					t.Errorf("an %s of %d bytes ends with %q, want %q", form, len(data), got, tc.want)
				}
			}
		})
	}
}
