package odp

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// The slide sizes of a document that names none: Impress's default 16:9
// slide, 28 cm by 15.75 cm, the size LibreOffice gives a new presentation.
const (
	defaultSlideWidth  = 28 * 72 / 2.54
	defaultSlideHeight = 15.75 * 72 / 2.54
)

// reader reads one presentation or drawing into the slide model.
type reader struct {
	// app is the application the document belongs to.
	app *application
	// defaultWidth and defaultHeight are the size of a page whose master page
	// names none ([application.defaultSize]).
	defaultWidth, defaultHeight float64
	// lastMaster is the master page of the page read last, nil before the
	// first.
	lastMaster *odf.MasterPage
	mem        *limits.Budget
	// model charges the slide model to mem as it is read.
	model slides.Meter
	// ctx is the conversion's: a reader does not outlive it.
	ctx context.Context
	// paraFolds counts the paragraphs whose layers were folded
	// ([reader.paraLayers]), which tests bound.
	paraFolds int
	pkg       *odf.Package
	// annotate reads the pages' comments as their annotations write them
	// (office.Options Comments).
	annotate bool
	// notesPages reads the shapes of the pages' notes beside their text
	// ([slides.Slide.NotesShapes]), which print on the notes pages alone.
	notesPages bool
	// formFields makes the pages' form controls fields (office.Options
	// FormFields): pageForms indexes the forms of the page being read,
	// pageFields gathers its controls, fields counts the fields.
	formFields bool
	pageForms  map[string]*odf.Element
	pageFields []slides.FormField
	fields     int
	// absoluteAlign reads fo:text-align start and end as left and right
	// in every writing mode ([odf.AbsoluteStartEnd]).
	absoluteAlign bool
	// fieldBreakLine adds an empty line after a line break that follows a
	// wrapped hyperlink ([slides.TextBody.FieldBreakLine]): the
	// presentation's settings do not set IgnoreBreakAfterMultilineField.
	fieldBreakLine bool
	// inFontwork marks the text of a Fontwork shape being read: Impress
	// substitutes its missing faces by their declared generic family.
	inFontwork bool
	fonts      *text.Fonts
	styles     *odf.Styles
	draw       *odf.DrawStyles
	data       *odf.DataStyles
	builtin    *odf.Styles
	// builtinPres holds the built-in presentation styles, nil until a
	// placeholder needs them.
	builtinPres *odf.Styles
	warnings    []typeset.Warning
	warned      map[string]bool
	err         error
	pics        map[string]*picResult
	// pdfErr is why the embedded PDF file decodePicture last met does not
	// draw, which picture records with the picture.
	pdfErr error
	// placeholders holds the boxes of the placeholders of each master page by
	// their class, and templates the table templates by name
	// ([reader.template]).
	placeholders map[*odf.MasterPage]map[string]typeset.Rect
	templates    map[string]*odf.Element
	// masters holds the shapes of the master pages read so far
	// ([reader.masterShapes]).
	masters map[masterKey][]*slides.Shape
	// styleProps holds the properties of the styles read so far
	// ([reader.layerOf]), and base those of the default one
	// ([reader.baseLayer]).
	styleProps map[*odf.Style]layer
	base       *layer
	// tabs holds the positions each style:tab-stops read lists.
	tabs map[*odf.Element][]css.TabStop
	// layers says of each layer, by name, whether its shapes print, and
	// backgrounds whether the pages' backgrounds do ([readLayers]).
	layers      map[string]bool
	backgrounds bool
	// footers, headers and dates are the presentation's declarations
	// (10.9.3.2 to 10.9.3.6) by presentation:name.
	footers, headers map[string]string
	dates            map[string]*odf.Element
	// pageNames maps a page's draw:name, and the name Impress shows for
	// it, to its 1-based position; pageCount is the number of pages read.
	pageNames map[string]int
	pageCount int
	// maxPages is the most pages the conversion prints, and maxPrinted the
	// most slides they can print; hiddenSlides prints the hidden ones too.
	maxPages, maxPrinted int
	hiddenSlides         bool
	// formulas reads and lays out the presentation's formulas.
	formulas odf.Formulas
	// adjusted remembers the pictures their graphic styles redrew.
	adjusted odf.Adjusted
	// pictureColors gives the colors its picture fills count as behind text of
	// the automatic color.
	pictureColors odf.PictureColors
	// locale is office.Options.Locale, and docLang the language the
	// presentation states, "" for none: a date or time field formats in
	// the language of its text, else in the locale ([office.TextLocale]).
	locale  models.Locale
	docLang string
	// sourceFileName is office.Options.SourceFileName, which the file name
	// fields show ([odf.FileName]).
	sourceFileName string
}

// fieldLocale returns the locale the date or time field of a run of
// style st formats in, "" for the formats of en-US: the language of its
// text, else the locale ([office.TextLocale]).
func (r *reader) fieldLocale(st slides.RunStyle) models.Locale {
	return office.TextLocale(r.locale, cmp.Or(st.Lang, r.docLang))
}

// nameShapes maps the draw:name of every drawing shape el holds, groups
// and links walked, but not its notes, to the page n, a name already
// taken keeping its first page.
func (r *reader) nameShapes(el *odf.Element, n int) {
	for _, k := range el.Children {
		if k.IsText() || k.Is(odf.NSPresentation, "notes") || k.Name.Space != odf.NSDraw {
			continue
		}
		if name := k.A(odf.NSDraw, "name"); name != "" {
			if _, dup := r.pageNames[name]; !dup {
				r.pageNames[name] = n
			}
		}
		if k.Is(odf.NSDraw, "g") || k.Is(odf.NSDraw, "a") {
			r.nameShapes(k, n)
		}
	}
}

// newReader returns a reader of pkg, a document of app.
func newReader(ctx context.Context, pkg *odf.Package, fonts *text.Fonts, app *application) *reader {
	r := &reader{
		app: app, ctx: ctx, mem: limits.BudgetFrom(ctx), model: slides.NewMeter(limits.BudgetFrom(ctx)), pkg: pkg, fonts: fonts,
		styles: odf.NewStyles(limits.BudgetFrom(ctx), pkg), draw: odf.NewDrawStyles(limits.BudgetFrom(ctx), pkg), data: odf.NewDataStyles(pkg),
		builtin: builtinStyles(ctx), absoluteAlign: odf.AbsoluteStartEnd(pkg),
		warned: map[string]bool{}, pics: map[string]*picResult{},
		footers: map[string]string{}, headers: map[string]string{}, dates: map[string]*odf.Element{},
	}
	r.layers, r.backgrounds = readLayers(pkg, app)
	r.pictureColors = odf.PictureColors{Picture: r.picture, Warn: r.warn}
	r.fieldBreakLine = !ignoresFieldBreak(pkg.Settings)
	return r
}

// ignoresFieldBreak reports whether the presentation's settings set
// IgnoreBreakAfterMultilineField true (ODF 1.3, Part 3, 3.10 settings, an
// item of LibreOffice's): without it Impress adds an empty line after a
// line break that follows a hyperlink that wrapped.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf148966-withoutflag.odp, whose settings lack
//     the item, sets the line after the break 105.56 points, two lines of
//     52.78, below the hyperlink's last; sd/tdf148966-withflag.odp, which
//     sets it true, 52.78.
//   - probe, odp: without the item a break after a hyperlink wrapped on
//     two or four lines adds an empty line at single, 150% and fixed
//     spacing, and one more after two breaks; after a hyperlink on one
//     line, after a wrapped one that text follows on its line, and at the
//     paragraph's end it adds none.
func ignoresFieldBreak(settings *odf.Element) bool {
	v, ok := odf.ConfigItem(settings, "IgnoreBreakAfterMultilineField")
	return ok && strings.TrimSpace(v) == "true"
}

// warn records a warning once per construct: what is a fixed word that
// names it, or one with the name of the element or style it reports, never
// other data of the document, which goes in msg. Several constructs share
// a code, each warned of once per effect.
func (r *reader) warn(what string, code warn.Code, effect warn.Effect, msg string) {
	k := what + "\x00" + effect.String()
	if r.warned[k] {
		return
	}
	r.warned[k] = true
	r.warnings = append(r.warnings, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// chartWarning returns the construct a chart's warning of code is warned
// of once as: its missing values, or the rest of what it does not draw.
func chartWarning(code warn.Code) string {
	if code == warn.ChartNoCache {
		return "chart-no-cache"
	}
	return "chart-unsupported"
}

// stop records err as the reader's error when it ends the conversion (see
// limits.Stops) and reports whether it does. A construct whose error does
// not stop the conversion is left out with a warning.
func (r *reader) stop(err error) bool {
	if !limits.Stops(err) {
		return false
	}
	if r.err == nil {
		r.err = err
	}
	return true
}

// tick checks ctx, and reports whether reading goes on: a step may read a
// text or a list of any length again.
func (r *reader) tick() bool {
	if r.err != nil {
		return false
	}
	if err := r.ctx.Err(); err != nil {
		r.err = err
		return false
	}
	return true
}

// document reads the office:presentation or office:drawing body (ODF 1.3,
// Part 3, 10.2.4 and 10.9): the declarations, then each draw:page in order
// with its master page.
func (r *reader) document(body *odf.Element) *slides.Document {
	// Impress wraps Korean at its spaces alone.
	doc := &slides.Document{Meta: r.pkg.Metadata(), KeepHangulWords: true, Drawing: !r.app.slideShow}
	if doc.Meta.Lang == "" {
		// A presentation whose metadata names no language states the
		// language of its text in its default graphic style, which the
		// text of every shape takes unless its own style says otherwise.
		doc.Meta.Lang = odf.Lang(r.styles.Default(odf.FamilyGraphic, odf.TextProps))
	}
	r.docLang = doc.Meta.Lang
	var pages []*odf.Element
	for _, el := range body.Children {
		switch {
		case el.Is(odf.NSDraw, "page"):
			pages = append(pages, el)
		case el.Is(odf.NSPresentation, "footer-decl"):
			if n := el.A(odf.NSPresentation, "name"); n != "" {
				r.footers[n] = el.TextContent()
			}
		case el.Is(odf.NSPresentation, "header-decl"):
			if n := el.A(odf.NSPresentation, "name"); n != "" {
				r.headers[n] = el.TextContent()
			}
		case el.Is(odf.NSPresentation, "date-time-decl"):
			if n := el.A(odf.NSPresentation, "name"); n != "" {
				r.dates[n] = el
			}
		case el.Is(odf.NSPresentation, "show") && r.app.slideShow:
			r.warn("custom-show", warn.ContentUnsupported, warn.Approximated, "custom slide shows are not applied: every slide prints in document order")
		}
	}
	if r.pastPages(pages) {
		r.err = limits.TooManyPages(r.maxPages)
		return doc
	}
	first := r.masterOf(nil)
	if len(pages) > 0 {
		first = r.masterOf(pages[0])
	}
	doc.Width, doc.Height = r.pageSize(first)
	if len(pages) == 0 && !r.app.slideShow {
		// The blank page of an empty drawing follows no master page.
		doc.Width, doc.Height = r.defaultWidth, r.defaultHeight
	}
	doc.NotesWidth, doc.NotesHeight = r.notesSize(first)
	r.notesMaster(doc, first)
	r.pageCount = len(pages)
	r.pageNames = map[string]int{}
	for i, pg := range pages {
		for _, name := range []string{pg.A(odf.NSDraw, "name"), r.app.pageName(pg.A(odf.NSDraw, "name"), i+1)} {
			if _, dup := r.pageNames[name]; !dup && name != "" {
				r.pageNames[name] = i + 1
			}
		}
	}
	// A link may name a shape: it goes to the page that holds it, as
	// Impress's "Go to page or object" action does (ODF 1.3, Part 3,
	// 19.414 presentation:action show); a page's own name comes first.
	for i, pg := range pages {
		r.nameShapes(pg, i+1)
	}
	for i, pg := range pages {
		if !r.tick() {
			return doc
		}
		doc.Slides = append(doc.Slides, r.slide(pg, i+1))
	}
	return doc
}

// masterOf returns the master page a draw:page names (ODF 1.3, Part 3,
// 19.194 draw:master-page-name), else, for a page that names none or one the
// document lacks, the master page of the page before it
// ([application.previousMaster]) or the document's first; nil for a document
// without one.
//
// # Corpus evidence
//
//   - probe, odg: of the masters A, B and C, the pinned LibreOffice prints
//     seven pages of a drawing that name B, A, an unknown one, C, an unknown
//     one, B and none with the shapes of BAACCBB, and saves them with the
//     sizes of those; a first page that names none or an unknown one, with the
//     shapes of the first master in the file, whatever its name. A flat
//     presentation of the same pages gives the same.
func (r *reader) masterOf(pg *odf.Element) *odf.MasterPage {
	if pg != nil {
		if mp := r.styles.Master(pg.A(odf.NSDraw, "master-page-name")); mp != nil {
			return mp
		}
	}
	if r.app.previousMaster && r.lastMaster != nil {
		return r.lastMaster
	}
	if len(r.styles.Masters) > 0 {
		return r.styles.Masters[0]
	}
	return nil
}

// pageSize returns the page size of a master page: its page layout's
// fo:page-width and fo:page-height (ODF 1.3, Part 3, 16.5 and 20.215), each the
// default size's where it gives none or one that is not positive. A layout of
// no size in a presentation takes the printer's paper, A4 in the layout's
// orientation.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/invalidCxAndCyAttribute.odp, 0 cm by 0 cm
//     portrait, prints 595.28 by 841.89 points.
//   - probe, odg: the pinned LibreOffice exports a drawing whose layout names
//     a width of 10 cm alone at 283.465 by 841.89 points; one of 0 by 12 cm at
//     595.276 by 340.157; one of 0 by 0 cm, landscape, at 595.276 by 841.89.
//     It prints the page on the nearest of the printer's papers.
func (r *reader) pageSize(mp *odf.MasterPage) (float64, float64) {
	w, h := r.defaultWidth, r.defaultHeight
	if mp == nil {
		return w, h
	}
	if pl := r.styles.PageLayouts[mp.PageLayout]; pl != nil {
		pw, okW := odf.FarLength(pl.Page.Get("fo:page-width"))
		ph, okH := odf.FarLength(pl.Page.Get("fo:page-height"))
		if okW && okH && (pw <= 0 || ph <= 0) && r.app.slideShow {
			// A layout of no size takes the printer's paper.
			if pl.Page.Get("style:print-orientation") == "landscape" {
				return a4Height, a4Width
			}
			return a4Width, a4Height
		}
		if okW && pw > 0 {
			w = pw
		}
		if okH && ph > 0 {
			h = ph
		}
	}
	return w, h
}

// pageMargins returns the margins of the page layout pl, indexed by css.Top,
// css.Right, css.Bottom and css.Left: its four fo:margin-* properties (ODF 1.3,
// Part 3, 17.2), 0 for one it does not name, a percentage and a
// negative one. LibreOffice does not read their shorthand.
//
// # Corpus evidence
//
//   - probe, odg: the pinned LibreOffice keeps the background of a page whose
//     layout names fo:margin="2cm" at the edges of the page, a margin of 10% or
//     of -1cm at that edge, and one named 1cm on its side at 1 cm from it.
func pageMargins(pl *odf.PageLayout) (margins [4]float64) {
	for _, m := range []struct {
		side css.Side
		name string
	}{{css.Top, "fo:margin-top"}, {css.Right, "fo:margin-right"}, {css.Bottom, "fo:margin-bottom"}, {css.Left, "fo:margin-left"}} {
		if v, ok := odf.Length(pl.Page.Get(m.name)); ok && v > 0 {
			margins[m.side] = v
		}
	}
	return margins
}

// backgroundMargins returns how far from the edges of a page its background
// stays: the margins of the page layout of its master page mp, none when the
// drawing-page properties mdp of mp say that the background covers the full
// page (ODF 1.3, Part 3, 17.25, draw:background-size).
//
// # Corpus evidence
//
//   - probe, odg: the pinned LibreOffice prints a solid background, a gradient,
//     a hatch and a stretched picture, the page's own or its master's, within
//     the margins of the page layout, the gradient and the picture fitted to
//     that area. With draw:background-size="full" on the master's style each
//     covers the page; on the page's own style it changes nothing. A flat
//     presentation of the same pages prints the same.
//   - probe, odg: margins that cross, 12 cm on each side of a page 21 cm wide,
//     leave the background between them.
func (r *reader) backgroundMargins(mp *odf.MasterPage, mdp odf.Props) [4]float64 {
	if !r.app.backgroundInMargins || mp == nil || mdp.Get("draw:background-size") == "full" {
		return [4]float64{}
	}
	pl := r.styles.PageLayouts[mp.PageLayout]
	if pl == nil {
		return [4]float64{}
	}
	return pageMargins(pl)
}

// The A4 paper, 21 cm by 29.7 cm.
const (
	a4Width  = 21 * 72 / 2.54
	a4Height = 29.7 * 72 / 2.54
)

// notesSize returns the notes page size of a master page: the page
// layout its presentation:notes names (ODF 1.3, Part 3, 16.19), 0 by 0
// when it has none.
func (r *reader) notesSize(mp *odf.MasterPage) (float64, float64) {
	if mp == nil {
		return 0, 0
	}
	notes := mp.El.Child(odf.NSPresentation, "notes")
	pl := r.styles.PageLayouts[notes.A(odf.NSStyle, "page-layout-name")]
	if pl == nil {
		return 0, 0
	}
	w, okW := odf.Length(pl.Page.Get("fo:page-width"))
	h, okH := odf.Length(pl.Page.Get("fo:page-height"))
	if !okW || !okH || w <= 0 || h <= 0 {
		return 0, 0
	}
	return w, h
}

// notesMaster reads the notes page of the master page mp (ODF 1.3, Part
// 3, 16.19 presentation:notes) into the notes layout of doc: its
// draw:page-thumbnail as the slide's box, its frame of
// presentation:class notes as the notes text's, and its shapes of no
// class as the shapes every notes page draws. Its header, footer,
// date-time and page-number placeholders are left out: Impress prints
// none of them on a notes page whose settings it was not given.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf112557.odp prints no date of its notes master
//     on its notes pages.
func (r *reader) notesMaster(doc *slides.Document, mp *odf.MasterPage) {
	if mp == nil {
		return
	}
	notes := mp.El.Child(odf.NSPresentation, "notes")
	if notes == nil {
		return
	}
	box := func(el *odf.Element) typeset.Rect {
		x, _ := odf.Length(el.A(odf.NSSVG, "x"))
		y, _ := odf.Length(el.A(odf.NSSVG, "y"))
		w, _ := odf.Length(el.A(odf.NSSVG, "width"))
		h, _ := odf.Length(el.A(odf.NSSVG, "height"))
		return typeset.Rect{X: x, Y: y, Width: max(w, 0), Height: max(h, 0)}
	}
	var decorations, frame []*odf.Element
	for _, el := range notes.Children {
		class := el.A(odf.NSPresentation, "class")
		switch {
		case el.Is(odf.NSDraw, "page-thumbnail"):
			doc.NotesSlideBox = box(el)
		case el.Is(odf.NSDraw, "frame") && class == "notes":
			doc.NotesTextBox = box(el)
			frame = []*odf.Element{el}
		case class == "" && !el.IsText():
			decorations = append(decorations, el)
		}
	}
	pc := &pageCtx{scope: odf.ScopeStyles, mp: mp, master: true}
	doc.NotesShapes = r.shapeList(decorations, pc, 0)
	// The notes box is a placeholder the master hides on its own: read it
	// as a page reads its shapes.
	doc.NotesFrame = r.shapeList(frame, &pageCtx{scope: odf.ScopeStyles, mp: mp}, 0)
	doc.NotesMasterAlways = true
}

// defaultSlidePrefix starts the name Impress shows for a page the user did
// not name, "Slide" and the page's position.
const defaultSlidePrefix = "Slide "

// pageName returns the name the application shows for the n-th page, named
// name in the file: "Slide n", or "Page n" in a drawing, for no name, for
// "page" and the number n, which is how LibreOffice stores a page the user did
// not name (sd's API names), and for any name that starts with "Slide ", which
// both applications take for one Impress showed and number again; else the
// name.
//
// # Corpus evidence
//
//   - probe, odp: the bookmarks of the pinned LibreOffice for a deck of
//     pages named on purpose. "page4" in fourth place and "page08" in
//     eighth read "Slide 4" and "Slide 8"; "page7" in first place,
//     "page13" in fifteenth and "page12x" keep their names. "Slide 9" in
//     second place, "Slide x", "Slide 07" and "Slide 10 end" read "Slide"
//     and their position. "Slides", "Slide", "slide 2" and "Page 12" keep
//     their names.
func (a *application) pageName(name string, n int) string {
	shown := fmt.Sprintf("%s%d", a.unnamed, n)
	if name == "" || strings.HasPrefix(name, defaultSlidePrefix) {
		return shown
	}
	digits, ok := strings.CutPrefix(name, "page")
	if !ok || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return name
	}
	// A number past int's range names no position.
	if v, err := intconv.Atoi(digits); err == nil && v == n {
		return shown
	}
	return name
}

// pastPages reports whether the conversion's pages cannot print all of pages
// that it prints. It reads no slide.
func (r *reader) pastPages(pages []*odf.Element) bool {
	if len(pages) <= r.maxPrinted {
		return false
	}
	printed := 0
	for _, pg := range pages {
		if r.hiddenSlides || !r.hidden(r.pageProps(pg)) {
			printed++
		}
	}
	return printed > r.maxPrinted
}

// pageProps returns the drawing-page properties of the style of the
// draw:page pg.
func (r *reader) pageProps(pg *odf.Element) odf.Props {
	return r.styles.Resolve(odf.ScopeContent, odf.FamilyDrawingPage, pg.A(odf.NSDraw, "style-name"), odf.DrawingPageProps)
}

// hidden reports a slide the show skips, dp its drawing-page properties
// (ODF 1.3, Part 3, presentation:visibility).
func (r *reader) hidden(dp odf.Props) bool {
	return r.app.slideShow && dp.Get("presentation:visibility") == "hidden"
}

// slide reads one draw:page (ODF 1.3, Part 3, 10.2.4): its drawing-page
// style's visibility and background (17.25), the master page's shapes
// that show through, its own shapes, its title and its notes. Its size is that
// of its own master page's layout (16.5): the first page's is the document's,
// for the blank page of a show of no slide.
//
// # Corpus evidence
//
//   - probe, odg: of three pages whose master pages are 21 by 14.8 cm, 14.8 by
//     21 cm and 30 by 10 cm, the pinned LibreOffice prints each at the size of
//     the first, in a drawing and in a presentation, cutting what lies past
//     it. It keeps the three sizes when it saves the drawing or the
//     presentation, to a flat file and to an ODP package.
func (r *reader) slide(pg *odf.Element, n int) *slides.Slide {
	s := &slides.Slide{Name: r.app.pageName(pg.A(odf.NSDraw, "name"), n)}
	mp := r.masterOf(pg)
	r.lastMaster = mp
	s.Width, s.Height = r.pageSize(mp)
	dp := r.pageProps(pg)
	var mdp odf.Props
	if mp != nil {
		mdp = r.styles.Resolve(odf.ScopeStyles, odf.FamilyDrawingPage, mp.El.A(odf.NSDraw, "style-name"), odf.DrawingPageProps)
	}
	s.Hidden = r.hidden(dp)
	var behind odf.Behind
	if r.backgrounds && (!r.app.slideShow || dp.Get("presentation:background-visible") != "false") {
		// A page's own fill replaces the master's background; none, or no
		// fill at all, shows the master's (20.232).
		bp := mdp
		if f := dp.Get("draw:fill"); f != "" && f != "none" {
			bp = dp
		}
		s.Background = r.fill(bp, "none")
		behind = r.draw.Behind(bp, "none")
		s.BackgroundMargins = r.backgroundMargins(mp, mdp)
	}
	pc := &pageCtx{scope: odf.ScopeContent, mp: mp, behind: behind, number: n, wholeMaster: !r.app.slideShow}
	if r.app.slideShow {
		pc.decls(r, pg, dp)
	}
	if mp != nil && (!r.app.slideShow || dp.Get("presentation:background-objects-visible") != "false") {
		shared := r.masterShapes(pc)
		if r.model.Take(len(shared), int64(unsafe.Sizeof(shared[0])), "shapes") {
			s.Shapes = slices.Clone(shared)
		}
	}
	r.pageForms, r.pageFields = nil, nil
	if forms := pg.Child(odf.NSOffice, "forms"); forms != nil {
		r.pageForms = odf.FormIndex(forms)
	}
	s.Shapes = append(s.Shapes, r.shapeList(pg.Children, pc, 0)...)
	s.Fields, r.pageFields = r.pageFields, nil
	if r.annotate {
		s.Comments = r.pageComments(pg)
	}
	s.Title = r.title(pg, pc)
	if notes := pg.Child(odf.NSPresentation, "notes"); notes != nil {
		r.notes(s, notes, pc)
		s.HasNotes = hasElements(notes)
	}
	return s
}

// masterKey names the shapes of a master page as a slide shows them: the page
// and what its shapes take of the slide, the background an automatic text
// color is chosen against, its declarations and its display flags but the
// header's, which no slide shows.
type masterKey struct {
	mp                               *odf.MasterPage
	behind                           odf.Behind
	footer, header                   string
	showFooter, showDate, showNumber bool
	date                             *odf.Element
}

// masterShapes returns the shapes of the master page of the slide pc that
// show on it, read once for the slides that show them alike, which share
// them: no reader writes to them afterwards.
func (r *reader) masterShapes(pc *pageCtx) []*slides.Shape {
	key := masterKey{
		mp: pc.mp, behind: pc.behind, footer: pc.footer, header: pc.header, date: pc.date,
		showFooter: pc.showFooter, showDate: pc.showDate, showNumber: pc.showNumber,
	}
	if shapes, ok := r.masters[key]; ok {
		return shapes
	}
	mc := *pc
	mc.scope, mc.master = odf.ScopeStyles, true
	shapes := r.shapeList(pc.mp.El.Children, &mc, 0)
	if r.masters == nil {
		r.masters = map[masterKey][]*slides.Shape{}
	}
	r.masters[key] = shapes
	return shapes
}

// hasElements reports an element holding an element: a page's notes
// with a thumbnail or a frame, which Impress prints as a notes page with
// its boxes, where a page without notes prints its slide alone in the
// default layout.
//
// # Corpus evidence
//
//   - probe, odp: a flat presentation of three pages, the first without
//     presentation:notes, the second with a thumbnail and an empty notes
//     placeholder, the third with a notes frame alone, prints with notes
//     pages the first slide large at the page's top, the second at its
//     thumbnail's box, the third's notes frame without the slide.
func hasElements(el *odf.Element) bool {
	for _, k := range el.Children {
		if !k.IsText() {
			return true
		}
	}
	return false
}

// title returns the text of the page's title placeholder (ODF 1.3, Part
// 3, 19.393 presentation:class title), its lines joined by spaces.
func (r *reader) title(pg *odf.Element, pc *pageCtx) string {
	for _, el := range pg.Children {
		if !el.Is(odf.NSDraw, "frame") || el.A(odf.NSPresentation, "class") != "title" || el.A(odf.NSPresentation, "placeholder") == "true" {
			continue
		}
		var parts []string
		var body *slides.TextBody
		r.model.Measure(func() { body = r.textBody(el.Child(odf.NSDraw, "text-box"), r.shapeStyle(el, pc), pc) })
		for _, p := range body.Paragraphs {
			var b strings.Builder
			for _, run := range p.Runs {
				if run.Break {
					b.WriteByte(' ')
				}
				b.WriteString(run.Text)
			}
			if t := strings.Join(strings.Fields(b.String()), " "); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// notes reads into s a page's presentation:notes (ODF 1.3, Part 3, 16.19):
// the paragraphs of its notes placeholder (presentation:class notes), else
// of the text frames it holds, which a converted document writes without
// a class, with the fill and line of the notes placeholder's style, and, when
// notes pages print, its other shapes of no class.
//
// # Corpus evidence
//
//   - litho/odp: notes-pages' notes frames, of no style in a document of
//     no styles, print on a filled and outlined box in white, the
//     default graphic style's fill, line and text colour.
func (r *reader) notes(s *slides.Slide, notes *odf.Element, pc *pageCtx) {
	var text []slides.Paragraph
	var others []*odf.Element
	textFrame := func(el *odf.Element) bool {
		return el.Is(odf.NSDraw, "frame") && el.Child(odf.NSDraw, "text-box") != nil
	}
	for _, el := range notes.Children {
		class := el.A(odf.NSPresentation, "class")
		if el.IsText() || el.A(odf.NSPresentation, "placeholder") == "true" || el.Is(odf.NSDraw, "page-thumbnail") {
			// A notes page draws its slide in the box its master gives.
			continue
		}
		if r.annotate && (el.Is(odf.NSOffice, "annotation") || el.Is(odf.NSOfficeOOO, "annotation")) {
			r.warn("comments", warn.ContentUnsupported, warn.Omitted, "comments of a notes page are not written")
			continue
		}
		if class == "" {
			others = append(others, el)
		}
		if !textFrame(el) {
			continue
		}
		ss := r.shapeStyle(el, pc)
		body := r.textBody(el.Child(odf.NSDraw, "text-box"), ss, pc)
		if class != "notes" {
			text = append(text, body.Paragraphs...)
			continue
		}
		if s.Notes == nil {
			s.NotesFill, s.NotesLine = r.fill(ss.graphic, "solid"), r.line(ss.graphic)
		}
		s.Notes = append(s.Notes, body.Paragraphs...)
	}
	if len(s.Notes) == 0 {
		s.Notes, others = text, slices.DeleteFunc(others, textFrame)
	}
	if r.notesPages {
		s.NotesShapes = r.shapeList(others, pc, 0)
	}
}
