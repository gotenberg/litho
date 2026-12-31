package odp

import (
	"encoding/base64"

	"github.com/gotenberg/litho/pkg/internal/odf"
)

// maxLayers is the most layers LibreOffice's layer sets tell apart: one bit a
// layer, 32 bytes.
const maxLayers = 256

// standardLayers are the layers every document has, in the order of the
// numbers LibreOffice gives them, whether the file lists them or not and in
// whatever order.
var standardLayers = [...]string{"layout", "background", "backgroundobjects", "controls", "measurelines"}

// The standard layers a rule names: the layer of the shapes that name none, of
// a page's background and of the form controls.
const (
	layoutLayer     = "layout"
	backgroundLayer = "background"
)

// layerPrinted reports whether the printer prints a layer of the draw:display v
// (ODF 1.3, Part 3, 19.132): always, the default, and printer, not screen, none
// and any other value.
func layerPrinted(v string) bool { return v == "" || v == "always" || v == "printer" }

// readLayers returns the layers of the document (ODF 1.3, Part 3, 10.2.3) by
// name, true for one whose shapes print; of two of one name the last counts.
//
// A layer prints that the printer prints, whether the screen shows it or not.
// In a drawing the view the document was last open in may name, by their
// numbers, the layers it prints (PrintableLayers), in place of what the layers
// say themselves. background reports whether the pages' backgrounds print,
// which in a drawing are on the background layer.
//
// # Corpus evidence
//
// Each is what the pinned LibreOffice prints to a file, which its PDF export
// does not always write: the export leaves out the shapes and the backgrounds
// of a layer the screen does not show, by its display or by the VisibleLayers
// of the settings, writes the form controls of the controls layer whatever its
// printing, and writes a background the screen shows alone.
//
//   - probe, odg: of layers of display always, screen, printer and none, the
//     shapes of the first and the third print, and none of a layer of a display
//     LibreOffice does not know. The form controls, on the controls layer or
//     another, print as the shapes do.
//   - probe, odg: a drawing whose layers all say none prints them all when
//     PrintableLayers names all, and one whose layers all say always prints
//     nothing when it names none, is empty or is no base64. VisibleLayers,
//     alone or beside it, changes nothing.
//   - probe, odg: the bits are layout, background, backgroundobjects, controls
//     and measurelines, then the other layers in the file's order, in a file
//     that shuffles them, one that leaves four of the five out, and one that
//     mixes them with others; a layer past the bytes of a set is not in it.
//   - probe, odg: the background of a page, its own or its master's, prints
//     when the background layer does.
//   - probe, odp: Impress prints the same layers whatever the two sets name.
func readLayers(pkg *odf.Package, app *application) (prints map[string]bool, background bool) {
	list := odf.Section(pkg.Styles, "master-styles").Child(odf.NSDraw, "layer-set").All(odf.NSDraw, "layer")
	prints = make(map[string]bool, len(list)+len(standardLayers))
	if !app.shapeLayers {
		for _, l := range list {
			if name := l.A(odf.NSDraw, "name"); name != "" {
				d := l.A(odf.NSDraw, "display")
				prints[name] = d != "none" && d != "screen"
			}
		}
		return prints, true
	}
	order := standardLayers[:len(standardLayers):len(standardLayers)]
	for _, name := range order {
		prints[name] = true
	}
	for _, l := range list {
		name := l.A(odf.NSDraw, "name")
		if name == "" {
			continue
		}
		if _, listed := prints[name]; !listed {
			order = append(order, name)
		}
		prints[name] = layerPrinted(l.A(odf.NSDraw, "display"))
	}
	if app.viewLayers {
		if set := printableLayers(pkg.Settings); set != nil {
			for i, name := range order {
				prints[name] = set.has(i)
			}
		}
	}
	return prints, prints[backgroundLayer]
}

// layerBits is a set of layers by their numbers, the lowest bit of the first
// byte layer 0.
type layerBits [maxLayers / 8]byte

// has reports whether the set holds layer n. A number past [maxLayers], which
// no set can name, counts as held: its shapes print.
func (b *layerBits) has(n int) bool {
	return n >= maxLayers || b[n/8]&(1<<(n%8)) != 0
}

// printableLayers returns the set of layers the document's first view prints,
// nil when it names none.
func printableLayers(settings *odf.Element) *layerBits {
	v, ok := odf.ViewItem(settings, "PrintableLayers")
	if !ok {
		return nil
	}
	b := parseLayerBits(v)
	return &b
}

// parseLayerBits reads a set of layers written as base64 (ODF 1.3, Part 3,
// 3.10, an item of type base64Binary), white space left out. It holds no layer
// past the bytes given, and none at all when s is no base64. It reads no more
// of s than a set takes.
func parseLayerBits(s string) (b layerBits) {
	var digits [(maxLayers/8 + 2) / 3 * 4]byte
	n := 0
	for i := 0; i < len(s) && n < len(digits); i++ {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
		case '=':
			i = len(s)
		default:
			digits[n] = s[i]
			n++
		}
	}
	var set [len(digits) / 4 * 3]byte
	if _, err := base64.RawStdEncoding.Decode(set[:], digits[:n]); err != nil {
		return b
	}
	copy(b[:], set[:])
	return b
}

// layerPrints reports whether the shape el, a form control too, prints as its
// layer says (ODF 1.3, Part 3, draw:layer). In a drawing a group has no
// layer, its shapes having their own, and a shape that names none or one the
// document lacks is on the layout layer.
//
// # Corpus evidence
//
//   - probe, odg: under a layer of display none, a shape of another layer in a
//     group of that layer prints, and so does a shape of no layer; a shape of
//     that layer prints neither in a group of another layer nor in a group of
//     none, nor in a link. With layout itself of display none, the shapes of
//     no layer and of an unknown one do not print.
func (r *reader) layerPrints(el *odf.Element) bool {
	name := el.A(odf.NSDraw, "layer")
	prints, known := r.layers[name]
	if !r.app.shapeLayers {
		return prints || !known
	}
	if el.Is(odf.NSDraw, "g") {
		return true
	}
	if !known {
		return r.layers[layoutLayer]
	}
	return prints
}
