package xlsx_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/xlsx"
	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
)

// packFiles returns the zip archive of files.
func packFiles(t testing.TB, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// convertBook converts a workbook to PDF, and returns the pages and what the
// conversion says of it: its error and its warnings.
func convertBook(t testing.TB, data []byte, fonts string, opts ...pdf.SpreadsheetOption) ([]byte, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var out bytes.Buffer
	opts = append(opts, pdf.WithConvertFontDirs(fonts), pdf.WithDate(time.Unix(0, 0)))
	report, err := pdf.FromXLSX(bytes.NewReader(data), opts...).WriteTo(ctx, &out)
	if err != nil {
		return out.Bytes(), "error: " + err.Error()
	}
	var said strings.Builder
	for _, w := range report.Warnings {
		fmt.Fprintf(&said, "%s %s\n", w.Code, w.Message)
	}
	return out.Bytes(), said.String()
}

// sameBook reports how the two forms of twin differ once converted, "" for not
// at all.
func sameBook(t testing.TB, twin *binaryTwin, fonts string, opts ...pdf.SpreadsheetOption) string {
	t.Helper()
	xmlPDF, xmlSays := convertBook(t, packFiles(t, twin.xml), fonts, opts...)
	binPDF, binSays := convertBook(t, packFiles(t, twin.binary), fonts, opts...)
	for bin, part := range twin.names {
		binSays = strings.ReplaceAll(binSays, bin, part)
	}
	switch {
	case xmlSays != binSays:
		return fmt.Sprintf("the .xlsx says\n%s\nand the .xlsb\n%s", xmlSays, binSays)
	case !bytes.Equal(xmlPDF, binPDF):
		return fmt.Sprintf("the .xlsx makes %d bytes and the .xlsb others, %d", len(xmlPDF), len(binPDF))
	}
	return ""
}

// recalculations are when the formulas of a workbook may be computed again, by
// what each says.
var recalculations = []struct {
	name string
	when models.Recalculation
}{{"as needed", models.RecalculateAsNeeded}, {"never", models.RecalculateNever}, {"always", models.RecalculateAlways}}

// sameForms is [sameBook] and [sameDerived] for each of [recalculations].
func sameForms(t testing.TB, twin *binaryTwin, fonts string) string {
	t.Helper()
	diff := ""
	for _, r := range recalculations {
		opt := pdf.WithFormulaRecalculation(r.when)
		d := sameBook(t, twin, fonts, opt)
		if d == "" {
			d = sameDerived(t, twin.binary, fonts, opt)
		}
		if d != "" {
			diff += "computed " + r.name + ": " + d + "\n"
		}
	}
	return diff
}

// samePivots reports how the pivot tables of both forms differ, "" for not at
// all: the pages show what the file saved of them, and not what they say.
func samePivots(t testing.TB, twin *binaryTwin) string {
	t.Helper()
	want, wantRestored, wantErr := xlsx.Pivots(t, packFiles(t, twin.xml))
	got, restored, err := xlsx.Pivots(t, packFiles(t, twin.binary))
	if (err == nil) != (wantErr == nil) || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(restored, wantRestored) {
		return fmt.Sprintf("the pivot tables of the .xlsx are\n%+v %v %v\nand those of the .xlsb\n%+v %v %v", want, wantRestored, wantErr, got, restored, err)
	}
	return ""
}

// sameDerived reports how the pages of an .xlsb of files differ from those of
// the .xlsx that its trees make, "" for not at all.
func sameDerived(t testing.TB, files map[string][]byte, fonts string, opts ...pdf.SpreadsheetOption) string {
	t.Helper()
	data := packFiles(t, files)
	derived, _, err := deriveBook(files, data, false)
	if err != nil {
		return "no .xlsx of its trees: " + err.Error()
	}
	want, _ := convertBook(t, data, fonts, opts...)
	got, says := convertBook(t, packFiles(t, derived), fonts, opts...)
	if !bytes.Equal(got, want) {
		return fmt.Sprintf("the .xlsx of its trees makes %d bytes, and the .xlsb others, %d; it says\n%s", len(got), len(want), says)
	}
	return ""
}

// unpackFiles returns the parts of a package on disk, which are of 50 MiB each
// at most and hold no document type.
func unpackFiles(name string) (map[string][]byte, error) {
	zr, err := zip.OpenReader(name)
	if err != nil {
		return nil, err
	}
	defer zr.Close() //nolint:errcheck // read only
	const longest = 50 << 20
	files := map[string][]byte{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, longest+1))
		switch {
		case err != nil && f.UncompressedSize64 == 0:
			// A file of nothing, or a folder, that its compression does not end.
			continue
		case err != nil:
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		case len(data) > longest || bytes.Contains(data, []byte("<!DOCTYPE")):
			return nil, fmt.Errorf("%s is too long, or has a document type", f.Name)
		}
		files[f.Name] = transitional(data)
	}
	return files, nil
}

var strictName = regexp.MustCompile(`http://purl\.oclc\.org/ooxml/([A-Za-z]+)/([A-Za-z]+)`)

// transitional names the namespaces and the relationships of a part of a Strict
// workbook (ECMA-376 Part 1) as a Transitional one does (Part 4): an .xlsb has
// no other form.
func transitional(data []byte) []byte {
	return strictName.ReplaceAll(data, []byte("http://schemas.openxmlformats.org/$1/2006/$2"))
}

// readParts returns the files under dir, which are the parts of a package.
func readParts(t testing.TB, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)], err = os.ReadFile(p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// expectedLeft are what the workbooks of the repository hold that the pairs
// lack in both forms. An .xlsb has no place for the fractions, for a formula
// without a result or for a sheet that says nothing of its default height.
var expectedLeft = []string{
	"a formula without a result", "a formula of a syntax of its own",
	"a sheet without sheetFormatPr", "a sheet without defaultRowHeight", "a fraction of color@tint",
	"a fraction of col@width",
}

// pairRaceSample is the share of the workbooks [TestConvert_BinaryWorkbook]
// prints under the race detector, one in this many: all of them take 47
// seconds under it, and 4 without.
const pairRaceSample = 6

// TestConvert_BinaryWorkbook prints each workbook of the repository twice,
// from its .xlsx and from the .xlsb Excel would save of it, and expects the
// same bytes and the same warnings.
func TestConvert_BinaryWorkbook(t *testing.T) {
	t.Parallel()
	const parts = "../../../../test/integration/corpus/litho/xlsx/parts"
	dirs, err := os.ReadDir(parts)
	if err != nil {
		t.Fatal(err)
	}
	fonts := xlsx.FontDir(t)
	for i, d := range dirs {
		if raceEnabled && i%pairRaceSample != 0 {
			continue
		}
		t.Run(d.Name(), func(t *testing.T) {
			t.Parallel()
			twin, err := newBinaryTwin(readParts(t, filepath.Join(parts, d.Name())))
			if err != nil {
				t.Fatal(err)
			}
			for what, n := range twin.left {
				if !slices.Contains(expectedLeft, what) {
					t.Errorf("neither form holds %q (%d)", what, n)
				}
			}
			if diff := sameForms(t, twin, fonts); diff != "" {
				t.Error(diff)
			}
			if diff := samePivots(t, twin); diff != "" {
				t.Error(diff)
			}
			_, differ, err := sameTexts(twin.binary, twin.xml, packFiles(t, twin.binary))
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range differ {
				// A few name a sheet between quotes it does not need.
				if read, want, _ := strings.Cut(d, ", want "); !strings.HasSuffix(strings.ReplaceAll(read, "'", ""), strings.ReplaceAll(want, "'", "")) {
					t.Error(d)
				}
			}
			wantFormats, wantTables := xlsx.NamedStyles(t, packFiles(t, twin.xml))
			formats, tables := xlsx.NamedStyles(t, packFiles(t, twin.binary))
			if !reflect.DeepEqual(formats, wantFormats) {
				t.Errorf("the differential formats read as %+v, want %+v", formats, wantFormats)
			}
			if !reflect.DeepEqual(tables, wantTables) {
				t.Errorf("the table styles read as %+v, want %+v", tables, wantTables)
			}
		})
	}
}

// TestConvert_BinaryShowFormulas prints the workbooks of the repository that
// hold formulas with their sheets set to show them, and again with each sheet
// protected and half its formats hiding the formulas, and expects the same
// bytes and warnings of both forms.
func TestConvert_BinaryShowFormulas(t *testing.T) {
	t.Parallel()
	const own = `<sheetViews><sheetView showFormulas="1" workbookViewId="0"/></sheetViews>`
	view, head, format := regexp.MustCompile(`<sheetView\b`), regexp.MustCompile(`<(sheetFormatPr|cols|sheetData)\b`), regexp.MustCompile(`<xf\b([^>]*)/>`)
	for _, name := range []string{"formulas", "dynamic_arrays", "external_links", "defined_names", "workbook_protection_calc", "tables"} {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s hidden=%v", name, hidden), func(t *testing.T) {
				t.Parallel()
				files := readParts(t, filepath.Join("../../../../test/integration/corpus/litho/xlsx/parts", name))
				values := maps.Clone(files)
				for part, data := range files {
					x := string(data)
					switch {
					case strings.HasPrefix(part, "xl/worksheets/sheet"):
						if view.MatchString(x) {
							x = view.ReplaceAllString(x, `$0 showFormulas="1"`)
						} else if at := head.FindStringIndex(x); at != nil {
							x = x[:at[0]] + own + x[at[0]:]
						}
						if hidden && !strings.Contains(x, "<sheetProtection") {
							x = strings.Replace(x, "</sheetData>", `</sheetData><sheetProtection sheet="1"/>`, 1)
						}
					case part == "xl/styles.xml" && hidden:
						before, after, _ := strings.Cut(x, "<cellXfs")
						formats, rest, _ := strings.Cut(after, "</cellXfs>")
						n := 0
						formats = format.ReplaceAllStringFunc(formats, func(xf string) string {
							if n++; n%2 == 0 {
								return xf
							}
							return strings.TrimSuffix(xf, "/>") + `><protection hidden="1"/></xf>`
						})
						x = before + "<cellXfs" + formats + "</cellXfs>" + rest
					}
					files[part] = []byte(x)
				}
				twin, err := newBinaryTwin(files)
				if err != nil {
					t.Fatal(err)
				}
				if diff := sameForms(t, twin, xlsx.FontDir(t)); diff != "" {
					t.Error(diff)
				}
				without, _ := convertBook(t, packFiles(t, values), xlsx.FontDir(t))
				if with, says := convertBook(t, packFiles(t, twin.binary), xlsx.FontDir(t)); bytes.Equal(with, without) {
					t.Errorf("the .xlsb prints its values: %s", says)
				}
			})
		}
	}
}

var updateBinaryParts = flag.Bool("update-xlsb-parts", false, "rewrite the workbooks of the litho/xlsb corpus from those of litho/xlsx")

// TestConvert_BinaryParts checks that each workbook of the litho/xlsb corpus
// is the .xlsb of its namesake of litho/xlsx, and that both, as the
// repository holds them, make the same bytes and the same warnings.
func TestConvert_BinaryParts(t *testing.T) {
	t.Parallel()
	const corpus = "../../../../test/integration/corpus/litho/"
	dirs, err := os.ReadDir(corpus + "xlsb/parts")
	if err != nil {
		t.Fatal(err)
	}
	fonts := xlsx.FontDir(t)
	for _, d := range dirs {
		t.Run(d.Name(), func(t *testing.T) {
			t.Parallel()
			parts := filepath.Join(corpus, "xlsb/parts", d.Name())
			files := readParts(t, filepath.Join(corpus, "xlsx/parts", d.Name()))
			twin, err := newBinaryTwin(files)
			if err != nil {
				t.Fatal(err)
			}
			if *updateBinaryParts {
				writeParts(t, parts, twin.binary)
			}
			held := readParts(t, parts)
			if !maps.EqualFunc(held, twin.binary, bytes.Equal) {
				t.Errorf("%v are not those of the .xlsx, %v: -update-xlsb-parts writes them again", slices.Sorted(maps.Keys(held)), slices.Sorted(maps.Keys(twin.binary)))
			}
			twin.xml, twin.binary = files, held
			if diff := sameBook(t, twin, fonts); diff != "" {
				t.Error(diff)
			}
		})
	}
}

// writeParts replaces the directory dir by the parts of a package.
func writeParts(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestConvert_BinaryWorkbookInputLimit checks that the records of an .xlsb
// count against [models.Limits.MaxConvertInputBytes] as the XML of an .xlsx
// does, to the byte: the parts of both are all parsed here.
func TestConvert_BinaryWorkbookInputLimit(t *testing.T) {
	t.Parallel()
	twin, err := newBinaryTwin(readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/rich_text"))
	if err != nil {
		t.Fatal(err)
	}
	for form, files := range map[string]map[string][]byte{".xlsx": twin.xml, ".xlsb": twin.binary} {
		data := packFiles(t, files)
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		var parsed int64
		for _, f := range zr.File {
			parsed += int64(f.CompressedSize64) //nolint:gosec // a small part
		}
		for _, tc := range []struct {
			limit int64
			want  error
		}{{parsed, nil}, {parsed - 1, pdf.ErrConvertInputTooLarge}} {
			_, err := pdf.FromXLSX(bytes.NewReader(data), pdf.WithConvertFontDirs(xlsx.FontDir(t)),
				pdf.WithConvertLimits(models.Limits{MaxConvertInputBytes: tc.limit})).WriteTo(context.Background(), io.Discard)
			if !errors.Is(err, tc.want) {
				t.Errorf("an %s of %d bytes under a limit of %d: %v, want %v", form, parsed, tc.limit, err, tc.want)
			}
		}
	}
}

// TestConvert_BinaryCorpora is TestConvert_BinaryWorkbook over the workbooks
// that LITHO_XLSB_SOURCES names, a directory, with the fonts of the corpora.
// An .xlsb is read as it is and as the .xlsx of its trees. It writes to
// LITHO_XLSB_OUT, if set, both forms of each .xlsx, and of each .xlsb the
// .xlsx of its trees, on Letter where a sheet names no paper.
func TestConvert_BinaryCorpora(t *testing.T) {
	dir, out := os.Getenv("LITHO_XLSB_SOURCES"), os.Getenv("LITHO_XLSB_OUT")
	if dir == "" {
		t.Skip("LITHO_XLSB_SOURCES names no directory")
	}
	const fonts = "../../../../test/integration/testdata/fonts"
	same, all, texts, others := 0, 0, 0, 0
	write := func(name string, files map[string][]byte) {
		if out == "" {
			return
		}
		if err := os.WriteFile(filepath.Join(out, strings.ReplaceAll(name, "/", "_")), packFiles(t, files), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !slices.Contains([]string{".xlsb", ".xlsx", ".xlsm", ".xltx", ".xltm"}, strings.ToLower(filepath.Ext(p))) {
			return err
		}
		name, err := filepath.Rel(dir, p)
		if err != nil || strings.Contains(name, "hostile-") || strings.Contains(name, "stress") {
			return err
		}
		all++
		files, err := unpackFiles(p)
		if err != nil {
			t.Logf("%s: not read: %v", name, err)
			return nil
		}
		var left []string
		diff := ""
		if strings.EqualFold(filepath.Ext(p), ".xlsb") {
			derived, dropped, err := deriveBook(files, packFiles(t, files), true)
			if err != nil {
				t.Logf("%s: no .xlsx of its trees: %v", name, err)
				return nil
			}
			ext := ".xlsx"
			if slices.ContainsFunc(slices.Collect(maps.Keys(files)), func(s string) bool { return strings.HasSuffix(s, "vbaProject.bin") }) {
				ext = ".xlsm"
			}
			write(strings.TrimSuffix(name, filepath.Ext(name))+ext, derived)
			left = dropped
			for _, r := range recalculations {
				diff += sameDerived(t, files, fonts, pdf.WithFormulaRecalculation(r.when))
			}
		} else {
			twin, err := newBinaryTwin(files)
			if err != nil {
				t.Logf("%s: no pair: %v", name, err)
				return nil
			}
			write(name+".pair.xlsx", twin.xml)
			write(name+".pair.xlsb", twin.binary)
			left, diff = slices.Sorted(maps.Keys(twin.left)), sameForms(t, twin, fonts)+samePivots(t, twin)
			equal, differ, err := sameTexts(twin.binary, twin.xml, packFiles(t, twin.binary))
			if err != nil {
				t.Logf("%s: no formulas: %v", name, err)
			}
			for _, d := range differ {
				t.Logf("%s: formula at %s", name, d)
			}
			texts, others = texts+equal, others+len(differ)
		}
		if diff == "" {
			same++
			diff = "same"
		}
		t.Logf("%s: %s (without %s)", name, diff, strings.Join(left, "; "))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d of %d the same, and %d formulas of %d", same, all, texts, texts+others)
}
