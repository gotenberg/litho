package pdf

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// shapeFormats are the formats that draw OpenDocument shapes.
var shapeFormats = []testFormat{formatODG, formatODP, formatODS, formatODT}

// odfShapes returns a flat document of format f of n pages of 20 by 20 cm that
// hold shape each, whose graphic style s has the properties props, over the
// drawing styles styles.
func odfShapes(f testFormat, n int, styles, props, shape string) string {
	auto := pageLayout("P", "20cm", "20cm", "") +
		`<style:style style:name="s" style:family="graphic"><style:graphic-properties ` + props + `/></style:style>` +
		`<style:style style:name="br" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`
	master := `<style:master-page style:name="Standard" style:page-layout-name="P"/>`
	var kind, body string
	switch f {
	case formatODT:
		kind, body = "text", `<office:text>`+strings.Repeat(`<text:p text:style-name="br">`+shape+`</text:p>`, n)+`</office:text>`
	case formatODS:
		kind, body = "spreadsheet", `<office:spreadsheet>`+strings.Repeat(`<table:table><table:shapes>`+shape+`</table:shapes></table:table>`, n)+`</office:spreadsheet>`
	case formatODP:
		kind, body = "presentation", `<office:presentation>`+strings.Repeat(`<draw:page draw:master-page-name="Standard">`+shape+`</draw:page>`, n)+`</office:presentation>`
	default:
		kind, body = "graphics", `<office:drawing>`+strings.Repeat(`<draw:page draw:master-page-name="Standard">`+shape+`</draw:page>`, n)+`</office:drawing>`
	}
	return flatODFWithFonts(kind, "", styles, auto, master, body)
}

// hatchFill is a fill drawn in many lines, a drawing style and the graphic
// properties that use it.
var hatchFill = [2]string{`<draw:hatch draw:name="h" draw:style="triple" draw:distance="0.1cm"/>`, `draw:stroke="none" draw:fill="hatch" draw:fill-hatch-name="h"`}

// outlinesShape returns a custom shape of n outlines, each filled on its own,
// of the draw:type typ: LibreOffice paints most outlines of a quad-bevel
// lighter.
func outlinesShape(typ string, n int) string {
	return `<draw:custom-shape draw:style-name="s" text:anchor-type="as-char" svg:x="0cm" svg:y="0cm" svg:width="17cm" svg:height="17cm">` +
		`<draw:enhanced-geometry svg:viewBox="0 0 100 100" draw:type="` + typ + `" draw:enhanced-path="` + strings.Repeat("M 0 0 L 100 0 100 100 Z N ", n) + `"/></draw:custom-shape>`
}

// TestConvert_ShapePeakWithinTwiceTheBudget holds a shape of many outlines,
// each filled with hatch lines, and a line whose marker has many points to the
// bound of [TestConvert_RefusedPeakWithinTwiceTheBudget].
func TestConvert_ShapePeakWithinTwiceTheBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	dir := convertFontDir(t)
	const budget = 16 << 20
	many := outlinesShape("", 2000)
	marker := `<draw:marker draw:name="m" svg:viewBox="0 0 9 9" svg:d="M0 0v9h1` + strings.Repeat(" 1", 700_000) + `"/>`
	for name, tc := range map[string]struct{ styles, props, shape string }{
		"hatch lines":    {hatchFill[0], hatchFill[1], many},
		"marker outline": {marker, `draw:marker-end="m"`, `<draw:line draw:style-name="s" text:anchor-type="as-char" svg:x1="0cm" svg:y1="0cm" svg:x2="17cm" svg:y2="0cm"/>`},
	} {
		for _, f := range shapeFormats {
			src := odfShapes(f, 1, tc.styles, tc.props, tc.shape)
			var err error
			grown := heapGrowth(func() {
				_, err = fromFormat(f, strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: budget})).WriteTo(context.Background(), io.Discard)
			})
			if !errors.Is(err, ErrConvertInputTooLarge) || !strings.Contains(err.Error(), "MaxConvertMemoryBytes") {
				t.Errorf("%s in %s: %v, want ErrConvertInputTooLarge and the limit's name", name, f, err)
			}
			if bound := uint64(2*budget + 3*len(src) + 16<<20); grown > bound {
				t.Errorf("%s in %s: the heap grew %d MiB under a budget of %d MiB, past %d MiB", name, f, grown>>20, budget>>20, bound>>20)
			}
		}
	}
}

// TestConvert_ShapesLeaveTheBudgetWithTheirPage checks that the hatch lines of
// a page are given back once it is written: pages that hold far more than the
// budget together, and less each, convert. A text document is laid out whole
// before its first page is written.
func TestConvert_ShapesLeaveTheBudgetWithTheirPage(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	const pages = 240
	shape := func(y int) string {
		return `<draw:rect draw:style-name="s" svg:x="0cm" svg:y="` + strconv.Itoa(y) + `cm" svg:width="17cm" svg:height="17cm"/>`
	}
	var column strings.Builder
	for i := range pages {
		column.WriteString(shape(20 * i))
	}
	for name, fill := range map[string][2]string{"hatch lines": hatchFill} {
		for _, f := range []testFormat{formatODG, formatODP, formatODS} {
			src := odfShapes(f, pages, fill[0], fill[1], shape(0))
			if f == formatODS {
				src = odfShapes(f, 1, fill[0], fill[1], column.String())
			}
			rep, err := fromFormat(f, strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 10 << 20})).WriteTo(context.Background(), io.Discard)
			if err != nil || rep.Pages < pages {
				t.Errorf("%s in %s: %v, %+v, want %d pages or more", name, f, err, rep, pages)
			}
		}
	}
}
