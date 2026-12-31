package odp

import (
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// application is what differs between the two LibreOffice applications that
// print the draw:page elements of a document: Impress a presentation, Draw a
// drawing. The rest of the format is the same in both (ODF 1.3, Part 3, 3.5
// office:drawing and 3.6 office:presentation).
//
// # Corpus evidence
//
//   - probe, odg: the pinned LibreOffice prints the same pages twice, as a
//     flat drawing and as a flat presentation. A page without a name, "page2"
//     in second place and "Slide 7" in seventh are bookmarked "Page 1", "Page
//     2" and "Page 7" in the drawing, "Slide 1", "Slide 2" and "Slide 7" in
//     the presentation; "Page 9" in third place, "Plan", "page9" in sixth and
//     "page" keep their names in both, and a field of the page's name shows
//     the same.
//   - probe, odg: of a page hidden, one without its master's shapes, one
//     without its master's background and one plain, the pinned LibreOffice
//     prints and exports all four of the drawing with the master's shapes and
//     background; it exports three of the presentation, and prints the hidden
//     one too.
//   - probe, odg: a master page's title, outline, header, footer, date and
//     page number placeholders all print in the drawing, the header, footer
//     and date fields empty whatever declarations the page names; the
//     presentation prints none of the title, outline and page number, and the
//     footer and the date with what the page declares.
//   - probe, odg: of pages whose master pages are 14.8 by 21 cm, 21 by 14.8
//     cm and 18 by 18 cm, the pinned LibreOffice prints and exports every one
//     at 14.8 by 21 cm, cutting what lies past it, and saves each with its own
//     size.
type application struct {
	// document names its documents in an error, and the child of office:body
	// that holds the pages.
	document string
	// mime and template are the media types of a document and of a template.
	mime, template string
	// unnamed starts the name shown for a page the user did not name, the
	// page's position after it.
	unnamed string
	// slideShow says that a page is the slide of a show: it may be hidden,
	// hide its master's background and shapes, and declare the text of the
	// placeholders of its master that show on it (ODF 1.3, Part 3, 10.9.3 and
	// 20.232 to 20.236). Without it a page and its whole master print.
	slideShow bool
	// shapeLayers says that a shape prints as its own layer says
	// ([readLayers], [reader.layerPrints]), a form control and a page's
	// background as well, and a group by its shapes. Without it a group's
	// layer decides for its shapes, and controls and backgrounds print
	// whatever their layer.
	shapeLayers bool
	// viewLayers says that the settings of the document's view may name the
	// layers that print in place of the layers themselves.
	viewLayers bool
	// backgroundInMargins says that a page's background stays within the
	// margins of its page layout ([reader.backgroundMargins]); without it the
	// background covers the page.
	backgroundInMargins bool
	// ownSizes says that each page has the size of its own master page's
	// layout; without it every page has the first one's.
	ownSizes bool
	// previousMaster says that a page that names no master page the document
	// has takes the one of the page before it; without it, and for the first
	// page, it takes the document's first ([reader.masterOf]).
	previousMaster bool
}

// impress and draw are the two applications.
var (
	impress = application{document: "presentation", mime: odf.MimePresentation, template: odf.MimePresentationTemplate, unnamed: defaultSlidePrefix, slideShow: true}
	draw    = application{document: "drawing", mime: odf.MimeGraphics, template: odf.MimeGraphicsTemplate, unnamed: "Page ", shapeLayers: true, viewLayers: true, backgroundInMargins: true, ownSizes: true, previousMaster: true}
)

// defaultSize returns the size of a page whose master page names none: the
// screen format of a new presentation; for a drawing the default paper of the
// options, else A4, as a text document takes it.
//
// # Corpus evidence
//
//   - probe, odg: a flat drawing of no page, whose master page names 21 by
//     14.8 cm, prints one blank page of 595.276 by 841.89 points, and one
//     whose master page names no page layout prints its page at that size; a
//     flat presentation is exported at 793.701 by 446.457 points for each.
func (a *application) defaultSize(opts office.Options) (w, h float64) {
	if a.slideShow {
		return defaultSlideWidth, defaultSlideHeight
	}
	return opts.DefaultPage(a4Width, a4Height)
}
