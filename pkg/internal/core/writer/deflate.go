package writer

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/filter"
)

// DeflaterState is what the compressor of a [Deflater] holds once it has
// compressed a stream: the zlib writer at the default level, its hash
// tables, block buffers, and the history of its matches, which it makes when
// it compresses its first block. TestDeflaterStateCoversACompressedStream
// fails when the compressor of the Go release outgrows it.
const DeflaterState = 1088 << 10

// Deflater compresses streams one after another at zlib's default level into
// one output buffer, reset between streams. A new zlib writer allocates
// [DeflaterState] bytes before its first output, so each stream takes one of
// [filter.FlateWriter]: a document of a few hundred bytes, as those a filtered
// picture is drawn through, builds none.
//
// A Deflater is used by one goroutine. Its zero value is ready to use, and
// it holds nothing beyond its value once dropped.
type Deflater struct {
	used bool
	buf  bytes.Buffer
}

// Deflate returns data zlib-compressed, the format the FlateDecode filter
// reads (ISO 32000-1, 7.4.4), in a slice of its own whose capacity is its
// length. A zlib writer reset is in the state a new one starts in
// (compress/flate, Writer.Reset), so the bytes are the ones a new writer
// writes.
func (d *Deflater) Deflate(data []byte) ([]byte, error) {
	return d.deflateParts(data, nil)
}

// deflateParts returns what [Deflater.Deflate] returns for head followed by
// tail, for a caller that would otherwise join the two. The compressor writes
// a block once its window is full, so where the writes are cut moves no byte.
func (d *Deflater) deflateParts(head, tail []byte) ([]byte, error) {
	d.buf.Reset()
	z, release := d.writer(&d.buf)
	defer release()
	for _, part := range [...][]byte{head, tail} {
		if _, err := z.Write(part); err != nil {
			return nil, fmt.Errorf("compressing: %w", err)
		}
	}
	if err := z.Close(); err != nil {
		return nil, fmt.Errorf("compressing: %w", err)
	}
	out := make([]byte, d.buf.Len())
	copy(out, d.buf.Bytes())
	return out, nil
}

// DeflateTo writes to dst the bytes [Deflater.Deflate] returns for those of
// src, as it reads them.
func (d *Deflater) DeflateTo(dst io.Writer, src io.Reader) error {
	z, release := d.writer(dst)
	defer release()
	if _, err := io.Copy(z, src); err != nil {
		return fmt.Errorf("compressing: %w", err)
	}
	if err := z.Close(); err != nil {
		return fmt.Errorf("compressing: %w", err)
	}
	return nil
}

// writer returns a compressor of a new stream to dst, and the function that
// gives it back.
func (d *Deflater) writer(dst io.Writer) (*zlib.Writer, func()) {
	d.used = true
	return filter.FlateWriter(dst)
}

// Held returns the bytes to count for d between streams: [DeflaterState] once
// it has compressed one, for the compressor it keeps in use, and the capacity
// of its output buffer, which grows to the largest stream it has compressed.
func (d *Deflater) Held() int64 {
	if !d.used {
		return 0
	}
	return DeflaterState + int64(d.buf.Cap())
}
