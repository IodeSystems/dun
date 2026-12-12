package dundpeer

// TestRelayPhase1Docs proves the phase-1 relay design landed on main:
// docs/relay.md exists and states its five parts — limits, standing,
// gates, shape, invite gate — and is anchored in the seams it describes
// (the ErrRelayPlanned comment, the hub's fwd.* framing) rather than
// floating. The doc is the design the relay server enforces; this test
// fails when the doc goes missing or a part is dropped.
import (
	"os"
	"strings"
	"testing"
)

func TestRelayPhase1Docs(t *testing.T) {
	b, err := os.ReadFile("../../docs/relay.md")
	if err != nil {
		t.Fatalf("docs/relay.md must exist on main: %v", err)
	}
	doc := string(b)
	if strings.TrimSpace(doc) == "" {
		t.Fatal("docs/relay.md must not be empty")
	}
	// Each of the five parts, as its own heading.
	for _, part := range []string{"## Limits", "## Standing", "## Gates", "## Shape", "## Invite gate"} {
		if !strings.Contains(doc, part) {
			t.Errorf("docs/relay.md must document %q: heading %q missing", part, part)
		}
	}
	// Anchored in the real seams: the relay is the hub framing's cousin,
	// and the seam it replaces is named.
	for _, anchor := range []string{"ErrRelayPlanned", "fwd.", "fwdQueueMax", "hsMaxMsg", "maxFrame"} {
		if !strings.Contains(doc, anchor) {
			t.Errorf("docs/relay.md must be anchored in the tree: %q missing", anchor)
		}
	}
}
