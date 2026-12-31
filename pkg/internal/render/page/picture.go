package page

import (
	"image"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/icc"
	pdfimage "github.com/gotenberg/litho/pkg/internal/graphics/image"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/imgpaint"
	"github.com/gotenberg/litho/pkg/internal/render/recent"
	"github.com/gotenberg/litho/pkg/models"
)

// picture is an image XObject as its painting reads it.
type picture struct {
	// img is the colour, nil for an image mask.
	img image.Image
	// masks are the image's own, and for an image mask its stencil alone.
	masks imgpaint.Masks
	// stream is the image img is decoded from, reduced when it is the reduced
	// reading of the image named ([renderer.reduceImage]).
	stream  ast.PdfStream
	reduced bool
	// planes are the colour in a blending colour space ([renderer.nativeImage]),
	// kept as a picture of their own without the rest.
	planes []image.Image
	// work is what decoding the picture counts in the work of the render, at each
	// painting: one kept has its samples read again.
	work int64
	// spaces is the dictionary [pictureKey.spaces] is the identity of, held so
	// that no other takes it while the picture is kept.
	spaces ast.PdfDict
}

// pictureKey names a picture: the image, and what decoding it reads besides.
type pictureKey struct {
	// ref is zero for a picture that is not kept ([pictureCache.repeated]).
	ref ast.PdfIndirectRef
	// intent is the rendering intent and the black point compensation of the
	// graphics state ([renderer.imageIntent]).
	intent icc.Intent
	// spaces is the identity of the /ColorSpace resources, whose default colour
	// spaces stand in for the device spaces (ISO 32000-1, 8.6.5.6).
	spaces uintptr
	// inks is how many components the blending colour space has, 0 for the
	// picture in sRGB.
	inks int
	// cols and rows are the grid an image or a mask past maxPixels is reduced
	// for, 0 where neither passes it.
	cols, rows int
}

// pictureCacheShare divides the stream budget into the bytes of the pictures one
// render keeps decoded: 16 MiB under the default. Anti-DoS guard, not
// spec-mandated: pictures past it are decoded at each painting, as every image is
// at its first. The images a page paints over and over are small, a glyph or a
// hatching drawn as an image mask.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_400_400730: 171 million samples decoded for the half
//     million its images hold; thread_400_400230: 126 million for 0.4 million.
const pictureCacheShare = 16

// canvasPixelBytes is what a pixel of an offscreen raster takes: four float32.
const canvasPixelBytes = 16

// pictureEntryBytes is what a kept picture counts besides its samples.
const pictureEntryBytes = 1 << 10

// pictureCache keeps the pictures a render paints more than once. It takes only
// the room the offscreen rasters leave in the render pixel budget, and gives it
// back as they need it ([renderer.reserve]): no raster is refused or made coarser
// for a picture.
type pictureCache struct {
	recent.Cache[pictureKey, *picture]
	// painted holds the images painted so far. One is kept from its second
	// painting on: most are painted once, and keeping them would hold every
	// image of the page.
	painted map[ast.PdfIndirectRef]bool
	limit   int64
}

func newPictureCache(l models.Limits) *pictureCache {
	return &pictureCache{painted: make(map[ast.PdfIndirectRef]bool), limit: limits.WithDefaults(l).MaxStreamBytes / pictureCacheShare}
}

// repeated returns ref where the image it names was painted before, and records
// this painting. It returns the zero reference for the first painting, and for
// an inline image, which has no object to be named by.
func (c *pictureCache) repeated(ref ast.PdfIndirectRef) ast.PdfIndirectRef {
	if ref.ObjectNum == 0 || c.painted[ref] {
		return ref
	}
	c.painted[ref] = true
	return ast.PdfIndirectRef{}
}

// keepPicture keeps p under key where it fits, unless key names no image.
func (r *renderer) keepPicture(key pictureKey, p *picture) {
	if key.ref.ObjectNum == 0 {
		return
	}
	room := min(r.pictures.limit, (r.budget-r.offscreen.live)*canvasPixelBytes)
	if n := p.bytes(); n <= room {
		r.pictures.Put(key, p, n, room)
		r.shrinkGroups()
	}
}

// bytes returns what p counts in a [pictureCache].
func (p *picture) bytes() int64 {
	n := int64(pictureEntryBytes)
	if p.reduced {
		// The document holds the data of an image it names.
		n += p.stream.DataSize()
	}
	for _, img := range append([]image.Image{p.img}, p.planes...) {
		n += imageBytes(img)
	}
	for _, plane := range []*imgpaint.Alpha{p.masks.Mask, p.masks.SMask} {
		if plane != nil {
			n += int64(len(plane.A))
		}
	}
	return n
}

// imageBytes returns the bytes the samples of img take.
func imageBytes(img image.Image) int64 {
	switch m := img.(type) {
	case nil:
		return 0
	case *image.Gray:
		return int64(len(m.Pix))
	case *image.RGBA:
		return int64(len(m.Pix))
	case *image.NRGBA:
		return int64(len(m.Pix))
	}
	// The largest pixel the image package has is four 16-bit components.
	return pixelsOf(img.Bounds()) * 8
}

// maskPicture is [picture] of the image mask ref names, whose dictionary is
// stream's, decoded for the grid of cols by rows ([pdfimage.DecodeMaskAt]).
func (r *renderer) maskPicture(name ast.PdfName, ref ast.PdfIndirectRef, stream ast.PdfStream, interpolate bool, cols, rows int) (*imgpaint.Alpha, error) {
	key := pictureKey{ref: r.pictures.repeated(ref)}
	if r.pastPixels(stream.Dict, limits.WithDefaults(r.doc.Limits()).MaxImagePixels) {
		key.cols, key.rows = cols, rows
	}
	if p, ok := r.pictures.Get(key); ok {
		r.work.spent += p.work
		return p.masks.Mask, nil
	}
	before := r.work.spent
	r.countSamples(stream.Dict)
	img, err := pdfimage.DecodeMaskAt(r.ctx, r.doc, name, stream, cols, rows)
	if err != nil {
		return nil, err
	}
	stencil := imgpaint.StencilMask(img, interpolate)
	r.keepPicture(key, &picture{masks: imgpaint.Masks{Mask: stencil}, work: r.work.spent - before})
	return stencil, nil
}

// pictureKey returns the key of the image ref names, of dictionary dict, as s
// paints it under the current graphics state on a grid of cols by rows, and the
// dictionary the key's spaces names.
func (r *renderer) pictureKey(s *scope, ref ast.PdfIndirectRef, dict ast.PdfDict, cols, rows int, maxPixels int64) (pictureKey, ast.PdfDict) {
	key := pictureKey{ref: r.pictures.repeated(ref)}
	if key.ref.ObjectNum == 0 {
		return key, nil
	}
	key.intent, _ = r.imageIntent()
	// Resources that do not read name no default colour space, as the decoder
	// takes them.
	spaces, err := document.ResolveDict(r.ctx, r.doc, s.resources["ColorSpace"])
	if err != nil {
		r.doc.Logger.Debug("render: reading the /ColorSpace resources of an image", slog.Any("err", err))
	}
	key.spaces = identity(spaces)
	if r.pastPixels(dict, maxPixels) || r.masksPastPixels(dict, maxPixels) {
		key.cols, key.rows = cols, rows
	}
	return key, spaces
}

// masksPastPixels reports whether [renderer.pastPixels] holds for a mask of the
// image dictionary dict.
func (r *renderer) masksPastPixels(dict ast.PdfDict, maxPixels int64) bool {
	for _, entry := range []ast.PdfName{"SMask", "Mask"} {
		if _, ok := dict[entry]; !ok {
			continue
		}
		mask, err := document.ResolveStream(r.ctx, r.doc, dict[entry])
		// A colour key is no stream, and has the size of the image.
		if err == nil && mask.Dict != nil && r.pastPixels(mask.Dict, maxPixels) {
			return true
		}
	}
	return false
}

// pastPixels reports whether the image dictionary dict states a size past
// maxPixels, or none that reads.
func (r *renderer) pastPixels(dict ast.PdfDict, maxPixels int64) bool {
	width, widthErr := document.ResolveInt(r.ctx, r.doc, dict["Width"])
	height, heightErr := document.ResolveInt(r.ctx, r.doc, dict["Height"])
	return widthErr != nil || heightErr != nil || width <= 0 || height <= 0 || int64(width) > maxPixels/int64(height)
}
