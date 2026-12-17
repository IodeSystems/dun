package acpgw

// The ungated warning as one composition: where the promise starts is an
// agent session raising an outbox item through its plan file; where it
// ends is the desk reading /plans and the item carrying what the gate
// cannot see. The gateway hosts the session, so its mcpx calls and inline
// servers are gated here; what the agent's OWN MCP config holds it reaches
// itself, and the row says so (ungated, outbox.go). With the session's
// outbox off, nothing is gated and the row says that instead.

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

func TestOutbox_UngatedWarned(t *testing.T) {
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	// Two sessions of the same agent, opposite outbox settings. The outbox
	// is fixed at session/new (outboxtoggle.go), so sessionOutbox reads it
	// back deterministically rather than depending on the home's default.
	on := newSessionOutbox(d, t.TempDir(), true)
	off := newSessionOutbox(d, t.TempDir(), false)

	// Each session raises an outbox item the way an agent does: fields on
	// its step in its plan file.
	ctx := context.Background()
	raise := func(sid string) {
		id := "fake:" + sid
		if _, err := s.tasks.service(id).Import(ctx, id, "", "# Plan: answer Dana\n\n## 1 [ ] Reply in the thread\ndone when: the reply is out\n", false); err != nil {
			t.Fatal(err)
		}
		path := s.tasks.ensureFile(id)
		b, _ := os.ReadFile(path)
		text := strings.Replace(string(b), "## 1 [ ] Reply in the thread\ndone when: the reply is out\n",
			"## 1 [!] Reply in the thread\ndone when: the reply is out\nreason: it goes out as you\nblocked by: you · outbox: text · to: #eng · why: Dana asked\nin reply to: Dana in #eng: \"when?\"\n\n```text\nFriday.\n```\n", 1)
		if text == string(b) {
			t.Fatalf("the step in the plan file: %s", b)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raise(on)
	raise(off)
	testwait.Until(t, "the two outbox asks kept", 0, func() bool { return len(s.tasks.listing().Asks) == 2 })

	// The desk reads them: one row per item, each carrying its session's
	// warning. Keyed by session, since the ask ids are assigned in order.
	_, out := call(t, hs, "GET", "/plans", nil)
	raw, _ := json.Marshal(out)
	var rows struct {
		Asks []askRow `json:"asks"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows.Asks) != 2 {
		t.Fatalf("/plans: %s", raw)
	}
	bySid := map[string]askRow{}
	for _, a := range rows.Asks {
		if a.Kind != proto.AskOutbox || a.Agent != "fake" {
			t.Fatalf("the ask: %+v", a)
		}
		o := a.Outbox
		if o == nil || o.Mode != "text" || o.To != "#eng" || o.Text != "Friday." || o.InReplyTo == "" {
			t.Fatalf("the item: %+v", o)
		}
		bySid[a.SessionID] = a
	}
	// Outbox on: the gateway cannot see the agent's own MCP config, so the
	// row names it. This is the warning the spec promises; if ungated()
	// regressed to empty, this fails.
	if u := bySid[on].Outbox.Ungated; !slices.Equal(u, []string{"the agent's own MCP servers (its own config): it reaches them itself"}) {
		t.Fatalf("outbox on, ungated: %q", u)
	}
	// Outbox off: nothing is gated, and the row says that instead — the
	// warning is conditional on the setting, not a constant.
	if u := bySid[off].Outbox.Ungated; !slices.Equal(u, []string{"this session's calls: its outbox is off"}) {
		t.Fatalf("outbox off, ungated: %q", u)
	}
}
