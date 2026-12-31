package html

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

const svgNS = `<svg xmlns="http://www.w3.org/2000/svg">`

// TestUse_DrawsAnElementOfAnotherFile checks what a use element draws of
// another file: which rules style it, what it inherits, and where its own
// references lead.
func TestUse_DrawsAnElementOfAnotherFile(t *testing.T) {
	fsys := fstest.MapFS{
		"icons/a.svg": {Data: []byte(svgNS + `<style>
			@import url(more.css); .own{fill:red} @media print{.print{fill:red}} @media (min-width:1px){.wide{fill:red}}
			@media screen and (max-width:1px){.screen{fill:red}} .var{fill:var(--c,blue)} :root{--c:blue}
			</style><script>document.getElementById("plain").setAttribute("fill","red")</script>
			<linearGradient id="g"><stop stop-color="red"/><stop offset="1" stop-color="red"/></linearGradient>
			<clipPath id="c"><rect width="5" height="10"/></clipPath>
			<rect id="plain" width="10" height="10"/><rect id="own" class="own" width="10" height="10"/>
			<rect id="page" class="page" width="10" height="10"/><rect id="print" class="print" width="10" height="10"/>
			<rect id="wide" class="wide" width="10" height="10"/><rect id="screen" class="screen" width="10" height="10"/>
			<rect id="var" class="var" width="10" height="10"/><rect id="grad" fill="url(#g)" width="10" height="10"/>
			<g fill="red"><rect id="inner" width="10" height="10"/></g>
			<symbol id="sym" viewBox="0 0 5 5"><use href="#own"/></symbol><use id="self" href="a.svg#own"/>
			<use id="third" href="b.svg#b"/><g id="image"><image href="b.svg" width="10" height="10"/></g>
			<use id="fill" href="b.svg#plain"/><g id="clip" clip-path="url(#c)"><rect class="own" width="10" height="10"/></g>
			<rect id="rem" width="1rem" height="10"/></svg>`)},
		"icons/b.svg":    {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect id="b" width="10" height="10" fill="red"/><rect id="plain" width="10" height="10"/></svg>`)},
		"icons/more.css": {Data: []byte("#plain{fill:red}")},
		"b.svg":          {Data: []byte(svgNS + `<rect id="b" width="10" height="10" fill="blue"/></svg>`)},
	}
	red, black := typeset.Color{R: 1, A: 1}, typeset.Color{A: 1}
	for _, tc := range []struct {
		name, use string
		want      typeset.Color
		width     float64
	}{
		{"initial values", `href="icons/a.svg#plain"`, black, 10},
		{"the fill of the use", `href="icons/a.svg#plain" fill="red"`, red, 10},
		{"a rule on the use", `href="icons/a.svg#plain" class="page"`, red, 10},
		{"a rule of the file", `href="icons/a.svg#own" fill="blue"`, red, 10},
		{"xlink:href", `xlink:href="icons/a.svg#own"`, red, 10},
		{"a rule of the page", `href="icons/a.svg#page"`, black, 10},
		{"print", `href="icons/a.svg#print"`, black, 10},
		{"a viewport of no size", `href="icons/a.svg#wide"`, black, 10},
		{"screen", `href="icons/a.svg#screen"`, red, 10},
		{"a custom property of the use", `href="icons/a.svg#var" style="--c:red"`, red, 10},
		{"an ancestor in the file", `href="icons/a.svg#inner"`, black, 10},
		{"a symbol", `href="icons/a.svg#sym" width="20" height="20"`, red, 40},
		{"the file named by itself", `href="icons/a.svg#self"`, red, 10},
		{"a third file", `href="icons/a.svg#third"`, red, 10},
		{"an image of the file", `href="icons/a.svg#image"`, red, 10},
		{"a fill handed through two files", `href="icons/a.svg#fill" fill="red"`, red, 10},
		{"the root", `href="icons/b.svg" width="10" height="10"`, red, 10},
		{"rem of the page", `href="icons/a.svg#rem"`, black, 20},
		{"an escaped fragment", `href="icons/a.svg#%6Fwn"`, red, 10},
	} {
		doc := svgPage(t, `<style>*{margin:0}html{font-size:20px}.page{fill:red}svg{display:block}</style><svg width="100" height="100"><use `+tc.use+`/></svg>`, fsys)
		got := filled(doc, tc.want)
		if len(got) == 0 || math.Abs(got[len(got)-1].Width-tc.width*0.75) > 0.01 {
			t.Errorf("%s: drawn at %v, want %g pixels wide in %v", tc.name, got, tc.width, tc.want)
		}
		if len(doc.Warnings) > 1 || len(doc.Warnings) == 1 && !strings.Contains(doc.Warnings[0].Message, "@import") {
			t.Errorf("%s: warnings %+v", tc.name, doc.Warnings)
		}
	}
}

// TestUse_PaintServersStayInTheirDocument checks that an id a use element names
// is found in the page, and one its file names in the file.
func TestUse_PaintServersStayInTheirDocument(t *testing.T) {
	grad := func(id, color string) string {
		return `<linearGradient id="` + id + `"><stop stop-color="` + color + `"/><stop offset="1" stop-color="` + color + `"/></linearGradient>`
	}
	fsys := fstest.MapFS{"a.svg": {Data: []byte(svgNS + grad("g", "red") + grad("only", "red") + `<rect id="plain" width="10" height="10"/><rect id="grad" width="10" height="10" fill="url(#g)"/></svg>`)}}
	for _, tc := range []struct {
		use  string
		want *typeset.Color
	}{
		{`href="a.svg#plain" fill="url(#g)"`, &typeset.Color{B: 1, A: 1}},
		{`href="a.svg#grad" fill="url(#g)"`, &typeset.Color{R: 1, A: 1}},
		{`href="a.svg#plain" fill="url(#only)"`, nil},
	} {
		doc := svgPage(t, `<svg width="100" height="100">`+grad("g", "blue")+`<rect y="50" width="1" height="1" fill="url(#g)"/><use `+tc.use+`/></svg>`, fsys)
		var got []typeset.Color
		var walk func([]typeset.Fragment)
		walk = func(l []typeset.Fragment) {
			for _, f := range l {
				switch f := f.(type) {
				case *typeset.Group:
					walk(f.Content)
				case *typeset.Path:
					if f.Fill != nil && f.Fill.Shading != nil {
						got = append(got, f.Fill.Shading.Stops[0].Color)
					}
				}
			}
		}
		walk(doc.Pages[0].Content)
		if tc.want == nil {
			if len(got) != 1 {
				t.Errorf("%s: shadings of %v, want that of the page alone", tc.use, got)
			}
			continue
		}
		if len(got) != 2 || got[1] != *tc.want {
			t.Errorf("%s: shadings of %v, want the use in %v", tc.use, got, *tc.want)
		}
	}
}

// fetches answers the requests for the files of hosts and records their URLs.
type fetches struct {
	files map[string]string
	urls  []string
}

func (f *fetches) RoundTrip(req *http.Request) (*http.Response, error) {
	u, kind := req.URL.String(), "image/svg+xml"
	f.urls = append(f.urls, u)
	if strings.HasSuffix(u, ".html") {
		kind = "text/html"
	}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {kind}}, Request: req, Body: http.NoBody}
	body, ok := f.files[u]
	to, moved := strings.CutPrefix(body, "to ")
	switch {
	case !ok:
		resp.StatusCode = http.StatusNotFound
	case moved:
		resp.StatusCode = http.StatusFound
		resp.Header.Set("Location", to)
	default:
		resp.Body = io.NopCloser(strings.NewReader(body))
	}
	return resp, nil
}

const svgRedFile = `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><rect id="a" width="9" height="9" fill="red"/></svg>`

// useLoads converts el, twice in an svg element after head, and returns how
// often a red path is drawn, the warnings and the URLs fetched.
func useLoads(t *testing.T, o Options, rt *fetches, head, el string) (red int, warnings string, urls []string) {
	t.Helper()
	o.PageWidth, o.PageHeight = 400, 400
	if rt != nil {
		rt.urls = nil
		o.HTTPClient = &http.Client{Transport: rt}
	}
	doc, err := Convert(t.Context(), strings.NewReader(head+`<svg width="99" height="99">`+el+el+`</svg>`), testFonts(t), o)
	if err != nil {
		t.Fatalf("%s: %v", el, err)
	}
	for _, w := range doc.Warnings {
		warnings += w.Code.String() + " " + w.Effect.String() + ": " + w.Message + "\n"
	}
	if rt != nil {
		urls = rt.urls
	}
	return len(filled(doc, svgRed)), warnings, urls
}

// TestUse_ReadsTheFilesAnImageReads checks that a use element reaches the files
// of the resources that an image element of the same URL does and no other, and
// reports the others with the same reason.
func TestUse_ReadsTheFilesAnImageReads(t *testing.T) {
	fsys := fstest.MapFS{"in/a.svg": {Data: []byte(svgRedFile)}, "dir/x": {Data: []byte("x")}}
	for url, drawn := range map[string]bool{
		"in/a.svg": true, "in/../in/a.svg": true, "in/a.svg?v=2": true,
		"missing.svg": false, "../a.svg": false, "../../../../etc/passwd": false, "/etc/passwd": false, "/in/a.svg": false,
		"in/%2e%2e/%2e%2e/a.svg": false, "dir": false, "file:///etc/passwd": false, "file:in/a.svg": false,
		"ftp://example.com/a.svg": false, "javascript:alert(1)": false,
	} {
		o := Options{Resources: fsys}
		red, reason, _ := useLoads(t, o, &fetches{}, "", `<image href="`+url+`"/>`)
		got, gotReason, urls := useLoads(t, o, &fetches{}, "", `<use href="`+url+`#a"/>`)
		if got != red || (got > 0) != drawn || len(urls) != 0 {
			t.Errorf("%s: a use draws %d and fetches %q, an image %d, want drawn %v", url, got, urls, red, drawn)
		}
		if want := strings.ReplaceAll(reason, "an image element", "a use element"); gotReason != want {
			t.Errorf("%s: a use is reported as\n%s, want\n%s", url, gotReason, want)
		}
	}
}

// TestUse_LoadsFromThePagesOriginAlone checks which URLs a use element draws,
// that no other is asked for, and that the warning of one left out says why.
func TestUse_LoadsFromThePagesOriginAlone(t *testing.T) {
	fsys := fstest.MapFS{"a.svg": {Data: []byte(svgRedFile)}, "x.svg": {Data: []byte(svgNS + `<use id="a" href="http://e.com/a.svg#a"/></svg>`)}}
	rt := &fetches{files: map[string]string{
		"http://e.com/a.svg": svgRedFile, "http://e.com:80/a.svg": svgRedFile, "http://E.com/a.svg": svgRedFile, "http://e.com/dir/a.svg": svgRedFile,
		"https://e.com/a.svg": svgRedFile, "http://e.com:81/a.svg": svgRedFile, "http://o.com/a.svg": svgRedFile, "http://o.com/dir/a.svg": svgRedFile,
		"http://e.com/near": "to /dir/third.svg", "http://e.com/dir/third.svg": svgNS + `<use id="a" href="a.svg#a"/></svg>`,
		"http://e.com/far": "to http://o.com/a.svg", "http://e.com/back": "to http://o.com/back", "http://o.com/back": "to http://e.com/a.svg",
		"http://e.com/x.svg": svgNS + `<use id="a" href="http://o.com/a.svg#a"/></svg>`,
		"http://e.com/d.svg": svgNS + `<use id="a" href="` + dataSVG(svgRedFile) + `#a"/></svg>`,
	}}
	const other = "of another origin than the page"
	for _, tc := range []struct {
		page, head, url string
		drawn           bool
		fetched         string
	}{
		{"http://e.com/p.html", "", "a.svg", true, "http://e.com/a.svg"},
		{"http://e.com/p.html", "", "http://e.com:80/a.svg", true, "http://e.com:80/a.svg"},
		{"http://e.com/p.html", "", "HTTP://E.com/a.svg", true, "http://E.com/a.svg"},
		{"http://e.com/p.html", "", "https://e.com/a.svg", false, ""},
		{"http://e.com/p.html", "", "http://e.com:81/a.svg", false, ""},
		{"http://e.com/p.html", "", "//o.com/a.svg", false, ""},
		{"http://e.com/p.html", "", "file:///a.svg", false, ""},
		{"http://e.com/p.html", "", dataSVG(svgRedFile), false, ""},
		{"http://e.com/p.html", `<base href="http://o.com/">`, "a.svg", false, ""},
		{"http://e.com/p.html", `<base href="http://o.com/">`, "http://e.com/a.svg", true, "http://e.com/a.svg"},
		{"http://e.com/p.html", "", "near", true, "http://e.com/near http://e.com/dir/third.svg http://e.com/dir/a.svg"},
		{"http://e.com/p.html", "", "far", false, "http://e.com/far"},
		{"http://e.com/p.html", "", "back", false, "http://e.com/back"},
		{"http://e.com/p.html", "", "x.svg", false, "http://e.com/x.svg"},
		{"http://e.com/p.html", "", "d.svg", false, "http://e.com/d.svg"},
		{"", "", "a.svg", true, ""},
		{"", "", "http://e.com/a.svg", false, ""},
		{"", "", dataSVG(svgRedFile), false, ""},
		{"", "", "x.svg", false, ""},
		{"", `<base href="http://e.com/">`, "a.svg", false, ""},
	} {
		red, warnings, urls := useLoads(t, Options{BaseURL: tc.page, Resources: fsys}, rt, tc.head, `<use href="`+tc.url+`#a"/>`)
		if (red == 2) != tc.drawn || strings.Join(urls, " ") != tc.fetched {
			t.Errorf("page %q, %s%s: drawn %d times, fetched %q, want drawn %v and %q", tc.page, tc.head, tc.url, red, urls, tc.drawn, tc.fetched)
		}
		if strings.Contains(warnings, other) == tc.drawn || strings.Count(warnings, "\n") > 1 {
			t.Errorf("page %q, %s%s: warnings\n%s", tc.page, tc.head, tc.url, warnings)
		}
	}
}

// TestUse_RedirectRefusedToUseAlone checks that a file an image element takes
// from another origin by a redirect stays its own, whichever asks first.
func TestUse_RedirectRefusedToUseAlone(t *testing.T) {
	rt := &fetches{files: map[string]string{
		"http://e.com/far": "to http://o.com/a.svg", "http://o.com/a.svg": svgRedFile,
		"http://e.com/back": "to http://o.com/back", "http://o.com/back": "to http://e.com/a.svg", "http://e.com/a.svg": svgRedFile,
	}}
	for _, u := range []string{"far", "back"} {
		img, use := `<image href="`+u+`"/>`, `<use href="`+u+`#a"/>`
		for _, el := range []string{img + use, use + img} {
			if red, _, _ := useLoads(t, Options{BaseURL: "http://e.com/p.html"}, rt, "", el); red != 2 {
				t.Errorf("%s: drawn %d times, want the two images", el, red)
			}
		}
	}
}

// TestUse_FramesHaveTheirOwnOrigin checks that the document of a frame loads
// from the origin of its own URL, and a srcdoc from that of the page around it.
func TestUse_FramesHaveTheirOwnOrigin(t *testing.T) {
	use := func(u string) string { return `<svg width="9" height="9"><use href="` + u + `#a"/></svg>` }
	rt := &fetches{files: map[string]string{
		"http://e.com/a.svg": svgRedFile, "http://o.com/a.svg": svgRedFile, "http://o.com/f.html": use("a.svg") + use("a.svg") + use("http://e.com/a.svg"),
	}}
	for _, frame := range []string{`src="http://o.com/f.html"`, `srcdoc='` + use("http://e.com/a.svg") + use("http://e.com/a.svg") + use("a.svg") + `'`} {
		o := Options{BaseURL: "http://e.com/p.html"}
		if red, _, _ := useLoads(t, o, rt, `<base href="http://o.com/"><iframe `+frame+`></iframe>`, ""); red != 2 {
			t.Errorf("%s: drawn %d times, want the two of its origin", frame, red)
		}
	}
}

// TestUse_PageByItsURL checks that a use element that names its own document by
// its URL draws the element of it, loading nothing.
func TestUse_PageByItsURL(t *testing.T) {
	src := `<svg width="99" height="99"><defs><rect id="a" width="9" height="9" fill="red"/></defs><use href="page.html#a"/></svg>`
	doc, err := Convert(t.Context(), strings.NewReader(src), testFonts(t), Options{PageWidth: 400, PageHeight: 400, BaseURL: "http://example.com/page.html"})
	if err != nil {
		t.Fatal(err)
	}
	if got := filled(doc, svgRed); len(got) != 1 || len(doc.Warnings) != 0 {
		t.Errorf("drawn at %v with the warnings %+v, want it drawn once with none", got, doc.Warnings)
	}
}

// TestUse_RequiredFile checks that a missing file a use element names ends a
// conversion whose resources are required.
func TestUse_RequiredFile(t *testing.T) {
	_, err := Convert(t.Context(), strings.NewReader(`<svg><use href="gone.svg#a"/></svg>`), testFonts(t),
		Options{PageWidth: 400, PageHeight: 400, Resources: fstest.MapFS{}, RequiredResources: true})
	if !errors.Is(err, ErrResourceUnavailable) || !strings.Contains(err.Error(), "gone.svg") {
		t.Errorf("got %v, want ErrResourceUnavailable for gone.svg", err)
	}
}

// opens counts the times each file is opened.
type opens struct {
	fs.FS
	n map[string]int
}

func (o opens) Open(name string) (fs.File, error) {
	o.n[name]++
	return o.FS.Open(name)
}

// TestUse_FileReadOnce checks that a file many use elements name is read once,
// and that an image and a file of its unused elements are not read.
func TestUse_FileReadOnce(t *testing.T) {
	fsys := opens{n: map[string]int{}, FS: fstest.MapFS{
		"a.svg": {Data: []byte(svgNS + `<rect id="a" width="9" height="9" fill="red"/><use id="b" href="a.svg#a"/><image id="c" href="c.svg"/><use id="d" href="d.svg#a"/></svg>`)},
		"c.svg": {Data: []byte(svgNS + `</svg>`)}, "d.svg": {Data: []byte(svgNS + `</svg>`)},
	}}
	doc := svgPage(t, strings.Repeat(`<svg width="99" height="9"><use href="a.svg#a"/><use href="a.svg#b"/></svg>`, 3), fsys)
	if got := len(filled(doc, svgRed)); got != 6 || len(fsys.n) != 1 || fsys.n["a.svg"] != 1 {
		t.Errorf("drawn %d times, files opened %v, want 6 and a.svg once", got, fsys.n)
	}
}

// TestUse_SVGImageLoadsNoFile checks that a drawing shown as an image draws
// nothing of another file.
func TestUse_SVGImageLoadsNoFile(t *testing.T) {
	fsys := fstest.MapFS{
		"a.svg": {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><use href="b.svg#b"/></svg>`)},
		"b.svg": {Data: []byte(svgNS + `<rect id="b" width="9" height="9" fill="red"/></svg>`)},
	}
	for _, src := range []string{`<img src="a.svg">`, `<svg><image href="a.svg"/></svg>`} {
		if got := filled(svgPage(t, src, fsys), svgRed); len(got) != 0 {
			t.Errorf("%s: drawn at %v, want nothing", src, got)
		}
	}
}

// TestUse_FilesEnd checks that files which name themselves or one another end,
// and that what they repeat is counted.
func TestUse_FilesEnd(t *testing.T) {
	nest := `<rect id="u0" width="1" height="1"/>`
	for i := range 9 {
		nest += `<g id="u` + string(rune('1'+i)) + `">` + strings.Repeat(`<use href="deep.svg#u`+string(rune('0'+i))+`"/>`, 10) + `</g>`
	}
	fsys := fstest.MapFS{
		"self.svg": {Data: []byte(svgNS + `<g id="a"><rect width="9" height="9" fill="red"/><use href="self.svg#a"/><use href="self.svg"/></g></svg>`)},
		"b.svg":    {Data: []byte(svgNS + `<g id="b"><rect width="9" height="9" fill="red"/><use href="c.svg#c"/></g></svg>`)},
		"c.svg":    {Data: []byte(svgNS + `<g id="c"><rect width="9" height="9" fill="red"/><use href="b.svg#b"/></g></svg>`)},
		"deep.svg": {Data: []byte(svgNS + nest + `</svg>`)},
	}
	for url, want := range map[string]int{"self.svg#a": 1, "b.svg#b": 2} {
		if got := filled(svgPage(t, `<svg width="99" height="99"><use href="`+url+`"/></svg>`, fsys), svgRed); len(got) < want || len(got) > 2*want {
			t.Errorf("%s: %d rects, want %d", url, len(got), want)
		}
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 256 << 20})
	defer done()
	_, err := Convert(ctx, strings.NewReader(`<svg width="99" height="99"><use href="deep.svg#u9"/></svg>`), testFonts(t), Options{PageWidth: 400, PageHeight: 400, Resources: fsys})
	if err = cmp.Or(mem.Err(), err); limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("a billion uses across a file end with %v", err)
	}
}
