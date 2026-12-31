package xlsx

import (
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// objectPicture is the ObjectType of a shape that shows an embedded or
// linked object by its picture (ECMA-376 Part 4, 14.4.2.3 ST_ObjectType).
const objectPicture = "Pict"

// object reads into d the embedded object the VML shape sp of shape type
// typ (nil for none) of the VML drawing part shows (ECMA-376 Part 1,
// 18.3.1.59 oleObject; Part 4, 14.1.2.11 imagedata): the picture the
// application that made the object left of it, over the shape's fill and
// under its outline. It reports false, with a warning, for an object
// without a picture. The object itself is never opened.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/WithEmbeded.xlsx and
//     spreadsheet/bug64512_embed.xlsx: Excel prints the cells of an
//     embedded workbook and the icons of packages, each on white in a
//     black frame of 0.75 points, their shapes filled with window and
//     stroked with windowText.
func (w *sheetReader) object(part string, sp, typ *ooxml.Element, d *sheet.Drawing) bool {
	ref := ooxml.VMLPicture(sp.Child(ooxml.NSV, "imagedata"))
	d.Alt = ooxml.VMLAlt(sp)
	if ref.Embed == "" {
		w.r.warn(warn.ContentUnsupported, warn.Omitted, "an embedded object without a picture of it is left out")
		return false
	}
	pic := w.r.loadPicture(part, ref.Embed)
	if pic == nil {
		return false
	}
	d.Picture = ooxml.Framed(ooxml.Cropped(pic, ref.Crop), nil, w.r.checkStops(ooxml.VMLShapeStyle(w.r.dashes, sp, typ)), 0)
	return true
}

// printedAnchor returns the anchor a, its offsets in points of the
// screen, as Excel prints it ([reader.anchorOf]).
func (r *reader) printedAnchor(a sheet.Anchor) sheet.Anchor {
	a.DX, a.DY = printedOffset(a.DX, r.digitWidth/max(r.screenDigit, 1)), printedOffset(a.DY, r.standardPrinted*printerPixel/max(r.standardScreen, 1))
	return a
}
