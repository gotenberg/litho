package html

import (
	"context"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Inset lays a document out as a guest on the pages of [Options], which are
// the caller's: the document of someone the caller does not trust, such as
// the body of an email.
//
// The @page rules of the document's own style sheets are ignored, so that the
// pages are the options': their size, their margins, their page-margin boxes.
// Those of [Options.UserStylesheets] apply. The bands are the caller's too:
// they take the user style sheets and none of the document's rules,
// attributes or files. A body in quirks mode is as tall as its content, where
// it would fill a page of its own.
type Inset struct {
	Place
	// Style is a user style sheet of the document under
	// [Options.UserStylesheets], which the bands do not take.
	Style string
	// Top is a height in points left blank at the top of the first page's
	// area, for a caller that draws there: the content starts below it, and
	// nothing the document paints or links reaches above it, whatever its
	// styles position there. Zero reserves nothing. It leaves room on the
	// page with the margins; a single page grows by it.
	Top float64
	// Bare draws no band and no page-margin box: another document drawn on
	// the same page has them.
	Bare bool
	// File returns the path in [Options.Resources] of the file that u, an
	// absolute URL of any scheme but data:, names, "" for none: the parts of
	// an email name each other by cid: URLs and by the URLs they were
	// fetched from. A URL it names no file for is read as it is without it.
	// nil names none.
	File func(u string) string
	// Metafiles draws the pictures of the document that are EMF or WMF files,
	// as a mail application does, which a browser leaves out.
	Metafiles bool
	// Symbols draws the text set in Symbol, Webdings or a Wingdings font as
	// the symbols of that font, as a mail application does where the font is
	// installed, and records what it draws. nil draws the letters the codes
	// are, as a browser does.
	Symbols *office.SymbolCodes
	// Reads counts what the document reads with the others of the
	// conversion, nil for a document that reads alone.
	Reads *Reads
}

// top returns [Inset.Top], 0 for a nil n.
func (n *Inset) top() float64 {
	if n == nil {
		return 0
	}
	return n.Top
}

// bare reports [Inset.Bare], false for a nil n.
func (n *Inset) bare() bool { return n != nil && n.Bare }

// Reads counts what the documents of one conversion read together, against
// the caps of one, and keeps what they fetched from the network, so that a
// URL is fetched once. The documents are laid out one at a time.
type Reads struct {
	documents, bands *resourceAccount
}

// NewReads returns the Reads of a conversion that read nothing.
func NewReads() *Reads {
	return &Reads{documents: newResourceAccount(), bands: newResourceAccount()}
}

// endDocument drops the pictures of the document laid out last: a file has a
// name in one document, which another may give another file.
func (r *Reads) endDocument() {
	r.documents.mu.Lock()
	defer r.documents.mu.Unlock()
	clear(r.documents.pictures)
}

// Area is the page area of the first page of a document.
type Area struct {
	// Height is its height in points of the page, that of the content on a
	// single page; [Inset.Top] is no part of it.
	Height float64
	// Grown is how much the bands grew the top margin of the page
	// ([RoomContent]).
	Grown float64
}

// ConvertInset is [Convert] for a document laid out as in says. It returns
// the area of the first page as well.
func ConvertInset(ctx context.Context, src io.Reader, fonts *text.Fonts, opts Options, in Inset) (*typeset.Document, Area, error) {
	if !isMargin(in.Top) {
		return nil, Area{}, fmt.Errorf("%w: top of the first page %v is not a finite number of points, zero or more", typeset.ErrInvalidOptions, in.Top)
	}
	if in.Reads == nil {
		in.Reads = NewReads()
	}
	defer in.Reads.endDocument()
	opts.inset, opts.place, opts.account = &in, &in.Place, in.Reads.documents
	var area Area
	opts.area = &area
	out, err := convert(ctx, src, fonts.ForConversion(), opts, layout.Layout)
	return out, area, err
}

// marginArt is what the bands and the page-margin boxes draw on a page: its
// fragments, and how many links it has, ahead of the document's.
type marginArt struct {
	frags []typeset.Fragment
	links int
}

// lead returns the part of the margin at edge of the page of index, in points
// of the page, that is [Inset.Top] and not a margin: no band takes room in it.
func (p *prepared) lead(index, edge int) float64 {
	if index != 0 || edge != 0 {
		return 0
	}
	return p.o.inset.top()
}

// contentTop returns where the page area starts on the page of index, whose
// margins without [prepared.lead] are pb's.
func (p *prepared) contentTop(index int, pb layout.PageBox) float64 {
	return pb.Bleed + pb.Margin[css.Top] + float64(p.lead(index, 0)*p.setup.factor)
}

// insetFirst finishes the first page of an [Inset], pg as it was laid out,
// and records its area.
func (p *prepared) insetFirst(pg *typeset.Page) {
	if p.o.inset == nil {
		return
	}
	box, grown := p.first, 0.0
	if len(p.infos) > 0 {
		grown = p.pageBox(p.infos[0]).Margin[css.Top] - p.pages.box(p.infos[0]).Margin[css.Top]
		box.Margin[css.Top] += grown
	}
	if p.o.SinglePage {
		box.Height = pg.Height/p.setup.factor - 2*box.Bleed
	}
	_, height := box.Area()
	*p.o.area = Area{Height: height, Grown: grown}
	if p.o.inset.Top > 0 {
		clipBelow(pg, (box.Bleed+box.Margin[css.Top])*p.setup.factor, p.firstMargin)
	}
}

// guest makes e the caller's own, for the bands of an [Inset]: the user style
// sheets alone, no attribute of the document's elements, and of what a URL
// names, the network and data: URLs, as no file of the document is theirs.
func (e *bandEnv) guest(ctx context.Context) {
	r := e.res.forFrame()
	r.fsys, r.fileOf, r.page = nil, nil, documentURL
	r.resourceAccount = e.o.inset.Reads.bands
	r.svg.fonts, r.svg.foreignImage = e.res.svg.fonts, e.res.svg.foreignImage
	e.res = r
	e.scan = &scan{lang: e.scan.lang, resourceBase: documentURL, docURL: documentURL}
	e.c = &collector{res: r, base: documentURL, logger: e.o.Logger, svg: bandsDraw(e.o.Bands)}
	e.sheets = e.c.stylesheets(ctx, e.o.UserStylesheets, nil, nil)
	// The document's own parse of them reports what they hold.
	e.c.warnings = nil
}
