package sheet

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/panicerr"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// manyPages returns a book of two sheets of rows rows, with borders,
// links, wrapped, clipped and missing text.
func manyPages(rows int) *Document {
	line := Border{Line: LineSolid, Width: 0.75, Color: css.Color{A: 1}}
	boxed := &Style{Border: [4]Border{line, line, line, line}}
	wrap := &Style{Align: Alignment{Wrap: true}}
	doc := newDoc(manyRows("One", rows, boxed, wrap))
	two := newDoc(manyRows("Two", rows, boxed, wrap)).Sheets[0]
	doc.Sheets = append(doc.Sheets, two)
	return doc
}

func manyRows(name string, rows int, boxed, wrap *Style) *Sheet {
	sh := &Sheet{Name: name}
	bad := &Style{Format: "0;0;0;0;0"} // refused, with a warning
	for r := range rows {
		link := textCell(1, "link", nil)
		link.Href = "#Two!A1"
		sh.Rows = append(sh.Rows, Row{Index: r, Cells: []Cell{
			numCell(0, float64(r)*1.25, boxed), link, textCell(2, "text cut by its neighbour", nil), textCell(3, "wrapped over two lines", wrap), numCell(4, 2, bad),
		}})
	}
	return sh
}

// TestConvert_PagesBuiltAheadAreTheSame locks that the pages, their tags,
// their links and the warnings of a book are the same whoever builds them,
// with every helper, one or none.
func TestConvert_PagesBuiltAheadAreTheSame(t *testing.T) {
	doc := manyPages(300)
	var want *typeset.Document
	for _, busy := range []int64{int64(runtime.GOMAXPROCS(0)), int64(runtime.GOMAXPROCS(0) - 2), 0} {
		pageHelpers.Add(busy)
		got := convert(t, doc, office.Options{})
		if n := pageHelpers.Add(-busy); n != 0 {
			t.Fatalf("%d helpers left running", n)
		}
		if want == nil {
			want = got
			if len(want.Pages) < 6 || len(want.Warnings) == 0 {
				t.Fatalf("%d pages and %d warnings, want six pages and one warning at least", len(want.Pages), len(want.Warnings))
			}
			continue
		}
		if len(got.Pages) != len(want.Pages) {
			t.Fatalf("%d pages, want %d", len(got.Pages), len(want.Pages))
		}
		for i := range got.Pages {
			if g, w := dump(got.Pages[i]), dump(want.Pages[i]); g != w {
				t.Errorf("page %d is\n%s\nwant\n%s", i+1, g, w)
			}
			if g, w := len(got.Pages[i].Links), len(want.Pages[i].Links); g != w {
				t.Errorf("page %d has %d links, want %d", i+1, g, w)
			}
		}
		if !reflect.DeepEqual(got.Warnings, want.Warnings) {
			t.Errorf("warnings %v, want %v", got.Warnings, want.Warnings)
		}
		if g, w := roles(got.Structure), roles(want.Structure); g != w {
			t.Errorf("structure differs: %d bytes, want %d", len(g), len(w))
		}
	}
}

// roles spells the structure under e.
func roles(e *typeset.StructElem) string {
	s := fmt.Sprintf("%s(%d,%d,%d", e.Role, e.ColSpan, e.RowSpan, e.Scope)
	for _, k := range e.Kids {
		s += roles(k)
	}
	return s + ")"
}

// TestPageAhead_GivenUp locks that a page refused the memory it asks for as
// it is built ahead leaves nothing behind: the pool stops, and the book's own
// builder draws the page as if it had never been tried.
func TestPageAhead_GivenUp(t *testing.T) {
	doc := manyPages(300)
	busy := int64(runtime.GOMAXPROCS(0))
	pageHelpers.Add(busy) // the caller builds every page
	defer pageHelpers.Add(-busy)
	var pages [2]*typeset.Page
	for i, limit := range []int64{maxAheadBytes, 600} {
		ctx, _, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		b := newBuilder(ctx, doc, pinnedFonts(t), office.Options{})
		sp := b.planOf(t, 0, doc.Sheets[0])
		clear(b.m.cache) // the texts are measured by the page
		b.links = &sheetLinker{doc: doc, pages: sp.pages, waiting: map[int][]*typeset.Dest{}}
		a := newPageAhead(b, sp.pages)
		a.limit = limit
		built, ok, err := a.take(ctx, 1)
		if err != nil || ok != (i == 0) || a.over == ok {
			t.Fatalf("limit %d: page taken %v, pool over %v, error %v", limit, ok, a.over, err)
		}
		if pages[i], _, err = b.renderPage(sp.pages[1], false, len(sp.pages), built); err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
	if g, w := dump(pages[1]), dump(pages[0]); g != w || g == "" {
		t.Errorf("the page given up is\n%s\nwant\n%s", g, w)
	}
}

// TestPageAhead_Panic locks that the panic of a helper reaches the caller as
// the error of the page it was building.
func TestPageAhead_Panic(t *testing.T) {
	s := &aheadPage{done: make(chan struct{})}
	a := &pageAhead{ctx: t.Context(), limit: maxAheadBytes, pages: []*pagePlan{nil}, slots: []*aheadPage{s}, room: make(chan struct{}, 1)}
	a.room <- struct{}{} // what a helper takes and claims first
	s.claimed.Store(true)
	a.helpBuild(newBuilder(t.Context(), manyPages(1), pinnedFonts(t), office.Options{}), 0)
	select {
	case <-s.done:
	default:
		t.Fatal("the caller would wait forever for the page")
	}
	if _, ok, err := a.take(t.Context(), 0); ok || !errors.Is(err, panicerr.ErrInternalPanic) {
		t.Errorf("page taken %v, error %v, want %v", ok, err, panicerr.ErrInternalPanic)
	}
}

// TestFreezeGrids locks what a sheet holds while its pages are built ahead:
// the sums up to the last column and row they show or a merge reaches, not of
// the 16,384 columns a sheet may have; a place further still has its sum.
func TestFreezeGrids(t *testing.T) {
	sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "x", nil)}}}, Merges: []Range{{LastRow: 3, LastColumn: 5}}}
	for _, excel := range []bool{false, true} {
		doc := newDoc(sh)
		doc.ExcelRules = excel
		b := newBuilder(t.Context(), doc, pinnedFonts(t), office.Options{})
		sp := b.planOf(t, 0, doc.Sheets[0])
		g := sp.g
		freezeGrids(sp.pages)
		if n, m := len(g.colPrefix), len(g.rowPrefix); n < 7 || n > 100 || m < 5 || m > 100 {
			t.Errorf("excel %v: %d column and %d row sums held, want those of the merge and few more", excel, n, m)
		}
		n := len(g.colPrefix)
		if got, want := g.colX(200), g.colX(100)+100*g.colWidth(150); math.Abs(got-want) > 1e-6 || len(g.colPrefix) != n {
			t.Errorf("excel %v: column 200 at %g, want %g, with %d sums held, want %d", excel, got, want, len(g.colPrefix), n)
		}
	}
}

// TestConvert_PagesBuiltAheadStop locks that no helper outlives a
// conversion that fails, cancelled or past its budget.
func TestConvert_PagesBuiltAheadStop(t *testing.T) {
	doc, fonts := manyPages(300), pinnedFonts(t)
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := Convert(ctx, doc, fonts, office.Options{Sink: cancelSink{cancel}}); err == nil {
		t.Error("a cancelled conversion returns no error")
	}
	small, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	if _, err := Convert(small, doc, fonts, office.Options{}); err == nil {
		t.Error("a conversion past its budget returns no error")
	}
	if n := pageHelpers.Load(); n != 0 {
		t.Errorf("%d helpers left running", n)
	}
}
