package compliance

import (
	"context"
	"slices"
	"sync"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/internal/typography/cff"
	"github.com/gotenberg/litho/pkg/internal/typography/truetype"
)

// fontProgram is an embedded font program in the form a font reads it
// ([ProgramAsFontReadsIt]), with what the rules derive from its bytes: each
// table is worked out when a rule first asks for it, then shared. A program
// serves every font and page that embeds it, and the check groups read it at
// once, so nobody writes to its bytes or to a table it returns.
//
// A table is made once, under the context of the rule that asks first. One an
// ended context cut short stays short: the run that keeps the program then
// ends with that context's error, and no other reads it.
type fontProgram struct {
	data []byte
	// kept counts for the run what the program holds, nil for a program no
	// run keeps.
	kept *keptProgram

	// cffTable and trueType are the readings of an sfnt that differ from it.
	cffTable derived[*fontProgram]
	trueType derived[*fontProgram]

	readable        [3]derived[bool] // by the index of the key in fontProgramKeys
	metricsReadable derived[bool]
	openTypeCFF     derived[bool]

	em            derived[uint16]
	widths        derived[map[uint16]float64]
	cidWidths     derived[map[uint16]float64]
	codeToGID     derived[map[uint16]uint16]
	symbolCodes   derived[symbolCodes]
	cmapSubtables derived[cmapSubtables]
	names         derived[map[uint16]string]
	nameToGID     derived[map[string]uint16]
	glyphCount    derived[int]
	metricCount   derived[int]

	validCIDs     derived[map[uint16]bool]
	emptyGlyphs   derived[emptyCharStrings]
	nameKeyed     derived[nameKeyedGlyphs]
	cffEncoding   derived[map[byte]string]
	cffPredefined derived[map[byte]string]

	type1Widths        derived[map[string]float64]
	type1Scale         derived[float64]
	type1Encoding      derived[*[256]string]
	type1EncodingNames derived[map[byte]string]
	type1Builtin       derived[map[byte]string]
	type1Filled        derived[bool]
}

// symbolCodes, cmapSubtables, emptyCharStrings and nameKeyedGlyphs hold what
// [truetype.SymbolCharCodeToGID], [truetype.CmapSubtables],
// [cff.EmptyCharStrings] and [typography.ExtractNameKeyedCFFGlyphs] return.
type (
	symbolCodes struct {
		codeToGID map[uint16]uint16
		err       error
	}
	cmapSubtables struct {
		list []truetype.CmapSubtable
		err  error
	}
	emptyCharStrings struct {
		defaultWidthX float64
		cidKeyed, ok  bool
	}
	nameKeyedGlyphs struct {
		glyphs        int
		defaultWidthX float64
		ok            bool
	}
)

// fontProgramKeys are the font descriptor's keys for an embedded program, in
// the order [embeddedFontProgram] tries them.
var fontProgramKeys = [...]ast.PdfName{"FontFile2", "FontFile3", "FontFile"}

// derived is a value worked out once from the bytes of a [fontProgram].
type derived[T any] struct {
	once  sync.Once
	value T
}

// from returns d's value, which the first call makes with read from the bytes
// of p. size returns what the value holds in memory, for the run that keeps p
// to count, and is nil for a value that holds nothing of its own.
func (d *derived[T]) from(ctx context.Context, p *fontProgram, read func(data []byte) T, size func(T) int64) T {
	d.once.Do(func() {
		d.value = read(p.data)
		if size != nil {
			p.kept.hold(ctx, size(d.value))
		}
	})
	return d.value
}

// newFontProgram returns the program of the bytes data, which no run keeps.
func newFontProgram(data []byte) *fontProgram {
	return &fontProgram{data: data}
}

// as returns p in the form the font whose /Subtype is fontSub reads it; see
// [ProgramAsFontReadsIt].
func (p *fontProgram) as(ctx context.Context, fontSub string) *fontProgram {
	if !isSfntFontProgram(p.data) {
		return p
	}
	var reading *derived[*fontProgram]
	switch fontSub {
	case "Type1", "MMType1", "CIDFontType0":
		reading = &p.cffTable
	case "TrueType", "CIDFontType2":
		reading = &p.trueType
	default:
		return p
	}
	return reading.from(ctx, p, func(data []byte) *fontProgram {
		read := ProgramAsFontReadsIt(fontSub, data)
		if len(read) == len(data) && &read[0] == &data[0] {
			return p
		}
		return &fontProgram{data: read, kept: p.kept}
	}, func(r *fontProgram) int64 {
		if r == p {
			return 0
		}
		return int64(len(r.data)) + fontProgramBytes
	})
}

// readableAs reports whether veraPDF's parser finishes the program under the
// font descriptor key that embeds it; see [fontProgramReadable].
func (p *fontProgram) readableAs(ctx context.Context, key ast.PdfName) bool {
	i := slices.Index(fontProgramKeys[:], key)
	if i < 0 {
		return fontProgramReadable(key, p.data)
	}
	return p.readable[i].from(ctx, p, func(data []byte) bool { return fontProgramReadable(key, data) }, nil)
}

// sfntMetricsReadable is [sfntMetricsReadable] for the program.
func (p *fontProgram) sfntMetricsReadable(ctx context.Context) bool {
	return p.metricsReadable.from(ctx, p, sfntMetricsReadable, nil)
}

// openTypeCFFReadable is [openTypeCFFReadable] for the program.
func (p *fontProgram) openTypeCFFReadable(ctx context.Context) bool {
	return p.openTypeCFF.from(ctx, p, openTypeCFFReadable, nil)
}

// unitsPerEm is [FontProgramUnitsPerEm] for the program.
func (p *fontProgram) unitsPerEm(ctx context.Context) uint16 {
	return p.em.from(ctx, p, FontProgramUnitsPerEm, nil)
}

// glyphWidths is [typography.ExtractBinaryWidths] for the program.
func (p *fontProgram) glyphWidths(ctx context.Context) map[uint16]float64 {
	return p.widths.from(ctx, p, func(data []byte) map[uint16]float64 {
		return typography.ExtractBinaryWidths(ctx, data)
	}, tableBytes)
}

// cidGlyphWidths is [typography.ExtractCIDBinaryWidths] for the program.
func (p *fontProgram) cidGlyphWidths(ctx context.Context) map[uint16]float64 {
	return p.cidWidths.from(ctx, p, func(data []byte) map[uint16]float64 {
		return typography.ExtractCIDBinaryWidths(ctx, data)
	}, tableBytes)
}

// charCodeToGID is [typography.ExtractCharCodeToGID] for the program.
func (p *fontProgram) charCodeToGID(ctx context.Context) map[uint16]uint16 {
	return p.codeToGID.from(ctx, p, func(data []byte) map[uint16]uint16 {
		return typography.ExtractCharCodeToGID(ctx, data)
	}, tableBytes)
}

// symbolCharCodeToGID is [truetype.SymbolCharCodeToGID] for the program.
func (p *fontProgram) symbolCharCodeToGID(ctx context.Context) (map[uint16]uint16, error) {
	s := p.symbolCodes.from(ctx, p, func(data []byte) (s symbolCodes) {
		s.codeToGID, s.err = truetype.SymbolCharCodeToGID(ctx, data)
		return s
	}, func(s symbolCodes) int64 { return tableBytes(s.codeToGID) })
	return s.codeToGID, s.err
}

// cmapSubtableList is [truetype.CmapSubtables] for the program.
func (p *fontProgram) cmapSubtableList(ctx context.Context) ([]truetype.CmapSubtable, error) {
	s := p.cmapSubtables.from(ctx, p, func(data []byte) (s cmapSubtables) {
		s.list, s.err = truetype.CmapSubtables(data)
		return s
	}, func(s cmapSubtables) int64 { return int64(len(s.list)) * int64(unsafe.Sizeof(truetype.CmapSubtable{})) })
	return s.list, s.err
}

// glyphNames is [typography.ExtractGlyphNames] for the program.
func (p *fontProgram) glyphNames(ctx context.Context) map[uint16]string {
	return p.names.from(ctx, p, func(data []byte) map[uint16]string {
		return typography.ExtractGlyphNames(ctx, data)
	}, namesBytes)
}

// glyphNamed is [buildNameToGID] for the names of the program's glyphs: it
// holds every name the program gives a glyph.
func (p *fontProgram) glyphNamed(ctx context.Context) map[string]uint16 {
	return p.nameToGID.from(ctx, p, func([]byte) map[string]uint16 {
		return buildNameToGID(p.glyphNames(ctx))
	}, tableBytes)
}

// numGlyphs is [typography.ExtractNumGlyphs] for the program.
func (p *fontProgram) numGlyphs(ctx context.Context) int {
	return p.glyphCount.from(ctx, p, typography.ExtractNumGlyphs, nil)
}

// numberOfHMetrics is [typography.ExtractNumberOfHMetrics] for the program.
func (p *fontProgram) numberOfHMetrics(ctx context.Context) int {
	return p.metricCount.from(ctx, p, typography.ExtractNumberOfHMetrics, nil)
}

// charsetCIDs is [typography.ExtractValidCIDs] for the program.
func (p *fontProgram) charsetCIDs(ctx context.Context) map[uint16]bool {
	return p.validCIDs.from(ctx, p, typography.ExtractValidCIDs, tableBytes)
}

// emptyCharStrings is [cff.EmptyCharStrings] for the program.
func (p *fontProgram) emptyCharStrings(ctx context.Context) (defaultWidthX float64, cidKeyed, ok bool) {
	e := p.emptyGlyphs.from(ctx, p, func(data []byte) (e emptyCharStrings) {
		e.defaultWidthX, e.cidKeyed, e.ok = cff.EmptyCharStrings(data)
		return e
	}, nil)
	return e.defaultWidthX, e.cidKeyed, e.ok
}

// nameKeyedCFFGlyphs is [typography.ExtractNameKeyedCFFGlyphs] for the program.
func (p *fontProgram) nameKeyedCFFGlyphs(ctx context.Context) (glyphs int, defaultWidthX float64, ok bool) {
	g := p.nameKeyed.from(ctx, p, func(data []byte) (g nameKeyedGlyphs) {
		g.glyphs, g.defaultWidthX, g.ok = typography.ExtractNameKeyedCFFGlyphs(data)
		return g
	}, nil)
	return g.glyphs, g.defaultWidthX, g.ok
}

// cffEncodingNames is [typography.ExtractCFFEncodingNames] for the program.
func (p *fontProgram) cffEncodingNames(ctx context.Context) map[byte]string {
	return p.cffEncoding.from(ctx, p, typography.ExtractCFFEncodingNames, namesBytes)
}

// cffPredefinedEncodingNames is [typography.ExtractCFFPredefinedEncodingNames]
// for the program.
func (p *fontProgram) cffPredefinedEncodingNames(ctx context.Context) map[byte]string {
	return p.cffPredefined.from(ctx, p, typography.ExtractCFFPredefinedEncodingNames, namesBytes)
}

// type1AdvanceWidths is [typography.ExtractType1AdvanceWidths] for the program.
func (p *fontProgram) type1AdvanceWidths(ctx context.Context) map[string]float64 {
	return p.type1Widths.from(ctx, p, typography.ExtractType1AdvanceWidths, func(widths map[string]float64) int64 {
		n := tableBytes(widths)
		for name := range widths {
			n += int64(len(name))
		}
		return n
	})
}

// type1MatrixScale is the scale [typography.ExtractType1FontMatrixScale] gives
// the program.
func (p *fontProgram) type1MatrixScale(ctx context.Context) float64 {
	return p.type1Scale.from(ctx, p, func(data []byte) float64 {
		scale, _ := typography.ExtractType1FontMatrixScale(data)
		return scale
	}, nil)
}

// type1BuiltinEncoding is [typography.ExtractType1BuiltinEncoding] for the
// program.
func (p *fontProgram) type1BuiltinEncoding(ctx context.Context) *[256]string {
	return p.type1Encoding.from(ctx, p, func(data []byte) *[256]string {
		encoding := typography.ExtractType1BuiltinEncoding(data)
		return &encoding
	}, func(encoding *[256]string) int64 {
		n := int64(unsafe.Sizeof(*encoding))
		for _, name := range encoding {
			n += int64(len(name))
		}
		return n
	})
}

// type1NotdefFilled is [typography.ExtractType1NotdefFilled] for the program.
func (p *fontProgram) type1NotdefFilled(ctx context.Context) bool {
	return p.type1Filled.from(ctx, p, typography.ExtractType1NotdefFilled, nil)
}

// type1VectorNames is [typography.ExtractType1EncodingNames] for the program.
func (p *fontProgram) type1VectorNames(ctx context.Context) map[byte]string {
	return p.type1EncodingNames.from(ctx, p, typography.ExtractType1EncodingNames, namesBytes)
}

// type1BuiltinNames is [builtinEncodingNames] for the program.
func (p *fontProgram) type1BuiltinNames(ctx context.Context) map[byte]string {
	return p.type1Builtin.from(ctx, p, func([]byte) map[byte]string {
		return builtinEncodingNames(p.type1BuiltinEncoding(ctx))
	}, namesBytes)
}

// fontProgramBytes is what a [fontProgram] takes beside its bytes and tables.
const fontProgramBytes = int64(unsafe.Sizeof(fontProgram{}))

// tableBytes returns what the table m keeps in memory beside the text its
// entries name. A map doubles as it grows and keeps an eighth of its slots
// free, so an entry is counted at twice its size.
func tableBytes[K comparable, V any](m map[K]V) int64 {
	var k K
	var v V
	return mapBytes + 2*int64(len(m))*int64(unsafe.Sizeof(k)+unsafe.Sizeof(v)+1) //nolint:gosec // the sizes of two types
}

// namesBytes is [tableBytes] for a table of names, their text included.
func namesBytes[K comparable](m map[K]string) int64 {
	n := tableBytes(m)
	for _, name := range m {
		n += int64(len(name))
	}
	return n
}

// runFontPrograms keeps the font programs one validation run reads, by the
// object number of their stream, with the tables the rules derive from them.
// The rules ask for the same program for every page that shows its font.
//
// The run judges each program from its own decode ([decodeFontProgram]), never
// from the bytes the document's cache holds, so what it states does not depend
// on what read the document before it.
//
// What it keeps, bytes and tables, stays within
// [limits.MaxFontProgCacheBytes]. Past it, it lets go of every program: a rule
// then decodes and derives what it needs again, which costs time and changes
// nothing it reads. The run's memory pool counts it as it counts the page
// readings ([pageReadings]).
//
// # Corpus evidence
//
//   - pdfcpu WaldenFull.pdf: deriving the glyphs of its simple fonts at each
//     use accounts for half of what its PDF/A-2b validation allocates, 281 of
//     549 MB.
type runFontPrograms struct {
	mu       sync.Mutex
	byNum    map[int]*keptProgram
	held     int64
	pooled   int64 // the most held was, as the memory pool of the run counts it
	maxBytes int64
}

// keptProgram is one program of a [runFontPrograms].
type keptProgram struct {
	run     *runFontPrograms
	once    sync.Once
	program *fontProgram
	err     error
	dropped bool // guarded by run.mu: the run let go of it and counts it no more
}

// program returns the program the stream numbered objNum holds, which decode
// makes when the run keeps none.
func (r *runFontPrograms) program(ctx context.Context, doc *document.Document, objNum int, decode func() ([]byte, error)) (*fontProgram, error) {
	r.mu.Lock()
	kept := r.byNum[objNum]
	if kept == nil {
		if r.byNum == nil {
			r.byNum = make(map[int]*keptProgram)
			r.maxBytes = limits.MaxFontProgCacheBytes(doc.Limits())
		}
		kept = &keptProgram{run: r}
		r.byNum[objNum] = kept
	}
	r.mu.Unlock()

	kept.once.Do(func() {
		data, err := decode()
		if err != nil {
			kept.err = err
			return
		}
		kept.program = &fontProgram{data: data, kept: kept}
		kept.hold(ctx, int64(len(data))+fontProgramBytes)
	})
	return kept.program, kept.err
}

// hold counts n more bytes for the program k, letting go of every program of
// the run when they pass its bound. A nil k counts nothing.
func (k *keptProgram) hold(ctx context.Context, n int64) {
	if k == nil {
		return
	}
	r := k.run
	r.mu.Lock()
	if k.dropped {
		r.mu.Unlock()
		return
	}
	r.held += n
	if r.held > r.maxBytes {
		for _, program := range r.byNum {
			program.dropped = true
		}
		clear(r.byNum)
		r.held = 0
	}
	r.mu.Unlock()
	waitForPoolRoom(ctx, &r.mu, &r.held, &r.pooled)
}
