package xlsx

import (
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// diagramFiles returns the parts of a workbook whose sheet anchors a
// SmartArt frame of 200 by 75 points of the data model data, with the saved
// drawing and the layout definition given, "" for none.
func diagramFiles(data, drawing, layout string) map[string]string {
	const decl = `xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" xmlns:dsp="http://schemas.microsoft.com/office/drawing/2008/diagram" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"`
	const rels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	sh := testSheet{name: "S", xml: `<sheetData/><drawing r:id="rId1"/>`, rels: `<Relationship Id="rId1" Type="` + relDrawing + `" Target="../drawings/drawing1.xml"/>`}
	files := map[string]string{
		"xl/drawings/drawing1.xml": `<xdr:wsDr ` + decl + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="952500"/>` +
			`<xdr:graphicFrame><xdr:nvGraphicFramePr><xdr:cNvPr id="2" name="Diagram 1"/></xdr:nvGraphicFramePr><a:graphic><a:graphicData uri="` + uriDiagram + `"><dgm:relIds r:dm="rId1" r:lo="rId2" r:cs="rId4"/></a:graphicData></a:graphic></xdr:graphicFrame><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`,
		"xl/drawings/_rels/drawing1.xml.rels": rels + `<Relationship Id="rId1" Type="d" Target="../diagrams/data1.xml"/><Relationship Id="rId2" Type="l" Target="../diagrams/layout1.xml"/><Relationship Id="rId4" Type="c" Target="../diagrams/colors1.xml"/><Relationship Id="rId5" Type="s" Target="../diagrams/drawing1.xml"/></Relationships>`,
		"xl/diagrams/data1.xml":               `<dgm:dataModel ` + decl + `>` + data + `</dgm:dataModel>`,
		"xl/diagrams/colors1.xml":             `<dgm:colorsDef ` + decl + `><dgm:styleLbl name="node0"><dgm:txFillClrLst><a:srgbClr val="FF0000"/></dgm:txFillClrLst></dgm:styleLbl></dgm:colorsDef>`,
	}
	if drawing != "" {
		files["xl/diagrams/drawing1.xml"] = `<dsp:drawing ` + decl + `><dsp:spTree>` + drawing + `</dsp:spTree></dsp:drawing>`
	}
	if layout != "" {
		files["xl/diagrams/layout1.xml"] = `<dgm:layoutDef ` + decl + `>` + layout + `</dgm:layoutDef>`
	}
	return workbookFiles([]testSheet{sh}, minimalStyles, "", "", files)
}

// drawnText returns the texts, their sizes and their colours the picture
// of d draws in a box of the size it prints at, and the boxes of its
// paths.
func drawnText(t *testing.T, d sheet.Drawing) (texts []string, sizes []float64, colors []typeset.Color, boxes []typeset.Rect) {
	t.Helper()
	var walk func(fs []typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch f := f.(type) {
			case *typeset.Group:
				walk(f.Content)
			case *typeset.Text:
				var sb strings.Builder
				for i := range f.Glyphs {
					sb.WriteString(f.GlyphText(i))
				}
				texts, sizes, colors = append(texts, sb.String()), append(sizes, f.Size), append(colors, f.Color)
			case *typeset.Path:
				b := newInk()
				for _, op := range f.Ops {
					if op.Kind != typeset.ClosePath {
						b.point(typeset.Identity, op.P[0].X, op.P[0].Y, 0)
					}
				}
				if r, ok := b.rect(); ok {
					boxes = append(boxes, r)
				}
			}
		}
	}
	walk(d.Picture.Vector(t.Context(), typeset.Rect{Width: 200, Height: 75}))
	return texts, sizes, colors, boxes
}

// diagramNode returns a dsp:sp of the saved drawing at x, y EMU, w by h,
// that shows text at 20 points in the insets of its body.
func diagramNode(x, y, w, h, text string) string {
	return `<dsp:sp><dsp:spPr><a:xfrm><a:off x="` + x + `" y="` + y + `"/><a:ext cx="` + w + `" cy="` + h + `"/></a:xfrm><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill></dsp:spPr>` +
		`<dsp:style><a:fontRef idx="minor"><a:srgbClr val="FFFFFF"/></a:fontRef></dsp:style><dsp:txBody><a:bodyPr lIns="0" rIns="0" tIns="0" bIns="0" anchor="ctr"/><a:p><a:pPr algn="ctr"/><a:r><a:rPr sz="2000"/><a:t>` + text + `</a:t></a:r></a:p></dsp:txBody></dsp:sp>`
}

const diagramSaved = `<dgm:ptLst><dgm:pt modelId="n0"><dgm:prSet CUSTOM/></dgm:pt></dgm:ptLst><dgm:bg><a:solidFill><a:srgbClr val="FFFF00"/></a:solidFill></dgm:bg><dgm:extLst><a:ext uri="x"><dsp:dataModelExt relId="rId5"/></a:ext></dgm:extLst>`

// TestDiagram_SavedDrawing draws a SmartArt frame from the drawing Excel
// saved for it (ECMA-376 Part 1, 21.4; MS-ODRAWXML, 2.4): over the data
// model's background, its shapes in the proportions they were saved in,
// centred in the box the anchor prints, its text in the colour the colour
// definition gives node0 and at the size that keeps its words whole,
// unless the user set that size.
func TestDiagram_SavedDrawing(t *testing.T) {
	t.Parallel()
	// The shapes, saved 320 points across, print in the anchor's 200.
	drawing := diagramNode("0", "0", "1270000", "635000", "mmmmmmmmmm") + diagramNode("2794000", "0", "1270000", "635000", "m")
	doc, warnings := readBytes(t, zipFiles(t, diagramFiles(strings.Replace(diagramSaved, "CUSTOM", "", 1), drawing, "")))
	if len(warnings) != 0 || len(doc.Sheets[0].Drawings) != 1 {
		t.Fatalf("%d drawings, warnings %v", len(doc.Sheets[0].Drawings), warnings)
	}
	d := doc.Sheets[0].Drawings[0]
	if d.Text != "mmmmmmmmmm m" || !d.Shape {
		t.Errorf("the diagram reads %q, a shape %v", d.Text, d.Shape)
	}
	texts, sizes, colors, boxes := drawnText(t, d)
	if len(texts) != 2 || len(boxes) != 3 {
		t.Fatalf("texts %q, %d boxes, want two texts, the background and two shapes", texts, len(boxes))
	}
	var shapes []typeset.Rect
	for _, b := range boxes {
		if b.Width < 150 {
			shapes = append(shapes, b)
		}
	}
	if len(shapes) != 2 || math.Abs(shapes[0].Width/shapes[0].Height-2) > 0.05 || math.Abs(shapes[0].X+shapes[1].X+shapes[1].Width-200) > 0.5 {
		t.Errorf("shapes at %+v, want twice as wide as tall and centred", shapes)
	}
	if sizes[0] >= 20 || sizes[0] != math.Trunc(sizes[0]) || sizes[1] != sizes[0] || colors[0] != (typeset.Color{R: 1, A: 1}) {
		t.Errorf("texts at %v points in %v, want one whole size under 20 in red", sizes, colors[0])
	}
	doc, _ = readBytes(t, zipFiles(t, diagramFiles(strings.Replace(diagramSaved, "CUSTOM", `custT="1"`, 1), drawing, "")))
	if _, sizes, _, _ := drawnText(t, doc.Sheets[0].Drawings[0]); sizes[0] != 20 {
		t.Errorf("text the user sized prints at %v points, want 20", sizes[0])
	}
}

// TestDiagram_LaidOut lays a SmartArt frame out from its layout definition
// when Excel saved no drawing with it, and leaves one without either out
// with a warning.
func TestDiagram_LaidOut(t *testing.T) {
	t.Parallel()
	const data = `<dgm:ptLst><dgm:pt modelId="0" type="doc"/><dgm:pt modelId="p0" type="pres"><dgm:prSet presAssocID="0" presName="root"/></dgm:pt>` +
		`<dgm:pt modelId="n0"><dgm:prSet/><dgm:t><a:bodyPr/><a:p><a:r><a:t>Plan</a:t></a:r></a:p></dgm:t></dgm:pt><dgm:pt modelId="pn0" type="pres"><dgm:prSet presAssocID="n0" presName="node"/></dgm:pt></dgm:ptLst>` +
		`<dgm:cxnLst><dgm:cxn modelId="c0" type="presOf" srcId="0" destId="p0"/><dgm:cxn modelId="x0" srcId="0" destId="n0" srcOrd="0"/><dgm:cxn modelId="o0" type="presOf" srcId="n0" destId="pn0"/><dgm:cxn modelId="r0" type="presParOf" srcId="p0" destId="pn0" srcOrd="0"/></dgm:cxnLst>`
	const layout = `<dgm:layoutNode name="root"><dgm:alg type="lin"/><dgm:shape/><dgm:constrLst><dgm:constr type="primFontSz" for="ch" forName="node" op="equ" val="65"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:alg type="tx"/><dgm:shape type="rect"/><dgm:ruleLst><dgm:rule type="primFontSz" val="5"/></dgm:ruleLst></dgm:layoutNode></dgm:forEach></dgm:layoutNode>`
	doc, warnings := readBytes(t, zipFiles(t, diagramFiles(data, "", layout)))
	if len(warnings) != 0 || len(doc.Sheets[0].Drawings) != 1 || doc.Sheets[0].Drawings[0].Text != "Plan" {
		t.Errorf("%d drawings, warnings %v", len(doc.Sheets[0].Drawings), warnings)
	}
	// The text is measured down to a size its box holds.
	if _, sizes, _, _ := drawnText(t, doc.Sheets[0].Drawings[0]); len(sizes) != 1 || sizes[0] < 20 || sizes[0] >= 65 {
		t.Errorf("text at %v points, want one size its box holds", sizes)
	}
	doc, warnings = readBytes(t, zipFiles(t, diagramFiles("", "", "")))
	if len(warnings) != 1 || len(doc.Sheets[0].Drawings) != 0 {
		t.Errorf("a diagram without a layout: %d drawings, warnings %v, want none and one", len(doc.Sheets[0].Drawings), warnings)
	}
}

// TestPrintedSize sizes a two-cell anchor by the cells it spans: listed
// widths and heights over the defaults, hidden columns and rows none.
func TestPrintedSize(t *testing.T) {
	t.Parallel()
	w := &sheetReader{r: &reader{}, sh: &sheet.Sheet{
		DefaultColumnWidth: 50, DefaultRowHeight: 10,
		Columns: []sheet.Column{{First: 1, Last: 1, Width: 80}, {First: 2, Last: 2, Hidden: true, Width: 70}, {First: 3, Last: 9}},
		Rows:    []sheet.Row{{Index: 1, Height: 30}, {Index: 2, Hidden: true, Height: 15}, {Index: 4, Height: 99}},
	}}
	d := &sheet.Drawing{From: sheet.Anchor{DX: 5, DY: 2}, To: &sheet.Anchor{Column: 4, Row: 4, DX: 10, DY: 3}}
	if pw, ph := w.printedSize(d); pw != 50+80+50+5 || ph != 10+30+10+1 {
		t.Errorf("size %v by %v, want 185 by 51", pw, ph)
	}
	w.sh.ShowFormulas = true
	if pw, _ := w.printedSize(d); pw != 2*(50+80+50)+5 {
		t.Errorf("width %v on a sheet that shows its formulas, want its columns twice as wide", pw)
	}
	w.sh.ShowFormulas = false
	w.sh.UnlistedRowsHidden = true
	if _, ph := w.printedSize(d); ph != 30+1 {
		t.Errorf("height %v with unlisted rows hidden, want 31", ph)
	}
	if pw, ph := w.printedSize(&sheet.Drawing{Width: 7, Height: 8}); pw != 7 || ph != 8 {
		t.Errorf("a sized drawing takes %v by %v", pw, ph)
	}
}

// TestRowsPast checks the rows added up by blocks against those added up one
// by one, over a sheet of more rows than a block, some of them missing.
func TestRowsPast(t *testing.T) {
	t.Parallel()
	sh := &sheet.Sheet{DefaultRowHeight: 10}
	for i := range 5000 {
		if i%7 != 3 {
			sh.Rows = append(sh.Rows, sheet.Row{Index: i, Height: float64(i % 5 * 4), Hidden: i%11 == 0})
		}
	}
	w := &sheetReader{r: &reader{}, sh: sh}
	for _, height := range []float64{10, 0} {
		for _, span := range [][2]int{{0, 5000}, {0, 1}, {3, 4}, {1000, 1100}, {1193, 1195}, {1190, 3590}, {900, 4999}, {4990, 9000}, {6000, 9000}, {50, 50}, {50, 20}} {
			want := 0.0
			for _, row := range sh.Rows {
				if row.Index < span[0] || row.Index >= span[1] {
					continue
				}
				h := row.Height
				if row.Hidden {
					h = 0
				} else if h == 0 {
					h = 10
				}
				want += h - height
			}
			if got := w.rowsPast(span[0], span[1], height); got != want {
				t.Errorf("rows %v past %v: %v, want %v", span, height, got, want)
			}
		}
	}
	if len(w.blocks) != len(sh.Rows)/rowBlock {
		t.Errorf("%d blocks kept, want %d", len(w.blocks), len(sh.Rows)/rowBlock)
	}
}

func BenchmarkRowsPast(b *testing.B) {
	sh := &sheet.Sheet{DefaultRowHeight: 10, Rows: make([]sheet.Row, 1<<20)}
	for i := range sh.Rows {
		sh.Rows[i].Index = i
	}
	w := &sheetReader{r: &reader{}, sh: sh}
	for b.Loop() {
		w.rowsPast(1, 1<<20-1, 5)
	}
}
