package ooxml

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/offcrypto"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// cfbSignature starts a compound file (MS-CFB, 2.2): an encrypted OOXML
// package (MS-OFFCRYPTO, 2.3.4) or a binary Office document.
var cfbSignature = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// The relationship types the converters follow (ECMA-376 Part 1, 15.2;
// Part 2, 8.3 for the core properties).
const (
	RelOfficeDocument = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
	RelCoreProperties = "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties"
	RelStyles         = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles"
	RelNumbering      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/numbering"
	RelSettings       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/settings"
	RelWebSettings    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/webSettings"
	RelFontTable      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/fontTable"
	RelTheme          = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme"
	RelHeader         = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/header"
	RelFooter         = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer"
	RelFootnotes      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/footnotes"
	RelEndnotes       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/endnotes"
	RelImage          = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"
	RelHyperlink      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink"
	// RelTable is that of a table part (ECMA-376 Part 1, 12.3.21).
	RelTable = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/table"
	// RelPivotRecords is that of a pivot cache to its records (ECMA-376
	// Part 1, 12.3.13).
	RelPivotRecords = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/pivotCacheRecords"
	RelComments     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments"
	// RelCommentsExtended names Word's part of the threads and resolution
	// of a document's comments ([MS-DOCX] 2.3.3).
	RelCommentsExtended = "http://schemas.microsoft.com/office/2011/relationships/commentsExtended"
)

// strictRelPrefix and transitionalRelPrefix are the relationship type
// prefixes of ISO/IEC 29500 Strict and Transitional (ISO/IEC 29500-1,
// Annex A).
const (
	strictRelPrefix       = "http://purl.oclc.org/ooxml/officeDocument/relationships/"
	transitionalRelPrefix = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
)

// Package is an opened OPC package (ECMA-376 Part 2). It is not safe for
// concurrent use. See the package documentation for its caps.
type Package struct {
	// entries maps a part name, lower-cased without its leading slash
	// (part names compare case-insensitively, ECMA-376 Part 2, 9.1.1.1.2),
	// to its zip entry.
	entries   map[string]*zip.File
	defaults  map[string]string
	overrides map[string]string
	rels      map[string][]Relationship
	// relIndex finds the relationships of rels that a part with many of them
	// is asked for again and again.
	relIndex map[string]*relIndex
	// elements counts the XML elements parsed, whose charges it paces, with
	// those of the packages opened from its parts ([Package.OpenPart]).
	elements *int
	// mem is the memory budget of the conversion that opened the package,
	// nil for none.
	mem *limits.Budget
	// built holds the parts of a package made in memory ([NewPackage]).
	built built
	// kept holds what each part that is not parsed again was parsed into, by
	// [treeKey]: a padded one ([office.PaddedPart]), a malformed one, and one
	// [Package.ParseXML] was asked for twice. asked holds those it was asked
	// for once.
	kept   map[string]parsedPart
	asked  map[string]bool
	charts chartMemo
	// report takes the warnings of what the package cannot give, and stop
	// says whether an error ends the conversion and keeps it
	// ([Package.ReportTo]).
	report func(code warn.Code, effect warn.Effect, msg string)
	stop   func(error) bool
	// binary reads the parts that are no XML ([Package.ReadBinary]).
	binary BinaryReader
	// parsed counts the compressed bytes of the parts parsed, and counted
	// holds the binary ones it has ([Package.countBinary]).
	parsed  office.ParsedBytes
	counted map[*zip.File]bool
}

// BinaryReader reads the parts of a package that are saved as binary records
// in the place of XML, as a binary workbook saves its own ([MS-XLSB] 2.1.7).
type BinaryReader struct {
	// Begins reports whether head, the first [BinaryHead] bytes of a part,
	// begins one that Read reads.
	Begins func(head []byte) bool
	// Read reads such a part, of that name, into the element tree of its XML
	// form, counting the tree in charge. It fails with office.ErrMalformed
	// for records that do not hold together. With first set it reads to the
	// first element in the root, and returns that one ([Package.FirstChild]).
	Read func(ctx context.Context, name string, in *office.TokenReader, charge *TreeCharge, first bool) (*Element, error)
}

// BinaryHead is how many bytes tell a binary part from XML: the longest type
// of a record ([MS-XLSB] 2.1.4).
const BinaryHead = 2

// ReadBinary makes p read its binary parts by r, so that whoever asks for one
// ([Package.ParseXML]) is given the tree of its XML form.
func (p *Package) ReadBinary(r BinaryReader) { p.binary = r }

// countBinary counts the binary part name among those parsed. Its extension
// tells it from no embedded object, so the count of the package's names
// ([office.CountParsedBytes]) leaves it to its first bytes. A part read again
// counts once, as one of XML does. It fails with limits.ErrInputTooLarge past
// the cap.
func (p *Package) countBinary(name string) error {
	f := p.entry(name)
	if f == nil || p.counted[f] || office.ParsedPart(f.Name) {
		return nil
	}
	p.counted[f] = true
	return p.parsed.Add(f.CompressedSize64)
}

// ReportTo makes p warn, through report, of the relationships parts that do
// not parse and of the pictures it cannot give, whichever call meets them; an
// error stop takes ends the conversion, and is not reported. A package opened
// from a part of p reports to nothing until it is told to.
func (p *Package) ReportTo(report func(code warn.Code, effect warn.Effect, msg string), stop func(error) bool) {
	p.report, p.stop = report, stop
}

// warn reports a warning, if p has whom to report to.
func (p *Package) warn(code warn.Code, effect warn.Effect, msg string) {
	if p.report != nil {
		p.report(code, effect, msg)
	}
}

// fail warns of what err makes p leave out, unless err ends the conversion.
func (p *Package) fail(err error, code warn.Code, msg string) {
	if p.stop != nil && !p.stop(err) {
		p.warn(code, warn.Omitted, msg)
	}
}

// parsedPart is what a part was parsed into.
type parsedPart struct {
	root *Element
	err  error
}

// Relationship is one relationship of a package or a part (ECMA-376
// Part 2, 9.3).
type Relationship struct {
	// ID is the relationship's Id, Type its type, Strict ones in their
	// Transitional name.
	ID   string
	Type string
	// Target is the target part's name, absolute and without its leading
	// slash, or the URI as written for an external target.
	Target string
	// External marks a target outside the package (TargetMode External).
	External bool
	// Fragment is what an internal target names after its #, "" for
	// none: a place in a part rather than the part, as a hyperlink to a
	// place in a workbook names it (Target="#Sheet2!A1").
	Fragment string
}

// Open opens the package data holds. It fails with office.ErrEncrypted
// for a compound file, an encrypted package that needs a password first,
// with office.ErrMalformed for anything else that is not a zip archive,
// names one part twice or holds no content types. Its entries and its content
// types are read under ctx and its memory budget.
func Open(ctx context.Context, data []byte) (*Package, error) {
	return open(ctx, office.NewSource(data), new(int), 0)
}

// OpenSource opens the package src holds, as [Open] opens data, reading
// a zip package where it lies: in memory or in its temp file. A compound
// file is read whole and decrypted with password first (MS-OFFCRYPTO,
// 2.3.4.4), failing as offcrypto.OpenOOXML fails. maxParsed caps the
// compressed bytes of the parts a conversion parses
// (office.ParsedBytes) and the size of a source that is no zip
// archive (office.CheckWholeSource), zero for no cap; past it, it fails
// with limits.ErrInputTooLarge.
func OpenSource(ctx context.Context, src *office.Source, password string, maxParsed int64) (*Package, error) {
	if offcrypto.IsZip(src.Head(4)) {
		return open(ctx, src, new(int), maxParsed)
	}
	if err := office.CheckWholeSource(src.Size(), maxParsed); err != nil {
		return nil, err
	}
	data, err := src.Bytes(ctx)
	if err != nil {
		return nil, err
	}
	if data, err = offcrypto.OpenOOXML(ctx, data, password); err != nil {
		return nil, err
	}
	return open(ctx, office.NewSource(data), new(int), maxParsed)
}

// OpenPart opens the package held in the part name of p, as [Open] opens
// data, charging its bytes to the memory budget. It fails as
// [Package.Read] fails on the part, then as [Open] fails.
func (p *Package) OpenPart(ctx context.Context, name string) (*Package, error) {
	data, err := p.Read(ctx, name)
	if err != nil {
		return nil, err
	}
	if err := p.mem.Charge(int64(len(data)), "embedded packages"); err != nil {
		return nil, err
	}
	return open(ctx, office.NewSource(data), p.elements, 0)
}

// open is [Open] of src counting its elements in elements, its parsed
// parts held to maxParsed compressed bytes.
func open(ctx context.Context, src *office.Source, elements *int, maxParsed int64) (*Package, error) {
	if bytes.HasPrefix(src.Head(len(cfbSignature)), cfbSignature) {
		return nil, fmt.Errorf("%w: a compound file, not a zip package", office.ErrEncrypted)
	}
	mem := limits.BudgetFrom(ctx)
	zr, err := office.OpenZip(mem, src, src.Size())
	if err != nil {
		return nil, err
	}
	parsed, err := office.CountParsedBytes(zr.File, maxParsed)
	if err != nil {
		return nil, err
	}
	p := &Package{
		entries:   make(map[string]*zip.File, len(zr.File)),
		defaults:  map[string]string{},
		overrides: map[string]string{},
		rels:      map[string][]Relationship{},
		elements:  elements,
		mem:       mem,
		parsed:    parsed,
		counted:   map[*zip.File]bool{},
	}
	for _, f := range zr.File {
		name := partKey(f.Name)
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		if _, dup := p.entries[name]; dup {
			// ECMA-376 Part 2, 9.1.1.1.2 (M1.12): a package holds no two
			// equivalent part names, and no reader recognises one that
			// does. Zip readers pick the first entry or the last, so two
			// readers would print two documents: the package is refused.
			return nil, fmt.Errorf("%w: two zip entries name the part %s", office.ErrMalformed, warn.Shown(f.Name))
		}
		p.entries[name] = f
	}
	if err := p.readContentTypes(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

// partKey normalises a part name or zip entry name into a map key.
func partKey(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	return strings.ToLower(strings.TrimPrefix(name, "/"))
}

// entry returns the zip entry of a part name, trying the name as written
// then percent-decoded (part names are URIs, ECMA-376 Part 2, 9.1.1).
func (p *Package) entry(name string) *zip.File {
	if f := p.entries[partKey(name)]; f != nil {
		return f
	}
	if u, err := url.PathUnescape(name); err == nil {
		return p.entries[partKey(u)]
	}
	return nil
}

// Has reports whether the package holds the part name.
func (p *Package) Has(name string) bool { return p.entry(name) != nil || p.built.has(name) }

// Read returns the bytes of the part name. It fails with [ErrNoPart] for a
// part the package does not hold or holds as a tree alone
// ([Package.AddTree]), with limits.ErrInputTooLarge past what the memory
// budget has left ([office.ReadEntry]), with office.ErrMalformed for an
// entry that does not inflate, and with ctx's error when ctx ends first.
func (p *Package) Read(ctx context.Context, name string) ([]byte, error) {
	rc, err := p.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer rc.Close() //nolint:errcheck // a read-only zip entry has nothing to flush
	var compressed, size uint64
	if f := p.entry(name); f != nil {
		compressed, size = f.CompressedSize64, f.UncompressedSize64
	}
	data, err := office.ReadEntry(ctx, p.mem, rc, name, compressed, size)
	if err != nil {
		return nil, err // partReader's errors name the part already
	}
	return data, nil
}

// open opens the part name for reading as it inflates: the reader fails
// with limits.ErrInputTooLarge once the part passes office.EntryRoom, and
// with office.ErrMalformed for an entry that does not inflate. A declared
// size past it is refused before anything is inflated.
func (p *Package) open(ctx context.Context, name string) (*partReader, error) {
	f := p.entry(name)
	if f == nil {
		if rc := p.builtPart(ctx, name); rc != nil {
			return rc, nil
		}
		return nil, fmt.Errorf("%w: %s", ErrNoPart, warn.Shown(name))
	}
	room := office.EntryRoom(p.mem)
	if f.UncompressedSize64 > uint64(room) { //nolint:gosec // fits uint64: a limit is positive
		return nil, office.EntryTooLarge(p.mem, name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: opening part %s: %w", office.ErrMalformed, name, err)
	}
	return &partReader{ctx: ctx, rc: rc, p: p, name: name, limit: room}, nil
}

// partReader reads a part as it inflates, failing one byte past limit,
// whatever the entry's header declares, and once ctx ends.
type partReader struct {
	ctx   context.Context //nolint:containedctx // lives for one reading of the part
	rc    io.ReadCloser
	p     *Package
	name  string
	limit int64
	n     int64
}

func (r *partReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.n > r.limit {
		return 0, office.EntryTooLarge(r.p.mem, r.name)
	}
	if room := r.limit + 1 - r.n; int64(len(b)) > room {
		b = b[:room]
	}
	n, err := r.rc.Read(b)
	r.n += int64(n)
	if r.n > r.limit {
		return n, office.EntryTooLarge(r.p.mem, r.name)
	}
	if err != nil && err != io.EOF { // a failed read may wrap it
		return n, fmt.Errorf("%w: reading part %s: %w", office.ErrMalformed, r.name, err)
	}
	return n, err // io.EOF ends the part and must stay unwrapped
}

func (r *partReader) Close() error { return r.rc.Close() }

// ContentType returns the content type of the part name: its Override,
// else the Default of its extension, "" for none (ECMA-376 Part 2, 10.1.2).
func (p *Package) ContentType(name string) string {
	key := "/" + partKey(name)
	if ct, ok := p.overrides[key]; ok {
		return ct
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(key), "."))
	return p.defaults[ext]
}

// readContentTypes reads [Content_Types].xml (ECMA-376 Part 2, 10.1.2).
func (p *Package) readContentTypes(ctx context.Context) error {
	if !p.Has("[Content_Types].xml") {
		return fmt.Errorf("%w: no [Content_Types].xml", office.ErrMalformed)
	}
	root, err := p.ParseXML(ctx, "[Content_Types].xml", nil)
	if err != nil {
		return err
	}
	for _, c := range root.Children {
		switch c.Local {
		case "Default":
			if ext, ok := c.Attr("Extension"); ok {
				p.defaults[strings.ToLower(ext)] = attrOr(c, "ContentType")
			}
		case "Override":
			if name, ok := c.Attr("PartName"); ok {
				p.overrides["/"+partKey(name)] = attrOr(c, "ContentType")
			}
		}
	}
	return nil
}

// Relationships returns the relationships of the part source, or of the
// package for source "" (ECMA-376 Part 2, 9.3.2: the part's relationships
// part sits in a _rels folder beside it), in document order; none when
// the relationships part is missing. Internal targets are resolved
// against source. The relationships part is parsed under ctx and its
// memory budget, and one that does not parse is reported ([Package.ReportTo]).
// Once it parses, later calls return the same list, which the caller must not
// modify.
func (p *Package) Relationships(ctx context.Context, source string) ([]Relationship, error) {
	return p.relationships(ctx, source, partKey(source))
}

// relationships is [Package.Relationships] of source, whose [partKey] is key.
func (p *Package) relationships(ctx context.Context, source, key string) ([]Relationship, error) {
	if rels, ok := p.rels[key]; ok {
		return rels, nil
	}
	dir, file := path.Split(key)
	relsName := dir + "_rels/" + file + ".rels"
	if !p.Has(relsName) {
		p.rels[key] = nil
		return nil, nil
	}
	root, err := p.ParseXML(ctx, relsName, nil)
	if err != nil {
		p.fail(err, warn.PartMalformed, fmt.Sprintf("the relationships of %s do not parse; the parts they lead to are left out: %v", warn.Shown(source), err))
		return nil, err
	}
	// Counted first: the list is kept as long as the package, at its size.
	n := 0
	for _, c := range root.Children {
		if c.Local == "Relationship" {
			n++
		}
	}
	var rels []Relationship
	if n > 0 {
		rels = make([]Relationship, 0, n)
	}
	for _, c := range root.Children {
		if c.Local != "Relationship" {
			continue
		}
		r := Relationship{ID: attrOr(c, "Id"), Type: normalizeRelType(attrOr(c, "Type")), Target: attrOr(c, "Target")}
		if strings.EqualFold(attrOr(c, "TargetMode"), "External") {
			r.External = true
		} else {
			if _, frag, ok := strings.Cut(r.Target, "#"); ok {
				r.Fragment = frag
			}
			r.Target = ResolveTarget(source, r.Target)
		}
		rels = append(rels, r)
	}
	p.rels[key] = rels
	return rels, nil
}

// normalizeRelType maps a Strict relationship type to its Transitional
// name.
func normalizeRelType(t string) string {
	rest, ok := strings.CutPrefix(t, strictRelPrefix)
	switch {
	case !ok:
		return t
	case rest == "metadata/core-properties":
		return RelCoreProperties
	}
	return transitionalRelPrefix + rest
}

// ResolveTarget resolves the internal relationship target against the
// part source (ECMA-376 Part 2, 9.3.3.1: a relative reference resolves
// against the source part's URI), returning a part name without its
// leading slash.
func ResolveTarget(source, target string) string {
	target = strings.ReplaceAll(target, `\`, "/")
	if i := strings.IndexAny(target, "#?"); i >= 0 {
		target = target[:i]
	}
	if !strings.HasPrefix(target, "/") {
		target = "/" + path.Dir(strings.TrimPrefix(source, "/")) + "/" + target
	}
	return strings.TrimPrefix(path.Clean(target), "/")
}

// RelationshipByID returns the relationship of source with the id, false
// when there is none or [Package.Relationships] fails.
func (p *Package) RelationshipByID(ctx context.Context, source, id string) (Relationship, bool) {
	key := partKey(source)
	rels, err := p.relationships(ctx, source, key)
	if err != nil {
		return Relationship{}, false
	}
	i, ok := p.indexOf(key, rels).byID[id]
	if !ok {
		return Relationship{}, false
	}
	return rels[i], true
}

// relIndex holds, for the relationships of a part, the first of each id and
// the target of the first internal one of each type that the package holds.
type relIndex struct {
	byID   map[string]int
	byType map[string]string
}

// indexOf returns the index of rels, the relationships of the part of key,
// made once.
func (p *Package) indexOf(key string, rels []Relationship) *relIndex {
	if x, ok := p.relIndex[key]; ok {
		return x
	}
	x := &relIndex{byID: make(map[string]int, len(rels)), byType: map[string]string{}}
	for i, r := range rels {
		if _, dup := x.byID[r.ID]; !dup {
			x.byID[r.ID] = i
		}
		if _, dup := x.byType[r.Type]; !dup && !r.External && p.Has(r.Target) {
			x.byType[r.Type] = r.Target
		}
	}
	if p.relIndex == nil {
		p.relIndex = map[string]*relIndex{}
	}
	p.relIndex[key] = x
	return x
}

// RelatedPart returns the target of source's first internal relationship
// of type relType that the package holds, "" for none or when
// [Package.Relationships] fails.
func (p *Package) RelatedPart(ctx context.Context, source, relType string) string {
	key := partKey(source)
	rels, err := p.relationships(ctx, source, key)
	if err != nil {
		return ""
	}
	return p.indexOf(key, rels).byType[relType]
}

// MainPart returns the package's main part, the target of its
// officeDocument relationship (ECMA-376 Part 1, 11.3.10). It fails with
// office.ErrMalformed when there is none or the package does not hold its
// target, and as [Package.Relationships] fails.
func (p *Package) MainPart(ctx context.Context) (string, error) {
	rels, err := p.Relationships(ctx, "")
	if err != nil {
		return "", err
	}
	for _, r := range rels {
		if r.Type == RelOfficeDocument && !r.External {
			if !p.Has(r.Target) {
				return "", fmt.Errorf("%w: main part %s missing", office.ErrMalformed, warn.Shown(r.Target))
			}
			return r.Target, nil
		}
	}
	return "", fmt.Errorf("%w: no officeDocument relationship", office.ErrMalformed)
}

// Parts returns the names of the zip entries that are parts, sorted. It
// lists none of the parts added in memory ([NewPackage]).
func (p *Package) Parts() []string {
	out := make([]string, 0, len(p.entries))
	for _, f := range p.entries {
		out = append(out, strings.TrimPrefix(strings.ReplaceAll(f.Name, `\`, "/"), "/"))
	}
	sort.Strings(out)
	return out
}

// IsMissing reports an error of [Package.Read] or [Package.ParseXML] for a
// part the package does not hold.
func IsMissing(err error) bool { return errors.Is(err, ErrNoPart) }
