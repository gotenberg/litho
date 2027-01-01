package sheet

import "testing"

// TestPlainName checks the names of sheets a formula writes without quotes.
func TestPlainName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"Sheet1": true, "S_1.b": true, "Été": true, "XFE1": true, "A1048577": true, "RC1x": true,
		"": false, "Two words": false, "1st": false, ".a": false, "it's": false, "a-b": false,
		"B7": false, "xfd1048576": false, "R": false, "c": false, "R1C1": false, "rc": false, "R12": false, "TRUE": false, "false": false,
	} {
		if got := PlainName(name); got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}
