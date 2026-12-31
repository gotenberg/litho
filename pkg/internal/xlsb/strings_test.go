package xlsb

import (
	"context"
	"testing"
)

func TestXString(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		units []uint16
		want  string
	}{
		{nil, ""},
		{[]uint16{'a', '\t', '\n', 'b'}, "a\t\nb"},
		{[]uint16{0xE9, 0x6F22}, "\u00e9\u6f22"},
		{[]uint16{0xD83D, 0xDE00}, "\U0001F600"},
		{[]uint16{0xD83D, 'x', 0xDE00}, "_xD83D_x_xDE00_"},
		{[]uint16{'a', 0xD83D}, "a_xD83D_"},
		{[]uint16{0, 1, '\r', 0x1F, 0xFFFE, 0xFFFF}, "_x0000__x0001__x000D__x001F__xFFFE__xFFFF_"},
		{[]uint16{'_', 'x', '0', '0', '4', '1', '_'}, "_x005F_x0041_"},
		{[]uint16{'_', 'x', '0', '0', '4', 'g', '_'}, "_x004g_"},
		{[]uint16{'_', 'x', '0', '0', '4', '1'}, "_x0041"},
	} {
		if got := xstring(le(tc.units)); got != tc.want {
			t.Errorf("% x reads as %q, want %q", tc.units, got, tc.want)
		}
	}
}

// fuzzStyles returns the styles of three fonts.
func fuzzStyles() []byte {
	font := func(size uint16, name string) []byte {
		return record(brtFont, size, uint16(0), uint16(400), uint16(0), uint8(0), []byte{0, 0, 0}, []byte{7, 1, 0, 0, 0, 0, 0, 255}, uint8(0), name)
	}
	var out []byte
	for _, r := range [][]byte{record(brtBeginStyleSheet), record(brtBeginFonts, uint32(3)), font(220, "A"), font(200, "B"), font(400, "C"), record(brtEndFonts), record(brtEndStyleSheet)} {
		out = append(out, r...)
	}
	return out
}

// TestSharedStrings reads strings and their runs, whose fonts are those of
// the styles part.
func TestSharedStrings(t *testing.T) {
	t.Parallel()
	const (
		a = `<rPr><sz val="11"/><color theme="1"/><rFont val="A"/></rPr>`
		b = `<rPr><sz val="10"/><color theme="1"/><rFont val="B"/></rPr>`
	)
	run := func(at, font uint16) []byte { return le(at, font) }
	for _, tc := range []struct {
		name string
		rec  []byte
		want string
	}{
		{"plain", record(brtSSTItem, uint8(0), "abc"), `<si><t>abc</t></si>`},
		{"empty", record(brtSSTItem, uint8(0), ""), `<si><t/></si>`},
		{"spaces", record(brtSSTItem, uint8(0), " a "), `<si><t> a </t></si>`},
		{"phonetic", record(brtSSTItem, uint8(2), "ab", "x", uint32(1), make([]byte, 10)), `<si><t>ab</t></si>`},
		{"runs", record(brtSSTItem, uint8(1), "abcd", uint32(2), run(1, 0), run(3, 1)), `<si><r><t>a</t></r><r>` + a + `<t>bc</t></r><r>` + b + `<t>d</t></r></si>`},
		{"a run from the first character", record(brtSSTItem, uint8(1), "ab", uint32(1), run(0, 1)), `<si><r>` + b + `<t>ab</t></r></si>`},
		{"a run of no font", record(brtSSTItem, uint8(1), "ab", uint32(1), run(0, 99)), `<si><r><t>ab</t></r></si>`},
		{"runs out of order", record(brtSSTItem, uint8(1), "abcd", uint32(3), run(2, 0), run(1, 1), run(9, 0)), `<si><r><t>ab</t></r><r>` + b + `<t>cd</t></r></si>`},
		{"rich without runs", record(brtSSTItem, uint8(1), "ab", uint32(0)), `<si><t>ab</t></si>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := testWorkbook()
			if _, err := readPart(context.Background(), w, fuzzStyles()); err != nil {
				t.Fatal(err)
			}
			got, err := readPart(context.Background(), w, record(brtBeginSst, uint32(1), uint32(1)), tc.rec, record(brtEndSst))
			if err != nil {
				t.Fatal(err)
			}
			if s := show(got); s != "<sst>"+tc.want+"</sst>" {
				t.Errorf("read as\n%s\nwant\n%s", s, tc.want)
			}
		})
	}
}
