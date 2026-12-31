package content

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// contentBytesPerOperation is the content bytes [parseOperations] expects an
// operation to take, from which it sizes the operations it reserves for a
// stream. A stream that takes fewer grows the slice ([operationList.reserve]),
// and one that takes more has the slack past what [operationList.finish] keeps
// cut off when the parse ends.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100171.pdf: 40 of its text pages hold 540,285
//     bytes and 50,400 operations, 10.7 bytes an operation.
const contentBytesPerOperation = 10

// maxReservedOperations caps the operations [parseOperations] reserves before
// it reads any. Anti-DoS guard, not spec-mandated: the reservation follows the
// stream's length, and a stream that is mostly inline image data or white
// space would otherwise reserve room for operations it does not hold. 65,536
// operations take at most 2.5 MiB; a stream that holds more grows the slice
// as it reads them.
const maxReservedOperations = 1 << 16

// minReservedOperations is the fewest operations a parse reserves, and the
// unused room [operationList.finish] keeps on top of a quarter of the
// operations, so that it never copies a reservation of this size.
const minReservedOperations = 16

// contentBytesPerOperand is the content bytes [operationList] expects an
// operand to take, from which it sizes the first block it stores operands in.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100171.pdf: 40 of its text pages hold 540,285
//     bytes and 70,410 operands, 7.7 bytes an operand.
const contentBytesPerOperand = 8

// minOperandBlock and maxOperandBlock bound the room [operationList] gives a
// new block of operands, save one that has to take over a long operation: it
// gets twice the operands read for it. Anti-DoS guard, not spec-mandated: the
// first block is sized from the stream's length before the parse reads any
// operand, and the upper bound keeps a stream that holds few operands from
// reserving room for many; 4,096 operands take at most 64 KiB. The lower bound
// keeps a short stream from allocating a block for each operand.
const (
	minOperandBlock = 8
	maxOperandBlock = 1 << 12
)

// minInterningBytes is the shortest stream whose parse shares the texts and
// the objects of the operands it repeats ([lexer.Lexer.WithInterning],
// [parser.Parser.WithBoxedOperands]). Their tables take about 12 KiB, which a
// shorter stream does not repeat enough operands to pay back.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100171.pdf, thread_400_400760.pdf, pdfjs pdf.pdf,
//     issue18801.pdf: the text of every page, the CMYK conversion of the
//     second and the flattening of the last allocate within 1% of the same
//     objects and 2% of the same bytes whether streams from 0, 256, 1,024 or
//     4,096 bytes share their operands, save the flattening, which 256 bytes
//     saves 2.7% of its objects for 4 MiB more allocated.
const minInterningBytes = 4096

// reservedOperations returns the operations a stream of n bytes is expected
// to hold ([contentBytesPerOperation]), within [minReservedOperations] and
// [maxReservedOperations].
func reservedOperations(n int) int {
	return min(max(n/contentBytesPerOperation, minReservedOperations), maxReservedOperations)
}

// operationList collects the operations of one parse and their operands.
//
// The operands are stored in shared blocks rather than in one slice each
// operation grows by append. The operands of an operation are one run of a
// block, which the operation holds as a slice whose capacity ends at its
// length: an append to it copies, and a write to one of its elements writes
// that operation's operand only, as it would to a slice of its own.
//
// The blocks hold interfaces, never the bytes of the stream: an operand the
// parser read is a value of its own, so the operations live as long as their
// caller keeps them, whatever becomes of the stream they were read from. An
// operation a caller keeps holds its block, and the other operations' operands
// the block holds, alive; the operations of a parse are kept or dropped
// together by every reader of them.
type operationList struct {
	ops []Operation
	// block holds the operands of the operations from blockOps on, and those
	// of the operation being read from start on.
	block    []ast.PdfObject
	start    int
	blockOps int
	// next is the capacity of the next block.
	next int
	// size is the length of the stream in bytes.
	size int64
	// visit, when set, takes each operation as it is read, and the list keeps
	// none ([EachOperation]).
	visit func(Operation)
}

// newOperationList returns a list sized for the operations and the operands
// a stream of n bytes is expected to hold ([contentBytesPerOperation],
// [contentBytesPerOperand]).
func newOperationList(n int) operationList {
	return operationList{
		ops:  make([]Operation, 0, reservedOperations(n)),
		next: min(max(n/contentBytesPerOperand, minOperandBlock), maxOperandBlock),
		size: int64(n),
	}
}

// visitedOperations returns a list that hands each operation to visit and
// keeps none.
func visitedOperations(visit func(Operation)) operationList {
	return operationList{ops: make([]Operation, 0, 1), next: minOperandBlock, visit: visit}
}

// reserve makes room for one more operation, once the parse has read the
// first read bytes of the stream. A list that is full grows by the operations
// the rest of the stream holds when it is as dense as those bytes, by a
// quarter at least and to twice its length at most: append, which grows a long
// slice by a quarter each time, allocates five times what the list ends with,
// and a stream dense at its start alone reserves no more than it has shown.
func (l *operationList) reserve(read int64) {
	n := int64(len(l.ops))
	if n < int64(cap(l.ops)) || l.visit != nil {
		return
	}
	rest := (l.size - read) / max(read/max(n, 1), 1)
	more := min(max(rest, n/4), n) + minReservedOperations
	l.ops = slices.Grow(l.ops, intconv.Clamp(more))
}

// addOperand stores obj as the next operand of the operation being read.
func (l *operationList) addOperand(obj ast.PdfObject) {
	if len(l.block) == cap(l.block) {
		pending := l.block[l.start:]
		block := make([]ast.PdfObject, len(pending), max(l.next, 2*len(pending)))
		copy(block, pending)
		// The pending operands move to the new block: the old one, kept alive
		// by the operations stored in it, does not keep them too.
		clear(pending)
		l.block, l.start, l.blockOps = block, 0, len(l.ops)
		l.next = min(2*l.next, maxOperandBlock)
	}
	l.block = append(l.block, obj)
}

// pendingOperands returns how many operands the operation being read holds so
// far.
func (l *operationList) pendingOperands() int {
	return len(l.block) - l.start
}

// dropOperands discards the operands of the operation being read.
func (l *operationList) dropOperands() {
	clear(l.block[l.start:])
	l.block = l.block[:l.start]
}

// add appends the operation of operator over the operands read since the last
// one, none when there are none, and returns where the list holds it.
func (l *operationList) add(operator string) *Operation {
	var operands []ast.PdfObject
	if end := len(l.block); end > l.start {
		operands = l.block[l.start:end:end]
		l.start = end
	}
	if l.visit != nil {
		// The room of the operation goes to the next one, so what it holds
		// is good until then.
		l.ops = append(l.ops[:0], Operation{Operator: operator, Operands: operands})
		l.block, l.start = l.block[:0], 0
		l.visit(l.ops[0])
		return &l.ops[0]
	}
	l.ops = append(l.ops, Operation{Operator: operator, Operands: operands})
	return &l.ops[len(l.ops)-1]
}

// finish drops the operands no operator took and returns the operations
// collected. Unused room past a quarter of what was used, plus
// [minReservedOperations] operations or [minOperandBlock] operands, is given
// back: the operations are copied to their number, and the operands of the
// last block to theirs, so that a caller keeps little room the stream did not
// fill. A list that hands its operations on returns none, in a slice that is
// not nil.
func (l *operationList) finish() []Operation {
	if l.visit != nil {
		return l.ops[:0]
	}
	l.dropOperands()
	if used := len(l.block); cap(l.block)-used > used/4+minOperandBlock {
		block := make([]ast.PdfObject, used)
		copy(block, l.block)
		// Every operation from blockOps on holds the next run of the block.
		off := 0
		for i := l.blockOps; i < len(l.ops); i++ {
			if n := len(l.ops[i].Operands); n > 0 {
				l.ops[i].Operands = block[off : off+n : off+n]
				off += n
			}
		}
		l.block = block
	}
	if slack := cap(l.ops) - len(l.ops); slack > len(l.ops)/4+minReservedOperations {
		return append(make([]Operation, 0, len(l.ops)), l.ops...)
	}
	return l.ops
}
