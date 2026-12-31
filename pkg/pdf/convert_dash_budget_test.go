package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// dashLines is the count of lines of a document of
// [TestConvert_LinesShareTheirDashes]: an array each would hold 480 MB.
const dashLines = 1500

// TestConvert_LinesShareTheirDashes checks that the lines of every reader take
// their dash arrays from one [shape.Dashes]. A small document draws many lines
// of one dash of 40,000 numbers. The lines hold one array, so that the page
// that draws them passes the memory budget and not their dashes, and the heap
// stays within the bound of [TestConvert_RefusedPeakWithinTwiceTheBudget].
func TestConvert_LinesShareTheirDashes(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	dir := convertFontDir(t)
	const budget = 64 << 20
	rect := `<draw:rect draw:style-name="s" text:anchor-type="paragraph" svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="5cm"/>`
	measure := `<draw:measure draw:style-name="s" text:anchor-type="paragraph" svg:x1="2cm" svg:y1="5cm" svg:x2="8cm" svg:y2="5cm"/>`
	for _, tt := range []struct {
		name   string
		format testFormat
		src    string
	}{
		{"odp shapes", formatODP, dashedODF(formatODP, rect)},
		{"odp dimension lines", formatODP, dashedODF(formatODP, measure)},
		{"ods shapes", formatODS, dashedODF(formatODS, rect)},
		{"ods dimension lines", formatODS, dashedODF(formatODS, measure)},
		{"odt dimension lines", formatODT, dashedODF(formatODT, measure)},
	} {
		var err error
		grown := heapGrowth(func() {
			_, err = fromFormat(tt.format, strings.NewReader(tt.src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: budget})).WriteTo(context.Background(), io.Discard)
		})
		t.Logf("%s: the heap grew %d MiB", tt.name, grown>>20)
		if !errors.Is(err, ErrConvertInputTooLarge) || !strings.Contains(err.Error(), "MaxConvertMemoryBytes") {
			t.Errorf("%s: %v, want ErrConvertInputTooLarge and the limit's name", tt.name, err)
		} else if strings.Contains(err.Error(), "line dashes") {
			t.Errorf("%s: %v: the lines have an array each", tt.name, err)
		}
		if bound := uint64(2*budget + 3*len(tt.src) + 16<<20); grown > bound {
			t.Errorf("%s: the heap grew %d MiB under a budget of %d MiB, past %d MiB", tt.name, grown>>20, budget>>20, bound>>20)
		}
	}
}

// dashedODF returns a flat document of format f that repeats the drawing
// object [dashLines] times on one page, its style s a line of a dash of 10,000
// dots of each length.
func dashedODF(f testFormat, object string) string {
	const (
		dash   = `<draw:stroke-dash draw:name="d" draw:style="rect" draw:dots1="10000" draw:dots1-length="0.1cm" draw:dots2="10000" draw:dots2-length="0.2cm" draw:distance="0.1cm"/>`
		master = `<style:master-page style:name="Standard" style:page-layout-name="P"/>`
	)
	auto := pageLayout("P", "20cm", "20cm", "") +
		`<style:style style:name="s" style:family="graphic"><style:graphic-properties draw:fill="none" draw:stroke="dash" draw:stroke-dash="d" svg:stroke-width="0.05cm"/></style:style>`
	objects := strings.Repeat(object, dashLines)
	kind, body := "presentation", `<draw:page draw:master-page-name="Standard">`+objects+`</draw:page>`
	switch f {
	case formatODT:
		kind, body = "text", `<text:p>`+objects+`</text:p>`
	case formatODS:
		kind, body = "spreadsheet", `<table:table><table:shapes>`+objects+`</table:shapes></table:table>`
	}
	return flatODFWithFonts(kind, "", dash, auto, master, fmt.Sprintf(`<office:%s>%s</office:%[1]s>`, kind, body))
}
