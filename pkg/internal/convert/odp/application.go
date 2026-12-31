package odp

import "github.com/gotenberg/litho/pkg/internal/odf"

// application is what differs between the two LibreOffice applications that
// print the draw:page elements of a document: Impress a presentation, Draw a
// drawing. The rest of the format is the same in both (ODF 1.3, Part 3, 3.5
// office:drawing and 3.6 office:presentation).
type application struct {
	// document names its documents in an error, and the child of office:body
	// that holds the pages.
	document string
	// mime and template are the media types of a document and of a template.
	mime, template string
}

// impress and draw are the two applications.
var (
	impress = application{document: "presentation", mime: odf.MimePresentation, template: odf.MimePresentationTemplate}
	draw    = application{document: "drawing", mime: odf.MimeGraphics, template: odf.MimeGraphicsTemplate}
)
