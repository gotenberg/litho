package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	pdfbuild "github.com/gotenberg/litho/test/integration/corpus/litho/pdf/build"
	textbuild "github.com/gotenberg/litho/test/integration/corpus/litho/text/build"
	"github.com/gotenberg/litho/test/integration/fixture"
)

// buildFormats are the formats a build corpus may be in (see
// [InputSpec.Build]): the last element of its name. An "email" corpus holds
// Internet messages and Outlook items (see [builtExt]).
var buildFormats = map[string]bool{"docx": true, "xlsx": true, binaryFormat: true, "pptx": true, bookFormat: true, mailFormat: true}

// binaryFormat is the format of the workbooks whose parts are of records, not
// of XML ([MS-XLSB]).
const binaryFormat = "xlsb"

// builtExt returns the extension of the document of the fixture name in a
// build corpus of format, the format itself but for an email: "msg" for a
// name that starts with [msgPrefix], hostile or not, else "eml".
func builtExt(format, name string) string {
	switch {
	case format != mailFormat:
		return format
	case strings.HasPrefix(strings.TrimPrefix(name, "hostile-"), msgPrefix):
		return "msg"
	default:
		return "eml"
	}
}

// contentTypesPart is the part an OPC package names its content types in
// (ECMA-376 Part 2, 10.1.2.2), zipped first as Office writes it.
const contentTypesPart = "[Content_Types].xml"

// mimetypePart is the entry a book starts with, stored, which names its media
// type (EPUB 3.3, 4.3.3).
const mimetypePart = "mimetype"

// zipEpoch is the modification time every built entry carries, so a rebuild
// writes the same bytes: the earliest a zip DOS time holds.
var zipEpoch = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)

// runBuild builds the inputs the selected corpora generate from git.
func runBuild(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	corpus := fs.String("corpus", "", corpusFlagUsage)
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "parsing flags: %v\n", err)
		return 1
	}
	ms, err := selectManifests(splitCSV(*corpus))
	if err != nil {
		fmt.Fprintf(os.Stderr, "build: %v\n", err)
		return 1
	}
	if err := build(ctx, ms); err != nil {
		fmt.Fprintf(os.Stderr, "build: %v\n", err)
		return 1
	}
	return 0
}

// build builds the inputs of every corpus of ms that generates some (see
// [hasBuild]).
func build(ctx context.Context, ms []*Manifest) error {
	for _, m := range ms {
		if !hasBuild(m) {
			continue
		}
		if err := buildCorpus(ctx, m); err != nil {
			return fmt.Errorf("%s: %w", m.Name, err)
		}
	}
	return nil
}

// pdfBuilders build the committed PDFs of the corpora whose fixtures are
// generated from sources in git, by corpus name. The PDFs stay committed:
// unit tests read them.
var pdfBuilders = map[string]func(ctx context.Context, m *Manifest) error{
	"litho/pdf":  buildLithoPDF,
	"litho/text": buildLithoText,
}

// hasBuild reports whether corpus build generates m's inputs: the Office
// documents of a build corpus, the PDFs of a corpus in [pdfBuilders], or
// the paper documents of a corpus with committed sources (see
// [hasFlatPapers]).
func hasBuild(m *Manifest) bool {
	_, ok := pdfBuilders[m.Name]
	return ok || isBuildCorpus(m) || hasFlatPapers(m)
}

// buildLithoPDF writes every litho/pdf fixture its Go builder makes into the
// committed PDFs, leaving a file that already holds those bytes untouched,
// and fails on a committed PDF no builder makes.
func buildLithoPDF(ctx context.Context, m *Manifest) error {
	out := filepath.Join(m.SourceDir(), filepath.FromSlash(m.CommittedPDFs))
	names := pdfbuild.Names()
	written := 0
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := pdfbuild.Build(name)
		if err != nil {
			return err
		}
		p := filepath.Join(out, name+".pdf")
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) { //nolint:gosec // a committed fixture
			continue
		}
		if err := os.WriteFile(p, data, 0o644); err != nil { //nolint:gosec // committed fixtures are world-readable
			return err
		}
		written++
	}
	committed, err := topPDFs(out, false)
	if err != nil {
		return err
	}
	if len(committed) != len(names) {
		return fmt.Errorf("%d committed PDFs under %s, %d builders: remove the PDF of a deleted builder", len(committed), out, len(names))
	}
	fmt.Printf("%s: %d fixtures built, %d rewritten\n", m.Name, len(names), written)
	return nil
}

// buildLithoText converts the litho/text sources into its committed PDFs
// with the fixture fonts, fetched first.
func buildLithoText(ctx context.Context, m *Manifest) error {
	if err := fetchBuilderFonts(ctx); err != nil {
		return fmt.Errorf("fetching the fixture fonts: %w", err)
	}
	return textbuild.Build(ctx, filepath.Join(m.SourceDir(), "sources"), filepath.Join(m.SourceDir(), m.CommittedPDFs), filepath.Join(testdataDir(), fixtureFontsDir))
}

// isBuildCorpus reports whether m's documents are built by `corpus build`:
// an Office, a book or an email corpus built from its parts, the stress
// corpus (see [stressDocs]) or the image corpus (see [imageFiles]).
func isBuildCorpus(m *Manifest) bool {
	return m.Inputs != nil && m.Inputs.Build != ""
}

// buildFormat returns the format of a build corpus's documents.
func buildFormat(m *Manifest) (string, error) {
	format := path.Base(m.Name)
	if !buildFormats[format] {
		return "", fmt.Errorf("%s: a build corpus is named after its format (docx, xlsx, xlsb, pptx, epub, email), not %q", m.Name, format)
	}
	return format, nil
}

// buildOut returns the directory a build corpus's documents are built into.
func buildOut(m *Manifest) string {
	return filepath.Join(m.TestdataRoot(), filepath.FromSlash(m.Inputs.ListRoot))
}

// partsNames returns the names of the unpacked documents of a build corpus,
// sorted.
func partsNames(m *Manifest) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(m.SourceDir(), filepath.FromSlash(m.Inputs.Build)))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && validInputID(e.Name()) && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// builtNames returns every fixture name of a build corpus: its unpacked
// documents, then its hostile ones.
func builtNames(m *Manifest) ([]string, error) {
	if m.Name == stressCorpus {
		docs := stressDocs()
		names := make([]string, 0, len(docs))
		for _, d := range docs {
			names = append(names, d.name)
		}
		return names, nil
	}
	if m.Name == imageCorpus {
		files := imageFiles()
		names := make([]string, 0, len(files))
		for _, f := range files {
			names = append(names, f.name)
		}
		return names, nil
	}
	format, err := buildFormat(m)
	if err != nil {
		return nil, err
	}
	names, err := partsNames(m)
	if err != nil {
		return nil, err
	}
	for _, h := range hostileDocs(format) {
		names = append(names, h.name)
	}
	return append(names, paperDocNames(m.Name)...), nil
}

// builtInputFixtures lists the fixtures of a build corpus, each the
// directory its document was built into, refusing one not built yet.
func builtInputFixtures(m *Manifest) ([]Fixture, error) {
	if m.Name == stressCorpus {
		return stressFixtures(m)
	}
	if m.Name == imageCorpus {
		return imageFixtures(m)
	}
	format, err := buildFormat(m)
	if err != nil {
		return nil, err
	}
	names, err := builtNames(m)
	if err != nil {
		return nil, err
	}
	out := buildOut(m)
	fixtures := make([]Fixture, 0, len(names))
	for _, name := range names {
		dir := filepath.Join(out, name)
		if _, err := os.Stat(filepath.Join(dir, name+"."+builtExt(format, name))); err != nil {
			return nil, fmt.Errorf("%w: %s is missing (run make corpus-build CORPUS=%s)", errInputsUnfetched, dir, m.Name)
		}
		fixtures = append(fixtures, Fixture{ID: name, PDFPath: dir})
	}
	return fixtures, nil
}

// buildCorpus builds m's inputs (see [hasBuild]).
func buildCorpus(ctx context.Context, m *Manifest) error {
	if b, ok := pdfBuilders[m.Name]; ok {
		return b(ctx, m)
	}
	if m.Name == stressCorpus {
		return buildStress(ctx, m)
	}
	if m.Name == imageCorpus {
		return buildImages(m)
	}
	if hasFlatPapers(m) {
		return buildFlatPaperDocs(ctx, m)
	}
	return buildOffice(ctx, m)
}

// buildOffice builds each unpacked document of m and writes its hostile
// documents, each into <out>/<name>/<name>.<extension>, replacing what an
// earlier build wrote there. A document Chromium judges has its HTML twin
// beside it (see [copyTwin]).
func buildOffice(ctx context.Context, m *Manifest) error {
	format, err := buildFormat(m)
	if err != nil {
		return err
	}
	names, err := partsNames(m)
	if err != nil {
		return err
	}
	out := buildOut(m)
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	partsDir := filepath.Join(m.SourceDir(), filepath.FromSlash(m.Inputs.Build))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		src := filepath.Join(partsDir, name)
		data, err := buildDocument(src, format, name)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := writeBuilt(out, name, format, data); err != nil {
			return err
		}
		if m.References != nil && m.References.Engine == engineChromium {
			if err := copyTwin(filepath.Join(m.SourceDir(), twinSheet), src, filepath.Join(out, name)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		for _, file := range []string{fixture.OptionsFile, partsExpectedText(src)} {
			if file == "" {
				continue
			}
			data, err := os.ReadFile(filepath.Join(src, file)) //nolint:gosec // a committed corpus source
			switch {
			case err == nil:
				if err := os.WriteFile(filepath.Join(out, name, file), data, 0o644); err != nil { //nolint:gosec // testdata is world-readable
					return err
				}
			case !errors.Is(err, fs.ErrNotExist):
				return err
			}
		}
	}
	base, err := readParts(filepath.Join(partsDir, hostileBase))
	if err != nil {
		return fmt.Errorf("the hostile documents start from %s: %w", hostileBase, err)
	}
	hostile := hostileDocs(format)
	for _, h := range hostile {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := h.build(base)
		if err != nil {
			return fmt.Errorf("%s: %w", h.name, err)
		}
		if err := writeBuilt(out, h.name, format, data); err != nil {
			return err
		}
	}
	papers, err := buildPaperDocs(ctx, m.Name, partsDir, out, format)
	if err != nil {
		return err
	}
	fmt.Printf("%s: %d documents, %d hostile ones and %d paper ones built into %s\n", m.Name, len(names), len(hostile), papers, out)
	return nil
}

// buildDocument returns the document of format the parts under dir make: an
// email from its text or its description, else a zip package.
func buildDocument(dir, format, name string) ([]byte, error) {
	if format == mailFormat {
		return buildMail(dir, builtExt(format, name))
	}
	return zipParts(dir)
}

// twinSheet is the style sheet a corpus of twins keeps once, beside its
// manifest: what every twin of it needs to print as its source does. The
// build copies it into each twin.
const twinSheet = "twin.css"

// copyTwin copies the twin of the parts directory src ([fixture.TwinDir]),
// with sheet, the corpus's [twinSheet], beside the document built into dir.
// It fails for a source with neither a twin nor the twin of another fixture
// (reference_of): nothing would score it.
func copyTwin(sheet, src, dir string) error {
	twin := filepath.Join(src, fixture.TwinDir)
	entries, err := os.ReadDir(twin)
	if errors.Is(err, fs.ErrNotExist) {
		if ref, err := fixture.LoadReference(dir); err != nil || ref.Of != "" {
			return err
		}
		return fmt.Errorf("no %s directory and no reference_of", fixture.TwinDir)
	}
	if err != nil {
		return err
	}
	files := []string{sheet}
	for _, e := range entries {
		if !junkFile(e) {
			files = append(files, filepath.Join(twin, e.Name()))
		}
	}
	out := filepath.Join(dir, fixture.TwinDir)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // a committed corpus source
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, filepath.Base(f)), data, 0o644); err != nil { //nolint:gosec // testdata is world-readable
			return err
		}
	}
	return nil
}

// writeBuilt writes a built document to <out>/<name>/<name>.<extension>.
func writeBuilt(out, name, format string, data []byte) error {
	dir := filepath.Join(out, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name+"."+builtExt(format, name)), data, 0o644) //nolint:gosec // testdata is world-readable
}

// readParts reads an unpacked document: every file under dir by its slash
// path, but the options.json at its top, the expected text file it names,
// its twin ([fixture.TwinDir]) and what [junkFile] names.
func readParts(dir string) (map[string][]byte, error) {
	parts := map[string][]byte{}
	expected := partsExpectedText(dir)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir && (junkFile(d) || p == filepath.Join(dir, fixture.TwinDir)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == fixture.OptionsFile || rel == expected {
			return nil
		}
		data, err := os.ReadFile(p) //nolint:gosec // a committed corpus source
		if err != nil {
			return err
		}
		parts[rel] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("no part under %s", dir)
	}
	return parts, nil
}

// partsExpectedText returns the expected text file the options.json of the
// parts directory dir names ([fixture.ExpectedTextName]): the build copies
// it beside the document instead of zipping it into it. It is "" when the
// options name none, or do not parse, which the source's load reports.
func partsExpectedText(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, fixture.OptionsFile)) //nolint:gosec // a committed corpus source
	if err != nil {
		return ""
	}
	opts, err := fixture.ParseOfficeOptions(data)
	if err != nil {
		return ""
	}
	return opts.ExpectedText
}

// zipParts zips the unpacked document under dir (see [zipPackage]).
func zipParts(dir string) ([]byte, error) {
	parts, err := readParts(dir)
	if err != nil {
		return nil, err
	}
	if parts[contentTypesPart] == nil && parts[mimetypePart] == nil {
		return nil, fmt.Errorf("%s has no %s and no %s", dir, contentTypesPart, mimetypePart)
	}
	return zipPackage(parts)
}

// zipPackage zips parts deflated, the content types first and the rest by
// name, a book's [mimetypePart] first and stored, every other entry at
// [zipEpoch]: the same parts always zip to the same bytes.
func zipPackage(parts map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range packageOrder(parts) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: zipEpoch}
		if name == mimetypePart {
			// No time either: it takes an extra field, which this entry
			// may not have.
			h.Method, h.Modified = zip.Store, time.Time{}
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(parts[name]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// packageOrder returns the part names in the order a package is zipped:
// the content types or the media type of a book first, then by name.
func packageOrder(parts map[string][]byte) []string {
	names := make([]string, 0, len(parts))
	for n := range parts {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := names[i] == contentTypesPart || names[i] == mimetypePart, names[j] == contentTypesPart || names[j] == mimetypePart
		if a != b {
			return a
		}
		return names[i] < names[j]
	})
	return names
}

// cloneParts returns a copy of parts whose map, not whose byte slices, the
// caller may change.
func cloneParts(parts map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(parts))
	for k, v := range parts {
		out[k] = slices.Clone(v)
	}
	return out
}

// junkFile reports whether d is no part of an unpacked document but what a
// file manager leaves beside one: a hidden directory, macOS's .DS_Store and
// AppleDouble files. A part may start with a dot: _rels/.rels does.
func junkFile(d fs.DirEntry) bool {
	n := d.Name()
	return (d.IsDir() && strings.HasPrefix(n, ".")) || n == ".DS_Store" || strings.HasPrefix(n, "._")
}
