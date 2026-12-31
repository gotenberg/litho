package typography

import (
	"bytes"
	"compress/zlib"
	"context"
	"log/slog"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/plugins"
)

// decodeCounter is a filter that counts the streams it decodes.
type decodeCounter struct{ n int }

func (*decodeCounter) FilterName() string { return "CountDecode" }

func (c *decodeCounter) Decode(data []byte, _ map[string]any) ([]byte, error) {
	c.n++
	return slices.Clone(data), nil
}

// programDoc opens a page whose font, object 4, embeds program as its
// /FontFile2, object 8, a stream of the dictionary entries given.
func programDoc(t *testing.T, program []byte, streamDict string) (*document.Document, *decodeCounter, ast.PdfDict) {
	t.Helper()
	data := programPitchPDF(10, "TrueType", "FontFile2", streamDict, program, "/FirstChar 32 /LastChar 32 /Widths [600]", "/Encoding /WinAnsiEncoding")
	doc, err := document.NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	c := &decodeCounter{}
	doc.Filters = filter.NewDecoder([]plugins.FilterDecoder{c}, doc.Limits())
	font, err := document.ResolveDict(t.Context(), doc, ast.PdfIndirectRef{ObjectNum: 4})
	if err != nil {
		t.Fatal(err)
	}
	return doc, c, font
}

// hmtxOf reads the font of doc and returns the glyphs its program measures.
func hmtxOf(ctx context.Context, t *testing.T, doc *document.Document, dict ast.PdfDict) map[uint16]uint16 {
	t.Helper()
	font, err := ResolveFont(ctx, doc, dict)
	if err != nil {
		t.Fatal(err)
	}
	return font.HmtxWidths
}

// TestFontProgramDecodedOnce pins that reading a font decodes its program once,
// whatever takes it there, and that a document that holds another program under
// its number reads that one.
func TestFontProgramDecodedOnce(t *testing.T) {
	t.Parallel()
	program := fontbuild.TrueType{PostScriptName: "TestMono", Family: "TestMono", Subfamily: "Regular", Glyphs: programPitchGlyphs(), NotdefAdvance: 600}.Build()
	doc, c, dict := programDoc(t, program, "/Filter /CountDecode")
	if widths := hmtxOf(t.Context(), t, doc, dict); c.n != 1 || widths[1] != 600 {
		t.Errorf("the font program was decoded %d times and measures glyph 1 at %d, want once and 600", c.n, widths[1])
	}

	glyphs := programPitchGlyphs()
	for i := range glyphs {
		glyphs[i].Advance = 700
	}
	wider := fontbuild.TrueType{PostScriptName: "TestMono", Family: "TestMono", Subfamily: "Regular", Glyphs: glyphs, NotdefAdvance: 700}.Build()
	fork := doc.ForkStaged(map[int]ast.PdfObject{8: ast.NewStream(ast.PdfDict{}, wider)})
	if widths := hmtxOf(t.Context(), t, fork, dict); widths[1] != 700 {
		t.Errorf("the staged font program measures glyph 1 at %d, want 700", widths[1])
	}
}

// TestDamagedFontProgramNotCached pins that a program cut short in its deflate
// data reads by what decodes and stays out of the document's cache, where the
// compliance checks would take it for a sound one.
func TestDamagedFontProgramNotCached(t *testing.T) {
	t.Parallel()
	program := fontbuild.TrueType{PostScriptName: "TestMono", Family: "TestMono", Subfamily: "Regular", Glyphs: programPitchGlyphs(), NotdefAdvance: 600}.Build()
	var deflated bytes.Buffer
	w := zlib.NewWriter(&deflated)
	if _, err := w.Write(append(program, make([]byte, 1<<16)...)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{{"whole", deflated.Bytes(), true}, {"cut", deflated.Bytes()[:deflated.Len()-20], false}} {
		doc, _, dict := programDoc(t, tc.data, "/Filter /FlateDecode")
		if widths := hmtxOf(t.Context(), t, doc, dict); widths[1] != 600 {
			t.Errorf("%s: glyph 1 measures %d, want 600", tc.name, widths[1])
		}
		if _, ok := doc.CachedFontProgram(8); ok != tc.want {
			t.Errorf("%s: the program is cached: %v, want %v", tc.name, ok, tc.want)
		}
	}
}
