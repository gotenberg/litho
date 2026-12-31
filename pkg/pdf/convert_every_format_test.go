package pdf

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"io"
	"io/fs"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf16"

	"github.com/gotenberg/litho/internal/cfbtest"
	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/internal/officetest"
	"github.com/gotenberg/litho/pkg/models"
)

// everyFormat holds one constructor of a [Conversion] and the sources that
// put it in the situations of [TestConvert_SameOutcomeInEveryFormat].
type everyFormat struct {
	// constructor is its name, file the format of its file where it reads
	// several, and from what it makes of a source.
	constructor, file string
	from              func(io.Reader, ...ConvertOption) *Conversion
	// pages returns a source of n pages, the i-th showing "page<i>".
	pages func(t *testing.T, n int) []byte
	// empty returns a source of the format that holds nothing to print, nil
	// for a format whose file of no bytes is one.
	empty func(t *testing.T) []byte
	// described returns a source that states the title "T", the author
	// "A", the subject "S", the keywords "k1, k2" and the language "de",
	// nil for a format that states none of them. lacks lists what a format
	// that states the others does not.
	described func(t *testing.T) []byte
	lacks     []string
	// undeclared returns a source of 8-bit text whose encoding it does not
	// declare, nil for a format whose text always is.
	undeclared func(t *testing.T) []byte
	// untitled is the title of a source that states none.
	untitled string
	// cells returns a source of n cells, nil for a format without any.
	cells func(t *testing.T, n int) []byte
	// nested returns a source of one page showing "page1" with n elements
	// nested in one another, nil for a format without any.
	nested func(t *testing.T, n int) []byte
	// encrypt returns the source src opened with password, nil for a format
	// that takes none.
	encrypt func(t *testing.T, src []byte, password string) []byte

	// anyBytes marks a format any bytes are a source of.
	anyBytes bool
	// drawn marks a format whose pages are pictures, which show no text and
	// need no font.
	drawn bool
	// single marks a format whose file is one page.
	single bool
	// names marks a format that shows the name of its file.
	names bool
}

// nestedOr returns the source of n nested elements, nil for a format without
// any.
func (f everyFormat) nestedOr(t *testing.T, n int) []byte {
	if f.nested == nil {
		return nil
	}
	return f.nested(t, n)
}

func (f everyFormat) String() string { return strings.TrimSpace(f.constructor + " " + f.file) }

// everyFormats lists every constructor. A new one takes a row here, and
// [TestConvert_EveryFormatIsListed] fails without it.
var everyFormats = []everyFormat{
	{
		constructor: "FromText", anyBytes: true,
		from:       func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatText, r, o...) },
		undeclared: func(*testing.T) []byte { return []byte("a\xa0b") },
		pages: func(_ *testing.T, n int) []byte {
			return []byte(repeated(n, "\f", "page%d"))
		},
	},
	{
		constructor: "FromHTML", anyBytes: true,
		from:       func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatHTML, r, o...) },
		undeclared: func(*testing.T) []byte { return []byte("a\xa0b") },
		pages: func(_ *testing.T, n int) []byte {
			return []byte(repeated(n, "", `<p style="break-before: page">page%d</p>`))
		},
		described: func(*testing.T) []byte {
			return []byte(`<html lang="de"><head><title>T</title><meta name="author" content="A"><meta name="description" content="S"><meta name="keywords" content="k1, k2"></head><body>x`)
		},
		nested: func(_ *testing.T, n int) []byte {
			return []byte("<html><body>" + wrapped(n-2, "<div>", "</div>", "page1") + "</body></html>")
		},
	},
	{
		constructor: "FromMarkdown", anyBytes: true,
		from:       func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatMarkdown, r, o...) },
		undeclared: func(*testing.T) []byte { return []byte("a\xa0b") },
		pages: func(_ *testing.T, n int) []byte {
			return []byte(repeated(n, "\n\n", `<p style="break-before: page">page%d</p>`))
		},
		nested: func(_ *testing.T, n int) []byte { return []byte(wrapped(n-2, "<div>", "</div>", "page1")) },
	},
	{
		constructor: "FromDOCX",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatDOCX, r, o...) },
		encrypt:     encryptOOXML,
		pages: func(t *testing.T, n int) []byte {
			return wordDOCX(t, repeated(n, "", `<w:p><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:t>page%d</w:t></w:r></w:p>`))
		},
		empty:     func(t *testing.T) []byte { return wordDOCX(t, "") },
		described: func(t *testing.T) []byte { return describedOOXML(t, testDOCX(t), "word/document.xml") },
		nested: func(t *testing.T, n int) []byte {
			return wordDOCX(t, wrapped(n-5, `<w:customXml w:element="e">`, `</w:customXml>`, `<w:p><w:r><w:t>page1</w:t></w:r></w:p>`))
		},
	},
	{
		constructor: "FromODT",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatODT, r, o...) },
		encrypt:     encryptFlatODF,
		pages: func(_ *testing.T, n int) []byte {
			return []byte(wordODT(`<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`,
				repeated(n, "", `<text:p text:style-name="P1">page%d</text:p>`)))
		},
		empty:     func(*testing.T) []byte { return []byte(wordODT("", "")) },
		described: func(*testing.T) []byte { return describedODF(testODT("", "")) },
		nested: func(_ *testing.T, n int) []byte {
			return []byte(wordODT("", wrapped(n-4, `<text:section>`, `</text:section>`, `<text:p>page1</text:p>`)))
		},
	},
	{
		constructor: "FromRTF",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatRTF, r, o...) },
		pages: func(_ *testing.T, n int) []byte {
			return []byte(`{\rtf1\ansi\deff0{\fonttbl{\f0 Times New Roman;}}` + repeated(n, "", `\pard\pagebb page%d\par`) + `}`)
		},
		empty: func(*testing.T) []byte { return []byte(`{\rtf1\ansi}`) },
		described: func(*testing.T) []byte {
			return []byte(`{\rtf1\ansi\deflang1031{\info{\title T}{\author A}{\subject S}{\keywords k1, k2}}x}`)
		},
	},
	{
		constructor: "FromXLSX",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatXLSX, r, o...) },
		encrypt:     encryptOOXML,
		cells: func(t *testing.T, n int) []byte {
			return sheetXLSX(t, `<sheetData>`+strings.Repeat(`<row>`+strings.Repeat(`<c><v>1</v></c>`, 100)+`</row>`, n/100)+`<row>`+strings.Repeat(`<c><v>1</v></c>`, n%100)+`</row></sheetData>`)
		},
		pages: func(t *testing.T, n int) []byte {
			return sheetXLSX(t, `<sheetData>`+repeated(n, "", `<row r="%[1]d"><c r="A%[1]d" t="inlineStr"><is><t>page%[1]d</t></is></c></row>`)+`</sheetData>`+
				`<rowBreaks>`+repeated(n-1, "", `<brk id="%d" man="1" max="16383"/>`)+`</rowBreaks>`)
		},
		empty:     func(t *testing.T) []byte { return sheetXLSX(t, `<sheetData/>`) },
		described: func(t *testing.T) []byte { return describedOOXML(t, testXLSX(t), "xl/workbook.xml") },
		nested: func(t *testing.T, n int) []byte {
			return sheetXLSX(t, `<sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>page1</t></is></c></row></sheetData>`+wrapped(n-1, `<extLst>`, `</extLst>`, ""))
		},
	},
	{
		constructor: "FromXLSX", file: "XLSB",
		from:    func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatXLSX, r, o...) },
		encrypt: encryptOOXML,
		cells: func(t *testing.T, n int) []byte {
			var b strings.Builder
			for i := range n {
				if i%100 == 0 {
					b.WriteString(xlsbRow(i / 100))
				}
				b.WriteString(xlsbRecord(5, uint32(i%100), uint32(0), 1.0)) // BrtCellReal
			}
			return sheetXLSB(t, b.String(), "")
		},
		pages: func(t *testing.T, n int) []byte {
			var rows, breaks strings.Builder
			for i := range n {
				rows.WriteString(xlsbRow(i) + xlsbRecord(6, uint32(0), uint32(0), fmt.Sprintf("page%d", i+1))) // BrtCellSt
				if i > 0 {
					breaks.WriteString(xlsbRecord(396, uint32(i), uint32(0), uint32(16383), uint32(1), uint32(0))) // BrtBrk
				}
			}
			return sheetXLSB(t, rows.String(), xlsbRecord(392, uint32(n-1), uint32(n-1))+breaks.String()+xlsbRecord(393))
		},
		empty: func(t *testing.T) []byte { return sheetXLSB(t, "", "") },
		described: func(t *testing.T) []byte {
			return describedOOXML(t, sheetXLSB(t, xlsbRow(0)+xlsbRecord(6, uint32(0), uint32(0), "x"), ""), "xl/workbook.bin")
		},
	},
	{
		constructor: "FromODS",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatODS, r, o...) },
		encrypt:     encryptFlatODF,
		cells: func(_ *testing.T, n int) []byte {
			return []byte(flatODF("spreadsheet", "", "", fmt.Sprintf(`<office:spreadsheet><table:table table:name="S">`+
				`<table:table-row table:number-rows-repeated="%d"><table:table-cell office:value-type="string"><text:p>1</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet>`, n)))
		},
		pages: func(_ *testing.T, n int) []byte {
			return []byte(flatODF("spreadsheet", `<style:style style:name="ro1" style:family="table-row"><style:table-row-properties fo:break-before="page"/></style:style>`, "",
				`<office:spreadsheet><table:table table:name="S">`+
					repeated(n, "", `<table:table-row table:style-name="ro1"><table:table-cell office:value-type="string"><text:p>page%d</text:p></table:table-cell></table:table-row>`)+
					`</table:table></office:spreadsheet>`))
		},
		empty: func(*testing.T) []byte {
			return []byte(flatODF("spreadsheet", "", "", `<office:spreadsheet><table:table table:name="S"/></office:spreadsheet>`))
		},
		described: func(*testing.T) []byte { return describedODF(testODS("", "", "", 1)) },
		nested: func(_ *testing.T, n int) []byte {
			return []byte(flatODF("spreadsheet", "", "", `<office:spreadsheet><table:table table:name="S">`+wrapped(n-7, `<table:table-row-group>`, `</table:table-row-group>`,
				`<table:table-row><table:table-cell office:value-type="string"><text:p>page1</text:p></table:table-cell></table:table-row>`)+`</table:table></office:spreadsheet>`))
		},
	},
	{
		constructor: "FromCSV", anyBytes: true, names: true,
		from:       func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatCSV, r, o...) },
		undeclared: func(*testing.T) []byte { return []byte("a\xa0b") },
		cells:      func(_ *testing.T, n int) []byte { return bytes.Repeat([]byte("1\n"), n) },
		pages: func(t *testing.T, n int) []byte {
			// CSV has no page break: an A4 page holds 50 to 60 records.
			var b strings.Builder
			for i := range n {
				b.WriteString(strings.Repeat(fmt.Sprintf("page%d\n", i+1), 50))
			}
			return []byte(b.String())
		},
	},
	{
		constructor: "FromPPTX",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatPPTX, r, o...) },
		encrypt:     encryptOOXML,
		pages: func(t *testing.T, n int) []byte {
			return editParts(t, slidesPPTX(t, n), func(name, part string) string {
				page := strings.TrimSuffix(strings.TrimPrefix(name, "ppt/slides/slide"), ".xml")
				return strings.ReplaceAll(part, "Roadmap", "page"+page)
			})
		},
		empty:     func(t *testing.T) []byte { return slidesPPTX(t, 0) },
		described: func(t *testing.T) []byte { return describedOOXML(t, testPPTX(t), "ppt/presentation.xml") },
		nested: func(t *testing.T, n int) []byte {
			return editParts(t, slidesPPTX(t, 1), func(name, part string) string {
				if name == "ppt/slides/slide1.xml" {
					part = strings.Replace(part, "</p:sld>", wrapped(n-1, `<p:extLst>`, `</p:extLst>`, "")+"</p:sld>", 1)
				}
				return strings.ReplaceAll(part, "Roadmap", "page1")
			})
		},
	},
	{
		constructor: "FromODP",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatODP, r, o...) },
		encrypt:     encryptFlatODF,
		pages: func(_ *testing.T, n int) []byte {
			return []byte(presentationODP(repeated(n, "", `<draw:page draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="10cm" svg:height="3cm"><draw:text-box><text:p>page%d</text:p></draw:text-box></draw:frame></draw:page>`)))
		},
		empty:     func(*testing.T) []byte { return []byte(presentationODP("")) },
		described: func(*testing.T) []byte { return describedODF(testODP("28cm", "21cm")) },
		nested: func(_ *testing.T, n int) []byte {
			return []byte(presentationODP(`<draw:page draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="10cm" svg:height="3cm"><draw:text-box><text:p>` +
				wrapped(n-7, `<text:span>`, `</text:span>`, "page1") + `</text:p></draw:text-box></draw:frame></draw:page>`))
		},
	},
	{
		constructor: "FromODG",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatODG, r, o...) },
		encrypt:     encryptFlatODF,
		pages: func(_ *testing.T, n int) []byte {
			return []byte(drawingODG(repeated(n, "", `<draw:page draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="10cm" svg:height="3cm"><draw:text-box><text:p>page%d</text:p></draw:text-box></draw:frame></draw:page>`)))
		},
		empty:     func(*testing.T) []byte { return []byte(drawingODG("")) },
		described: func(*testing.T) []byte { return describedODF(asDrawing(testODP("28cm", "21cm"))) },
		nested: func(_ *testing.T, n int) []byte {
			return []byte(drawingODG(`<draw:page draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="10cm" svg:height="3cm"><draw:text-box><text:p>` +
				wrapped(n-7, `<text:span>`, `</text:span>`, "page1") + `</text:p></draw:text-box></draw:frame></draw:page>`))
		},
	},
	{
		constructor: "FromEPUB",
		from:        func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatEPUB, r, o...) },
		pages: func(t *testing.T, n int) []byte {
			bodies := make([]string, n)
			for i := range bodies {
				bodies[i] = fmt.Sprintf("<p>page%d</p>", i+1)
			}
			return bookOf(t, "", bodies...)
		},
		empty: func(t *testing.T) []byte { return bookOf(t, "", "") },
		described: func(t *testing.T) []byte {
			return bookOf(t, `<dc:title>T</dc:title><dc:creator>A</dc:creator><dc:description>S</dc:description><dc:subject>k1</dc:subject><dc:subject>k2</dc:subject><dc:language>de</dc:language>`, "<p>x</p>")
		},
		undeclared: func(t *testing.T) []byte { return bookOf(t, "", "<p>a\xa0b</p>") },
		nested:     func(t *testing.T, n int) []byte { return bookOf(t, "", wrapped(n-2, "<div>", "</div>", "page1")) },
	},
	{
		constructor: "FromEML", untitled: "(No subject)", lacks: []string{"Subject", "Keywords"},
		from: func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatEML, r, o...) },
		pages: func(_ *testing.T, n int) []byte {
			return []byte("MIME-Version: 1.0\nContent-Type: text/html\n\n" + repeated(n, `<p style="break-before: page">`, "page%d"))
		},
		empty: func(*testing.T) []byte { return []byte("MIME-Version: 1.0\n\n") },
		described: func(*testing.T) []byte {
			return []byte("From: A <a@example.com>\nSubject: T\nContent-Language: de\n\nx")
		},
		undeclared: func(*testing.T) []byte { return []byte("MIME-Version: 1.0\n\na\xa0b") },
		nested: func(_ *testing.T, n int) []byte {
			b := []byte("MIME-Version: 1.0\n")
			for i := range n {
				b = fmt.Appendf(b, "Content-Type: multipart/mixed; boundary=b%d.\n\n--b%d.\n", i, i)
			}
			return append(b, "\npage1\n"...)
		},
	},
	{
		constructor: "FromMSG", untitled: "(No subject)", lacks: []string{"Subject", "Keywords", "Language"},
		from: func(r io.Reader, o ...ConvertOption) *Conversion { return fromFormat(formatMSG, r, o...) },
		pages: func(t *testing.T, n int) []byte {
			return messageOf(t, cfbtest.Entry{Name: "__substg1.0_10130102", Data: []byte(repeated(n, `<p style="break-before: page">`, "page%d"))})
		},
		empty: func(t *testing.T) []byte { return messageOf(t) },
		described: func(t *testing.T) []byte {
			return messageOf(t, cfbtest.Entry{Name: "__substg1.0_0037001E", Data: []byte("T")}, cfbtest.Entry{Name: "__substg1.0_0C1A001E", Data: []byte("A")})
		},
		undeclared: func(t *testing.T) []byte {
			return messageOf(t, cfbtest.Entry{Name: "__substg1.0_1000001E", Data: []byte("a\xa0b")})
		},
		nested: func(t *testing.T, n int) []byte {
			return messageOf(t, cfbtest.Entry{Name: "__substg1.0_10130102", Data: []byte("<html><body>" + wrapped(n-2, "<div>", "</div>", "page1") + "</body></html>")})
		},
	},
	{
		constructor: "FromImage", file: "TIFF", drawn: true, from: fromImage,
		pages: func(_ *testing.T, n int) []byte {
			page := imagetest.TIFFPage{Image: image.NewGray(image.Rect(0, 0, 4, 4)), Compression: imagetest.TIFFNone}
			return imagetest.TIFF(slices.Repeat([]imagetest.TIFFPage{page}, n), nil)
		},
	},
	{
		constructor: "FromImage", file: "EMF", drawn: true, single: true, from: fromImage,
		pages: func(*testing.T, int) []byte { return rectangleEMF() },
	},
	{
		constructor: "FromImage", file: "WMF", drawn: true, single: true, from: fromImage,
		pages: func(*testing.T, int) []byte { return rectangleWMF() },
	},
	{
		constructor: "FromImage", file: "SVGZ", drawn: true, single: true, from: fromImage,
		pages: func(t *testing.T, _ int) []byte {
			return gzipped(t, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="30"><rect width="20" height="10"/></svg>`))
		},
		nested: func(t *testing.T, n int) []byte {
			return gzipped(t, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="30">`+wrapped(n-2, "<g>", "</g>", `<rect width="20" height="10"/>`)+`</svg>`))
		},
	},
}

func fromImage(r io.Reader, o ...ConvertOption) *Conversion {
	return FromImage(r, optionsAs[ImageOption](o)...)
}

// rectangleWMF returns a WMF drawing of one rectangle, without a placeable
// record ([MS-WMF] 2.3).
func rectangleWMF() []byte {
	var b []byte
	for _, v := range []uint16{
		1, 9, 0x300, 31, 0, 0, 7, 0, 0, // header: 31 words, the largest record of 7
		4, 0, 0x0103, 8, // META_SETMAPMODE, anisotropic
		5, 0, 0x020C, 50, 100, // META_SETWINDOWEXT
		7, 0, 0x041B, 40, 90, 10, 10, // META_RECTANGLE
		3, 0, 0, // META_EOF
	} {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	return b
}

func gzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// bookOf returns an EPUB of the metadata elements meta, with a chapter for
// each of bodies.
func bookOf(t *testing.T, meta string, bodies ...string) []byte {
	t.Helper()
	files := []string{
		"mimetype", "application/epub+zip",
		"META-INF/container.xml", `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf"/></rootfiles></container>`,
	}
	var manifest, spine string
	for i, body := range bodies {
		manifest += fmt.Sprintf(`<item id="c%[1]d" href="c%[1]d.xhtml" media-type="application/xhtml+xml"/>`, i)
		spine += fmt.Sprintf(`<itemref idref="c%d"/>`, i)
		files = append(files, fmt.Sprintf("c%d.xhtml", i), `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>c</title></head><body>`+body+`</body></html>`)
	}
	return zipOf(t, append(files, "book.opf", `<package xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" version="3.0"><metadata>`+
		meta+`</metadata><manifest>`+manifest+`</manifest><spine>`+spine+`</spine></package>`))
}

// messageOf returns an MSG of the properties props.
func messageOf(t *testing.T, props ...cfbtest.Entry) []byte {
	t.Helper()
	return cfbtest.Build(t, 3, append([]cfbtest.Entry{{Name: "__properties_version1.0", Data: make([]byte, 32)}}, props...))
}

func encryptOOXML(t *testing.T, src []byte, password string) []byte {
	return officetest.EncryptOOXML(t, src, password)
}

// encryptFlatODF returns the flat document src as a package encrypted with
// password.
func encryptFlatODF(t *testing.T, src []byte, password string) []byte {
	t.Helper()
	return officetest.EncryptODF(t, packFlatODF(t, src), password, officetest.ODFOptions{})
}

// packFlatODF returns the flat document src as a package.
func packFlatODF(t *testing.T, src []byte) []byte {
	t.Helper()
	_, mime, _ := strings.Cut(string(src), `office:mimetype="`)
	mime, _, _ = strings.Cut(mime, `"`)
	content := strings.ReplaceAll(string(src), "office:document ", "office:document-content ")
	content = strings.ReplaceAll(content, "</office:document>", "</office:document-content>")
	head, rest, _ := strings.Cut(content, "<office:master-styles>")
	_, rest, _ = strings.Cut(rest, "</office:master-styles>")
	styles := strings.ReplaceAll(string(src), "office:document ", "office:document-styles ")
	styles, _, _ = strings.Cut(styles, "<office:body>")
	return zipOf(t, []string{
		"mimetype", mime, "content.xml", head + rest, "styles.xml", styles + "</office:document-styles>",
		"META-INF/manifest.xml", `<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"/>`,
	})
}

// wrapped returns inner between n times open and n times end.
func wrapped(n int, open, end, inner string) string {
	return strings.Repeat(open, n) + inner + strings.Repeat(end, n)
}

// repeated returns format printed with 1 to n, joined with sep.
func repeated(n int, sep, format string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf(format, i+1)
	}
	return strings.Join(parts, sep)
}

// editParts returns the package pkg with each part as edit returns it.
func editParts(t *testing.T, pkg []byte, edit func(name, part string) string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{}
	for _, f := range zr.File {
		b, err := fs.ReadFile(zr, f.Name)
		if err != nil {
			t.Fatal(err)
		}
		parts[f.Name] = edit(f.Name, string(b))
	}
	return zipParts(t, parts)
}

// sheetXLSX returns an XLSX of one sheet whose worksheet holds body.
func sheetXLSX(t *testing.T, body string) []byte {
	t.Helper()
	return editParts(t, testXLSX(t), func(name, part string) string {
		if name != "xl/worksheets/sheet1.xml" {
			return part
		}
		return `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` + body + `</worksheet>`
	})
}

// sheetXLSB returns a binary workbook ([MS-XLSB]) of one sheet, of the records
// rows and, after them, more.
func sheetXLSB(t *testing.T, rows, more string) []byte {
	t.Helper()
	return zipParts(t, map[string]string{
		"[Content_Types].xml": `<Types ` + ctNS + `><Default Extension="bin" ContentType="application/vnd.ms-excel.sheet.binary.macroEnabled.main"/>` + ctXML +
			`<Override PartName="/xl/worksheets/sheet1.bin" ContentType="application/vnd.ms-excel.worksheet"/></Types>`,
		"_rels/.rels":                `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relDoc + `" Target="xl/workbook.bin"/></Relationships>`,
		"xl/workbook.bin":            xlsbRecord(131) + xlsbRecord(143) + xlsbRecord(156, uint32(0), uint32(1), "rId1", "Sales") + xlsbRecord(144) + xlsbRecord(132),
		"xl/_rels/workbook.bin.rels": `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relR + `worksheet" Target="worksheets/sheet1.bin"/></Relationships>`,
		"xl/worksheets/sheet1.bin":   xlsbRecord(129) + xlsbRecord(145) + rows + xlsbRecord(146) + more + xlsbRecord(130),
	})
}

// xlsbRow returns the record of the row i, counted from 0 ([MS-XLSB], BrtRowHdr).
func xlsbRow(i int) string {
	return xlsbRecord(0, uint32(i), uint32(0), uint16(300), uint16(0), uint8(0), uint32(0)) //nolint:gosec // a row of a test
}

// xlsbRecord returns a record of the type typ ([MS-XLSB] 2.1.4), of fields of
// their own size, a string as an XLWideString.
func xlsbRecord(typ int, fields ...any) string {
	var b []byte
	for _, f := range fields {
		if s, ok := f.(string); ok {
			u := utf16.Encode([]rune(s))
			b = binary.LittleEndian.AppendUint32(b, uint32(len(u))) //nolint:gosec // a text of a test
			f = u
		}
		b, _ = binary.Append(b, binary.LittleEndian, f)
	}
	head := []byte{byte(typ)}
	if typ >= 0x80 {
		head = []byte{byte(typ) | 0x80, byte(typ >> 7)}
	}
	return string(append(binary.AppendUvarint(head, uint64(len(b))), b...))
}

// presentationODP returns a flat ODP of the draw:page elements pages.
func presentationODP(pages string) string {
	return flatODF("presentation", pageLayout("PM1", "28cm", "21cm", ""),
		`<style:master-page style:name="Default" style:page-layout-name="PM1"/>`, `<office:presentation>`+pages+`</office:presentation>`)
}

// drawingODG returns a flat ODG of the draw:page elements pages.
func drawingODG(pages string) string { return asDrawing(presentationODP(pages)) }

// describedOOXML returns the package pkg, whose main part is main, with the
// core properties [everyFormat.described] wants.
func describedOOXML(t *testing.T, pkg []byte, main string) []byte {
	t.Helper()
	return withPictureParts(t, pkg, map[string]string{
		"_rels/.rels": `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relDoc + `" Target="` + main + `"/>` +
			`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/></Relationships>`,
		"docProps/core.xml": `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/">` +
			`<dc:title>T</dc:title><dc:creator>A</dc:creator><cp:lastModifiedBy>B</cp:lastModifiedBy><dc:subject>S</dc:subject><cp:keywords>k1, k2</cp:keywords><dc:language>de</dc:language></cp:coreProperties>`,
	})
}

// describedODF returns the flat document doc with the metadata
// [everyFormat.described] wants.
func describedODF(doc string) []byte {
	return []byte(strings.Replace(doc, `<office:automatic-styles>`,
		`<office:meta xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:meta="urn:oasis:names:tc:opendocument:xmlns:meta:1.0"><dc:title>T</dc:title>`+
			`<meta:initial-creator>A</meta:initial-creator><dc:creator>B</dc:creator><dc:subject>S</dc:subject><meta:keyword>k1</meta:keyword><meta:keyword>k2</meta:keyword>`+
			`<dc:language>de</dc:language></office:meta><office:automatic-styles>`, 1))
}

// TestConvert_EveryFormatIsListed checks that everyFormats holds every
// exported function of the package that returns a [Conversion].
func TestConvert_EveryFormatIsListed(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !fn.Name.IsExported() || fn.Type.Results == nil {
				continue
			}
			if star, ok := fn.Type.Results.List[0].Type.(*ast.StarExpr); ok {
				if id, ok := star.X.(*ast.Ident); ok && id.Name == "Conversion" {
					want = append(want, fn.Name.Name)
				}
			}
		}
	}
	var got []string
	for _, f := range everyFormats {
		got = append(got, f.constructor)
	}
	slices.Sort(want)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, want) {
		t.Errorf("everyFormats lists %v, want %v", got, want)
	}
}

// TestConvert_SameOutcomeInEveryFormat puts every constructor in the same
// situations and checks one outcome for each: the error, the caller's or
// the host's, or the pages printed with the codes of the warnings. A format
// that differs has its field of [everyFormat], and its reason in the godoc
// of its constructor.
func TestConvert_SameOutcomeInEveryFormat(t *testing.T) {
	t.Parallel()
	fonts := t.TempDir()
	fontDir := WithConvertFontDirs(convertFontDir(t))
	limit := func(l models.Limits) ConvertOption { return WithConvertLimits(l) }
	most := func(n int) ConvertOption { return limit(models.Limits{MaxConvertPages: n}) }
	const guessed = models.WarningEncodingGuessed
	for _, tc := range []struct {
		name string
		// n is the pages of the source, which a format of one page has when
		// it is 1; src returns another one, nil for a format without it.
		n    int
		src  func(*testing.T, everyFormat) []byte
		opts []ConvertOption
		// err is the error, message what it says after the name of the
		// format, "" for anything, field the limit that raises it, "" for
		// none, and host that it is the host's; else
		// pages is how many pages print, the first showing page<first>, and
		// codes are the codes of the warnings.
		err          error
		message      string
		field        string
		host         bool
		pages, first int
		codes        []models.ConvertWarningCode
		// but returns another error or none for a format that differs.
		but func(f everyFormat, err error) error
	}{
		{name: "a document", n: 3, pages: 3, first: 1},
		{name: "a page", n: 1, pages: 1, first: 1},
		{name: "a document under strict limits", n: 3, opts: []ConvertOption{WithStrictLimits()}, pages: 3, first: 1},
		{name: "as many pages as the limit", n: 3, opts: []ConvertOption{most(3), WithStrictLimits()}, pages: 3, first: 1},
		{name: "past the page limit", n: 4, opts: []ConvertOption{most(2)}, err: ErrConvertTooManyPages, message: "too many pages: more than 2; raise Limits.MaxConvertPages", field: "MaxConvertPages"},
		{name: "past the page limit under strict limits", n: 4, opts: []ConvertOption{most(2), WithStrictLimits()}, err: ErrConvertTooManyPages, message: "too many pages: more than 2; raise Limits.MaxConvertPages", field: "MaxConvertPages"},
		{name: "a range within the page limit", n: 4, opts: []ConvertOption{most(2), WithPageRanges("1")}, err: ErrConvertTooManyPages, message: "too many pages: more than 2; raise Limits.MaxConvertPages", field: "MaxConvertPages"},
		{name: "a range past the page limit", n: 4, opts: []ConvertOption{most(2), WithPageRanges("2-")}, err: ErrConvertTooManyPages, message: "too many pages: more than 2; raise Limits.MaxConvertPages", field: "MaxConvertPages"},
		{
			name: "cells past the memory budget", opts: []ConvertOption{limit(models.Limits{MaxConvertMemoryBytes: 16 << 20})}, err: ErrConvertMemoryBudget, field: "MaxConvertMemoryBytes",
			src: func(t *testing.T, f everyFormat) []byte {
				if f.cells == nil {
					return nil
				}
				return f.cells(t, 100_000)
			},
		},
		{
			name: "elements nested as deep as the limit", opts: []ConvertOption{limit(models.Limits{MaxConvertDepth: 100})}, pages: 1, first: 1,
			src: func(t *testing.T, f everyFormat) []byte { return f.nestedOr(t, 100) },
		},
		{
			name: "elements nested past the depth limit", opts: []ConvertOption{limit(models.Limits{MaxConvertDepth: 100})}, err: ErrConvertInputTooLarge, field: "MaxConvertDepth",
			src: func(t *testing.T, f everyFormat) []byte { return f.nestedOr(t, 101) },
		},
		{name: "past the input limit", n: 1, opts: []ConvertOption{limit(models.Limits{MaxConvertInputBytes: 1, MaxConvertOutputBytes: 1})}, err: ErrConvertInputTooLarge, field: "MaxConvertInputBytes"},
		{name: "past the memory budget", n: 1, opts: []ConvertOption{limit(models.Limits{MaxConvertMemoryBytes: 1})}, err: ErrConvertMemoryBudget, field: "MaxConvertMemoryBytes"},
		{name: "past the output limit", n: 1, opts: []ConvertOption{limit(models.Limits{MaxConvertOutputBytes: 100})}, err: ErrConvertOutputTooLarge, field: "MaxConvertOutputBytes"},
		{
			name: "nothing to print", pages: 1,
			src: func(t *testing.T, f everyFormat) []byte {
				if f.empty == nil {
					return []byte{}
				}
				return f.empty(t)
			},
			but: func(f everyFormat, _ error) error {
				if f.drawn {
					return ErrConvertMalformed // A picture file of no bytes is no picture.
				}
				return nil
			},
		},
		{
			name: "no bytes", src: func(*testing.T, everyFormat) []byte { return []byte{} }, err: ErrConvertMalformed, pages: 1,
			but: anyBytesConvert,
		},
		{
			name: "another format", src: func(*testing.T, everyFormat) []byte { return []byte("no such document") }, err: ErrConvertMalformed, pages: 1,
			but: anyBytesConvert,
		},
		{
			name: "an encoding not declared", pages: 1, codes: []models.ConvertWarningCode{guessed},
			src: func(t *testing.T, f everyFormat) []byte {
				if f.undeclared == nil {
					return nil
				}
				return f.undeclared(t)
			},
		},
		{
			name: "no font", n: 1, opts: []ConvertOption{WithConvertFontDirs(fonts)}, err: ErrConvertNoFonts, host: true, pages: 1,
			but: func(f everyFormat, err error) error {
				if f.drawn {
					return nil
				}
				return err
			},
		},
		{name: "a range of no page", n: 1, opts: []ConvertOption{WithPageRanges("99")}, err: ErrInvalidPageRange},
		{name: "a range that excludes every page", n: 1, opts: []ConvertOption{WithPageRanges("!1-")}, err: ErrInvalidPageRange},
		{name: "no page range", n: 1, opts: []ConvertOption{WithPageRanges("x")}, err: ErrInvalidPageRange},
		{name: "a version not written", n: 1, opts: []ConvertOption{WithConvertVersion("3.0")}, err: ErrInvalidConvertOptions},
		{name: "no language tag", n: 1, opts: []ConvertOption{WithDefaultLanguage("not a tag")}, err: ErrInvalidConvertOptions},
		{name: "a paper of no size", n: 1, opts: []ConvertOption{WithPaper(models.Paper{Width: 1, Height: 1})}, err: ErrInvalidPageSize},
		{name: "a limit out of range", n: 1, opts: []ConvertOption{limit(models.Limits{MaxConvertPages: -1})}, err: ErrInvalidLimits},
	} {
		for _, f := range everyFormats {
			if tc.n > 1 && f.single {
				continue
			}
			t.Run(tc.name+"/"+f.String(), func(t *testing.T) {
				t.Parallel()
				var src []byte
				if tc.src == nil {
					src = f.pages(t, tc.n)
				} else if src = tc.src(t, f); src == nil {
					t.Skip("the format has no such source")
				}
				want := tc.err
				if tc.but != nil {
					want = tc.but(f, want)
				}
				var out bytes.Buffer
				c := f.from(bytes.NewReader(src), append([]ConvertOption{fontDir}, tc.opts...)...)
				rep, err := c.WriteTo(t.Context(), &out)
				if want != nil {
					if !errors.Is(err, want) || IsInvalidInput(err) == tc.host || out.Len() != 0 {
						t.Errorf("%v, the caller's %t, %d bytes written, want %v, the caller's %t", err, IsInvalidInput(err), out.Len(), want, !tc.host)
					}
					if message := "converting " + c.kind.name() + ": " + tc.message; tc.message != "" && err != nil && err.Error() != message {
						t.Errorf("the error says %q, want %q", err, message)
					}
					var limit *LimitError
					if got := errors.As(err, &limit); got != (tc.field != "") || got && limit.Field != tc.field {
						t.Errorf("%v: %+v, want the limit %q", err, limit, tc.field)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var codes []models.ConvertWarningCode
				for _, w := range rep.Warnings {
					codes = append(codes, w.Code)
				}
				if rep.Pages != tc.pages || !slices.Equal(codes, tc.codes) {
					t.Errorf("%d pages, warnings %+v, want %d and %v", rep.Pages, rep.Warnings, tc.pages, tc.codes)
				}
				if tc.first > 0 && !f.drawn {
					if text := firstPageText(t, out.Bytes()); !strings.Contains(text, fmt.Sprintf("page%d", tc.first)) {
						t.Errorf("the first page shows %q, want page%d", text, tc.first)
					}
				}
			})
		}
	}
}

// TestConvert_RunsOnceInEveryFormat checks that a [Conversion] refuses a
// second run.
func TestConvert_RunsOnceInEveryFormat(t *testing.T) {
	t.Parallel()
	for _, f := range everyFormats {
		c := f.from(bytes.NewReader(f.pages(t, 1)), WithConvertFontDirs(convertFontDir(t)))
		if _, err := c.WriteTo(t.Context(), io.Discard); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if _, err := c.WriteTo(t.Context(), io.Discard); !errors.Is(err, ErrConversionReused) {
			t.Errorf("%s: a second run: %v, want ErrConversionReused", f, err)
		}
	}
}

// TestConvert_SamePasswordOutcomeInEveryFormat opens an encrypted document
// of every format that takes a password without it, with another one and
// with it, and gives a document that is not encrypted one.
func TestConvert_SamePasswordOutcomeInEveryFormat(t *testing.T) {
	t.Parallel()
	const password = "p\u00e4ss"
	n := 0
	for _, f := range everyFormats {
		if f.encrypt == nil {
			continue
		}
		n++
		plain := f.pages(t, 1)
		locked := f.encrypt(t, plain, password)
		for _, tc := range []struct {
			name, password string
			src            []byte
			want           error
		}{
			{"no password", "", locked, ErrConvertEncrypted},
			{"another password", "other", locked, ErrConvertEncrypted},
			{"its password", password, locked, nil},
			{"a password it does not need", password, plain, nil},
		} {
			var out bytes.Buffer
			_, err := f.from(bytes.NewReader(tc.src), WithConvertFontDirs(convertFontDir(t)), convertOption(WithOfficePassword(tc.password).(officeOption))).WriteTo(t.Context(), &out)
			if !errors.Is(err, tc.want) || tc.want != nil && (!IsInvalidInput(err) || out.Len() != 0) {
				t.Errorf("%s, %s: %v, %d bytes written, want %v", f, tc.name, err, out.Len(), tc.want)
				continue
			}
			if err == nil && !strings.Contains(firstPageText(t, out.Bytes()), "page1") {
				t.Errorf("%s, %s: the first page does not show page1", f, tc.name)
			}
		}
	}
	if n != 8 {
		t.Errorf("%d formats take a password, want the eight Office and OpenDocument ones", n)
	}
}

// anyBytesConvert is the difference of the formats any bytes are a source
// of.
func anyBytesConvert(f everyFormat, err error) error {
	if f.anyBytes {
		return nil
	}
	return err
}

// firstPageText returns the text of the first page of the file data.
func firstPageText(t *testing.T, data []byte) string {
	t.Helper()
	r, err := Open(t.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close() //nolint:errcheck // test reader
	text, err := r.ExtractText(t.Context(), 1, WithArtifacts())
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// TestConvert_SameMetadataInEveryFormat checks what the PDF says of its
// document: the properties the source states, the author the one who
// created it, its language before the default one, and a date and a file
// name no field shows never.
func TestConvert_SameMetadataInEveryFormat(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	for _, f := range everyFormats {
		t.Run(f.String(), func(t *testing.T) {
			t.Parallel()
			convert := func(src []byte, opts ...ConvertOption) []byte {
				t.Helper()
				var out bytes.Buffer
				if _, err := f.from(bytes.NewReader(src), append(opts, fonts)...).WriteTo(t.Context(), &out); err != nil {
					t.Fatal(err)
				}
				return out.Bytes()
			}
			properties := func(data []byte) map[string]string {
				t.Helper()
				r, err := Open(t.Context(), bytes.NewReader(data), int64(len(data)))
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close() //nolint:errcheck // test reader
				m, err := r.Metadata(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			src := f.pages(t, 1)
			if m := properties(convert(src, WithDefaultLanguage("fr"))); m["Language"] != "fr" || m["Title"] != f.untitled || m["Author"] != "" {
				t.Errorf("properties %v, want the default language and the title %q alone", m, f.untitled)
			}
			opts := []ConvertOption{WithDate(time.Unix(1e9, 0))}
			if !f.names {
				opts = append(opts, WithSourceFileName("dir/name.ext"))
			}
			if !bytes.Equal(convert(src), convert(src, opts...)) {
				t.Error("a date or a file name no field shows changes the PDF")
			}
			if f.described == nil {
				return
			}
			m := properties(convert(f.described(t), WithDefaultLanguage("fr")))
			for key, want := range map[string]string{"Title": "T", "Author": "A", "Subject": "S", "Keywords": "k1, k2", "Language": "de"} {
				// RTF names a language with its region alone.
				if m[key] != want && (key != "Language" || !strings.HasPrefix(m[key], want+"-")) && !slices.Contains(f.lacks, key) {
					t.Errorf("%s %q, want %q", key, m[key], want)
				}
			}
		})
	}
}

// TestConvert_SamePictureOutcomeInEveryFormat converts a BMP and a WebP picture
// past MaxImagePixels, which no decoder reads reduced, in every format that
// holds pictures: the conversion fails naming the limit that raises it, with
// or without [WithStrictLimits].
func TestConvert_SamePictureOutcomeInEveryFormat(t *testing.T) {
	t.Parallel()
	lim := models.Limits{MaxImagePixels: 100}
	for format, data := range map[string][]byte{
		"BMP":  imagetest.BMP(image.NewGray(image.Rect(0, 0, 40, 30)), 24, 96),
		"WebP": webpFile(testPicture(40, 30)),
	} {
		for _, opts := range [][]ConvertOption{nil, {WithStrictLimits()}} {
			for name, conv := range reducedPictureConversions(t, data, lim, opts...) {
				_, err := conv().WriteTo(t.Context(), io.Discard)
				var le *LimitError
				if !errors.Is(err, ErrImageTooLarge) || !errors.Is(err, ErrConvertInputTooLarge) || !errors.As(err, &le) || le.Field != "MaxImagePixels" {
					t.Errorf("%s, %s, %d options: %v, want ErrImageTooLarge naming MaxImagePixels", format, name, len(opts), err)
				}
			}
		}
	}
}

// webpFile returns pic as a lossless WebP file.
func webpFile(pic image.Image) []byte {
	return imagetest.RIFFWebP(imagetest.Chunk{FourCC: "VP8L", Body: imagetest.VP8L(pic)})
}

// TestConvert_DrawsWebPInEveryFormat converts a WebP picture, still and
// animated, in every format that holds pictures: its pixels, those of the first
// frame, are the page's, without a warning.
func TestConvert_DrawsWebPInEveryFormat(t *testing.T) {
	t.Parallel()
	pic := testPicture(60, 30)
	for kind, data := range map[string][]byte{"still": webpFile(pic), "animated": imagetest.AnimatedWebP(pic, image.NewGray(pic.Rect))} {
		cases := reducedPictureConversions(t, data, models.Limits{})
		fonts := WithConvertFontDirs(convertFontDir(t))
		cases["rtf"] = func() *Conversion { return FromRTF(bytes.NewReader(jpegPictureRTF(data)), fonts) }
		cases["markdown"] = func() *Conversion {
			return FromMarkdown(strings.NewReader("![a](a.webp)"), fonts, WithResources(fstest.MapFS{"a.webp": {Data: data}}))
		}
		for name, conv := range cases {
			t.Run(kind+"/"+name, func(t *testing.T) {
				t.Parallel()
				var out bytes.Buffer
				rep, err := conv().WriteTo(t.Context(), &out)
				if err != nil {
					t.Fatal(err)
				}
				if len(rep.Warnings) > 0 {
					t.Errorf("warnings %+v", rep.Warnings)
				}
				r, err := Open(t.Context(), bytes.NewReader(out.Bytes()), int64(out.Len()))
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				images, err := r.ExtractImages(t.Context(), 1)
				if err != nil || len(images) != 1 {
					t.Fatalf("%d images, %v", len(images), err)
				}
				got, err := images[0].Decode(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				samePixels(t, got, pic, 0)
			})
		}
	}
}

// TestConvert_SameGradientInEveryODF draws the same rectangle of the
// gradients of ODF (16.42.1 draw:gradient) in a text, a spreadsheet, a
// presentation and a drawing: every colour of its stops, its border and its
// centre show where LibreOffice draws them, without a warning, and as much of
// the paper through each of them where the fill is translucent.
func TestConvert_SameGradientInEveryODF(t *testing.T) {
	t.Parallel()
	red, yellow, green, blue, violet := color.RGBA{255, 0, 0, 255}, color.RGBA{255, 255, 0, 255}, color.RGBA{0, 176, 80, 255}, color.RGBA{0, 112, 192, 255}, color.RGBA{112, 48, 160, 255}
	const stops = `<loext:gradient-stop svg:offset="0" loext:color-value="#ff0000"/><loext:gradient-stop svg:offset="0.25" loext:color-value="#ffff00"/>` +
		`<loext:gradient-stop svg:offset="0.5" loext:color-value="#00b050"/><loext:gradient-stop svg:offset="0.75" loext:color-value="#0070c0"/>` +
		`<loext:gradient-stop svg:offset="1" loext:color-value="#7030a0"/>`
	// at is a place of the 160 by 120 point box, in points.
	type want struct {
		at    [2]float64
		color color.RGBA
	}
	gradients := map[string]struct {
		attrs string
		want  []want
	}{
		"linear": {`draw:style="linear" draw:angle="90deg" draw:border="20%"`, []want{{[2]float64{16, 60}, red}, {[2]float64{64, 60}, yellow}, {[2]float64{96, 60}, green}, {[2]float64{128, 60}, blue}, {[2]float64{158, 60}, violet}}},
		"axial":  {`draw:style="axial" draw:angle="0deg" draw:border="20%"`, []want{{[2]float64{80, 60}, red}, {[2]float64{80, 48}, yellow}, {[2]float64{80, 36}, green}, {[2]float64{80, 84}, green}, {[2]float64{80, 24}, blue}, {[2]float64{80, 6}, violet}}},
		// The circle of half the diagonal, 100 points, and its border of 20.
		"radial": {`draw:style="radial" draw:cx="25%" draw:cy="50%" draw:border="20%"`, []want{{[2]float64{40, 60}, violet}, {[2]float64{60, 60}, blue}, {[2]float64{80, 60}, green}, {[2]float64{40, 20}, green}, {[2]float64{100, 60}, yellow}, {[2]float64{140, 60}, red}}},
		// The ellipse through the corners, 113 by 85 points either side of the
		// center. The ones within lose as much of their width as of their
		// height, the last a line 28 points either side.
		"ellipsoid": {`draw:style="ellipsoid" draw:cx="50%" draw:cy="50%"`, []want{{[2]float64{80, 60}, violet}, {[2]float64{100, 60}, violet}, {[2]float64{80 + 70/math.Sqrt2, 60}, blue}, {[2]float64{80 + 100/math.Sqrt2, 60}, green}, {[2]float64{80, 60 - 60/math.Sqrt2}, green}, {[2]float64{0.25, 0.25}, red}}},
		// The square of half the width, and the box itself, each ring as far
		// from the next on every side: the last of the box a line 20 points
		// either side.
		"square":      {`draw:style="square" draw:cx="50%" draw:cy="50%"`, []want{{[2]float64{80, 60}, violet}, {[2]float64{100, 60}, blue}, {[2]float64{80, 20}, green}, {[2]float64{120, 60}, green}, {[2]float64{20, 60}, yellow}, {[2]float64{159.75, 60}, red}}},
		"rectangular": {`draw:style="rectangular" draw:cx="50%" draw:cy="50%"`, []want{{[2]float64{90, 60}, violet}, {[2]float64{80, 45}, blue}, {[2]float64{80, 30}, green}, {[2]float64{130, 60}, green}, {[2]float64{15, 60}, yellow}, {[2]float64{159.75, 60}, red}}},
	}
	faded := func(c uint8) uint8 { return uint8((2*int(c) + 3*255) / 5) } // fits uint8
	const rect = `<draw:rect draw:style-name="g" text:anchor-type="paragraph" svg:x="20pt" svg:y="20pt" svg:width="160pt" svg:height="120pt"/>`
	layout := pageLayout("p", "10cm", "10cm", "")
	master := func(name string) string {
		return `<style:master-page style:name="` + name + `" style:page-layout-name="p"/>`
	}
	fonts := WithConvertFontDirs(convertFontDir(t))
	for kind, conv := range map[string]func(auto string) (doc string, from func(doc string) *Conversion){
		"text": func(auto string) (string, func(string) *Conversion) {
			return flatODF("text", auto, master("Standard"), `<office:text><text:p>`+rect+`</text:p></office:text>`), func(doc string) *Conversion { return FromODT(strings.NewReader(doc), fonts) }
		},
		"spreadsheet": func(auto string) (string, func(string) *Conversion) {
			return flatODF("spreadsheet", auto+`<style:style style:name="t" style:family="table" style:master-page-name="Default"/>`, master("Default"),
					`<office:spreadsheet><table:table table:name="S" table:style-name="t"><table:shapes>`+rect+`</table:shapes><table:table-column/><table:table-row><table:table-cell/></table:table-row></table:table></office:spreadsheet>`),
				func(doc string) *Conversion { return FromODS(strings.NewReader(doc), fonts) }
		},
		"presentation": func(auto string) (string, func(string) *Conversion) {
			return flatODF("presentation", auto, master("Default"), `<office:presentation><draw:page draw:master-page-name="Default">`+rect+`</draw:page></office:presentation>`), func(doc string) *Conversion { return FromODP(strings.NewReader(doc), fonts) }
		},
		"drawing": func(auto string) (string, func(string) *Conversion) {
			return flatODF("graphics", auto, master("Default"), `<office:drawing><draw:page draw:master-page-name="Default">`+rect+`</draw:page></office:drawing>`), func(doc string) *Conversion { return FromODG(strings.NewReader(doc), fonts) }
		},
	} {
		for name, g := range gradients {
			for _, opacity := range []string{"100%", "40%"} {
				// The rings, and as many pages again, take seconds to draw
				// under the detector, in the code the others run.
				if raceEnabled && (name == "ellipsoid" || name == "square" || name == "rectangular" || opacity != "100%") {
					continue
				}
				t.Run(kind+"/"+name+"/"+opacity, func(t *testing.T) {
					t.Parallel()
					doc, from := conv(layout + `<style:style style:name="g" style:family="graphic"><style:graphic-properties draw:stroke="none" draw:fill="gradient" draw:fill-gradient-name="g" draw:opacity="` + opacity + `"/></style:style>`)
					doc = strings.Replace(doc, `<office:automatic-styles>`, `<office:styles><draw:gradient xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0" draw:name="g" draw:start-color="#ff0000" draw:end-color="#7030a0" `+g.attrs+`>`+stops+`</draw:gradient></office:styles><office:automatic-styles>`, 1)
					var out bytes.Buffer
					rep, err := from(doc).WriteTo(t.Context(), &out)
					if err != nil {
						t.Fatal(err)
					}
					if len(rep.Warnings) > 0 {
						t.Errorf("warnings %+v", rep.Warnings)
					}
					r, err := Open(t.Context(), bytes.NewReader(out.Bytes()), int64(out.Len()))
					if err != nil {
						t.Fatal(err)
					}
					defer r.Close()
					// Four pixels a point, from the corner of what the page
					// shows.
					img := renderedPage(t, r, 1, 288)
					box := inkBox(img)
					if d := box.Size().Sub(image.Pt(640, 480)); max(d.X, -d.X, d.Y, -d.Y) > 2 {
						t.Fatalf("the shape covers %v, want 640 by 480 pixels", box)
					}
					for _, w := range g.want {
						if opacity != "100%" {
							w.color.R, w.color.G, w.color.B = faded(w.color.R), faded(w.color.G), faded(w.color.B)
						}
						got := color.RGBAModel.Convert(img.At(box.Min.X+int(4*w.at[0]), box.Min.Y+int(4*w.at[1]))).(color.RGBA)
						far := func(a, b uint8) bool { return max(a, b)-min(a, b) > 8 }
						if far(got.R, w.color.R) || far(got.G, w.color.G) || far(got.B, w.color.B) {
							t.Errorf("at %v: %v, want %v", w.at, got, w.color)
						}
					}
				})
			}
		}
	}
}

// inkBox returns the smallest rectangle of img that holds its pixels that are
// not white.
func inkBox(img image.Image) image.Rectangle {
	var box image.Rectangle
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			if r, g, b, _ := img.At(x, y).RGBA(); r+g+b < 3*0xffff {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return box
}

// TestConvert_DimensionLineReadsAsItsValue checks how a dimension line of a
// presentation and of a drawing is tagged: one nothing describes is a paragraph
// of its value, one with a title a Figure of that title, and neither leaves a
// residual for PDF/UA-1.
func TestConvert_DimensionLineReadsAsItsValue(t *testing.T) {
	t.Parallel()
	const style = `<style:style style:name="m" style:family="graphic"><style:graphic-properties draw:stroke="solid" draw:show-unit="true" draw:unit="cm"/></style:style>`
	line := func(y, title string) string {
		return `<draw:measure draw:style-name="m" svg:x1="2cm" svg:y1="` + y + `" svg:x2="8cm" svg:y2="` + y + `">` + title + `<text:p><text:measure text:kind="value"/></text:p></draw:measure>`
	}
	presentation := flatODF("presentation", style+pageLayout("p", "20cm", "20cm", ""), `<style:master-page style:name="M" style:page-layout-name="p"/>`,
		`<office:presentation><draw:page draw:master-page-name="M">`+line("4cm", "")+line("8cm", `<svg:title>Width of the door</svg:title>`)+`</draw:page></office:presentation>`)
	for format, src := range map[testFormat]string{formatODP: presentation, formatODG: asDrawing(presentation)} {
		out, rep, err := convertAndRemediate(t.Context(), fromFormat(format, strings.NewReader(src), WithConvertFontDirs(convertFontDir(t))), "1.4", "", models.PDFUA1, "en", "Door")
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if len(rep.Residual) > 0 {
			t.Errorf("%s: residual %v", format, rep.Residual)
		}
		if figures, titles := bytes.Count(out, []byte("/S /Figure")), bytes.Count(out, []byte("/Alt (Width of the door)")); figures != 1 || titles != 1 {
			t.Errorf("%s: %d figures, %d of them titled; want 1 and 1", format, figures, titles)
		}
	}
}
