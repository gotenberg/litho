package ooxml

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// binaryParts reads the parts that begin with two bytes past ASCII into an
// element named after the third, malformed without one.
func binaryParts(reads *int) BinaryReader {
	return BinaryReader{
		Begins: func(head []byte) bool { return bytes.Equal(head, []byte{0x83, 0x01}) },
		Read: func(_ context.Context, _ string, in *office.TokenReader, charge *TreeCharge, _ bool) (*Element, error) {
			*reads++
			b, err := io.ReadAll(in)
			if err != nil {
				return nil, err
			}
			if len(b) < 3 {
				return nil, office.ErrMalformed
			}
			return &Element{Local: string(b[2:3])}, charge.Element(1)
		},
	}
}

// openBinary opens a package of a part of XML and binary ones, one of which
// is named as XML is.
func openBinary(t *testing.T, maxParsed int64, reads *int) (*Package, error) {
	t.Helper()
	data := buildZip(t, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"a.bin":               "\x83\x01a" + string(make([]byte, 50)),
		"b.xml":               "\x83\x01b" + string(make([]byte, 50)),
		"short.bin":           "\x83\x01",
		"text.bin":            "<c/>",
		"empty.bin":           "",
	})
	p, err := OpenSource(context.Background(), office.NewSource(data), "", maxParsed)
	if err == nil {
		p.ReadBinary(binaryParts(reads))
	}
	return p, err
}

// TestPackage_ReadBinary checks that a part's bytes, and not its name, say
// whether it is read as records.
func TestPackage_ReadBinary(t *testing.T) {
	t.Parallel()
	reads := 0
	p, err := openBinary(t, 0, &reads)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, want := range map[string]string{"a.bin": "a", "b.xml": "b", "text.bin": "c"} {
		if root, err := p.ParseXML(ctx, name, nil); err != nil || root.Local != want {
			t.Errorf("%s reads as %+v, %v, want %s", name, root, err, want)
		}
	}
	for _, name := range []string{"short.bin", "empty.bin"} {
		if _, err := p.ParseXML(ctx, name, nil); !errors.Is(err, office.ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if reads != 3 {
		t.Errorf("%d parts read as records, want 3", reads)
	}
	p, err = openBinary(t, 0, &reads)
	if err != nil {
		t.Fatal(err)
	}
	p.binary = BinaryReader{}
	if _, err := p.ParseXML(ctx, "a.bin", nil); !errors.Is(err, office.ErrMalformed) {
		t.Errorf("a binary part of a package that reads none: %v", err)
	}
}

// TestPackage_ReadBinaryCounted checks that a binary part counts among the
// bytes a conversion parses, once, and before it is read.
func TestPackage_ReadBinaryCounted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stated := func(p *Package, name string) int64 { return int64(p.entry(name).CompressedSize64) } //nolint:gosec // a small part
	reads := 0
	p, err := openBinary(t, 0, &reads)
	if err != nil {
		t.Fatal(err)
	}
	xml := stated(p, "[Content_Types].xml") + stated(p, "b.xml")
	size := stated(p, "a.bin")

	if p, err = openBinary(t, xml+size, &reads); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		for _, name := range []string{"a.bin", "b.xml"} {
			if _, _, err := p.ParseXMLReleasable(ctx, name, nil); err != nil {
				t.Errorf("%s within the bytes a conversion parses: %v", name, err)
			}
		}
	}
	if p, err = openBinary(t, xml+size-1, &reads); err != nil {
		t.Fatal(err)
	}
	reads = 0
	if _, err := p.ParseXML(ctx, "a.bin", nil); !errors.Is(err, limits.ErrInputTooLarge) || reads != 0 {
		t.Errorf("a part past the bytes a conversion parses: %v, read %d times", err, reads)
	}
}

// TestExcel2007Book_Binary checks that the version of an .xlsb is read from
// its own main part.
func TestExcel2007Book_Binary(t *testing.T) {
	t.Parallel()
	for last, want := range map[string]bool{"4": true, "7": false} {
		p, err := OpenSource(context.Background(), office.NewSource(buildZip(t, map[string]string{
			"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
			"_rels/.rels":         `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + NSR + `/officeDocument" Target="xl/workbook.bin"/></Relationships>`,
			"xl/workbook.bin":     "\x83\x01",
		})), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		p.ReadBinary(BinaryReader{
			Begins: func(head []byte) bool { return head[0] == 0x83 },
			Read: func(context.Context, string, *office.TokenReader, *TreeCharge, bool) (*Element, error) {
				version := &Element{Local: "fileVersion", Attrs: []xml.Attr{{Name: xml.Name{Local: "lastEdited"}, Value: last}}}
				return &Element{Local: "workbook", Children: []*Element{version}}, nil
			},
		})
		if got := excel2007Book(context.Background(), p); got != want {
			t.Errorf("a workbook lastEdited %s is of Excel 2007: %v, want %v", last, got, want)
		}
	}
}
