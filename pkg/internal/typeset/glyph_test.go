package typeset_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/embed"
)

// placed is one glyph of a hand-made run: its glyph name in markFace, its
// place and the characters it stands for.
type placed struct {
	glyph string
	x, y  float64
	text  string
}

// clusterRuns returns runs of the glyphs a shaper makes off the baseline
// and for clusters of several characters: a ligature, vowelled Arabic
// whose marks sit above and below the baseline, an emoji ZWJ sequence, an
// upright column of CJK, a glyph at -0, a cluster past 64 KiB and a glyph
// that stands for nothing. add builds each run.
func clusterRuns(t *testing.T, add func(run *typeset.Text, gids map[string]uint16, gs []placed)) []typeset.Fragment {
	face, gids := markFace(t)
	long := strings.Repeat("ab", 33_000)
	runs := []struct {
		upright bool
		glyphs  []placed
	}{
		{glyphs: []placed{{"a", 0, 0, "ffi"}, {"b", 5, 0, "b"}, {"c", 10, 0, "c"}}},
		{glyphs: []placed{{"a", 0, 0, "بِ"}, {"́", 0, 2.5, ""}, {"b", 5, 0, "سْ"}, {"alt", 5, -3.25, ""}, {"c", 10, 0, "م"}}},
		{glyphs: []placed{{"alt", 0, 0, "👩‍💻"}, {"a", 12, 0, "a"}, {"space", 17, 0, " "}, {"b", 19.5, 0, "👍🏽"}}},
		{upright: true, glyphs: []placed{{"a", 0, 5, "日"}, {"b", 10, 5.5, "本"}, {"c", 20, 6, "語"}, {"alt", 30, 5, "、"}}},
		{glyphs: []placed{{"a", 0, math.Copysign(0, -1), "a"}, {"b", 5, 0, "b"}}},
		{glyphs: []placed{{"a", 0, 0, long}, {"b", 5, 0, ""}, {"c", 10, 1, "c"}}},
		{glyphs: []placed{{"alt", 0, 0, ""}}},
	}
	var out []typeset.Fragment
	for i, r := range runs {
		run := &typeset.Text{Face: face, Size: 10, Color: typeset.Black, Origin: typeset.Point{X: 20, Y: 20 + 30*float64(i)}, Upright: r.upright}
		add(run, gids, r.glyphs)
		out = append(out, run)
	}
	return out
}

// TestWriteGlyphsOffTheBaselineAndClusters locks the content stream, the
// file and the extracted text of runs whose glyphs sit off the baseline
// and stand for clusters of several characters, however the runs are
// built: glyph by glyph, by a [typeset.RunText], or joined from two runs.
func TestWriteGlyphsOffTheBaselineAndClusters(t *testing.T) {
	t.Parallel()
	const (
		wantContent = "d7db3ea80bf22b9ce0230a29e4ce8307a62d3290e4fdd35406d596dac04b1bdc"
		wantFile    = "4bec64018c324e87fa216aee15f148a07d3d2ccbba13c5d9919dc95a67515f86"
		wantText    = "975d7ae343e9b81ed06060cb78a7fd490095bffc8003178e810b50202de7ae0a"
	)
	builds := map[string]func(run *typeset.Text, gids map[string]uint16, gs []placed){
		"glyph by glyph": func(run *typeset.Text, gids map[string]uint16, gs []placed) {
			for _, g := range gs {
				run.AddGlyph(gids[g.glyph], g.x, g.y, g.text)
			}
		},
		"run text": func(run *typeset.Text, gids map[string]uint16, gs []placed) {
			var rt typeset.RunText
			run.Glyphs = make([]typeset.Glyph, len(gs))
			for i, g := range gs {
				run.Glyphs[i] = rt.Glyph(gids[g.glyph], g.x, g.text)
			}
			rt.Finish(run)
			for i, g := range gs {
				run.SetGlyphY(i, g.y)
			}
		},
		"joined": func(run *typeset.Text, gids map[string]uint16, gs []placed) {
			var head, tail typeset.Text
			for i, g := range gs {
				part := &head
				if i >= len(gs)/2 {
					part = &tail
				}
				part.AddGlyph(gids[g.glyph], g.x, g.y, g.text)
			}
			run.AppendGlyphs(&head, 0, len(head.Glyphs))
			run.AppendGlyphs(&tail, 0, len(tail.Glyphs))
		},
	}
	for name, build := range builds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			page := &typeset.Page{Width: 300, Height: 250, Content: clusterRuns(t, build)}
			out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
			text, err := open(t, out).ExtractText(context.Background(), 1)
			if err != nil {
				t.Fatalf("ExtractText: %v", err)
			}
			content := sha256.Sum256(inflated(t, out))
			file := sha256.Sum256(out)
			read := sha256.Sum256([]byte(text))
			if got := hex.EncodeToString(content[:]); got != wantContent {
				t.Errorf("content stream %s, want %s", got, wantContent)
			}
			if got := hex.EncodeToString(file[:]); got != wantFile {
				t.Errorf("file %s, want %s", got, wantFile)
			}
			if got := hex.EncodeToString(read[:]); got != wantText {
				t.Errorf("text %s, want %s", got, wantText)
			}
		})
	}
}

// TestText_GlyphTextKeepsTheCharacters pins that a glyph reads back the
// characters it was given, however its run was built: none, one ASCII
// character, a byte that is not UTF-8, a cluster of several characters
// and one past 64 KiB.
func TestText_GlyphTextKeepsTheCharacters(t *testing.T) {
	t.Parallel()
	texts := []string{"", "a", "\x80", "é", "a", "fi", "👩‍💻", strings.Repeat("é", 40_000), " "}
	var added, built, joined typeset.Text
	var rt typeset.RunText
	for i, s := range texts {
		added.AddGlyph(uint16(i), float64(i), 0, s)
		built.Glyphs = append(built.Glyphs, rt.Glyph(uint16(i), float64(i), s))
	}
	rt.Finish(&built)
	var head typeset.Text
	for i, s := range texts[:3] {
		head.AddGlyph(uint16(i), float64(i), 0, s)
	}
	joined.AppendGlyphs(&head, 0, len(head.Glyphs))
	joined.AppendGlyphs(&added, 3, len(added.Glyphs))
	for name, run := range map[string]*typeset.Text{"added": &added, "built": &built, "joined": &joined} {
		for i, want := range texts {
			if got := run.GlyphText(i); got != want {
				t.Errorf("%s: glyph %d reads %q, want %q", name, i, got[:min(len(got), 16)], want[:min(len(want), 16)])
			}
		}
	}
}

// TestWriteKeepsGlyphsInPlaceWithoutSmallAdjustments locks that a reader
// that moves by the widths and the adjustments of a run finds every glyph
// within a thousandth of a point of its place at 10 points, however many
// adjustments too small to write come one after the other, and that glyphs
// at their own advances are one string.
func TestWriteKeepsGlyphsInPlaceWithoutSmallAdjustments(t *testing.T) {
	t.Parallel()
	face, gids := markFace(t)
	font, err := embed.Load(context.Background(), face.Program)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := font.Width(gids["a"])
	advance := embed.ScaledWidth(w, float64(font.UnitsPerEm())) / 1000 * 10
	for name, tc := range map[string]struct {
		extra       float64 // added to each advance, in points
		adjustments bool
	}{
		"own advances": {},
		"a grid step":  {extra: 1.0 / 4096, adjustments: true},
		"spacing":      {extra: 0.5, adjustments: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := &typeset.Text{Face: face, Size: 10, Color: typeset.Black, Origin: typeset.Point{X: 0, Y: 20}}
			const n = 400
			for i := range n {
				run.AddGlyph(gids["a"], float64(i)*(advance+tc.extra), 0, "a")
			}
			out := write(t, &typeset.Document{Pages: []*typeset.Page{{Width: 5000, Height: 40, Content: []typeset.Fragment{run}}}})
			array := regexp.MustCompile(`(?s)\[(<.*?)\] TJ`).FindSubmatch(inflated(t, out))
			if array == nil {
				t.Fatal("no text array in the page's content")
			}
			pen, i, adjusted := 0.0, 0, false
			for el := range strings.FieldsSeq(string(array[1])) {
				if adj, err := strconv.ParseFloat(el, 64); err == nil {
					pen, adjusted = pen-adj/1000*10, true
					continue
				}
				for range (len(el) - len("<>")) / 4 {
					if want := float64(i) * (advance + tc.extra); math.Abs(pen-want) > 1e-3+1e-9 {
						t.Fatalf("glyph %d stands at %v, want %v", i, pen, want)
					}
					pen += advance
					i++
				}
			}
			if i != n || adjusted != tc.adjustments {
				t.Errorf("%d glyphs, adjusted %v, want %d and %v", i, adjusted, n, tc.adjustments)
			}
		})
	}
}
