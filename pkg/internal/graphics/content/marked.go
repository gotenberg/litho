package content

// UnclosedMarkedContent reports how ops leave their marked-content sequences.
// tail is the index of the first operator past the last point where every
// sequence ops open is closed, or len(ops) when ops close all of them, and open
// is how many sequences are still open at the end. ISO 32000-1, 14.6 delimits a
// sequence by its BMC or BDC and the matching EMC and requires the pair to lie
// in one content stream, so a sequence open at the end of a page's content or
// of a form is no sequence at all. An EMC with no sequence open closes nothing.
func UnclosedMarkedContent(ops []Operation) (tail, open int) {
	var sequences OpenSequences
	for i, op := range ops {
		if sequences.Add(op) && sequences == 0 {
			tail = i + 1
		}
	}
	if sequences == 0 {
		return len(ops), 0
	}
	return tail, int(sequences)
}

// OpenSequences counts the marked-content sequences the operations given to
// it leave open, as [UnclosedMarkedContent] counts them.
type OpenSequences int

// Add counts op, the next operation of the stream, and reports whether it
// closes a sequence.
func (n *OpenSequences) Add(op Operation) bool {
	switch op.Operator {
	case "BMC", "BDC":
		*n++
	case "EMC":
		if *n > 0 {
			*n--
			return true
		}
	}
	return false
}
