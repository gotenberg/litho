package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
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

// ringFill and hatchFill are fills drawn in many rings and lines, each a
// drawing style and the graphic properties that use it.
var (
	ringFill  = [2]string{`<draw:gradient draw:name="g" draw:style="ellipsoid" draw:start-color="#ff0000" draw:end-color="#0000ff"/>`, `draw:stroke="none" draw:fill="gradient" draw:fill-gradient-name="g"`}
	hatchFill = [2]string{`<draw:hatch draw:name="h" draw:style="triple" draw:distance="0.1cm"/>`, `draw:stroke="none" draw:fill="hatch" draw:fill-hatch-name="h"`}
)

// manyStops returns a gradient g of the draw:style style and of n stops of
// random colors, and a linear opacity gradient o of as many opacities.
func manyStops(style string, n int) string {
	r := rand.New(rand.NewPCG(1, 2))
	var g, o strings.Builder
	for i := range n {
		at := float64(i) / float64(n-1)
		fmt.Fprintf(&g, `<loext:gradient-stop svg:offset="%.5f" loext:color-value="#%06x"/>`, at, r.IntN(1<<24))
		fmt.Fprintf(&o, `<loext:opacity-stop svg:offset="%.5f" svg:stop-opacity="%.3f"/>`, at, r.Float64())
	}
	const ns = ` xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0">`
	return `<draw:gradient draw:name="g" draw:style="` + style + `"` + ns + g.String() + `</draw:gradient><draw:opacity draw:name="o" draw:style="linear"` + ns + o.String() + `</draw:opacity>`
}

// TestConvert_ShapesShareTheStopsOfAGradient fills many shapes, and the many
// outlines of one, with a gradient of more stops than a shading holds, under a
// budget that a list of them for each would pass.
func TestConvert_ShapesShareTheStopsOfAGradient(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	dir := convertFontDir(t)
	const n, budget = 1200, 64 << 20
	styles := manyStops("linear", 4000)
	for name, shape := range map[string]string{
		"shapes":   strings.Repeat(`<draw:rect draw:style-name="s" text:anchor-type="paragraph" svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="5cm"/>`, n),
		"outlines": outlinesShape("", n),
	} {
		for _, f := range shapeFormats {
			src := odfShapes(f, 1, styles, `draw:stroke="none" draw:fill="gradient" draw:fill-gradient-name="g"`, shape)
			var rep *models.ConvertReport
			var err error
			grown := heapGrowth(func() {
				rep, err = fromFormat(f, strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: budget})).WriteTo(context.Background(), io.Discard)
			})
			if err != nil {
				t.Errorf("%s in %s: %v", name, f, err)
				continue
			}
			t.Logf("%s in %s: the heap grew %d MiB", name, f, grown>>20)
			// A list for each of the n would alone hold 47 MiB.
			if bound := uint64(45 << 20); grown > bound {
				t.Errorf("%s in %s: the heap grew %d MiB, past %d MiB", name, f, grown>>20, bound>>20)
			}
			if !slices.ContainsFunc(rep.Warnings, func(w models.ConvertWarning) bool { return w.Message == typeset.SampledStops }) {
				t.Errorf("%s in %s: warnings %v, want the one of a gradient of sampled stops", name, f, rep.Warnings)
			}
		}
	}
}

// outlinesShape returns a custom shape of n outlines, each filled on its own,
// of the draw:type typ: LibreOffice paints most outlines of a quad-bevel
// lighter.
func outlinesShape(typ string, n int) string {
	return `<draw:custom-shape draw:style-name="s" text:anchor-type="as-char" svg:x="0cm" svg:y="0cm" svg:width="17cm" svg:height="17cm">` +
		`<draw:enhanced-geometry svg:viewBox="0 0 100 100" draw:type="` + typ + `" draw:enhanced-path="` + strings.Repeat("M 0 0 L 100 0 100 100 Z N ", n) + `"/></draw:custom-shape>`
}

// TestConvert_ShapePeakWithinTwiceTheBudget holds a shape of many outlines,
// each filled with hatch lines or a gradient that fades or is shaded,
// one of many arcs, and a line whose marker has many points to the bound of
// [TestConvert_RefusedPeakWithinTwiceTheBudget].
func TestConvert_ShapePeakWithinTwiceTheBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	dir := convertFontDir(t)
	const budget = 16 << 20
	many, stops := outlinesShape("", 2000), manyStops("linear", 1000)
	marker := `<draw:marker draw:name="m" svg:viewBox="0 0 9 9" svg:d="M0 0v9h1` + strings.Repeat(" 1", 700_000) + `"/>`
	arcs := strings.Replace(outlinesShape("", 1), "M 0 0 L 100 0 100 100 Z N ", strings.Repeat("T 4 4 4 4 0 360 ", 80_000), 1)
	shortMarker := `<draw:marker draw:name="m" svg:viewBox="0 0 9 9" svg:d="M0 0v9h1` + strings.Repeat(" 1", 1000) + `"/>`
	for name, tc := range map[string]struct{ styles, props, shape string }{
		"arcs":           {"", `draw:fill="none"`, arcs},
		"hatch lines":    {hatchFill[0], hatchFill[1], many},
		"faded stops":    {stops, `draw:stroke="none" draw:fill="gradient" draw:fill-gradient-name="g" draw:opacity-name="o"`, many},
		"shaded stops":   {stops, `draw:stroke="none" draw:fill="gradient" draw:fill-gradient-name="g"`, outlinesShape("quad-bevel", 2000)},
		"line ends":      {shortMarker, `draw:marker-start="m" draw:marker-end="m"`, strings.Replace(outlinesShape("", 1), " Z N ", strings.Repeat(" N M 0 0 L 100 0", 1000), 1)},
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

// TestConvert_OutlinesShareTheirRings checks that the outlines of a shape with
// a square or an ellipsoid gradient share its rings, in memory and in the file.
func TestConvert_OutlinesShareTheirRings(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	outlines := 2000
	if raceEnabled {
		outlines = 100
	}
	for _, styles := range []string{ringFill[0], manyStops("square", 1000)} {
		for _, f := range shapeFormats {
			src := odfShapes(f, 1, styles, ringFill[1], outlinesShape("", outlines))
			var out bytes.Buffer
			_, err := fromFormat(f, strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 16 << 20})).WriteTo(context.Background(), &out)
			if err != nil || out.Len() > 1<<20 {
				t.Errorf("%s: %d bytes, %v, want under a megabyte", f, out.Len(), err)
			}
		}
	}
}

// TestConvert_ShapesOfManySizesShareTheirRings fills shapes at places and of
// sizes of their own with one ellipsoid gradient, on one page: the file holds
// the rings of a few proportions, not those of each shape.
func TestConvert_ShapesOfManySizesShareTheirRings(t *testing.T) {
	if raceEnabled {
		t.Skip("the other cases draw the same rings under the race detector")
	}
	t.Parallel()
	const n = 3000
	r := rand.New(rand.NewPCG(1, 2))
	var body strings.Builder
	for range n {
		fmt.Fprintf(&body, `<draw:rect draw:style-name="s" svg:x="%.3fcm" svg:y="%.3fcm" svg:width="%.3fcm" svg:height="%.3fcm"/>`, 9*r.Float64(), 9*r.Float64(), 0.5+8*r.Float64(), 0.5+8*r.Float64())
	}
	src := odfShapes(formatODG, 1, ringFill[0], ringFill[1], body.String())
	var out countingWriter
	if _, err := FromODG(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 16 << 20})).WriteTo(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	// A cell for each would take 40 MB.
	if out.n > 10<<20 {
		t.Errorf("%d bytes for %d shapes, want the rings of a few proportions", out.n, n)
	}
}

// TestConvert_PagesShareTheirEllipses checks that two pages whose shapes fade
// in the same colors, each by a gradient of its own, hold one form of rings,
// and two that fade in different ones two.
func TestConvert_PagesShareTheirEllipses(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	for end, want := range map[string]int{"#0000ff": 1, "#00ff00": 2} {
		styles := ringFill[0] + strings.NewReplacer(`"g"`, `"g2"`, "#0000ff", end).Replace(ringFill[0]) +
			`<style:style style:name="s2" style:family="graphic"><style:graphic-properties ` + strings.Replace(ringFill[1], `"g"`, `"g2"`, 1) + `/></style:style>`
		for _, f := range shapeFormats {
			src := odfShapes(f, 2, styles, ringFill[1], `<draw:rect draw:style-name="s" svg:x="0cm" svg:y="0cm" svg:width="5cm" svg:height="5cm"/>`)
			second := strings.LastIndex(src, `draw:style-name="s"`)
			src = src[:second] + strings.Replace(src[second:], `"s"`, `"s2"`, 1)
			var out bytes.Buffer
			rep, err := fromFormat(f, strings.NewReader(src), WithConvertFontDirs(dir)).WriteTo(context.Background(), &out)
			if err != nil || rep.Pages < 2 {
				t.Errorf("%s: %+v, %v, want two pages", f, rep, err)
			}
			if n := bytes.Count(out.Bytes(), []byte("/Subtype /Form")); n != want {
				t.Errorf("%s, to %s: %d forms, want %d", f, end, n, want)
			}
		}
	}
}

// TestConvert_ShapesLeaveTheBudgetWithTheirPage checks that the rings, the
// hatch lines and the outlines of a page are given back once it is written:
// pages that hold far more than the budget together, and less each, convert,
// and so does one outline of a sheet that lies on all of them. A text
// document is laid out whole before its first page is written.
func TestConvert_ShapesLeaveTheBudgetWithTheirPage(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	pages, points := 240, 5000
	if raceEnabled {
		// Fewer pages show the detector as much.
		pages, points = 12, 250
	}
	shape := func(y int) string {
		return `<draw:rect draw:style-name="s" svg:x="0cm" svg:y="` + strconv.Itoa(y) + `cm" svg:width="17cm" svg:height="17cm"/>`
	}
	var column strings.Builder
	for i := range pages {
		column.WriteString(shape(20 * i))
	}
	outline := `<draw:polygon draw:style-name="s" svg:x="0cm" svg:y="0cm" svg:width="17cm" svg:height="500cm" svg:viewBox="0 0 100 4000" draw:points="0,0` + strings.Repeat(" 100,1000 0,4000", points) + `"/>`
	rep, err := FromODS(strings.NewReader(odfShapes(formatODS, 1, "", `draw:stroke="solid" draw:fill="solid"`, outline)), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 10 << 20})).WriteTo(context.Background(), io.Discard)
	if err != nil || rep.Pages < 25 {
		t.Errorf("an outline over every page: %v, %+v, want 25 pages or more", err, rep)
	}
	for name, fill := range map[string][2]string{"rings": ringFill, "hatch lines": hatchFill} {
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

// backgroundPages returns a flat text document of n pages in each of layouts
// page styles, painted with the fill fill.
func backgroundPages(fill [2]string, layouts, n int) string {
	var auto, master, body strings.Builder
	for i := range layouts {
		s := strconv.Itoa(i)
		auto.WriteString(pageLayout("L"+s, "20cm", "20cm", " "+fill[1]))
		auto.WriteString(`<style:style style:name="p` + s + `" style:family="paragraph" style:master-page-name="M` + s + `"/>`)
		master.WriteString(`<style:master-page style:name="M` + s + `" style:page-layout-name="L` + s + `"/>`)
		body.WriteString(`<text:p text:style-name="p` + s + `"/>` + strings.Repeat(`<text:p text:style-name="br"/>`, n-1))
	}
	auto.WriteString(`<style:style style:name="br" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`)
	return flatODFWithFonts("text", "", fill[0], auto.String(), master.String(), `<office:text>`+body.String()+`</office:text>`)
}

// TestConvert_PagesShareTheirBackground paints many pages of a text document
// with one page background of many rings or lines, under a budget that one for
// each page would pass: the pages are held together until the last is laid out.
// Many page styles of a hatch each are held to the budget.
func TestConvert_PagesShareTheirBackground(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	dir := convertFontDir(t)
	const budget = 16 << 20
	convert := func(src string) (grown uint64, rep *models.ConvertReport, err error) {
		grown = heapGrowth(func() {
			rep, err = FromODT(strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: budget})).WriteTo(context.Background(), io.Discard)
		})
		return grown, rep, err
	}
	for name, fill := range map[string][2]string{"rings": ringFill, "square rings": {manyStops("square", 1000), ringFill[1]}, "hatch lines": hatchFill} {
		grown, rep, err := convert(backgroundPages(fill, 1, 400))
		if err != nil || rep.Pages != 400 {
			t.Errorf("%s: %v, %+v, want 400 pages", name, err, rep)
		}
		if bound := uint64(budget); grown > bound {
			t.Errorf("%s: the heap grew %d MiB, past %d MiB", name, grown>>20, bound>>20)
		}
		if name != "hatch lines" {
			continue
		}
		src := backgroundPages(fill, 400, 1)
		grown, _, err = convert(src)
		if !errors.Is(err, ErrConvertInputTooLarge) || !strings.Contains(err.Error(), "MaxConvertMemoryBytes") {
			t.Errorf("%s of many page styles: %v, want ErrConvertInputTooLarge and the limit's name", name, err)
		}
		if bound := uint64(2*budget + 3*len(src) + 16<<20); grown > bound {
			t.Errorf("%s of many page styles: the heap grew %d MiB, past %d MiB", name, grown>>20, bound>>20)
		}
		t.Logf("%s: %d MiB", name, grown>>20)
	}
}
