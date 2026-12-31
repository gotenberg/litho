package html

import (
	"context"
	"fmt"
	"sync"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// foreignPageHeight is the height, in points, of the page a foreign
// object's content is laid out on: the tallest a PDF page may be (ISO
// 32000-1, Annex C.2), so that content a visible overflow shows below the
// box stays on the one page. The box itself keeps its height.
const foreignPageHeight = 14400

// maxForeignSizes is how many of its sizes the layout of a foreign object is
// kept at, for the marker instances, uses and pattern cells that repeat it. At
// any other the object is laid out each time.
const maxForeignSizes = 16

// maxForeignChain bounds how many foreign objects lay out one within another,
// each drawn by the content of the one before: an svg element there, or a
// filter or a mask it names. Anti-DoS guard, not spec-mandated: a page nests a
// few, and 64 take under a megabyte of stack.
const maxForeignChain = 64

// foreignChain is the foreign objects being laid out, the innermost first,
// which the context of a layout carries.
type foreignChain struct {
	n     *dom.Node
	depth int
	outer *foreignChain
}

// foreignChainKey is the context key of the [foreignChain].
type foreignChainKey struct{}

// foreignSet is the foreign objects of the inline SVG drawings of one
// document (SVG 2, 5.9): the content of each, built from the document's
// cascade as the tree is built, and laid out at the size a drawing gives
// it. Its per-object mutexes make it safe for the drawings to call from
// any goroutine.
type foreignSet struct {
	// roots holds the layout root of each foreignObject element's
	// content, and locks the mutex its layouts take, both complete before
	// any layout starts.
	roots map[*dom.Node]*layout.Node
	locks map[*dom.Node]*sync.Mutex
	// laid holds the layouts of each object by size, written under the
	// object's lock.
	laid map[*dom.Node]map[[2]float64]foreignLayout

	// opts is what the content lays out with, taken from the document's
	// own options, and fonts its fonts; sink receives the warnings of the
	// layouts.
	opts  layout.Options
	fonts *text.Fonts
	sink  *warnSink
}

// warnSink holds warnings, each message once. Its mutex makes it safe
// for concurrent use; its zero value is empty.
type warnSink struct {
	mu       sync.Mutex
	warnings []typeset.Warning
	warned   map[string]bool
}

// add records a warning unless its message was recorded already.
func (s *warnSink) add(w typeset.Warning) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.warned[w.Message] {
		return
	}
	if s.warned == nil {
		s.warned = map[string]bool{}
	}
	s.warned[w.Message] = true
	s.warnings = append(s.warnings, w)
}

// take returns the warnings recorded since the last take.
func (s *warnSink) take() []typeset.Warning {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.warnings
	s.warnings = nil
	return out
}

// foreignContent builds the content of the foreignObject elements of the
// svg element n, the drawing's own and those of the drawings it holds
// inline: the HTML children of each, styled by the document's cascade,
// under a block that takes the element's inherited properties. The
// headings they hold make no outline entries.
func (b *builder) foreignContent(ctx context.Context, n *dom.Node, depth int) error {
	var walk func(e *dom.Node, d int) error
	walk = func(e *dom.Node, d int) error {
		for c := e.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != dom.ElementNode || c.Namespace != "svg" || d > maxTreeDepth {
				continue
			}
			if c.Data != "foreignObject" {
				if err := walk(c, d+1); err != nil {
					return err
				}
				continue
			}
			if err := b.foreignObject(ctx, c, depth+d); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(n, 1)
}

// foreignObject builds the content of the foreignObject element n at depth
// below the root.
func (b *builder) foreignObject(ctx context.Context, n *dom.Node, depth int) error {
	st := b.computed.Style(n)
	if st == nil {
		return nil
	}
	if b.foreign == nil {
		b.foreign = newForeignSet(b.foreignOpts, b.foreignFonts, &b.res.svg.foreign)
	}
	headings := len(b.headings)
	kids, err := b.children(ctx, n, st, depth)
	b.headings = b.headings[:headings]
	if err != nil {
		return err
	}
	b.foreign.roots[n] = &layout.Node{Kind: layout.Element, Style: foreignStyle(st), Children: kids}
	b.foreign.locks[n] = &sync.Mutex{}
	b.foreign.laid[n] = map[[2]float64]foreignLayout{}
	return nil
}

// foreignStyle returns the style of the block a foreign object's content
// flows in: the element's inherited properties, no edges, and nothing the
// drawing applies itself, its opacity, clip, mask, filter and blending.
func foreignStyle(st *css.Style) *css.Style {
	s := blockStyle(anonInline(st))
	in := initialStyle()
	s.Filter, s.BackdropFilter, s.ClipPath, s.Mask, s.Clip = in.Filter, in.BackdropFilter, in.ClipPath, in.Mask, in.Clip
	s.MixBlendMode, s.Isolation, s.Overflow = in.MixBlendMode, in.Isolation, in.Overflow
	return s
}

// newForeignSet returns the foreign objects of a document laid out with
// fonts and the options opts of the document's own layout, on a page of
// their own, whose warnings go to sink.
func newForeignSet(opts layout.Options, fonts *text.Fonts, sink *warnSink) *foreignSet {
	return &foreignSet{
		roots: map[*dom.Node]*layout.Node{},
		locks: map[*dom.Node]*sync.Mutex{},
		laid:  map[*dom.Node]map[[2]float64]foreignLayout{},
		opts: layout.Options{
			Lang: opts.Lang, Fallback: opts.Fallback, Mode: opts.Mode,
			Image:            opts.Image,
			PixelFontMetrics: opts.PixelFontMetrics, BrowserRules: opts.BrowserRules,
			FeatureValues: opts.FeatureValues, PaletteValues: opts.PaletteValues,
			ClipSource: opts.ClipSource, FilterSource: opts.FilterSource, MaskSource: opts.MaskSource,
			Logger: opts.Logger, OuterFragments: true,
		},
		fonts: fonts,
		sink:  sink,
	}
}

// layOut lays the content of the foreignObject element n out in a box of
// w by h points, the containing block of its content (SVG 2, 5.9), and
// returns what it paints and its links in points from the box's top left,
// nil when it does not lay out. A link to
// a fragment keeps it, for the document around the drawing to resolve. A
// layout that fails draws nothing, with a warning. So does an object its own
// content leads back to, through a filter or a mask that draws it, as every
// circular reference of a drawing does (SVG 2, 5.6).
func (f *foreignSet) layOut(ctx context.Context, n *dom.Node, w, h float64) ([]typeset.Fragment, []typeset.Link) {
	if f == nil {
		return nil, nil
	}
	root := f.roots[n]
	if root == nil {
		return nil, nil
	}
	chain, _ := ctx.Value(foreignChainKey{}).(*foreignChain)
	for c := chain; c != nil; c = c.outer {
		if c.n == n {
			return nil, nil
		}
	}
	link := &foreignChain{n: n, depth: 1, outer: chain}
	if chain != nil {
		link.depth = chain.depth + 1
	}
	if link.depth > maxForeignChain {
		f.sink.add(typeset.Warning{Code: warn.LimitReached, Effect: warn.Omitted, Message: fmt.Sprintf("the content of foreign objects past %d within one another was left out", maxForeignChain)})
		return nil, nil
	}
	ctx = context.WithValue(ctx, foreignChainKey{}, link)
	// The layouts of one object share its content's nodes: one at a time.
	// The lock is the object's own, since its layout draws the inline
	// drawings of its content, whose foreign objects lay out within it.
	mu := f.locks[n]
	mu.Lock()
	defer mu.Unlock()
	laid := f.laid[n]
	key := [2]float64{w, h}
	l, ok := laid[key]
	if !ok {
		l = f.lay(ctx, root, w, h)
		if ctx.Err() != nil {
			return nil, nil
		}
		if len(laid) < maxForeignSizes {
			laid[key] = l
		}
	}
	return l.content, l.links
}

// foreignLayout is a foreign object's content laid out at one size: what
// it paints, nil for nothing, and its links.
type foreignLayout struct {
	content []typeset.Fragment
	links   []typeset.Link
}

// lay lays root out in a box of w by h points. The caller holds the
// object's lock.
func (f *foreignSet) lay(ctx context.Context, root *layout.Node, w, h float64) foreignLayout {
	box := *root
	st := *root.Style
	st.Width, st.Height = css.Pts(w), css.Pts(h)
	st.BoxSizing = css.ContentBox
	box.Style = &st
	opts := f.opts
	opts.Page = layout.PageBox{Width: w, Height: max(h, foreignPageHeight)}
	res, err := layout.Part(ctx, wrapRoot(&box), f.fonts, opts)
	defer res.Release()
	if err != nil {
		if !limits.Stop(ctx, err) {
			f.sink.add(typeset.Warning{Code: warningCode(err), Effect: warn.Omitted, Message: fmt.Sprintf("the content of a foreign object was left out: %v", err)})
		}
		return foreignLayout{}
	}
	for _, w := range res.Warnings {
		f.sink.add(w)
	}
	if len(res.Pages) == 0 {
		return foreignLayout{}
	}
	return foreignLayout{content: res.Pages[0].Content, links: res.Pages[0].Links}
}

// svgImageOptions returns the options the SVG image read from u, whose
// foreign objects are laid out, is prepared with as a document of its own,
// from o, those of the document that shows it, whose resources res are:
// the same media, fonts and bounds, the image's URL its base, no user
// stylesheets, bands or outline, in no-quirks mode, and no frames loaded.
// Its content loads data: URLs alone: an SVG document used as an image
// loads no external resource (SVG 2, Conformance Criteria, secure static
// mode), and every load it asks for otherwise is left out with one
// warning.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints an img SVG whose foreignObject
//     links a stylesheet, imports one, names a web font and an img beside
//     the SVG with none of them, and draws a data: img; its image element
//     of a file beside it draws nothing, one of a data: URL draws, a use of
//     another file draws nothing and a fill of another file's gradient
//     paints its fallback.
func svgImageOptions(o Options, res *resources, u string) Options {
	sealed := res.forFrame()
	sealed.sealed = func() {
		res.svg.foreign.add(typeset.Warning{Code: warn.ContentUnsupported, Effect: warn.Omitted, Message: "an SVG image loads nothing from outside itself: what its foreign objects name outside data: URLs was left out"})
	}
	o.frame = &frameDoc{url: u, base: u, links: u, res: sealed}
	o.UserStylesheets, o.Bands, o.OmitOutline = nil, nil, true
	o.mode, o.shadows, o.inset, o.place = css.NoQuirks, nil, nil, nil
	return o
}
