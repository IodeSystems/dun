package harness

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
)

// runningChild starts a child on step 1 whose first round waits for
// release; the second round's messages land in *second.
func runningChild(t *testing.T) (h *Harness, release chan struct{}, second *[]llm.Message, mu *sync.Mutex) {
	t.Helper()
	started := make(chan struct{})
	release = make(chan struct{})
	mu, second = &sync.Mutex{}, &[]llm.Message{}
	client := &scriptRunner{rounds: []roundFn{
		gated(textRound("report one"), started, release),
		seen(mu, second, textRound("report two")),
	}}
	h, _ = harness(t, func(c *Config) { c.Client = client })
	for _, ti := range []string{"one", "two"} {
		if _, msg := planDo(t, h, "plan.add", map[string]any{"title": ti, "effort": "low", "agent": "sub", "done_when": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatalf("agent run: %q %q", out, msg)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the child did not start")
	}
	return h, release, second, mu
}

func secondText(t *testing.T, h *Harness, mu *sync.Mutex, second *[]llm.Message) string {
	t.Helper()
	var got string
	testwait.Until(t, "the child's second round", 5*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		got = llmText(*second)
		return got != ""
	})
	return got
}

// M3: a running child hears that its step's done when changed (the main
// session's write), and not of its own edit of its details.
func Test_RunningChildToldOfStepChange(t *testing.T) {
	parallel(t)
	h, release, second, mu := runningChild(t)
	path := h.planPath()
	child := h.agentByID(1).harness()
	if child == nil {
		t.Fatal("no child harness")
	}
	if cur := h.stored(); cur.Get("1").Owner != "child 1" {
		t.Fatalf("owner %q", cur.Get("1").Owner)
	}
	// the child's own details: no tell.
	if out := fileCall(t, child, "write", map[string]any{"path": path, "section": "1",
		"content": "## 1 [>] one\neffort: low · owner: child 1\ndone when: ok\nagent: sub\n\nthe child's note\n"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("child write: %s", out)
	}
	// the main session's change of done when.
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": "owner: child 1\ndone when: ok", "new": "owner: child 1\ndone when: it ships"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("root write: %s", out)
	}
	close(release)
	got := secondText(t, h, mu, second)
	for _, want := range []string{"step 1: changed while you work it by main", "- done when: ok", "+ done when: it ships"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in the child's second round:\n%s", want, got)
		}
	}
	// Into its inbox as dun's notice, not as its person's message.
	if !strings.Contains(got, "[dun] ") || strings.Contains(got, midTurnNudge) {
		t.Errorf("the child's tell is not dun's notice:\n%s", got)
	}
	if n := strings.Count(got, "changed while you work it"); n != 1 {
		t.Errorf("%d tells, want 1 (none for the child's own edit)", n)
	}
	// The main session heard the child's edit, as news: no turn of its own.
	if q, ok := inboxNotice(h); !ok || q.kind != queuedNoticeQuiet || !strings.Contains(q.text, "step 1: changed by child 1") {
		t.Errorf("the main session's notice: %+v %v", q, ok)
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
	want := "[dun] p step 2: changed by you\n\n[dun] p step 3: need met by q\n\n[dun] message from api:1 (session s1)\nping\n"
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
	h, release, second, mu := runningChild(t)
	out, err := h.PlanCmd(context.Background(), "tell 1 use sqlite")
	if err != nil || !strings.Contains(out, "agent #1") {
		t.Fatalf("tell: %q %v", out, err)
	}
	close(release)
	got := secondText(t, h, mu, second)
	if !strings.Contains(got, "use sqlite") || !strings.Contains(got, "which you work") || strings.Contains(got, "plan tools") {
		t.Errorf("the child's second round:\n%s", got)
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
