package ooxml

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// lineDash is the source of the dash array of a line ([shape.Dashes.Array]):
// the element that states it, and whether the line has round caps, which
// change the array ([OfficeDash]).
type lineDash struct {
	el    *Element
	round bool
}

// LineDash returns the dash array in points that Word, Excel and PowerPoint
// stroke a line width wide with, under the cap c ([OfficeDash]), when el
// states its dash: an a:prstDash or an a:custDash (ECMA-376 Part 1, 20.1.8.48
// and 20.1.8.21), or a v:stroke whose dashstyle lists lengths (Part 4,
// 19.1.2.21). dashes makes it, one for the shapes that take el from the theme
// or from a shape type: don't change it.
func LineDash(dashes *shape.Dashes, el *Element, width float64, c typeset.LineCap) []float64 {
	source := lineDash{el, c == typeset.RoundCap}
	if el.Is(NSA, "prstDash") {
		preset, _ := OfficeDash(shape.PresetDash(attrOr(el, "val"), width), width, c)
		return dashes.Array(source, width, len(preset), func(out []float64) []float64 { return append(out, preset...) })
	}
	// Each ds holds two lengths. A length of a dashstyle takes two bytes with
	// the space after it, and an odd list repeats.
	n := max(2*len(el.Children), len(attrOr(el, "dashstyle"))+1)
	return dashes.Array(source, width, n, func(out []float64) []float64 {
		out, _ = OfficeDash(appendCustomDash(out, el, width), width, c)
		return out
	})
}

// appendCustomDash appends to out, which is empty, the dash and space lengths
// in points of the custom dash el ([LineDash]), which states them in line
// widths. An odd list of a dashstyle repeats, and a list with an entry that is
// no length holds none.
func appendCustomDash(out []float64, el *Element, width float64) []float64 {
	if style, ok := el.Attr("dashstyle"); ok {
		for l := range strings.FieldsSeq(strings.ToLower(style)) {
			v, ok := Measure(l, 1)
			if !ok || v < 0 {
				return nil
			}
			out = append(out, float64(v*width))
		}
		if len(out)%2 == 1 {
			out = append(out, out...)
		}
		return out
	}
	for _, ds := range el.Children {
		if !ds.Is(NSA, "ds") {
			continue
		}
		// 20.1.10.44 ST_PositivePercentage: thousandths of a percent of the
		// line width. Text that is no number reads as 0.
		d, _ := Int(attrOr(ds, "d"))
		sp, _ := Int(attrOr(ds, "sp"))
		out = append(out, float64(max(float64(d), 0)/100000*width), float64(max(float64(sp), 0)/100000*width))
	}
	return out
}
