package remediation

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// TestFixers_KeepNoOperationOfSoundContent reads one long page of tagged
// content no fixer repairs with each fixer that reads every page: none takes
// more than half the memory the page's operations take.
func TestFixers_KeepNoOperationOfSoundContent(t *testing.T) {
	ctx := context.Background()
	page := "/P <</MCID 0>> BDC BT /F1 12 Tf\n" + strings.Repeat("1 0 0 1 72 700 Tm (a) Tj\n", 20000) + "ET EMC\n"
	data := []byte(page)
	doc, _ := newTestDoc(t, assemblePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
		streamObject(data),
		"<< /Type /StructTreeRoot >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}))
	allocated := func(read func()) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		read()
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	kept := allocated(func() {
		if _, err := content.ParseStreamData(ctx, data); err != nil {
			t.Error(err)
		}
	})
	for name, read := range map[string]func() error{
		"marked-content-close": func() error {
			fixes, err := fixMarkedContentClose(ctx, writer.NewDocumentAllocator(ctx, doc), doc, Options{}, nil, "")
			if len(fixes) > 0 {
				t.Errorf("fixes %v", fixes)
			}
			return err
		},
		"content-artifact": func() error {
			if _, ok := scanUnmarkedContent(ctx, doc, data, ast.PdfDict{}); ok {
				t.Error("content to mark")
			}
			return nil
		},
		"text-control": func() error {
			_, n, err := repairContentOps(ctx, data, func() opRepair { return (&controlByteStripper{}).repair })
			if n != 0 {
				t.Errorf("%d edits", n)
			}
			return err
		},
		"fonts": func() error {
			w := &fontCodeWalk{alloc: writer.NewDocumentAllocator(ctx, doc), doc: doc}
			w.parsed(ctx, data, nil, resourcesOwner{}, 0)
			return nil
		},
	} {
		got := allocated(func() {
			if err := read(); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		})
		if got > kept/2 {
			t.Errorf("%s allocates %d bytes, the operations of the page take %d", name, got, kept)
		}
	}
}

// FuzzMayHoldLang checks that no content with a /Lang to repair is passed
// over unread.
func FuzzMayHoldLang(f *testing.F) {
	for _, s := range []string{
		"/Span <</Lang (1-pt)>> BDC EMC",
		"/Span <</L#61ng (1-pt)>> BDC EMC",
		"/Span <</MCID 0>> BDC EMC",
		"/P <</Lang <>>> DP",
	} {
		f.Add([]byte(s))
	}
	ctx := context.Background()
	page := inlineSplicePage("q Q")
	doc, err := document.NewDocument(ctx, bytes.NewReader(page), int64(len(page)), nil)
	if err != nil {
		f.Fatalf("NewDocument: %v", err)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		_, n, err := repairContentOps(ctx, data, func() opRepair { return markedContentLangRepair(ctx, doc, true) })
		if err == nil && n > 0 && !mayHoldLang(data) {
			t.Fatalf("%q holds %d /Lang to repair", data, n)
		}
	})
}

// TestSplitNestedNumberRuns_ReadsNoTokenOfSoundContent checks that content
// whose numbers are all sound is passed over without reading its tokens.
func TestSplitNestedNumberRuns_ReadsNoTokenOfSoundContent(t *testing.T) {
	data := []byte(strings.Repeat("BT 1 0 0 1 72 -.5 Tm [(a) -250 (b)] TJ ET\n", 1000))
	if n := testing.AllocsPerRun(5, func() { splitNestedNumberRuns(context.Background(), data) }); n > 0 {
		t.Errorf("sound content allocates %v times", n)
	}
}

// FuzzHoldsSignInRun checks that no content with a run to write apart is
// passed over unread.
func FuzzHoldsSignInRun(f *testing.F) {
	for _, s := range []string{"[3-5 2] 0 d", "[1.5+2] 0 d", "[--5] 0 d", "/P << /X 1.-2 >> BDC", "[c3-5] 0 d", "[3 -5] 0 d", "[1.5.5] 0 d"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		if n := len(nestedNumberSplices(context.Background(), data)); n > 0 && !holdsSignInRun(data) {
			t.Fatalf("%q holds %d runs to write apart", data, n)
		}
	})
}
