package sheet

import (
	"context"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/panicerr"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxPageHelpers caps the goroutines that build the pages of one book
// ahead of the goroutine that writes them. A tuning constant: past it the
// writing is what a book waits for.
const maxPageHelpers = 2

// maxAheadBytes caps what a page built ahead holds, the fonts it shares with
// the book aside. Memory guard, not spec-mandated: the pages built and not yet
// written, two for each helper at the most, stand outside the conversion's
// budget. A page that needs more is built in its turn, under that budget.
const maxAheadBytes = 16 << 20

// pageHelpers counts the goroutines that build pages ahead, over every
// conversion of the process: at most GOMAXPROCS - 1 at once, so that books
// converted on every core build their pages each on its own goroutine.
var pageHelpers atomic.Int64

// takePageHelpers reserves up to k helpers and returns how many it got.
func takePageHelpers(k int64) int64 {
	limit := int64(runtime.GOMAXPROCS(0) - 1)
	for {
		busy := pageHelpers.Load()
		take := min(k, limit-busy)
		if take <= 0 {
			return 0
		}
		if pageHelpers.CompareAndSwap(busy, busy+take) {
			return take
		}
	}
}

// builtPage is the cells of a page built ahead ([pageBuilder.build]).
type builtPage struct {
	pb    *pageBuilder
	frags []typeset.Fragment
	links []typeset.Link
	st    *typeset.StructElem
	warns []pageNote
	// held is the glyph runs the conversion's budget has yet to hold.
	held int64
	// mem is the budget the page was built under.
	mem *limits.Budget
	ok  bool
	// err is the panic of the helper that built the page.
	err error
}

// pageNote is a warning of a page built ahead, once for one
// [builder.warn] records once.
type pageNote struct {
	w    typeset.Warning
	once bool
}

// aheadPage is a page of a [pageAhead]: claimed by the goroutine that
// builds it, done closed once it has.
type aheadPage struct {
	claimed atomic.Bool
	done    chan struct{}
	page    builtPage
}

// pageAhead builds the cells of a book's pages ahead of the goroutine that
// finishes and writes them, in order. The caller builds itself every page
// no helper has claimed when its turn comes, in the same way and under a
// budget of the page's own, so that neither what a page holds nor what the
// conversion's budget is charged, in what order, depends on who built it.
// A page given up, one whose build failed, recorded codes of
// symbol fonts or held form fields, which count over the book, is built
// again under the conversion's own budget, and so is every page after it.
type pageAhead struct {
	// b takes the warnings of the pages, in their order; doc, fonts, opts,
	// links and untagged are what it held when the pool started, for the
	// builders of the pages, mine the caller's.
	b        *builder
	mine     *builder
	doc      *Document
	fonts    *text.Fonts
	opts     office.Options
	links    *sheetLinker
	untagged bool
	ctx      context.Context //nolint:containedctx // the conversion's, for the budgets of the pages.
	pages    []*pagePlan
	slots    []*aheadPage
	next     atomic.Int64
	// room holds a token for every page built ahead and not yet taken.
	room chan struct{}
	quit chan struct{}
	wg   sync.WaitGroup
	// limit is maxAheadBytes.
	limit int64
	// over is set once a page was given up: the next ones are likely to be
	// too, and each would be built twice.
	over bool
}

// newPageAhead starts the helpers over pages, nil for a book of too few
// pages of cells alone. A process whose other conversions hold every helper
// runs none: the caller then builds every page.
func newPageAhead(b *builder, pages []*pagePlan) *pageAhead {
	eligible := 0
	for _, p := range pages {
		if p.aheadable() {
			eligible++
		}
	}
	if eligible < 3 {
		return nil
	}
	freezeGrids(pages)
	n := takePageHelpers(min(maxPageHelpers, int64(eligible-1)))
	a := &pageAhead{
		b: b, doc: b.doc, fonts: b.fonts, opts: b.opts, links: b.links, untagged: b.untagged, ctx: b.ctx,
		pages: pages, slots: make([]*aheadPage, len(pages)), room: make(chan struct{}, 2*n), quit: make(chan struct{}), limit: maxAheadBytes,
	}
	for i, p := range pages {
		if p.aheadable() {
			a.slots[i] = &aheadPage{done: make(chan struct{})}
			p.sp.commented() // made at the first call
		}
	}
	b.links.pageIndex() // made at the first call too
	for range n {
		a.wg.Go(func() {
			defer pageHelpers.Add(-1)
			a.help()
		})
	}
	return a
}

// aheadable reports a page a helper may build.
func (p *pagePlan) aheadable() bool {
	return p.notes == nil && p.sp.cellsOnly()
}

// cellsOnly reports a sheet whose pages hold cells and nothing its pages
// share the making of.
func (sp *sheetPlan) cellsOnly() bool {
	sh := sp.g.sh
	return !sp.single && sp.g.cond == nil && len(sh.Drawings) == 0 && len(sh.Notes) == 0 && len(sh.Traces) == 0 && !sh.Page.BlackAndWhite
}

// stop ends the helpers and waits for them.
func (a *pageAhead) stop() {
	if a == nil {
		return
	}
	select {
	case <-a.quit:
	default:
		close(a.quit)
	}
	a.wg.Wait()
}

// builder returns a builder of pages built ahead.
func (a *pageAhead) builder() *builder {
	b := newBuilder(a.ctx, a.doc, a.fonts, a.opts)
	b.links, b.untagged = a.links, a.untagged
	return b
}

// help builds pages until none is left or the pool stops.
func (a *pageAhead) help() {
	hb := a.builder()
	for {
		select {
		case <-a.quit:
			return
		case a.room <- struct{}{}:
		}
		k, ok := a.claim()
		if !ok {
			<-a.room
			return
		}
		a.helpBuild(hb, k)
	}
}

// helpBuild is [pageAhead.build] of the page k on a helper's goroutine, whose
// panic the caller gets as the page's error.
func (a *pageAhead) helpBuild(hb *builder, k int) {
	s := a.slots[k]
	defer close(s.done)
	defer func() {
		if r := recover(); r != nil {
			s.page = builtPage{err: &panicerr.Error{Where: "spreadsheet page builder", Value: r, Stack: debug.Stack()}}
		}
	}()
	a.build(hb, s, a.pages[k])
}

// claim takes the next page nobody builds, for a goroutine that holds a
// place in room; false when none is left.
func (a *pageAhead) claim() (int, bool) {
	for {
		k := int(a.next.Add(1) - 1) // fits int: at most len(a.pages) and one more for each goroutine.
		if k >= len(a.pages) {
			return 0, false
		}
		if s := a.slots[k]; s != nil && s.claimed.CompareAndSwap(false, true) {
			return k, true
		}
	}
}

// wait returns once a helper has built s. The caller builds later pages
// meanwhile, where room is left for them.
func (a *pageAhead) wait(ctx context.Context, s *aheadPage) error {
	for {
		select {
		case <-s.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		select {
		case a.room <- struct{}{}:
			if k, ok := a.claim(); ok {
				a.own(k)
				continue
			}
			<-a.room
		default:
		}
		select {
		case <-s.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// build builds the page p into s, under a budget of its own with the
// conversion's limits: the conversion's is charged by one goroutine.
func (a *pageAhead) build(hb *builder, s *aheadPage, p *pagePlan) {
	ctx, mem, done := limits.BudgetFrom(a.ctx).Part(a.ctx, a.limit)
	defer done()
	var warns []pageNote
	hb.ctx, hb.m.ctx, hb.record, hb.symbols = ctx, limits.WithLayoutRuns(ctx), &warns, office.NewSymbolCodes()
	pb := &pageBuilder{builder: hb, g: p.sp.g, p: p}
	frags, links, st, err := pb.build()
	if err != nil || !hb.symbols.Empty() || len(pb.fields) > 0 {
		return
	}
	s.page = builtPage{
		pb: pb, frags: frags, links: links, st: st, warns: warns, mem: mem, ok: true,
		held: typeset.TextHeld(&typeset.Page{Content: frags}),
	}
}

// own builds the page k on the caller's goroutine as a helper does, with a
// builder of its own: what the build of a page given up leaves in the
// measurer's caches is not for the pages built in their turn.
func (a *pageAhead) own(k int) {
	if a.mine == nil {
		a.mine = a.builder()
	}
	s := a.slots[k]
	defer close(s.done)
	a.build(a.mine, s, a.pages[k])
}

// take returns the cells of page k, false for a page given up.
func (a *pageAhead) take(ctx context.Context, k int) (*builtPage, bool, error) {
	if a == nil || a.over || a.slots[k] == nil {
		return nil, false, nil
	}
	s := a.slots[k]
	if s.claimed.CompareAndSwap(false, true) {
		a.own(k)
	} else {
		if err := a.wait(ctx, s); err != nil {
			return nil, false, err
		}
		<-a.room
	}
	built := s.page
	s.page = builtPage{} // the page leaves memory once it is written
	if built.err != nil {
		return nil, false, built.err
	}
	if !built.ok {
		a.over = true
		a.stop()
		return nil, false, nil
	}
	mem := limits.BudgetFrom(ctx)
	if err := built.mem.PassShares(mem); err != nil {
		return nil, false, err
	}
	if err := mem.Charge(built.held, "glyph runs"); err != nil {
		return nil, false, err
	}
	for _, w := range built.warns {
		if w.once {
			a.b.warn(w.w.Code, w.w.Effect, w.w.Message)
		} else {
			a.b.warnings = append(a.b.warnings, w.w)
		}
	}
	return &built, true, nil
}
