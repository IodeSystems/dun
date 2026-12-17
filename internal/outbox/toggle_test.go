package outbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// The toggle's default: the config key when set; else on for a person
// whose record shows they used the outbox; else off (a new install).
func TestDefault(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "outbox.json")
	yes, no := true, false
	if Default(nil, p) || Default(nil, "") {
		t.Fatal("a new install's outbox is off")
	}
	if !Default(&yes, p) || Default(&no, p) {
		t.Fatal("the config key decides")
	}
	if err := os.WriteFile(p, []byte(`{"approvals":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if Default(nil, p) {
		t.Fatal("an empty record is no use")
	}
	s := Open(p)
	s.Revise("pa1", "hi", "hi all")
	if !Default(nil, p) {
		t.Fatal("a person who used the outbox keeps it on")
	}
	if Default(&no, p) {
		t.Fatal("the config key still decides")
	}
}

func TestParse(t *testing.T) {
	for v, want := range map[string]bool{"on": true, " ON ": true, "true": true, "1": true, "off": false, "no": false} {
		if got, ok := Parse(v); !ok || got != want {
			t.Errorf("%q: %v %v", v, got, ok)
		}
	}
	if _, ok := Parse("maybe"); ok {
		t.Error("maybe is neither")
	}
}

// A name that reads as publishing gets a nudge when no rule gates it; a
// reading one, a gated one, or one the person marked as not publishing
// gets none.
func TestNudge(t *testing.T) {
	g := &Gate{Rules: Defaults()}
	for _, c := range []struct {
		server, tool string
		marks        Marked
		nudge        bool
	}{
		{"chat", "send_message", nil, true},
		{"chat", "postMessage", nil, true},
		{"wiki", "add_comment", nil, true},
		{"blog", "publish", nil, true},
		{"chat", "list_comments", nil, false},
		{"chat", "get_post", nil, false},
		{"chat", "search", nil, false},
		{"slack", "slack_post_message", nil, false}, // gated: the gate refuses, no nudge
		{"chat", "send_message", Marked{"!send_message"}, false},
	} {
		n := g.Nudge(c.server, c.tool, nil, c.marks)
		if (n != "") != c.nudge {
			t.Errorf("%s %s %v: nudge %q", c.server, c.tool, c.marks, n)
		}
		if n != "" && (strings.Contains(n, "\n") || !strings.Contains(n, c.tool)) {
			t.Errorf("one line, naming the tool: %q", n)
		}
	}
}

// Record keeps an approval made elsewhere usable at once and once only;
// recording it again does not make a used one usable.
func TestRecord(t *testing.T) {
	s := Open("")
	g := &Gate{Rules: Defaults(), Store: s}
	s.Record(Approval{ID: "ob-pa1-1", OutboxItem: proto.OutboxItem{Mode: "text", To: "#eng", Text: "hi"}})
	args := map[string]any{"text": "hi", Arg: "ob-pa1-1"}
	fwd, done, err := g.Check(t.Context(), "slack", "slack_post_message", args, nil, nil)
	if err != nil || fwd[Arg] != nil {
		t.Fatalf("recorded: %v %v", fwd, err)
	}
	done(true)
	s.Record(Approval{ID: "ob-pa1-1", OutboxItem: proto.OutboxItem{Mode: "text", To: "#eng", Text: "hi"}})
	if _, _, err := g.Check(t.Context(), "slack", "slack_post_message", args, nil, nil); err == nil || !strings.Contains(err.Error(), "published already") {
		t.Fatalf("a second time: %v", err)
	}
	if got := Strip(map[string]any{"a": 1, Arg: "x"}); len(got) != 1 || got["a"] != 1 {
		t.Fatalf("strip: %v", got)
	}
}
