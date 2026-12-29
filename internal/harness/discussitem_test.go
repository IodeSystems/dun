package harness

// asides are what h's model has queued to read when it next runs, quietly.
func asides(h *Harness) []string {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	var out []string
	for _, q := range h.queue {
		if q.kind == queuedAside {
			out = append(out, q.text)
		}
	}
	return out
}
