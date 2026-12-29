package harness

// What a file edit may change is plansvc's (plansvc.CheckText, the plan
// file's one ratchet: dun's fields, a child's own step only, a [>] step's
// dispatch); here is only who the writer is.

// Who changes the plan file: the main session (root) or a sub-agent (child,
// with the one step it works).
type who struct {
	child bool
	step  string
}

// own is the step whose child w is ("" the root).
func (w who) own() string {
	if w.child {
		return w.step
	}
	return ""
}

// writer is who h's file edits are: a child's are its own step's only.
func (h *Harness) writer() who {
	if h.parent != nil {
		return who{child: true} // an in-process child (a discussion's, an artifact chat's) works no step
	}
	return who{}
}
