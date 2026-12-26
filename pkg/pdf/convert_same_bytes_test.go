package pdf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sameBytesCorpus is the directory of the converter corpora's committed
// sources, from this package.
const sameBytesCorpus = "../../test/integration/corpus/litho"

// sameBytesCases are the conversions [TestConvert_SameBytesOnEveryMachine]
// pins: text, tables, pictures, gradients, charts and effect bitmaps in
// every format. path is a document or a source directory under
// [sameBytesCorpus]; an Office Open XML case names the directory of its
// parts, zipped by the test.
var sameBytesCases = []struct {
	format testFormat
	path   string
	want   string
}{
	{formatHTML, "html/sources/grid-invoice", "9f0ac9667c994e1f2551d12ea3a2948d5fa3b42e835befab5cc556027b303c19"},
	{formatHTML, "html/sources/backgrounds", "2a6a721f730a80b8d7385bac988d9a2b6f039881513e48dd2bea6762aa4e818c"},
	{formatHTML, "html/sources/images", "f16103f55a83ff1a267e1019dfab389f380f3cca5c94e75085a57fadfe9067f7"},
	{formatHTML, "html/sources/svg", "b6ef2ffe5cc191d354a3e1dad1808923ea6b0b79285c5cd0b8c72bba43aa6804"},
	{formatHTML, "html/sources/filter-drop-shadow", "56ee5783840f22cd8694eef1cd457ae305a9c168ce6ab97232824a2bd08e4b0d"},
	{formatHTML, "html/sources/text-shadow-blur", "d5c0e45f14f65246ef2165e2c7fb56b32fc68a5641bd0ab6e7f089a342bbfb26"},
	{formatMarkdown, "html/sources/markdown-table-align", "b88a91e1a8ef2e7b7ad44c3072df94756d3321fadad63d19f74071b53dde1422"},
	{formatText, "", "6f3c8df66a0708372696b0b885bd7458977b5b2324ef64fe1c4b231d115763a2"},
	{formatCSV, "csv/sources/paper-table", "9ca2742a5ae3b35d5ac7cd80caad306c37d6352febfb8365ef6deab321b301fc"},
	{formatDOCX, "docx/parts/charts-line-area", "f3e99ae83507ddc83a9016a55465edcb1d807ff01ed9e860db12d93932576184"},
	{formatDOCX, "docx/parts/sink-report", "1b69ea9110cec738d0035bf7ac1c41d5883680be3c5ec6f68d03288d956be3a9"},
	{formatDOCX, "docx/parts/shapes-effects-3d", "9cf327d3d5c925c0cb5ea9614b9f7200bb8251c8945e1239f5fdbfc8e90642d1"},
	{formatXLSX, "xlsx/parts/real_dashboard", "21d942f8af3e454b5f2d835c1443a022038304b3b2f3ed3f2f4173d88d18331a"},
	{formatXLSX, "xlsx/parts/charts_pie_doughnut", "14a8546c4fbb035259defcfe246f54f5c495e74b6016fb6f1771056e116658d7"},
	{formatPPTX, "pptx/parts/chart-pie", "dae109ad12b87d57cdf226f480d414f112faef824964b782a5ba3486f76ee89a"},
	{formatPPTX, "pptx/parts/chart-3d", "b6152527aeddc2357943d87c4111ae0ff511f26d665cadfc9a21c09bea3e7090"},
	{formatPPTX, "pptx/parts/fill-gradient", "3ed9cfdaccacc7876a817ad504eb8465e024a31065d0c5bae96a286995570d44"},
	{formatPPTX, "pptx/parts/effects-glow-softedge-reflection", "b66082d1db7df2dced05d003357c91a460f0e6e0e036c1ae57314cdd1cda800c"},
	{formatODT, "odt/sources/mixed-sections", "5ba0b4f21ba02c75e2b82ccdcaeefdc9879a4c308feb12e052c8c54f588054f6"},
	{formatODS, "ods/sources/mixed-sheets", "6925e483bd8885ac92e5f9868dd6dc7dff5cf11a5ecb309959fb3c26625c9e8e"},
	{formatODP, "odp/sources/wide-deck", "e568f779b96fccb5ab0e25240796b50177ca43358644758c3eb4a055d5ec1244"},
}

// sameBytesText is the source of the plain text case.
const sameBytesText = "Identical input gives identical bytes.\n\tTabbed line\nA line long enough to wrap at the right margin of the default page, so that the converter breaks it once at least, and then once more for good measure.\n"

// TestConvert_SameBytesOnEveryMachine converts a fixed set of documents
// with the fonts of testdata/fonts and compares the SHA-256 of each PDF
// with the one pinned for it. Every machine must write these bytes: amd64,
// arm64, 386 and arm, whatever the CPU. A pin moves only with a change
// that means to move that conversion's output; the change then states why
// and sets the new pin, which the test prints, on every machine that runs
// it. A pin that moves on one machine alone is a fault: an expression
// whose result depends on the machine (see detmath's
// TestPackages_FuseNoMultiplyAdd).
func TestConvert_SameBytesOnEveryMachine(t *testing.T) {
	t.Parallel()
	fonts, err := filepath.Abs(filepath.Join("testdata", "fonts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range sameBytesCases {
		name := string(tc.format)
		if tc.path != "" {
			name += " " + filepath.Base(tc.path)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := sameBytesConvert(t, tc.format, tc.path, fonts)
			sum := sha256.Sum256(data)
			if got := hex.EncodeToString(sum[:]); got != tc.want {
				t.Errorf("%s: SHA-256 %s, pinned %s", name, got, tc.want)
			}
		})
	}
}

// sameBytesConvert converts the case at path and returns the PDF.
func sameBytesConvert(t *testing.T, format testFormat, path, fonts string) []byte {
	t.Helper()
	ctx := context.Background()
	var c *Conversion
	switch format {
	case formatText:
		c = FromText(strings.NewReader(sameBytesText), WithConvertFontDirs(fonts))
	case formatHTML, formatMarkdown:
		dir := filepath.Join(sameBytesCorpus, path)
		name := "index.html"
		if format == formatMarkdown {
			name = "index.md"
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if format == formatMarkdown {
			c = FromMarkdown(bytes.NewReader(src), WithConvertFontDirs(fonts), WithResources(os.DirFS(dir)))
		} else {
			c = FromHTML(bytes.NewReader(src), WithConvertFontDirs(fonts), WithResources(os.DirFS(dir)))
		}
	case formatDOCX, formatXLSX, formatPPTX:
		c = fromFormat(format, bytes.NewReader(sameBytesZip(t, filepath.Join(sameBytesCorpus, path))), WithConvertFontDirs(fonts))
	default:
		dir := filepath.Join(sameBytesCorpus, path)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var doc string
		for _, e := range entries {
			if !e.IsDir() && e.Name() != "options.json" {
				doc = filepath.Join(dir, e.Name())
			}
		}
		src, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		c = fromFormat(format, bytes.NewReader(src), WithConvertFontDirs(fonts))
	}
	var out bytes.Buffer
	if _, err := c.WriteTo(ctx, &out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// sameBytesZip returns the package of the parts under dir.
func sameBytesZip(t *testing.T, dir string) []byte {
	t.Helper()
	parts := make(map[string]string)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel == "options.json" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		parts[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return zipParts(t, parts)
}
