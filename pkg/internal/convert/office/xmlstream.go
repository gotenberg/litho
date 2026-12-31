package office

import (
	"bufio"
	"io"

	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// freeTokenBytes is how many bytes an XML decoder reads for one token, a
// start tag with its attributes, a run of character data, a comment,
// before the memory budget is charged for it: XML 1.0 bounds no token, and
// encoding/xml holds a whole token before it returns it, so a part of a few
// hundred kilobytes that inflates to one run of white space would hold a
// hundred MiB at once.
//
// # Corpus evidence
//
//   - All Office corpora: the largest token is an 11.3 MB start tag, the
//     table:consolidation of libreoffice/ods tdf136551.ods content.xml;
//     the next largest is 58 KB (libreoffice/docx crop-roundtrip.docx).
const freeTokenBytes = 1 << 20

// tokenByteCost is what a byte of a long token costs while the decoder
// reads it: the buffer that holds it, up to twice as large, the buffer it
// outgrew, and the string made of it. A record of a binary part costs the
// same: its text is UTF-16, whose string takes three bytes for two at most.
const tokenByteCost = 4

// TokenReader feeds an XML decoder from a stream of a part's bytes,
// charging the memory budget for what the decoder has read since the last
// token its caller took, past [freeTokenBytes]. It is an [io.ByteReader], so encoding/xml reads it
// directly, without a buffer of its own; a decoder's charset reader reads
// it through Read. A stream that opens with a UTF-16 byte order mark is
// decoded to UTF-8 as it is read, the mark left out (XML 1.0, 4.3.3: an
// entity in UTF-16 begins with the mark, which encoding/xml does not
// read), so a caller's charset reader takes a UTF-16 declaration as
// UTF-8. A reader of a part made of binary records takes each record for a
// token. A TokenReader is used by one goroutine.
type TokenReader struct {
	r   *bufio.Reader
	mem *limits.Budget
	// since counts the bytes of the token being read, and room those
	// charged for: held bytes of the budget, and freeTokenBytes.
	since, room, held int64
	// win is what r has buffered and the decoder may take before the
	// budget is asked again: ReadByte returns win[next:] without a call
	// into r, which still holds the next bytes returned.
	win  []byte
	next int
	// sniffed marks the byte order mark looked for, on the first read.
	sniffed bool
}

// NewTokenReader returns a TokenReader over r that charges mem.
func NewTokenReader(r io.Reader, mem *limits.Budget) *TokenReader {
	return &TokenReader{r: bufio.NewReader(r), mem: mem, room: freeTokenBytes}
}

// Mark starts the count of the next token: the caller calls it each time
// the decoder returns one.
func (t *TokenReader) Mark() {
	t.since = 0
	if t.held > 0 {
		t.mem.Release(t.held)
		t.room, t.held = freeTokenBytes, 0
	}
}

// Peek returns the next n bytes, fewer at the end of the stream, and leaves
// them to be read: the kind of a part shows in its first bytes. The slice is
// good until the next read.
func (t *TokenReader) Peek(n int) []byte {
	t.drop()
	// The read that follows asks the source again and reports its error.
	head, _ := t.r.Peek(n)
	return head
}

// grow makes room for a token twice as long as the one read so far.
func (t *TokenReader) grow() error {
	if err := t.mem.ChargeUnits(t.room, tokenByteCost, "a long token or record"); err != nil {
		return err
	}
	t.held += t.room * tokenByteCost
	t.room *= 2
	return nil
}

// sniff looks once for a UTF-16 byte order mark at the start of the
// stream and, when it finds one, reads the rest through a UTF-16 decoder.
// The decoder buffers what it reads, so a stream that holds no mark keeps
// its plain buffered reader.
func (t *TokenReader) sniff() {
	t.sniffed = true
	// A stream shorter than the mark holds none, and the read that follows
	// asks the source again and reports its error.
	head, _ := t.r.Peek(2)
	if len(head) == 2 && (head[0] == 0xFF && head[1] == 0xFE || head[0] == 0xFE && head[1] == 0xFF) {
		t.r = bufio.NewReader(transform.NewReader(t.r, unicode.UTF16(unicode.BigEndian, unicode.ExpectBOM).NewDecoder()))
	}
}

// ReadByte returns the next byte, failing with the memory budget's error
// when it refuses the token.
func (t *TokenReader) ReadByte() (byte, error) {
	if t.next >= len(t.win) {
		if err := t.fill(); err != nil {
			return 0, err // the decoder reports io.EOF as the end of the part: wrapping would hide it
		}
	}
	b := t.win[t.next]
	t.next++
	t.since++
	return b, nil
}

// fill makes room for the next byte and takes a new window, never longer
// than the room left, nor than freeTokenBytes, the room a [TokenReader.Mark]
// may leave.
func (t *TokenReader) fill() error {
	if !t.sniffed {
		t.sniff()
	}
	t.drop()
	if t.since >= t.room {
		if err := t.grow(); err != nil {
			return err
		}
	}
	if _, err := t.r.Peek(1); err != nil {
		return err
	}
	t.win, _ = t.r.Peek(int(min(int64(t.r.Buffered()), t.room-t.since, freeTokenBytes))) // fits int: at most Buffered; buffered, so it cannot fail
	return nil
}

// drop discards from r the bytes ReadByte returned, and the window with
// them.
func (t *TokenReader) drop() {
	_, _ = t.r.Discard(t.next) // buffered: cannot fail
	t.win, t.next = nil, 0
}

// Read reads into p, failing with the memory budget's error when it
// refuses the token.
func (t *TokenReader) Read(p []byte) (int, error) {
	if !t.sniffed {
		t.sniff()
	}
	t.drop()
	if t.since >= t.room {
		if err := t.grow(); err != nil {
			return 0, err
		}
	}
	p = p[:min(int64(len(p)), t.room-t.since)]
	n, err := t.r.Read(p)
	t.since += int64(n)
	return n, err // the decoder reports io.EOF as the end of the part: wrapping would hide it
}
