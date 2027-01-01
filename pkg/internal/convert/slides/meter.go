package slides

import (
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// What a part of the model holds, in bytes: a reader charges each to the
// memory budget as it reads it ([Meter]).
const (
	// ShapeSize is a shape with its geometry and its text body.
	ShapeSize     = int64(unsafe.Sizeof(Shape{}) + unsafe.Sizeof(shape.Geometry{}) + unsafe.Sizeof(TextBody{}))
	ParagraphSize = int64(unsafe.Sizeof(Paragraph{}))
	RunSize       = int64(unsafe.Sizeof(Run{}))
	CellSize      = int64(unsafe.Sizeof(TableCell{}))
	StopSize      = int64(unsafe.Sizeof(typeset.ColorStop{}))
	TabStopSize   = int64(unsafe.Sizeof(css.TabStop{}))
	CommentSize   = int64(unsafe.Sizeof(Comment{}) + unsafe.Sizeof(typeset.Comment{}))
	FieldSize     = int64(unsafe.Sizeof(FormField{}))
)

// Meter charges the model a reader makes to the memory budget. The model
// may be far larger than its source: a table's cells may be repeated by a
// count, and a master's shapes are read again for every slide that shows them
// its own way.
type Meter struct {
	mem  *limits.Budget
	held int64
}

// NewMeter returns a meter that charges mem.
func NewMeter(mem *limits.Budget) Meter { return Meter{mem: mem} }

// Take charges count parts of the model of size bytes each, false once the
// budget refuses, which stops the conversion ([Meter.Err]).
func (m *Meter) Take(count int, size int64, what string) bool {
	if !m.mem.Take(int64(count), size, what) {
		return false
	}
	m.held += int64(count) * size
	return true
}

// Measure runs read, whose model is dropped when it returns, and gives back
// what the meter took for it.
func (m *Meter) Measure(read func()) {
	held := m.held
	read()
	m.mem.Release(m.held - held)
	m.held = held
}

// Err returns the budget's refusal, nil while it holds.
func (m *Meter) Err() error { return m.mem.Err() }
