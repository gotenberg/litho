package flatten

import (
	"bytes"
	"fmt"
	"image"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/models"
)

// bandsPage is a 100-point page whose text a transparent square drawn after
// it covers in part, so flattening draws the page three times: composited,
// whole and its text alone. At 300 dpi it is 417 pixels a side, 173,889.
var bandsPage = fixture{
	page: "/Group << /S /Transparency /CS /DeviceRGB >>",
	content: "0 0 1 rg 0 0 100 100 re f BT /F1 24 Tf 5 40 Td (Hidden) Tj ET " +
		"q /GS1 gs 1 0 0 rg 0 30 100 70 re f Q BT /F1 12 Tf 10 10 Td (Shown) Tj ET",
}

// TestFlattenDrawsPastTheBudgetInBands checks that a page whose renderings
// pass the render pixel budget together, though one fits, is composited in
// bands of rows at the resolution asked for, and draws as the page
// composited whole does.
func TestFlattenDrawsPastTheBudgetInBands(t *testing.T) {
	t.Parallel()
	data := bandsPage.bytes()
	whole, wholeReport := flattenBytes(t, data, Options{})
	// The page fits; it and the page drawn whole, 347,778 pixels, do not.
	banded, report := flattenBytesUnder(t, data, Options{}, models.Limits{MaxRenderPixels: 300_000})
	if len(report.Pages) != 1 || len(wholeReport.Pages) != 1 {
		t.Fatalf("reports %+v, %+v", report.Pages, wholeReport.Pages)
	}
	pr, wr := report.Pages[0], wholeReport.Pages[0]
	if wr.Bands != 0 {
		t.Errorf("under the default budget the page is drawn in %d bands, want whole", wr.Bands)
	}
	// 300,000 / (2 × 417) = 359 rows a band at most, of 417.
	if pr.Bands != 2 || pr.DPI != DefaultDPI {
		t.Errorf("page drawn in %d bands at %v dpi, want 2 at %v", pr.Bands, pr.DPI, DefaultDPI)
	}
	if pr.TextUnderTransparency != wr.TextUnderTransparency || pr.Composites != wr.Composites {
		t.Errorf("banded report %+v, whole %+v", pr, wr)
	}
	for _, dpi := range []float64{72, 150} {
		if d := differing(renderAt(t, whole, dpi), renderAt(t, banded, dpi), 2); d > 0 {
			t.Errorf("at %v dpi %.3f%% of the pixels differ from the page composited whole", dpi, 100*d)
		}
	}
	if a, b := pageText(t, data), pageText(t, banded); a != b {
		t.Errorf("text %q, want %q", b, a)
	}
	assertOpaque(t, banded)
}

// TestFlattenDrawsLargePagesInBands checks that a page past the size of a band
// is composited in bands under the default budget too, and draws as its source
// does.
func TestFlattenDrawsLargePagesInBands(t *testing.T) {
	t.Parallel()
	// 1,800 pixels a side at 300 dpi, 3.2 million, past the 2.6 a band holds.
	data := pagePDF(432, "/ExtGState << /H << /ca 0.5 >> >>",
		"0 0 1 rg 48 48 288 288 re f /H gs 1 0 0 rg 96 24 72 336 re f 0 1 0 rg 24 144 336 96 re f")
	out, report := flattenBytes(t, data, Options{})
	if len(report.Pages) != 1 {
		t.Fatalf("report %+v", report.Pages)
	}
	if pr := report.Pages[0]; pr.Bands != 2 || pr.DPI != DefaultDPI {
		t.Errorf("page drawn in %d bands at %v dpi, want 2 at %v", pr.Bands, pr.DPI, DefaultDPI)
	}
	// Every edge falls between two pixels at 75 dpi.
	if d := differing(renderAt(t, data, 75), renderAt(t, out, 75), 8); d > 0 {
		t.Errorf("%.3f%% of the pixels differ from the source", 100*d)
	}
	assertOpaque(t, out)
}

// TestFlattenBandsAreDeterministic checks that a page drawn in bands gives
// the same bytes on every run.
func TestFlattenBandsAreDeterministic(t *testing.T) {
	t.Parallel()
	data := bandsPage.bytes()
	lim := models.Limits{MaxRenderPixels: 300_000}
	first, _ := flattenBytesUnder(t, data, Options{}, lim)
	for range 3 {
		if again, _ := flattenBytesUnder(t, data, Options{}, lim); !bytes.Equal(first, again) {
			t.Fatal("flattening in bands gave different bytes")
		}
	}
}

// twoBands is a render pixel budget one rendering of a 100-point page fits at
// 72 dpi, and two do not: the page is drawn in two bands.
var twoBands = models.Limits{MaxRenderPixels: 12_000}

// TestFlattenReadsThePageOnceForItsBands pins that the bands of a page share
// its parsed content: a page of many more operations takes two more readings
// to flatten, the one its regions are found on and the renderings', however
// many bands it is drawn in.
func TestFlattenReadsThePageOnceForItsBands(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector allocates more")
	}
	const operations = 200_000
	flatten := func(content string) uint64 {
		f := bandsPage
		f.content = content + f.content
		doc, pg := open(t, f.bytes(), document.WithLimits(twoBands))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		report, err := Document(t.Context(), writer.NewObjAllocator(doc.HighestObjectNumber(t.Context())), doc, []*document.Page{pg}, Options{DPI: 72})
		runtime.ReadMemStats(&after)
		if err != nil || len(report.Pages) != 1 || report.Pages[0].Bands != 2 {
			t.Fatalf("report %+v, error %v, want a page drawn in 2 bands", report, err)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	flatten("")
	short := flatten("")
	per := (flatten(strings.Repeat("q Q ", operations/2)) - short) / operations
	if per > 400 {
		t.Errorf("%d bytes for each more operation, want 400 at most", per)
	} else {
		t.Logf("%d bytes for each more operation", per)
	}
}

// TestFlattenListsTheGlyphPixelsOnce pins that the glyph pixels whose class a
// flattening asks for are listed at their count: text of many more of them
// takes no list grown and copied on its way there.
func TestFlattenListsTheGlyphPixelsOnce(t *testing.T) {
	flatten := func(size int) uint64 {
		f := bandsPage
		f.content = fmt.Sprintf("BT /F1 %d Tf 0 10 Td (MM) Tj ET q /GS1 gs 1 0 0 rg 0 0 100 100 re f Q", size)
		doc, pg := open(t, f.bytes())
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		report, err := Document(t.Context(), writer.NewObjAllocator(doc.HighestObjectNumber(t.Context())), doc, []*document.Page{pg}, Options{DPI: 600})
		runtime.ReadMemStats(&after)
		if err != nil || len(report.Pages) != 1 || report.Pages[0].TextUnderTransparency != 1 {
			t.Fatalf("report %+v, error %v, want one text unit under transparency", report, err)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	flatten(1)
	more := int64(flatten(100)) - int64(flatten(1))
	// A list grown by append takes 114 million.
	if more > 50e6 {
		t.Errorf("%d more bytes for text of many more glyph pixels, want 50 million at most", more)
	} else {
		t.Logf("%d more bytes for text of many more glyph pixels", more)
	}
}

// TestFlattenDrawsAFormSharedWithThePageBefore flattens in one run two pages,
// each composited in bands, that paint one form showing text, which the run
// replaces by its text: each draws as it does when it is flattened alone.
func TestFlattenDrawsAFormSharedWithThePageBefore(t *testing.T) {
	t.Parallel()
	const dict = "<< /Type /Page /Parent 2 0 R /Contents %d 0 R /MediaBox [0 0 100 100] /Resources << /ExtGState << /GS1 << /ca 0.5 >> >> /XObject << /Fm 7 0 R >> >> >>"
	const text = "/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >>"
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		fmt.Sprintf(dict, 5),
		fmt.Sprintf(dict, 6),
		stream("", "0 0 1 rg 10 10 60 60 re f /Fm Do /GS1 gs 1 0 0 rg 0 30 100 50 re f"),
		stream("", "0 1 0 rg 30 30 60 60 re f /Fm Do /GS1 gs 0 0 0 rg 50 0 30 100 re f"),
		stream(text, "1 0 1 rg 20 20 30 30 re f BT /F1 24 Tf 5 40 Td (Form) Tj ET"),
	})
	// flattened draws the pages which selects, in its order, once they are
	// flattened in one run.
	flattened := func(which ...int) []*image.NRGBA {
		doc, _ := open(t, data, document.WithLimits(twoBands))
		catalog, err := document.ResolveCatalog(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		all, err := document.ResolvePages(t.Context(), doc, catalog)
		if err != nil {
			t.Fatal(err)
		}
		pages := make([]*document.Page, len(which))
		for i, n := range which {
			pages[i] = all[n]
		}
		alloc := writer.NewObjAllocator(doc.HighestObjectNumber(t.Context()))
		report, err := Document(t.Context(), alloc, doc, pages, Options{DPI: 72})
		if err != nil || len(report.Pages) != len(pages) {
			t.Fatalf("report %+v, error %v", report, err)
		}
		after := doc.ForkStaged(alloc.Pending())
		out := make([]*image.NRGBA, len(pages))
		for i, pg := range pages {
			if report.Pages[i].Bands != 2 {
				t.Errorf("page %d drawn in %d bands, want 2", which[i]+1, report.Pages[i].Bands)
			}
			edited, err := after.Resolve(t.Context(), pg.Ref)
			if err != nil {
				t.Fatal(err)
			}
			flat := *pg
			flat.Dict = edited.(ast.PdfDict)
			flat.DrawResources = flat.Dict["Resources"].(ast.PdfDict)
			out[i] = drawn(t, after, &flat)
		}
		return out
	}
	alone := []*image.NRGBA{flattened(0)[0], flattened(1)[0]}
	if differing(alone[0], alone[1], 8) < 0.2 {
		t.Fatal("the two pages draw alike")
	}
	for _, order := range [][]int{{0, 1}, {1, 0}} {
		for i, got := range flattened(order...) {
			if d := differing(alone[order[i]], got, 0); d > 0 {
				t.Errorf("pages %v: %.2f%% of the pixels of page %d differ from it flattened alone", order, 100*d, order[i]+1)
			}
		}
	}
}

// drawn draws pg of doc at 72 dpi over white.
func drawn(t *testing.T, doc *document.Document, pg *document.Page) *image.NRGBA {
	t.Helper()
	c, _, err := page.Render(t.Context(), doc, pg, page.Options{DPI: 72, Background: [4]float32{1, 1, 1, 1}})
	if err != nil {
		t.Fatal(err)
	}
	return c.Image()
}

// TestFlattenLowersTheResolutionPastTheBudget checks that a page whose
// renderings do not fit a row of it at the resolution asked for is
// composited at a lower one, which its report gives.
func TestFlattenLowersTheResolutionPastTheBudget(t *testing.T) {
	t.Parallel()
	data := bandsPage.bytes()
	// The page at 300 dpi, 173,889 pixels, passes 100,000: it is scaled to
	// the budget, about 227 dpi, and drawn in bands there.
	out, report := flattenBytesUnder(t, data, Options{}, models.Limits{MaxRenderPixels: 100_000})
	if len(report.Pages) != 1 {
		t.Fatalf("report %+v", report.Pages)
	}
	if pr := report.Pages[0]; pr.DPI >= DefaultDPI || pr.DPI < minRetryDPI || pr.Bands == 0 {
		t.Errorf("page composited at %v dpi in %d bands, want below %v, at least %v, in bands", pr.DPI, pr.Bands, DefaultDPI, minRetryDPI)
	}
	if d := differing(renderAt(t, data, 72), renderAt(t, out, 72), 8); d > 0.01 {
		t.Errorf("%.2f%% of the pixels differ at 72 dpi", 100*d)
	}
	assertOpaque(t, out)
}

// TestFitsFewerPixels checks that a composite past the pixel budget is tried again
// at a lower resolution, and one whose content takes too much work is not.
func TestFitsFewerPixels(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"stopped":         {fmt.Errorf("compositing: %w", page.ErrStopped), true},
		"too many pixels": {limits.Raisable("MaxRenderPixels", page.ErrTooLarge), true},
		"too much work":   {limits.Raisable("MaxRenderPixels", page.ErrTooMuchWork), false},
		"another limit":   {limits.Raisable("MaxImagePixels", page.ErrTooLarge), false},
	} {
		if got := fitsFewerPixels(tc.err); got != tc.want {
			t.Errorf("%s: fitsFewerPixels() = %t, want %t", name, got, tc.want)
		}
	}
}
