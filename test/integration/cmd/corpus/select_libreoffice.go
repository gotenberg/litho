package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// loDir is one LibreOffice core test data directory a libreoffice corpus
// reads, and the most documents it keeps, so the export tests, which
// outnumber the rest, do not crowd out the import and layout tests. exts,
// when set, are the only extensions read there: a Writer directory is read
// once per extension, so the flat documents have caps of their own and do
// not displace the packaged ones.
type loDir struct {
	path string
	cap  int
	exts []string
}

// libreOfficeDirs lists, per corpus, the directories read in order.
var libreOfficeDirs = map[string][]loDir{
	"docx": {{"sw/qa/extras/ooxmlexport/data", 250, nil}, {"sw/qa/extras/ooxmlimport/data", 60, nil}, {"sw/qa/extras/layout/data", 40, nil}},
	"odt": {
		{"sw/qa/extras/odfexport/data", 80, []string{".odt"}},
		{"sw/qa/extras/odfimport/data", 40, []string{".odt"}},
		{"sw/qa/extras/layout/data", 30, []string{".odt"}},
		{"sw/qa/extras/odfexport/data", 15, []string{".fodt"}},
		{"sw/qa/extras/odfimport/data", 10, []string{".fodt"}},
		{"sw/qa/extras/layout/data", 20, []string{".fodt"}},
	},
	"rtf": {
		{"sw/qa/extras/rtfexport/data", 180, nil},
		{"sw/qa/extras/rtfimport/data", 70, nil},
		{"sw/qa/extras/layout/data", 20, nil},
		{"sw/qa/core/data/rtf/pass", 11, nil},
		{"sw/qa/writerfilter/filters-test/data/pass", 3, nil},
	},
	"xlsx": {{"sc/qa/unit/data/xlsx", 220, nil}, {"chart2/qa/extras/data/xlsx", 60, nil}},
	"xlsb": {{"sc/qa/unit/data/xlsb", 30, nil}, {"sc/qa/unit/data/xlsb/pivot-table", 10, nil}, {"sc/qa/unit/uicalc/data", 10, nil}},
	"ods":  {{"sc/qa/unit/data/ods", 200, nil}, {"sc/qa/unit/data/fods", 16, nil}, {"chart2/qa/extras/data/ods", 40, nil}},
	"csv":  {{"sc/qa/unit/data/csv", 9, nil}},
	"pptx": {{"sd/qa/unit/data/pptx", 200, nil}, {"oox/qa/unit/data", 61, nil}, {"chart2/qa/extras/data/pptx", 38, nil}, {"sd/qa/unit/data", 20, nil}},
	// Impress keeps its flat presentations beside the packaged ones, where
	// Calc gives them a directory of their own.
	"odp": {{"sd/qa/unit/data/odp", 150, []string{".odp", ".fodp"}}, {"sd/qa/unit/data", 20, nil}},
	// The drawings lie with the tests of every module that draws; the
	// directories of the core that hold only drawings the route refuses,
	// odk/examples/basic/drawing and package/qa/cppunit/data, an empty one,
	// extras/source/shellnew, or an attack, sd/qa/unit/data/odg/pass, are not
	// read.
	"odg": {
		{"sd/qa/unit/data/odg", 20, []string{".odg", ".fodg"}},
		{"sd/qa/unit/data", 20, nil},
		{"sd/qa/unit/tiledrendering/data", 10, nil},
		{"svx/qa/unit/data", 20, nil},
		{"svx/doc", 5, nil},
		{"xmloff/qa/unit/data", 20, nil},
		{"filter/qa/unit/data", 10, nil},
		{"vcl/qa/cppunit/pdfexport/data", 10, nil},
		{"desktop/qa/data", 5, nil},
		{"sfx2/qa/cppunit/data", 5, nil},
		{"xmlsecurity/doc", 5, nil},
	},
}

// libreOfficeExtensions are the extensions each corpus reads.
var libreOfficeExtensions = map[string][]string{
	"docx": {".docx"}, "odt": {".odt", ".fodt"}, "xlsx": {".xlsx"}, "xlsb": {".xlsb"}, "ods": {".ods", ".fods"},
	"csv": {".csv"}, "rtf": {".rtf"}, "pptx": {".pptx"}, "odp": {".odp", ".fodp"},
	"odg": {".odg", ".fodg", ".otg"},
}

// libreOfficeDirNames are the <dir> of the fixture IDs of the directories read
// beside another of their module, whose IDs take the module's name alone, so
// an ID never names two files.
var libreOfficeDirNames = map[string]string{
	"sc/qa/unit/data/xlsb/pivot-table": "pivot-table",
	"sc/qa/unit/uicalc/data":           "uicalc",
	"sd/qa/unit/data":                  "sd-data",
	"sd/qa/unit/tiledrendering/data":   "sd-tiledrendering",
	"svx/doc":                          "svx-doc",
}

// libreOfficeLeftOut are the documents the route refuses or whose reference
// the diff feature cannot score.
var libreOfficeLeftOut = []string{
	// Malformed on purpose: the route answers 400, "LibreOffice could not
	// read the document".
	"sw/qa/extras/ooxmlimport/data/math-malformed_xml.docx",
	// A slide of 500 by 500 cm, Impress's largest: drawn at 72 dpi it is
	// 14174 pixels square, four times the render budget (models.Limits'
	// MaxRenderPixels, 50 million) the cell draws a page within.
	"sd/qa/unit/data/odp/canvas-slide.odp",
}

// libreOfficeDirExts returns the extensions read in the core directory d:
// its own when it lists them; a test directory named for a format gives that
// extension alone, so a fixture ID's extension names the directory; any
// other directory, a Writer test's or a mixed one, gives the corpus's
// extensions.
func libreOfficeDirExts(d loDir, exts []string) []string {
	if d.exts != nil {
		return d.exts
	}
	own := "." + d.path[strings.LastIndex(d.path, "/")+1:]
	if slices.Contains(exts, own) {
		return []string{own}
	}
	return exts
}

// libreOfficeShortDir returns the <dir> of the fixture IDs of the core
// directory d: the Writer test directory, which the extras tests keep one
// level down, the name [libreOfficeDirNames] gives it, or the module.
func libreOfficeShortDir(d string) string {
	if name, ok := libreOfficeDirNames[d]; ok {
		return name
	}
	parts := strings.Split(d, "/")
	switch {
	case parts[0] == "sw" && parts[2] != "extras":
		return parts[2]
	case parts[0] == "sw":
		return parts[3]
	}
	return parts[0]
}

// selectLibreOffice selects from the test data directories of a LibreOffice
// core checkout the documents of the corpus: each directory's qualifying
// documents of at most officeMaxBytes with a plain name, in name order, the
// first of its cap kept, then those [metafileQualifies] keeps. The drawings,
// few enough to keep the large ones, go up to metafileMaxBytes.
func selectLibreOffice(_ context.Context, checkout, format, dir string, _ map[string]string) error {
	dirs, ok := libreOfficeDirs[format]
	if !ok {
		return fmt.Errorf("no libreoffice corpus of format %q", format)
	}
	maxBytes := int64(officeMaxBytes)
	if format == "odg" {
		maxBytes = metafileMaxBytes
	}
	var kept []selected
	for _, d := range dirs {
		more, err := selectLibreOfficeDir(checkout, format, d, officeQualifiesBy[format], d.cap, maxBytes)
		if err != nil {
			return err
		}
		kept = append(kept, more...)
	}
	if slices.Contains(ooxmlFormats, format) {
		for _, d := range dirs {
			more, err := selectLibreOfficeDir(checkout, format, d, metafileQualifies, metafileCap, metafileMaxBytes)
			if err != nil {
				return err
			}
			kept = append(kept, more...)
		}
	}
	kept, err := withTwins(kept, dir, checkout, func(id string) (string, error) { return libreOfficeDocument(checkout, id) })
	if err != nil {
		return err
	}
	licence, err := licenceFiles(checkout, "COPYING.MPL")
	if err != nil {
		return err
	}
	return writeLists(dir, kept, licence)
}

// libreOfficeDocument returns the path in the checkout of the document of a
// fixture ID: the one of its name in a directory the corpus of its extension
// reads, whatever that corpus keeps of it.
func libreOfficeDocument(checkout, id string) (string, error) {
	sub, name := path.Split(id)
	for _, d := range libreOfficeDirs[strings.TrimPrefix(path.Ext(name), ".")] {
		p := path.Join(d.path, name)
		if libreOfficeShortDir(d.path)+"/" != sub {
			continue
		}
		if info, err := os.Stat(filepath.Join(checkout, filepath.FromSlash(p))); err == nil && info.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", fmt.Errorf("no directory of the libreoffice corpora holds %s", id)
}

// selectLibreOfficeDir returns the first limit documents of the core directory
// d that qualify, in name order, each of at most maxBytes with a plain name.
func selectLibreOfficeDir(checkout, format string, d loDir, qualifies func(string) bool, limit int, maxBytes int64) ([]selected, error) {
	var kept []selected
	exts := libreOfficeDirExts(d, libreOfficeExtensions[format])
	full := filepath.Join(checkout, filepath.FromSlash(d.path))
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	n, qualifying := 0, 0
	for _, e := range entries {
		name := e.Name()
		p := filepath.Join(full, name)
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() || !hasAnySuffix(name, exts) || !plainName.MatchString(name) ||
			slices.Contains(libreOfficeLeftOut, d.path+"/"+name) || info.Size() > maxBytes || !qualifies(p) {
			continue
		}
		qualifying++
		if n == limit {
			continue
		}
		digest, err := fileDigest(p)
		if err != nil {
			return nil, err
		}
		kept = append(kept, selected{id: libreOfficeShortDir(d.path) + "/" + name, path: d.path + "/" + name, sha256: digest})
		n++
	}
	fmt.Fprintf(os.Stderr, "%s: %d of at most %d (%d qualifying)\n", d.path, n, limit, qualifying)
	return kept, nil
}
