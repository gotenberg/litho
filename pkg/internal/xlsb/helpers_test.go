package xlsb

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// le returns fields as a record holds them: an integer or a float64 of its
// own size, a string with its length, bytes as they are.
func le(fields ...any) []byte {
	var b bytes.Buffer
	for _, f := range fields {
		if s, ok := f.(string); ok {
			u := utf16.Encode([]rune(s))
			f = append(binary.LittleEndian.AppendUint32(nil, uint32(len(u))), le(u)...) //nolint:gosec // test data
		}
		if err := binary.Write(&b, binary.LittleEndian, f); err != nil {
			panic(err)
		}
	}
	return b.Bytes()
}

// record returns the record typ of fields.
func record(typ recordType, fields ...any) []byte {
	b := le(fields...)
	return append(header(typ, len(b)), b...)
}

// header returns the type and the size of a record.
func header(typ recordType, size int) []byte {
	out := []byte{byte(typ)}
	if typ > 0x7F {
		out = []byte{byte(typ) | 0x80, byte(typ >> 7)}
	}
	for ; size > 0x7F; size >>= 7 {
		out = append(out, byte(size)|0x80)
	}
	return append(out, byte(size))
}

// readPart reads the records of a part of w, under limits when they are not
// the default ones.
func readPart(ctx context.Context, w *Workbook, records ...[]byte) (*ooxml.Element, error) {
	mem := limits.BudgetFrom(ctx)
	in := office.NewTokenReader(bytes.NewReader(bytes.Join(records, nil)), mem)
	return w.read(ctx, "", in, ooxml.NewTreeCharge(mem, new(int)), false)
}

// show writes a tree as XML, whose prefixes stand for the namespaces of an
// extension.
func show(e *ooxml.Element) string {
	prefixes := map[string]string{ooxml.NSSpreadsheet: "", ooxml.NSX14: "x14:", ooxml.NSXM: "xm:"}
	var s strings.Builder
	var write func(e *ooxml.Element)
	write = func(e *ooxml.Element) {
		name := prefixes[e.Space] + e.Local
		s.WriteString("<" + name)
		for _, a := range e.Attrs {
			fmt.Fprintf(&s, " %s=%q", a.Name.Local, a.Value)
		}
		if e.Text == "" && len(e.Children) == 0 {
			s.WriteString("/>")
			return
		}
		s.WriteString(">" + e.Text)
		for _, k := range e.Children {
			write(k)
		}
		s.WriteString("</" + name + ">")
	}
	if e != nil {
		write(e)
	}
	return s.String()
}

// part is a part of records and the content its root is expected to have.
type partCase struct {
	name    string
	records [][]byte
	want    string
}

// checkParts reads each part between the records begin and end.
func checkParts(t *testing.T, begin, end recordType, root string, cases []partCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			records := append(append([][]byte{record(begin)}, tc.records...), record(end))
			got, err := readPart(context.Background(), testWorkbook(), records...)
			if err != nil {
				t.Fatal(err)
			}
			want := "<" + root + ">" + tc.want + "</" + root + ">"
			if tc.want == "" {
				want = "<" + root + "/>"
			}
			if s := show(got); s != want {
				t.Errorf("read as\n%s\nwant\n%s", s, want)
			}
		})
	}
}

// testWorkbook returns the workbook of a package that holds no part.
func testWorkbook() *Workbook { return NewWorkbook(ooxml.NewPackage(nil)) }
