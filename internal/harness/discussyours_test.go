package harness

import (
	"testing"
)

// yoursItem records the person's question and its answer in h's session.
func yoursItem(t *testing.T, h *Harness) {
	t.Helper()
	personSays(h, "m1", "why is CI red on dev?")
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"why is CI red on dev?"}, "kinds": []string{"question"}}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "answered", "resolution": "a second engine restart", "sources": []string{"internal/dund/configwatch.go"}}); msg != "" {
		t.Fatal(msg)
	}
}
