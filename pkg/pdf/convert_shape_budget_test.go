package pdf

import (
	"context"
	"errors"
	"io"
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

// TestConvert_ShapePeakWithinTwiceTheBudget holds a line whose marker has many
// points to the bound of [TestConvert_RefusedPeakWithinTwiceTheBudget].
func TestConvert_ShapePeakWithinTwiceTheBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	dir := convertFontDir(t)
	const budget = 16 << 20
	marker := `<draw:marker draw:name="m" svg:viewBox="0 0 9 9" svg:d="M0 0v9h1` + strings.Repeat(" 1", 700_000) + `"/>`
	for name, tc := range map[string]struct{ styles, props, shape string }{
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
