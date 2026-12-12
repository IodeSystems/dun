package harness

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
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
		if _, msg := ctlCall(t, h, h.control.token, "plan.add", map[string]any{"title": ti, "effort": "low", "agent": "sub", "done_when": "ok"}); msg != "" {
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
	for _, want := range []string{"[plan] Step 1, which you work, changed", "- done when: ok", "+ done when: it ships"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in the child's second round:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "[plan] Step 1, which you work"); n != 1 {
		t.Errorf("%d tells, want 1 (none for the child's own edit)", n)
	}
}

// /plan tell on a plan step reaches the child that works it.
func Test_PlanTellReachesChild(t *testing.T) {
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
