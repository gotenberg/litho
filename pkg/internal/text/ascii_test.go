package text

import (
	"context"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// asciiSamples are texts of printable ASCII whose line breaks, scripts and
// emoji properties differ.
var asciiSamples = []string{
	"", " ", "A", "1", "AB CA", "  AB  ", "2026-12-26", "-1,234.50 %", "a/b\\c-d", "(A) [B] {C} <D>",
	"https://example.com/a?b=c&d=e#f", "#1 * 2 = 0*", "\"quoted\" 'text'", "don't re-enter", "!?.,;:", "fi ffi AV To",
}

// TestShape_ASCIIMatchesTheFullPath locks that a paragraph of printable
// ASCII shapes as it does with every character resolved: a directional
// control that closes nothing keeps a paragraph off the short path and
// changes no level (UAX #9, X7).
func TestShape_ASCIIMatchesTheFullPath(t *testing.T) {
	bold, spaced, emoji, small := style(), style(), style(), style()
	bold.Weight = 700
	spaced.LetterSpacing, spaced.WordSpacing = 0.5, 2
	emoji.Settings = &FontSettings{Emoji: EmojiEmoji}
	small.Size, small.Families, small.Lang = 7.3, []string{"DejaVu Sans", "Test Sans"}, "ja"
	styles := []Style{style(), bold, spaced, emoji, small}

	texts := slices.Clone(asciiSamples)
	rng := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		b := make([]byte, rng.IntN(40))
		for i := range b {
			b[i] = byte(0x20 + rng.IntN(0x5f))
		}
		texts = append(texts, string(b))
	}
	indexes := map[string]*Fonts{"built": newTestFonts(t, append(sansFamily(), repoFont(t, "dejavu.ttf", dejavuAB))...)}
	if f, err := NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "..", "test", "integration", "testdata", "fonts")}); err == nil && f.Len() > 0 {
		indexes["pinned"] = f
	}
	for name, f := range indexes {
		for i, s := range texts {
			cut := len(s) / 3
			runs := []ParagraphRun{{Text: s[:cut], Style: styles[i%len(styles)]}, {Text: s[cut:], Style: styles[i/len(styles)%len(styles)]}}
			for _, dir := range []Direction{DirectionAuto, LeftToRight} {
				short, shortReport, err := f.Shape(context.Background(), runs, ParagraphOptions{Direction: dir})
				if err != nil {
					t.Fatalf("%s: %q: %v", name, s, err)
				}
				full := slices.Clone(runs)
				full[0].Open = []rune{PDF}
				want, wantReport, err := f.Shape(context.Background(), full, ParagraphOptions{Direction: dir})
				if err != nil {
					t.Fatalf("%s: %q: %v", name, s, err)
				}
				if !short.ascii || want.ascii {
					t.Fatalf("%s: %q: short path %v and %v, want true and false", name, s, short.ascii, want.ascii)
				}
				sameParagraph(t, name+": "+s, short, want)
				if !reflect.DeepEqual(shortReport, wantReport) {
					t.Errorf("%s: %q: report %+v, want %+v", name, s, shortReport, wantReport)
				}
			}
		}
	}
}

// sameParagraph fails the test where got differs from want in what a
// caller reads.
func sameParagraph(t *testing.T, name string, got, want *Paragraph) {
	t.Helper()
	if got.Len() != want.Len() || got.Direction() != want.Direction() {
		t.Fatalf("%q: %d characters in direction %d, want %d in %d", name, got.Len(), got.Direction(), want.Len(), want.Direction())
	}
	n := got.Len()
	for i := range n {
		if got.Advance(i) != want.Advance(i) || got.Break(i) != want.Break(i) || got.GraphemeStart(i) != want.GraphemeStart(i) || got.ClusterStart(i) != want.ClusterStart(i) {
			t.Fatalf("%q: character %d: advance %v, break %d, grapheme %v, cluster %v, want %v, %d, %v, %v", name, i,
				got.Advance(i), got.Break(i), got.GraphemeStart(i), got.ClusterStart(i),
				want.Advance(i), want.Break(i), want.GraphemeStart(i), want.ClusterStart(i))
		}
	}
	if got.MinContent() != want.MinContent() || got.MaxContent() != want.MaxContent() {
		t.Errorf("%q: intrinsic widths %v and %v, want %v and %v", name, got.MinContent(), got.MaxContent(), want.MinContent(), want.MaxContent())
	}
	for _, r := range [][2]int{{0, n}, {n / 4, 3 * n / 4}} {
		if g, w := got.Line(r[0], r[1], true), want.Line(r[0], r[1], true); !reflect.DeepEqual(g, w) {
			t.Errorf("%q: line %v is %+v, want %+v", name, r, g, w)
		}
	}
}

// TestShape_ASCIICutsALongRunTheSame locks that a run long enough for the
// full path to cut is cut the same on the short one, whatever the index has
// shaped before.
func TestShape_ASCIICutsALongRunTheSame(t *testing.T) {
	f := newTestFonts(t, sansFamily()...)
	runs := []ParagraphRun{{Text: strings.Repeat("AB CA ", maxBidiRunes/6+100), Style: style()}}
	full := slices.Clone(runs)
	full[0].Open = []rune{PDF}
	want := shape(t, f, full, ParagraphOptions{})
	for range 3 {
		if got := shape(t, f, runs, ParagraphOptions{}); len(got.items) != len(want.items) || len(got.items) < 2 {
			t.Fatalf("%d items, want %d, two or more", len(got.items), len(want.items))
		}
	}
}

// TestShape_ASCIIPathExcludes locks what keeps a paragraph off the short
// path.
func TestShape_ASCIIPathExcludes(t *testing.T) {
	plain := ParagraphRun{Text: "AB", Style: style()}
	upright := plain
	upright.Style.Orientation = OrientMixed
	for name, tc := range map[string]struct {
		run  ParagraphRun
		opts ParagraphOptions
		want bool
	}{
		"plain":         {run: plain, want: true},
		"right to left": {run: plain, opts: ParagraphOptions{Direction: RightToLeft}},
		"accent":        {run: ParagraphRun{Text: "\u00c0", Style: style()}},
		"tab":           {run: ParagraphRun{Text: "A\tB", Style: style()}},
		"delete":        {run: ParagraphRun{Text: "A\x7f", Style: style()}},
		"override":      {run: ParagraphRun{Text: "AB", Style: style(), Override: RightToLeft}},
		"isolate":       {run: ParagraphRun{Text: "AB", Style: style(), Open: []rune{RLI}, Close: []rune{PDI}}},
		"object":        {run: ParagraphRun{Object: &Object{Width: 1}}},
		"vertical":      {run: upright},
	} {
		if got := asciiRuns([]ParagraphRun{tc.run}, tc.opts); got != tc.want {
			t.Errorf("%s: short path %v, want %v", name, got, tc.want)
		}
	}
}
