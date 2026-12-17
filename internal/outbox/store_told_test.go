package outbox

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// The Told cycle, at the store: an approval is recorded pending (no call
// may use it while the answer is on its way); Told(id, true) — the owner
// was told its id — makes it usable once, at the approved text, and drops
// its revisions; Told(id, false) — the answer did not reach the owner —
// drops the approval, and its id goes nowhere.
func TestStore_Told(t *testing.T) {
	s := Open("")
	g := &Gate{Rules: Defaults(), Store: s}
	ctx := context.Background()
	post := func(id string) (map[string]any, func(bool), error) {
		return g.Check(ctx, "slack", "slack_post_message", map[string]any{"channel_id": "C1", "text": "hi", Arg: id}, nil, nil)
	}

	// Pending: the answer is on its way, so no call may use the id.
	ap := s.Approve(Approval{Ask: "pa1", OutboxItem: proto.OutboxItem{Mode: "text", To: "#eng", Text: "hi"}})
	if !ap.Pending {
		t.Fatal("an approval is recorded pending")
	}
	if _, _, err := post(ap.ID); !IsRefusal(err) || !strings.Contains(err.Error(), "being delivered") {
		t.Fatalf("pending: %v", err)
	}

	// Told false: dropped. The ask stays open, and a call at the id is
	// refused as any unknown id is.
	s.Told(ap.ID, false)
	if _, ok := s.Get(ap.ID); ok {
		t.Fatal("Told(false) kept the approval")
	}
	if _, _, err := post(ap.ID); !IsRefusal(err) || !strings.Contains(err.Error(), "not an approved outbox item") {
		t.Fatalf("dropped: %v", err)
	}

	// Told true: usable once, at the approved text; the person's
	// revisions go with it.
	ap2 := s.Approve(Approval{Ask: "pa2", OutboxItem: proto.OutboxItem{Mode: "text", To: "#eng", Text: "hi"}})
	s.Revise("pa2", "hi", "hi there")
	s.Told(ap2.ID, true)
	if a, ok := s.Get(ap2.ID); !ok || a.Pending {
		t.Fatalf("usable: %+v %v", a, ok)
	}
	if _, rev := s.Shown("pa2", "hi"); rev != 0 {
		t.Fatal("approved: its revisions stayed")
	}
	if _, done, err := post(ap2.ID); err != nil {
		t.Fatalf("at the approved text: %v", err)
	} else {
		done(true)
	}
	if _, _, err := post(ap2.ID); !IsRefusal(err) || !strings.Contains(err.Error(), "published already") {
		t.Fatalf("twice: %v", err)
	}

	// Told for an id that is not there is a no-op.
	s.Told("ob-nope", true)
	s.Told("ob-nope", false)
}
