package ooxml

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/metafile"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// minPictureSide is the smallest side a picture takes, in points: the
// layout refuses a picture without a positive size.
const minPictureSide = 1e-3

// PictureFormat names the format of picture data from its signature, as
// [imagefile.Sniff] and [metafile.Format] tell it: "png", "jpeg", "gif",
// "webp", "bmp", "tiff", "ico", "jpeg 2000", "svg", "emf", "wmf", or "" for any
// other.
func PictureFormat(data []byte) string {
	switch imagefile.Sniff(data) {
	case imagefile.PNG:
		return "png"
	case imagefile.JPEG:
		return "jpeg"
	case imagefile.GIF:
		return "gif"
	case imagefile.WebP:
		return "webp"
	case imagefile.BMP:
		return "bmp"
	case imagefile.TIFF:
		return "tiff"
	case imagefile.ICO:
		return "ico"
	case imagefile.JPEG2000:
		return "jpeg 2000"
	case imagefile.SVG:
		return "svg"
	case imagefile.Unknown:
	}
	return strings.ToLower(metafile.Format(data))
}

// PictureFault returns the code of the warning for a picture that err,
// [DecodePicture]'s, leaves out, and what became of the picture.
func PictureFault(err error) (warn.Code, string) {
	if errors.Is(err, ErrUnsupportedPicture) {
		return warn.PictureFormatUnsupported, "is left out"
	}
	return warn.PictureUnreadable, "does not decode"
}

// Picture decodes the picture the relationship id of part names, once per
// target: seen holds those decoded. It returns nil for one that cannot be
// drawn, whose relationship or part is missing or whose file does not decode,
// and for a linked one, which is not read; each is reported
// ([Package.ReportTo]), one that does not decode the first time.
func (p *Package) Picture(ctx context.Context, seen map[string]*layout.Picture, fonts *text.Fonts, part, id string) *layout.Picture {
	rel, ok := p.RelationshipByID(ctx, part, id)
	if !ok {
		p.warn(warn.PictureMissing, warn.Omitted, "a picture whose part is missing is left out")
		return nil
	}
	if rel.External {
		p.warn(warn.PictureMissing, warn.Omitted, "a linked picture is left out: linked files are not read")
		return nil
	}
	if pic, ok := seen[rel.Target]; ok {
		return pic
	}
	seen[rel.Target] = nil
	data, err := p.Read(ctx, rel.Target)
	if err != nil {
		p.fail(err, warn.PictureMissing, fmt.Sprintf("picture %s cannot be read: %v", warn.Shown(rel.Target), err))
		return nil
	}
	pic, note, err := DecodePicture(imagefile.Labelled(ctx, "picture "+warn.Shown(rel.Target)), data, fonts, rel.Target)
	if err != nil {
		code, fate := PictureFault(err)
		p.fail(err, code, fmt.Sprintf("picture %s %s: %v", warn.Shown(rel.Target), fate, err))
		return nil
	}
	if note != "" {
		p.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("picture %s is drawn reduced: %s", warn.Shown(rel.Target), note))
	}
	seen[rel.Target] = pic
	return pic
}

// DecodePicture decodes picture data into a layout picture at its natural
// size (96 pixels an inch for a raster picture, as Word and LibreOffice
// size one without a resolution). Grey, YCbCr and CMYK JPEG pictures keep
// their bytes, a PNG picture its compressed scanlines where
// [typeset.PNGImage] writes them as they are, other raster pictures are
// encoded as they decode and keep no decoded pixels, an ICO file draws its
// largest image (see [iconPicture]), SVG, EMF and WMF draw as vectors with
// fonts, their drawing added to the conversion's collector of picture
// warnings (see svg.Collect) under the part name name. Any other format fails with [ErrUnsupportedPicture].
// The decoded pixels are charged to the conversion's memory budget before
// they are decoded, and a refused charge fails with the budget's error.
//
// A PNG or JPEG picture past the conversion's Limits.MaxImagePixels, or one
// to be decoded whose pixels would not fit Limits.MaxConvertMemoryBytes by
// themselves, is read reduced ([imagefile.ReducedPicture]) at its natural
// size, and note says so for the caller's warning; note is "" otherwise.
// A picture past the pixel cap that cannot be read reduced fails with
// limits.ErrPictureLimit, which stops the conversion. Under strict limits
// ([limits.Budget.SetStrict]) a picture past the pixel cap fails with
// the budget's error, which stops the conversion, and one the budget
// cannot hold is decoded whole, so the budget refuses it.
func DecodePicture(ctx context.Context, data []byte, fonts *text.Fonts, name string) (pic *layout.Picture, note string, err error) {
	switch f := PictureFormat(data); f {
	case "svg":
		doc, err := svg.Parse(ctx, data, svg.Options{Fonts: fonts, Animation: css.AnimationsOff})
		if err != nil {
			return nil, "", err
		}
		svg.Collect(ctx, doc, svg.PictureLabel(name))
		return vectorPicture(doc), "", nil
	case "emf", "wmf":
		mf, err := metafile.Parse(ctx, data, metafile.Options{Fonts: fonts})
		if err != nil {
			return nil, "", fmt.Errorf("drawing the %s picture: %w", metafile.Format(data), err)
		}
		svg.Collect(ctx, mf, metafile.Label(data, name))
		return &layout.Picture{Width: max(mf.Width, minPictureSide), Height: max(mf.Height, minPictureSide), Vector: mf.Draw, Held: &mf.Held}, "", nil
	case "ico":
		pic, note, err := iconPicture(ctx, data)
		if limits.Stops(err) {
			return nil, "", fmt.Errorf("%s: %w", name, err)
		}
		if errors.Is(err, imagefile.ErrUnsupported) {
			return nil, "", fmt.Errorf("%w: %w", ErrUnsupportedPicture, err)
		}
		return pic, note, err
	case "jpeg 2000":
		// LibreOffice and Chromium draw none.
		return nil, "", fmt.Errorf("%w: JPEG 2000", ErrUnsupportedPicture)
	case "":
		return nil, "", fmt.Errorf("%w: unknown", ErrUnsupportedPicture)
	}
	cfg, format, err := imagefile.DecodeConfig(data)
	if err != nil {
		return nil, "", fmt.Errorf("decoding the picture header: %w", err)
	}
	mem := limits.BudgetFrom(ctx)
	pic = &layout.Picture{Width: float64(cfg.Width) * css.Pt, Height: float64(cfg.Height) * css.Pt}
	err = mem.CheckPicture(cfg.Width, cfg.Height)
	switch {
	case limits.Stops(err):
		// Strict limits: the picture is not read reduced.
		return nil, "", fmt.Errorf("%s: %w", name, err)
	case errors.Is(err, limits.ErrPictureTooLarge):
		src, note, rerr := imagefile.ReducedPicture(ctx, data, true)
		switch {
		case limits.Stops(rerr):
			return nil, "", rerr
		case rerr != nil:
			return nil, "", fmt.Errorf("%w: %w", err, rerr)
		}
		pic.Source = src
		return pic, note, nil
	case err != nil:
		return nil, "", err
	}
	if format == "jpeg" && typeset.KeepsJPEG(cfg.ColorModel) {
		src, err := imagefile.JPEGImage(ctx, data)
		if err != nil {
			return nil, "", err
		}
		pic.Source = src
		return pic, "", nil
	}
	if format == "png" {
		src, ok, err := typeset.PNGImage(ctx, data, nil)
		if err != nil {
			return nil, "", err
		}
		if ok {
			pic.Source = src
			return pic, "", nil
		}
	}
	if !imagefile.DecodeFits(ctx, data, cfg) {
		// A picture the budget cannot hold decoded is read reduced; one
		// that cannot be is decoded whole, and the budget refuses it.
		src, note, rerr := imagefile.ReducedPicture(ctx, data, false)
		if !errors.Is(rerr, imagefile.ErrUnreducible) {
			if rerr != nil {
				return nil, "", fmt.Errorf("reading the picture reduced: %w", rerr)
			}
			pic.Source = src
			return pic, note, nil
		}
	}
	img, err := imagefile.Decode(ctx, data)
	if err != nil {
		if limits.Stops(err) {
			return nil, "", err
		}
		return nil, "", fmt.Errorf("decoding the picture: %w", err)
	}
	src, err := imagefile.EncodeDecoded(ctx, img)
	if err != nil {
		return nil, "", fmt.Errorf("encoding the %s picture: %w", format, err)
	}
	pic.Source = src
	return pic, "", nil
}

// iconPicture returns the picture an ICO file draws: the largest image of
// its directory, as Chromium draws an icon, at 96 pixels an inch, since an
// icon states no resolution. The image is read by imagefile.Read, checked
// against the pixel cap of ctx's memory budget before it is decoded and
// charged to that budget while it decodes. Its samples are written as for
// PDF 1.4, which every output version reads: 8 bits a sample, a colour
// profile of a major version past 2 left out. note says that the image is
// read reduced, "" otherwise. It fails with Read's errors.
func iconPicture(ctx context.Context, data []byte) (pic *layout.Picture, note string, err error) {
	_, err = imagefile.Read(ctx, data, imagefile.ICO, imagefile.Options{PDF14: true}, func(p *imagefile.Picture) error {
		pic = &layout.Picture{Width: float64(p.Width) * css.Pt, Height: float64(p.Height) * css.Pt, Source: p.Source}
		note = p.ReductionNote
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return pic, note, nil
}

// vectorPicture returns the layout picture of an SVG drawing at its
// natural size, 300 by 150 pixels when it has none (CSS Images 3, 4.3).
func vectorPicture(doc *svg.Document) *layout.Picture {
	s := doc.Size()
	w, h := 300*css.Pt, 150*css.Pt
	switch {
	case s.HasWidth && s.HasHeight:
		w, h = s.Width, s.Height
	case s.HasWidth && s.Ratio > 0:
		w = s.Width
		h = w / s.Ratio
	case s.HasHeight && s.Ratio > 0:
		h = s.Height
		w = h * s.Ratio
	case s.Ratio > 0:
		h = w / s.Ratio
	}
	return &layout.Picture{Width: max(w, minPictureSide), Height: max(h, minPictureSide), Vector: doc.Draw}
}

// Framed returns pic, drawn in the geometry g and clipped to it, over the
// fill and under the outline of ss: what the shape properties of a
// picture (ECMA-376 Part 1, 20.1.2.2.35 spPr) or the attributes of its VML
// shape (Part 4, 14.1.2.19) paint around it. A nil g is the picture's
// rectangle. The line follows the geometry of a box outset points larger on
// every side. pic is returned as it is when they add nothing.
func Framed(pic *layout.Picture, g *shape.Geometry, ss ShapeStyle, outset float64) *layout.Picture {
	plain := g == nil || g.Custom == nil && (g.Preset == "" || g.Preset == "rect")
	if pic == nil || plain && ss.Fill == nil && ss.Gradient == nil && ss.Line == nil {
		return pic
	}
	under, over := ss, ss
	under.Line, under.LineGradient, under.Blip = nil, nil, nil
	over.Fill, over.Gradient, over.Blip = nil, nil, nil
	inner := *pic
	return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: pic.NoRatio, Vector: func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		out := under.Paint(limits.BudgetFrom(ctx), g, r)
		content := inner.Paint(ctx, r)
		switch {
		case len(content) == 0:
		case plain:
			out = append(out, content...)
		default:
			var ops []typeset.PathOp
			for _, p := range shape.Paths(g, r) {
				if p.Fill {
					ops = append(ops, p.Ops...)
				}
			}
			if len(ops) > 0 {
				out = append(out, &typeset.Group{Clip: &typeset.Path{Ops: ops}, Content: content})
			}
		}
		return append(out, over.Paint(limits.BudgetFrom(ctx), g, r.Grow(outset))...)
	}}
}

// Cropped returns pic with the fractions crop (indexed by css.Side) cut off
// its sides, as a vector picture that draws the whole picture scaled past
// its box through a clip (ECMA-376 Part 1, 20.1.8.55). pic is returned
// as it is when crop cuts nothing or leaves nothing.
func Cropped(pic *layout.Picture, crop [4]float64) *layout.Picture {
	if crop == [4]float64{} || pic == nil {
		return pic
	}
	fw := 1 - crop[css.Left] - crop[css.Right]
	fh := 1 - crop[css.Top] - crop[css.Bottom]
	if fw <= 0.001 || fh <= 0.001 {
		return pic
	}
	inner := *pic
	out := &layout.Picture{Width: max(pic.Width*fw, minPictureSide), Height: max(pic.Height*fh, minPictureSide)}
	out.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		full := typeset.Rect{
			X: r.X - crop[css.Left]*r.Width/fw, Y: r.Y - crop[css.Top]*r.Height/fh,
			Width: r.Width / fw, Height: r.Height / fh,
		}
		content := inner.Paint(ctx, full)
		return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: typeset.RectOps(r)}, Content: content}}
	}
	return out
}
