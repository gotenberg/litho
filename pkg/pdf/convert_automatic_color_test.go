package pdf

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_AutomaticColorBudget converts a presentation whose text of the
// automatic color sits on a black picture: white with the memory to read the
// picture, black and reported under a models.Limits.MaxConvertMemoryBytes that
// cannot hold its pixels, the conversion going on.
func TestConvert_AutomaticColorBudget(t *testing.T) {
	t.Parallel()
	var pic bytes.Buffer
	if err := jpeg.Encode(&pic, image.NewGray(image.Rect(0, 0, 2000, 1500)), nil); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.presentation">
<office:styles><draw:fill-image draw:name="b"><office:binary-data>%s</office:binary-data></draw:fill-image></office:styles>
<office:automatic-styles><style:style style:name="s" style:family="graphic"><style:graphic-properties draw:fill="bitmap" draw:fill-image-name="b" style:repeat="stretch"/><style:text-properties style:use-window-font-color="true"/></style:style></office:automatic-styles>
<office:body><office:presentation><draw:page><draw:rect draw:style-name="s" svg:width="8cm" svg:height="4cm"><text:p>x</text:p></draw:rect></draw:page></office:presentation></office:body></office:document>`, base64.StdEncoding.EncodeToString(pic.Bytes()))
	fonts := WithConvertFontDirs(filepath.Join("..", "internal", "layout", "testdata"))
	for _, tt := range []struct {
		limit int64
		want  int
	}{{0, 0}, {2 << 20, 1}} {
		var out bytes.Buffer
		rep, err := FromODP(bytes.NewReader([]byte(src)), fonts, WithConvertLimits(models.Limits{MaxConvertMemoryBytes: tt.limit})).WriteTo(context.Background(), &out)
		if err != nil {
			t.Fatalf("limit %d: %v", tt.limit, err)
		}
		got := 0
		for _, w := range rep.Warnings {
			if w.Code == "limit-reached" {
				got++
			}
		}
		if got != tt.want {
			t.Errorf("limit %d: %d warnings of a limit reached, want %d", tt.limit, got, tt.want)
		}
	}
}
