package svg

import (
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// paintKind says what a fill or stroke paints with (SVG 1.1, 11.2).
type paintKind uint8

const (
	paintNone paintKind = iota
	paintColor
	paintCurrent
	paintURL
)

// paint is a computed fill or stroke.
type paint struct {
	kind  paintKind
	color typeset.Color
	// url is the fragment a paint server reference names, without "#", and
	// doc the document it names it in, nil for that of the element.
	url string
	doc *Document
	// fallback is what a url paint falls back to when the reference does
	// not resolve: none, a colour or currentColor (SVG 1.1, 11.2). Its
	// kind is paintNone when none is given, which then paints nothing.
	fallback *paint
}

// anchor is the text-anchor property (SVG 1.1, 10.9.1).
type anchor uint8

const (
	anchorStart anchor = iota
	anchorMiddle
	anchorEnd
)

// style is the computed style of an element.
type style struct {
	// values are immutable once the style is computed: elements share them
	// ([Page.shared]).
	*values
	// transforms are the transform properties, nil for none, not
	// inherited.
	transforms *transforms
	// node is the element styled, geometry its declarations where they and
	// not its attributes give its geometry properties, and vars its custom
	// properties where they are not those it takes in the document: under a
	// use element. top is the element that use element draws, node or above
	// it, nil for none.
	node, top *html.Node
	geometry  []css.SVGDeclaration
	vars      *css.SVGVars
	// given are the values the animation elements of node give its
	// properties, each the declaration a copy a use element draws takes.
	given []css.SVGDeclaration
}

// values are the computed values of an element: the properties of SVG 1.1,
// Appendix N the renderer draws with, but for those few elements have in
// common, their transforms and their geometry.
type values struct {
	fill          paint
	fillOpacity   float64
	fillRule      typeset.FillRule
	stroke        paint
	strokeWidth   length
	strokeOpacity float64
	lineCap       typeset.LineCap
	lineJoin      typeset.LineJoin
	miterLimit    float64
	dashArray     []length
	dashOffset    length

	opacity   float64
	visible   bool
	displayed bool
	color     typeset.Color
	// clipPath is the id of the clipPath element the element is clipped to,
	// "" for none, and clipShape a basic shape or a reference box, nil for
	// none. clipBad reports a clip-path that names another document, as
	// markerBad does of marker-start, marker-mid and marker-end.
	clipPath   string
	clipShape  *css.ClipShape
	clipBad    bool
	clipRule   typeset.FillRule
	stopColor  paint
	stopAlpha  float64
	overflowOK bool

	families []string
	fontSize float64
	// fontSizing is what fontSize was derived from, and sizedFor the
	// families it was derived for, inherited with it.
	fontSizing css.FontSizing
	sizedFor   []string
	weight     int
	italic     bool
	anchor     anchor
	lang       string
	// rtl is a direction of rtl, inherited (CSS Writing Modes 4, 2.1).
	rtl bool
	// writing and stands are the writing-mode and the text-orientation,
	// inherited (CSS Writing Modes 4, 3.1 and 5.1).
	writing css.WritingMode
	stands  css.TextOrientation
	// dominant is the dominant-baseline, inherited; alignment and shift,
	// the alignment-baseline and the baseline-shift, are not.
	dominant, alignment baseline
	shift               baselineShift
	// letterSpacing and wordSpacing are added to the advances of the
	// text, inherited; a percentage is of the font size of the element
	// that takes it (CSS Text 4, 8).
	letterSpacing, wordSpacing length
	// decoration is what the text-decoration of the element adds to its
	// text, not inherited, and decorations what that text shows, its
	// ancestors' too, nil for none.
	decoration  decoration
	decorations *decorations

	// background is the CSS background-color of the root element, which
	// paints its viewport (CSS Backgrounds 3, 3.2); it is not inherited.
	//
	// # Corpus evidence
	//
	//   - probe, html: Chromium 156 paints the whole viewport of an SVG image
	//     in the color of the background shorthand of its root, behind its
	//     opacity, its transform and its visibility: hidden, and none for a
	//     background: none after a background-color. A nested svg and a g
	//     paint none.
	//
	// backgroundImage reports a background-image, which is not drawn.
	background      typeset.Color
	backgroundImage bool

	// mask is the id of the mask element the element is masked by, ""
	// for none; maskBad reports a mask the renderer does not draw, a
	// reference into another document. maskAlpha is the mask-type alpha
	// of a mask element (CSS Masking 1, 7.1). None is inherited.
	mask      string
	maskBad   bool
	maskAlpha bool
	// blend is the mix-blend-mode, plusLighter its plus-lighter value,
	// which no PDF blend mode is, and isolate an isolation of isolate
	// (CSS Compositing 1, 3.2 and 3.3). None is inherited.
	blend       typeset.BlendMode
	plusLighter bool
	isolate     bool

	// filter is the id of the filter element the element is drawn
	// through, "" for none, and filters a list of filter functions, nil
	// for none; filterBad records one that names another document, for a
	// warning (Filter Effects 1, 6).
	filter    string
	filters   *css.Filters
	filterBad bool
	// floodColor and floodAlpha are the flood-color and flood-opacity of
	// a feFlood or feDropShadow, not inherited; sRGBFilters records a
	// color-interpolation-filters of sRGB or auto, inherited: filter
	// primitives work in linearRGB by default (Filter Effects 1, 9.4 and
	// 17).
	floodColor  paint
	floodAlpha  float64
	sRGBFilters bool
	// lightingColor is the lighting-color of a lighting primitive, not
	// inherited (Filter Effects 1, 9.9.5).
	lightingColor paint
	// markerStart, markerMid and markerEnd are the ids of the marker
	// elements drawn at the vertices of a path, a line, a polyline or a
	// polygon, "" for none; all three are inherited (SVG 2, 13.7.3).
	markerStart, markerMid, markerEnd string
	markerBad                         [3]bool
	// markerDocs are the documents they are elements of, nil for that of
	// the element.
	markerDocs [3]*Document
	// strokeFirst records a paint-order that paints the stroke before the
	// fill, markersAt the place, 0 to 2, of the markers in the order
	// (SVG 2, 13.8); both inherited.
	strokeFirst bool
	markersAt   int8
	// nonScalingStroke records vector-effect: non-scaling-stroke (SVG 2,
	// 13.6), not inherited.
	nonScalingStroke bool

	// units is what the units of CSS resolve against in the document, nil
	// for the defaults.
	units *css.Units
}

// whiteLight is the initial lighting-color.
var whiteLight = paint{kind: paintColor, color: typeset.Color{R: 1, G: 1, B: 1, A: 1}}

// initialStyle returns the initial values (SVG 1.1, Appendix N), with
// color and the font properties from the embedding context.
func initialStyle(ctx Context) *style {
	st := &style{values: &values{
		fill:          paint{kind: paintColor, color: typeset.Black},
		fillOpacity:   1,
		stroke:        paint{kind: paintNone},
		strokeWidth:   length{v: 1},
		strokeOpacity: 1,
		miterLimit:    4,
		opacity:       1,
		visible:       true,
		displayed:     true,
		color:         typeset.Black,
		stopColor:     paint{kind: paintColor, color: typeset.Black},
		stopAlpha:     1,
		floodColor:    paint{kind: paintColor, color: typeset.Black},
		floodAlpha:    1,
		lightingColor: whiteLight,
		markersAt:     2,
		families:      ctx.Families,
		lang:          ctx.Lang,
		fontSize:      16,
		fontSizing:    mediumSizing,
		sizedFor:      ctx.Families,
		weight:        400,
	}}
	if ctx.Color != (typeset.Color{}) {
		st.color = ctx.Color
	}
	if ctx.FontSize > 0 {
		st.fontSize, st.fontSizing = ctx.FontSize, ctx.FontSizing
	}
	if ctx.Weight > 0 {
		st.weight = ctx.Weight
	}
	st.italic, st.visible = ctx.Italic, !ctx.Hidden
	st.letterSpacing, st.wordSpacing = spacingOf(ctx.LetterSpacing), spacingOf(ctx.WordSpacing)
	st.rtl, st.writing, st.stands = ctx.RTL, ctx.WritingMode, ctx.TextOrientation
	return st
}

// embed gives st, the style of an element around an svg element of an HTML
// document, what the svg element inherits from its own style.
func (st *values) embed(ctx Context) {
	c := initialStyle(ctx)
	st.color, st.families, st.weight = c.color, c.families, c.weight
	st.fontSize, st.fontSizing, st.sizedFor = c.fontSize, c.fontSizing, c.sizedFor
	st.italic, st.visible, st.lang = c.italic, c.visible, c.lang
	st.letterSpacing, st.wordSpacing = c.letterSpacing, c.wordSpacing
	st.rtl, st.writing, st.stands = c.rtl, c.writing, c.stands
	// The lines of an HTML element do not cross into a drawing.
	st.decoration, st.decorations = decoration{}, nil
}

// lc returns the length context of an element styled st in a viewport of vw
// by vh user units.
func (st *style) lc(vw, vh float64) lengthCtx {
	return lengthCtx{fontSize: st.fontSize, vw: vw, vh: vh, units: st.units}
}

// sizeFont sizes the font of st for its families ([css.FontSizing.Resize]).
func (st *style) sizeFont() {
	st.fontSize, st.sizedFor = st.fontSizing.Resize(st.fontSize, st.sizedFor, st.families), st.families
}

// settle computes the lengths st inherits by, but for their percentages: they
// are absolute, of the font size of the element that declares them (CSS Values
// 4, 6.1.1).
func (st *style) settle() {
	lc := st.lc(0, 0)
	relative := func(l length) bool {
		return l.u == unitEm || l.u == unitEx || l.u == unitRem || l.u == unitCSS && !l.percent()
	}
	settled := func(l length) length {
		if relative(l) {
			return length{v: l.resolve(lc, axisX), u: unitPx}
		}
		return l
	}
	st.strokeWidth, st.dashOffset = settled(st.strokeWidth), settled(st.dashOffset)
	if slices.ContainsFunc(st.dashArray, relative) {
		st.dashArray = slices.Clone(st.dashArray)
		for i, l := range st.dashArray {
			st.dashArray[i] = settled(l)
		}
	}
	st.letterSpacing, st.wordSpacing = settled(st.letterSpacing), settled(st.wordSpacing)
	if st.decoration.lines != 0 {
		st.decoration.thick = settled(st.decoration.thick)
		st.decorations = &decorations{decoration: st.decoration, by: st.values, up: st.decorations}
	}
}

// inherit returns the style an element starts from: its parent's
// inherited properties, the initial values of the others (SVG 1.1,
// Appendix N lists which inherit).
func (p *values) inherit() *values {
	st := *p
	st.opacity = 1
	st.displayed = true
	st.clipPath, st.clipShape, st.clipBad = "", nil, false
	st.stopColor = paint{kind: paintColor, color: typeset.Black}
	st.stopAlpha = 1
	st.overflowOK = false
	st.mask, st.maskBad, st.maskAlpha, st.filter, st.filters, st.filterBad = "", false, false, "", nil, false
	st.floodColor, st.floodAlpha = paint{kind: paintColor, color: typeset.Black}, 1
	st.lightingColor = whiteLight
	st.blend, st.plusLighter, st.isolate = typeset.BlendNormal, false, false
	st.background, st.backgroundImage = typeset.Color{}, false
	st.nonScalingStroke = false
	st.alignment, st.shift = baselineAuto, baselineShift{}
	st.decoration = decoration{}
	return &st
}

// apply sets the property of d on st, parent being the parent's computed
// style, nil for none. An invalid value leaves st as it was (CSS Syntax 3,
// 9), which it reports, and a property the renderer does not know is
// ignored.
func (st *style) apply(d css.SVGDeclaration, parent *style) bool {
	v := d.Value
	if css.WideKeyword(v) {
		if parent == nil {
			parent = initialStyle(Context{})
		}
		switch {
		case strings.EqualFold(v, "inherit"):
		case strings.EqualFold(v, "initial"):
			parent = initialStyle(Context{})
		default:
			parent = &style{values: parent.inherit()}
		}
		st.copyFrom(d.Property, parent)
		return true
	}
	switch d.Property {
	case "fill":
		p, ok := parsePaint(v)
		if ok {
			st.fill = p
		}
		return ok
	case "stroke":
		p, ok := parsePaint(v)
		if ok {
			st.stroke = p
		}
		return ok
	case "fill-opacity", "stroke-opacity", "opacity", "stop-opacity":
		a, ok := parseAlpha(v)
		if !ok {
			return false
		}
		switch d.Property {
		case "fill-opacity":
			st.fillOpacity = a
		case "stroke-opacity":
			st.strokeOpacity = a
		case "opacity":
			st.opacity = a
		default:
			st.stopAlpha = a
		}
		return true
	case "fill-rule", "clip-rule":
		var r typeset.FillRule
		switch strings.ToLower(v) {
		case "nonzero":
			r = typeset.NonZero
		case "evenodd":
			r = typeset.EvenOdd
		default:
			return false
		}
		if d.Property == "fill-rule" {
			st.fillRule = r
		} else {
			st.clipRule = r
		}
		return true
	case "stroke-width":
		l, ok := parseStrokeLength(v)
		if !ok || l.v < 0 {
			return false
		}
		st.strokeWidth = l
		return true
	case "stroke-linecap":
		c, ok := map[string]typeset.LineCap{"butt": typeset.ButtCap, "round": typeset.RoundCap, "square": typeset.SquareCap}[strings.ToLower(v)]
		if ok {
			st.lineCap = c
		}
		return ok
	case "stroke-linejoin":
		// SVG 2's miter-clip and arcs fall back to miter (SVG 2, 13.5.4).
		j, ok := map[string]typeset.LineJoin{"miter": typeset.MiterJoin, "miter-clip": typeset.MiterJoin, "arcs": typeset.MiterJoin, "round": typeset.RoundJoin, "bevel": typeset.BevelJoin}[strings.ToLower(v)]
		if ok {
			st.lineJoin = j
		}
		return ok
	case "stroke-miterlimit":
		m, ok := parseCSSNumber(v)
		if !ok || m < 1 {
			return false
		}
		st.miterLimit = m
		return true
	case "stroke-dasharray":
		if strings.EqualFold(v, "none") {
			st.dashArray = nil
			return true
		}
		l, ok := parseDashes(v)
		if !ok {
			return false
		}
		for _, x := range l {
			if x.v < 0 {
				return false
			}
		}
		st.dashArray = l
		return true
	case "stroke-dashoffset":
		l, ok := parseStrokeLength(v)
		if ok {
			st.dashOffset = l
		}
		return ok
	case "visibility":
		switch strings.ToLower(v) {
		case "visible":
			st.visible = true
		case "hidden", "collapse":
			st.visible = false
		default:
			return false
		}
		return true
	case "display":
		st.displayed = !strings.EqualFold(v, "none")
		return true
	case "color":
		c, current, ok := css.ParseColor(v)
		if !ok {
			return false
		}
		if !current {
			st.color = typeset.Color(c)
		} else if parent != nil {
			st.color = parent.color
		}
		return true
	case "background-color":
		c, current, ok := css.ParseColor(v)
		if !ok {
			return false
		}
		st.background = typeset.Color(c)
		if current {
			st.background = st.color
		}
		return true
	case "background", "background-image":
		c, current, image, ok := css.ParseBackground(d.Property, v)
		if !ok {
			return false
		}
		st.backgroundImage = image
		if d.Property == "background" {
			st.background = typeset.Color(c)
			if current {
				st.background = st.color
			}
		}
		return true
	case "stop-color":
		p, ok := parsePaint(v)
		if !ok || p.kind == paintURL || p.kind == paintNone {
			return false
		}
		st.stopColor = p
		return true
	case "clip-path":
		if strings.EqualFold(v, "none") {
			st.clipPath, st.clipShape, st.clipBad = "", nil, false
			return true
		}
		if shape, ok := css.ParseClipShape(v, d.Attribute); ok {
			st.clipPath, st.clipShape, st.clipBad = "", shape, false
			return true
		}
		id, ok := parseURLRef(v)
		if outside := namesOutside(urlTarget(v)); ok || outside {
			st.clipPath, st.clipShape, st.clipBad = id, nil, outside
			return true
		}
		return false
	case "mask":
		st.mask, st.maskBad = "", false
		if strings.EqualFold(v, "none") {
			return true
		}
		id, ok := parseURLRef(v)
		st.mask, st.maskBad = id, !ok
		return true
	case "mask-type":
		switch strings.ToLower(v) {
		case "alpha":
			st.maskAlpha = true
		case "luminance":
			st.maskAlpha = false
		default:
			return false
		}
		return true
	case "mix-blend-mode":
		k := strings.ToLower(v)
		if k == "plus-lighter" {
			st.blend, st.plusLighter = typeset.BlendNormal, true
			return true
		}
		m, ok := blendModes[k]
		if ok {
			st.blend, st.plusLighter = m, false
		}
		return ok
	case "isolation":
		switch strings.ToLower(v) {
		case "isolate":
			st.isolate = true
		case "auto":
			st.isolate = false
		default:
			return false
		}
		return true
	case "filter":
		list, ok := css.ParseFilter(v, d.Attribute)
		if !ok {
			return false
		}
		st.filter, st.filters, st.filterBad = "", nil, false
		fs := list.List(css.Units{}, css.Color{})
		if len(fs) == 1 && fs[0].Kind == css.FilterURL {
			st.filter, st.filterBad = strings.TrimPrefix(fs[0].URL, "#"), !strings.HasPrefix(fs[0].URL, "#")
			if st.filterBad {
				st.filter = ""
			}
			return true
		}
		st.filters = list
		st.filterBad = slices.ContainsFunc(fs, func(f css.Filter) bool { return namesOutside(f.URL) })
		return true
	case "flood-color", "lighting-color":
		p, ok := parsePaint(v)
		if !ok || p.kind == paintURL || p.kind == paintNone {
			return false
		}
		if d.Property == "flood-color" {
			st.floodColor = p
		} else {
			st.lightingColor = p
		}
		return true
	case "flood-opacity":
		a, ok := parseAlpha(v)
		if ok {
			st.floodAlpha = a
		}
		return ok
	case "color-interpolation-filters":
		switch strings.ToLower(v) {
		case "linearrgb":
			st.sRGBFilters = false
		case "srgb", "auto":
			st.sRGBFilters = true
		default:
			return false
		}
		return true
	case "paint-order":
		first, at, ok := parsePaintOrder(v)
		if ok {
			st.strokeFirst, st.markersAt = first, at
		}
		return ok
	case "shape-rendering":
		// A hint on how a renderer trades speed, crisp edges and
		// geometric precision (SVG 2, 13.10.1), which the viewer of a
		// PDF answers, not its writer: every value draws the shape as
		// its geometry and stroke width state it. Chromium's PDF writes
		// a thin stroke under crispEdges or optimizeSpeed as a line of
		// width 0, which its own screen does not draw and ISO 32000-1,
		// 8.4.3.2 advises against, a device drawing it as thin as it
		// can: litho keeps the stated width.
		switch strings.ToLower(v) {
		case "auto", "geometricprecision", "crispedges", "optimizespeed":
			return true
		}
		return false
	case "vector-effect":
		// SVG 2, 13.6 defines non-scaling-size, non-rotation and
		// fixed-position too, which Chromium does not parse: they are
		// invalid, as there.
		switch strings.ToLower(v) {
		case "none":
			st.nonScalingStroke = false
		case "non-scaling-stroke":
			st.nonScalingStroke = true
		default:
			return false
		}
		return true
	case "marker", "marker-start", "marker-mid", "marker-end":
		// none or a reference to a marker element (SVG 2, 13.7.3); the
		// shorthand sets the three longhands. A reference into another
		// document draws nothing.
		id, bad := "", false
		if t := strings.TrimSpace(v); !strings.EqualFold(t, "none") {
			if len(t) < 4 || !strings.EqualFold(t[:4], "url(") {
				return false
			}
			id, _ = parseURLRef(t)
			bad = namesOutside(urlTarget(t))
		}
		switch d.Property {
		case "marker-start":
			st.markerStart, st.markerBad[0], st.markerDocs[0] = id, bad, nil
		case "marker-mid":
			st.markerMid, st.markerBad[1], st.markerDocs[1] = id, bad, nil
		case "marker-end":
			st.markerEnd, st.markerBad[2], st.markerDocs[2] = id, bad, nil
		default:
			st.markerStart, st.markerMid, st.markerEnd = id, id, id
			st.markerBad, st.markerDocs = [3]bool{bad, bad, bad}, [3]*Document{}
		}
		return true
	case "overflow":
		switch strings.ToLower(v) {
		case "visible", "auto":
			st.overflowOK = true
		case "hidden", "scroll", "clip":
			st.overflowOK = false
		default:
			return false
		}
		return true
	case "font-family":
		f, ok := css.ParseFontFamily(v)
		if ok {
			st.families = f
		}
		return ok
	case "font-size":
		return st.applyFontSize(v, parent)
	case "font-weight":
		w, ok := parseWeight(v, parent)
		if ok {
			st.weight = w
		}
		return ok
	case "font-style":
		switch strings.ToLower(v) {
		case "normal":
			st.italic = false
		case "italic", "oblique":
			st.italic = true
		default:
			return false
		}
		return true
	case "text-anchor":
		a, ok := map[string]anchor{"start": anchorStart, "middle": anchorMiddle, "end": anchorEnd}[strings.ToLower(v)]
		if ok {
			st.anchor = a
		}
		return ok
	case "direction":
		switch strings.ToLower(v) {
		case "ltr":
			st.rtl = false
		case "rtl":
			st.rtl = true
		default:
			return false
		}
		return true
	case "writing-mode":
		m, ok := css.ParseWritingMode(v)
		if ok {
			st.writing = m
		}
		return ok
	case "text-orientation":
		o, ok := css.ParseTextOrientation(v)
		if ok {
			st.stands = o
		}
		return ok
	case "dominant-baseline", "alignment-baseline", "baseline-shift":
		return st.applyBaseline(d.Property, v, parent)
	case "letter-spacing", "word-spacing":
		l, ok := length{}, strings.EqualFold(v, "normal")
		if !ok {
			l, ok = parseCSSLength(v)
		}
		if ok && d.Property == "letter-spacing" {
			st.letterSpacing = l
		} else if ok {
			st.wordSpacing = l
		}
		return ok
	case "text-decoration-line", "text-decoration-style", "text-decoration-thickness":
		return st.decoration.apply(d.Property, v)
	case "transform", "transform-origin", "transform-box", "translate", "rotate", "scale":
		return st.applyTransform(d)
	}
	if d.Geometry {
		_, ok := geometryValue(d)
		return ok
	}
	return true
}

// parseStrokeLength parses a length of a stroke property, which takes a
// number of user units too, a math function included.
func parseStrokeLength(v string) (length, bool) {
	if l, ok := parseCSSLength(v); ok {
		return l, true
	}
	n, ok := parseCSSNumber(v)
	return length{v: n}, ok
}

// copyFrom sets the property prop of st to the value parent has.
func (st *style) copyFrom(prop string, parent *style) {
	switch prop {
	case "all":
		c := *parent.values
		// all leaves out direction (CSS Cascade 5, 3.2).
		c.lang, c.rtl, c.units, c.decorations = st.lang, st.rtl, st.units, st.decorations
		*st.values, st.transforms = c, parent.transforms
	case "display":
		st.displayed = parent.displayed
	case "background":
		st.background, st.backgroundImage = parent.background, parent.backgroundImage
	case "background-color":
		st.background = parent.background
	case "background-image":
		st.backgroundImage = parent.backgroundImage
	case "filter":
		st.filter, st.filters, st.filterBad = parent.filter, parent.filters, parent.filterBad
	case "transform", "transform-origin", "transform-box", "translate", "rotate", "scale":
		st.transforms = st.transforms.with(prop, parent.transforms)
	case "fill":
		st.fill = parent.fill
	case "stroke":
		st.stroke = parent.stroke
	case "fill-opacity":
		st.fillOpacity = parent.fillOpacity
	case "stroke-opacity":
		st.strokeOpacity = parent.strokeOpacity
	case "opacity":
		st.opacity = parent.opacity
	case "stop-opacity":
		st.stopAlpha = parent.stopAlpha
	case "flood-color":
		st.floodColor = parent.floodColor
	case "lighting-color":
		st.lightingColor = parent.lightingColor
	case "flood-opacity":
		st.floodAlpha = parent.floodAlpha
	case "color-interpolation-filters":
		st.sRGBFilters = parent.sRGBFilters
	case "stop-color":
		st.stopColor = parent.stopColor
	case "fill-rule":
		st.fillRule = parent.fillRule
	case "clip-rule":
		st.clipRule = parent.clipRule
	case "stroke-width":
		st.strokeWidth = parent.strokeWidth
	case "stroke-linecap":
		st.lineCap = parent.lineCap
	case "stroke-linejoin":
		st.lineJoin = parent.lineJoin
	case "stroke-miterlimit":
		st.miterLimit = parent.miterLimit
	case "stroke-dasharray":
		st.dashArray = parent.dashArray
	case "stroke-dashoffset":
		st.dashOffset = parent.dashOffset
	case "visibility":
		st.visible = parent.visible
	case "color":
		st.color = parent.color
	case "clip-path":
		st.clipPath, st.clipShape, st.clipBad = parent.clipPath, parent.clipShape, parent.clipBad
	case "mask":
		st.mask, st.maskBad = parent.mask, parent.maskBad
	case "mask-type":
		st.maskAlpha = parent.maskAlpha
	case "mix-blend-mode":
		st.blend, st.plusLighter = parent.blend, parent.plusLighter
	case "isolation":
		st.isolate = parent.isolate
	case "font-family":
		st.families = parent.families
	case "font-size":
		st.fontSize, st.fontSizing, st.sizedFor = parent.fontSize, parent.fontSizing, parent.sizedFor
	case "font-weight":
		st.weight = parent.weight
	case "font-style":
		st.italic = parent.italic
	case "text-anchor":
		st.anchor = parent.anchor
	case "direction":
		st.rtl = parent.rtl
	case "writing-mode":
		st.writing = parent.writing
	case "text-orientation":
		st.stands = parent.stands
	case "dominant-baseline":
		st.dominant = parent.dominant
	case "alignment-baseline":
		st.alignment = parent.alignment
	case "baseline-shift":
		st.shift = parent.shift
	case "letter-spacing":
		st.letterSpacing = parent.letterSpacing
	case "word-spacing":
		st.wordSpacing = parent.wordSpacing
	case "text-decoration-line":
		st.decoration.lines = parent.decoration.lines
	case "text-decoration-style":
		st.decoration.style = parent.decoration.style
	case "text-decoration-thickness":
		st.decoration.kind, st.decoration.thick = parent.decoration.kind, parent.decoration.thick
	case "overflow":
		st.overflowOK = parent.overflowOK
	case "paint-order":
		st.strokeFirst, st.markersAt = parent.strokeFirst, parent.markersAt
	case "marker":
		st.markerStart, st.markerMid, st.markerEnd = parent.markerStart, parent.markerMid, parent.markerEnd
		st.markerBad, st.markerDocs = parent.markerBad, parent.markerDocs
	case "marker-start":
		st.markerStart, st.markerBad[0], st.markerDocs[0] = parent.markerStart, parent.markerBad[0], parent.markerDocs[0]
	case "marker-mid":
		st.markerMid, st.markerBad[1], st.markerDocs[1] = parent.markerMid, parent.markerBad[1], parent.markerDocs[1]
	case "marker-end":
		st.markerEnd, st.markerBad[2], st.markerDocs[2] = parent.markerEnd, parent.markerBad[2], parent.markerDocs[2]
	case "vector-effect":
		st.nonScalingStroke = parent.nonScalingStroke
	}
}

// blendModes are the <blend-mode> keywords (CSS Compositing 1, 5.3), in
// the blend modes of ISO 32000-1, 11.3.5 that bear their names.
var blendModes = map[string]typeset.BlendMode{
	"normal": typeset.BlendNormal, "multiply": typeset.BlendMultiply, "screen": typeset.BlendScreen,
	"overlay": typeset.BlendOverlay, "darken": typeset.BlendDarken, "lighten": typeset.BlendLighten,
	"color-dodge": typeset.BlendColorDodge, "color-burn": typeset.BlendColorBurn,
	"hard-light": typeset.BlendHardLight, "soft-light": typeset.BlendSoftLight,
	"difference": typeset.BlendDifference, "exclusion": typeset.BlendExclusion, "hue": typeset.BlendHue,
	"saturation": typeset.BlendSaturation, "color": typeset.BlendColor, "luminosity": typeset.BlendLuminosity,
}

// parsePaintOrder parses paint-order (SVG 2, 13.8): normal, or fill,
// stroke and markers each at most once, the operations it leaves out
// painted after the others in their normal order. It reports whether the
// stroke is painted before the fill, and the place of the markers in the
// whole order, 0 for first to 2 for last.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints rectangles, a circle in a group,
//     text and a text with a tspan stroked 16 and 8 pixels wide over a
//     yellow fill: paint-order stroke, "markers stroke fill" and an
//     inherited stroke paint the stroke under the fill, "fill markers"
//     over it; a gradient stroke too.
func parsePaintOrder(v string) (strokeFirst bool, markersAt int8, ok bool) {
	f := strings.Fields(strings.ToLower(v))
	if len(f) == 1 && f[0] == "normal" {
		return false, 2, true
	}
	if len(f) == 0 || len(f) > 3 {
		return false, 0, false
	}
	seen := map[string]bool{}
	for _, k := range f {
		if k != "fill" && k != "stroke" && k != "markers" || seen[k] {
			return false, 0, false
		}
		seen[k] = true
	}
	for _, k := range []string{"fill", "stroke", "markers"} {
		if !seen[k] {
			f = append(f, k)
		}
	}
	fill, stroke := slices.Index(f, "fill"), slices.Index(f, "stroke")
	return stroke < fill, int8(slices.Index(f, "markers")), true //nolint:gosec // an index of a list of three
}

// parsePaint parses a <paint> (SVG 2, 13.2): none, currentColor, a
// colour, or a url() reference with an optional fallback. SVG 1.1's ICC
// colour makes the value invalid, as SVG 2 and browsers have it.
func parsePaint(v string) (paint, bool) {
	v = strings.TrimSpace(v)
	switch {
	case strings.EqualFold(v, "none"):
		return paint{kind: paintNone}, true
	case len(v) >= 4 && strings.EqualFold(v[:4], "url("):
		end := strings.IndexByte(v, ')')
		if end < 0 {
			return paint{}, false
		}
		// A reference into another document names no paint server of
		// this one, which loads no other document: it paints the
		// fallback, as Chromium paints it (SVG 2, 13.2).
		id, ok := parseURLRef(v[:end+1])
		if !ok {
			id = ""
		}
		p := paint{kind: paintURL, url: id}
		if rest := strings.TrimSpace(v[end+1:]); rest != "" {
			fb, ok := parsePaint(rest)
			if !ok || fb.kind == paintURL {
				return paint{}, false
			}
			p.fallback = &fb
		}
		return p, true
	}
	c, current, ok := css.ParseColor(v)
	if !ok {
		return paint{}, false
	}
	if current {
		return paint{kind: paintCurrent}, true
	}
	return paint{kind: paintColor, color: typeset.Color(c)}, true
}

// parseURLRef parses url(#id), quoted or not, into the id. Only a
// same-document reference resolves: litho reads no external resource
// from an SVG paint or clip.
func parseURLRef(v string) (string, bool) {
	id, ok := strings.CutPrefix(urlTarget(v), "#")
	return id, ok && id != ""
}

// namesOutside reports whether ref, a URL reference, names something
// outside the drawing: it is neither empty nor a fragment alone (SVG 2,
// 16.1.2).
func namesOutside(ref string) bool {
	ref = strings.TrimSpace(ref)
	return ref != "" && ref[0] != '#'
}

// urlTarget returns the reference of url(ref), quoted or not, "" for
// anything else.
func urlTarget(v string) string {
	v = strings.TrimSpace(v)
	if len(v) < 5 || !strings.EqualFold(v[:4], "url(") || v[len(v)-1] != ')' {
		return ""
	}
	inner := strings.TrimSpace(v[4 : len(v)-1])
	if len(inner) >= 2 && (inner[0] == '"' || inner[0] == '\'') && inner[len(inner)-1] == inner[0] {
		inner = inner[1 : len(inner)-1]
	}
	return strings.TrimSpace(inner)
}

// parseAlpha parses an <alpha-value>: a number or a percentage, clamped
// to [0, 1] (SVG 1.1, 11.3 and CSS Color 4, 4.2).
func parseAlpha(v string) (float64, bool) {
	v = strings.TrimSpace(v)
	pct := strings.HasSuffix(v, "%")
	n, ok := parseNumber(strings.TrimSuffix(v, "%"))
	if !ok {
		n, ok = parseCSSNumber(v)
		return min(max(n, 0), 1), ok
	}
	if pct {
		n /= 100
	}
	return min(max(n, 0), 1), true
}

// mediumSizing is what the initial font size is derived from.
var _, mediumSizing, _ = css.ParseFontSizeKeyword("medium", nil)

// applyFontSize sets font-size to v (CSS Fonts 4, 2.5), and reports whether v
// is valid: an absolute or relative keyword, a length, or a percentage of the
// size of parent, in user units.
func (st *style) applyFontSize(v string, parent *style) bool {
	if parent == nil {
		parent = initialStyle(Context{})
	}
	v = strings.ToLower(strings.TrimSpace(v))
	ref, from := parent.fontSize, css.FontSizing{Absolute: parent.fontSizing.Absolute}
	var size float64
	switch pt, key, ok := css.ParseFontSizeKeyword(v, parent.families); {
	case ok:
		size, from = pt/css.Pt, key
	case v == "larger":
		size = ref * 1.2
	case v == "smaller":
		size = ref / 1.2
	default:
		l, ok := parseCSSLength(v)
		if !ok || l.v < 0 {
			return false
		}
		ch := l.u == unitCSS && strings.HasSuffix(v, "ch") && !strings.HasSuffix(v, "rch")
		if l.u != unitPercent && l.u != unitEm && l.u != unitEx && !ch {
			from.Absolute = true
		}
		// A percentage is of the parent's size.
		size = max(l.resolve(lengthCtx{fontSize: ref, vw: ref, units: st.units}, axisX), 0)
	}
	st.fontSize, st.fontSizing, st.sizedFor = size, from, parent.families
	return true
}

// parseWeight parses a font-weight (CSS Fonts 4, 2.2).
func parseWeight(v string, parent *style) (int, bool) {
	ref := 400
	if parent != nil {
		ref = parent.weight
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "normal":
		return 400, true
	case "bold":
		return 700, true
	case "bolder":
		// CSS Fonts 4, 2.2.1, Table 1.
		switch {
		case ref < 350:
			return 400, true
		case ref < 550:
			return 700, true
		}
		return max(ref, 900), true
	case "lighter":
		switch {
		case ref < 550:
			return 100, true
		case ref < 750:
			return 400, true
		}
		return 700, true
	}
	n, err := intconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 1 || n > 1000 {
		return 0, false
	}
	return n, true
}

// grouped reports a style whose clip shape, mask, blend mode, isolation or
// filter asks for a group of the element's own, which opacity alone folded into
// its colours cannot give.
func (st *style) grouped() bool {
	return st.clipShape != nil || st.mask != "" || st.blend != typeset.BlendNormal || st.isolate || st.filtered()
}

// clipped reports a style with a clip-path.
func (st *style) clipped() bool { return st.clipPath != "" || st.clipShape != nil }

// filtered reports a style with a filter.
func (st *style) filtered() bool { return st.filter != "" || st.filters != nil }
