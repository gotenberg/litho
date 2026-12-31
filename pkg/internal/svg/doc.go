// Package svg draws SVG documents as fragments of the typeset model:
// paths, shadings, images and glyph runs. It reads a standalone document
// ([Parse]) or an svg element of an HTML document ([FromNode]), and draws
// it into any viewport ([Document.Draw]) as a replaced element does (CSS
// Images 3, 4 and 5).
//
// # Coverage
//
// SVG 1.1 second edition, and SVG 2 where the two agree:
//
//   - Structure: svg with width, height, viewBox and every
//     preserveAspectRatio value (7.7, 7.8, 7.9), g, defs, symbol, use with
//     x and y (5.6), switch with requiredExtensions and systemLanguage
//     (5.8), title and desc ignored, unknown elements skipped.
//   - Shapes: rect with rounded corners, circle, ellipse, line, polyline,
//     polygon, and path with the whole path grammar (8.3), arcs converted
//     to Bézier curves (F.6); image with a raster picture, or
//     a drawing in a viewport of its own (5.7).
//   - Painting: fill and stroke with colours, none, currentColor and
//     url() references with a fallback (11.2), their opacities and fill
//     rules, stroke width, caps, joins, miter limit and dashes (11.4), the
//     dashes scaled by pathLength (SVG 2, 9.6.1),
//     the order of fill and stroke paint-order sets (SVG 2, 13.8), a
//     shape's non-scaling stroke drawn in the CSS pixels of the drawing's
//     viewport (SVG 2, 13.6; the other vector effects are invalid, as
//     Chromium has them), shape-rendering read as the hint it is and
//     drawing nothing of its own (SVG 2, 13.10.1),
//     opacity on groups, composited as one group, visibility and display.
//   - Markers: marker-start, marker-mid, marker-end and the marker
//     shorthand on paths, lines, polylines and polygons, at the vertices
//     and in the directions SVG 2, 13.7.4 and 9.5.2 give, with
//     markerUnits, markerWidth, markerHeight, refX and refY with their
//     keywords, viewBox, preserveAspectRatio, orient auto,
//     auto-start-reverse or an angle, and the clip of overflow; the
//     content is styled from the marker's own ancestors and painted
//     where paint-order puts the markers (SVG 2, 13.7 and 13.8).
//   - Gradients: linearGradient and radialGradient with gradientUnits,
//     gradientTransform, fx and fy, the href chain and stops (13.2), on
//     fills and strokes; a gradient stroke fills the stroke's outline.
//   - Patterns: pattern on fills and strokes, as a PDF tiling pattern,
//     with patternUnits, patternContentUnits, patternTransform, x, y,
//     width, height, viewBox, preserveAspectRatio and the href chain of
//     attributes and content (SVG 2, 14.3); a pattern of no tile paints
//     the fallback.
//   - Clipping: clip-path naming a clipPath of shapes and text, with
//     clipPathUnits, clip-rule, the clip-path of each child intersecting
//     it and the clip-path of the clipPath intersecting the union (14.3).
//     Children of mixed clip rules, with clip paths of their own or whose
//     outline turns both ways paint the clipped content once each, so
//     translucent content is painted twice where they overlap.
//     A basic shape, a reference box or both clip too (CSS Masking 1,
//     5.1), measured on the bounding box, the stroke bounding box or the
//     nearest viewport.
//   - Masking and compositing: mask naming a mask element, with
//     maskUnits, maskContentUnits, its region and mask-type, as a soft
//     mask by luminance or alpha (CSS Masking 1, 7.1); mix-blend-mode, as
//     the PDF blend mode of the same name, and isolation (CSS Compositing
//     1, 3.2 and 3.3). plus-lighter is drawn as normal with a warning. A
//     drawing in which something blends is one isolated group.
//   - Filters: filter naming a filter element, with filterUnits,
//     primitiveUnits, its region and each primitive's subregion, the
//     in, in2 and result graph and color-interpolation-filters (Filter
//     Effects 1, 7 to 9 and 17), drawn by package effect as one image of
//     the filtered element: feGaussianBlur, feOffset, feFlood,
//     feColorMatrix, feComponentTransfer, feComposite, feBlend, feMerge,
//     feMorphology, feTile, feDropShadow, feTurbulence, feConvolveMatrix,
//     feDisplacementMap, feDiffuseLighting and feSpecularLighting under one
//     of their three light sources, and feImage, of a picture [Options.Image]
//     loads or an element of the drawing. The source graphic is drawn
//     by litho's PDF renderer at a whole number of pixels a user unit,
//     at the resolution package effect plans for the smallest blur, a
//     user unit taken as a CSS pixel. linearRGB is held in eight bits a
//     channel: a round trip from sRGB moves a colour by up to 6 levels.
//     A filter holding noise, light, a kernel, a displacement or an feImage
//     is drawn at 300 pixels an inch of the page whatever the drawing is
//     scaled by, as Chromium prints it.
//     An element whose filter names no filter element is drawn without it.
//     A list of filter functions and references (Filter Effects 1, 6)
//     draws as package cssfilter does it for a box, its lengths in the
//     user space of the element.
//   - Foreign objects: foreignObject with x, y, width and height, its
//     content laid out by [Options.Foreign] in its box, under its
//     transform, opacity, clip, mask and filter, clipped to the box
//     unless its overflow is visible (SVG 2, 5.9).
//   - Links: an a element, its href or xlink:href resolved by
//     [Options.Link], covers the bounding box of what it draws, a stroke
//     grown by half its width, text by its faces' extent, through the
//     transforms to the root; the links of a foreign object's content
//     follow its box, cut by its clip ([Document.Links], SVG 2, 5.4). An
//     a element inside a text element links its own characters; those of
//     markers, patterns and masks link nothing. A link under a clip path
//     or a mask keeps its whole box.
//   - Transforms: the transform attribute grammar (7.6), and the
//     transform, translate, rotate, scale, transform-origin and
//     transform-box properties (CSS Transforms 1 and 2) on every element
//     drawn, clip paths, gradients and patterns included. A 3D transform is
//     projected; a plane it tilts under a perspective is drawn by the closest
//     2D transform, with a warning.
//   - Text: text and tspan with x, y, dx, dy lists, text-anchor and the
//     font properties, shaped with the text package (10); a stroke unlike
//     the fill strokes the glyphs' outlines, over an invisible run where
//     the text has no fill, so that its words are found. dominant-baseline,
//     alignment-baseline and baseline-shift (SVG 2, 11.10) move each
//     element inside a text by the metrics of its font, rounded as Chromium
//     rounds them. letter-spacing and word-spacing (CSS Text 3, 8) add to
//     the advances. direction (CSS Writing Modes 4, 2.1) orders the
//     characters of a text and swaps the ends text-anchor names. The lines
//     of text-decoration, their style and their thickness (CSS Text
//     Decoration 3, 2) run under, over and through the text of the element
//     and of those inside it, filled and stroked as the element is.
//     textLength fits the text of an element to a length, by the room
//     between its characters or, as lengthAdjust says, by scaling them
//     along the line, and rotate turns each character about its origin (SVG
//     2, 11.4 and 11.5). textPath sets its glyphs along a path element, its
//     transform applied, from startOffset, scaled by pathLength, anchored
//     by text-anchor, each glyph's middle on the path and turned with it,
//     those past its end left out (SVG 2, 11.8); a textPath naming anything
//     else draws nothing. writing-mode, with the names of SVG 1.1, and
//     text-orientation (CSS Writing Modes 4, 3.1 and 5.1) set a text down or
//     up the drawing, its letters turned or upright, all the properties above
//     along its line.
//   - Styling: presentation attributes (SVG 2, 6.6), the style attribute and
//     style elements, through the cascade of package css, that of HTML
//     elements ([css.SVGStyles]): its selectors, @media, @supports, @layer,
//     nesting, custom properties with var(), CSS-wide keywords and
//     inheritance, its lengths and math functions. An inline drawing
//     ([Options.Page]) takes the style sheets of its document, and inherits
//     from the elements around it; a standalone one takes its own style
//     elements alone, on a screen of its natural size, or of the size it is
//     drawn at ([Options.ViewportAsDrawn]). The geometry
//     properties cx, cy, r, rx, ry, x, y, width, height and d apply over the
//     attributes of the same name (SVG 2, 6.7).
//   - Animation: animate, set, animateTransform and animateMotion with mpath
//     (SVG Animations 2), and the animations of the style sheets (CSS
//     Animations 1), draw at one moment, time zero or their end
//     ([Options.Animation], [Animate]).
//   - References: an inline drawing reaches the elements of the other
//     drawings of its document. What a use element draws matches the rules
//     as a tree of its own, without what is around it in the document, and
//     inherits from the use element (SVG 2, 5.6); the element may be one of
//     another SVG file ([Options.Use], [ParseUsed]). A gradient, a pattern, a
//     clip path, a mask and a marker of a drawing that display: none hides
//     give nothing, as in Chromium.
//
// # Not supported
//
// A pattern text fill is drawn in the fallback colour, with a warning. A
// filter past the pixels a page may take is not drawn, with a warning: the
// content is drawn unfiltered. Of the background of the root of a standalone
// document the color alone is drawn, an image with a warning; its borders,
// padding and shadows are not. BackgroundImage, BackgroundAlpha, FillPaint and
// StrokePaint read as transparent black. A mask that names no mask element is not applied. A gradient spreadMethod
// of reflect or repeat is drawn as pad, and a gradient text fill in the
// gradient's middle colour, each with a warning. The method, spacing, side
// and path of textPath, scripting and external style sheets are
// not supported, nor is a writing-mode on part of a text, with a warning. An
// animation spaces the values of calcMode paced evenly, and leaves out min, the
// events, repeat() among them, and the custom properties of a drawing's elements,
// and an mpath reads the d attribute of its path, not that of a style sheet. The media queries of
// the content of a foreignObject do not see the size a standalone drawing
// is drawn at. Neither is foreignObject supported when the caller gives no
// [Options.Foreign]. Elements written with a namespace prefix are SVG
// elements only when the prefix is bound to the SVG namespace. Of a
// standalone document's DTD, only the entities of its internal subset are
// read ([Parse]): external entities are never fetched, and the default
// attribute values of ATTLIST declarations are not applied.
//
// # Limits
//
// The source, the entities it declares and their expansion, the
// elements, their nesting, use instantiations, path segments, gradient
// stops, text characters and the fragments of one rendering are capped.
// Past the caps of the source and its entities the drawing is refused;
// past the others the rest is left out with a warning. No input makes
// the package panic.
package svg
