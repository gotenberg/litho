package odf

import (
	"cmp"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
)

// ShapeFill and ShapeStroke are the fill and the line of a shape where no
// style, not even the document's default graphic style, sets a color: those
// of LibreOffice's drawing item pool.
var (
	ShapeFill   = Color{R: 0x72, G: 0x9f, B: 0xcf}
	ShapeStroke = Color{R: 0x34, G: 0x65, B: 0xa4}
)

// DrawStyles indexes the drawing styles of a document (ODF 1.3, Part 3,
// 16.42): the gradients, hatches, fill images, opacity gradients, markers
// and stroke dashes its graphic and drawing-page styles name through
// draw:fill-gradient-name, draw:fill-hatch-name, draw:fill-image-name,
// draw:opacity-name, draw:marker-start and -end and draw:stroke-dash. They
// are common styles of office:styles, keyed by draw:name; the first of a
// name wins. A DrawStyles is read-only once built and safe for concurrent
// reads.
type DrawStyles struct {
	// Gradients are the draw:gradient elements and Opacities the
	// draw:opacity ones, by draw:name.
	Gradients, Opacities map[string]*Gradient
	// FillImages are the draw:fill-image elements, by draw:name.
	FillImages map[string]*Element
	// Markers are the draw:marker elements, by draw:name.
	Markers map[string]*Marker
	// Dashes are the draw:stroke-dash elements, by draw:name.
	Dashes map[string]*StrokeDash

	// hatches are the draw:hatch elements, by draw:name ([DrawStyles.Hatch]).
	hatches map[string]*Hatch
	// arrays holds the arrays of Dashes ([DrawStyles.DashArray]).
	arrays *shape.Dashes
	legacy bool
}

// Gradient is a draw:gradient (ODF 1.3, Part 3, 16.42.1) or an opacity
// gradient, a draw:opacity (16.42.7), whose Fades then take the place of its
// colors.
type Gradient struct {
	// Style is draw:style (19.218): linear, axial, radial, ellipsoid,
	// square or rectangular; linear when absent.
	Style string
	// CX and CY are the centre of a radial, ellipsoid, square or
	// rectangular gradient as fractions of the area (19.129, 19.130), 0.5
	// when absent.
	CX, CY float64
	// Start and End are draw:start-color and draw:end-color (19.214,
	// 19.141), black and white when absent, already multiplied by
	// draw:start-intensity and draw:end-intensity (19.216, 19.143).
	Start, End Color
	// Fades are the opacities of an opacity gradient, two or more, nil for a
	// draw:gradient: LibreOffice's loext:opacity-stop children, or draw:start
	// and draw:end (19.212, 19.139), 1 and 0 when absent.
	Fades []FadeStop
	// Angle is draw:angle in degrees, counterclockwise, 0 drawing the
	// start colour at the top (19.112), read as [ParseAngle] reads it.
	Angle float64
	// Border is draw:border as a fraction (19.114): the part of the
	// gradient's length the start colour fills unblended.
	Border float64
	// Stops are LibreOffice's loext:gradient-stop children, a gradient of
	// more than two colours by svg:offset, nil when the gradient has
	// fewer than two; they replace Start and End when set.
	Stops []GradientStop

	paints gradientPaints
}

// GradientStop is one loext:gradient-stop of a multi-colour gradient.
type GradientStop struct {
	// Offset is svg:offset, from 0 to 1 along the gradient.
	Offset float64
	// Color is loext:color-value.
	Color Color
}

// FadeStop is the opacity of an opacity gradient at one place along it.
type FadeStop struct {
	// Offset is svg:offset and Opacity svg:stop-opacity, both from 0 to 1.
	Offset, Opacity float64
}

// Hatch is a draw:hatch (ODF 1.3, Part 3, 16.42.5).
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/sw_hatch.odt, ODF 1.3 written by
//     LibreOfficeDev 7.0, prints its hatch of draw:rotation 3150 at -45
//     degrees.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, an ODF 1.3 hatch of
//     draw:rotation 300 and no meta:generator prints at 30 degrees.
type Hatch struct {
	// Style is draw:style: single, double or triple (19.218).
	Style string
	// Color is draw:color (19.122); Distance draw:distance in points
	// (19.134); Rotation draw:rotation in degrees, counterclockwise
	// (19.209), read without a unit as tenths of a degree in every
	// document, as LibreOffice reads it.
	Color    Color
	Distance float64
	Rotation float64
}

// defaultHatch is the hatch of a fill that names none the document defines.
var defaultHatch = Hatch{Color: ShapeStroke, Distance: 0.02 * 72 / 2.54}

// Hatch returns the draw:hatch of that draw:name, LibreOffice's own for one the
// document does not define: level lines of its default blue, 0.02 cm apart.
//
// # Corpus evidence
//
//   - probe, odg, odp, odt, ods: a shape of draw:fill hatch without a
//     draw:fill-hatch-name prints it, and so does one that names a hatch no
//     style defines.
func (d *DrawStyles) Hatch(name string) *Hatch {
	if h := d.hatches[name]; h != nil {
		return h
	}
	return &defaultHatch
}

// Marker is a draw:marker (ODF 1.3, Part 3, 16.42.8): the outline of a
// line end ([DrawStyles.LineEnd]).
type Marker struct {
	// D is svg:d, the path data (19.530).
	D string
	// drawn is what D draws, read once.
	once  sync.Once
	drawn markerOutline
}

// StrokeDash is a draw:stroke-dash (ODF 1.3, Part 3, 16.42.9): Dots1 dots
// of Dots1Length, Dots2 dots of Dots2Length, each followed by Distance.
type StrokeDash struct {
	// Style is draw:style: rect or round (19.218), the dots' caps.
	Style string
	// Dots1 and Dots2 are the dot counts (draw:dots1 and draw:dots2).
	Dots1, Dots2 int
	// Dots1Length, Dots2Length and Distance are draw:dots1-length,
	// draw:dots2-length and draw:distance (19.134): lengths in points, or,
	// when Relative is set, fractions of the stroke width, which
	// LibreOffice reads every value as when one of them is a percentage.
	// A zero length draws a dot, or a gap, as long as the stroke is wide.
	Dots1Length, Dots2Length, Distance float64
	Relative                           bool
}

// maxDashDots bounds a stroke dash's dot counts: 10,000. Anti-DoS guard,
// not spec-mandated: each dot costs two entries of a dash array, and a dot
// and its gap take 1.5 points at least of an absolute dash
// ([smallestDash]), so as many run past the longest page.
const maxDashDots = 10_000

// NewDrawStyles indexes the drawing styles of p: those of the
// office:styles and office:automatic-styles of styles.xml, then of
// content.xml, where LibreOffice never writes any; a flat document's one
// tree is read once. mem charges the dash arrays of its stroke dashes
// ([DrawStyles.DashArray]).
func NewDrawStyles(mem *limits.Budget, p *Package) *DrawStyles {
	d := &DrawStyles{
		Gradients: map[string]*Gradient{}, Opacities: map[string]*Gradient{}, hatches: map[string]*Hatch{},
		FillImages: map[string]*Element{}, Markers: map[string]*Marker{}, Dashes: map[string]*StrokeDash{},
		arrays: shape.NewDashes(mem),
		legacy: LegacyAngles(p),
	}
	parts := []*Element{p.Styles, p.Content}
	if p.Flat {
		parts = parts[:1]
	}
	for _, part := range parts {
		for _, sec := range []string{"styles", "automatic-styles"} {
			d.add(Section(part, sec))
		}
	}
	return d
}

// add records the drawing styles of an office:styles or
// office:automatic-styles element.
func (d *DrawStyles) add(sec *Element) {
	if sec == nil {
		return
	}
	for _, el := range sec.Children {
		if el.Name.Space != NSDraw {
			continue
		}
		name := el.A(NSDraw, "name")
		if name == "" {
			continue
		}
		switch el.Name.Local {
		case "gradient":
			if d.Gradients[name] == nil {
				d.Gradients[name] = parseGradient(el, false, d.legacy)
			}
		case "opacity":
			if d.Opacities[name] == nil {
				d.Opacities[name] = parseGradient(el, true, d.legacy)
			}
		case "hatch":
			if d.hatches[name] == nil {
				h := &Hatch{Style: el.A(NSDraw, "style")}
				h.Color, _ = ParseColor(el.A(NSDraw, "color"))
				h.Distance, _ = Length(el.A(NSDraw, "distance"))
				h.Rotation, _ = ParseAngle(el.A(NSDraw, "rotation"), true)
				d.hatches[name] = h
			}
		case "fill-image":
			if d.FillImages[name] == nil {
				d.FillImages[name] = el
			}
		case "marker":
			if d.Markers[name] == nil {
				d.Markers[name] = &Marker{D: el.A(NSSVG, "d")}
			}
		case "stroke-dash":
			if d.Dashes[name] == nil {
				d.Dashes[name] = parseDash(el)
			}
		}
	}
}

// parseGradient reads a draw:gradient, or a draw:opacity when opacity is
// set.
func parseGradient(el *Element, opacity, legacy bool) *Gradient {
	g := &Gradient{Style: el.A(NSDraw, "style"), CX: 0.5, CY: 0.5, End: Color{255, 255, 255}}
	if g.Style == "" {
		g.Style = "linear"
	}
	if v, ok := Percent(el.A(NSDraw, "cx")); ok {
		g.CX = numeric.Unit(v)
	}
	if v, ok := Percent(el.A(NSDraw, "cy")); ok {
		g.CY = numeric.Unit(v)
	}
	if v, ok := ParseAngle(el.A(NSDraw, "angle"), legacy); ok {
		g.Angle = v
	}
	if v, ok := Percent(el.A(NSDraw, "border")); ok {
		g.Border = numeric.Unit(v)
	}
	if opacity {
		for _, s := range el.All(NSLOExt, "opacity-stop") {
			off, okOff := stopFraction(s.A(NSSVG, "offset"))
			v, ok := stopFraction(s.A(NSSVG, "stop-opacity"))
			if okOff && ok {
				g.Fades = append(g.Fades, FadeStop{Offset: off, Opacity: v})
			}
		}
		if len(g.Fades) >= 2 {
			return g
		}
		start, end := 1.0, 0.0
		if v, ok := Percent(el.A(NSDraw, "start")); ok {
			start = numeric.Unit(v)
		}
		if v, ok := Percent(el.A(NSDraw, "end")); ok {
			end = numeric.Unit(v)
		}
		g.Fades = []FadeStop{{Offset: 0, Opacity: start}, {Offset: 1, Opacity: end}}
		return g
	}
	if c, ok := ParseColor(el.A(NSDraw, "start-color")); ok {
		g.Start = c
	}
	if c, ok := ParseColor(el.A(NSDraw, "end-color")); ok {
		g.End = c
	}
	if v, ok := Percent(el.A(NSDraw, "start-intensity")); ok {
		g.Start = intensity(g.Start, v)
	}
	if v, ok := Percent(el.A(NSDraw, "end-intensity")); ok {
		g.End = intensity(g.End, v)
	}
	for _, s := range el.All(NSLOExt, "gradient-stop") {
		off, okOff := stopFraction(s.A(NSSVG, "offset"))
		c, ok := ParseColor(s.A(NSLOExt, "color-value"))
		if okOff && ok {
			g.Stops = append(g.Stops, GradientStop{Offset: off, Color: c})
		}
	}
	if len(g.Stops) < 2 {
		g.Stops = nil
	}
	return g
}

// stopFraction reads the number v of a gradient stop, brought into [0, 1],
// and whether it is one.
func stopFraction(v string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	return numeric.Unit(f), err == nil && !math.IsNaN(f)
}

// intensity scales a colour by an intensity in [0, 1], as LibreOffice
// draws draw:start-intensity and draw:end-intensity: towards black.
func intensity(c Color, v float64) Color {
	v = numeric.Unit(v)
	f := func(x uint8) uint8 { return uint8(math.Round(float64(x) * v)) }
	return Color{R: f(c.R), G: f(c.G), B: f(c.B)}
}

// parseDash reads a draw:stroke-dash.
func parseDash(el *Element) *StrokeDash {
	s := &StrokeDash{Style: el.A(NSDraw, "style")}
	count := func(local string) int {
		n, err := intconv.Atoi(strings.TrimSpace(el.A(NSDraw, local)))
		if err != nil || n < 0 {
			return 0
		}
		return min(n, maxDashDots)
	}
	vals := [3]string{el.A(NSDraw, "dots1-length"), el.A(NSDraw, "dots2-length"), el.A(NSDraw, "distance")}
	for _, v := range vals {
		if strings.Contains(v, "%") {
			s.Relative = true
		}
	}
	var out [3]float64
	for i, v := range vals {
		if p, ok := Percent(v); ok {
			out[i] = max(p, 0)
		} else if l, ok := Length(v); ok {
			out[i] = max(l, 0)
		}
	}
	s.Dots1, s.Dots2 = count("dots1"), count("dots2")
	s.Dots1Length, s.Dots2Length, s.Distance = out[0], out[1], out[2]
	return s
}

// maxAngle bounds an angle read, in its unit: 1e9. Anti-DoS guard, not
// spec-mandated: past it the remainder of a turn loses its precision.
const maxAngle = 1e9

// ParseAngle parses an ODF angle (ODF 1.3, Part 3, 18.3.1, angle): a
// number with deg, grad or rad, or a number without a unit in degrees, as
// degrees in [0, 360), and whether it parsed. legacy reads a number
// without a unit as tenths of a degree instead, as LibreOffice reads the
// draw:angle of a gradient of a document [LegacyAngles] reports and the
// draw:rotation of every hatch.
func ParseAngle(s string, legacy bool) (float64, bool) {
	s = strings.TrimSpace(s)
	scale := 1.0
	if legacy {
		scale = 0.1
	}
	for _, u := range []struct {
		suffix string
		f      float64
	}{{"deg", 1}, {"grad", 0.9}, {"rad", 180 / math.Pi}} {
		if v, ok := strings.CutSuffix(s, u.suffix); ok {
			s, scale = strings.TrimSpace(v), u.f
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > maxAngle {
		return 0, false
	}
	v = math.Mod(v*scale, 360)
	if v < 0 {
		v += 360
	}
	return v, true
}

// LegacyAngles reports a document whose unitless gradient angles are
// tenths of a degree: one of ODF 1.0 or 1.1 (office:version
// below 1.2), or of ODF 1.2 written by OpenOffice.org, Apache OpenOffice
// or LibreOffice before 7.0, which wrote them so (LibreOffice's
// tdf#89475 detection in xmloff's gradient import), a development build
// naming itself LibreOfficeDev. ODF 1.2 and later read them as degrees.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf127379.odp, written by LibreOfficeDev/6.4,
//     prints its gradients of draw:angle 300 turned 30 degrees.
func LegacyAngles(p *Package) bool {
	root := p.Content
	if root == nil {
		root = p.Styles
	}
	ver := strings.TrimSpace(root.A(NSOffice, "version"))
	switch {
	case ver == "", ver == "1.0", ver == "1.1":
		return true
	case ver != "1.2":
		return false
	}
	gen := strings.TrimSpace(Section(p.Meta, "meta").Child(NSMeta, "generator").TextContent())
	switch {
	case strings.HasPrefix(gen, "OpenOffice"), strings.HasPrefix(gen, "Apache_OpenOffice"), strings.HasPrefix(gen, "StarOffice"):
		return true
	case strings.HasPrefix(gen, "LibreOffice/"), strings.HasPrefix(gen, "LibreOfficeDev/"):
		_, ver, _ := strings.Cut(gen, "/")
		major, _, _ := strings.Cut(ver, ".")
		n, err := intconv.Atoi(major)
		return err == nil && n < 7
	}
	return false
}

// AbsoluteStartEnd reports a package whose fo:text-align start and end
// mean left and right whatever the paragraph's writing mode: one that
// LibreOffice before 26.2 or OpenOffice.org wrote, as its meta:generator
// says, which LibreOffice reads so since those programs wrote left and
// right as start and end. Any other producer's start and end, LibreOffice
// 26.2's and later's included, follow the writing mode (ODF 1.3, Part 3,
// 20.216; XSL 1.0, 7.16.9): start is the right edge of a right-to-left
// paragraph. Writer and Impress read them alike.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, right-to-left
//     paragraphs aligned start print at the left margin and those aligned
//     end at the right one under the generators LibreOffice 6.4, 7.0,
//     7.1, 7.6 and 24.8, LibreOfficeDev 7.0 and OpenOffice.org 3.3; at
//     the right and left margins under none, Apache OpenOffice 4.1 and
//     MicrosoftOffice 16.0.
//   - libreoffice/odt: odfexport/tdf131812.odt, written by LibreOfficeDev
//     7.0, prints its right-to-left paragraph aligned end at the right
//     margin.
//   - probe, odt and odp: through gotenberg/gotenberg:9.4.1, right-to-left
//     paragraphs aligned start print at the left under the generators
//     LibreOffice 7.4 to 25.8 and at the right under LibreOffice 26.2 and
//     26.8, in a text document and in a presentation's frame alike.
//   - libreoffice/odp: sd/para-align-start-end.fodp, written by
//     LibreOfficeDev 26.8, prints its right-to-left paragraph aligned start
//     at the right; sd/tdf128985.odp, by LibreOfficeDev 7.2, at the left.
func AbsoluteStartEnd(p *Package) bool {
	gen := strings.TrimSpace(Section(p.Meta, "meta").Child(NSMeta, "generator").TextContent())
	if strings.HasPrefix(gen, "OpenOffice.org") {
		return true
	}
	for _, pre := range []string{"LibreOffice/", "LibreOfficeDev/"} {
		if v, ok := strings.CutPrefix(gen, pre); ok {
			major, rest, _ := strings.Cut(v, ".")
			mj, err1 := intconv.Atoi(major)
			mn, err2 := intconv.Atoi(leadingDigits(rest))
			// A version that does not read is taken for an older one.
			return err1 != nil || err2 != nil || mj < 26 || mj == 26 && mn < 2
		}
	}
	return strings.HasPrefix(gen, "LibreOffice")
}

// maxViewBox bounds a number of an svg:viewBox read: 1e12. Anti-DoS
// guard, not spec-mandated: a coordinate space of real drawings spans a
// few hundred thousand units, and a bounded value keeps the scale finite.
const maxViewBox = 1e12

// smallestDash is the shortest dash, dot or gap LibreOffice draws of an
// absolute stroke dash, and the width it takes a hairline's to be: 26.95
// hundredths of a millimetre (svx's SMALLEST_DASH_WIDTH), 0.764 points.
const smallestDash = 0.2695 * 72 / 25.4

// DashArray returns the dash pattern of the stroke dash called name (ODF 1.3,
// Part 3, 20.168 draw:stroke-dash) for a stroke width in points, dash then
// gap, repeated, as LibreOffice draws it (svx's XDash::CreateDotDashArray):
// the Dots1 dots, each followed by the distance, then the Dots2 dots. A
// relative length is a fraction of the width, a zero one the width itself; an
// absolute length is at least [smallestDash], a zero one at least the width; a
// hairline counts as [smallestDash] wide. It is nil without such a dash, or
// for one that draws no dot. The lines of one dash and one width share the
// array ([shape.Dashes]).
func (d *DrawStyles) DashArray(name string, width float64) []float64 {
	s := d.Dashes[name]
	if s == nil {
		return nil
	}
	if width <= 0 {
		width = smallestDash
	}
	resolve := func(v float64) float64 {
		switch {
		case s.Relative && v > 0:
			return v * width
		case s.Relative, v == 0:
			return max(v, width)
		}
		return max(v, smallestDash)
	}
	n := 2 * (s.Dots1 + s.Dots2) // fits int: each count is at most maxDashDots
	return d.arrays.Array(s, width, n, func(out []float64) []float64 {
		d1, d2, gap := resolve(s.Dots1Length), resolve(s.Dots2Length), resolve(s.Distance)
		for range s.Dots1 {
			out = append(out, d1, gap)
		}
		for range s.Dots2 {
			out = append(out, d2, gap)
		}
		return out
	})
}

// OwnWritingMode returns the style:writing-mode the paragraph properties of the
// automatic styles of chain, a shape's own ([Styles.Chain]), set, "" when they
// set none: LibreOffice takes it for that of the shape's text.
//
// # Corpus evidence
//
//   - probe, odg, odp, odt, ods: a rectangle, an ellipse, a polygon, a custom
//     shape and a text frame whose automatic style states tb-rl in its
//     paragraph properties print their text in vertical lines, under a
//     style:writing-mode of lr-tb and a loext:writing-mode of bt-lr in the
//     graphic ones too; a common style and a paragraph style that state it
//     print horizontal lines.
func OwnWritingMode(chain []*Style) string {
	mode := ""
	for _, st := range chain {
		if st.Auto {
			mode = cmp.Or(st.Props(ParagraphProps).Get("style:writing-mode"), mode)
		}
	}
	return mode
}

// ShapePadding returns pad, top, right, bottom and left, under the paddings
// (ODF 1.3, Part 3, 20.240) the graphic properties p state for the text of a
// drawing shape. The fo:padding shorthand states none of them.
//
// # Corpus evidence
//
//   - probe, odg, odp, ods, odt: a rectangle, an ellipse, a custom shape and
//     a dimension line of fo:padding alone, in their own style, its parent's
//     or the default one, print their text where they do without; a
//     fo:padding-left beside it moves the text. A Writer text frame reads
//     fo:padding.
func ShapePadding(p Props, pad [4]float64) [4]float64 {
	for i, side := range [4]string{"top", "right", "bottom", "left"} {
		if v, ok := Length(p.Get("fo:padding-" + side)); ok {
			pad[i] = max(v, 0)
		}
	}
	return pad
}

// ShapeWritingMode returns the writing mode of the text of a drawing shape or
// a text box of a spreadsheet or a text document, of the graphic properties p
// and the style chain ([Styles.Chain]); custom marks a custom shape. The own
// style of any shape sets lines of tb-rl; without a mode of its own, a custom
// shape turns its text a quarter turn for a bt-lr or a tb-rl90 of its graphic
// properties.
//
// # Corpus evidence
//
//   - probe, odt, ods: a custom shape of loext:writing-mode bt-lr and of
//     style:writing-mode tb-rl90 prints its text turned a quarter turn, and
//     level under an own style of lr-tb; a rectangle, an ellipse, a polygon
//     and a text box print it level. A tb-rl in the graphic properties alone
//     turns none of them.
func ShapeWritingMode(chain []*Style, p Props, custom bool) css.WritingMode {
	own := OwnWritingMode(chain)
	if own == "tb-rl" {
		return css.VerticalRL
	}
	if !custom || own != "" {
		return css.HorizontalTB
	}
	switch cmp.Or(p.Get("loext:writing-mode"), p.Get("style:writing-mode")) {
	case "bt-lr":
		return css.SidewaysLR
	case "tb-rl90":
		return css.SidewaysRL
	}
	return css.HorizontalTB
}
