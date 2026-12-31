package odf

import (
	"encoding/xml"
	"slices"
	"strings"
	"testing"
)

// TestWrappedTextLosses checks which settings of a shape's text a layout in
// wrapped lines at the text's own size leaves out, for a text that fills three
// tenths, nine tenths and twice the room of its shape.
func TestWrappedTextLosses(t *testing.T) {
	t.Parallel()
	const (
		contour = "the text fitted to the outline of a shape is laid out in its box"
		scaled  = "the text scaled to fit a shape prints at its own size"
		sized   = "a shape sized to its text keeps the size the file gives it"
		columns = "the text columns of a shape are set in one"
	)
	const shrink, fixed = "draw:fit-to-size=shrink-to-fit", "draw:auto-grow-height=false"
	for _, tt := range []struct {
		shape string
		props []string
		cols  string
		want  []string
		// little, most and over are the warnings of the three fills.
		little, most, over string
	}{
		{"rect", nil, "2", nil, "", "", ""},
		{"ellipse", []string{"draw:fit-to-contour=true"}, "", []string{contour}, "", "", ""},
		{"rect", []string{"draw:fit-to-contour=true"}, "", nil, "", "", ""},
		{"rect", []string{"draw:fit-to-size=true"}, "2", []string{scaled}, "", "", ""},
		{"custom-shape", []string{"draw:fit-to-size=all"}, "", []string{scaled}, "", "", ""},
		{"rect", []string{shrink}, "2", []string{columns}, "", "", scaled},
		{"rect", []string{"style:shrink-to-fit=true"}, "1", nil, "", "", scaled},
		{"custom-shape", []string{shrink}, "", nil, sized, "", sized},
		{"custom-shape", []string{shrink, fixed}, "", nil, "", "", scaled},
		{"custom-shape", nil, "", nil, sized, "", sized},
		{"custom-shape", []string{fixed}, "3", []string{columns}, "", "", ""},
		{"text-box", nil, "x", nil, "", "", sized},
		{"caption", nil, "", nil, "", "", sized},
	} {
		p := Props{attrs: map[string]string{}, kids: map[string]*Element{}}
		for _, v := range tt.props {
			k, v, _ := strings.Cut(v, "=")
			p.attrs[k] = v
		}
		if tt.cols != "" {
			p.kids["style:columns"] = &Element{Name: xml.Name{Space: NSStyle, Local: "columns"}, Attr: []xml.Attr{{Name: xml.Name{Space: NSFO, Local: "column-count"}, Value: tt.cols}}}
		}
		el := &Element{Name: xml.Name{Space: NSDraw, Local: tt.shape}}
		if got := WrappedTextLosses(el, p); !slices.Equal(got, tt.want) {
			t.Errorf("%s %v, columns %q: %q, want %q", tt.shape, tt.props, tt.cols, got, tt.want)
		}
		sizing := TextSizingOf(el, p, false)
		for need, want := range map[float64]string{30: tt.little, 90: tt.most, 104: tt.most, 200: tt.over} {
			if got := sizing.Loss(need, 100); got != want {
				t.Errorf("%s %v, %g of 100 points: %q, want %q", tt.shape, tt.props, need, got, want)
			}
		}
		if (sizing != TextSizing{}) != (tt.over != "") {
			t.Errorf("%s %v: sizing %+v", tt.shape, tt.props, sizing)
		}
		if got, want := TextSizingOf(el, p, true), (TextSizing{grows: sizing.grows, hugs: sizing.hugs}); got != want {
			t.Errorf("%s %v, vertical text: sizing %+v, want %+v", tt.shape, tt.props, got, want)
		}
		wraps := len(tt.props) > 0 && tt.props[0] != fixed
		if PlainTextWraps(p) != wraps {
			t.Errorf("%v: the text of a plain shape wraps: %v, want %v", tt.props, !wraps, wraps)
		}
	}
}
