package xlsx_test

import (
	"fmt"
	"path"
)

// sheetParts writes the parts of records a sheet names.
func (w *binaryTwin) sheetParts(sheet string) error {
	rels, err := w.relations(sheet)
	if err != nil {
		return err
	}
	for _, r := range rels {
		var write func(root *xmlNode) []byte
		switch path.Base(r.typ) {
		case "comments":
			write = w.comments
		default:
			continue
		}
		if err := w.write(r.target, write); err != nil {
			return err
		}
	}
	return nil
}

// write writes the records of a part once, for [binaryTwin.save] to keep when
// those of every part are.
func (w *binaryTwin) write(part string, records func(root *xmlNode) []byte) error {
	if w.xml[part] == nil || w.names[binaryName(part)] != "" {
		return nil
	}
	root, err := parseNode(w.xml[part])
	if err != nil {
		return fmt.Errorf("%s: %w", part, err)
	}
	w.names[binaryName(part)] = part
	w.written = append(w.written, writtenPart{part: part, root: root, recs: records(root)})
	return nil
}

// comments writes the comments of a sheet ([MS-XLSB] 2.1.7.8).
func (w *binaryTwin) comments(root *xmlNode) []byte {
	var r recordWriter
	r.rec(628)
	r.rec(630)
	for _, a := range root.child("authors").all("author") {
		r.rec(632, units(a.data()))
	}
	r.rec(631)
	r.rec(633)
	for _, c := range root.child("commentList").all("comment") {
		ref, _ := c.get("ref")
		row, col, ok := refOf(ref)
		if !ok {
			w.leave("a comment of no cell")
			c.name = "left"
			continue
		}
		r.rec(635, uint32(c.whole("authorId", 0)), row, row, col, col, make([]byte, 16)) //nolint:gosec // test data
		r.rec(637, w.richFields(c.child("text"))...)
		r.rec(636)
	}
	r.rec(634)
	r.rec(629)
	return r.Bytes()
}
