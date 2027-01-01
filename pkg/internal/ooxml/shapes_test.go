package ooxml

import (
	"context"
	"math"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestParseShapeStyle_Line(t *testing.T) {
	sp := spPrOf(t, `<a:ln w="25400" cap="rnd"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill><a:prstDash val="dash"/><a:miter/>`+
		`<a:headEnd type="oval" w="sm" len="lg"/><a:tailEnd type="arrow"/></a:ln>`)
	s := ParseShapeStyle(shape.NewDashes(nil), sp, nil, nil)
	if s.Line == nil || s.Line.R != 1 || s.LineWidth != 2 || s.Dash != "dash" || s.Cap != typeset.RoundCap || s.Join != typeset.MiterJoin {
		t.Fatalf("%+v", s)
	}
	if s.Head != (shape.Arrowhead{Kind: shape.ArrowOval, Width: shape.ArrowSmall, Length: shape.ArrowLarge}) || s.Tail != (shape.Arrowhead{Kind: shape.ArrowOpen}) {
		t.Errorf("arrowheads %+v %+v", s.Head, s.Tail)
	}
	// The line, its oval at the start and its open arrow at the end.
	if got := s.Paint(t.Context(), &shape.Geometry{Preset: "line"}, typeset.Rect{Width: 100}); len(got) != 3 {
		t.Errorf("%d fragments", len(got))
	}
}

// TestParseShapeStyle_LeastLine states that an outline narrower than the
// narrowest line Office prints, a zero width included, strokes at 0.14
// point, and that a wider one keeps its width.
func TestParseShapeStyle_LeastLine(t *testing.T) {
	for _, tc := range []struct {
		w    string
		want float64
	}{{"0", 0.14}, {"1", 0.14}, {"1270", 0.14}, {"2540", 0.2}, {"12700", 1}} {
		s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:ln w="`+tc.w+`"><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln>`), nil, nil)
		if math.Abs(s.LineWidth-tc.want) > 1e-9 {
			t.Errorf("w %s: width %v, want %v", tc.w, s.LineWidth, tc.want)
		}
		if got := s.Paint(t.Context(), &shape.Geometry{Preset: "rect"}, typeset.Rect{Width: 10, Height: 10}); len(got) == 0 {
			t.Errorf("w %s: nothing painted", tc.w)
		}
	}
}

// TestParseShapeStyle_CompoundLine checks that a shape's compound line
// (ECMA-376 Part 1, 20.1.2.2.24 ln cmpd) is read and painted as its
// bands, the two of a double line filled where a single line strokes.
func TestParseShapeStyle_CompoundLine(t *testing.T) {
	s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:ln w="76200" cmpd="dbl"><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln>`), nil, nil)
	if s.Compound != shape.CompoundDouble {
		t.Fatalf("compound %v, want dbl", s.Compound)
	}
	got := s.Paint(t.Context(), nil, typeset.Rect{Width: 100, Height: 50})
	if len(got) != 2 {
		t.Fatalf("%d fragments, want the two bands", len(got))
	}
	for _, f := range got {
		if p, ok := f.(*typeset.Path); !ok || p.Fill == nil || p.Stroke != nil {
			t.Errorf("fragment %+v, want a filled band", f)
		}
	}
}

// TestParseShapeStyle_ThemeLine locks ECMA-376 Part 1, 20.1.4.2.19 lnRef:
// each line property the shape's spPr leaves unset comes from the theme
// line style the reference's idx names, its fill painted with phClr
// standing for the reference's colour.
func TestParseShapeStyle_ThemeLine(t *testing.T) {
	theme := ParseTheme(mustParse(t, `<a:theme `+effectNS+`><a:themeElements><a:clrScheme name="c"><a:accent1><a:srgbClr val="4F81BD"/></a:accent1></a:clrScheme>`+
		`<a:fmtScheme name="f"><a:lnStyleLst>`+
		`<a:ln w="9525"><a:solidFill><a:schemeClr val="phClr"><a:shade val="50000"/></a:schemeClr></a:solidFill></a:ln>`+
		`<a:ln w="25400" cap="sq"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill><a:prstDash val="dash"/><a:miter lim="800000"/></a:ln>`+
		`<a:ln w="38100"><a:noFill/></a:ln>`+
		`</a:lnStyleLst></a:fmtScheme></a:themeElements></a:theme>`))
	style := func(idx string) *Element {
		return mustParse(t, `<wps:style `+effectNS+` xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><a:lnRef idx="`+idx+`"><a:srgbClr val="FF0000"/></a:lnRef></wps:style>`)
	}
	s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, ``), style("2"), theme)
	if s.Line == nil || *s.Line != (css.Color{R: 1, A: 1}) || s.LineWidth != 2 || s.Cap != typeset.SquareCap || s.Join != typeset.MiterJoin || s.Dash != "dash" {
		t.Errorf("idx 2: %+v, want the theme's 2-point square-capped mitred dash in the reference's red", s)
	}
	s = ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:ln w="12700"><a:round/><a:prstDash val="solid"/></a:ln>`), style("2"), theme)
	if s.LineWidth != 1 || s.Join != typeset.RoundJoin || s.Dash != "" || s.Cap != typeset.SquareCap {
		t.Errorf("own width, join and dash: %+v, want 1 point, round, solid, the theme's cap", s)
	}
	s = ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, ``), style("1"), theme)
	if s.Line == nil || s.LineWidth != 0.75 || s.Line.G != 0 || s.Line.R <= 0 || s.Line.R >= 1 {
		t.Errorf("idx 1: %+v, want the reference's red shaded by the theme line", s.Line)
	}
	if s = ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, ``), style("3"), theme); s.Line != nil {
		t.Errorf("idx 3: %+v, want no line: the theme line has none", s.Line)
	}
	if s = ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, ``), style("4"), theme); s.Line == nil || s.LineWidth != 0.75 || s.Join != typeset.RoundJoin {
		t.Errorf("idx past the list: %+v, want the reference's colour at 0.75 point, round", s)
	}
}

// TestParseShapeStyle_ThemeFill locks ECMA-376 Part 1, 20.1.4.2.10
// fillRef: a shape whose spPr sets no fill takes the theme fill style the
// reference's idx names, solid or gradient, phClr standing for the
// reference's colour, and the reference's colour for any other.
func TestParseShapeStyle_ThemeFill(t *testing.T) {
	theme := ParseTheme(mustParse(t, `<a:theme `+effectNS+`><a:themeElements><a:clrScheme name="c"><a:accent1><a:srgbClr val="4F81BD"/></a:accent1></a:clrScheme>`+
		`<a:fmtScheme name="f"><a:fillStyleLst>`+
		`<a:solidFill><a:schemeClr val="phClr"><a:shade val="50000"/></a:schemeClr></a:solidFill>`+
		`<a:gradFill><a:gsLst><a:gs pos="0"><a:schemeClr val="phClr"/></a:gs><a:gs pos="100000"><a:srgbClr val="FFFFFF"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill>`+
		`<a:pattFill prst="pct5"/>`+
		`</a:fillStyleLst></a:fmtScheme></a:themeElements></a:theme>`))
	style := func(idx string) *Element {
		return mustParse(t, `<wps:style `+effectNS+` xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><a:fillRef idx="`+idx+`"><a:srgbClr val="FF0000"/></a:fillRef></wps:style>`)
	}
	if s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, ``), style("1"), theme); s.Fill == nil || s.Fill.G != 0 || s.Fill.R <= 0 || s.Fill.R >= 1 || s.Gradient != nil {
		t.Errorf("idx 1: %+v, want the reference's red shaded by the theme fill", s.Fill)
	}
	s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, ``), style("2"), theme)
	if g := s.Gradient; g == nil || len(g.Stops) < 2 || g.Stops[0].Color != (typeset.Color{R: 1, A: 1}) || g.Angle != 90 {
		t.Errorf("idx 2: %+v, want the theme's gradient from the reference's red", s.Gradient)
	}
	for _, idx := range []string{"3", "4"} {
		if s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, ``), style(idx), theme); s.Fill == nil || *s.Fill != (css.Color{R: 1, A: 1}) || s.Gradient != nil {
			t.Errorf("idx %s: %+v, want the reference's red", idx, s.Fill)
		}
	}
	if s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>`), style("2"), theme); s.Gradient != nil || s.Fill == nil || s.Fill.G != 1 {
		t.Errorf("own fill: %+v, want its green", s.Fill)
	}
}

func TestParseShapeStyle_CustomDash(t *testing.T) {
	tests := []struct {
		name, ds string
		want     []float64
	}{
		{"pairs in line widths", `<a:ds d="800000" sp="300000"/><a:ds d="100000" sp="300000"/>`, []float64{16, 6, 2, 6}},
		{"all zero is solid", `<a:ds d="0" sp="0"/>`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sp := spPrOf(t, `<a:ln w="25400"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill><a:custDash>`+tt.ds+`</a:custDash></a:ln>`)
			s := ParseShapeStyle(shape.NewDashes(nil), sp, nil, nil)
			got, _ := s.dash()
			if len(got) != len(tt.want) {
				t.Fatalf("dash %v, want %v", got, tt.want)
			}
			for i := range got {
				if math.Abs(got[i]-tt.want[i]) > 1e-9 {
					t.Errorf("dash %v, want %v", got, tt.want)
				}
			}
		})
	}
}

// TestOfficeDash locks how Office strokes a dashed line under its cap
// (ECMA-376 Part 1, 20.1.10.31 ST_LineCap, 20.1.10.48): a round cap takes
// one width from each dash and gives it to each gap, a square cap strokes
// the lengths with butt caps, a solid line keeps its cap.
func TestOfficeDash(t *testing.T) {
	tests := []struct {
		name    string
		dash    string
		width   float64
		cap     string
		want    []float64
		wantCap typeset.LineCap
	}{
		{"round sysDash", "sysDash", 2.5, "rnd", []float64{5, 5}, typeset.RoundCap},
		{"round dot", "dot", 4, "rnd", []float64{0, 16}, typeset.RoundCap},
		{"square lgDashDot", "lgDashDot", 3.5, "sq", []float64{28, 10.5, 3.5, 10.5}, typeset.ButtCap},
		{"flat dash", "dash", 2, "flat", []float64{8, 6}, typeset.ButtCap},
		{"square solid", "solid", 3.5, "sq", nil, typeset.SquareCap},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:ln w="`+strconv.Itoa(int(tt.width*12700))+`" cap="`+tt.cap+`"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:prstDash val="`+tt.dash+`"/></a:ln>`), nil, nil)
			got, c := s.dash()
			if c != tt.wantCap || len(got) != len(tt.want) {
				t.Fatalf("dash %v cap %v, want %v cap %v", got, c, tt.want, tt.wantCap)
			}
			for i := range got {
				if math.Abs(got[i]-tt.want[i]) > 1e-9 {
					t.Errorf("dash %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestParseShapeStyle_Gradient(t *testing.T) {
	sp := spPrOf(t, `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill>`)
	s := ParseShapeStyle(shape.NewDashes(nil), sp, nil, nil)
	if s.Gradient == nil || len(s.Gradient.Stops) < 3 || s.Gradient.Stops[0].Color.R != 1 || s.Gradient.Stops[len(s.Gradient.Stops)-1].Color.B != 1 || s.Gradient.Angle != 90 || s.Fill == nil || s.Fill.R != 1 {
		t.Fatalf("%+v", s.Gradient)
	}
	frags := s.Paint(t.Context(), nil, typeset.Rect{Width: 10, Height: 10})
	if p, ok := frags[0].(*typeset.Path); !ok || p.Fill.Shading == nil {
		t.Errorf("%+v", frags)
	}
	radial := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:gradFill><a:gsLst><a:gs pos="50000"><a:srgbClr val="00FF00"/></a:gs></a:gsLst><a:path path="circle"/></a:gradFill>`), nil, nil)
	if radial.Gradient == nil || !radial.Gradient.Radial || math.Abs(radial.Gradient.Stops[0].Offset-0.5) > 1e-9 {
		t.Errorf("%+v", radial.Gradient)
	}
}

// TestGradientScaled checks that lin scaled, false when absent, reaches the
// paint of a shape and of a chart, where it turns the gradient's direction
// with the box.
func TestGradientScaled(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		attrs string
		want  float64 // the axis's direction over a box of 200 by 100, in degrees
	}{
		{``, 45},
		{` scaled="0"`, 45},
		{` scaled="1"`, math.Atan(2) * 180 / math.Pi},
	} {
		props := `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst><a:lin ang="2700000"` + tc.attrs + `/></a:gradFill>`
		box := typeset.Rect{Width: 200, Height: 100}
		style := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, props), nil, nil)
		c := readChart(t, chartXML("", "", `<c:barChart><c:barDir val="col"/>`+ser(0, "A", `<c:spPr>`+props+`</c:spPr>`, "1")+`</c:barChart>`), false)
		for name, frags := range map[string][]typeset.Fragment{
			"shape": style.Paint(t.Context(), nil, box),
			"chart": shape.Fill(typeset.RectOps(box), box, *c.Groups[0].Series[0].Fill.Shape),
		} {
			sh := frags[0].(*typeset.Path).Fill.Shading
			if got := math.Atan2(sh.To.Y-sh.From.Y, sh.To.X-sh.From.X) * 180 / math.Pi; math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("%s, lin%s: a direction of %v degrees, want %v", name, tc.attrs, got, tc.want)
			}
		}
	}
}

// TestShapeStylePaint_Shades checks a 3D-looking preset's darkened face.
func TestShapeStylePaint_Shades(t *testing.T) {
	s := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:solidFill><a:srgbClr val="808080"/></a:solidFill><a:ln><a:noFill/></a:ln>`), nil, nil)
	frags := s.Paint(t.Context(), &shape.Geometry{Preset: "cube"}, typeset.Rect{Width: 100, Height: 100})
	var colors []float64
	for _, f := range frags {
		if p, ok := f.(*typeset.Path); ok && p.Fill != nil {
			colors = append(colors, p.Fill.Color.R)
		}
	}
	if len(colors) < 3 || colors[0] == colors[1] {
		t.Errorf("cube faces %v", colors)
	}
}

func TestVMLPreset(t *testing.T) {
	for spt, want := range map[int]string{1: "rect", 2: "roundRect", 3: "ellipse", 5: "triangle", 13: "rightArrow", 20: "line", 202: "rect", 187: "star4"} {
		if got, ok := VMLPreset(spt); !ok || got != want {
			t.Errorf("spt %d: %q, want %q", spt, got, want)
		}
	}
	for spt, p := range vmlPresets {
		if !shape.Known(&shape.Geometry{Preset: p}) || p == "" {
			t.Errorf("spt %d maps onto %q, which the engine does not draw", spt, p)
		}
	}
	for _, spt := range []int{136, 24} {
		if _, ok := VMLPreset(spt); ok {
			t.Errorf("WordArt type %d has a preset", spt)
		}
	}
	if _, ok := VMLPreset(14); ok {
		t.Error("the thick arrow has a preset")
	}
}

// TestParseShapeStyle_HSLAndLinearRGB checks the hslClr and scrgbClr
// colour choices of a shape's fill (ECMA-376 Part 1, 20.1.2.3.13 and
// 20.1.2.3.30).
//
// # Corpus evidence
//
//   - litho/docx shapes-fills-lines: Word fills the hslClr hue 120, sat
//     100%, lum 50% rounded rectangle pure green.
func TestParseShapeStyle_HSLAndLinearRGB(t *testing.T) {
	hsl := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:solidFill><a:hslClr hue="7200000" sat="100000" lum="50000"/></a:solidFill>`), nil, nil)
	if hsl.Fill == nil || hsl.Fill.R != 0 || hsl.Fill.G != 1 || hsl.Fill.B != 0 {
		t.Errorf("hslClr fill %+v, want green", hsl.Fill)
	}
	lin := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:solidFill><a:scrgbClr r="100000" g="0" b="0"><a:lumMod val="50000"/></a:scrgbClr></a:solidFill>`), nil, nil)
	// Half its lightness is 127.5 levels, which Office holds as 127.
	if lin.Fill == nil || lin.Fill.R != 127.0/255 || lin.Fill.G != 0 {
		t.Errorf("scrgbClr fill %+v, want red at half its lightness, 127 levels", lin.Fill)
	}
}

// TestParseShapeStyle_PatternPictureLineGradient checks a pattern fill, a
// picture fill and a gradient line (20.1.8.47 pattFill, 20.1.8.14
// blipFill, 20.1.2.2.24 ln).
func TestParseShapeStyle_PatternPictureLineGradient(t *testing.T) {
	patt := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:pattFill prst="smCheck"><a:fgClr><a:srgbClr val="C00000"/></a:fgClr><a:bgClr><a:srgbClr val="FFFFFF"/></a:bgClr></a:pattFill>`), nil, nil)
	if p := patt.paint(); p.Kind != shape.PaintPattern || p.Pattern != "smCheck" || p.Background.G != 1 || p.Color.G != 0 {
		t.Errorf("pattern paint %+v", p)
	}
	tile := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:blipFill><a:blip r:embed="rId6" xmlns:r="`+NSR+`"/><a:tile sx="50000" sy="100000"/></a:blipFill>`), nil, nil)
	if tile.Blip == nil || tile.Blip.Embed != "rId6" || !tile.Blip.Tile || tile.Blip.ScaleX != 0.5 || tile.Blip.ScaleY != 1 {
		t.Fatalf("blip %+v", tile.Blip)
	}
	if p := tile.paint(); p.Kind != shape.PaintNone {
		t.Errorf("an unresolved picture paints %v", p.Kind)
	}
	tile.Blip.Picture, tile.Blip.Width, tile.Blip.Height = &typeset.ImageSource{}, 12, 12
	if p := tile.paint(); p.Kind != shape.PaintPicture || p.TileWidth != 6 || p.TileHeight != 12 {
		t.Errorf("tile paint %+v", p)
	}
	line := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:noFill/><a:ln w="76200"><a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst><a:lin ang="0"/></a:gradFill></a:ln>`), nil, nil)
	frags := line.Paint(t.Context(), &shape.Geometry{Preset: "ellipse"}, typeset.Rect{Width: 280, Height: 64})
	if p, ok := frags[0].(*typeset.Path); len(frags) != 1 || !ok || p.Fill == nil || p.Fill.Shading == nil {
		t.Errorf("gradient line drew %+v", frags)
	}
	corner := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FFC000"/></a:gs></a:gsLst><a:path path="rect"><a:fillToRect l="100000" b="100000"/></a:path></a:gradFill>`), nil, nil)
	if corner.Gradient == nil || corner.Gradient.Off != [2]float64{1, -1} {
		t.Errorf("a path rect gradient from its top right corner: %+v", corner.Gradient)
	}
	rect := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FFC000"/></a:gs></a:gsLst><a:path path="rect"/></a:gradFill>`), nil, nil)
	if rect.Gradient == nil || !rect.Gradient.Rect || rect.Gradient.Radial {
		t.Errorf("path rect %+v", rect.Gradient)
	}
}

// TestParseShapeStyle_PictureFillRect draws a stretched picture fill into
// its fill rectangle, past the shape's box where its insets are negative,
// faded by its blip's alphaModFix (20.1.8.30 fillRect, 20.1.8.4).
func TestParseShapeStyle_PictureFillRect(t *testing.T) {
	ss := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:blipFill><a:blip r:embed="rId6" xmlns:r="`+NSR+`"><a:alphaModFix amt="70000"/></a:blip><a:stretch><a:fillRect l="-20000" t="-10000" r="-20000" b="-10000"/></a:stretch></a:blipFill>`), nil, nil)
	ss.Blip.Picture = &typeset.ImageSource{}
	frags := ss.Paint(t.Context(), &shape.Geometry{Preset: "ellipse"}, typeset.Rect{Width: 100, Height: 200})
	if len(frags) != 1 {
		t.Fatalf("%d fragments", len(frags))
	}
	g, ok := frags[0].(*typeset.Group)
	if !ok || math.Abs(g.Opacity-0.7) > 1e-9 || len(g.Content) != 1 {
		t.Fatalf("picture fill %+v, want one picture at opacity 0.7", frags[0])
	}
	img, ok := g.Content[0].(*typeset.Image)
	want := typeset.Rect{X: -20, Y: -20, Width: 140, Height: 240}
	if !ok || math.Abs(img.Rect.X-want.X) > 1e-9 || math.Abs(img.Rect.Y-want.Y) > 1e-9 || math.Abs(img.Rect.Width-want.Width) > 1e-9 || math.Abs(img.Rect.Height-want.Height) > 1e-9 {
		t.Errorf("picture at %+v, want %+v", g.Content[0], want)
	}
	gone := ParseShapeStyle(shape.NewDashes(nil), spPrOf(t, `<a:blipFill><a:blip r:embed="rId6" xmlns:r="`+NSR+`"><a:alphaModFix amt="0"/></a:blip><a:stretch/></a:blipFill>`), nil, nil)
	gone.Blip.Picture = &typeset.ImageSource{}
	if frags := gone.Paint(t.Context(), nil, typeset.Rect{Width: 10, Height: 10}); len(frags) != 0 {
		t.Errorf("a fully faded picture paints %d fragments", len(frags))
	}
}

// TestShapeStylePaint_VectorPicture fills a shape with a vector picture as
// with a raster one (20.1.8.14 blipFill): over the fill rectangle, clipped
// to the shape, over the colour under it and faded; repeated at its size
// when it tiles, a pattern's cell when it takes many tiles, and larger when it
// would take more of them than a page shows.
func TestShapeStylePaint_VectorPicture(t *testing.T) {
	t.Parallel()
	var drawn []typeset.Rect
	pic := &layout.Picture{Width: 10, Height: 5, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		drawn = append(drawn, r)
		return []typeset.Fragment{&typeset.Path{}}
	}}
	box := typeset.Rect{X: 100, Width: 40, Height: 10}
	paint := func(b BlipFill) []typeset.Fragment {
		drawn = nil
		ss := ShapeStyle{Blip: &b}
		ss.SetPicture(t.Context(), pic)
		if b.Draw != nil {
			t.Error("the caller's fill was changed")
		}
		return ss.Paint(t.Context(), &shape.Geometry{Preset: "ellipse"}, box)
	}
	frags := paint(BlipFill{ScaleX: 1, ScaleY: 1, FillRect: [4]float64{0.25, 0, 0.25, 0}, Fade: 0.5, Under: css.Color{R: 1, A: 1}})
	if len(frags) != 2 || len(drawn) != 1 || drawn[0] != (typeset.Rect{X: 110, Width: 20, Height: 10}) {
		t.Fatalf("%d fragments, picture at %v, want the colour and the picture in its fill rectangle", len(frags), drawn)
	}
	if g, ok := frags[1].(*typeset.Group); !ok || g.Clip == nil || g.Opacity != 0.5 {
		t.Errorf("picture %#v, want it clipped at half its opacity", frags[1])
	}
	if paint(BlipFill{Tile: true, ScaleX: 1, ScaleY: 1}); len(drawn) != 8 || drawn[7] != (typeset.Rect{X: 130, Y: 5, Width: 10, Height: 5}) {
		t.Errorf("tiles %v, want eight", drawn)
	}
	if paint(BlipFill{Tile: true, ScaleX: 0.01, ScaleY: 0.01}); len(drawn) != 1 || drawn[0] != (typeset.Rect{Width: 0.1, Height: 0.05}) {
		t.Errorf("tiles %v, want one, the cell of a pattern", drawn)
	}
	if paint(BlipFill{Tile: true, ScaleX: 0.0001, ScaleY: 0.0001}); len(drawn) != 1 || drawn[0] != (typeset.Rect{Width: 0.032, Height: 0.016}) {
		t.Errorf("tiles %v, want one of 0.032 by 0.016 points, the cell of a pattern", drawn)
	}
	if frags := paint(BlipFill{ScaleX: 1, ScaleY: 1, Fade: 1}); len(frags) != 0 {
		t.Errorf("a picture faded whole paints %d fragments", len(frags))
	}
}
