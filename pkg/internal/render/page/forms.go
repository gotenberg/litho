package page

import (
	"context"
	"reflect"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// maxCachedFormOperators bounds the operators of the parsed form XObjects, and
// of the page's content, one [formCache] keeps. Anti-DoS guard, not spec-mandated: a page that paints
// a form many times, as a two-up page paints the same form twice, parses it
// once, and past the bound a form is parsed again on each use, which draws the
// same page.
//
// # Corpus evidence
//
//   - pdfjs issue21089.pdf: page 1 runs 608,043 operators, under the bound.
const maxCachedFormOperators = 1 << 20

// formCache keeps the parsed content of form XObjects by reference: the
// renderer parses a form each time it paints it otherwise. It keeps that of one
// page too. The operations are shared, never changed.
//
// A formCache is safe for concurrent use.
type formCache struct {
	mu    sync.Mutex
	ops   map[ast.PdfIndirectRef][]content.Operation
	count int
	page  pageContent
}

// pageContent is the parsed content of a page and what it was parsed from.
type pageContent struct {
	// doc and contents name the streams read: a document defines an object
	// number once, and an edit of it is another document
	// ([document.Document.ForkStaged]). doc is nil when nothing is kept.
	doc      *document.Document
	contents ast.PdfObject
	// whole is what [content.ReadsWholeStreams] reports for the parse.
	whole bool
	ops   []content.Operation
	// size is the bytes of content ops were parsed from.
	size int64
}

// keepsPage reports whether contents, a page's /Contents, names its streams by
// reference alone: a stream written in place has no identity to know it by.
func keepsPage(contents ast.PdfObject) bool {
	switch v := contents.(type) {
	case ast.PdfIndirectRef:
		return true
	case ast.PdfArray:
		return !slices.ContainsFunc(v, func(o ast.PdfObject) bool { _, ok := o.(ast.PdfIndirectRef); return !ok })
	}
	return false
}

// getPage returns what is kept of the content of a page of doc whose /Contents
// is contents.
func (c *formCache) getPage(doc *document.Document, contents ast.PdfObject, whole bool) (pageContent, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.page
	return p, p.doc == doc && p.whole == whole && reflect.DeepEqual(p.contents, contents)
}

// putPage keeps p in place of the page kept before, while the cache has room for
// its operators.
func (c *formCache) putPage(p pageContent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.count -= len(c.page.ops)
	c.page = pageContent{}
	if c.count+len(p.ops) > maxCachedFormOperators {
		return
	}
	// The caller's array may change under the entry.
	if arr, ok := p.contents.(ast.PdfArray); ok {
		p.contents = slices.Clone(arr)
	}
	c.page = p
	c.count += len(p.ops)
}

// parsePage parses the content of pg as [content.ParsePageContentSize] reads it
// for the renderer, once across the renders sharing [Options.Shared], and
// returns the bytes it was parsed from too.
func parsePage(ctx context.Context, doc *document.Document, pg *document.Page, shared *Shared) ([]content.Operation, int64, error) {
	contents := pg.Dict["Contents"]
	keeps := shared != nil && keepsPage(contents)
	whole := content.ReadsWholeStreams(ctx)
	if keeps {
		if p, ok := shared.forms.getPage(doc, contents, whole); ok {
			return p.ops, p.size, nil
		}
	}
	ops, size, err := content.ParsePageContentSize(ctx, doc, pg.Dict, content.SplitGluedOperators(), content.InlineImageData(), content.ViewerFilterChains())
	if err == nil && keeps {
		shared.forms.putPage(pageContent{doc: doc, contents: contents, whole: whole, ops: ops, size: size})
	}
	return ops, size, err
}

func newFormCache() *formCache {
	return &formCache{}
}

// get returns the operations kept for ref.
func (c *formCache) get(ref ast.PdfIndirectRef) ([]content.Operation, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ops, ok := c.ops[ref]
	return ops, ok
}

// put keeps ops for ref while the cache holds fewer than
// maxCachedFormOperators operators.
func (c *formCache) put(ref ast.PdfIndirectRef, ops []content.Operation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.ops[ref]; ok || c.count+len(ops) > maxCachedFormOperators {
		return
	}
	// Made on the first form kept: most pages paint none.
	if c.ops == nil {
		c.ops = make(map[ast.PdfIndirectRef][]content.Operation)
	}
	c.ops[ref] = ops
	c.count += len(ops)
}

// formContent parses the content of the form XObject stream, ref, as
// [content.ParsePageContent] reads a form for the renderer, once per render,
// or once across the renders sharing [Options.Shared], while
// [maxCachedFormOperators] has room for it.
func (r *renderer) formContent(ref ast.PdfIndirectRef, stream ast.PdfStream) ([]content.Operation, error) {
	if ref.ObjectNum == 0 {
		return content.ParsePageContent(r.ctx, r.doc, stream, content.SplitGluedOperators(), content.InlineImageData(), content.ViewerFilterChains())
	}
	if ops, ok := r.forms.get(ref); ok {
		return ops, nil
	}
	ops, err := content.ParsePageContent(r.ctx, r.doc, stream, content.SplitGluedOperators(), content.InlineImageData(), content.ViewerFilterChains())
	if err != nil {
		return nil, err
	}
	r.forms.put(ref, ops)
	return ops, nil
}
