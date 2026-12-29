package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

// M3: a step's child that has not reported hears that its step's done when
// changed (the main session's write), by the one message verb.
func Test_RunningChildToldOfStepChange(t *testing.T) {
	parallel(t)
	h, _, link := stepHarness(t)
	for _, ti := range []string{"one", "two"} {
		if _, msg := planDo(t, h, "plan.add", map[string]any{"title": ti, "effort": "low", "agent": "sub", "done_when": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatalf("agent run: %q %q", out, msg)
	}
	path := h.planPath()
	if cur := h.stored(); cur.Get("1").Owner != "child kid1" {
		t.Fatalf("owner %q", cur.Get("1").Owner)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": "owner: child kid1\ndone when: ok", "new": "owner: child kid1\ndone when: it ships"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("root write: %s", out)
	}
	got := strings.Join(link.sentTo("kid1"), "\n")
	for _, want := range []string{"[dun] ", "step 1: changed while you work it by main", "- done when: ok", "+ done when: it ships"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in what the child was sent:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "changed while you work it"); n != 1 {
		t.Errorf("%d tells, want 1", n)
	}
	// Reported: no more tells.
	reportStep(t, h, "1", "done", nil)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": "done when: it ships", "new": "done when: it ships today"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("root write: %s", out)
	}
	if n := len(link.sentTo("kid1")); n != 1 {
		t.Errorf("%d sends to a child that reported, want the one before", n)
	}
}

// inboxNotice is h's queued notices, as one item (inbox.go).
func inboxNotice(h *Harness) (queued, bool) {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	for _, q := range h.queue {
		if q.key == noticeKey {
			return q, true
		}
	}
	return queued{}, false
}

// Notices not yet read are one message, whoever sent them; one that needs
// action makes it wake the session, and an informational one alone does
// not; one identical to the last is left out.
func Test_InboxCoalesces(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	h.Tell(plansvc.Notice{Plan: "p", Step: "2", Event: "changed", By: "you"})
	select {
	case <-h.Wake():
		t.Fatal("an informational notice woke the session")
	default:
	}
	h.ServiceNotice("[dun] p step 3: need met by q") // dund's, a wake
	h.ServiceNotice("[dun] p step 3: need met by q") // the same again
	h.PeerMessage("s1", "api:1", "ping", false)
	q, ok := inboxNotice(h)
	want := "[dun] p step 2: changed by you\n\n[dun] p step 3: need met by q\n\n[dun] api:1 (s1) says:\nping\n"
	if !ok || q.kind != queuedNotice || !strings.HasPrefix(q.text, want) {
		t.Fatalf("merged: %+v", q)
	}
	select {
	case <-h.Wake():
	default:
		t.Fatal("a notice that needs action did not wake the session")
	}
	n := 0
	h.noteMu.Lock()
	for _, q := range h.queue {
		if q.key == noticeKey {
			n++
		}
	}
	h.noteMu.Unlock()
	if n != 1 {
		t.Fatalf("%d queued notices, want one message", n)
	}
}

// /plan tell on a plan step reaches the child that works it.
func Test_PlanTellReachesChild(t *testing.T) {
	parallel(t)
	h, _, link := stepHarness(t)
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "one", "effort": "low", "agent": "sub", "done_when": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	out, err := h.PlanCmd(context.Background(), "tell 1 use sqlite")
	if err != nil || !strings.Contains(out, "told child site:kid1") {
		t.Fatalf("tell: %q %v", out, err)
	}
	if got := strings.Join(link.sentTo("kid1"), "\n"); !strings.Contains(got, "use sqlite") || !strings.Contains(got, "which you work") {
		t.Errorf("the child was sent:\n%s", got)
	}
}

// A delegated step's contract changed: its task's session hears it,
// woken, through dund (the peer link); a note dun adds to it does not.
func Test_DelegatedContractToldToTask(t *testing.T) {
	parallel(t)
	link := &fakePeers{}
	h, _ := harness(t, func(c *Config) { c.Peers = link })
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "hero", "effort": "low", "done_when": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	if err := h.planEdit(func(g *taskgraph.Graph) error {
		planfile.SetMeta(g.Get("1"), planfile.MetaDelegate, "20261217-090000")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	link.sent = nil
	path := h.planPath()
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": "done when: ok", "new": "done when: it ships"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("write: %s", out)
	}
	if len(link.sent) != 1 || !strings.HasPrefix(link.sent[0], "20261217-090000|[dun] ") || !strings.Contains(link.sent[0], "step 1: contract changed by main") ||
		!strings.Contains(link.sent[0], "+ done when: it ships") || !strings.HasSuffix(link.sent[0], "|wake") {
		t.Fatalf("sent: %q", link.sent)
	}
	link.sent = nil
	if err := h.planEdit(func(g *taskgraph.Graph) error {
		g.Get("1").Details = planfile.NotePrefix + "2: the logo is in"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(link.sent) != 0 {
		t.Fatalf("a note told as a contract: %q", link.sent)
	}
}
