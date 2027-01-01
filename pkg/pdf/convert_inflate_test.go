package pdf

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_PackagesInflateWithinTheBudget checks, in every package format,
// that a part compressed as far as deflate goes converts, and that a picture
// that inflates past the memory budget fails the conversion with the limit that
// raises it, whatever the ratio.
func TestConvert_PackagesInflateWithinTheBudget(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	pad := func(size int) func(name, part string) string {
		return func(name, part string) string {
			switch {
			case name == "word/document.xml", name == "content.xml", strings.HasSuffix(name, "/worksheets/sheet1.xml"), name == "ppt/slides/slide1.xml", name == "c0.xhtml":
				at := strings.LastIndex(part, "</")
				return part[:at] + strings.Repeat(" ", size) + part[at:]
			case strings.HasSuffix(name, "/worksheets/sheet1.bin"):
				// Records no reader knows, before the last one.
				at, unknown := len(part)-len(xlsbRecord(130)), xlsbRecord(3000)
				return part[:at] + strings.Repeat(unknown, size/len(unknown)) + part[at:]
			}
			return part
		}
	}
	for _, f := range everyFormats {
		src := f.pages(t, 1)
		if f.encrypt != nil && !bytes.HasPrefix(src, []byte("PK")) {
			src = packFlatODF(t, src)
		}
		if !bytes.HasPrefix(src, []byte("PK")) {
			continue
		}
		t.Run(f.String(), func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if _, err := f.from(bytes.NewReader(editParts(t, src, pad(8<<20))), fonts).WriteTo(t.Context(), &out); err != nil {
				t.Fatalf("a part of 8 MiB of spaces: %v", err)
			}
			if text := firstPageText(t, out.Bytes()); !strings.Contains(text, "page1") {
				t.Errorf("the first page shows %q", text)
			}
		})
	}
	emf := string(rectangleEMF()) + strings.Repeat("\x00", 40<<20)
	docx := pngPictureDOCX(t, []byte(emf))
	_, err := FromDOCX(bytes.NewReader(docx), fonts, WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 32 << 20})).WriteTo(t.Context(), &bytes.Buffer{})
	var limit *LimitError
	if !errors.As(err, &limit) || limit.Field != "MaxConvertMemoryBytes" || !errors.Is(err, ErrConvertMemoryBudget) {
		t.Errorf("a picture of %d bytes in a package of %d under 32 MiB: %v", len(emf), len(docx), err)
	}
}
