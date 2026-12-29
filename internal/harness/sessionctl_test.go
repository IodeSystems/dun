package harness

import (
	"strings"
	"testing"
)

// Without dund: the facts dun has, and no session list.
func TestSession_NoDund(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if out, msg := ctlCall(t, h, h.control.token, "session.show", nil); msg != "" || strings.Contains(out, "name ") || !strings.Contains(out, "profile vanilla") {
		t.Errorf("show: %q %q", out, msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "sessions", nil); !strings.Contains(msg, "without dund") {
		t.Errorf("sessions: %q", msg)
	}
}
