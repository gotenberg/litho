package text

import (
	"sync"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/segmenter"
	"github.com/go-text/typesetting/shaping"
)

// printableASCII reports that every character of s is one of U+0020 to
// U+007E.
func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// asciiRuns reports a paragraph of printable ASCII alone, set in a
// horizontal line from left to right without a directional control: its
// characters all lie at level 0 (UAX #9), each is a grapheme cluster of its
// own (UAX #29), and their script is Latin or Common. [Fonts.Shape] then
// resolves none of them, and leaves the line breaks to the first caller
// that asks ([Paragraph.breaks]).
func asciiRuns(runs []ParagraphRun, opts ParagraphOptions) bool {
	if opts.Direction == RightToLeft {
		return false
	}
	for i := range runs {
		r := &runs[i]
		if r.Object != nil || r.Style.Orientation != OrientNone || r.Override != DirectionAuto || len(r.Open) > 0 || len(r.Close) > 0 || !printableASCII(r.Text) {
			return false
		}
	}
	return true
}

// breaks returns the break opportunities of p, found on the first call for
// a paragraph of printable ASCII ([asciiRuns]).
func (p *Paragraph) breaks() []Break {
	if p.brk == nil && len(p.text) > 0 {
		p.brk = make([]Break, len(p.text))
		seg := asciiSegmenters.Get().(*segmenter.Segmenter)
		seg.Init(p.text)
		for it := seg.LineIterator(); it.Next(); {
			if o := it.Line().Offset; o > 0 && o < len(p.text) {
				p.brk[o] = BreakAllowed
			}
		}
		asciiSegmenters.Put(seg)
	}
	return p.brk
}

// asciiSegmenters holds the segmenters [Paragraph.breaks] uses, for their
// buffers.
var asciiSegmenters = sync.Pool{New: func() any { return new(segmenter.Segmenter) }}

// asciiKey is what the language of an item of ASCII text depends on.
type asciiKey struct {
	lang   language.Language
	script language.Script
}

// asciiItem returns the one item [layoutState.split] cuts in into, a range
// of printable ASCII in a left-to-right paragraph: the script of its
// letters, or Common without one, and the language go-text's segmenter
// gives that script, asked of it the first time; false when it is not
// known yet, or for a range long enough to be cut in pieces.
func (st *layoutState) asciiItem(in shaping.Input) (shaping.Input, bool) {
	if in.RunEnd-in.RunStart > maxBidiRunes {
		return in, false
	}
	in.Script = language.Common
	for _, r := range in.Text[in.RunStart:in.RunEnd] {
		if c := r | 0x20; c >= 'a' && c <= 'z' {
			in.Script = language.Latin
			break
		}
	}
	lang, ok := st.kit.langs[asciiKey{in.Language, in.Script}]
	in.Language, in.Direction = lang, di.DirectionLTR
	return in, ok
}

// noteLanguage records what the segmenter made of the language lang in item
// ([layoutState.asciiItem]).
func (st *layoutState) noteLanguage(lang language.Language, item *shaping.Input) {
	k := st.kit
	if len(k.langs) >= maxKitPlans {
		clear(k.langs)
	}
	if k.langs == nil {
		k.langs = map[asciiKey]language.Language{}
	}
	k.langs[asciiKey{lang, item.Script}] = item.Language
}

// asciiFace reports that the primary face of s draws every printable ASCII
// character of a run itself, as text: the run then takes one face, holds no
// emoji sequence and is not split.
func (st *layoutState) asciiFace(s *styleState) bool {
	if s.refs != nil || s.style.emojiVariant() == EmojiEmoji || s.primary.colourTables() != 0 {
		return false
	}
	face := st.face(s.primary)
	kf := st.kit.faces[s.primary]
	if kf.ascii == 0 {
		kf.ascii = 1
		for r := rune(0x20); r <= 0x7e; r++ {
			if gid, ok := face.NominalGlyph(r); !ok || gid == 0 {
				kf.ascii = -1
				break
			}
		}
		st.kit.faces[s.primary] = kf
	}
	return kf.ascii > 0
}
