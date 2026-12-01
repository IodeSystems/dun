package harness

// MemoryCall is one dunctl memory call's core (leanMemoryCall), for the
// external tests: a refusal comes back as its text.
func (h *Harness) MemoryCall(a map[string]any) string {
	out, err := h.leanMemoryCall(a)
	if err != nil {
		return "memory: " + err.Error()
	}
	return out
}
