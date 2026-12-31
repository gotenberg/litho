package svg

import (
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// move applies to st, whose declarations are decls, the steps the animations of
// its element take: over the declarations, from the computed value, own choosing
// those of the properties the element keeps for itself ([ofElement]) or the
// others (SVG Animations 2, 2.10; Web Animations 1, 5.3).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 animates a property from the value its style
//     attribute, its class and its parent give it, a CSS animation from the one
//     an animate element gives, and draws none of either over an important
//     declaration. From a fill of none or of a gradient to a color, an animate
//     element starts from black. A sum below zero of a length that takes none
//     changes nothing.
//   - probe, html: a copy a use element draws of an animated shape takes the
//     color, the opacity and the width the shape has where it stands, whatever
//     currentColor, inherit, a var() or a sum came to there, and reads a length
//     in em by its own font.
func (d *Document) move(st, parent *style, decls, steps []css.SVGDeclaration, own bool) {
	// texts are the values met of the properties [style.text] has no text of.
	texts := map[string]string{}
	// The lengths and the colors of the others are relative to the first ones.
	ranks := map[string]int{"font-family": 1, "font-size": 1, "color": 2}
	for _, rank := range [...]int{1, 2, 0} {
		var moved []string
		give := func() {
			for _, prop := range moved {
				if v, ok := texts[prop]; ok {
					st.given = append(st.given, st.givenBy(prop, v))
				}
			}
			moved = nil
		}
		for _, dc := range steps {
			if ranks[dc.Property] != rank || ofElement(dc) != own {
				continue
			}
			if len(dc.Value) > chargeStep {
				d.hold(int64(len(dc.Value)) * lengthCost)
			}
			if !dc.Attribute {
				give() // A CSS animation follows, which a copy runs itself.
			}
			if !st.step(dc, parent, decls, texts) {
				d.warn(warn.CSSUnsupported, warn.Approximated, "\""+dc.Property+"\" is animated in discrete steps: litho does not interpolate its values")
			}
			if rank == 1 {
				st.sizeFont()
			}
			if dc.Attribute && !slices.Contains(moved, dc.Property) {
				moved = append(moved, dc.Property)
			}
		}
		give()
	}
}

// givenBy returns the declaration the copies of the element take for the value
// v its animation elements give its property prop.
func (st *style) givenBy(prop, v string) css.SVGDeclaration {
	if kind := typed[prop]; kind == "color" || kind == "number" || strings.EqualFold(v, "inherit") {
		if text, ok := st.text(prop, false); ok {
			v = text
		}
	}
	return css.SVGDeclaration{Property: prop, Value: v, Weight: 1, Attribute: true, Geometry: css.SVGGeometry(st.node.Data, prop)}
}

// step applies to st the step dc of an animation. It reports false for one
// between two values it does not mix, though their property has values between
// them. A value that is not valid leaves st as it was.
func (st *style) step(dc css.SVGDeclaration, parent *style, decls []css.SVGDeclaration, texts map[string]string) bool {
	set := func(dc css.SVGDeclaration) {
		st.apply(dc, parent)
		if dc.Geometry {
			st.geometry = append(st.geometry, dc)
		}
		texts[dc.Property] = dc.Value
	}
	if dc.Under == 0 && dc.Weight == 1 {
		set(dc)
		return true
	}
	// A sum may take less than nothing of a value that is never below it.
	toward, weight := dc, dc.Weight
	if v, below := belowZero(dc.Value); below {
		toward.Value, weight = v, -weight
	}
	values := *st.values
	to := &style{values: &values, node: st.node}
	if !to.apply(toward, parent) {
		return true
	}
	var under, value string
	var known, too bool
	if dc.Geometry {
		under, known = st.geometryText(dc.Property, geometryOf(st.node, st, dc.Property))
		value, too = st.geometryText(dc.Property, toward.Value)
	} else {
		under, known = st.text(dc.Property, dc.Attribute)
		value, too = to.text(dc.Property, dc.Attribute)
		if v, ok := parseCSSNumber(toward.Value); ok && strings.HasSuffix(dc.Property, "opacity") {
			value = number(v) // past 1, before the sum is taken
		}
	}
	if !known || !too {
		value, weight = dc.Value, dc.Weight
		if under, known = texts[dc.Property]; !known {
			for _, c := range slices.Backward(decls) {
				if c.Property == dc.Property {
					under = c.Value
					break
				}
			}
		}
	}
	// The mixed path data of a geometry are no path().
	mixed := css.SVGDeclaration{Property: dc.Property, Attribute: dc.Attribute || dc.Geometry, Geometry: dc.Geometry}
	var ok bool
	if mixed.Value, ok = css.MixValues(under, value, dc.Under, weight); !ok {
		_, a := parseLength(under)
		if _, b := parseLength(value); a && b {
			// A length and a percentage.
			ok, mixed.Value = true, "calc("+under+"*"+number(dc.Under)+" + "+value+"*"+number(weight)+")"
		}
	}
	switch {
	case ok:
		set(mixed)
	case dc.Weight >= 0.5:
		set(dc)
	}
	return ok || css.SVGStepped(dc.Property)
}

// belowZero returns the number or the length v without its minus sign, false
// for any other value.
func belowZero(v string) (string, bool) {
	rest, ok := strings.CutPrefix(v, "-")
	return rest, ok && rest != "" && (rest[0] == '.' || rest[0] >= '0' && rest[0] <= '9') && !strings.ContainsAny(rest, " ,")
}

func number(v float64) string { return strconv.FormatFloat(v, 'g', 12, 64) }

// text returns the text of the computed value of the property prop, whose
// colors and lengths are absolute, false for one this knows no number of. black
// takes a paint that is no color for black.
func (st *style) text(prop string, black bool) (string, bool) {
	paintText := func(p paint) (string, bool) {
		c := p.color
		switch {
		case p.kind == paintCurrent:
			c = st.color
		case p.kind != paintColor && !black:
			return "", false
		case p.kind != paintColor:
			c = typeset.Black
		}
		return "rgb(" + number(c.R*100) + "% " + number(c.G*100) + "% " + number(c.B*100) + "% / " + number(c.A*100) + "%)", true
	}
	switch prop {
	case "fill":
		return paintText(st.fill)
	case "stroke":
		return paintText(st.stroke)
	case "stop-color":
		return paintText(st.stopColor)
	case "flood-color":
		return paintText(st.floodColor)
	case "color":
		return paintText(paint{kind: paintColor, color: st.color})
	case "opacity":
		return number(st.opacity), true
	case "fill-opacity":
		return number(st.fillOpacity), true
	case "stroke-opacity":
		return number(st.strokeOpacity), true
	case "stop-opacity":
		return number(st.stopAlpha), true
	case "flood-opacity":
		return number(st.floodAlpha), true
	case "stroke-miterlimit":
		return number(st.miterLimit), true
	case "font-weight":
		return strconv.Itoa(st.weight), true
	case "font-size":
		return number(st.fontSize) + "px", true
	case "stroke-width":
		return st.lengthText(st.strokeWidth)
	case "stroke-dashoffset":
		return st.lengthText(st.dashOffset)
	case "letter-spacing":
		return st.lengthText(st.letterSpacing)
	case "word-spacing":
		return st.lengthText(st.wordSpacing)
	case "stroke-dasharray":
		out := make([]string, len(st.dashArray))
		for i, l := range st.dashArray {
			var ok bool
			if out[i], ok = st.lengthText(l); !ok {
				return "", false
			}
		}
		return strings.Join(out, " "), len(out) > 0
	}
	return "", false
}

// lengthText returns the text of l in pixels, or as the percentage it is, false
// for one that is both.
func (st *style) lengthText(l length) (string, bool) {
	switch {
	case l.u == unitPercent:
		return number(l.v) + "%", true
	case l.percent():
		return "", false
	}
	return number(l.resolve(st.lc(0, 0), axisX)) + "px", true
}

// geometryText is [style.text] of the value v of the geometry property prop:
// for d, its path data.
func (st *style) geometryText(prop, v string) (string, bool) {
	if prop == "d" {
		data, ok := pathProperty(v)
		if !ok {
			data = v
		}
		return data, true
	}
	if v == "" {
		return "0px", true
	}
	l, ok := parseCSSLength(v)
	if !ok {
		return "", false
	}
	return st.lengthText(l)
}
