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
	{formatHTML, "html/sources/grid-invoice", "263b90004f441f1ceafc9c5a227d96cbdbd849fc7d1494364acf5fc0bbc93ad5"},
	{formatHTML, "html/sources/backgrounds", "fae8f724a07ab553634be9b5dbd50bbd31fa7205ddb8a52e77460e2c22b40185"},
	{formatHTML, "html/sources/images", "8f6a0775789f4c877bc8ccb14cdacd11642b1486e6e8a0128982562904c5a63d"},
	{formatHTML, "html/sources/svg", "f3261f47b55a625eecd03e153d9e7f51bd3fd98e5a90928d70e9100f38ab3ae5"},
	{formatHTML, "html/sources/filter-drop-shadow", "a5c4cc39be80df89472018fd9034d3a4c4f1963ce3da42bf6d28dfd221fdce70"},
	{formatHTML, "html/sources/text-shadow-blur", "49a4e03201d0852ed693f2da6d9f4d88b368bf1fe866ce88c4791afe0020c0f9"},
	{formatMarkdown, "html/sources/markdown-table-align", "9f68bee353d3fe7788695ab4e5fe0b3d333346dd4f2a1400e2292d0a16e41a10"},
	{formatText, "", "fda2ee99d82a071d95f93a46c06f6cd1804d240b2d6370f29856113c2abe26f3"},
	{formatCSV, "csv/sources/paper-table", "45b4820b8af537b273d470b447bbbb4b3165c547fee8af27f879bbd22f400989"},
	{formatDOCX, "docx/parts/charts-line-area", "f3540375c178937c9f6d4a454ce639acc06b9bc8d65b1f2632e98a98f1121865"},
	{formatDOCX, "docx/parts/sink-report", "b58b1a76ca615189f3fe579b6ff5952d5167161bccdc33b8ca030beb6b3b0c7b"},
	{formatDOCX, "docx/parts/shapes-effects-3d", "d86ead496b575c728f016e6f49aee41666b764b7c9fcb25a1f8de9a9bac88dfd"},
	{formatXLSX, "xlsx/parts/real_dashboard", "81a4009198faf612ad86c47760bff828428dcfcc764a552cf5074fe1d0ef346f"},
	{formatXLSX, "xlsx/parts/charts_pie_doughnut", "a1c44bfa13fdfdf77d71f70888948bf97b54f0375829cc300ce2de87760dc851"},
	{formatPPTX, "pptx/parts/chart-pie", "13b17ebf2178ce54766cddaf9ea3ae460c5ac27c7e91bf84e3141e75ffda0f43"},
	{formatPPTX, "pptx/parts/chart-3d", "8aec1e9d3337b8ee8a97c55ebaf9023eee1dd27cdcca1b8fe2c2dd59a161d961"},
	{formatPPTX, "pptx/parts/fill-gradient", "d12e145f1c0ad8326939f98225f396ee26e9de1dacfce012717ded250e1b61ef"},
	{formatPPTX, "pptx/parts/effects-glow-softedge-reflection", "932fd16da167a1660ffce1319ac0e976b231ce9449f55ef1b0e305d9fc800aa3"},
	{formatODT, "odt/sources/mixed-sections", "28db8020ea2011618a206b393fb75c240de5cbdb17967a4f59e12bde36f6208d"},
	{formatODS, "ods/sources/mixed-sheets", "891100c6e3a38d9bbe7b34595ce75bfb9e651666e82ea0d52f90cbcbdb966351"},
	{formatODP, "odp/sources/wide-deck", "7d9f5f71383b60563c20f7f05bbfa902ec679b25c331762ce013fa5874920f53"},
	{formatODG, "odg/sources/paper-drawing", "94f20e1e638a3106ae835f8a5106c1d6ad5e2cc64089c22353041f77ec9e914b"},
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
