package compliance

import (
	"context"
	"maps"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/typography/encodings"
)

// TestPredefinedEncodingNames_AreBuiltOnce checks that a predefined encoding's
// names are read without building them again, and that a font whose
// /Differences change some leaves them as they are for every other font.
func TestPredefinedEncodingNames_AreBuiltOnce(t *testing.T) {
	ctx := context.Background()
	doc, _ := objsDocPDF(t, "<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>")
	want := encodingGlyphNames("WinAnsiEncoding", encodings.WinAnsiEncoding)
	if built := testing.AllocsPerRun(10, func() { predefinedEncodingNames("WinAnsiEncoding") }); built > 0 {
		t.Errorf("reading the names allocates %v times", built)
	}
	font := ast.PdfDict{"Encoding": ast.PdfDict{
		"BaseEncoding": ast.PdfName("WinAnsiEncoding"),
		"Differences":  ast.PdfArray{ast.PdfInt('A'), ast.PdfName("alpha")},
	}}
	for name, names := range map[string]map[byte]string{
		"resolveSimpleFontEncoding": resolveSimpleFontEncoding(ctx, doc, font),
		"predefinedEncodingTable":   predefinedEncodingTable(ctx, doc, font),
		"UnembeddedFontGlyphNames":  UnembeddedFontGlyphNames(ctx, doc, font),
	} {
		if names['A'] != "alpha" || names['B'] != "B" {
			t.Errorf("%s names A %q and B %q", name, names['A'], names['B'])
		}
	}
	if !maps.Equal(predefinedEncodingNames("WinAnsiEncoding"), want) {
		t.Error("the /Differences of a font changed the names of the encoding")
	}
}
