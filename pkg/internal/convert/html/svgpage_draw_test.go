package html

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// drawSVGPage draws the first page of src, w by h pixels.
func drawSVGPage(t *testing.T, src string, w, h float64) image.Image {
	t.Helper()
	return drawSVGPageWith(t, src, w, h, Options{})
}

// drawSVGPageWith is [drawSVGPage] with the options o but for the page's size.
func drawSVGPageWith(t *testing.T, src string, w, h float64, o Options) image.Image {
	t.Helper()
	o.PageWidth, o.PageHeight = w*0.75, h*0.75
	doc := conv(t, src, o)
	var b bytes.Buffer
	if err := typeset.Write(context.Background(), doc, &b, typeset.Options{}); err != nil {
		t.Fatal(err)
	}
	if RenderPDF == nil {
		t.Fatal("no PDF renderer installed")
	}
	img, err := RenderPDF(b.Bytes(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// paintedAt names the colour of img at (x, y): one of the colours the tests
// below draw in.
func paintedAt(img image.Image, x, y int) string {
	c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	for name, want := range map[string]color.NRGBA{
		"white": {R: 255, G: 255, B: 255, A: 255}, "lime": {G: 255, A: 255}, "red": {R: 255, A: 255}, "blue": {B: 255, A: 255}, "black": {A: 255},
	} {
		if absDiff(c.R, want.R) <= 3 && absDiff(c.G, want.G) <= 3 && absDiff(c.B, want.B) <= 3 {
			return name
		}
	}
	return fmt.Sprint(c)
}

// TestDraw_InlineSVGStyledAsHTML draws an inline SVG of 20 by 20 pixels whose
// rect covers it, styled by the document around it.
func TestDraw_InlineSVGStyledAsHTML(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ css, div, svg, rect, want string }{
		"variable of the root":         {":root{--c:lime} rect{fill:var(--c)}", "", "", "", "lime"},
		"variable in an attribute":     {":root{--c:lime}", "", "", `fill="var(--c)"`, "lime"},
		"variable of a container":      {".b{--c:lime} rect{fill:var(--c)}", "", "", "", "lime"},
		"no variable":                  {"rect{fill:var(--c)}", "", "", "", "black"},
		"media":                        {"@media print{rect{fill:lime}} @media screen{rect{fill:red}}", "", "", "", "lime"},
		"layers":                       {"@layer a,b;@layer b{rect{fill:lime}} @layer a{rect{fill:red}}", "", "", "", "lime"},
		"supports":                     {"@supports (stroke-width:1px){rect{fill:lime}}", "", "", "", "lime"},
		"nesting":                      {".b{fill:red; & rect{fill:lime}}", "", "", "", "lime"},
		"fill of a container":          {"", `style="fill:lime"`, "", "", "lime"},
		"fill of a container's rule":   {".b{fill:lime}", "", "", "", "lime"},
		"fill of the body":             {"body{fill:lime}", "", "", "", "lime"},
		"currentColor":                 {".b{color:lime} svg{fill:currentColor}", "", "", "", "lime"},
		"stroke of a container":        {".b{stroke:lime;stroke-width:2.5rem} rect{fill:none}", "", "", "", "lime"},
		"rem and calc":                 {"rect{fill:lime;width:calc(1rem + 4px);height:1.25rem}", "", "", `width="1" height="1"`, "lime"},
		"transform":                    {"rect{fill:lime;transform:translate(-50%,0)}", "", "", `x="10"`, "lime"},
		"visibility of a container":    {".b{visibility:hidden} rect{fill:red}", "", "", "", "white"},
		"opacity of the svg once":      {"svg{opacity:0;fill:red}", "", "", "", "white"},
		"no color without a drawing's": {".b{fill:red}", "", `fill="lime"`, "", "lime"},
	} {
		img := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0} svg{display:block} `+tt.css+`</style><div class="b" `+tt.div+`><svg width="20" height="20" `+tt.svg+`><rect `+tt.rect+` width="20" height="20"/></svg></div>`, 40, 40)
		if got := paintedAt(img, 14, 14); got != tt.want {
			t.Errorf("%s: the rect is %s, want %s", name, got, tt.want)
		}
	}
}

// TestConvert_InlineSVGTextInheritsSpacing checks that the text of an inline SVG
// takes the spacing of the document around it, and none of its decorations,
// which Chromium keeps to HTML text.
func TestConvert_InlineSVGTextInheritsSpacing(t *testing.T) {
	t.Parallel()
	// places returns the distance of each character from the first, in pixels,
	// and the number of paths painted.
	places := func(style string) (xs []float64, paths int) {
		var walk func(fs []typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch f := f.(type) {
				case *typeset.Group:
					walk(f.Content)
				case *typeset.Path:
					paths++
				case *typeset.Text:
					for _, g := range f.Glyphs {
						xs = append(xs, g.X)
					}
				}
			}
		}
		for _, pg := range conv(t, `<body style="font-size:10px;`+style+`"><svg width="100" height="40"><text y="20">HH H</text></svg>`, Options{}).Pages {
			walk(pg.Content)
		}
		return xs, paths
	}
	plain, _ := places("")
	spaced, paths := places("letter-spacing:.5em;word-spacing:20px;text-decoration:underline")
	if len(plain) != 4 || len(spaced) != 4 || paths != 0 {
		t.Fatalf("characters at %v and %v, and %d paths, want 4 of each and none", plain, spaced, paths)
	}
	for i, want := range map[int]float64{0: 0, 1: 5, 3: 35} {
		if got := spaced[i] - plain[i]; got < want-1e-6 || got > want+1e-6 {
			t.Errorf("character %d moved by %v, want %v", i, got, want)
		}
	}
}

// TestDraw_SVGStylesTheBoxOnce checks that the svg element's own box alone
// takes the properties of a box, and that a font size in em is of the element
// around it.
func TestDraw_SVGStylesTheBoxOnce(t *testing.T) {
	t.Parallel()
	img := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0;font-size:10px} svg{display:block;opacity:.5;font-size:2em} rect{width:1em;height:1em}</style><svg width="40" height="40"><rect/></svg>`, 40, 40)
	if c := color.NRGBAModel.Convert(img.At(10, 10)).(color.NRGBA); absDiff(c.R, 127) > 2 {
		t.Errorf("black at half opacity is %v", c)
	}
	if got := paintedAt(img, 25, 25); got != "white" {
		t.Errorf("a rect of 1em, 20 pixels, is %s at 25 pixels", got)
	}
}

// TestDraw_SVGImageKeepsItsOwnStyles checks that an SVG image takes its own
// custom properties and none of the page's styles.
func TestDraw_SVGImageKeepsItsOwnStyles(t *testing.T) {
	t.Parallel()
	const img = `data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='40' height='20'%3E%3Cstyle%3E:root{--c:lime} .a{fill:var(--c)} .b{fill:var(--p,blue)}%3C/style%3E%3Crect class='a' width='20' height='20'/%3E%3Crect class='b' x='20' width='20' height='20'/%3E%3C/svg%3E`
	page := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0;fill:red} :root{--c:red;--p:red} .a,.b{fill:red} img{display:block} div{width:40px;height:20px;background:url("`+img+`")}</style><img src="`+img+`"><div></div>`, 40, 40)
	for _, y := range []int{10, 30} {
		if a, b := paintedAt(page, 10, y), paintedAt(page, 30, y); a != "lime" || b != "blue" {
			t.Errorf("the image at %d is %s and %s, want lime and blue", y, a, b)
		}
	}
}

// TestDraw_ReferencesBetweenInlineSVGs draws what one inline SVG names in
// another, by how the page hides that one ([svg.Page]).
func TestDraw_ReferencesBetweenInlineSVGs(t *testing.T) {
	t.Parallel()
	const defs = `<symbol id="sym" viewBox="0 0 10 10"><rect width="10" height="10" fill="lime"/></symbol><path id="path" d="M0 0h20v20H0z" fill="lime"/>
		<linearGradient id="lin"><stop stop-color="lime"/></linearGradient><pattern id="pat" width="1" height="1"><rect width="20" height="20" fill="lime"/></pattern>
		<clipPath id="clip"><rect width="5" height="5"/></clipPath><mask id="mask"><rect width="5" height="5" fill="white"/></mask>
		<marker id="mark" markerWidth="20" markerHeight="20" refX="10" refY="10" markerUnits="userSpaceOnUse"><rect width="20" height="20" fill="lime"/></marker>
		<filter id="filter"><feFlood flood-color="lime"/></filter>`
	const rect = `<rect width="20" height="20" `
	none, shown := map[string]string{
		`<use href="#sym"/>`: "lime", `<use xlink:href="#path"/>`: "lime",
		rect + `fill="url(#lin)"/>`: "white", rect + `fill="url(#lin) blue"/>`: "blue", rect + `fill="url(#pat) blue"/>`: "blue",
		rect + `clip-path="url(#clip)" fill="blue"/>`: "blue", rect + `mask="url(#mask)" fill="blue"/>`: "blue",
		`<path d="M10 10h1" marker-start="url(#mark)"/>`: "white", rect + `filter="url(#filter)"/>`: "lime",
	}, map[string]string{
		`<use href="#sym"/>`: "lime", `<use href="#path"/>`: "lime",
		rect + `fill="url(#lin) blue"/>`: "lime", rect + `fill="url(#pat) blue"/>`: "lime",
		rect + `clip-path="url(#clip)" fill="blue"/>`: "white", rect + `mask="url(#mask)" fill="blue"/>`: "white",
		`<path d="M10 10h1" marker-start="url(#mark)"/>`: "lime", rect + `filter="url(#filter)"/>`: "lime",
	}
	for hide, tests := range map[string]map[string]string{
		`<svg style="display:none">` + defs + `</svg>`:                       none,
		`<div style="display:none"><svg>` + defs + `</svg></div>`:            none,
		`<svg width="0" height="0" style="display:block">` + defs + `</svg>`: shown,
	} {
		for body, want := range tests {
			for name, src := range map[string]string{
				"before": hide + `<svg class="v" width="20" height="20">` + body + `</svg>`,
				"after":  `<svg class="v" width="20" height="20">` + body + `</svg>` + hide,
			} {
				img := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0} .v{display:block}</style>`+src, 40, 40)
				if got := paintedAt(img, 14, 14); got != want {
					t.Errorf("%s of %.30s, defined %s, is %s, want %s", body, hide, name, got, want)
				}
			}
		}
	}
}

// TestDraw_ReferencesTheFirstElementOfAnID checks that the first element of
// the document with an id takes the reference, whatever it is.
func TestDraw_ReferencesTheFirstElementOfAnID(t *testing.T) {
	t.Parallel()
	const own = `<svg class="v" width="20" height="20"><defs><rect id="a" width="20" height="20" fill="lime"/></defs><use href="#a"/></svg>`
	for first, want := range map[string]string{
		"": "lime", `<svg style="display:none"><rect id="a" width="20" height="20" fill="blue"/></svg>`: "blue", `<div id="a"></div>`: "white",
	} {
		img := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0} .v{display:block}</style>`+first+own, 40, 40)
		if got := paintedAt(img, 14, 14); got != want {
			t.Errorf("after %q the use is %s, want %s", first, got, want)
		}
	}
}

// TestDraw_UseAcrossInlineSVGs checks that the element of a sprite matches the
// rules by what the sprite's symbol holds alone, not by what is around the
// symbol or the use element, whose colours and variables it takes (SVG 2, 5.6).
func TestDraw_UseAcrossInlineSVGs(t *testing.T) {
	t.Parallel()
	img := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0} .v{display:block;float:left;width:20px;height:20px}
		symbol .m{fill:lime} .sprite .m{fill:red} .icon .m{fill:red} .c{--c:lime;color:lime}</style>
		<svg class="sprite" style="display:none;fill:red;--c:red"><symbol id="m"><path class="m" d="M0 0h20v20H0z"/></symbol><symbol id="v"><path style="fill:var(--c)" d="M0 0h20v20H0z"/></symbol><symbol id="f"><path d="M0 0h20v20H0z"/></symbol></svg>
		<div class="icon c"><svg class="v"><use href="#m"/></svg><svg class="v"><use href="#v"/></svg><svg class="v" fill="currentColor"><use href="#f"/></svg></div>`, 80, 40)
	for i, what := range []string{"a rule of the sprite", "a variable of the use", "the fill of the use"} {
		if got := paintedAt(img, 10+20*i, 10); got != "lime" {
			t.Errorf("%s: %s, want lime", what, got)
		}
	}
}

// TestConvert_UsesAcrossInlineSVGsEnd checks that drawings whose uses lead
// round one another, and drawings that each use the next twice, end.
func TestConvert_UsesAcrossInlineSVGsEnd(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><svg><g id="x"><use href="#y"/></g></svg><svg><g id="y"><use href="#x"/></g></svg><svg id="s"><use href="#t"/></svg><svg id="t"><use href="#s"/></svg>`)
	b.WriteString(`<svg width="10" height="10"><path id="n0" d="M0 0h1v1z"/></svg>`)
	for i := range 10 {
		fmt.Fprintf(&b, `<svg style="display:none"><g id="n%d"><use href="#n%d"/><use href="#n%d"/></g></svg>`, i+1, i, i)
	}
	b.WriteString(`<svg width="10" height="10"><use href="#n10"/></svg>`)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := Convert(ctx, strings.NewReader(b.String()), testFonts(t), Options{}); err != nil {
		t.Fatal(err)
	}
}

// TestConvert_IconsUnderALargeStyleSheet checks that hundreds of inline icons
// under a style sheet of thousands of rules match the rules that can apply to
// them alone, and share what each keeps of the sheet.
func TestConvert_IconsUnderALargeStyleSheet(t *testing.T) {
	var css strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&css, ".c%d{color:red;width:%dpx}", i, i)
	}
	src := `<!DOCTYPE html><style>` + css.String() + `.i{fill:lime}</style>` + strings.Repeat(`<svg class="i" width="10" height="10"><path d="M0 0h9v9z"/><path d="M0 0h9v9z"/></svg>`, 500)
	fonts := testFonts(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Convert(context.Background(), strings.NewReader(src), fonts, Options{}); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 96<<20 {
		t.Errorf("%d MiB allocated", got>>20)
	}
}

// TestConvert_InlineSVGMonospaceSize checks that the text of an inline SVG
// that turns to or from the generic monospace family resizes the font of the
// document around it, as an HTML element does.
func TestConvert_InlineSVGMonospaceSize(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		body, text string
		want       float64
	}{
		{"", "monospace", 13},
		{"font-family:monospace", "monospace", 13},
		{"font-family:monospace", "serif", 16},
		{"font-family:monospace;font-size:1.5em", "serif", 24},
		{"font-family:monospace;font-size:13px", "serif", 13},
	} {
		got := texts(conv(t, `<body style="`+tt.body+`"><svg width="100" height="40"><text y="20" font-family="`+tt.text+`">H</text></svg>`, Options{}))
		if len(got) != 1 || math.Abs(got[0].Size-tt.want) > 1e-9 {
			t.Errorf("%q, then %s: %d texts, want one of %v px", tt.body, tt.text, len(got), tt.want)
			for _, r := range got {
				t.Errorf("size %v", r.Size)
			}
		}
	}
}

// TestConvert_InlineSVGDirection checks that an inline SVG takes the direction
// of the element around it and of its own direction attribute, and none from
// dir, an attribute of HTML elements.
func TestConvert_InlineSVGDirection(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		wrap, svg string
		rtl       bool
	}{
		{"", "", false},
		{` dir="rtl"`, "", true},
		{` style="direction:rtl"`, "", true},
		{` dir="rtl"`, ` direction="ltr"`, false},
		{` dir="rtl"`, ` dir="ltr"`, true},
		{"", ` direction="rtl"`, true},
		{"", ` dir="rtl"`, false},
	} {
		// The text ends at its x where it runs from right to left.
		got := texts(conv(t, `<div`+tt.wrap+`><svg`+tt.svg+` style="position:absolute;left:0;top:0" width="200" height="40"><text x="100" y="20">H</text></svg></div>`, Options{}))
		if len(got) != 1 {
			t.Errorf("%+v: %d texts, want 1", tt, len(got))
			continue
		}
		if rtl := got[0].Origin.X < 99; rtl != tt.rtl {
			t.Errorf("%+v: the text starts at %v", tt, got[0].Origin.X)
		}
	}
}

// TestConvert_InlineSVGWritingMode checks that the text of an inline SVG takes
// the writing mode and the text orientation of the element around it, and that
// of an image those of the image alone.
func TestConvert_InlineSVGWritingMode(t *testing.T) {
	t.Parallel()
	const text = `<text x="100" y="20">HH</text></svg>`
	image := `<img src="data:image/svg+xml,` + url.PathEscape(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100">`+text) + `">`
	for _, tt := range []struct {
		style, svg string
		upright    bool
		down       bool
	}{
		{"", `<svg>` + text, false, false},
		{"writing-mode:vertical-rl", `<svg>` + text, false, true},
		{"writing-mode:vertical-rl;text-orientation:upright", `<svg>` + text, true, true},
		{"writing-mode:vertical-rl", `<svg writing-mode="lr">` + text, false, false},
		{"text-orientation:upright", `<svg writing-mode="tb">` + text, true, true},
		{"writing-mode:vertical-rl;text-orientation:upright", image, false, false},
	} {
		var got []typeset.Matrix
		var walk func(fs []typeset.Fragment, m typeset.Matrix)
		walk = func(fs []typeset.Fragment, m typeset.Matrix) {
			for _, f := range fs {
				switch f := f.(type) {
				case *typeset.Group:
					walk(f.Content, f.Transform.OrIdentity().Then(m))
				case *typeset.Text:
					if f.Upright != tt.upright {
						t.Errorf("%+v: upright %v", tt, f.Upright)
					}
					got = append(got, m)
				}
			}
		}
		for _, pg := range conv(t, `<body style="`+tt.style+`">`+tt.svg, Options{}).Pages {
			walk(pg.Content, typeset.Identity)
		}
		if len(got) != 1 || (got[0].B > 0) != tt.down {
			t.Errorf("%+v: texts under %v, want one, down the page: %v", tt, got, tt.down)
		}
	}
}
