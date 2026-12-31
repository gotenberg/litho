package ooxml

import (
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// elementsPerCharge is how many elements a tree gains between two charges
// of the memory budget.
const elementsPerCharge = 4096

// TreeCharge charges a conversion's memory budget for the element tree a
// part is read into: [limits.XMLElementCost] an element, and its strings
// past what the elements cover ([office.TextCharge]). Every reader that
// builds a tree counts it here, whatever the bytes of the part, so a
// document costs the same in each form it is saved in.
//
// A TreeCharge counts one tree and is not safe for concurrent use.
type TreeCharge struct {
	mem *limits.Budget
	// count is the elements of every tree of the conversion, which paces
	// the charges: many small parts are charged as one large one.
	count    *int
	text     office.TextCharge
	charged  int64
	maxDepth int
}

// NewTreeCharge returns the charge of one tree on mem, which may be nil. It
// adds the tree's elements to count.
func NewTreeCharge(mem *limits.Budget, count *int) *TreeCharge {
	return &TreeCharge{mem: mem, count: count, text: *office.NewTextCharge(mem), maxDepth: mem.Limits().MaxConvertDepth}
}

// Element counts an element at depth, 1 for the root. It fails with the
// budget's refusal, and past [models.Limits.MaxConvertDepth] with
// limits.ErrInputTooLarge.
func (c *TreeCharge) Element(depth int) error {
	*c.count++
	c.text.Element()
	if *c.count%elementsPerCharge == 0 {
		if err := c.mem.ChargeUnits(elementsPerCharge, limits.XMLElementCost, "XML trees"); err != nil {
			return err
		}
		c.charged += elementsPerCharge * limits.XMLElementCost
	}
	if depth > c.maxDepth {
		// Refused rather than returned alone: a reader that goes on
		// without a part it cannot read would leave its content out.
		return c.mem.Refuse(limits.TooDeep(c.maxDepth))
	}
	return nil
}

// Text counts n more bytes of strings the tree keeps, its attribute values
// and character data. It fails with the budget's refusal.
func (c *TreeCharge) Text(n int) error { return c.text.Add(n) }

// Hold ends the count and returns what the tree holds of the budget. It
// fails with the budget's refusal.
func (c *TreeCharge) Hold() (office.TreeHold, error) {
	if err := c.text.Settle(); err != nil {
		return office.TreeHold{}, err
	}
	return c.text.Hold(c.charged + c.text.Charged()), nil
}
