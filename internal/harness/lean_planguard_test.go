package harness

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

func guardPlan(t *testing.T) *Harness {
	h, _ := leanHarness(t)
	for _, ti := range []string{"one", "two"} {
		if _, msg := ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": ti, "effort": "low", "done_when": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	return h
}

// two is step 2's heading now (auto-advance may have started it).
func two(h *Harness) string {
	return "## 2 [" + leanplan.Box(h.leanPlanNow().Get("2").Status) + "] two"
}

// bash runs a command; a call that the shell sent to the background under
// load is followed by one more call, whose check sees the file.
func bash(t *testing.T, h *Harness, cmd string) string {
	out := fileCall(t, h, "bash", map[string]any{"command": cmd})
	for i := 0; i < 20 && strings.Contains(out, "is still running"); i++ {
		time.Sleep(50 * time.Millisecond)
		out += fileCall(t, h, "bash", map[string]any{"command": "true"})
	}
	return out
}

func status(h *Harness, id string) taskgraph.Status { return h.leanPlanNow().Get(id).Status }

// S1: [x], [-] and a reopen are dunctl plan's, by write and by bash.
func TestLean_FileEditStatusRefused(t *testing.T) {
	h := guardPlan(t)
	path := h.leanPlanPath()
	ctlCall(t, h, h.lean.token, "plan.start", map[string]any{"id": "1"})
	// write: whole file
	b, _ := os.ReadFile(path)
	text := strings.Replace(string(b), "## 1 [>] one", "## 1 [x] one\naccount: done", 1)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": text}); !strings.Contains(out, "dunctl plan close 1") || !strings.Contains(out, "done-when check") {
		t.Errorf("write [x]: %s", out)
	}
	// the rest of the edit is refused with it (whole refusal)
	text2 := strings.Replace(text, two(h), two(h)+" renamed", 1)
	fileCall(t, h, "write", map[string]any{"path": path, "content": text2})
	if h.leanPlanNow().Get("2").Title != "two" || status(h, "1") != taskgraph.Doing {
		t.Error("a refused write changed the plan")
	}
	// write: drop
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": two(h), "new": "## 2 [-] two\nreason: no"}); !strings.Contains(out, "dunctl plan drop 2") {
		t.Errorf("write [-]: %s", out)
	}
	// bash: closed, put back with the message
	out := bash(t, h, "sed -i 's/^## 1 \\[>\\] one/## 1 [x] one\\naccount: ok/' "+path)
	if !strings.Contains(out, "dunctl plan close 1") || status(h, "1") != taskgraph.Doing {
		t.Errorf("bash [x]: %s (%s)", out, status(h, "1"))
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "## 1 [>] one") {
		t.Errorf("not put back:\n%s", b)
	}
	// dunctl close works, then a reopen by file is refused.
	if _, msg := ctlCall(t, h, h.lean.token, "plan.close", map[string]any{"id": "1", "account": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": "## 1 [x] one", "new": "## 1 [ ] one"}); !strings.Contains(out, "dunctl plan reopen 1") {
		t.Errorf("write reopen: %s", out)
	}
	out = bash(t, h, "sed -i 's/^## 1 \\[x\\] one/## 1 [ ] one/' "+path)
	if !strings.Contains(out, "dunctl plan reopen 1") || status(h, "1") != taskgraph.Done {
		t.Errorf("bash reopen: %s (%s)", out, status(h, "1"))
	}
	// an edit that changes no status is kept.
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": two(h), "new": two(h) + " b"}); strings.HasPrefix(out, "ERROR") {
		t.Errorf("plain edit: %s", out)
	}
}

// childOn starts a child on step 1 and returns it.
func childOn(t *testing.T, h *Harness) *Harness {
	t.Helper()
	if out, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatalf("agent run: %q %q", out, msg)
	}
	sa := h.agentByID(1)
	sa.mu.Lock()
	defer sa.mu.Unlock()
	return sa.h
}

// S2: a [>] step a child owns: status and owner are dun's.
func TestLean_ChildOwnedStepFileEditRefused(t *testing.T) {
	h := guardPlan(t)
	childOn(t, h)
	path := h.leanPlanPath()
	if h.leanPlanNow().Get("1").Owner != "child 1" {
		t.Fatal("no owner")
	}
	for name, edit := range map[string][2]string{
		"owner":  {"owner: child 1", "owner: parent"},
		"status": {"## 1 [>] one", "## 1 [-] one\nreason: x"},
		"todo":   {"## 1 [>] one", "## 1 [ ] one"},
	} {
		out := fileCall(t, h, "write", map[string]any{"path": path, "old": edit[0], "new": edit[1]})
		if !strings.Contains(out, "child 1 works it") && !strings.Contains(out, "dunctl plan drop") {
			t.Errorf("%s: %s", name, out)
		}
	}
	// the same by bash: put back.
	out := bash(t, h, "sed -i 's/^owner: child 1/owner: parent/' "+path)
	if !strings.Contains(out, "child 1 works it") {
		t.Errorf("bash owner: %s", out)
	}
	if n := h.leanPlanNow().Get("1"); n.Owner != "child 1" || n.Status != taskgraph.Doing {
		t.Errorf("step 1: %+v", n)
	}
	// a forged owner on another step.
	b, _ := os.ReadFile(path)
	head, tail, _ := strings.Cut(string(b), two(h))
	forged := head + two(h) + "\nowner: child 1" + strings.Replace(tail, "owner: parent\n", "", 1)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": forged}); !strings.Contains(out, "dun's to set") {
		t.Errorf("forged owner: %s", out)
	}
}

// S4: a child's write of the plan file changes its own step's details only.
func TestLean_ChildPlanWriteOwnStepOnly(t *testing.T) {
	h := guardPlan(t)
	child := childOn(t, h)
	path := h.leanPlanPath()
	// reads are fine
	if out := fileCall(t, child, "read", map[string]any{"path": path}); strings.HasPrefix(out, "ERROR") {
		t.Errorf("child read: %s", out)
	}
	// own details: ok
	if out := fileCall(t, child, "write", map[string]any{"path": path, "old": "done when: ok\n\n## 2", "new": "done when: ok\n\nnote from the child\n\n## 2"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("own details: %s", out)
	}
	if d := h.leanPlanNow().Get("1").Details; !strings.Contains(d, "note from the child") {
		t.Errorf("details: %q", d)
	}
	for name, edit := range map[string][2]string{
		"sibling": {two(h), two(h) + " b"},
		"title":   {"## 1 [>] one", "## 1 [>] one b"},
		"status":  {"## 1 [>] one", "## 1 [x] one\naccount: x"},
		"add":     {two(h), "## 3 [ ] three\ndone when: y\n\n" + two(h)},
	} {
		out := fileCall(t, child, "write", map[string]any{"path": path, "old": edit[0], "new": edit[1]})
		if !strings.HasPrefix(out, "ERROR") {
			t.Errorf("%s accepted: %s", name, out)
		}
	}
	if h.leanPlanNow().Get("2").Title != "two" || h.leanPlanNow().Get("1").Title != "one" {
		t.Error("a refused child write changed the plan")
	}
	// bash edit by the child is put back too.
	out := bash(t, child, "sed -i 's/^## 2 \\[.\\] two/## 2 [ ] hacked/' "+path)
	if !strings.Contains(out, "put back") || h.leanPlanNow().Get("2").Title != "two" {
		t.Errorf("child bash: %s", out)
	}
	if out := bash(t, child, "printf 'more\\n' >> /dev/null; sed -i 's/^note from the child/note b/' "+path); strings.Contains(out, "put back") {
		t.Errorf("child bash own details: %s", out)
	}
	if d := h.leanPlanNow().Get("1").Details; !strings.Contains(d, "note b") {
		t.Errorf("details after bash: %q", d)
	}
}
