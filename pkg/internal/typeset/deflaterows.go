package typeset

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// packed is the zlib stream of a picture's samples or of its alpha: data,
// or, for a stream longer than the [PictureStore] keeps in memory, blob in
// the store's file.
type packed struct {
	data []byte
	blob writer.Blob
}

// minRowHold is the least a [rowDeflater] gathers before it writes to a
// file, whatever the store's hold: the compressor hands on some hundred
// bytes at a time.
const minRowHold = 64 << 10

// rowDeflater compresses the rows of one picture into a [packed]. Its
// compressor's state and the compressed bytes it gathers are charged to the
// memory budget of ctx until it is closed. With a [PictureStore] on ctx, it
// gathers no more than the store's hold: the rest goes to a file of its own
// as it is compressed, copied to the store's once it is whole, so that
// pictures encoded at the same time do not wait for each other.
type rowDeflater struct {
	ctx     context.Context //nolint:containedctx // the deflater does not outlive the call that makes it
	mem     *limits.Budget
	store   *PictureStore
	z       *zlib.Writer
	release func()
	buf     bytes.Buffer
	charged int64
	file    *writer.Spool
	parts   []writer.Blob
}

// newRowDeflater returns a rowDeflater at zlib's default level. The caller
// closes it on every path.
func newRowDeflater(ctx context.Context) (*rowDeflater, error) {
	d := &rowDeflater{ctx: ctx, mem: limits.BudgetFrom(ctx), store: pictureStoreFrom(ctx)}
	if err := d.mem.ChargeUnits(1, writer.DeflaterState, "the picture compressor"); err != nil {
		return nil, err
	}
	d.z, d.release = filter.FlateWriter((*rowSink)(d))
	return d, nil
}

// row compresses one row.
func (d *rowDeflater) row(p []byte) error {
	if _, err := d.z.Write(p); err != nil {
		return fmt.Errorf("compressing: %w", err)
	}
	return nil
}

// finish ends the stream and returns it, data in a slice of its own length.
func (d *rowDeflater) finish() (packed, error) {
	if err := d.z.Close(); err != nil {
		return packed{}, fmt.Errorf("compressing: %w", err)
	}
	if d.file == nil {
		// The source outlives the conversion's other buffers: the clone drops
		// the spare capacity the buffer grew.
		return packed{data: bytes.Clone(d.buf.Bytes())}, nil
	}
	if err := d.flush(); err != nil {
		return packed{}, err
	}
	blob, err := d.store.spool.Write(func(w io.Writer) error {
		for _, part := range d.parts {
			if err := d.ctx.Err(); err != nil {
				return err
			}
			if _, err := io.Copy(w, part.Reader()); err != nil {
				return fmt.Errorf("reading the spool file: %w", err)
			}
		}
		return nil
	})
	return packed{blob: blob}, err
}

// flush moves the bytes gathered to the deflater's own file.
func (d *rowDeflater) flush() error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if d.file == nil {
		d.file = writer.NewSpool(d.store.dir)
	}
	part, err := d.file.Put(d.buf.Bytes())
	if err != nil {
		return err
	}
	d.parts = append(d.parts, part)
	d.buf.Reset()
	return nil
}

// close gives back what d was charged and its compressor, and removes its file.
func (d *rowDeflater) close() {
	d.release()
	d.mem.Release(writer.DeflaterState + d.charged)
	if d.file != nil {
		_ = d.file.Close() // a temp file left behind changes no output
	}
}

// rowSink is the writer a [rowDeflater]'s compressor writes to.
type rowSink rowDeflater

// Write gathers p, charging the room the buffer takes before it grows.
func (s *rowSink) Write(p []byte) (int, error) {
	d := (*rowDeflater)(s)
	if d.store != nil && d.store.hold >= 0 && int64(d.buf.Len()+len(p)) > max(d.store.hold, minRowHold) {
		if err := d.flush(); err != nil {
			return 0, err
		}
	}
	if need := d.buf.Len() + len(p); need > d.buf.Cap() {
		// A bytes.Buffer grows to twice its room, or to what it needs.
		room := max(int64(need), 2*int64(d.buf.Cap()))
		if err := d.mem.ChargeUnits(room, 1, "encoded pictures"); err != nil {
			return 0, err
		}
		n, err := d.buf.Write(p)
		d.mem.Release(d.charged)
		d.charged = room
		return n, err
	}
	return d.buf.Write(p)
}

// deflateRows compresses the rows put hands on, rows calls in all, and
// returns their zlib stream. ctx is checked once a row.
func deflateRows(ctx context.Context, rows int, row func(y int, put func([]byte) error) error) (packed, error) {
	d, err := newRowDeflater(ctx)
	if err != nil {
		return packed{}, err
	}
	defer d.close()
	put := d.row // one method value for every row: each is an allocation
	for y := range rows {
		if err := ctx.Err(); err != nil {
			return packed{}, err
		}
		if err := row(y, put); err != nil {
			return packed{}, err
		}
	}
	return d.finish()
}
