package xlsb

import (
	"encoding/xml"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// elementBytes and attrBytes are what an element and an attribute take beside
// their strings, on a machine of 64 bits: counted with the strings, they make
// the charge of a tree what it takes or what its elements cost, whichever is
// more. An XML part spells each attribute out, but a record of 38 bytes may
// set twelve.
const (
	elementBytes = 104
	attrBytes    = 48
)

// tree makes the element tree of a part. Its open elements stand on a stack:
// what set and text say is said of the last one opened. Each element is
// counted against the memory budget before it is made, and each of its
// strings as it is kept.
type tree struct {
	charge *ooxml.TreeCharge
	open   []openElement
	// kids holds the children of the open elements, those of each after
	// those of the ones around it, and attrs the attributes of the last one:
	// an element takes its own in one slice of their number.
	kids  []*ooxml.Element
	attrs []xml.Attr
	// err is the first failure, which the reading of the part ends on.
	err error
}

// openElement is an element whose children are still to come: they start at
// first in the tree's kids, and last, if any, comes after them. The record end
// closes it, says is how many children the file gives it, -1 when it does not
// say, and check, if any, is called before it closes.
type openElement struct {
	el    *ooxml.Element
	first int
	last  *ooxml.Element
	end   recordType
	says  int64
	check func()
}

// noEnd is the end of an element that no record closes.
const noEnd recordType = 0xFFFF

// fail keeps the first error.
func (t *tree) fail(err error) {
	if t.err == nil {
		t.err = err
	}
}

// begin opens the element name of SpreadsheetML in the last one open. It is
// closed by [tree.end], by the record end or with an element around it.
func (t *tree) begin(name string, end recordType) { t.beginNS(ooxml.NSSpreadsheet, name, end) }

// beginNS opens the element space:name as begin does.
func (t *tree) beginNS(space, name string, end recordType) {
	t.keepAttrs()
	t.fail(t.charge.Element(len(t.open) + 1))
	t.fail(t.charge.Text(elementBytes))
	el := &ooxml.Element{Space: space, Local: name}
	t.kids = append(t.kids, el)
	t.open = append(t.open, openElement{el: el, first: len(t.kids), end: end, says: -1})
}

// reopen opens el, a closed child of the last element open, for the children
// still to come, which the record end closes again.
func (t *tree) reopen(el *ooxml.Element, end recordType) {
	t.keepAttrs()
	t.open = append(t.open, openElement{el: el, first: len(t.kids), end: end, says: -1})
}

// keepAttrs gives the last element open the attributes set on it.
func (t *tree) keepAttrs() {
	if len(t.attrs) > 0 {
		t.fail(t.charge.Text(len(t.attrs) * attrBytes))
		t.open[len(t.open)-1].el.Attrs = slices.Clone(t.attrs)
		t.attrs = t.attrs[:0]
	}
}

// end closes the last element open.
func (t *tree) end() {
	t.keepAttrs()
	if check := t.open[len(t.open)-1].check; check != nil {
		check()
	}
	top := t.open[len(t.open)-1]
	if top.last != nil {
		t.kids = append(t.kids, top.last)
	}
	if len(t.kids) > top.first {
		top.el.Children = append(top.el.Children, t.kids[top.first:]...)
		t.kids = t.kids[:top.first]
	}
	if n := len(top.el.Children); top.says >= 0 && int64(n) != top.says {
		t.fail(fmt.Errorf("%w: %s has %d of the %d parts its record says", office.ErrMalformed, top.el.Local, n, top.says))
	}
	t.open = t.open[:len(t.open)-1]
}

// count says how many children a record gives the last element open: one that
// closes with another number of them makes the part malformed, as what was read
// of it is not what the file holds.
func (t *tree) count(n uint32) { t.open[len(t.open)-1].says = int64(n) }

// takeLast takes the last child of the element open back from it.
func (t *tree) takeLast() *ooxml.Element {
	el := t.kids[len(t.kids)-1]
	t.kids = t.kids[:len(t.kids)-1]
	return el
}

// atEnd makes el the child of the element open that comes after those still to
// be added.
func (t *tree) atEnd(el *ooxml.Element) { t.open[len(t.open)-1].last = el }

// endTo closes the elements open past the first n.
func (t *tree) endTo(n int) {
	for len(t.open) > n {
		t.end()
	}
}

// endBy closes the element the record typ ends, with those open in it, and
// reports whether there is one.
func (t *tree) endBy(typ recordType) bool {
	for i, o := range slices.Backward(t.open) {
		if o.end == typ {
			t.endTo(i)
			return true
		}
	}
	return false
}

// in reports whether the last element open is a name.
func (t *tree) in(name string) bool {
	return t.open[len(t.open)-1].el.Local == name
}

// section opens the element name of the part's root, which the record end
// closes. A section whose own end is missing ends there.
func (t *tree) section(name string, end recordType) {
	t.endTo(1)
	t.begin(name, end)
}

// leafOfRoot closes the elements no record ends and reports whether the root
// is then the last one open, for a record that adds an element to the root on
// its own. Within a section still to end, the record is out of its place, and
// is passed over so that the section keeps what follows.
func (t *tree) leafOfRoot() bool {
	for len(t.open) > 1 && t.open[len(t.open)-1].end == noEnd {
		t.end()
	}
	return len(t.open) == 1
}

// set gives the last element open the attribute local.
func (t *tree) set(local, value string) { t.setNS("", local, value) }

// setNS gives the last element open the attribute space:local.
func (t *tree) setNS(space, local, value string) {
	t.fail(t.charge.Text(len(value)))
	t.attrs = append(t.attrs, xml.Attr{Name: xml.Name{Space: space, Local: local}, Value: value})
}

// flag sets the attribute local to true when v is, and leaves it out when
// not: false is the default of each attribute it is used for.
func (t *tree) flag(local string, v bool) {
	if v {
		t.set(local, "1")
	}
}

// num sets the attribute local to v.
func (t *tree) num(local string, v uint32) { t.set(local, integer(v)) }

// real sets the attribute local to v, and leaves it out for an infinity or a
// NaN, which no attribute of SpreadsheetML holds.
func (t *tree) real(local string, v float64) {
	if finite(v) {
		t.set(local, double(v))
	}
}

// text gives the last element open its character data.
func (t *tree) text(s string) {
	t.fail(t.charge.Text(len(s)))
	t.open[len(t.open)-1].el.Text = s
}

// textLeaf adds the element space:name, whose text is s.
func (t *tree) textLeaf(space, name, s string) {
	t.beginNS(space, name, noEnd)
	t.text(s)
	t.end()
}

// leaf adds the element name, whose val attribute is v.
func (t *tree) leaf(name, v string) {
	t.begin(name, noEnd)
	t.set("val", v)
	t.end()
}

// integer returns v as XML holds it.
func integer(v uint32) string { return strconv.FormatUint(uint64(v), 10) }

// finite reports whether v is a number.
func finite(v float64) bool { return !math.IsInf(v, 0) && !math.IsNaN(v) }

// double returns the shortest xsd:double that reads back as v.
func double(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
