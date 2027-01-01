package ooxml

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// MaxElements is no bound of its own: the memory budget charges every
// element parsed, [limits.XMLElementCost] each, so a walk that counts its
// steps against it visits a whole tree.
const MaxElements = math.MaxInt

// MaxDepth is the deepest level the walks of a parsed tree follow:
// [limits.MaxWalkDepth], which says why.
const MaxDepth = limits.MaxWalkDepth

// The namespaces the converters read, in their Transitional form (ECMA-376
// Part 1, Annex A; the Microsoft extensions of MS-ODRAWXML and MS-DOCX).
const (
	NSW    = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	NSR    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	NSA    = "http://schemas.openxmlformats.org/drawingml/2006/main"
	NSWP   = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	NSPic  = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	NSM    = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	NSMC   = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	NSWPS  = "http://schemas.microsoft.com/office/word/2010/wordprocessingShape"
	NSWPG  = "http://schemas.microsoft.com/office/word/2010/wordprocessingGroup"
	NSWP14 = "http://schemas.microsoft.com/office/word/2010/wordprocessingDrawing"
	NSW14  = "http://schemas.microsoft.com/office/word/2010/wordml"
	NSW15  = "http://schemas.microsoft.com/office/word/2012/wordml"
	NSV    = "urn:schemas-microsoft-com:vml"
	NSO    = "urn:schemas-microsoft-com:office:office"
	NSPV   = "urn:schemas-microsoft-com:office:powerpoint"
	NSW10  = "urn:schemas-microsoft-com:office:word"
	NSASVG = "http://schemas.microsoft.com/office/drawing/2016/SVG/main"
	NSCP   = "http://schemas.openxmlformats.org/package/2006/metadata/core-properties"
	NSDC   = "http://purl.org/dc/elements/1.1/"
	// NSSpreadsheet is SpreadsheetML's namespace (ECMA-376 Part 1, 18), and
	// NSX14ac that of the attributes Excel 2010 adds to its fonts and rows
	// ([MS-XLSX] 2.6.1).
	NSSpreadsheet = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	NSX14ac       = "http://schemas.microsoft.com/office/spreadsheetml/2009/9/ac"
	// NSX14 is the namespace of the extensions of Excel 2010, and NSXM that
	// of the formulas and the ranges they hold ([MS-XLSX] 2.2.2).
	NSX14 = "http://schemas.microsoft.com/office/spreadsheetml/2009/9/main"
	NSXM  = "http://schemas.microsoft.com/office/excel/2006/main"
)

// strictNSPrefix starts every ISO/IEC 29500 Strict namespace; the
// Transitional one inserts the year (ISO/IEC 29500-1, Annex A).
const strictNSPrefix = "http://purl.oclc.org/ooxml/"

// Element is one XML element of a part: its namespace URI and local name,
// its attributes but the namespace declarations, its child elements, and
// its character data. Character data that is only whitespace around child
// elements is dropped; an element without children keeps its text as
// written.
type Element struct {
	Space, Local string
	Attrs        []xml.Attr
	Children     []*Element
	Text         string
}

// Is reports whether e is the element space:local.
func (e *Element) Is(space, local string) bool {
	return e != nil && e.Local == local && e.Space == space
}

// Attr returns the value of the attribute local in no namespace or in
// e's own namespace, as WordprocessingML qualifies its attributes, and
// whether it is present.
func (e *Element) Attr(local string) (string, bool) {
	if e == nil {
		return "", false
	}
	for i := range e.Attrs {
		if a := &e.Attrs[i]; a.Name.Local == local && (a.Name.Space == "" || a.Name.Space == e.Space) {
			return a.Value, true
		}
	}
	return "", false
}

// AttrNS returns the value of the attribute space:local and whether it is
// present.
func (e *Element) AttrNS(space, local string) (string, bool) {
	if e == nil {
		return "", false
	}
	for i := range e.Attrs {
		if a := &e.Attrs[i]; a.Name.Local == local && a.Name.Space == space {
			return a.Value, true
		}
	}
	return "", false
}

// Kids returns e's children, nil for a nil e.
func (e *Element) Kids() []*Element {
	if e == nil {
		return nil
	}
	return e.Children
}

// Child returns the first child space:local, nil for none.
func (e *Element) Child(space, local string) *Element {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if c.Local == local && c.Space == space {
			return c
		}
	}
	return nil
}

// Find returns the first descendant space:local in document order, nil
// for none.
func (e *Element) Find(space, local string) *Element {
	if e == nil {
		return nil
	}
	stack := []*Element{e}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur != e && cur.Is(space, local) {
			return cur
		}
		for _, v := range slices.Backward(cur.Children) {
			stack = append(stack, v)
		}
	}
	return nil
}

// attrOr returns e's attribute local, "" when it is absent.
func attrOr(e *Element, local string) string {
	v, _ := e.Attr(local)
	return v
}

// ParseXML parses the part name, XML or binary ([Package.ReadBinary]), into an
// element tree, its markup compatibility resolved: an mc:AlternateContent is
// replaced by the content of its first mc:Choice whose Requires names only
// namespaces of understood, else by its mc:Fallback (ECMA-376 Part 3, 10.2).
// It fails with [ErrNoPart] for a missing part, office.ErrMalformed for XML
// that does not parse or declares a document type and for records that do not
// hold together, and limits.ErrInputTooLarge past office.EntryRoom,
// [models.Limits.MaxConvertDepth], the memory budget or the bytes the package
// may parse ([OpenSource]). From its second parse with the same understood on,
// or its first for a part [office.PaddedPart] reports, a part returns the same
// tree, which the caller does not change, and a malformed part the same error.
func (p *Package) ParseXML(ctx context.Context, name string, understood []string) (*Element, error) {
	key := treeKey(name, understood)
	if kept, ok := p.kept[key]; ok {
		return kept.root, kept.err
	}
	root, _, err := p.parseXML(ctx, name, understood)
	switch {
	case err != nil:
	case p.asked[key]:
		// The document names the part from many places: the budget holds the
		// charge of each of its trees until the conversion ends.
		p.keep(key, root, nil)
	default:
		if p.asked == nil {
			p.asked = map[string]bool{}
		}
		p.asked[key] = true
	}
	return root, err
}

// treeKey is what tells apart the trees of a package's parts: the part name
// and the namespaces understood.
func treeKey(name string, understood []string) string {
	return partKey(name) + "\x00" + strings.Join(understood, "\x00")
}

// ParseXMLReleasable is [Package.ParseXML] for a caller that drops the
// tree before the conversion ends: release gives back what the parse
// charged the memory budget for its elements, once the caller holds no
// element of the tree, nor anything that keeps one alive, but kept of
// them, the elements the caller still holds. The charge of the tree's
// strings stays, as an [office.TreeHold] keeps it: the caller may keep
// character data and attribute values, which share no bytes with the
// elements. It is never nil.
func (p *Package) ParseXMLReleasable(ctx context.Context, name string, understood []string) (root *Element, release func(kept int64), err error) {
	root, hold, err := p.parseXML(ctx, name, understood)
	if err != nil {
		return nil, func(int64) {}, err
	}
	return root, func(kept int64) { hold.Keep(kept) }, nil
}

// parseXML is [Package.ParseXML] returning what the tree holds of the
// memory budget.
func (p *Package) parseXML(ctx context.Context, name string, understood []string) (*Element, office.TreeHold, error) {
	if root, hold, ok, err := p.takeTree(name); ok {
		return root, hold, err
	}
	key := treeKey(name, understood)
	if kept, ok := p.kept[key]; ok {
		return kept.root, office.TreeHold{}, kept.err
	}
	// The decoder reads the part as it inflates, one token at a time: no
	// copy of the part is held, only the tree and one token.
	rc, err := p.open(ctx, name)
	if err != nil {
		return nil, office.TreeHold{}, err
	}
	defer rc.Close() //nolint:errcheck // a read-only zip entry has nothing to flush
	root, hold, err := p.parsePart(ctx, name, office.NewTokenReader(rc, limits.BudgetFrom(ctx)), understood, false)
	if err != nil {
		err = fmt.Errorf("parsing %s: %w", warn.Shown(name), err)
		// Kept whatever the part's size: a caller that goes on without the
		// part, such as the relationships of a sheet of hyperlinks, asks for
		// it again each time. A cancellation says nothing about the part.
		if errors.Is(err, office.ErrMalformed) && ctx.Err() == nil {
			p.keep(key, nil, err)
		}
		return nil, office.TreeHold{}, err
	}
	if office.PaddedPart(rc.n, &hold) {
		p.keep(key, root, nil)
		hold = office.TreeHold{} // kept as long as the package
	}
	return root, hold, nil
}

// FirstChild returns the first element in the root of the part name, XML or
// binary ([Package.ReadBinary]), without what it holds, for a caller that needs
// none of a part that may hold much more. It reads the part no further, and
// fails as [Package.ParseXML] does for what comes before. An element of markup
// compatibility is passed over for the first it holds.
func (p *Package) FirstChild(ctx context.Context, name string) (*Element, error) {
	rc, err := p.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer rc.Close() //nolint:errcheck // a read-only zip entry has nothing to flush
	el, _, err := p.parsePart(ctx, name, office.NewTokenReader(rc, limits.BudgetFrom(ctx)), nil, true)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", warn.Shown(name), err)
	}
	return el, nil
}

// parsePart parses the part name, which in reads, or has its binary records
// read: a part says which it is by its first bytes, whatever its name and its
// content type. With first set it reads to the first element in the root, and
// returns that one ([Package.FirstChild]).
func (p *Package) parsePart(ctx context.Context, name string, in *office.TokenReader, understood []string, first bool) (*Element, office.TreeHold, error) {
	if p.binary.Begins == nil || !p.binary.Begins(in.Peek(BinaryHead)) {
		return parse(ctx, in, understood, p.elements, first)
	}
	if err := p.countBinary(name); err != nil {
		return nil, office.TreeHold{}, err
	}
	charge := NewTreeCharge(limits.BudgetFrom(ctx), p.elements)
	root, err := p.binary.Read(ctx, name, in, charge, first)
	if err != nil {
		return nil, office.TreeHold{}, err
	}
	hold, err := charge.Hold()
	if err != nil {
		return nil, office.TreeHold{}, err
	}
	return root, hold, nil
}

// keep keeps what the part of key was parsed into.
func (p *Package) keep(key string, root *Element, err error) {
	if p.kept == nil {
		p.kept = map[string]parsedPart{}
	}
	p.kept[key] = parsedPart{root, err}
}

// Parse parses data as [Package.ParseXML] does a part.
func Parse(ctx context.Context, data []byte, understood []string) (*Element, error) {
	n := 0
	root, _, err := parse(ctx, office.NewTokenReader(bytes.NewReader(data), limits.BudgetFrom(ctx)), understood, &n, false)
	return root, err
}

// tokensPerCheck is how many tokens the parser reads between two checks of
// the context.
const tokensPerCheck = 4096

// errDocType reports a document type declaration, which no OOXML part
// carries and which could name external entities.
var errDocType = errors.New("a document type declaration")

// openTextStep is how many bytes of an element's character data the
// parser gathers before it counts them, while the element is still open.
const openTextStep = 1 << 20

// parseFrame is an element the parser has opened and not closed. Its
// character data is its first token's string, and once a second token
// comes, comments or processing instructions between them, gathered in
// more until the element ends, so a text split into many tokens is copied
// once, not once a token. counted is how much of it the parse's
// [TreeCharge] has counted.
type parseFrame struct {
	el      *Element
	ns      *scope
	raw     xml.Name
	text    string
	more    []byte
	split   bool
	counted int
	// first is where el's children start among those of the open elements.
	first int
}

// scope is the namespaces an element declares, by prefix, in those of the
// elements around it. Only the elements that declare one have their own.
type scope struct {
	uris  map[string]string
	outer *scope
}

// uri returns the namespace prefix stands for in s.
func (s *scope) uri(prefix string) (string, bool) {
	for ; s != nil; s = s.outer {
		if uri, ok := s.uris[prefix]; ok {
			return uri, true
		}
	}
	return "", false
}

// size returns the bytes of character data f holds.
func (f *parseFrame) size() int {
	if f.split {
		return len(f.more)
	}
	return len(f.text)
}

// blank reports whether f holds only whitespace.
func (f *parseFrame) blank() bool {
	if f.split {
		return len(bytes.TrimSpace(f.more)) == 0
	}
	return strings.TrimSpace(f.text) == ""
}

// parse is [Parse] over in, with the package's element count, to the first
// element in the root when first is set, and that one alone. It returns what
// the tree holds of the memory budget.
func parse(ctx context.Context, in *office.TokenReader, understood []string, count *int, first bool) (*Element, office.TreeHold, error) {
	tokens := 0
	dec := xml.NewDecoder(in)
	dec.Strict = true
	dec.CharsetReader = charsetReader
	tree := NewTreeCharge(limits.BudgetFrom(ctx), count)
	// The first frame stands for the document, which holds the root.
	stack := []parseFrame{{ns: &scope{uris: map[string]string{"xml": "http://www.w3.org/XML/1998/namespace"}}}}
	// kids holds the children of the open elements, those of each after
	// those of the ones around it, so an element takes its own when it ends,
	// in one slice of their number.
	var kids []*Element
	for {
		tok, err := dec.RawToken()
		if err == io.EOF { // a failed read may wrap it
			break
		}
		if errors.Is(err, limits.ErrInputTooLarge) || errors.Is(err, office.ErrMalformed) {
			return nil, office.TreeHold{}, err
		}
		if err != nil {
			return nil, office.TreeHold{}, fmt.Errorf("%w: %w", office.ErrMalformed, err)
		}
		in.Mark()
		if tokens++; tokens%tokensPerCheck == 0 {
			if err := ctx.Err(); err != nil {
				return nil, office.TreeHold{}, err
			}
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if err := tree.Element(len(stack)); err != nil {
				return nil, office.TreeHold{}, err
			}
			parent := &stack[len(stack)-1]
			ns := parent.ns
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					if ns == parent.ns {
						ns = &scope{uris: map[string]string{}, outer: parent.ns}
					}
					prefix := a.Name.Local
					if a.Name.Space == "" {
						prefix = ""
					}
					ns.uris[prefix] = normalizeNS(a.Value)
				}
			}
			el := &Element{Space: resolvePrefix(ns, t.Name.Space, true), Local: t.Name.Local}
			// The decoder makes a slice for each tag and drops it, so an
			// element that declares no namespace filters that one in place.
			// One that does copies what it keeps, not to hold the rest.
			if ns == parent.ns && len(t.Attr) > 0 {
				el.Attrs = t.Attr[:0]
			}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					continue
				}
				a.Name.Space = resolvePrefix(ns, a.Name.Space, false)
				el.Attrs = append(el.Attrs, a)
				if err := tree.Text(len(a.Value)); err != nil {
					return nil, office.TreeHold{}, err
				}
			}
			if el.Is(NSMC, "Choice") {
				// Requires lists prefixes in the scope of the Choice.
				var uris []string
				for prefix := range strings.FieldsSeq(attrOr(el, "Requires")) {
					uris = append(uris, resolvePrefix(ns, prefix, false))
				}
				el.Attrs = append(el.Attrs, xml.Attr{Name: xml.Name{Local: requiresURIs}, Value: strings.Join(uris, " ")})
			}
			if first && len(stack) > 1 && el.Space != NSMC {
				hold, err := tree.Hold()
				return el, hold, err
			}
			if len(kids) == parent.first && parent.blank() {
				*parent = parseFrame{el: parent.el, ns: parent.ns, raw: parent.raw, first: parent.first}
			}
			kids = append(kids, el)
			stack = append(stack, parseFrame{el: el, ns: ns, raw: t.Name, first: len(kids)})
		case xml.EndElement:
			if len(stack) <= 1 {
				return nil, office.TreeHold{}, fmt.Errorf("%w: unbalanced end element", office.ErrMalformed)
			}
			top := stack[len(stack)-1]
			if top.raw != t.Name {
				return nil, office.TreeHold{}, fmt.Errorf("%w: end element %s:%s does not close %s:%s", office.ErrMalformed, warn.Shown(t.Name.Space), warn.Shown(t.Name.Local), warn.Shown(top.raw.Space), warn.Shown(top.raw.Local))
			}
			el := top.el
			if err := tree.Text(top.size() - top.counted); err != nil {
				return nil, office.TreeHold{}, err
			}
			el.Text = top.text
			if top.split {
				el.Text = string(top.more)
			}
			if len(kids) > top.first {
				el.Children = slices.Clone(kids[top.first:])
				kids = kids[:top.first]
			}
			stack = stack[:len(stack)-1]
			if el.Is(NSMC, "AlternateContent") {
				// el is the last child of its parent so far.
				kids = append(kids[:len(kids)-1], chooseAlternate(el, understood)...)
			}
		case xml.CharData:
			cur := &stack[len(stack)-1]
			if len(kids) > cur.first && len(bytes.TrimSpace(t)) == 0 {
				continue
			}
			switch {
			case cur.split:
				cur.more = append(cur.more, t...)
			case cur.text == "":
				cur.text = string(t)
			default:
				cur.more = append(append(make([]byte, 0, 2*(len(cur.text)+len(t))), cur.text...), t...)
				cur.text, cur.split = "", true
			}
			if n := cur.size() - cur.counted; n >= openTextStep {
				if err := tree.Text(n); err != nil {
					return nil, office.TreeHold{}, err
				}
				cur.counted = cur.size()
			}
		case xml.Directive:
			if bytes.HasPrefix(bytes.TrimSpace(t), []byte("DOCTYPE")) {
				return nil, office.TreeHold{}, fmt.Errorf("%w: %w", office.ErrMalformed, errDocType)
			}
		}
	}
	if len(stack) != 1 {
		return nil, office.TreeHold{}, fmt.Errorf("%w: unclosed element", office.ErrMalformed)
	}
	hold, err := tree.Hold()
	if err != nil {
		return nil, office.TreeHold{}, err
	}
	if len(kids) > 0 {
		return kids[0], hold, nil
	}
	return nil, office.TreeHold{}, fmt.Errorf("%w: no root element", office.ErrMalformed)
}

// charsetReader passes through a part whose declaration names UTF-8 or
// UTF-16, the two encodings of XML content (ECMA-376 Part 2, M1.17): the
// token reader has decoded UTF-16 by its byte order mark, which XML 1.0,
// 4.3.3 requires of it. Any other name fails with office.ErrMalformed.
func charsetReader(label string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "utf-8", "utf8", "utf-16", "utf16", "utf-16le", "utf-16be":
		return input, nil
	}
	return nil, fmt.Errorf("%w: the XML encoding is not UTF-8 or UTF-16", office.ErrMalformed)
}

// requiresURIs is the attribute the parser adds to an mc:Choice: the
// namespace URIs its Requires prefixes stand for.
const requiresURIs = "\x00requires"

// chooseAlternate returns what an mc:AlternateContent stands for: the
// children of its first Choice whose required namespaces are all
// understood, else of its Fallback, else nothing (ECMA-376 Part 3,
// 10.2.1).
func chooseAlternate(ac *Element, understood []string) []*Element {
	for _, c := range ac.Children {
		if !c.Is(NSMC, "Choice") {
			continue
		}
		uris, _ := c.Attr(requiresURIs)
		ok := uris != ""
		for u := range strings.FieldsSeq(uris) {
			if !contains(understood, u) {
				ok = false
				break
			}
		}
		if ok {
			return c.Children
		}
	}
	if fb := ac.Child(NSMC, "Fallback"); fb != nil {
		return fb.Children
	}
	return nil
}

// contains reports whether list holds s.
func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}

// resolvePrefix returns the namespace URI prefix stands for in scope ns:
// the default namespace for an element without prefix, no namespace for
// an attribute without one, the prefix itself when it is undeclared.
func resolvePrefix(ns *scope, prefix string, element bool) string {
	if prefix == "" && !element {
		return ""
	}
	if uri, ok := ns.uri(prefix); ok {
		return uri
	}
	return prefix
}

// GraphicURI returns the uri of a graphicData element (ECMA-376 Part 1,
// 20.1.2.2.17), which names the kind of its graphic as a namespace, in its
// Transitional form: a Strict document names it by the Strict namespace
// (ISO/IEC 29500-1:2016, 20.1.2.2.17 and Annex A), which the parser maps
// for element names and not for attribute values. "" for a nil element or
// one without a uri.
func GraphicURI(data *Element) string {
	v, _ := data.Attr("uri")
	return normalizeNS(v)
}

// normalizeNS maps an ISO/IEC 29500 Strict namespace to its Transitional
// form: http://purl.oclc.org/ooxml/<area>/<name> is
// http://schemas.openxmlformats.org/<area>/2006/<name>.
func normalizeNS(uri string) string {
	rest, ok := strings.CutPrefix(uri, strictNSPrefix)
	if !ok {
		return uri
	}
	area, name, ok := strings.Cut(rest, "/")
	if !ok {
		return uri
	}
	return "http://schemas.openxmlformats.org/" + area + "/2006/" + name
}
