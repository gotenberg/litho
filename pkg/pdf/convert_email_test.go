package pdf

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/cfbtest"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

const emailHead = "From: Ada Marsh <ada@example.com>\r\nTo: ben@example.com\r\nSubject: The real subject\r\nDate: Tue, 3 Mar 2026 14:05:00 +0100\r\n"

// emailOf returns a message of the parts, each a header and a content.
func emailOf(parts ...string) string {
	if len(parts) == 1 {
		return emailHead + strings.ReplaceAll(parts[0], "\n", "\r\n")
	}
	var b strings.Builder
	b.WriteString(emailHead + "Content-Type: multipart/mixed; boundary=bound\r\n\r\n")
	for _, p := range parts {
		b.WriteString("--bound\r\n" + strings.ReplaceAll(p, "\n", "\r\n") + "\r\n")
	}
	b.WriteString("--bound--\r\n")
	return b.String()
}

// openConverted converts c and opens what it writes.
func openConverted(t *testing.T, ctx context.Context, c *Conversion) (*Reader, *models.ConvertReport) {
	t.Helper()
	var out bytes.Buffer
	rep, err := c.WriteTo(ctx, &out)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	r, err := Open(t.Context(), bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r, rep
}

// attached returns the names of the files r carries, in order.
func attached(t *testing.T, r *Reader) []string {
	t.Helper()
	files, err := r.EmbeddedFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, f := range files {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	return names
}

func TestFromEML_Page(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	src := emailOf("Content-Type: text/html\n\n<h2>Hello</h2><p>Body text</p>", "Content-Type: application/x; name=data.bin\n\n0123456789")
	r, rep := openConverted(t, t.Context(), FromEML(strings.NewReader(src), fonts))
	text, err := r.ExtractText(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	want := "The real subject From: Ada Marsh <ada@example.com> To: ben@example.com Date: Tuesday, March 3, 2026, 2:05 PM UTC+01:00 Attachments: data.bin (10 B) Hello Body text"
	if got := strings.Join(strings.Fields(text), " "); got != want {
		t.Errorf("text\n%s\nwant\n%s", got, want)
	}
	if rep.Pages != 1 || len(rep.Warnings) != 0 {
		t.Errorf("report %+v", rep)
	}
	meta, err := r.Metadata(t.Context())
	if err != nil || meta["Title"] != "The real subject" || meta["Author"] != "Ada Marsh" {
		t.Errorf("metadata %v, %v", meta, err)
	}
	marks, err := r.Bookmarks(t.Context())
	if err != nil || len(marks) != 1 || marks[0].Title != "The real subject" || len(marks[0].Children) != 1 || marks[0].Children[0].Title != "Hello" {
		t.Errorf("bookmarks %+v, %v", marks, err)
	}
}

func TestFromEML_Locale(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	r, _ := openConverted(t, t.Context(), FromEML(strings.NewReader(emailOf("\nx")), fonts, WithLocale("fr-FR")))
	text, err := r.ExtractText(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(text), " "); !strings.Contains(got, "mardi 3 mars 2026, 14:05 UTC+01:00") {
		t.Errorf("text %s", got)
	}
}

// pagePixels draws page 1 of r.
func pagePixels(t *testing.T, r *Reader) *image.RGBA {
	t.Helper()
	var out *image.RGBA
	if err := r.RenderPage(t.Context(), 1, func(img image.Image) error {
		out = image.NewRGBA(img.Bounds())
		draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
		return nil
	}, WithRenderDPI(72)); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestFromEML_BodyKeepsOffTheBlock lays out bodies that try to cover, move,
// restyle or forge the block above them: the page down to the block's rule
// is, pixel for pixel, the one of a message without a body, and no link of
// the body reaches it.
func TestFromEML_BodyKeepsOffTheBlock(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	bare, _ := openConverted(t, t.Context(), FromEML(strings.NewReader(emailOf("\n")), fonts))
	want := pagePixels(t, bare)
	rule := 0
	for y := range want.Rect.Dy() {
		for x := range want.Rect.Dx() {
			if want.RGBAAt(x, y) != (color.RGBA{255, 255, 255, 255}) {
				rule = y
			}
		}
	}
	if rule < 60 {
		t.Fatalf("the block ends at %d", rule)
	}
	for name, body := range map[string]string{
		"page rules":    `<style>@page { size: A3 landscape; margin: 0; @top-left { content: "FAKE" } } @page :first { margin-top: 0 }</style>x`,
		"every element": `<style>* { color: red !important; font-size: 40px !important } h1, table, tr, td, th, div { display: none !important }</style>x`,
		"margins":       `<style>html, body { margin: -300px !important; padding: 0; background: red }</style>x`,
		"absolute":      `<div style="position:absolute; top:-900px; left:-900px; width:3000px; height:3000px; background:red; z-index:2147483647">From: x</div>`,
		"fixed":         `<div style="position:fixed; inset:-900px; background:red">From: x</div>`,
		"transform":     `<div style="transform:translateY(-300px) scale(9); background:red; height:200px">x</div>`,
		"link":          `<a href="https://evil.example" style="position:absolute; top:-900px; left:0; width:900px; height:1200px; display:block">x</a>`,
		"shadow":        `<div style="box-shadow: 0 -200px 200px 200px red; height:10px">x</div>`,
		"svg":           `<svg style="overflow:visible" width="10" height="10"><rect x="-500" y="-500" width="2000" height="2000" fill="red"/></svg>`,
		"quirks":        `<body style="margin-top:-200px; background:red" topmargin="-200">x`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, _ := openConverted(t, t.Context(), FromEML(strings.NewReader(emailOf("Content-Type: text/html\n\n"+body)), fonts))
			got := pagePixels(t, r)
			if got.Rect != want.Rect {
				t.Fatalf("page %v, want %v", got.Rect, want.Rect)
			}
			for y := range rule + 1 {
				for x := range got.Rect.Dx() {
					if got.RGBAAt(x, y) != want.RGBAAt(x, y) {
						t.Fatalf("pixel %d, %d is %v, want %v; the rule is at %d", x, y, got.RGBAAt(x, y), want.RGBAAt(x, y), rule)
					}
				}
			}
			notes, err := r.ExtractAnnotations(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range notes {
				if top := models.PaperA4.Height - max(a.Rect[1], a.Rect[3]); top < float64(rule) {
					t.Errorf("a link starts at %g, above the rule at %d", top, rule)
				}
			}
		})
	}
}

func TestFromEML_Attachments(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	inner := "Content-Type: message/rfc822\n\nSubject: Inner\nFrom: c@example.com\nContent-Type: multipart/mixed; boundary=in\n\n--in\n\nInner body\n--in\nContent-Type: text/plain; name=deep.txt\nContent-Disposition: attachment\n\nDeep file\n--in--"
	pages := func(s string) string { // a PDF of one page
		var out bytes.Buffer
		if _, err := FromText(strings.NewReader(s), fonts).WriteTo(t.Context(), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	src := strings.Replace(emailOf("\nMessage", inner,
		"Content-Type: application/zip; name=files.zip\n\nPK",
		"Content-Type: application/octet-stream; name=page.pdf\n\nPAGES",
		"Content-Type: application/vnd.openxmlformats-officedocument.wordprocessingml.document; name=broken.docx\n\nnot a package",
		"Content-Type: text/plain; name=notes.txt\nContent-Disposition: attachment\n\nNotes file",
	), "PAGES", pages("Page of the PDF"), 1)
	all := []string{"broken.docx", "deep.txt", "files.zip", "notes.txt", "page.pdf"}
	for _, tc := range []struct {
		name     string
		mode     models.EmailAttachments
		attached []string
		pages    []string
		marks    string
		warnings int
	}{
		{"embedded", models.EmailAttachmentsEmbedded, all, []string{"Message", "Inner body"}, "The real subject 1 [Inner 2 []]", 0},
		{"listed", models.EmailAttachmentsListed, []string{}, []string{"Message", "Inner body"}, "The real subject 1 [Inner 2 []]", 0},
		{
			"merged", models.EmailAttachmentsMerged,
			[]string{"broken.docx", "files.zip"},
			[]string{"Message", "Inner body", "Deep file", "Page of the PDF", "Notes file"},
			"The real subject 1 [Inner 2 []] deep.txt 3 [] page.pdf 4 [] notes.txt 5 []", 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			c := FromEML(strings.NewReader(src), fonts, WithEmailAttachments(tc.mode), WithConvertTempDir(dir))
			r, rep := openConverted(t, t.Context(), c)
			if got := attached(t, r); !slices.Equal(got, tc.attached) {
				t.Errorf("attached %q, want %q", got, tc.attached)
			}
			if rep.Pages != len(tc.pages) || len(rep.Warnings) != tc.warnings {
				t.Errorf("report %+v", rep)
			}
			for i, want := range tc.pages {
				text, err := r.ExtractText(t.Context(), i+1)
				if err != nil || !strings.Contains(strings.Join(strings.Fields(text), " "), want) {
					t.Errorf("page %d: %q, %v, want %q", i+1, text, err, want)
				}
			}
			marks, err := r.Bookmarks(t.Context())
			if got := showMarks(marks); err != nil || got != tc.marks {
				t.Errorf("bookmarks %s, %v, want %s", got, err, tc.marks)
			}
			if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
				t.Errorf("temporary files left: %v, %v", left, err)
			}
		})
	}
}

// TestFromEML_MergesEveryFormat checks that a file of each format litho
// converts prints by its name, or by its type when the name has no extension or
// there is none.
func TestFromEML_MergesEveryFormat(t *testing.T) {
	t.Parallel()
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="80" height="80"><rect width="80" height="80"/></svg>`
	var svgz bytes.Buffer
	z := gzip.NewWriter(&svgz)
	if _, err := z.Write([]byte(svg)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	file := func(typ, name string, data []byte) string {
		return "Content-Type: " + typ + "; name=" + name + "\nContent-Disposition: attachment\nContent-Transfer-Encoding: base64\n\n" + base64.StdEncoding.EncodeToString(data)
	}
	binary := sheetXLSB(t, xlsbRow(0)+xlsbRecord(6, uint32(0), uint32(0), "binary"), "")
	odg := []byte(asDrawing(testODP("28cm", "21cm")))
	otg := packFlatODF(t, asTemplate(odg))
	src := emailOf("\nMessage",
		file("application/octet-stream", "drawing.EMF", rectangleEMF()),
		file("image/x-emf", "untitled", rectangleEMF()),
		file("application/octet-stream", "drawing.svgz", svgz.Bytes()),
		file("application/octet-stream", "table.tsv", []byte("a,b;c\td\n1,2;3\t4\n")),
		file("application/octet-stream", "sheet.XLSB", binary),
		file("application/vnd.ms-excel.sheet.binary.macroEnabled.12", "untitled", binary),
		file("application/octet-stream", "plan.fodg", odg),
		file("application/octet-stream", "plan.odg", packFlatODF(t, odg)),
		file("application/octet-stream", "plan.otg", otg),
		file("application/octet-stream", "deck.otp", packFlatODF(t, asTemplate([]byte(testODP("28cm", "21cm"))))),
		file("application/vnd.oasis.opendocument.graphics", "untitled", packFlatODF(t, odg)),
		"Content-Type: application/vnd.oasis.opendocument.graphics-template\nContent-Disposition: attachment\nContent-Transfer-Encoding: base64\n\n"+base64.StdEncoding.EncodeToString(otg),
	)
	r, rep := openConverted(t, t.Context(), FromEML(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithEmailAttachments(models.EmailAttachmentsMerged)))
	if rep.Pages != 19 || len(rep.Warnings) != 0 {
		t.Errorf("report %+v, want 19 pages and no warning", rep)
	}
	if got := attached(t, r); len(got) != 0 {
		t.Errorf("attached %q, want none", got)
	}
	if text, err := r.ExtractText(t.Context(), 5); err != nil || !strings.Contains(text, "a,b;c") {
		t.Errorf("the .tsv prints %q, %v, want its fields split at tabs alone", text, err)
	}
	for _, page := range []int{6, 7} {
		if text, err := r.ExtractText(t.Context(), page); err != nil || !strings.Contains(text, "binary") {
			t.Errorf("page %d of an .xlsb prints %q, %v, want its cell", page, text, err)
		}
	}
}

// rectangleEMF returns an EMF drawing of one rectangle ([MS-EMF] 2.3).
func rectangleEMF() []byte {
	var records bytes.Buffer
	put := func(v ...uint32) {
		for _, x := range v {
			records.Write(binary.LittleEndian.AppendUint32(nil, x))
		}
	}
	const header, rectangle, eof = 88, 24, 20
	put(1, header, 0, 0, 99, 99, 0, 0, 2600, 2600, 0x464D4520, 0x10000, header+rectangle+eof, 3, 1, 0, 0, 0, 1000, 1000, 260, 260)
	put(43, rectangle, 10, 10, 90, 90)
	put(14, eof, 0, 16, eof)
	return records.Bytes()
}

func showMarks(marks []models.Bookmark) string {
	var out []string
	for _, m := range marks {
		out = append(out, fmt.Sprintf("%s %d [%s]", m.Title, m.PageNumber, showMarks(m.Children)))
	}
	return strings.Join(out, " ")
}

// TestFromEML_MergedLimits checks that a merged email and its files share
// the page cap, that one past it fails, whichever of them passes it, and
// that the pages alone bound how many files it takes.
func TestFromEML_MergedLimits(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	file := func(name, text string) string {
		return "Content-Type: text/plain; name=" + name + "\nContent-Disposition: attachment\n\n" + text
	}
	long := "Content-Type: text/html\n\n<p style='break-after:page'>a<p style='break-after:page'>b<p>c"
	merged := []string{"\nMessage"}
	for i := range 250 {
		merged = append(merged, file(fmt.Sprintf("f%d.txt", i), "x"))
	}
	// The message prints the names of the files on six pages.
	for name, tc := range map[string]struct {
		parts []string
		most  int
		pages int
		want  error
	}{
		"within the pages":              {[]string{"\nMessage", file("a.txt", "one\ftwo"), file("b.txt", "one\ftwo")}, 5, 5, nil},
		"the last file past them":       {[]string{"\nMessage", file("a.txt", "one\ftwo"), file("b.txt", "one\ftwo")}, 4, 0, ErrConvertTooManyPages},
		"no page left for a file":       {[]string{"\nMessage", file("a.txt", "one")}, 1, 0, ErrConvertTooManyPages},
		"the message past what is left": {[]string{long, file("a.txt", "one\ftwo")}, 4, 0, ErrConvertTooManyPages},
		"many files":                    {merged, 0, 256, nil},
		"more files than pages":         {merged, 200, 0, ErrConvertTooManyPages},
	} {
		var out bytes.Buffer
		rep, err := FromEML(strings.NewReader(emailOf(tc.parts...)), fonts,
			WithEmailAttachments(models.EmailAttachmentsMerged), WithConvertLimits(models.Limits{MaxConvertPages: tc.most})).WriteTo(t.Context(), &out)
		switch {
		case !errors.Is(err, tc.want):
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		case errors.Is(err, ErrConvertTooManyPages):
			if want := fmt.Sprintf("converting EML: too many pages: more than %d; raise Limits.MaxConvertPages", tc.most); err.Error() != want || out.Len() != 0 {
				t.Errorf("%s: %q, want %q", name, err, want)
			}
		case err == nil && rep.Pages != tc.pages:
			t.Errorf("%s: %d pages, want %d", name, rep.Pages, tc.pages)
		}
	}
}

// TestFromEML_MergedFilePastALimit checks that a file past a limit fails the
// conversion and is named, where a damaged one stays attached.
func TestFromEML_MergedFilePastALimit(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	file := func(name, text string) string {
		return emailOf("\nMessage", "Content-Type: application/octet-stream; name="+name+"\nContent-Disposition: attachment\n\n"+text)
	}
	var big bytes.Buffer
	if err := png.Encode(&big, image.NewGray(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	many := []string{"\nMessage"}
	for range 400 {
		many = append(many, "Content-Type: text/plain; name=a.txt\nContent-Disposition: attachment\n\nx")
	}
	picture := "Content-Transfer-Encoding: base64\nContent-Type: image/png; name=a.png\nContent-Disposition: attachment\n\n" + base64.StdEncoding.EncodeToString(big.Bytes())
	for name, tc := range map[string]struct {
		src    string
		limits models.Limits
		opts   []EmailOption
		field  string
		want   error
		names  string
	}{
		"text":           {file("a.txt", strings.Repeat("x", 4096)), models.Limits{MaxConvertInputBytes: 1024}, nil, "MaxConvertInputBytes", ErrConvertInputTooLarge, `attachment "a.txt"`},
		"memory":         {file("a.txt", strings.Repeat("some words of a file\n", 40_000)), models.Limits{MaxConvertMemoryBytes: 8 << 20}, nil, "MaxConvertMemoryBytes", ErrConvertMemoryBudget, `attachment "a.txt"`},
		"strict picture": {emailOf("\nMessage", picture), models.Limits{MaxImagePixels: 1000}, []EmailOption{WithStrictLimits()}, "MaxImagePixels", ErrImageTooLarge, `attachment "a.png"`},
		"many files":     {emailOf(many...), models.Limits{MaxConvertMemoryBytes: 24 << 20}, nil, "MaxConvertMemoryBytes", ErrConvertMemoryBudget, "files to merge"},
		"damaged":        {file("a.docx", "x"), models.Limits{}, nil, "", nil, ""},
	} {
		opts := append([]EmailOption{fonts, WithEmailAttachments(models.EmailAttachmentsMerged), WithConvertLimits(tc.limits)}, tc.opts...)
		var out bytes.Buffer
		rep, err := FromEML(strings.NewReader(tc.src), opts...).WriteTo(t.Context(), &out)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
			continue
		}
		if tc.want == nil {
			if len(rep.Warnings) != 1 || rep.Warnings[0].Code != models.WarningContentUnsupported {
				t.Errorf("%s: warnings %v, want the file that stays attached", name, rep.Warnings)
			}
			continue
		}
		var limit *LimitError
		if !errors.As(err, &limit) || limit.Field != tc.field || !strings.Contains(err.Error(), tc.names) || out.Len() != 0 {
			t.Errorf("%s: %v with %d bytes written, want the file and %s", name, err, out.Len(), tc.field)
		}
	}
}

// TestFromEML_MergedUnderAPool merges under a pool smaller than what the
// steps need together: no step waits for what another of the same
// conversion holds, and the bytes are those written alone.
func TestFromEML_MergedUnderAPool(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	src := emailOf("\nMessage", "Content-Type: text/html; name=a.html\nContent-Disposition: attachment\n\n"+strings.Repeat("<p>Some text of a file</p>", 400), "Content-Type: application/x; name=b.bin\n\n"+strings.Repeat("x", 1<<20))
	write := func(ctx context.Context) []byte {
		var out bytes.Buffer
		if _, err := FromEML(strings.NewReader(src), fonts, WithEmailAttachments(models.EmailAttachmentsMerged)).WriteTo(ctx, &out); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	alone := write(t.Context())
	pool := NewMemoryPool(4 << 20)
	if !bytes.Equal(alone, write(ContextWithMemoryPool(t.Context(), pool))) {
		t.Error("the bytes under a pool differ")
	}
	if held := pool.Stats().Held; held != 0 {
		t.Errorf("the pool still holds %d bytes", held)
	}
}

func TestFromEML_Refusals(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	for _, tc := range []struct {
		name string
		src  string
		opts []EmailOption
		want error
	}{
		{"no message", "Dear all,\r\n", nil, ErrConvertMalformed},
		{"text past the cap", emailOf("\n" + strings.Repeat("x", 4096)), []EmailOption{WithConvertLimits(models.Limits{MaxConvertInputBytes: 1024})}, ErrConvertInputTooLarge},
		{"pages past the cap", emailOf("Content-Type: text/html\n\n<p style='break-after:page'>a<p>b"), []EmailOption{WithConvertLimits(models.Limits{MaxConvertPages: 1})}, ErrConvertTooManyPages},
		{"file past the caps", emailOf("\nx", "Content-Type: application/x; name=a\n\n"+strings.Repeat("0123456789abcdef", 1<<12)), []EmailOption{WithConvertLimits(models.Limits{MaxConvertInputBytes: 1 << 15, MaxConvertOutputBytes: 1 << 14})}, ErrConvertInputTooLarge},
	} {
		for _, mode := range []models.EmailAttachments{models.EmailAttachmentsEmbedded, models.EmailAttachmentsMerged} {
			var out bytes.Buffer
			opts := append([]EmailOption{fonts, WithEmailAttachments(mode)}, tc.opts...)
			if _, err := FromEML(strings.NewReader(tc.src), opts...).WriteTo(t.Context(), &out); !errors.Is(err, tc.want) || !IsInvalidInput(err) {
				t.Errorf("%s, mode %d: %v, want %v", tc.name, mode, err, tc.want)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, mode := range []models.EmailAttachments{models.EmailAttachmentsEmbedded, models.EmailAttachmentsMerged} {
		if _, err := FromEML(strings.NewReader(emailOf("\nx")), fonts, WithEmailAttachments(mode)).WriteTo(ctx, &bytes.Buffer{}); !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled, mode %d: %v", mode, err)
		}
	}
}

// TestFromEML_RemotePictures checks that nothing is fetched without a
// client.
func TestFromEML_RemotePictures(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	_, rep := openConverted(t, t.Context(), FromEML(strings.NewReader(emailOf("Content-Type: text/html\n\n<img src='https://track.example/o.gif' alt=''>x")), fonts))
	if len(rep.Warnings) != 1 || rep.Warnings[0].Code != models.WarningResourceNoNetwork {
		t.Errorf("warnings %+v", rep.Warnings)
	}
}

func TestFromMSG(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	src := cfbtest.Build(t, 3, []cfbtest.Entry{
		{Name: "__properties_version1.0", Data: make([]byte, 32)},
		{Name: "__substg1.0_0037001E", Data: []byte("Saved subject")},
		{Name: "__substg1.0_10130102", Data: []byte("<p>Saved <b>body</b></p>")},
		{Name: "__attach_version1.0_#00000000", Entries: []cfbtest.Entry{
			{Name: "__properties_version1.0", Data: make([]byte, 8)},
			{Name: "__substg1.0_3707001E", Data: []byte("a.txt")},
			{Name: "__substg1.0_37010102", Data: []byte("file")},
		}},
	})
	r, rep := openConverted(t, t.Context(), FromMSG(bytes.NewReader(src), fonts))
	text, err := r.ExtractText(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(strings.Fields(text), " "), "Saved subject Attachments: a.txt (4 B) Saved body"; got != want || len(rep.Warnings) != 0 {
		t.Errorf("text %q, want %q; report %+v", got, want, rep)
	}
	if got := attached(t, r); !slices.Equal(got, []string{"a.txt"}) {
		t.Errorf("attached %q", got)
	}
	if _, err := FromEML(bytes.NewReader(src), fonts).WriteTo(t.Context(), &bytes.Buffer{}); !errors.Is(err, ErrConvertMalformed) || !strings.Contains(err.Error(), ".msg") {
		t.Errorf("a .msg file read as .eml: %v", err)
	}
}

// TestFromMSG_RichText prints a message written in rich text with its
// formatting, its list labels, its tables and its links, under the options and
// the limits of an HTML body.
func TestFromMSG_RichText(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	rich := `{\rtf1\ansi Dear {\b\fs40 Ada},\par\pard{\listtext *\tab}\ls1\li360\fi-360 item\par\pard` +
		`\trowd\cellx2000\cellx4000\intbl one\cell two\cell\row\pard{\field{\*\fldinst HYPERLINK "https://example.com/"}{\fldrslt link}}\par}`
	head := binary.LittleEndian.AppendUint32(nil, uint32(len(rich)+12))
	head = binary.LittleEndian.AppendUint32(head, uint32(len(rich)))
	src := cfbtest.Build(t, 3, []cfbtest.Entry{
		{Name: "__properties_version1.0", Data: make([]byte, 32)},
		{Name: "__substg1.0_0037001E", Data: []byte("Rich")},
		{Name: "__substg1.0_1000001E", Data: []byte("the plain text")},
		{Name: "__substg1.0_10090102", Data: append(append(head, "MELA\x00\x00\x00\x00"...), rich...)},
	})
	r, rep := openConverted(t, t.Context(), FromMSG(bytes.NewReader(src), fonts, WithUserStylesheet("p{margin-left:30pt!important}")))
	text, err := r.ExtractText(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(strings.Fields(text), " "), "Rich Dear Ada, * item one two link"; got != want || len(rep.Warnings) != 0 {
		t.Errorf("text %q, want %q; report %+v", got, want, rep)
	}
	glyphs, err := r.ExtractTextElements(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	sizes := map[float64]bool{}
	for _, g := range glyphs {
		sizes[g.FontSize] = true
	}
	if !sizes[20] {
		t.Errorf("font sizes %v, want the 20 points of the name", sizes)
	}
	if links, err := r.ExtractAnnotations(t.Context(), 1); err != nil || len(links) != 1 || links[0].Subtype != "Link" {
		t.Errorf("annotations %+v, %v; want the link", links, err)
	}
	small := WithConvertLimits(models.Limits{MaxConvertInputBytes: 64})
	if _, err := FromMSG(bytes.NewReader(src), fonts, small).WriteTo(t.Context(), &bytes.Buffer{}); !errors.Is(err, ErrConvertInputTooLarge) {
		t.Errorf("past the text limit: %v", err)
	}
}

// TestFromEML_CentredTables places a table in a centred cell as browsers do:
// the table is centred, and its text starts at its left.
func TestFromEML_CentredTables(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	const table = `<table width="300" cellspacing="0" cellpadding="0"><tr><td>x</td></tr></table>`
	left := (models.PaperA4.Width - 225) / 2
	for name, tc := range map[string]struct {
		body   string
		centre bool
	}{
		"cell":      {`<table width="100%"><tr><td align="center">` + table + `</td></tr></table>`, false},
		"center":    {`<center>` + table + `</center>`, false},
		"div":       {`<div align="center"><div>` + table + `</div></div>`, false},
		"css, kept": {`<center><div style="text-align:center">` + table + `</div></center>`, true},
	} {
		r, _ := openConverted(t, t.Context(), FromEML(strings.NewReader(emailOf("Content-Type: text/html\n\n<!DOCTYPE html>"+tc.body)), fonts))
		glyphs, err := r.ExtractTextElements(t.Context(), 1)
		if err != nil || len(glyphs) == 0 {
			t.Fatalf("%s: %d glyphs, %v", name, len(glyphs), err)
		}
		last := glyphs[len(glyphs)-1]
		want := left
		if tc.centre {
			want = (models.PaperA4.Width - last.Width) / 2
		}
		if last.Text != "x" || last.X < want-2 || last.X > want+2 {
			t.Errorf("%s: %q at %.1f, want %.1f", name, last.Text, last.X, want)
		}
	}
}

// TestFromEML_LargeAttachmentsUnderALowLimit converts a message several times
// the memory limit: its source and its attachments go through temp files, the
// bytes are those written with room to spare, and the budget's peak does not
// follow the message's size.
func TestFromEML_LargeAttachmentsUnderALowLimit(t *testing.T) {
	t.Parallel()
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	fonts := WithConvertFontDirs(convertFontDir(t))
	r := rand.New(rand.NewPCG(1, 1))
	message := func(n int) string {
		noise := make([]byte, n)
		for i := range noise {
			noise[i] = byte(r.Uint32())
		}
		return emailOf("\nMessage", "Content-Type: application/zip; name=a.zip\nContent-Transfer-Encoding: base64\n\n"+base64.StdEncoding.EncodeToString(noise),
			"Content-Type: text/plain; name=b.txt\nContent-Disposition: attachment\n\n"+strings.Repeat("some words\n", n/11))
	}
	write := func(src string, l models.Limits, at models.EmailAttachments) ([]byte, int64) {
		dir := t.TempDir()
		var tr *limits.Trace
		var out bytes.Buffer
		if _, err := FromEML(strings.NewReader(src), fonts, WithEmailAttachments(at), WithConvertLimits(l), WithConvertTempDir(dir), withBudgetTrace(&tr)).WriteTo(t.Context(), &out); err != nil {
			t.Fatal(err)
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
			t.Errorf("%d files left behind, %v", len(left), err)
		}
		peak, _ := tr.Peak()
		return out.Bytes(), peak
	}
	src := message(24 << 20)
	low := models.Limits{MaxConvertMemoryBytes: 24 << 20}
	want, _ := write(src, models.Limits{}, models.EmailAttachmentsEmbedded)
	got, peak := write(src, low, models.EmailAttachmentsEmbedded)
	if !bytes.Equal(got, want) {
		t.Error("the bytes under a low limit differ")
	}
	if _, small := write(message(6<<20), low, models.EmailAttachmentsEmbedded); peak > small+1<<20 {
		t.Errorf("a message four times as large peaks at %d bytes, the small one at %d", peak, small)
	}
}
