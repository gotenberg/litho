package css

import "testing"

func TestParseColor_Exported(t *testing.T) {
	tests := []struct {
		s       string
		c       Color
		current bool
		ok      bool
	}{
		{"red", Color{R: 1, A: 1}, false, true},
		{" #00f ", Color{B: 1, A: 1}, false, true},
		{"rgba(0, 255, 0, 0.5)", Color{G: 1, A: 0.5}, false, true},
		{"currentColor", Color{}, true, true},
		{"transparent", Color{}, false, true},
		{"red blue", Color{}, false, false},
		{"nonsense", Color{}, false, false},
	}
	for _, tt := range tests {
		c, cur, ok := ParseColor(tt.s)
		if c != tt.c || cur != tt.current || ok != tt.ok {
			t.Errorf("ParseColor(%q) = %v, %v, %v; want %v, %v, %v", tt.s, c, cur, ok, tt.c, tt.current, tt.ok)
		}
	}
}

// TestParseWritingMode checks the values that drawings share with the writing
// properties of a page.
func TestParseWritingMode(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]WritingMode{" TB ": VerticalRL, "vertical-lr": VerticalLR, "sideways-rl": SidewaysRL, "lr-tb": HorizontalTB} {
		if got, ok := ParseWritingMode(s); !ok || got != want {
			t.Errorf("writing-mode %q is %v, %v, want %v", s, got, ok, want)
		}
	}
	for s, want := range map[string]TextOrientation{"Upright": OrientUpright, "sideways": OrientSideways, "mixed": OrientMixed} {
		if got, ok := ParseTextOrientation(s); !ok || got != want {
			t.Errorf("text-orientation %q is %v, %v, want %v", s, got, ok, want)
		}
	}
	if _, ok := ParseWritingMode("down"); ok {
		t.Error("writing-mode down is read")
	}
	if _, ok := ParseTextOrientation("90"); ok {
		t.Error("text-orientation 90 is read")
	}
}
