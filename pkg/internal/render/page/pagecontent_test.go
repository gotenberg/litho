package page

import (
	"image"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/models"
)

// TestSharedPageContentParsedOnce draws a page through two windows sharing a
// [Shared]: the second takes the operations the first parsed, and counts the same
// work for them.
func TestSharedPageContentParsedOnce(t *testing.T) {
	t.Parallel()
	doc, pg := open(t, clippedPage("").bytes(), models.Limits{})
	shared := NewShared(1 << 20)
	work := func(window image.Rectangle) int64 {
		var spent int64
		if _, _, err := Render(t.Context(), doc, pg, Options{DPI: 72, Window: window, Shared: shared, Spent: &spent}); err != nil {
			t.Fatal(err)
		}
		return spent
	}
	first := work(image.Rect(0, 0, 100, 50))
	kept := shared.forms.page
	if len(kept.ops) == 0 {
		t.Fatal("the first render kept no page content")
	}
	work(image.Rect(0, 50, 100, 100))
	if again := shared.forms.page; &again.ops[0] != &kept.ops[0] {
		t.Error("the second window parsed the page again")
	}
	if again := work(image.Rect(0, 0, 100, 50)); again != first {
		t.Errorf("a render on kept content counts %d of work, %d on parsed content", again, first)
	}
}

// TestSharedPageContentNeverStale changes the content of a page in each way an
// edit does, its stream, the /Contents of its dictionary, an entry of the array
// there and another page, between two renders sharing a [Shared]: each draws the
// content the page has then.
func TestSharedPageContentNeverStale(t *testing.T) {
	t.Parallel()
	f := fixture{content: "1 0 0 rg 0 0 100 100 re f", objs: []string{stream("", "0 0 1 rg 0 0 100 100 re f")}}
	green := ast.NewStream(ast.PdfDict{}, []byte("0 1 0 rg 0 0 100 100 re f"))
	ref := func(n int) ast.PdfIndirectRef { return ast.PdfIndirectRef{ObjectNum: n} }
	shared := NewShared(1 << 20)
	doc, pg := open(t, f.bytes(), models.Limits{})
	expectOn := func(name string, doc *document.Document, pg *document.Page, want rgb) {
		t.Helper()
		c, _, err := Render(t.Context(), doc, pg, Options{DPI: 72, Background: white, Shared: shared})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := at(t, c.Image(), 50, 50); got != want {
			t.Errorf("%s: drawn %v, want %v", name, got, want)
		}
	}
	expectOn("as opened", doc, pg, red)
	expectOn("stream replaced", doc.ForkStaged(map[int]ast.PdfObject{4: green}), pg, rgb{0, 255, 0})
	expectOn("as opened again", doc, pg, red)
	other := *pg
	other.Dict = ast.PdfDict{"Contents": ref(5)}
	expectOn("another page", doc, &other, blue)
	parts := ast.PdfArray{ref(4), ref(4)}
	other.Dict["Contents"] = parts
	expectOn("an array", doc, &other, red)
	parts[1] = ref(5)
	expectOn("an entry of the array", doc, &other, blue)
	other.Dict["Contents"] = green
	expectOn("a stream in place", doc, &other, rgb{0, 255, 0})
	other.Dict["Contents"] = ast.NewStream(ast.PdfDict{}, []byte("0 0 1 rg 0 0 100 100 re f"))
	expectOn("another stream in place", doc, &other, blue)
}

// TestSharedPageContentBounded pins that a page counts in the bound of the forms
// kept, gives its room back to the next, and is not kept past it.
func TestSharedPageContentBounded(t *testing.T) {
	t.Parallel()
	c := newFormCache()
	c.putPage(pageContent{doc: &document.Document{}, contents: ast.PdfIndirectRef{ObjectNum: 1}, ops: make([]content.Operation, maxCachedFormOperators)})
	c.putPage(pageContent{doc: &document.Document{}, contents: ast.PdfIndirectRef{ObjectNum: 2}, ops: make([]content.Operation, 10)})
	if len(c.page.ops) != 10 || c.count != 10 {
		t.Fatalf("%d operators kept and %d counted, want the 10 of the last page", len(c.page.ops), c.count)
	}
	c.put(ast.PdfIndirectRef{ObjectNum: 3}, make([]content.Operation, maxCachedFormOperators-10))
	c.putPage(pageContent{doc: &document.Document{}, contents: ast.PdfIndirectRef{ObjectNum: 4}, ops: make([]content.Operation, 11)})
	if c.page.ops != nil || c.count != maxCachedFormOperators-10 {
		t.Errorf("%d operators of a page past the bound kept, %d counted", len(c.page.ops), c.count)
	}
}
