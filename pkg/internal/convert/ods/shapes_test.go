package ods

import (
	"context"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestParseTransform(t *testing.T) {
	tests := []struct {
		in   string
		x, y float64
		ok   bool
	}{
		{"translate (1in 2in)", 72 + 10, 144, true},
		{"rotate (1.5707963267949) translate (1in 0in)", 72, -10, true},
		{"skewX (0.785398163397448)", 10, 0, true},
		{"scale (2) translate(1pt, 1pt)", 21, 1, true},
		{"matrix (1 0 0 1 1pt 2pt)", 11, 2, true},
		{"rotate", 10, 0, false},
		{"turn (1)", 10, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			m, ok := odf.ParseTransform(tc.in, odf.Length)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if !ok {
				return
			}
			x, y := m.ApplyXY(10, 0)
			if math.Abs(x-tc.x) > 1e-6 || math.Abs(y-tc.y) > 1e-6 {
				t.Errorf("(10, 0) maps to (%v, %v), want (%v, %v)", x, y, tc.x, tc.y)
			}
		})
	}
}

func FuzzParseTransform(f *testing.F) {
	f.Add("rotate (0.5) translate (1cm 2cm)")
	f.Add("skewX (0.1) rotate (")
	f.Fuzz(func(t *testing.T, s string) {
		odf.ParseTransform(s, odf.Length)
	})
}

// TestRead_Shapes locks how drawing shapes are read: placed from their
// anchor cell's corner, with LibreOffice's pool colours where no style
// sets one, under their transform; not drawn when their anchor row is
// hidden or when they lie wholly left of the sheet.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/hideColsShow.ods prints its custom shape 15 mm right of its
//     anchor column C, as its svg:x says; sc/LargeAnchorOffset.ods its
//     dimension line from its anchor column's left edge;
//     sc/legacycellanchoredrotatedhiddenshape.ods no shape, its anchor row
//     hidden; sc/formula-across-sheets.ods no line, both left of the
//     sheet's origin.
func TestRead_Shapes(t *testing.T) {
	f := flat{
		auto: `<style:style style:name="co1" style:family="table-column"><style:table-column-properties style:column-width="1in"/></style:style>` +
			`<style:style style:name="ro1" style:family="table-row"><style:table-row-properties style:row-height="0.5in"/></style:style>` +
			`<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:stroke="none"/></style:style>`,
		body: `<table:table table:name="S"><table:shapes>` +
			`<draw:rect draw:name="turned" svg:x="1in" svg:y="1in" svg:width="1in" svg:height="2in" draw:transform="rotate (1.5707963267949) translate (1in 3in)"/>` +
			`</table:shapes><table:table-column table:style-name="co1" table:number-columns-repeated="8"/>` +
			`<table:table-row table:style-name="ro1"><table:table-cell/><table:table-cell>` +
			`<draw:custom-shape draw:name="box" draw:style-name="gr1" svg:x="0.25in" svg:y="0.1in" svg:width="1in" svg:height="0.5in" table:end-cell-address="S.C2" table:end-x="0.25in" table:end-y="0.1in">` +
			`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:type="rectangle" draw:enhanced-path="M 0 0 L 21600 0 21600 21600 0 21600 Z N"/></draw:custom-shape>` +
			`<draw:measure draw:name="dim" svg:x1="0in" svg:y1="0in" svg:x2="1in" svg:y2="0in"/>` +
			`<draw:line draw:name="away" svg:x1="-5in" svg:y1="-5in" svg:x2="-3in" svg:y2="-5in"/>` +
			`</table:table-cell></table:table-row>` +
			`<table:table-row table:style-name="ro1" table:visibility="collapse"><table:table-cell><draw:ellipse draw:name="hidden" svg:x="0in" svg:y="0in" svg:width="1in" svg:height="1in"/></table:table-cell></table:table-row>` +
			`</table:table>`,
	}
	doc, _ := read(t, f.bytes())
	byName := map[string]int{}
	ds := doc.Sheets[0].Drawings
	for i, d := range ds {
		byName[d.Name] = i
		if !d.Unbounded || d.Picture == nil || d.Picture.Vector == nil {
			t.Errorf("%s = %+v", d.Name, d)
		}
	}
	if len(ds) != 3 {
		t.Fatalf("drawings %v, want turned, box and dim", byName)
	}
	// A quarter turn counterclockwise of a 1 by 2 inch box at (1in, 1in)
	// moved by (1in, 3in) covers x 2 to 4 inches, y 1 to 2, grown by half
	// the hairline.
	if d := ds[byName["turned"]]; !d.Absolute || !near(d.X, 143.75) || !near(d.Y, 71.75) || !near(d.Width, 144.5) || !near(d.Height, 72.5) {
		t.Errorf("turned = %+v", d)
	}
	if d := ds[byName["box"]]; d.Absolute || d.From.Row != 0 || d.From.Column != 1 || !near(d.From.DX, 18) || !near(d.From.DY, 7.2) ||
		d.To == nil || d.To.Column != 2 || d.To.Row != 1 {
		t.Errorf("box = %+v to %+v", d, d.To)
	}
	// The dimension line lies 0.8 cm above its points, its guides 2 mm
	// past it: a box an inch wide and 1 cm tall, grown by half the
	// hairline's half point.
	if d := ds[byName["dim"]]; d.Absolute || d.From.Column != 1 || !near(d.Width, 72.5) || !near(d.Height, 28.85) {
		t.Errorf("dim = %+v", d)
	}
	box := ds[byName["box"]]
	frags := box.Picture.Vector(context.Background(), typeset.Rect{Width: box.Width, Height: box.Height})
	fill := firstFill(frags)
	if fill == nil || !near(fill.Color.R, 0x72/255.0) || !near(fill.Color.B, 0xcf/255.0) {
		t.Errorf("box fill = %+v", fill)
	}
}

// firstFill returns the first fill of frags, nil when none.
func firstFill(frags []typeset.Fragment) *typeset.Fill {
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Group:
			if fl := firstFill(f.Content); fl != nil {
				return fl
			}
		case *typeset.Path:
			if f.Fill != nil {
				return f.Fill
			}
		}
	}
	return nil
}

// TestRead_ShapeGroupDepth checks that a shape inside a hundred draw:g groups
// is drawn.
func TestRead_ShapeGroupDepth(t *testing.T) {
	nested := func(groups int, name string) string {
		return strings.Repeat(`<draw:g>`, groups) +
			`<draw:rect draw:name="` + name + `" svg:x="0in" svg:y="0in" svg:width="1in" svg:height="1in"/>` +
			strings.Repeat(`</draw:g>`, groups)
	}
	body := `<table:table table:name="S"><table:shapes>` + nested(100, "deep") + `</table:shapes></table:table>`
	doc, w := read(t, flat{body: body}.bytes())
	ds := doc.Sheets[0].Drawings
	if len(ds) != 1 || ds[0].Name != "deep" {
		t.Errorf("drawings %+v, want the shape", ds)
	}
	if len(w) != 0 {
		t.Errorf("warnings %+v", w)
	}
}

// TestRead_RowsUnderDrawingsKeepTheirHeights locks the heights of the
// rows above and under a cell-anchored shape that no cell of the sheet
// holds a value in: they place the shape, as Calc places it.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf137044_CoverHiddenRows.ods prints its
//     rectangle, anchored 5 mm into the fourth row under three rows of
//     10 mm, 35 mm below the sheet's origin; sc/LargeAnchorOffset.ods and
//     sc/tdf137082_LTR_arrow_image.ods their shapes below rows of their
//     own height.
func TestRead_RowsUnderDrawingsKeepTheirHeights(t *testing.T) {
	f := flat{
		auto: `<style:style style:name="ro1" style:family="table-row"><style:table-row-properties style:row-height="10mm" style:use-optimal-row-height="false"/></style:style>` +
			`<style:style style:name="ro2" style:family="table-row"><style:table-row-properties style:row-height="30mm" style:use-optimal-row-height="false"/></style:style>`,
		body: `<table:table table:name="S">` +
			`<table:table-row table:style-name="ro1" table:number-rows-repeated="3"><table:table-cell/></table:table-row>` +
			`<table:table-row table:style-name="ro2"><table:table-cell>` +
			`<draw:custom-shape draw:name="box" svg:x="5mm" svg:y="5mm" svg:width="15mm" svg:height="110mm" table:end-cell-address="S.A7" table:end-x="20mm" table:end-y="25mm">` +
			`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:type="rectangle" draw:enhanced-path="M 0 0 L 21600 0 21600 21600 0 21600 Z N"/></draw:custom-shape>` +
			`</table:table-cell></table:table-row>` +
			`<table:table-row table:style-name="ro2" table:number-rows-repeated="1048572"><table:table-cell/></table:table-row>` +
			`</table:table>`,
	}
	doc, _ := read(t, f.bytes())
	sh := doc.Sheets[0]
	if len(sh.Drawings) != 1 {
		t.Fatalf("drawings %d, want 1", len(sh.Drawings))
	}
	heights := map[int]float64{}
	for _, r := range sh.Rows {
		heights[r.Index] = r.Height
	}
	for i := range 3 {
		if h, ok := heights[i]; !ok || !near(h, 28.35) {
			t.Errorf("row %d height %v (listed %v), want 28.35", i, h, ok)
		}
	}
	if !near(sh.DefaultRowHeight, 85.05) {
		t.Errorf("default row height %v, want 85.05", sh.DefaultRowHeight)
	}
}

// TestRead_StandardRowsUnderATallDefault locks a row of Calc's standard
// height above a drawing on a sheet whose last row element, and so its
// default row, is taller: the row keeps the standard height.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf115655_HideDetail.ods prints its picture,
//     anchored in a second row of 74.86 mm, below a first row of the
//     standard height.
func TestRead_StandardRowsUnderATallDefault(t *testing.T) {
	f := flat{
		auto: `<style:style style:name="ro2" style:family="table-row"><style:table-row-properties style:row-height="74.86mm" style:use-optimal-row-height="false"/></style:style>`,
		body: `<table:table table:name="S">` +
			`<table:table-row><table:table-cell/></table:table-row>` +
			`<table:table-row table:style-name="ro2"><table:table-cell>` +
			`<draw:custom-shape draw:name="box" svg:x="0mm" svg:y="0mm" svg:width="15mm" svg:height="15mm">` +
			`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:type="rectangle" draw:enhanced-path="M 0 0 L 21600 0 21600 21600 0 21600 Z N"/></draw:custom-shape>` +
			`</table:table-cell></table:table-row></table:table>`,
	}
	doc, _ := read(t, f.bytes())
	sh := doc.Sheets[0]
	if len(sh.Rows) == 0 || sh.Rows[0].Index != 0 || !near(sh.Rows[0].Height, defaultRowHeight) {
		t.Errorf("rows %+v, want row 0 at %v", sh.Rows, defaultRowHeight)
	}
}

// TestRead_ShapeBoxIsItsOutline locks the box a shape takes on the sheet:
// that of its outline's points, not of the turned box they are fitted to
// (see [outlinePoints]). A polyline of three points turned by -2.4939
// radians covers 44.9 mm across, its box 51.74 mm.
func TestRead_ShapeBoxIsItsOutline(t *testing.T) {
	f := flat{
		body: `<table:table table:name="S"><table:shapes>` +
			`<draw:polyline draw:name="P" svg:width="50.42mm" svg:height="19.11mm" draw:transform="rotate (-2.4939009681747) translate (145mm 25mm)" svg:viewBox="0 0 5043 1912" draw:points="0,0 5043,0 4184,1912"/>` +
			`</table:shapes><table:table-row><table:table-cell/></table:table-row></table:table>`,
	}
	doc, _ := read(t, f.bytes())
	d := doc.Sheets[0].Drawings
	if len(d) != 1 {
		t.Fatalf("%d drawings, want 1", len(d))
	}
	// Within a point: the box grows by half the line's width.
	mm := 72 / 25.4
	if math.Abs(d[0].Width-44.9*mm) > 1 || math.Abs(d[0].X-100.1*mm) > 1 {
		t.Errorf("box from x %.2f, %.2f wide; want %.2f, %.2f", d[0].X, d[0].Width, 100.1*mm, 44.9*mm)
	}
}

// TestRead_EllipsePart checks that a part of an ellipse takes its own bounds on
// the sheet.
func TestRead_EllipsePart(t *testing.T) {
	t.Parallel()
	doc, warnings := read(t, flat{
		auto: `<style:style style:name="s" style:family="graphic"><style:graphic-properties draw:stroke="none"/></style:style>`,
		body: `<table:table table:name="S"><table:shapes><draw:ellipse draw:style-name="s" svg:x="3cm" svg:y="1cm" svg:width="4cm" svg:height="2cm" draw:kind="section" draw:start-angle="0" draw:end-angle="90"/></table:shapes></table:table>`,
	}.bytes())
	d, cm := doc.Sheets[0].Drawings[0], 72/2.54
	if !near(d.X, 5*cm) || !near(d.Y, cm) || !near(d.Width, 2*cm) || !near(d.Height, cm) || len(warnings) != 0 {
		t.Errorf("box %g, %g, %g by %g, warnings %v; want the quarter's", d.X, d.Y, d.Width, d.Height, warnings)
	}
}

// TestRead_ShapeHatch draws a shape's hatch as 0.1-point lines
// draw:distance apart through its box's top-left corner, clipped to the
// shape, and paints the fill colour under them only for a solid hatch.
//
// # Corpus evidence
//
//   - probe, ods: through gotenberg/gotenberg:9.10.3, Calc draws the
//     horizontal hatch of draw:distance 0.5 cm of two rectangles 0.25 cm
//     apart in height 14.2 points apart from each one's top edge.
func TestRead_ShapeHatch(t *testing.T) {
	for _, solid := range []bool{false, true} {
		f := flat{
			styles: `<draw:hatch draw:name="H" draw:style="single" draw:color="#ff0000" draw:distance="0.5cm" draw:rotation="0"/>`,
			auto: `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:fill="hatch" draw:fill-hatch-name="H" draw:fill-color="#ffff00" draw:fill-hatch-solid="` +
				strconv.FormatBool(solid) + `" draw:stroke="none"/></style:style>`,
			body: `<table:table table:name="S"><table:shapes><draw:rect draw:name="r" draw:style-name="gr1" svg:x="2cm" svg:y="3cm" svg:width="3cm" svg:height="3cm"/></table:shapes></table:table>`,
		}
		doc, _ := read(t, f.bytes())
		ds := doc.Sheets[0].Drawings
		if len(ds) != 1 || ds[0].Picture == nil || ds[0].Picture.Vector == nil {
			t.Fatalf("drawings %+v", ds)
		}
		box := typeset.Rect{Width: ds[0].Width, Height: ds[0].Height}
		var ys []float64
		filled := false
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, fr := range fs {
				switch v := fr.(type) {
				case *typeset.Group:
					walk(v.Content)
				case *typeset.Path:
					if v.Fill != nil && v.Fill.Color.A > 0 {
						filled = true
					}
					if v.Stroke != nil && v.Stroke.Width == office.HatchLineWidth {
						for i := 0; i < len(v.Ops); i += 2 {
							ys = append(ys, v.Ops[i].P[0].Y)
						}
					}
				}
			}
		}
		walk(ds[0].Picture.Vector(context.Background(), box))
		if filled != solid {
			t.Errorf("solid %v: filled %v", solid, filled)
		}
		if len(ys) < 6 {
			t.Fatalf("solid %v: hatch lines at %v", solid, ys)
		}
		for i := 1; i < len(ys); i++ {
			if !near(ys[i]-ys[i-1], 0.5*72/2.54) {
				t.Fatalf("solid %v: lines at %v, want them 0.5 cm apart", solid, ys)
			}
		}
	}
}

// TestShapeGradient_Turned checks that the gradient of a turned shape runs down
// the sheet, over the bounds of the shape there.
func TestShapeGradient_Turned(t *testing.T) {
	f := flat{
		styles: `<draw:gradient draw:name="G" draw:style="linear" draw:start-color="#ff0000" draw:end-color="#0000ff"/>`,
		auto:   `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:fill="gradient" draw:fill-gradient-name="G" draw:stroke="none"/></style:style>`,
		body:   `<table:table table:name="S"><table:shapes><draw:rect draw:style-name="gr1" svg:width="100pt" svg:height="60pt" draw:transform="rotate (0.5) translate (100pt 100pt)"/></table:shapes></table:table>`,
	}
	doc, _ := read(t, f.bytes())
	d := doc.Sheets[0].Drawings[0]
	var sh *typeset.Shading
	m := typeset.Identity
	for fs := d.Picture.Vector(t.Context(), typeset.Rect{Width: d.Width, Height: d.Height}); sh == nil; {
		switch v := fs[0].(type) {
		case *typeset.Group:
			fs, m = v.Content, v.Transform.OrIdentity().Then(m)
		case *typeset.Path:
			sh = v.Fill.Shading
		}
	}
	from, to := m.Apply(sh.From), m.Apply(sh.To)
	if want := 100*math.Sin(0.5) + 60*math.Cos(0.5); !near(from.X, to.X) || !near(to.Y-from.Y, want) {
		t.Errorf("from %v to %v, want %g down the sheet", from, to, want)
	}
}

// TestShape_Deadline checks that a shape draws none of its outlines once the
// conversion is past its deadline.
func TestShape_Deadline(t *testing.T) {
	doc, _ := read(t, flat{body: `<table:table table:name="S"><table:shapes><draw:rect svg:width="100pt" svg:height="60pt"/></table:shapes></table:table>`}.bytes())
	d := doc.Sheets[0].Drawings[0]
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if frags := d.Picture.Vector(ctx, typeset.Rect{Width: d.Width, Height: d.Height}); firstFill(frags) != nil {
		t.Errorf("%+v", frags)
	}
}

// TestShapeHatch_Turned checks that the hatch of a turned shape keeps its angle
// on the sheet.
func TestShapeHatch_Turned(t *testing.T) {
	f := flat{
		styles: `<draw:hatch draw:name="H" draw:style="single" draw:color="#ff0000" draw:distance="0.5cm" draw:rotation="300"/>`,
		auto:   `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:fill="hatch" draw:fill-hatch-name="H" draw:stroke="none"/></style:style>`,
		body:   `<table:table table:name="S"><table:shapes><draw:rect draw:style-name="gr1" svg:width="3cm" svg:height="3cm" draw:transform="rotate (0.5) translate (4cm 4cm)"/></table:shapes></table:table>`,
	}
	doc, _ := read(t, f.bytes())
	d, lines := doc.Sheets[0].Drawings[0], 0
	var walk func([]typeset.Fragment, typeset.Matrix)
	walk = func(fs []typeset.Fragment, m typeset.Matrix) {
		for _, fr := range fs {
			switch v := fr.(type) {
			case *typeset.Group:
				walk(v.Content, v.Transform.Then(m))
			case *typeset.Path:
				if v.Stroke == nil || v.Stroke.Width != office.HatchLineWidth {
					continue
				}
				for i := 0; i < len(v.Ops); i += 2 {
					lines++
					p, q := m.Apply(v.Ops[i].P[0]), m.Apply(v.Ops[i+1].P[0])
					if got := math.Atan2(p.Y-q.Y, q.X-p.X) * 180 / math.Pi; !near(got, 30) {
						t.Fatalf("a line at %g degrees, want 30", got)
					}
				}
			}
		}
	}
	walk(d.Picture.Vector(context.Background(), typeset.Rect{Width: d.Width, Height: d.Height}), typeset.Identity)
	if lines < 5 {
		t.Errorf("%d lines", lines)
	}
}

// TestShapePaint_Faded checks that a draw:opacity-name fades the color, the
// gradient and the hatch of a shape.
func TestShapePaint_Faded(t *testing.T) {
	style := func(props string) flat {
		return flat{
			styles: `<draw:gradient draw:name="g" draw:style="linear" draw:start-color="#ff0000" draw:end-color="#0000ff"/>` +
				`<draw:hatch draw:name="h" draw:style="single" draw:color="#000000" draw:distance="0.1cm"/>` +
				`<draw:opacity draw:name="o" draw:style="linear" draw:start="0%" draw:end="100%"/>`,
			auto: `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:stroke="none" draw:opacity-name="o" ` + props + `/></style:style>`,
			body: `<table:table table:name="S"><table:shapes><draw:rect draw:style-name="gr1" svg:x="2cm" svg:y="3cm" svg:width="3cm" svg:height="3cm"/></table:shapes></table:table>`,
		}
	}
	for props, masked := range map[string]bool{
		`draw:fill="solid" draw:fill-color="#ff0000"`:      false,
		`draw:fill="gradient" draw:fill-gradient-name="g"`: true,
		`draw:fill="hatch" draw:fill-hatch-name="h"`:       true,
	} {
		f := style(props)
		doc, _ := read(t, f.bytes())
		d := doc.Sheets[0].Drawings[0]
		art := d.Picture.Vector(context.Background(), typeset.Rect{Width: d.Width, Height: d.Height})
		for {
			g, ok := art[0].(*typeset.Group)
			if !ok || g.Transparency != nil {
				break
			}
			art = g.Content
		}
		if masked {
			if g, ok := art[0].(*typeset.Group); !ok || g.Transparency.Mask == nil {
				t.Errorf("%s: %+v, want a masked group", props, art[0])
			}
			continue
		}
		if p, ok := art[0].(*typeset.Path); !ok || p.Fill.Shading == nil || p.Fill.Shading.Stops[0].Color != (typeset.Color{R: 1}) {
			t.Errorf("%s: %+v, want a gradient from transparent red", props, art[0])
		}
	}
}

// TestRead_Caption draws a draw:caption as a shape of the sheet, its box
// and its text, as Calc prints a callout.
func TestRead_Caption(t *testing.T) {
	f := flat{
		body: `<table:table table:name="S"><table:shapes>` +
			`<draw:caption svg:x="2cm" svg:y="1cm" svg:width="4cm" svg:height="1.5cm" draw:caption-point-x="-2cm" draw:caption-point-y="0.2cm"><text:p>Callout</text:p></draw:caption>` +
			`</table:shapes><table:table-row><table:table-cell/></table:table-row></table:table>`,
	}
	doc, _ := read(t, f.bytes())
	d := doc.Sheets[0].Drawings
	if len(d) != 1 {
		t.Fatalf("%d drawings, want 1", len(d))
	}
	if cm := 72 / 2.54; d[0].Width < 4*cm-1 {
		t.Errorf("caption %.2f wide, want at least its box's %.2f", d[0].Width, 4*cm)
	}
}

// TestShape_EndsReach checks that a drawing reaches as far as the ends of its
// line, whatever places it: here a triangle half an inch wide and an inch long,
// its center on the end of the line.
func TestShape_EndsReach(t *testing.T) {
	const polyline = `draw:points="0,0 0,100 100,100" svg:viewBox="0 0 100 100" svg:width="1in" svg:height="1in"`
	const turn = `draw:transform="rotate (-1.5707963) translate (2in 1in)"`
	for _, tt := range []struct {
		name, shape string
		cell        bool
		// want are the sides of the end's box on the sheet.
		want [4]float64
	}{
		{"line", `line svg:x1="2in" svg:y1="1in" svg:x2="3in" svg:y2="1in"`, false, [4]float64{180, 54, 252, 90}},
		{"line in a cell", `line svg:x1="2in" svg:y1="1in" svg:x2="3in" svg:y2="1in"`, true, [4]float64{180, 54, 252, 90}},
		{"polyline", `polyline svg:x="2in" svg:y="1in" ` + polyline, false, [4]float64{180, 126, 252, 162}},
		{"turned", `polyline ` + turn + ` ` + polyline, false, [4]float64{54, 108, 90, 180}},
		{"turned in cells", `polyline table:end-cell-address="S.A1" table:end-x="3in" table:end-y="2in" ` + turn + ` ` + polyline, true, [4]float64{54, 108, 90, 180}},
	} {
		shape := `<draw:` + tt.shape + ` draw:style-name="gr"/>`
		f := flat{
			styles: `<draw:marker draw:name="m" svg:viewBox="0 0 20 40" svg:d="M10 0L0 40H20z"/>`,
			auto:   `<style:style style:name="gr" style:family="graphic"><style:graphic-properties draw:marker-end="m" draw:marker-end-width="0.5in" draw:marker-end-center="true"/></style:style>`,
			body:   `<table:table table:name="S"><table:shapes>` + shape + `</table:shapes></table:table>`,
		}
		if tt.cell {
			f.body = `<table:table table:name="S"><table:table-row><table:table-cell>` + shape + `</table:table-cell></table:table-row></table:table>`
		}
		doc, warnings, err := Read(t.Context(), f.bytes(), testFonts(t), office.Options{})
		if err != nil || len(warnings) > 0 {
			t.Fatalf("%s: warnings %v, error %v", tt.name, warnings, err)
		}
		d := doc.Sheets[0].Drawings[0]
		if d.Reach == nil {
			t.Errorf("%s: the drawing reaches no further than its outline", tt.name)
			continue
		}
		box := typeset.Rect{X: d.X, Y: d.Y, Width: d.Width, Height: d.Height}
		if !d.Absolute {
			box.X, box.Y = d.From.DX, d.From.DY
		}
		r := d.Reach(t.Context(), box)
		got := r[len(r)-1]
		for i, v := range [4]float64{got.X, got.Y, got.X + got.Width, got.Y + got.Height} {
			if math.Abs(v-tt.want[i]) > 0.01 {
				t.Errorf("%s: the end fills %+v, want the sides %v", tt.name, got, tt.want)
				break
			}
		}
	}
}
