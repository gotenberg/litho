package xlsx

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/xlsb"
)

// FontDir returns the directory of the test face.
func FontDir(t testing.TB) string {
	testFonts(t)
	return sharedFontsDir
}

// NamedStyles returns the styles the differential formats of the workbook
// data set, and what its table styles make of them.
func NamedStyles(t testing.TB, data []byte) (formats []*sheet.Style, tables any) {
	t.Helper()
	ctx := context.Background()
	pkg, err := ooxml.Open(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	pkg.ReadBinary(xlsb.NewWorkbook(pkg).Reader())
	r := &reader{ctx: ctx, pkg: pkg, fonts: testFonts(t), warned: map[string]bool{}}
	main, err := pkg.MainPart(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.readTheme(main); err != nil {
		t.Fatal(err)
	}
	if err := r.readStyles(main); err != nil {
		t.Fatal(err)
	}
	for id := range r.styles.dxfs {
		formats = append(formats, r.dxfStyle(id))
	}
	return formats, r.styles.tables
}

// Pivots returns the pivot tables of the workbook data by their sheets, with
// the sheets restored from the records of a cache, or why it is not read.
func Pivots(t testing.TB, data []byte) (pivots map[string][]sheet.Pivot, restored map[string][]sheet.Row, err error) {
	t.Helper()
	doc, _, err := load(context.Background(), bytes.NewReader(data), testFonts(t), office.Options{})
	if err != nil {
		return nil, nil, err
	}
	pivots, restored = map[string][]sheet.Pivot{}, map[string][]sheet.Row{}
	for _, sh := range doc.Sheets {
		if len(sh.Pivots) > 0 {
			pivots[sh.Name] = sh.Pivots
		}
		if strings.HasPrefix(sh.Name, "DPCache_") {
			restored[sh.Name] = sh.Rows
		}
	}
	return pivots, restored, nil
}
