package css

import (
	"slices"
	"strings"
)

// This file exposes the parsers of values to the converters of foreign
// content, SVG, whose properties the cascade does not compute.

// ParseColor parses a CSS <color> value (CSS Color 4, 4.1 and CSS Color 5,
// 2): a named or system colour, transparent, a hex colour, or a colour
// function, the result in sRGB, each channel clipped to its range. It
// reports current for currentColor, whose colour the caller resolves, and
// ok false for anything else, surrounding white space allowed. A colour
// function that refers to currentColor resolves against opaque black.
func ParseColor(s string) (c Color, current, ok bool) {
	t, ok := soleValue(s)
	if !ok {
		return Color{}, false, false
	}
	v, ok := parseColor(t)
	if !ok {
		return Color{}, false, false
	}
	if v.current {
		return Color{}, true, true
	}
	return v.resolve(Color{A: 1}, false), false, true
}

// StatesColor reports whether s is a CSS <color> value that states its color, or
// currentColor: no system color, and none taken from others or from the color
// scheme.
func StatesColor(s string) bool {
	t, ok := soleValue(s)
	if !ok {
		return false
	}
	switch t.typ { //nolint:exhaustive // the other token types are no colors
	case tIdent:
		if _, system := systemColors[lower(t.value)]; system {
			return false
		}
	case tFunction:
		switch lower(t.value) {
		case "color-mix", "light-dark", "contrast-color":
			return false
		}
		if a := significant(t.children); len(a) > 0 && a[0].isIdent("from") {
			return false
		}
	}
	_, ok = parseColor(t)
	return ok
}

// ParseBackground parses the value of the background shorthand, or of
// background-image (CSS Backgrounds 3, 2.2 and 2.10): its color as [ParseColor]
// returns it, transparent where it states none, and whether it names an image.
func ParseBackground(property, s string) (c Color, current, image, ok bool) {
	toks, _ := parseComponentValues(s, nil)
	entries, ok := (&declCtx{quiet: true}).expand(property, toks)
	if !ok {
		return Color{}, false, false, false
	}
	for _, e := range entries {
		switch v := e.v.(type) {
		case colorValue:
			if current = v.current; !current {
				c = v.resolve(Color{A: 1}, false)
			}
		case bgImages:
			image = slices.ContainsFunc(v, func(i imageSpec) bool { return i.url != "" || i.grad != nil })
		}
	}
	return c, current, image, true
}

// ParseNumber parses a CSS <number>, a math function included (CSS Values 4,
// 5.4 and 10), or a <percentage>, 100% being 1.
func ParseNumber(s string) (float64, bool) {
	t, ok := soleValue(s)
	if !ok {
		return 0, false
	}
	if v, ok := parseNumber(t); ok {
		return v, true
	}
	if l, ok := parseLength(t, allowPct); ok && l.hasPct && !l.hasLen {
		return l.pct / 100, true
	}
	return 0, false
}

// soleValue returns the one component value of s.
func soleValue(s string) (token, bool) {
	toks, _ := parseComponentValues(s, nil)
	return single(significant(toks))
}

// Length is a parsed <length-percentage>, a math function included (CSS
// Values 4, 6 and 10). It is immutable.
type Length struct{ l length }

// ParseLength parses a CSS <length-percentage>.
func ParseLength(s string) (*Length, bool) {
	t, ok := soleValue(s)
	if !ok {
		return nil, false
	}
	l, ok := parseLength(t, allowPct|allowMixed)
	if !ok {
		return nil, false
	}
	return &Length{l}, true
}

// LengthOf returns d, a length or a keyword that stands for 0, as a [Length].
func LengthOf(d Dimension) *Length {
	l := length{expr: d.expr, hasPct: d.HasPercent(), hasLen: d.Kind != Percent, pct: d.Fraction * 100}
	if d.Kind == Percent {
		l.pct = d.Value * 100
	} else {
		l.u[uPt] = d.Value
	}
	return &Length{l}
}

// ParseFontFamily parses the value of font-family: the names of its families,
// a generic one in lower case, and in double quotes a quoted name that spells
// a generic one, as the cascade computes them.
func ParseFontFamily(s string) ([]string, bool) {
	toks, _ := parseComponentValues(s, nil)
	v, ok := parseFontFamily(significant(toks), nil)
	names, _ := v.([]string)
	return names, ok
}

// ParseFontSizeKeyword parses an absolute-size keyword of font-size (CSS Fonts
// 4, 2.5) and returns its size in points for the families.
func ParseFontSizeKeyword(s string, families []string) (float64, FontSizing, bool) {
	k, ok := fontSizeKeywords[lower(strings.TrimSpace(s))]
	if !ok {
		return 0, FontSizing{}, false
	}
	return keywordSize(k, isMonospace(families)), FontSizing{Keyword: k}, true
}

// ParseDecorationLine parses the value of text-decoration-line.
func ParseDecorationLine(s string) (TextDecoration, bool) {
	toks, _ := parseComponentValues(s, nil)
	v, ok := parseDecorationLine(significant(toks), nil)
	d, _ := v.(TextDecoration)
	return d, ok
}

// ParseDecorationStyle parses the value of text-decoration-style.
func ParseDecorationStyle(s string) (DecorationStyle, bool) {
	d, ok := decorationStyles[lower(strings.TrimSpace(s))]
	return d, ok
}

// ParseWritingMode parses the value of writing-mode.
func ParseWritingMode(s string) (WritingMode, bool) {
	m, ok := writingModes[lower(strings.TrimSpace(s))]
	return m, ok
}

// ParseTextOrientation parses the value of text-orientation.
func ParseTextOrientation(s string) (TextOrientation, bool) {
	o, ok := textOrientations[lower(strings.TrimSpace(s))]
	return o, ok
}

// ParseLengths parses a list of CSS <length-percentage> values separated by
// white space or commas, a unitless number standing for that many pixels as
// an SVG property takes it (SVG 2, 4.2).
func ParseLengths(s string) ([]*Length, bool) {
	toks, _ := parseComponentValues(s, nil)
	var out []*Length
	for _, t := range toks {
		if t.typ == tWhitespace || t.typ == tComma {
			continue
		}
		l, ok := parseLength(t, allowPct|allowMixed)
		if t.typ == tNumber {
			l, ok = ptLength(t.num*Pt), true
		}
		if !ok {
			return nil, false
		}
		out = append(out, &Length{l})
	}
	return out, len(out) > 0
}

// Units is what the units of a [Length] resolve against, in CSS pixels: the
// font sizes of the element and of the root element, and the viewport.
type Units struct {
	FontSize, RootFontSize        float64
	ViewportWidth, ViewportHeight float64
}

func (u Units) lenCtx() lenCtx {
	return lenCtx{fontSize: u.FontSize * Pt, rootFontSize: u.RootFontSize * Pt, width: u.ViewportWidth * Pt, height: u.ViewportHeight * Pt}
}

// Resolve returns the length in CSS pixels, its percentages of basis pixels.
func (l *Length) Resolve(u Units, basis float64) float64 {
	return l.l.resolve(u.lenCtx(), basis*Pt) / Pt
}

// Percentage reports a length whose value holds a percentage.
func (l *Length) Percentage() bool { return l.l.hasPct }

// Transform is the value of a property that transforms an element: transform,
// translate, rotate, scale or transform-origin. It is immutable.
type Transform struct {
	id propID
	v  any
}

// ParseTransform parses the value of the property named (CSS Transforms 1, 5
// and 6; CSS Transforms 2, 5).
func ParseTransform(property, value string) (*Transform, bool) {
	id, ok := longhandByName[property]
	if !ok || id != pTransform && id != pTranslate && id != pRotate && id != pScale && id != pTransformOrigin {
		return nil, false
	}
	toks, _ := parseComponentValues(value, nil)
	v, ok := props[id].parse(significant(toks), &declCtx{quiet: true})
	if !ok {
		return nil, false
	}
	return &Transform{id: id, v: v}, true
}

// Functions returns the transform functions of t.
func (t *Transform) Functions(u Units) []TransformFunc {
	specs, _ := t.v.([]tfSpec)
	out := make([]TransformFunc, len(specs))
	for i, f := range specs {
		out[i] = f.computed(&styler{lc: u.lenCtx()})
	}
	return out
}

// Origin returns the point a transform-origin names.
func (t *Transform) Origin(u Units) (x, y Dimension) {
	p, _ := t.v.([2]length)
	return p[0].dim(u.lenCtx(), false), p[1].dim(u.lenCtx(), false)
}

// Filters is a parsed filter list of at least one entry. It is immutable.
type Filters struct{ specs []filterSpec }

// ParseFilter parses the value of filter (Filter Effects 1, 6), nil for
// none. attribute reads it as the presentation attribute, where a number
// stands for that many pixels in blur() and drop-shadow() (SVG 2, 4.2).
//
// # Corpus evidence
//
//   - probe, svg: Chromium 156 draws the attribute
//     filter="drop-shadow(3 3 1 red)" as the declaration in px.
func ParseFilter(value string, attribute bool) (*Filters, bool) {
	toks, _ := parseComponentValues(value, nil)
	toks = significant(toks)
	if attribute {
		for i := range toks {
			if t := &toks[i]; t.typ == tFunction && (filterFns[lower(t.value)] == FilterBlur || filterFns[lower(t.value)] == FilterDropShadow) {
				t.children = pixelNumbers(t.children)
			}
		}
	}
	v, ok := parseFilter(toks, &declCtx{quiet: true})
	specs, _ := v.([]filterSpec)
	if !ok || len(specs) == 0 {
		return nil, ok
	}
	return &Filters{specs}, true
}

// pixelNumbers returns toks with each number made that many pixels.
func pixelNumbers(toks []token) []token {
	toks = slices.Clone(toks)
	for i := range toks {
		if toks[i].typ == tNumber {
			toks[i].typ, toks[i].value = tDimension, "px"
		}
	}
	return toks
}

// List returns the entries of f, none for a nil one, for an element whose
// color is color.
func (f *Filters) List(u Units, color Color) []Filter {
	if f == nil {
		return nil
	}
	return computeFilters(u.lenCtx(), color, false, f.specs)
}

// ClipShape is a clip-path that names a basic shape, a reference box or
// both. It is immutable.
type ClipShape struct{ spec clipPathSpec }

// ParseClipShape parses the value of clip-path (CSS Masking 1, 5.1) when it
// names a basic shape, a reference box or both, and reports false for any
// other. attribute reads it as the presentation attribute, where a number
// stands for that many pixels (SVG 2, 4.2).
//
// # Corpus evidence
//
//   - probe, svg: Chromium 156 clips to the attribute
//     clip-path="polygon(0 0, 20 0, 20 20)" as to the declaration in px.
func ParseClipShape(value string, attribute bool) (*ClipShape, bool) {
	toks, _ := parseComponentValues(value, nil)
	toks = significant(toks)
	if attribute {
		for i := range toks {
			toks[i].children = pixelNumbers(toks[i].children)
		}
	}
	v, _ := parseClipPath(toks, &declCtx{quiet: true})
	c, ok := v.(clipPathSpec)
	if !ok || !c.boxed {
		return nil, false
	}
	return &ClipShape{c}, true
}

// Compute returns the computed value of c, view-box as border-box.
func (c *ClipShape) Compute(u Units) ClipPath { return c.spec.compute(u.lenCtx()) }

// ViewBox reports a reference box of view-box.
func (c *ClipShape) ViewBox() bool { return c.spec.view }

// WideKeyword reports a value that is a CSS-wide keyword (CSS Cascade 5, 7.3).
func WideKeyword(v string) bool {
	switch lower(v) {
	case "inherit", "initial", "unset", "revert", "revert-layer":
		return true
	}
	return false
}
