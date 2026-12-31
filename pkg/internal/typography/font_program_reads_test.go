package typography

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/plugins"
)

// countingDecode is a filter that hands on its data and counts its runs.
type countingDecode struct{ runs int }

func (*countingDecode) FilterName() string { return "CountDecode" }

func (c *countingDecode) Decode(data []byte, _ map[string]any) ([]byte, error) {
	c.runs++
	return slices.Clone(data), nil
}

// TestResolveFont_DecodesTheProgramOnce resolves fonts whose metrics,
// encoding and Unicode values all come from the embedded program: the program
// is decoded once for them.
func TestResolveFont_DecodesTheProgramOnce(t *testing.T) {
	t.Parallel()

	ttf, err := os.ReadFile("../layout/testdata/Ahem.ttf")
	if err != nil {
		t.Fatal(err)
	}
	const descriptor = "<< /Type /FontDescriptor /FontName /Ahem /Flags 4 /FontFile2 3 0 R >>"
	for name, font := range map[string]string{
		"TrueType": "<< /Type /Font /Subtype /TrueType /BaseFont /Ahem /FontDescriptor " + descriptor + " >>",
		"Type0": "<< /Type /Font /Subtype /Type0 /BaseFont /Ahem /Encoding /Identity-H /DescendantFonts [" +
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Ahem /CIDToGIDMap /Identity " +
			"/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor " + descriptor + " >>] >>",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			data := fmt.Appendf(nil, "%%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n2 0 obj\n%s\nendobj\n"+
				"3 0 obj\n<< /Filter /CountDecode /Length %d >>\nstream\n%s\nendstream\nendobj\n"+
				"trailer\n<< /Size 4 /Root 1 0 R >>\n%%%%EOF\n", font, len(ttf), ttf)
			doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
			if err != nil {
				t.Fatal(err)
			}
			counter := &countingDecode{}
			doc.Filters = filter.NewDecoder([]plugins.FilterDecoder{counter}, doc.Limits())
			dict, err := document.ResolveDict(ctx, doc, ast.PdfIndirectRef{ObjectNum: 2})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ResolveFont(ctx, doc, dict); err != nil {
				t.Fatal(err)
			}
			if counter.runs != 1 {
				t.Errorf("the program was decoded %d times, want once", counter.runs)
			}
		})
	}
}
