package limits

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"sync"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/models"
)

// Budget is the memory one conversion may hold, as litho accounts it: each
// site that takes memory a document asks for charges what it takes before
// it takes it, and the site that gives it back releases it. A charge past
// the limit is refused with an error wrapping [ErrMemoryBudget] that names
// what was being held, and the refusal sticks: every later charge fails
// too, and the context [WithBudget] returned is cancelled with the same
// error, so every checkpoint of the conversion stops at its next
// ctx.Err().
//
// The account is an estimate, not a measure of the heap: each site charges
// a cost per unit it documents (a byte of source, a decoded pixel, a box
// and its computed style), and the garbage collector holds memory a while
// after it is released. The heap a conversion adds peaks at about twice
// the limit, a refused conversion included, and to about three times it,
// beside the source as it is read, which holds up to three times its size
// while its buffer grows. TestConvert_RefusedPeakWithinTwiceTheBudget in
// pkg/pdf holds twice on the documents it measures.
//
// A Budget is safe for the goroutines of one conversion. The nil *Budget
// is unlimited: its charges always succeed, so code that runs without a
// budget never fails a charge.
type Budget struct {
	limits models.Limits
	limit  int64
	held   atomic.Int64
	peak   atomic.Int64
	// effectPixels counts the pixels of the surfaces the conversion's
	// effects painted ([Budget.TakeEffectPixels]).
	effectPixels atomic.Int64
	// outLimit is l.MaxConvertOutputBytes; made counts the output bytes
	// [Budget.ChargeOutput] accounted.
	outLimit int64
	made     atomic.Int64
	// lasting is the part of what the account holds that lasts until the
	// conversion ends ([Budget.Passing]).
	lasting atomic.Int64
	// spare is the part of what the account holds that the conversion can do
	// without ([Budget.ChargeSpare]).
	spare atomic.Int64

	mu     sync.Mutex
	err    error
	cancel context.CancelCauseFunc

	// tags is the part of held [Budget.ChargeTags] accounted; noTags is set
	// once it was given back, and tagsRefused when a charge past the limit
	// took it.
	tags                int64
	noTags, tagsRefused bool
	// dropSpare gives back what spare counts, nil when nothing was charged
	// since it was called, and dropping is held while it is.
	dropSpare func()
	dropping  sync.Mutex

	// once holds the keys [Budget.ChargeOnce] charged.
	once map[any]struct{}
	// part marks the budget of a part of a conversion ([Budget.Part]), and
	// shares lists the shared memory it was asked for, in order, for
	// [Budget.PassShares].
	part   bool
	shares []share

	// trace, nil unless [Budget.Trace] turned it on, follows the account
	// by what it holds.
	trace *Trace

	// strict, set by [Budget.SetStrict] before the conversion starts,
	// fails a document past a limit instead of lowering what it writes.
	strict bool

	// lease, nil outside a [Pool], is what the conversion holds of it, set
	// by [Budget.Lease] before the conversion starts: leased bytes for what
	// is held, and shared for what [Budget.ChargeOnce] charged. A budget
	// with a lease is charged by one goroutine at a time.
	lease          *Lease
	leased, shared int64
	// ctx is the conversion's, which ends a wait for the pool.
	ctx context.Context //nolint:containedctx // set for the one conversion the budget serves: Charge has none to take
}

// budgetKey addresses the Budget [WithBudget] installs on a context.
type budgetKey struct{}

// WithBudget returns a context that carries a new Budget of
// l.MaxConvertMemoryBytes bytes (its default when zero) and the budgets l
// sets, which [Budget.Limits] returns to the code the conversion runs; the
// Budget; and the function that releases the context's resources, which
// the caller defers. The context is cancelled, with the refusal as its
// cause, when a charge passes the limit.
func WithBudget(ctx context.Context, l models.Limits) (context.Context, *Budget, func()) {
	l = WithDefaults(l)
	ctx, cancel := context.WithCancelCause(ctx)
	b := &Budget{limits: l, limit: l.MaxConvertMemoryBytes, outLimit: l.MaxConvertOutputBytes, cancel: cancel}
	ctx = context.WithValue(ctx, budgetKey{}, b)
	return ctx, b, func() { cancel(nil) }
}

// Lease makes what b holds count in the pool of l too, a new lease or one
// that ended, and returns once the pool lets the conversion start, with the
// context to convert under. again is whether the source can be read again,
// without which the pool never stops the conversion. It fails when ctx ends
// first. A charge may then wait for the pool, and fails for a conversion the
// pool stopped, or refuses because it does not hold it alone; both stick as
// a refusal does.
func (b *Budget) Lease(ctx context.Context, l *Lease, again bool) (context.Context, error) {
	var stop func()
	if again {
		stop = func() { _ = b.Refuse(errStopped) } // the conversion returns it
	}
	b.lease, b.ctx = l, ctx
	if err := l.start(ctx, stop); err != nil {
		return nil, b.Refuse(err)
	}
	return context.WithValue(ctx, leaseKey{}, l), nil
}

// settle makes the lease of b follow held, what b holds after a charge of n
// bytes, shared under key when it is not nil, or a release. What the conversion
// can do without ([Budget.ChargeSpare]) gives way before it waits.
func (b *Budget) settle(held, n int64, key any) error {
	if b.lease == nil {
		return nil
	}
	if key != nil {
		b.refuseSpare()
		b.giveBack(b.held.Load() - n - b.shared)
		if err := b.lease.take(b.ctx, n, key); err != nil {
			return err
		}
		b.shared += n
		return nil
	}
	own := held - b.shared
	if n > 0 && own > b.leased && b.spare.Load() > 0 {
		if more := max(own-b.leased, poolGrain); b.lease.try(more) {
			b.leased += more
			return nil
		}
		b.refuseSpare()
		own = b.held.Load() - b.shared
	}
	if n > 0 && own > b.leased {
		more := max(own-b.leased, poolGrain)
		if err := b.lease.take(b.ctx, more, nil); err != nil {
			return err
		}
		b.leased += more
		return nil
	}
	b.giveBack(own)
	return nil
}

// giveBack gives the pool what the lease holds past own, the bytes the
// conversion holds of its own, when it is worth it.
func (b *Budget) giveBack(own int64) {
	if b.leased-own > 4*poolGrain {
		less := b.leased - own - poolGrain
		b.leased -= less
		b.lease.give(less)
	}
}

// BudgetFrom returns the Budget ctx carries, nil when it carries none.
func BudgetFrom(ctx context.Context) *Budget {
	b, _ := ctx.Value(budgetKey{}).(*Budget) // a type assertion, nil when absent
	return b
}

// Limits returns the budgets of the conversion b accounts, every field
// filled in, or the defaults for a nil b.
func (b *Budget) Limits() models.Limits {
	if b == nil {
		return Default()
	}
	return b.limits
}

// SetStrict makes the conversion fail past a limit instead of lowering
// what it writes. A document whose structure tree passes its cap or the
// limit is refused, not written without tags. A picture past a limit fails instead
// of being read reduced: [Budget.CheckPicture] refuses a picture past
// [models.Limits.MaxImagePixels] for the whole conversion, and
// [Budget.PictureDecodeFits] lets every picture be decoded whole, so the
// account refuses one the budget cannot hold. The caller calls it once,
// before the conversion's goroutines start. A nil b is left as it is.
func (b *Budget) SetStrict() {
	if b != nil {
		b.strict = true
	}
}

// Strict reports whether [Budget.SetStrict] was called on b.
func (b *Budget) Strict() bool {
	return b != nil && b.strict
}

// CheckPicture checks a picture of w by h pixels against
// [models.Limits.MaxImagePixels], failing with an error wrapping
// [ErrPictureTooLarge] past it, or [ErrPictureEmpty] for a side that is not
// positive. A
// picture written as it is (a JPEG) is checked and costs nothing more; a
// decoded one is charged by [Budget.ChargePicture].
//
// Under [Budget.SetStrict] the error past the cap wraps [ErrPictureLimit]
// instead, which stops the conversion ([Stops]), and the refusal sticks as a
// refused charge does: a site that leaves the picture out still fails the
// conversion.
func (b *Budget) CheckPicture(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: %d by %d pixels", ErrPictureEmpty, w, h)
	}
	if capPx := b.Limits().MaxImagePixels; int64(w)*int64(h) > capPx {
		if b.Strict() {
			return b.Refuse(fmt.Errorf("%w: a %d by %d picture, past the limit of %d pixels", ErrPictureLimit, w, h, capPx))
		}
		return fmt.Errorf("%w: a %d by %d picture, past %d pixels", ErrPictureTooLarge, w, h, capPx)
	}
	return nil
}

// RefusePicture ends the conversion for err, which wraps
// [ErrPictureTooLarge], the pixel cap's refusal of a picture that cannot be
// read reduced: left out, it would be missing from the output. It returns the
// refusal, which wraps [ErrPictureLimit]. Any other error is returned as it
// is.
func (b *Budget) RefusePicture(err error) error {
	if !errors.Is(err, ErrPictureTooLarge) {
		return err
	}
	return b.Refuse(fmt.Errorf("%w: %w", ErrPictureLimit, err))
}

// ReducedPicturePixels returns the most pixels a picture read reduced
// keeps: [models.Limits.MaxImagePixels], and no more than half of
// [models.Limits.MaxConvertMemoryBytes] at [DecodedPixelCost] a pixel, so
// that the reduced picture leaves the conversion room for the rest of the
// document. A function of b's limits alone, never of what b holds.
func (b *Budget) ReducedPicturePixels() int64 {
	l := b.Limits()
	return max(min(l.MaxImagePixels, l.MaxConvertMemoryBytes/2/DecodedPixelCost), 1)
}

// PictureDecodeFits reports whether a picture whose decode charges cost
// bytes, its pixels and what its decoder holds beside them, fits
// [models.Limits.MaxConvertMemoryBytes] by itself. One that does not would
// fail the conversion whatever else it holds, so a converter reads it
// reduced instead; one that fits is decoded whole, as the budget may hold
// it. A function of b's limits alone, never of what b holds, so the same
// file gives the same bytes whatever is decoded beside it. Under
// [Budget.SetStrict] it reports true: every picture is decoded whole,
// and the account refuses one it cannot hold.
func (b *Budget) PictureDecodeFits(cost int64) bool {
	if b.Strict() {
		return true
	}
	return cost >= 0 && cost <= b.Limits().MaxConvertMemoryBytes
}

// ChargePicture checks a picture of w by h pixels of colour model m, the model
// its header names, against [models.Limits.MaxImagePixels], failing with an
// error wrapping [ErrPictureTooLarge] past it or [ErrPictureEmpty] for a side
// that is not positive, and charges its decoded pixels ([PixelCost] each) before it is
// decoded. It returns what it charged, for the caller to release once the
// decoded picture is dropped.
func (b *Budget) ChargePicture(w, h int, m color.Model) (int64, error) {
	if err := b.CheckPicture(w, h); err != nil {
		return 0, err
	}
	px := int64(w) * int64(h)
	cost := PixelCost(m)
	if err := b.ChargeUnits(px, cost, "decoded pictures"); err != nil {
		return 0, err
	}
	if b == nil {
		return 0, nil
	}
	return px * cost, nil
}

// Charge accounts n more bytes held for what, a short name of the memory
// ("decoded pictures", "boxes"), and fails with an error wrapping
// [ErrMemoryBudget] when the account would pass the limit or an earlier
// charge already failed. A refused charge is not accounted. A charge of
// zero or less bytes accounts nothing and fails only after a refusal.
//
// A charge that would pass the limit first takes what [Budget.ChargeTags]
// accounted, and is refused only when it does not fit without it.
func (b *Budget) Charge(n int64, what string) error {
	return b.charge(n, what, nil)
}

// charge is [Budget.Charge] for memory other conversions share under key,
// when it is not nil.
func (b *Budget) charge(n int64, what string, key any) error {
	if b == nil {
		return nil
	}
	if err := b.Err(); err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	held := b.held.Add(n)
	if held > b.limit || held < 0 {
		b.refuseSpare()
		held = b.held.Load()
	}
	if (held > b.limit || held < 0) && b.refuseTags() {
		held = b.held.Load()
	}
	if held > b.limit || held < 0 {
		b.held.Add(-n)
		return b.Refuse(fmt.Errorf("%w: holding %d more bytes of %s would pass the limit of %d bytes", ErrMemoryBudget, n, what, b.limit))
	}
	if err := b.settle(held, n, key); err != nil {
		b.held.Add(-n)
		return b.Refuse(err)
	}
	b.note(n, held, what)
	return nil
}

// note records a charge of n bytes that made the account hold held.
func (b *Budget) note(n, held int64, what string) {
	if b.trace != nil {
		b.trace.add(what, n, held)
	}
	for {
		p := b.peak.Load()
		if held <= p || b.peak.CompareAndSwap(p, held) {
			return
		}
	}
}

// ChargeSpare charges n bytes of what the conversion can do without, such as a
// picture kept decoded for its next use, and reports whether they fit: a charge
// that does not refuses nothing. The bytes last until [Budget.ReleaseSpare], as
// those [Budget.Keep] marks do, and a later charge of anything else that would
// pass the limit, or wait for the pool, calls drop first, which releases them
// all.
func (b *Budget) ChargeSpare(n int64, what string, drop func()) bool {
	if b == nil || n <= 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return false
	}
	held := b.held.Load()
	for {
		if n > b.limit-held {
			return false
		}
		if b.held.CompareAndSwap(held, held+n) {
			break
		}
		held = b.held.Load()
	}
	if b.lease != nil {
		if !b.lease.try(n) {
			b.held.Add(-n)
			return false
		}
		b.leased += n
	}
	b.lasting.Add(n)
	b.spare.Add(n)
	b.dropSpare = drop
	b.note(n, held+n, what)
	return true
}

// ReleaseSpare gives back n bytes of [Budget.ChargeSpare].
func (b *Budget) ReleaseSpare(n int64) {
	if b == nil || n <= 0 {
		return
	}
	b.lasting.Add(-n)
	b.spare.Add(-n)
	b.Release(n)
}

// refuseSpare gives back what the conversion can do without for a charge past
// the limit, or waits for another charge to have done so.
func (b *Budget) refuseSpare() {
	b.dropping.Lock()
	defer b.dropping.Unlock()
	b.mu.Lock()
	drop := b.dropSpare
	b.dropSpare = nil
	b.mu.Unlock()
	if drop != nil {
		drop()
	}
}

// ChargeUnits charges count units of cost bytes each, what naming them,
// saturating the product instead of overflowing.
func (b *Budget) ChargeUnits(count, cost int64, what string) error {
	if b == nil || count <= 0 || cost <= 0 {
		return b.Charge(0, what)
	}
	if count > b.limit/cost {
		return b.Charge(b.limit+1, what)
	}
	return b.Charge(count*cost, what)
}

// share is one charge of [Budget.ChargeOnce].
type share struct {
	key  any
	n    int64
	what string
}

// Part returns ctx with the budget of a part of b's conversion that is built
// on a goroutine of its own, and a function that releases it: b's limits, but
// for memory, of which the part holds limit bytes at the most. What the part
// shares with the rest of the conversion ([Budget.ChargeOnce]) lives on in the
// whole: it is not held against limit but listed for [Budget.PassShares].
func (b *Budget) Part(ctx context.Context, limit int64) (context.Context, *Budget, func()) {
	l := b.Limits()
	l.MaxConvertMemoryBytes = min(l.MaxConvertMemoryBytes, limit)
	ctx, part, done := WithBudget(ctx, l)
	part.part, part.strict = true, b.Strict()
	return ctx, part, done
}

// PassShares charges to, the budget of the whole conversion, for the shared
// memory its part b was asked for, in that order.
func (b *Budget) PassShares(to *Budget) error {
	b.mu.Lock()
	shares := b.shares
	b.mu.Unlock()
	for _, s := range shares {
		if err := to.ChargeOnce(s.key, s.n, s.what); err != nil {
			return err
		}
	}
	return nil
}

// ChargeOnce is [Budget.Charge] for memory the conversion shares: n bytes
// are charged the first time it is called with key, and nothing after. The
// budget keeps key reachable as long as it is itself, so a key that points
// at the memory it is charged for is held as long as the account says.
//
// Several conversions may share the memory of one key: each is charged for
// all of it, whether another holds it or a cache does. What a conversion is
// refused then depends on its document and its limits alone, and the
// accounts of the conversions running together never sum to less than what
// they hold.
func (b *Budget) ChargeOnce(key any, n int64, what string) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	_, charged := b.once[key]
	if !charged {
		if b.once == nil {
			b.once = make(map[any]struct{})
		}
		b.once[key] = struct{}{}
		if b.part {
			b.shares = append(b.shares, share{key, n, what})
		}
	}
	b.mu.Unlock()
	if charged || b.part {
		return b.Err()
	}
	if err := b.charge(n, what, key); err != nil {
		return err
	}
	b.Keep(n)
	return nil
}

// ChargeTags charges count structure elements of cost bytes each, the part
// of a document a conversion gives up before it is refused: when this
// charge or a later one, of anything, would pass the limit, the budget
// takes back all that ChargeTags accounted and [Budget.TagsRefused] reports
// true from then on, for the conversion to go on without tags. From then
// on, and after [Budget.ReleaseTags], it accounts nothing. It fails when an
// earlier charge failed and, under [Budget.SetStrict], as
// [Budget.ChargeUnits] does. What decides is the order of the charges
// alone, so one goroutine makes every charge of a conversion that calls it.
func (b *Budget) ChargeTags(count, cost int64) error {
	if b == nil || count <= 0 || cost <= 0 {
		return b.Charge(0, tagsName)
	}
	n := b.limit + 1
	if count <= b.limit/cost {
		n = count * cost
	}
	b.mu.Lock()
	if b.noTags {
		n = 0
	}
	b.tags += n
	b.mu.Unlock()
	return b.Charge(n, tagsName)
}

// tagsName is what a refusal and a [Trace] call the bytes of
// [Budget.ChargeTags].
const tagsName = "structure elements"

// ReleaseTags gives back what [Budget.ChargeTags] accounted, for a
// document that goes on without tags.
func (b *Budget) ReleaseTags() {
	if b == nil {
		return
	}
	b.mu.Lock()
	n := b.tags
	b.tags, b.noTags = 0, true
	b.mu.Unlock()
	b.Release(n)
}

// refuseTags gives back the tags for a charge past the limit and reports
// whether there were any to give.
func (b *Budget) refuseTags() bool {
	b.mu.Lock()
	ok := !b.strict && b.tags > 0
	if ok {
		b.tagsRefused = true
	}
	b.mu.Unlock()
	if ok {
		b.ReleaseTags()
	}
	return ok
}

// TagsRefused reports whether a charge past the limit took back what
// [Budget.ChargeTags] accounted: the document's tags do not fit the budget.
func (b *Budget) TagsRefused() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tagsRefused
}

// Take is [Budget.ChargeUnits] for a site that returns no error: it
// reports whether the charge was accounted. A refusal sticks and cancels
// the conversion's context, so the conversion stops at its next
// checkpoint and reports the refusal.
func (b *Budget) Take(count, cost int64, what string) bool {
	return b.ChargeUnits(count, cost, what) == nil
}

// Release gives back n bytes an earlier charge accounted.
func (b *Budget) Release(n int64) {
	if b == nil || n <= 0 {
		return
	}
	_ = b.settle(b.held.Add(-n), -n, nil) // giving back never fails
	if b.trace != nil {
		b.trace.release(n)
	}
}

// Err returns the refusal that stopped the budget, nil while charges
// succeed.
func (b *Budget) Err() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

// Keep marks n of the bytes the account holds as held until the conversion
// ends, beside those [Budget.ChargeOnce] charged. It charges nothing.
func (b *Budget) Keep(n int64) {
	if b != nil {
		b.lasting.Add(n)
	}
}

// Passing returns the bytes the account holds that nothing marked as held
// until the conversion ends ([Budget.Keep]). A conversion that lays its
// document out in parts, one after the other, reads it before and after a
// part and releases the difference once nothing of the part is left.
func (b *Budget) Passing() int64 {
	if b == nil {
		return 0
	}
	return b.held.Load() - b.lasting.Load()
}

// Held returns the bytes the account holds now.
func (b *Budget) Held() int64 {
	if b == nil {
		return 0
	}
	return b.held.Load()
}

// Left returns the bytes the account may still hold, those of the tags it holds
// ([Budget.ChargeTags]) not counted, and those it can do without
// ([Budget.ChargeSpare]) counted: the default limit for a nil b.
func (b *Budget) Left() int64 {
	if b == nil {
		return DefaultMaxConvertMemoryBytes
	}
	return max(b.limit-b.held.Load()+b.spare.Load(), 0)
}

// Peak returns the most bytes the account has held at once.
func (b *Budget) Peak() int64 {
	if b == nil {
		return 0
	}
	return b.peak.Load()
}

// Refuse records err as the budget's refusal, unless one is recorded
// already, cancels the conversion's context with it and returns the
// recorded refusal: the conversion ends with it at its next checkpoint. A
// converter that reaches a limit where it has no error to return refuses it
// here. The nil *Budget returns err.
func (b *Budget) Refuse(err error) error {
	if b == nil {
		return err
	}
	b.mu.Lock()
	if b.err == nil {
		b.err = err
	}
	err = b.err
	b.mu.Unlock()
	b.cancel(err)
	return err
}

// ChargeOutput accounts n more bytes of output the conversion has made,
// what naming them ("encoded pictures", "the output streams"), and fails
// with an error wrapping [ErrOutputTooLarge] when the bytes made would
// pass [models.Limits.MaxConvertOutputBytes] or an earlier charge, of
// memory or output, already failed. A refusal sticks and cancels the conversion's
// context, as a refused memory charge does. Output is never given back:
// what a conversion made stays made, in its file or in the intermediate
// files it keeps until the file is written. Each byte charged becomes a
// byte of the file, or of a picture the file would hold were its page
// written, so the account never refuses a file within the bound for which
// every picture made is written.
func (b *Budget) ChargeOutput(n int64, what string) error {
	if b == nil {
		return nil
	}
	if err := b.Err(); err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	if made := b.made.Add(n); made > b.outLimit || made < 0 {
		return b.Refuse(fmt.Errorf("%w: writing %d more bytes of %s would pass the limit of %d bytes", ErrOutputTooLarge, n, what, b.outLimit))
	}
	return nil
}

// LimitOutput returns a writer that passes the bytes of the conversion's
// file to w and fails with an error wrapping [ErrOutputTooLarge], writing
// nothing of the write that would carry them past
// [models.Limits.MaxConvertOutputBytes], so w receives at most the bound.
// The refusal sticks and cancels the conversion's context. It counts on
// its own, apart from [Budget.ChargeOutput], since the file repeats the
// bytes that account charged. A nil Budget returns w.
func (b *Budget) LimitOutput(w io.Writer) io.Writer {
	if b == nil {
		return w
	}
	return &outputWriter{w: w, b: b}
}

// outputWriter is the writer [Budget.LimitOutput] returns. n counts the
// bytes written to w.
type outputWriter struct {
	w io.Writer
	b *Budget
	n int64
}

func (o *outputWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > o.b.outLimit-o.n {
		return 0, o.b.Refuse(fmt.Errorf("%w: the file passes the limit of %d bytes", ErrOutputTooLarge, o.b.outLimit))
	}
	n, err := o.w.Write(p)
	o.n += int64(n)
	return n, err
}

// TakeEffectPixels accounts n more pixels of the surfaces the conversion's
// effects paint and reports true, or reports false, accounting nothing,
// when the conversion's surfaces together would pass limit or n is not
// positive. It bounds the work of a document's effects as a whole, where a
// page's bound holds one page: a refused effect falls back to what its
// caller draws without the surface. A nil Budget takes every positive n.
func (b *Budget) TakeEffectPixels(n, limit int64) bool {
	if n <= 0 {
		return false
	}
	if b == nil {
		return true
	}
	for {
		used := b.effectPixels.Load()
		if n > limit-used {
			return false
		}
		if b.effectPixels.CompareAndSwap(used, used+n) {
			return true
		}
	}
}
