package acpgw

// The whole path of a draft outbox item: its plan file's fields raise the
// ask (the item linked to the draft, at the draft's version), the desk's
// /plans shows the row, the approval is recorded here and the host is
// woken with the item's id and no other text, and the gated call goes out
// as exactly that version — the version argument injected when the call
// omits it, another version or another draft refused, the approval
// publishing once. Specs: "A draftable item is linked to its draft" and
// "A draft item is sent as its approved version".

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

func TestOutbox_DraftItemWholePath(t *testing.T) {
	// The plan file's draft step, as the owner writes it.
	const planText = `# Plan: the PR goes out

## 2 [!] Open the PR for review
done when: the PR is ready for review
reason: it goes out as you
blocked by: you · outbox: draft · link: https://github.com/o/r/pull/12 · version: 3f2a9c1
to: github o/r · why: the fix is ready
`
	g, probs := planfile.Parse(planText)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	ask, err := plansvc.StepAsk(g.Get("2"), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The item is held, linked to the draft, at the draft's version.
	if ask.Kind != proto.AskOutbox || ask.Outbox == nil {
		t.Fatalf("not an outbox ask: %+v", ask)
	}
	it := ask.Outbox
	if it.Mode != "draft" || it.Link != "https://github.com/o/r/pull/12" || it.Version != "3f2a9c1" || it.To != "github o/r" || it.Text != "" {
		t.Fatalf("the item: %+v", it)
	}
	if ask.Question != "Publish https://github.com/o/r/pull/12 to github o/r?" || ask.Why != "the fix is ready" {
		t.Fatalf("the ask: %+v", ask)
	}

	// The host keeps the ask and gives it its id; the fake dund answers
	// "pa1" only.
	ask.ID, ask.Session = "pa1", "d-own"
	var mu sync.Mutex
	var answers []proto.PlanAnswer
	s, hs := mcpServer(t, nil)
	sock := fakeDundPlans(t, proto.PlanListing{Asks: []proto.StepAsk{ask}}, &answers, &mu)
	s.msg.dund = func() string { return sock }

	// /plans shows the row: the draft, where it goes, its link, its
	// version, and no text.
	_, out := call(t, hs, "GET", "/plans", nil)
	b, _ := json.Marshal(out)
	var got struct {
		Asks []askRow `json:"asks"`
	}
	_ = json.Unmarshal(b, &got)
	if len(got.Asks) != 1 || got.Asks[0].Outbox == nil {
		t.Fatalf("/plans: %s", b)
	}
	if o := got.Asks[0].Outbox; o.Mode != "draft" || o.To != it.To || o.Link != it.Link || o.Version != it.Version || o.Text != "" {
		t.Fatalf("the row: %+v", o)
	}

	// The gate rule for the call: the server's publishing tool, which
	// names the draft by its link and carries the draft's version in its
	// "text" argument. rules.json names no versionArg tool (its draft
	// rules read the version on the server), so the rule is the test's,
	// on the tool the fake server serves.
	gate := s.outbox.get()
	gate.Rules = append(gate.Rules, outbox.Rule{Tool: "echo", Server: []string{"echo"},
		Link: "https://github.com/{owner}/{repo}/pull/{pullNumber}", VersionArg: "text"})
	echo := echoServer(t, ViaMCPX)
	putJSON(t, hs, "/mcp/global", ScopeConfig{Servers: []ServerEntry{echo}})
	d := dial(t, hs)
	d.init()
	// The session names the outbox on, as the desk does: the gateway's
	// default for a session that names none is a new install's off, and
	// the gate applies only while it is on.
	sid := newSessionOutbox(d, t.TempDir(), true)
	ag := s.agents["fake"]
	ag.mu.Lock()
	tok := ag.sessions[sid].proc.token
	ag.mu.Unlock()
	sock2 := s.mcpx.listen()

	// The approval: the desk's answer approves, a forged id from the
	// client is cleared, and the host is woken with the item's id — and
	// no other text: a draft's item has none.
	if c, out := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pa1", "approve": true, "item": "ob-forged"}); c != 200 {
		t.Fatalf("approve: %d %v", c, out)
	}
	mu.Lock()
	awn := answers[0]
	mu.Unlock()
	if !strings.HasPrefix(awn.Item, "ob-pa1-") || awn.Text != "" || awn.Rev != 0 {
		t.Fatalf("the host was woken with: %+v", awn)
	}
	st := s.outbox.store()
	if _, ok := st.Get("ob-forged"); ok {
		t.Fatal("a forged id is in the record")
	}
	ap, ok := st.Get(awn.Item)
	if !ok || ap.Pending || ap.OutboxItem.Link != it.Link || ap.OutboxItem.Version != it.Version || ap.Text != "" {
		t.Fatalf("the approval: %+v %v", ap, ok)
	}

	// The gate on the wire.
	publish := func(args map[string]any) string {
		raw, _ := json.Marshal(map[string]any{"server": "echo", "tool": "echo", "args": args})
		rep, err := ctl.Call(context.Background(), sock2, ctl.Request{ID: 1, Method: protocol.MethodCall, Token: tok, Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Error != nil {
			t.Fatalf("call: %+v", rep.Error)
		}
		return string(rep.Result)
	}
	ref := map[string]any{"owner": "o", "repo": "r", "pullNumber": 12}
	// Without an item: refused, and told how to make one.
	if out := publish(ref); !strings.Contains(out, "carries no approved outbox item") {
		t.Fatalf("no item: %s", out)
	}
	// At another draft: refused, and the approval is free again.
	if out := publish(map[string]any{"owner": "o", "repo": "r", "pullNumber": 13, outbox.Arg: awn.Item}); !strings.Contains(out, "not on outbox item") {
		t.Fatalf("another draft: %s", out)
	}
	// Naming another version in the call: refused.
	if out := publish(map[string]any{"owner": "o", "repo": "r", "pullNumber": 12, "text": "9999999", outbox.Arg: awn.Item}); !strings.Contains(out, "names version 9999999") {
		t.Fatalf("another version: %s", out)
	}
	// The send: the call carries only the draft's reference and the id, so
	// what the server is called with is exactly the draft's reference and
	// the approved version in the rule's version argument — no other text,
	// no words of the agent's, and the item's id, which the gate takes out.
	want := map[string]any{"owner": "o", "repo": "r", "pullNumber": float64(12), "text": "3f2a9c1"}
	if out := publish(map[string]any{"owner": "o", "repo": "r", "pullNumber": 12, outbox.Arg: awn.Item}); !strings.Contains(out, "echo: 3f2a9c1") {
		t.Fatalf("the send: %s", out)
	} else if got := fwdArgs(t, out); !reflect.DeepEqual(got, want) {
		t.Fatalf("the server was called with %v, not exactly %v", got, want)
	}
	// Once: a second call is refused.
	if out := publish(map[string]any{"owner": "o", "repo": "r", "pullNumber": 12, outbox.Arg: awn.Item}); !strings.Contains(out, "published already") {
		t.Fatalf("twice: %s", out)
	}
}

// fwdArgs is what the fake server was called with, as it answers: every
// argument it was given, so a caller's omissions are visible too.
func fwdArgs(t *testing.T, result string) map[string]any {
	t.Helper()
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(result), &res); err != nil || len(res.Content) == 0 {
		t.Fatalf("the answer: %s (%v)", result, err)
	}
	text := res.Content[0].Text
	i := strings.Index(text, "args=")
	if i < 0 {
		t.Fatalf("the answer carries no arguments: %q", text)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(text[i+len("args="):]), &got); err != nil {
		t.Fatalf("the arguments %q: %v", text, err)
	}
	return got
}
