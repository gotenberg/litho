package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gotenberg/litho/test/integration/fixture"
)

// errBorrowedReference reports an options.json whose reference_of names no
// fixture of its corpus that has a reference of its own.
var errBorrowedReference = errors.New("invalid reference_of")

// referencePlan is what the options of a corpus's sources say of their
// references, for an HTML or Markdown source and an Office source alike
// (see [fixture.LoadReference]).
type referencePlan struct {
	// borrowed maps a fixture whose options.json names reference_of to the
	// fixture whose reference stands for its own: the diff cell scores it
	// against that fixture's goldens, and no reference is built for it.
	borrowed map[string]string
	// unasked maps a fixture that borrows no reference and that no engine
	// is asked to print to why: none is built for it, and the diff cell
	// leaves it unscored.
	unasked map[string]noReference
}

// noReference is why no reference engine is asked to print a source that
// borrows no reference.
type noReference struct {
	// lithoOptions are the keys of litho's own options the source sets,
	// which no engine takes; nil for a format the engine does not convert.
	lithoOptions []string
	// answer is what the reference manifest records of the source, in
	// place of an engine's answer.
	answer string
}

// unaskedReference returns why the engine of m is not asked to print the
// source that says ref of its reference, nil when it is or when the source
// borrows one.
func (m *Manifest) unaskedReference(ref fixture.Reference) *noReference {
	ext := strings.ToLower(filepath.Ext(ref.Document))
	switch {
	case ref.Of != "":
		return nil
	case ref.Unreferenced():
		return &noReference{ref.LithoOptions, fmt.Sprintf("sets litho's own %s, which no reference engine takes, and names no reference_of", strings.Join(ref.LithoOptions, ", "))}
	case m.References != nil && m.References.Engine == engineMicrosoft && slices.Contains(msGraphUnread, ext):
		return &noReference{answer: fmt.Sprintf("is a %s, which Microsoft Graph does not convert, and names no reference_of", ext)}
	}
	return nil
}

// ownsNoReference reports whether no reference is built for the fixture id:
// it borrows another's, or no engine is asked for one.
func (p referencePlan) ownsNoReference(id string) bool {
	_, borrows := p.borrowed[id]
	_, unasked := p.unasked[id]
	return borrows || unasked
}

// unaskedNotices is what a run says of the fixtures p leaves without a
// reference, one line for those that set litho's own options, each with its
// keys, and one for those the engine does not convert.
func (p referencePlan) unaskedNotices(corpus string, fixtures []Fixture) []string {
	var options, formats, notices []string
	for _, fx := range fixtures {
		switch none, ok := p.unasked[fx.ID]; {
		case ok && len(none.lithoOptions) > 0:
			options = append(options, fmt.Sprintf("%s (%s)", fx.ID, strings.Join(none.lithoOptions, ", ")))
		case ok:
			formats = append(formats, fx.ID)
		}
	}
	if len(options) > 0 {
		notices = append(notices, fmt.Sprintf("%s: %d fixtures set litho's own options, which no reference engine takes, and name no reference_of, not scored: %s",
			corpus, len(options), summarize(options)))
	}
	if len(formats) > 0 {
		notices = append(notices, fmt.Sprintf("%s: %d fixtures are of a format Microsoft Graph does not convert and name no reference_of, not scored: %s",
			corpus, len(formats), summarize(formats)))
	}
	return notices
}

// planReferences reads the reference each fixture's source in m borrows, and
// why no engine is asked for one (see [referencePlan]). It fails when a
// reference_of names the fixture itself, a fixture the corpus does not list,
// a fixture that borrows in turn or one that no engine is asked to print. A
// source that does not load borrows nothing and sets nothing: the cells that
// convert it report why.
func planReferences(m *Manifest, fixtures []Fixture) (referencePlan, error) {
	ids := make(map[string]bool, len(fixtures))
	for _, fx := range fixtures {
		ids[fx.ID] = true
	}
	p := referencePlan{borrowed: map[string]string{}, unasked: map[string]noReference{}}
	for _, fx := range fixtures {
		ref, err := m.sourceReference(fx.ID, fx.PDFPath)
		if err != nil {
			continue
		}
		if ref.Of != "" {
			if ref.Of == fx.ID || !ids[ref.Of] {
				return referencePlan{}, fmt.Errorf("%w: %s names %q, not another fixture of its corpus", errBorrowedReference, fx.ID, ref.Of)
			}
			p.borrowed[fx.ID] = ref.Of
		} else if none := m.unaskedReference(ref); none != nil {
			p.unasked[fx.ID] = *none
		}
	}
	for _, fx := range fixtures {
		other, ok := p.borrowed[fx.ID]
		if !ok {
			continue
		}
		if _, chained := p.borrowed[other]; chained {
			return referencePlan{}, fmt.Errorf("%w: %s names %s, which borrows a reference too", errBorrowedReference, fx.ID, other)
		}
		if none, ok := p.unasked[other]; ok {
			return referencePlan{}, fmt.Errorf("%w: %s names %s, which has no reference: it %s", errBorrowedReference, fx.ID, other, none.answer)
		}
	}
	return p, nil
}

// sourceReference reads what the source at path, the fixture id of m, says of
// its reference: its options.json, or the options the corpus keeps for a
// document it fetches ([Manifest.ImportedOptions]).
func (m *Manifest) sourceReference(id, path string) (fixture.Reference, error) {
	dir := m.ImportedOptions(id)
	if dir == "" {
		return fixture.LoadReference(path)
	}
	src, err := fixture.LoadImportedOffice(path, dir)
	if err != nil {
		return fixture.Reference{}, err
	}
	return fixture.Reference{Document: src.Document, Of: src.Options.ReferenceOf}, nil
}

// newReferenceJob returns the job that builds the reference of the source at
// path, the fixture id of m, recorded as built from source. It is false for a
// source that borrows a reference. One that does not load is built as it
// stands, and its build reports why.
func (m *Manifest) newReferenceJob(id, path, source string) (referenceJob, bool) {
	ref, err := m.sourceReference(id, path)
	if err != nil {
		ref = fixture.Reference{}
	}
	if ref.Of != "" {
		return referenceJob{}, false
	}
	from := referenceSource(path)
	return referenceJob{reportName(id), from, optionsPath(from), source, m.unaskedReference(ref), ref.InstalledFonts, ref.Locale}, true
}
