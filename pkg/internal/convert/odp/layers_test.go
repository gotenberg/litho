package odp

import (
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
)

// layered is a drawing of a yellow page that holds a shape on each of the
// layers of layerShapes and one of no layer, each showing its layer's name.
// display is the layer-set, "name:display" for each layer, and views the
// configuration items of each view of the settings.
func layered(display []string, views ...string) flat {
	var set, body strings.Builder
	for _, l := range display {
		name, value, stated := strings.Cut(l, ":")
		set.WriteString(`<draw:layer draw:name="` + name + `"`)
		if stated {
			set.WriteString(` draw:display="` + value + `"`)
		}
		set.WriteString(`/>`)
	}
	for _, l := range layerShapes {
		body.WriteString(layerShape(l))
	}
	f := flat{
		auto: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="15.75cm"/></style:page-layout>` +
			`<style:style style:name="m" style:family="drawing-page"><style:drawing-page-properties draw:fill="solid" draw:fill-color="#ffee00"/></style:style>`,
		master: `<draw:layer-set>` + set.String() + `</draw:layer-set><style:master-page style:name="Default" style:page-layout-name="pm1" draw:style-name="m"/>`,
		body:   page(body.String()),
	}
	for _, v := range views {
		f.settings += `<config:config-item-map-entry>` + v + `</config:config-item-map-entry>`
	}
	if f.settings != "" {
		f.settings = `<config:config-item-set config:name="ooo:view-settings"><config:config-item-map-indexed config:name="Views">` + f.settings + `</config:config-item-map-indexed></config:config-item-set>`
	}
	return f
}

// layerShapes are the layers the shapes of [layered] name, "" for none.
var layerShapes = []string{"layout", "background", "backgroundobjects", "controls", "measurelines", "A", "B", "C", "unknown", ""}

// layerShape is a rectangle on the layer l that shows its name, "none" for a
// shape of no layer.
func layerShape(l string) string {
	attr, text := ` draw:layer="`+l+`"`, l
	if l == "" {
		attr, text = "", "none"
	}
	return `<draw:rect` + attr + ` svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="1cm"><text:p>` + text + `</text:p></draw:rect>`
}

// layersItem is a configuration item that names a set of layers by the bits of
// set, size bytes long.
func layersItem(name string, set uint64, size int) string {
	b := make([]byte, size)
	for i := range min(size, 8) {
		b[i] = byte(set >> (8 * i))
	}
	return `<config:config-item config:name="` + name + `" config:type="base64Binary">` + base64.StdEncoding.EncodeToString(b) + `</config:config-item>`
}

// TestReadDrawing_Layers checks which shapes of a drawing print, and whether
// its background does, for what its layers and its settings say, as the pinned
// LibreOffice prints them to a file (see [readLayers]).
func TestReadDrawing_Layers(t *testing.T) {
	t.Parallel()
	const all = 0xff
	standard := []string{"layout", "background", "backgroundobjects", "controls", "measurelines"}
	with := func(more ...string) []string { return append(slices.Clone(standard), more...) }
	visible := func(set uint64) string { return layersItem("VisibleLayers", set, 1) }
	printable := func(set uint64) string { return layersItem("PrintableLayers", set, 1) }
	for _, tc := range []struct {
		name    string
		display []string
		views   []string
		// hidden lists the shapes that do not print.
		hidden       string
		noBackground bool
	}{
		{name: "nothing stated", display: with("A", "B", "C")},
		{name: "no layer-set"},
		{name: "displays", display: with("A:screen", "B:printer", "C:none"), hidden: "A C"},
		{name: "always and an unknown display", display: with("A:always", "B:bogus"), hidden: "B"},
		{name: "layout hides the shapes of no layer", display: []string{"layout:none", "A"}, hidden: "layout B C unknown none"},
		{name: "controls on the screen alone", display: []string{"controls:screen"}, hidden: "controls"},
		{name: "controls hidden", display: []string{"controls:none"}, hidden: "controls"},
		{name: "background on the screen alone", display: []string{"background:screen"}, hidden: "background", noBackground: true},
		{name: "background on the printer alone", display: []string{"background:printer"}},
		{name: "settings over displays", display: with("A:none", "B:screen", "C:printer"), views: []string{printable(all) + visible(all)}},
		{name: "printable alone", display: with("A:none", "B:screen", "C:printer"), views: []string{printable(all)}},
		{name: "visible alone", display: with("A:none", "B:screen", "C:printer"), views: []string{visible(all)}, hidden: "A B"},
		{name: "nothing printable", display: with("A:always"), views: []string{printable(0) + visible(all)}, hidden: "layout background backgroundobjects controls measurelines A B C unknown none", noBackground: true},
		{name: "nothing visible", display: with("A:always"), views: []string{printable(all) + visible(0)}},
		{name: "even layers", display: with("A", "B", "C"), views: []string{printable(0b01010101) + visible(all)}, hidden: "background controls A C", noBackground: true},
		{name: "even layers of a shuffled set", display: []string{"C", "measurelines", "background", "B", "layout", "A", "C"}, views: []string{printable(0b01010101)}, hidden: "background controls A C", noBackground: true},
		{name: "a layer past the bytes given", display: with("A", "B", "C", "D"), views: []string{printable(0b01111111)}, hidden: "C"},
		{name: "32 bytes", display: with("A", "B", "C"), views: []string{layersItem("PrintableLayers", 0b01010101, 32)}, hidden: "background controls A C", noBackground: true},
		{name: "white space", display: with("A", "B", "C"), views: []string{strings.Replace(printable(0b01011101), ">", ">\n  ", 1)}, hidden: "background A C", noBackground: true},
		{name: "no base64", views: []string{`<config:config-item config:name="PrintableLayers">!!!!</config:config-item>`}, hidden: "layout background backgroundobjects controls measurelines A B C unknown none", noBackground: true},
		{name: "the first view", display: with("A", "B", "C"), views: []string{visible(all), printable(0)}},
	} {
		doc, warnings := readDrawing(t, layered(tc.display, tc.views...), office.Options{})
		if len(warnings) != 0 {
			t.Errorf("%s: warnings %+v", tc.name, warnings)
		}
		got := shapeTexts(doc.Slides[0].Shapes)
		var hidden []string
		for _, l := range layerShapes {
			if l == "" {
				l = "none"
			}
			if !slices.Contains(got, l) {
				hidden = append(hidden, l)
			}
		}
		if s := strings.Join(hidden, " "); s != tc.hidden {
			t.Errorf("%s: %q do not print, want %q", tc.name, s, tc.hidden)
		}
		if painted := doc.Slides[0].Background.Kind != slides.FillNone; painted == tc.noBackground {
			t.Errorf("%s: background printed %v, want %v", tc.name, painted, !tc.noBackground)
		}
	}
}

// TestReadDrawing_LayersPastASet checks that a drawing of more layers than a
// set of LibreOffice's can name prints those it cannot.
func TestReadDrawing_LayersPastASet(t *testing.T) {
	t.Parallel()
	var display []string
	for i := range maxLayers {
		display = append(display, "layer"+strconv.Itoa(i))
	}
	display = append(display, "C")
	doc, _ := readDrawing(t, layered(display, layersItem("PrintableLayers", 0, 32)), office.Options{})
	if got := shapeTexts(doc.Slides[0].Shapes); !slices.Equal(got, []string{"C"}) {
		t.Errorf("%q print, want the layer past the set alone", got)
	}
}

// TestReadDrawing_LayersOfNestedShapes checks that the layer of a shape in a
// group, in a link and of a form control decides, never the group's.
//
// # Corpus evidence
//
//   - probe, odg: see [reader.layerPrints].
func TestReadDrawing_LayersOfNestedShapes(t *testing.T) {
	t.Parallel()
	group := func(layer, kids string) string { return `<draw:g draw:layer="` + layer + `">` + kids + `</draw:g>` }
	control := func(id, layer string) string {
		return `<draw:control draw:control="` + id + `" draw:layer="` + layer + `" svg:x="1cm" svg:y="1cm" svg:width="4cm" svg:height="1cm"/>`
	}
	f := layered([]string{"A:none"})
	f.body = page(`<office:forms><form:form><form:text form:name="T" form:id="c1" form:value="v"/><form:text form:name="U" form:id="c2" form:value="v"/></form:form></office:forms>` +
		group("A", layerShape("A")+layerShape("B")) + group("B", layerShape("A")+layerShape("C")+layerShape("")) +
		`<draw:a xlink:href="https://example.com/">` + layerShape("A") + `</draw:a>` + `<draw:a xlink:href="https://example.com/">` + layerShape("controls") + `</draw:a>` +
		control("c1", "A") + control("c2", "controls"))
	doc, _ := readDrawing(t, f, office.Options{})
	var got []string
	for _, s := range doc.Slides[0].Shapes {
		if s.Kind == slides.KindGroup {
			got = append(got, "("+strings.Join(shapeTexts(s.Kids), " ")+")")
			continue
		}
		got = append(got, shapeTexts([]*slides.Shape{s})...)
	}
	if want := []string{"(B)", "(C none)", "controls"}; !slices.Equal(got, want) {
		t.Errorf("shapes %q print, want %q", got, want)
	}
	if fields := doc.Slides[0].Fields; len(fields) != 1 || fields[0].Field.Name != "U" {
		t.Errorf("controls %+v print, want U alone", fields)
	}
}

// TestRead_ShapesThatDoNotPrint checks which shapes of a drawing and of a
// presentation print by what they say of themselves, their groups and their
// layers, and that none of those left out is warned of.
//
// # Corpus evidence
//
//   - probe, odg and odp: see [reader.shape].
func TestRead_ShapesThatDoNotPrint(t *testing.T) {
	t.Parallel()
	display := func(v string) string {
		if v == "" {
			return ""
		}
		return ` draw:display="` + v + `"`
	}
	rect := func(name, attrs string) string {
		return `<draw:rect` + attrs + ` svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="1cm"><text:p>` + name + `</text:p></draw:rect>`
	}
	scene := func(v string) string {
		return `<dr3d:scene` + display(v) + ` svg:x="1cm" svg:y="1cm" svg:width="2cm" svg:height="2cm" dr3d:projection="parallel"><svg:title>scene ` + v + `</svg:title><dr3d:sphere/></dr3d:scene>`
	}
	control := func(v string) string {
		return `<draw:control draw:control="c` + v + `"` + display(v) + ` svg:x="1cm" svg:y="1cm" svg:width="4cm" svg:height="1cm"/>`
	}
	var each, forms, controls string
	for _, v := range []string{"", "always", "screen", "printer", "none", "bogus"} {
		each += rect(v+"!", display(v))
		forms += `<form:text form:name="` + v + `" form:id="c` + v + `" form:value="v"/>`
		controls += control(v)
	}
	group := func(v string, kids ...string) string {
		return `<draw:g` + display(v) + `>` + strings.Join(kids, "") + `</draw:g>`
	}
	f := layered([]string{"A:none", "B:printer"})
	f.master = strings.Replace(f.master, `draw:style-name="m"/>`, `draw:style-name="m">`+rect("m", display("printer"))+rect("n", display("none"))+`</style:master-page>`, 1)
	f.body = page(`<office:forms><form:form>` + forms + `</form:form></office:forms>` + each + controls + scene("none") + scene("screen") + scene("printer") +
		group("none", rect("a", display("always"))) + group("screen", rect("b", display("always")), group("printer", rect("c", ""))) +
		group("printer", rect("d", ""), rect("e", display("screen"))) +
		`<draw:a xlink:href="https://example.com/">` + rect("f", display("none")) + rect("g", display("printer")) + `</draw:a>` +
		rect("h", display("always")+` draw:layer="A"`) + rect("i", display("printer")+` draw:layer="B"`) + rect("j", display("screen")+` draw:layer="B"`))
	drawing, inDrawing := readDrawing(t, f, office.Options{})
	presentation, inPresentation := read(t, f.bytes())
	for name, doc := range map[string]*slides.Document{"drawing": drawing, "presentation": presentation} {
		var got, fields, scenes []string
		var walk func(shapes []*slides.Shape)
		walk = func(shapes []*slides.Shape) {
			for _, s := range shapes {
				if s.Kind == slides.KindGroup {
					walk(s.Kids)
					continue
				}
				if s.Kind == slides.KindSphere {
					scenes = append(scenes, s.Alt)
					continue
				}
				got = append(got, shapeTexts([]*slides.Shape{s})...)
			}
		}
		walk(doc.Slides[0].Shapes)
		for _, c := range doc.Slides[0].Fields {
			fields = append(fields, c.Field.Name)
		}
		if want := []string{"m", "!", "always!", "printer!", "d", "g", "i"}; !slices.Equal(got, want) {
			t.Errorf("%s: shapes %q print, want %q", name, got, want)
		}
		if want := []string{"scene printer"}; !slices.Equal(scenes, want) {
			t.Errorf("%s: scenes %q print, want %q", name, scenes, want)
		}
		if want := []string{"", "always", "printer"}; !slices.Equal(fields, want) {
			t.Errorf("%s: controls %q print, want %q", name, fields, want)
		}
	}
	if len(inDrawing)+len(inPresentation) != 0 {
		t.Errorf("warnings %+v and %+v, want none", inDrawing, inPresentation)
	}
}

func FuzzParseLayerBits(f *testing.F) {
	f.Add("Hw==")
	f.Add("//////////////////////////////////////////8=")
	f.Add("//////////////////")
	f.Add("\n  H w=")
	f.Fuzz(func(t *testing.T, s string) {
		b := parseLayerBits(s)
		// Every set reads back from its own base64.
		if parseLayerBits(base64.StdEncoding.EncodeToString(b[:])) != b {
			t.Fatalf("%q reads as %v, whose base64 reads as another set", s, b)
		}
	})
}
