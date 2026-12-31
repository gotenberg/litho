package pptx

import (
	"context"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// asPicture returns a p:pic (or a diagram drawing's) as the DrawingML
// picture element it mirrors (ECMA-376 Part 1, 19.3.1.37 pic, whose
// blipFill and spPr are 20.2.2.5 pic:pic's), so ooxml.ParsePicture finds
// its parts.
func asPicture(el *ooxml.Element) *ooxml.Element {
	out := &ooxml.Element{Space: ooxml.NSPic, Local: "pic"}
	for _, c := range el.Kids() {
		if c.Space == el.Space {
			alias := *c
			alias.Space = ooxml.NSPic
			if alias.Local == "nvPicPr" {
				alias.Children = nil
				for _, n := range c.Kids() {
					if n.Space == el.Space {
						a := *n
						a.Space = ooxml.NSPic
						n = &a
					}
					alias.Children = append(alias.Children, n)
				}
			}
			c = &alias
		}
		out.Children = append(out.Children, c)
	}
	return out
}

// picture reads a p:pic (19.3.1.37): the picture of its blip, its SVG
// rendition first, cropped by its srcRect, placed by its own or its
// placeholder's transform. A tiled blip fill (20.1.8.58 tile) repeats the
// picture over the box as a shape's tiled fill does; a stretched one
// draws it into its fill rectangle (20.1.8.30 fillRect). A picture with a geometry other than a
// rectangle, or with an outline, is a geometry filled with the picture;
// tiled or filled, it stays a picture, a Figure carrying its description
// ([slides.Shape.Figure]). The poster frame of a video or a sound prints as any picture,
// stretched over its box. A picture that does not load, a linked one,
// prints the shape without it: its fill, its style's fill reference
// included, its line and its effects, as PowerPoint prints it.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/linkedpicture.pptx's
//     picture linked to a web address, of style fillRef 1 in accent1 and
//     lnRef 3 in lt1, prints an accent1 box edged with a 3-point line
//     over a soft shadow.
//   - libreoffice/pptx: sd/narration-non-media-shape's 480 by 360 point
//     video of a square poster prints the poster stretched over the
//     whole box, its transparent part showing the slide.
//   - litho/pptx: picture-crop-fill's picture tiled at 100% from the top
//     left prints the 64-pixel texture repeated across its box, the one
//     tiled at 50% from the centre at half that size; its picture of
//     fillRect l, r 10% and t, b 20% prints inset by those shares of the
//     box, the rest of the box empty.
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/audioCdModifiedAndReSaved's
//     sound icon prints its transparent part white, the slide's colour.
func (r *reader) picture(c *shapeCtx, el *ooxml.Element) *slides.Shape {
	chain := inherited(c.layer, el)
	nv := nvProps(el)
	s := &slides.Shape{Kind: slides.KindPicture, Name: attr(nv, "name"), Href: r.href(c.part, nv.Child(ooxml.NSA, "hlinkClick")), Jump: r.jump(c.part, nv.Child(ooxml.NSA, "hlinkClick"))}
	s.Alt, s.Decorative = ooxml.Describe(nv)
	if !r.place(s, el, chain) {
		return nil
	}
	media := mediaOf(el)
	if media != "" {
		r.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("%s does not play in a printout: its poster frame stands in", media))
	}
	ref := ooxml.ParsePicture(asPicture(el))
	fc := &fillCtx{sc: c.sc, part: c.part, group: c.group}
	blip := kid(el, "blipFill").Child(ooxml.NSA, "blip")
	pic := r.blipPicture(fc, ref, blip)
	style := styleRefs(chain)
	s.Line = r.shapeLine(fc, chain, style)
	s.Geometry = r.geometryOf(chain)
	r.effects(fc, chain, style, s)
	r.effectList(chain, style, fc, s)
	if pic == nil {
		// A picture that does not load leaves the shape: its fill, its
		// style's included, its line and its effects print.
		s.Kind = slides.KindGeometry
		s.Fill = r.shapeFill(fc, chain, style)
		if s.Fill.Kind == slides.FillNone && s.Line.Width == 0 {
			return nil
		}
		return s
	}
	pic = ooxml.Cropped(pic, ref.Crop)
	if t := kid(el, "blipFill").Child(ooxml.NSA, "tile"); t != nil {
		s.Kind, s.Figure = slides.KindGeometry, true
		s.Fill = slides.Fill{Kind: slides.FillPicture, Picture: pic, Tile: true, TileRule: tileRule(t)}
		return s
	}
	pic = ooxml.Cropped(pic, fillRectCrop(kid(el, "blipFill").Child(ooxml.NSA, "stretch").Child(ooxml.NSA, "fillRect")))
	if s.Geometry != nil || s.Line.Width > 0 {
		s.Kind, s.Figure = slides.KindGeometry, true
		s.Fill = slides.Fill{Kind: slides.FillPicture, Picture: pic}
		return s
	}
	// The picture's own fill paints under it (20.1.2.2.35 spPr): the
	// builder draws it beneath the picture and the line above.
	s.Fill = r.shapeFill(fc, chain, nil)
	s.Picture = pic
	return s
}

// mediaOf names the media a picture stands in for (19.3.1.x the nvPr's
// a:videoFile, a:audioFile, a:quickTimeFile, a:wavAudioFile, a:audioCd),
// "" for none.
func mediaOf(el *ooxml.Element) string {
	for _, nv := range el.Kids() {
		pr := kid(nv, "nvPr")
		if pr == nil {
			continue
		}
		for _, k := range pr.Kids() {
			switch k.Local {
			case "videoFile", "quickTimeFile":
				return "a video"
			case "audioFile", "wavAudioFile", "audioCd":
				return "a sound"
			}
		}
	}
	return ""
}

// pictureOf returns the picture a picture reference names: its SVG
// rendition when it has one and it decodes, else its raster or vector
// blip; nil with a warning for a linked or undecodable one.
func (r *reader) pictureOf(part string, ref ooxml.PictureRef) *layout.Picture {
	var pic *layout.Picture
	if ref.SVG != "" {
		pic = stretched(r.loadPicture(part, ref.SVG))
	}
	if pic == nil && ref.Embed != "" {
		pic = r.loadPicture(part, ref.Embed)
	}
	if pic == nil && ref.Link != "" && ref.Embed == "" {
		r.warn(warn.PictureMissing, warn.Omitted, "a linked picture is left out: linked files are not read")
	}
	return pic
}

// stretched returns the vector picture pic drawn stretched over the box it
// is given, its own aspect ratio ignored, as PowerPoint prints an
// asvg:svgBlip (MS-ODRAWXML, 2.3.7.1) scaled to its frame; pic as it is
// when it is no vector picture.
//
// # Corpus evidence
//
//   - litho/pptx: picture-svg's circle drawn in a frame twice as tall as
//     wide prints as an ellipse filling the frame in PowerPoint's
//     reference, and its frame scaled wide as a wide ellipse.
func stretched(pic *layout.Picture) *layout.Picture {
	if pic == nil || pic.Vector == nil || !numeric.Positive(pic.Width) || !numeric.Positive(pic.Height) {
		return pic
	}
	inner := *pic
	out := *pic
	out.Vector = func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
		if !numeric.Positive(box.Width) || !numeric.Positive(box.Height) {
			return nil
		}
		content := inner.Vector(ctx, typeset.Rect{Width: inner.Width, Height: inner.Height})
		if len(content) == 0 {
			return nil
		}
		m := typeset.Matrix{A: box.Width / inner.Width, D: box.Height / inner.Height, E: box.X, F: box.Y}
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: content}}
	}
	return &out
}

// loadPicture decodes the picture the relationship id of part names, once
// per target, nil with a warning when it cannot be drawn.
func (r *reader) loadPicture(part, id string) *layout.Picture {
	return r.pkg.Picture(r.ctx, r.pictures, r.fonts, part, id)
}

// graphicFrame reads a p:graphicFrame (19.3.1.21): a table, a chart, a
// SmartArt diagram drawn from its drawing part, or an OLE object drawn
// from its fallback picture ([reader.object]).
func (r *reader) graphicFrame(c *shapeCtx, el *ooxml.Element) (*slides.Shape, error) {
	chain := inherited(c.layer, el)
	nv := nvProps(el)
	s := &slides.Shape{Name: attr(nv, "name"), Href: r.href(c.part, nv.Child(ooxml.NSA, "hlinkClick")), Jump: r.jump(c.part, nv.Child(ooxml.NSA, "hlinkClick"))}
	s.Alt, s.Decorative = ooxml.Describe(nv)
	if !r.place(s, el, chain) {
		return nil, nil
	}
	data := el.Child(ooxml.NSA, "graphic").Child(ooxml.NSA, "graphicData")
	switch ooxml.GraphicURI(data) {
	case uriTable:
		t, err := r.table(c, data.Child(ooxml.NSA, "tbl"))
		if t == nil || err != nil {
			return nil, err
		}
		s.Kind, s.Table = slides.KindTable, t
		r.effectList([]*ooxml.Element{data.Child(ooxml.NSA, "tbl").Child(ooxml.NSA, "tblPr")}, nil, &fillCtx{sc: c.sc, part: c.part, group: c.group}, s)
	case uriChart:
		id, _ := data.Child(ooxml.NSChart, "chart").AttrNS(ooxml.NSR, "id")
		rel, ok := r.pkg.RelationshipByID(r.ctx, c.part, id)
		if !ok || rel.External || !r.pkg.Has(rel.Target) {
			r.warn(warn.PartMalformed, warn.Omitted, "a chart whose part is missing is left out")
			return nil, nil
		}
		ch, shapes, err := ooxml.ParseChartShapes(r.ctx, r.pkg, rel.Target, c.sc.theme.Mapped(c.sc.cmap), r.loadPicture)
		if err != nil {
			if limits.Stops(err) {
				return nil, err
			}
			r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("chart %s does not parse and is left out: %v", warn.Shown(rel.Target), err))
			return nil, nil
		}
		for _, w := range ch.Warnings {
			r.warn(w.Code, w.Effect, w.Message)
		}
		s.Kind, s.Chart = slides.KindChart, ch
		if shapes != "" {
			return r.chartShapes(c, s, shapes)
		}
	case uriDiagram:
		return r.diagram(c, data, s)
	case uriChartEx:
		ch := r.chartExOf(c, data)
		if ch == nil {
			return nil, nil
		}
		s.Kind, s.Chart = slides.KindChart, ch
	case uriOLE:
		return r.object(c, data.Child(nsP, "oleObj"), s), nil
	default:
		r.warn(warn.ContentUnsupported, warn.Omitted, "a graphic frame of an unknown kind is left out")
		return nil, nil
	}
	return s, nil
}

// object reads into s the OLE object ole (19.3.2.4 oleObj) as the picture
// the application that made it left: its p:pic, over the picture's own
// fill and under its line, else the v:imagedata of the shape its spid
// names in the slide's legacy VML drawing (Part 4, 14.1.2.11), over that
// shape's. nil, with a warning, for an object without a picture. The
// object itself is never opened.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf169088.pptx: PowerPoint prints the object on
//     the yellow of its picture's solidFill in the red 1.25-point frame of
//     its ln.
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/HasLinkedPresentation's
//     linked presentation has its picture in the VML drawing alone, and
//     prints it.
func (r *reader) object(c *shapeCtx, ole *ooxml.Element, s *slides.Shape) *slides.Shape {
	var pic *layout.Picture
	if el := ole.Child(nsP, "pic"); el != nil {
		ref := ooxml.ParsePicture(asPicture(el))
		if ref.SVG == "" && ref.Embed == "" && ref.Link == "" {
			r.warn(warn.ContentUnsupported, warn.Omitted, objectWithoutPicture)
			return nil
		}
		pic = ooxml.Cropped(r.pictureOf(c.part, ref), ref.Crop)
		fc, chain := &fillCtx{sc: c.sc, part: c.part, group: c.group}, []*ooxml.Element{el}
		s.Fill, s.Line = r.shapeFill(fc, chain, nil), r.shapeLine(fc, chain, nil)
	} else {
		part := r.related(c.part, relVMLDrawing)
		sp, typ := r.vmlShape(part, attr(ole, "spid"))
		ref := ooxml.VMLPicture(sp.Child(ooxml.NSV, "imagedata"))
		if ref.Embed == "" {
			r.warn(warn.ContentUnsupported, warn.Omitted, objectWithoutPicture)
			return nil
		}
		pic = ooxml.VMLRecolored(r.ctx, &r.recolored, r.pictureOf(part, ref), sp.Child(ooxml.NSPV, "recolorinfo"), c.sc.resolver(nil))
		ss := ooxml.VMLShapeStyle(r.dashes, sp, typ)
		if ss.SampledStops() {
			r.warn(warn.LimitReached, warn.Approximated, typeset.SampledStops)
		}
		pic = ooxml.Framed(ooxml.Cropped(pic, ref.Crop), nil, ss, 0)
		if s.Alt == "" {
			s.Alt = ooxml.VMLAlt(sp)
		}
	}
	if pic == nil {
		return nil
	}
	s.Kind, s.Picture = slides.KindPicture, pic
	return s
}

// objectWithoutPicture warns of an embedded object that no picture shows.
const objectWithoutPicture = "an embedded object without a picture of it is left out"

// vmlShape returns the shape of the VML drawing part whose shape ID is id
// and the shape type it names, nil for none. The ID is the o:spid of a
// shape whose id holds a name (ECMA-376 Part 4, 14.1.2.19 shape), its id
// otherwise.
//
// # Corpus evidence
//
//   - govdocs/pptx: 274/274496.pptx names the equations of its slides
//     "Object_x0020_6" and gives their number in o:spid; PowerPoint prints
//     them.
func (r *reader) vmlShape(part, id string) (sp, typ *ooxml.Element) {
	if id == "" || r.vmlDrawing(part) == nil {
		return nil, nil
	}
	if r.vmlShapes == nil {
		r.vmlShapes, r.vmlTypes = map[string]*ooxml.Element{}, map[string]*ooxml.Element{}
		for _, k := range r.vmlRoot.Kids() {
			byID := r.vmlShapes
			if k.Is(ooxml.NSV, "shapetype") {
				byID = r.vmlTypes
			} else if !k.Is(ooxml.NSV, "shape") {
				continue
			}
			id, named := k.AttrNS(ooxml.NSO, "spid")
			if !named {
				id = attr(k, "id")
			}
			if byID[id] == nil {
				byID[id] = k
			}
		}
	}
	sp = r.vmlShapes[id]
	if want := strings.TrimPrefix(attr(sp, "type"), "#"); want != "" {
		typ = r.vmlTypes[want]
	}
	return sp, typ
}

// vmlDrawing parses the VML drawing part, once while a slide is read: its
// objects and its ink ask for the same one. nil, with a warning, for a
// part that does not parse.
func (r *reader) vmlDrawing(part string) *ooxml.Element {
	if part == "" {
		return nil
	}
	if r.vmlPart == part {
		return r.vmlRoot
	}
	root, err := r.pkg.ParseXML(r.ctx, part, nil)
	if err != nil {
		if r.stop(err) {
			return nil
		}
		// PowerPoint writes the legacy drawing of an OLE object or a
		// control in HTML-like VML that may not parse as XML.
		r.warn(warn.ContentUnsupported, warn.Omitted, "a slide's legacy VML drawing does not parse: the ink and the pictures of embedded objects it holds do not print")
		root = nil
	}
	r.vmlPart, r.vmlRoot, r.vmlShapes, r.vmlTypes = part, root, nil, nil
	return root
}
