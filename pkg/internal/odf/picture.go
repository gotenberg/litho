package odf

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/metafile"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// ErrExternalPicture reports a picture or a font linked outside the
// package, which a converter does not fetch.
var ErrExternalPicture = errors.New("odf: the picture is linked outside the package")

// pictureLabel names a picture in a message: "picture " and the entry
// href names, or "an embedded picture" for one held as base64 data.
func pictureLabel(href string) string {
	if href == "" {
		return "an embedded picture"
	}
	return "picture " + warn.Shown(href)
}

// FontBytes returns the font program an svg:font-face-uri embeds (ODF
// 1.3, Part 3, 16.23): the package entry its xlink:href names, else its
// office:binary-data child in base64, which a flat document uses. It
// fails as [Package.embeddedBytes] does.
func (p *Package) FontBytes(ctx context.Context, uri *Element) ([]byte, error) {
	return p.embeddedBytes(ctx, uri.A(NSXLink, "href"), uri.Child(NSOffice, "binary-data"), "font")
}

// errNotBase64 reports office:binary-data that does not decode.
var errNotBase64 = fmt.Errorf("%w: not base64", office.ErrMalformed)

// embeddedBytes returns the bytes of a picture or a font, what: the package
// entry href names, else the office:binary-data bin in base64 (ODF 1.3, Part
// 3, 10.4.5), which a flat document uses. It fails with [ErrExternalPicture]
// for an href that holds "://" or is a data: URI, an error [IsNotExist]
// reports for an entry the package does not hold, the errors of
// [Package.ReadFile], and office.ErrMalformed for base64 that does not decode
// or for neither.
func (p *Package) embeddedBytes(ctx context.Context, href string, bin *Element, what string) ([]byte, error) {
	if href != "" {
		if strings.Contains(href, "://") || strings.HasPrefix(href, "data:") {
			return nil, ErrExternalPicture
		}
		if p.Flat {
			return nil, fmt.Errorf("%w: %s", errNoEntry, warn.Shown(href))
		}
		return p.ReadFile(ctx, href)
	}
	if bin == nil {
		return nil, fmt.Errorf("%w: a %s with neither an href nor binary data", office.ErrMalformed, what)
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(bin.TextContent()), ""))
	if err != nil {
		return nil, fmt.Errorf("%w: a %s's binary data does not decode: %w", errNotBase64, what, err)
	}
	return data, nil
}

// undrawnFormat names the raster formats LibreOffice keeps in a document
// and prints as its broken-picture placeholder, which the converters
// leave out with a warning naming the format: "ICO" (the Windows icon
// directory) and "JPEG 2000", told by their signatures; "" for any other.
func undrawnFormat(data []byte) string {
	switch imagefile.Sniff(data) {
	case imagefile.ICO:
		return "ICO"
	case imagefile.JPEG2000:
		return "JPEG 2000"
	case imagefile.Unknown, imagefile.PNG, imagefile.JPEG, imagefile.GIF, imagefile.WebP, imagefile.BMP, imagefile.TIFF, imagefile.SVG:
	}
	return ""
}

// isStarView reports whether data is a StarView metafile by its signature,
// which litho does not draw. Package metafile draws the Windows metafiles,
// EMF and WMF.
func isStarView(data []byte) bool {
	return bytes.HasPrefix(data, []byte("VCLMTF"))
}

// SVGWidth and SVGHeight are the size of an SVG picture that gives none:
// 300 by 150 pixels, a replaced element's default object size (CSS 2.1,
// 10.3.2 and 10.6.2).
const (
	SVGWidth  = 300 * css.Pt
	SVGHeight = 150 * css.Pt
)

// minMetafileSide is the smallest side a metafile picture takes, in
// points: the layout refuses a picture without a positive size.
const minMetafileSide = 1e-3

// PictureDecoder decodes the pictures of an OpenDocument document.
type PictureDecoder struct {
	// Fonts set the text of a vector picture.
	Fonts *text.Fonts
	// SVG places an SVG drawing; nil draws it at its own size,
	// [SVGWidth] by [SVGHeight] when it gives none.
	SVG func(*svg.Document) *layout.Picture
	// Warn reports what is not drawn faithfully: the construct a warning
	// is given once for, its code, its effect and its message.
	Warn func(construct string, code warn.Code, effect warn.Effect, msg string)
	// Stop reports whether an error ends the conversion, and keeps it.
	Stop func(error) bool
}

// Picture reads the picture a draw:image of p holds (ODF 1.3, Part 3,
// 10.4.4), the entry href or, for no href, its office:binary-data bin, and
// decodes it as [PictureDecoder.Decode] does. It returns nil, reported, for
// one linked outside the package, one p does not hold or one that does not
// read.
func (r *PictureDecoder) Picture(ctx context.Context, p *Package, href string, bin *Element) (*layout.Picture, error) {
	data, err := p.embeddedBytes(ctx, href, bin, "picture")
	switch {
	case err == nil:
		return r.Decode(ctx, data, href)
	case errors.Is(err, ErrExternalPicture):
		r.Warn("external-picture", warn.PictureMissing, warn.Omitted, "a linked picture outside the package is not fetched")
	case r.Stop(err):
	case errors.Is(err, errNotBase64):
		r.Warn("binary-data", warn.PictureUnreadable, warn.Omitted, "an inline picture's base64 does not decode")
	default:
		r.Warn("missing-picture", warn.PictureMissing, warn.Omitted, fmt.Sprintf("a picture is not read: %v", err))
	}
	return nil, nil
}

// Decode decodes the picture data, the entry href names or "" for one held
// as base64 data. A raster picture is of the size its resolution gives, as
// LibreOffice reads it, or of 96 pixels an inch when it states none. It
// returns nil for a picture that is not drawn, reported, and when Stop took
// the error. The error is that of an embedded PDF whose page does not draw,
// which the caller reports: its frame may hold a replacement picture.
func (r *PictureDecoder) Decode(ctx context.Context, data []byte, href string) (*layout.Picture, error) {
	if isPDF(data) {
		// LibreOffice prints an embedded PDF's first page as the page
		// itself, its text text, ahead of the frame's bitmap replacement.
		src, err := typeset.PDFPageImage(ctx, data, 0)
		if err != nil {
			if r.Stop(err) {
				return nil, nil
			}
			return nil, err
		}
		return &layout.Picture{Width: float64(src.Width), Height: float64(src.Height), Source: src}, nil
	}
	if name := metafile.Format(data); name != "" {
		mf, err := metafile.Parse(ctx, data, metafile.Options{Fonts: r.Fonts, Fallback: text.FallbackLibreOffice})
		if err != nil {
			if r.Stop(err) {
				return nil, nil
			}
			r.Warn("picture-"+strings.ToLower(name), warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture is not drawn: %v", name, err))
			return nil, nil
		}
		svg.Collect(ctx, mf, metafile.Label(data, href))
		return &layout.Picture{Width: max(mf.Width, minMetafileSide), Height: max(mf.Height, minMetafileSide), Vector: mf.Draw, Held: &mf.Held}, nil
	}
	if isStarView(data) {
		r.Warn("picture-svm", warn.PictureFormatUnsupported, warn.Omitted, "SVM pictures are not drawn")
		return nil, nil
	}
	if imagefile.Sniff(data) == imagefile.SVG {
		doc, err := svg.Parse(ctx, data, svg.Options{Fonts: r.Fonts, Animation: css.AnimationsOff})
		if err != nil {
			if r.Stop(err) {
				return nil, nil
			}
			r.Warn("svg", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("an SVG picture is not drawn: %v", err))
			return nil, nil
		}
		svg.Collect(ctx, doc, svg.PictureLabel(href))
		if r.SVG != nil {
			return r.SVG(doc), nil
		}
		s := doc.Size()
		w, h := s.Width, s.Height
		if !s.HasWidth || !s.HasHeight || w <= 0 || h <= 0 {
			w, h = SVGWidth, SVGHeight
		}
		return &layout.Picture{Width: w, Height: h, Vector: doc.Draw}, nil
	}
	if name := undrawnFormat(data); name != "" {
		r.Warn("picture-"+strings.ToLower(name), warn.PictureFormatUnsupported, warn.Omitted, fmt.Sprintf("%s pictures are not drawn", name))
		return nil, nil
	}
	cfg, format, err := imagefile.DecodeConfig(data)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		r.Warn("picture-format", warn.PictureFormatUnsupported, warn.Omitted, "a picture in an unknown format is not drawn")
		return nil, nil //nolint:nilerr // reported as a warning
	}
	ctx = imagefile.Labelled(ctx, pictureLabel(href))
	tooLarge := limits.BudgetFrom(ctx).CheckPicture(cfg.Width, cfg.Height)
	pic := &layout.Picture{Width: float64(cfg.Width) * css.Pt, Height: float64(cfg.Height) * css.Pt}
	if dx, dy, ok := office.Density(data); ok {
		pic.Width, pic.Height = float64(cfg.Width)*72/dx, float64(cfg.Height)*72/dy
	}
	if limits.Stops(tooLarge) {
		// Strict limits: the picture is not read reduced.
		r.Stop(fmt.Errorf("%s: %w", pictureLabel(href), tooLarge))
		return nil, nil
	}
	if tooLarge != nil {
		pic, _ = reducedPicture(ctx, pic, data, tooLarge, r.Warn, r.Stop)
		return pic, nil
	}
	if format == "jpeg" && typeset.KeepsJPEG(cfg.ColorModel) {
		src, err := imagefile.JPEGImage(ctx, data)
		if err != nil {
			if r.Stop(err) {
				return nil, nil
			}
			r.Warn("picture-decode", warn.PictureUnreadable, warn.Omitted, "a jpeg picture does not decode")
			return nil, nil
		}
		pic.Source = src
		return pic, nil
	}
	if format == "png" {
		src, ok, err := typeset.PNGImage(ctx, data, nil)
		if err != nil {
			if r.Stop(err) {
				return nil, nil
			}
			r.Warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a png picture does not encode: %v", err))
			return nil, nil
		}
		if ok {
			pic.Source = src
			return pic, nil
		}
	}
	if !imagefile.DecodeFits(ctx, data, cfg) {
		if pic, done := reducedPicture(ctx, pic, data, nil, r.Warn, r.Stop); done {
			return pic, nil
		}
	}
	im, err := imagefile.Decode(ctx, data)
	if err != nil {
		if r.Stop(err) {
			return nil, nil
		}
		r.Warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture does not decode", format))
		return nil, nil
	}
	src, err := imagefile.EncodeDecoded(ctx, im)
	if err != nil {
		if r.Stop(err) {
			return nil, nil
		}
		r.Warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture does not encode: %v", format, err))
		return nil, nil
	}
	pic.Source = src
	return pic, nil
}

// reducedPicture reads the picture data reduced into pic
// ([imagefile.ReducedPicture]): one past the pixel cap, which tooLarge
// reports, or else one the memory budget cannot hold decoded. It returns
// pic, reported, or nil when the picture does not decode, reported, or when
// stop says the error ends the conversion; done is false only for a picture
// the budget cannot hold that cannot be read reduced, which the caller
// decodes as before, so that the budget refuses it. report takes the
// construct a warning is given once for, its code, its effect and its
// message.
func reducedPicture(ctx context.Context, pic *layout.Picture, data []byte, tooLarge error, report func(construct string, code warn.Code, effect warn.Effect, msg string), stop func(error) bool) (_ *layout.Picture, done bool) {
	src, note, err := imagefile.ReducedPicture(ctx, data, tooLarge != nil)
	switch {
	case err == nil:
		pic.Source = src
		report("picture-reduced", warn.LimitReached, warn.Approximated, note)
		return pic, true
	case stop(err):
	case tooLarge == nil && errors.Is(err, imagefile.ErrUnreducible):
		return nil, false
	default:
		report("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a picture does not decode: %v", err))
	}
	return nil, true
}

// CropPicture returns pic cut to fo:clip, "rect(top, right, bottom, left)"
// (ODF 1.3, Part 3, 20.186; XSL 1.0, 7.21.1): the insets in the
// picture's natural size; the picture keeps its frame's box and shows
// the rest. pic itself for no clip, one that does not parse or one that
// leaves nothing.
func CropPicture(pic *layout.Picture, clip string) *layout.Picture {
	inner, ok := strings.CutPrefix(strings.TrimSpace(clip), "rect(")
	if !ok {
		return pic
	}
	parts := strings.FieldsFunc(strings.TrimSuffix(inner, ")"), func(r rune) bool { return r == ',' || r == ' ' })
	if len(parts) != 4 {
		return pic
	}
	var in [4]float64
	for i, p := range parts {
		v, ok := Length(p)
		if !ok && p != "auto" {
			return pic
		}
		in[i] = max(v, 0)
	}
	w := pic.Width - in[css.Left] - in[css.Right]
	h := pic.Height - in[css.Top] - in[css.Bottom]
	if w <= 0 || h <= 0 || in == [4]float64{} {
		return pic
	}
	return &layout.Picture{Width: w, Height: h, Held: pic.Held, Vector: func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		sx, sy := rect.Width/w, rect.Height/h
		full := typeset.Rect{X: rect.X - float64(in[css.Left]*sx), Y: rect.Y - float64(in[css.Top]*sy), Width: pic.Width * sx, Height: pic.Height * sy}
		return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: typeset.RectOps(rect)}, Content: pic.Paint(ctx, full)}}
	}}
}

// isPDF reports whether data is a PDF file by its header (ISO 32000-1,
// 7.5.2): LibreOffice stores a PDF a document embeds as a picture as the
// file itself, a draw:image beside its bitmap replacement.
func isPDF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("%PDF-"))
}

// MediaType returns the manifest's media type of the entry or directory
// name, "" when the manifest does not list it (ODF 1.3, Part 2, 4.3): an
// embedded object's directory, "Object 1/", is listed with its document's
// media type, application/vnd.oasis.opendocument.chart for a chart.
func (p *Package) MediaType(name string) string {
	return p.mediaTypes[cleanName(name)]
}

// MimeChart is the media type of an OpenDocument chart (ODF 1.3, Part 3,
// Appendix C).
const MimeChart = "application/vnd.oasis.opendocument.chart"
