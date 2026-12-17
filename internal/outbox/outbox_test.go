package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// The defaults cover the common servers' publishing tools; draft-making
// calls are not gated; a common name is gated only on its server; a
// server's marks add and take away.
func TestRules_Find(t *testing.T) {
	rs := Defaults()
	for _, c := range []struct {
		server, tool string
		args         map[string]any
		marks        Marked
		gated        bool
	}{
		{"slack", "slack_post_message", nil, nil, true},
		{"slack", "slack_reply_to_thread", nil, nil, true},
		{"gmail", "send_email", nil, nil, true},
		{"gmail", "create_draft", nil, nil, false},
		{"gmail", "reply", nil, nil, true},
		{"chat", "reply", nil, nil, false},
		{"github", "create_pull_request", map[string]any{"draft": true}, nil, false},
		{"github", "create_pull_request", map[string]any{"draft": false}, nil, true},
		{"github", "create_pull_request", nil, nil, true},
		{"github", "update_pull_request", map[string]any{"draft": false}, nil, true},
		{"github", "update_pull_request", map[string]any{"title": "x"}, nil, false},
		{"github", "merge_pull_request", nil, nil, true},
		{"github", "add_issue_comment", nil, nil, true},
		{"github", "get_pull_request", nil, nil, false},
		{"atlassian", "updateConfluencePage", map[string]any{"status": "draft"}, nil, false},
		{"atlassian", "updateConfluencePage", map[string]any{"status": "current"}, nil, true},
		{"mine", "post", nil, Marked{"post"}, true},
		{"mine", "anything", nil, Marked{"*"}, true},
		{"slack", "slack_post_message", nil, Marked{"!slack_post_message"}, false},
	} {
		if _, got := rs.Find(c.server, c.tool, c.args, c.marks); got != c.gated {
			t.Errorf("%s %s %v %v: gated %v, want %v", c.server, c.tool, c.args, c.marks, got, c.gated)
		}
	}
}

func approved(t *testing.T, s *Store, it proto.OutboxItem, rev int) string {
	t.Helper()
	a := s.Approve(Approval{Ask: "pa1", OutboxItem: it, Rev: rev})
	if _, _, err := s.take(a.ID); err == nil {
		t.Fatal("a pending approval was usable before its owner was told")
	}
	s.Told(a.ID, true)
	return a.ID
}

// A gateway that keeps no approvals (no home) refuses every gated call:
// one carrying an item id is told the gateway keeps no approvals, one
// carrying none the make-one refusal (the carried check comes first,
// gate.go). Nothing that publishes as the person can go out through it.
func TestGate_NoHomeKeepsNoApprovals(t *testing.T) {
	g := &Gate{Rules: Defaults(), Store: nil}
	ctx := context.Background()
	if _, _, err := g.Check(ctx, "slack", "slack_post_message", map[string]any{"text": "hi", Arg: "ob-x"}, nil, nil); !IsRefusal(err) || !strings.Contains(err.Error(), "keeps no approvals") {
		t.Fatalf("no home: %v", err)
	}
	// A gated call with no item at all is told to make one, not about the
	// missing home: the no-item refusal comes before the no-store one.
	if _, _, err := g.Check(ctx, "slack", "slack_post_message", map[string]any{"text": "hi"}, nil, nil); !IsRefusal(err) || !strings.Contains(err.Error(), "Make an outbox item") {
		t.Fatalf("no item: %v", err)
	}
	// An ungated call still goes on: the refusal is only for gated ones.
	fwd, _, err := g.Check(ctx, "slack", "slack_list_channels", map[string]any{"limit": 5.0}, nil, nil)
	if err != nil || len(fwd) != 1 {
		t.Fatalf("an ungated call: %v %v", fwd, err)
	}
}

// A gated call is refused without an approved item, or with one whose
// text it does not carry; the item's id goes no further; an approval
// publishes once, and a call that failed frees it.
func TestGate_TextItem(t *testing.T) {
	g := &Gate{Rules: Defaults(), Store: Open("")}
	ctx := context.Background()
	call := func(args map[string]any) (map[string]any, func(bool), error) {
		return g.Check(ctx, "slack", "slack_post_message", args, nil, nil)
	}
	if _, _, err := call(map[string]any{"channel_id": "C1", "text": "hi"}); !IsRefusal(err) || !strings.Contains(err.Error(), "Make an outbox item") {
		t.Fatalf("no item: %v", err)
	}
	if _, _, err := call(map[string]any{"text": "hi", Arg: "ob-nope"}); !IsRefusal(err) || !strings.Contains(err.Error(), "not an approved outbox item") {
		t.Fatalf("unknown item: %v", err)
	}
	id := approved(t, g.Store, proto.OutboxItem{Mode: "text", To: "#eng", Text: "Friday,\nat noon."}, 2)
	if _, _, err := call(map[string]any{"text": "Thursday.", Arg: id}); !IsRefusal(err) || !strings.Contains(err.Error(), "revision 2") {
		t.Fatalf("other words: %v", err)
	}
	fwd, done, err := call(map[string]any{"channel_id": "C1", "text": "Friday,\r\nat noon.  \n", Arg: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fwd[Arg]; ok || fwd["channel_id"] != "C1" {
		t.Fatalf("forwarded: %v", fwd)
	}
	if _, _, err := call(map[string]any{"text": "Friday,\nat noon.", Arg: id}); err == nil {
		t.Fatal("two calls at once on one approval")
	}
	done(false) // the call failed: the approval is free again
	_, done, err = call(map[string]any{"text": "Friday,\nat noon.", Arg: id})
	if err != nil {
		t.Fatal(err)
	}
	done(true)
	if _, _, err := call(map[string]any{"text": "Friday,\nat noon.", Arg: id}); !IsRefusal(err) || !strings.Contains(err.Error(), "published already") {
		t.Fatalf("published twice: %v", err)
	}
	// Not gated: the id is taken out, nothing else changes.
	fwd, _, err = g.Check(ctx, "slack", "slack_list_channels", map[string]any{Arg: id, "limit": 5.0}, nil, nil)
	if err != nil || len(fwd) != 1 {
		t.Fatalf("an ungated call: %v %v", fwd, err)
	}
}

// A draft item's call must name its draft, and the draft must still be at
// the approved version, as read from the server.
func TestGate_DraftItem(t *testing.T) {
	g := &Gate{Rules: Defaults(), Store: Open(filepath.Join(t.TempDir(), "outbox.json"))}
	ctx := context.Background()
	head := "3f2a9c1d00"
	read := func(_ context.Context, tool string, args map[string]any) (json.RawMessage, []string, error) {
		if tool == "pull_request_read" {
			return nil, nil, errors.New("unknown tool") // an older server: the next read answers
		}
		if tool != "get_pull_request" || args["pullNumber"] != 12.0 || args["owner"] != "o" {
			t.Errorf("read %s %v", tool, args)
		}
		return nil, []string{`{"number": 12, "head": {"sha": "` + head + `"}}`}, nil
	}
	id := approved(t, g.Store, proto.OutboxItem{Mode: "draft", To: "github o/r", Link: "https://github.com/o/r/pull/12", Version: "3f2a9c1"}, 0)
	merge := func(n float64) error {
		_, done, err := g.Check(ctx, "github", "merge_pull_request", map[string]any{"owner": "o", "repo": "r", "pullNumber": n, Arg: id}, nil, read)
		if err == nil {
			done(false)
		}
		return err
	}
	if err := merge(13); !IsRefusal(err) || !strings.Contains(err.Error(), "not on outbox item") {
		t.Fatalf("another PR: %v", err)
	}
	if err := merge(12); err != nil {
		t.Fatalf("at the approved version: %v", err)
	}
	head = "9999999aaa"
	if err := merge(12); !IsRefusal(err) || !strings.Contains(err.Error(), "version 9999999aaa") {
		t.Fatalf("a newer head: %v", err)
	}
	// Kept across a restart.
	if a, ok := Open(g.Store.path).Get(id); !ok || a.Version != "3f2a9c1" || a.Pending {
		t.Fatalf("reopened: %+v %v", a, ok)
	}
	// A tool that cannot show a draft's version: a draft item is refused.
	if _, _, err := g.Check(ctx, "slack", "slack_post_message", map[string]any{"text": "x", Arg: id}, nil, nil); !IsRefusal(err) || !strings.Contains(err.Error(), "cannot show") {
		t.Fatalf("a draft on a text tool: %v", err)
	}
}

// The person's edits of a text are revisions; the last is shown.
func TestStore_Revisions(t *testing.T) {
	s := Open("")
	if r := s.Revise("pa1", "Friday.", "Friday. "); r != 0 {
		t.Fatalf("the same text is no revision: %d", r)
	}
	s.Revise("pa1", "Friday.", "Friday, at noon.")
	if r := s.Revise("pa1", "Friday.", "Friday, at one."); r != 2 {
		t.Fatalf("rev %d", r)
	}
	if txt, rev := s.Shown("pa1", "Friday."); txt != "Friday, at one." || rev != 2 {
		t.Fatalf("shown %q %d", txt, rev)
	}
	a := s.Approve(Approval{Ask: "pa1", OutboxItem: proto.OutboxItem{Mode: "text"}})
	s.Told(a.ID, true)
	if _, rev := s.Shown("pa1", "Friday."); rev != 0 {
		t.Fatal("approved: its revisions stayed")
	}
}
