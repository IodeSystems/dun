package harness

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/std/testwait"
)

func guardPlan(t *testing.T) *Harness {
	h, _ := harness(t)
	for _, ti := range []string{"one", "two"} {
		if _, msg := planDo(t, h, "plan.add", map[string]any{"title": ti, "effort": "low", "agent": "sub", "done_when": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	return h
}

// two is step 2's heading now (auto-advance may have started it).
func two(h *Harness) string {
	return "## 2 [" + planfile.Box(h.currentPlan().Get("2").Status) + "] two"
}

// bash runs a command and, while the result lacks want, calls true (a
// different comment each time: the repeated-exec guard refuses an identical
// call): under
// load the shell hands a call to the background, and the plan file's check
// (after each call) then sees the edit one call later.
func bash(t *testing.T, h *Harness, cmd, want string) string {
	out := fileCall(t, h, "bash", map[string]any{"command": cmd})
	i := 0
	testwait.Eventually(t, func() bool {
		if strings.Contains(out, want) {
			return true
		}
		out += fileCall(t, h, "bash", map[string]any{"command": fmt.Sprintf("true # poll %d", i)})
		i++
		return false
	})
	return out
}

func status(h *Harness, id string) taskgraph.Status { return h.currentPlan().Get(id).Status }

// S1: [x], [-] and a reopen in the file are the verbs', by write and by
// bash: a close runs the check, a refused one leaves the step as it was.
func Test_FileEditStatusByVerbs(t *testing.T) {
	parallel(t)
	h := guardPlan(t)
	path := h.planPath()
	planDo(t, h, "plan.start", map[string]any{"id": "1"})
	// write: whole file, a close with its account and a rename.
	b, _ := os.ReadFile(path)
	text := strings.Replace(string(b), "## 1 [>] one", "## 1 [x] one\naccount: done", 1)
	text = strings.Replace(text, two(h), two(h)+" renamed", 1)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": text}); !strings.Contains(out, "Step 1 is [x] done") {
		t.Errorf("write [x]: %s", out)
	}
	if status(h, "1") != taskgraph.Done || h.currentPlan().Get("2").Title != "two renamed" {
		t.Errorf("after the write: 1 %s, 2 %q", status(h, "1"), h.currentPlan().Get("2").Title)
	}
	// a close with no account is refused, with its line.
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": two(h) + " renamed", "new": "## 2 [x] two renamed"}); !strings.HasPrefix(out, "ERROR") || !strings.Contains(out, "line ") {
		t.Errorf("close with no account: %s", out)
	}
	// write: drop
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": two(h) + " renamed", "new": "## 2 [-] two renamed\nreason: no"}); !strings.Contains(out, "Step 2 is [-] dropped") {
		t.Errorf("write [-]: %s", out)
	}
	// a reopen by file is the verb's: it needs a sub-agent's report here.
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": "## 1 [x] one", "new": "## 1 [ ] one\nreason: redo"}); !strings.Contains(out, "step 1 stays done") {
		t.Errorf("write reopen: %s", out)
	}
	if status(h, "1") != taskgraph.Done {
		t.Errorf("step 1 %s", status(h, "1"))
	}
	// bash: a close of a new step, made by the verbs after the edit.
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "three", "effort": "low", "agent": "sub", "done_when": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	out := bash(t, h, "sed -i 's/^## 3 \\[.\\] three/## 3 [x] three\\naccount: ok/' "+path, "Step 3 is [x] done")
	if status(h, "3") != taskgraph.Done {
		t.Errorf("bash [x]: %s (%s)", out, status(h, "3"))
	}
	// an edit that changes no status is kept.
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": "## 1 [x] one", "new": "## 1 [x] one b"}); strings.HasPrefix(out, "ERROR") {
		t.Errorf("plain edit: %s", out)
	}
}

// childOn starts a step's child on step 1 (a session dund starts: the fake
// link) and returns once its report is saved (the step's result line): a
// test's text read before that would be stale, and refused as an edit of
// the result.
func childOn(t *testing.T, h *Harness) {
	t.Helper()
	h.cfg.Peers = &stepLink{}
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatalf("agent run: %q %q", out, msg)
	}
	reportStep(t, h, "1", "done", nil)
	testwait.Until(t, "the child's report saved", 0, func() bool { return h.currentPlan().Get("1").Result != "" })
}

// S2: a [>] step a child owns: status and owner are dun's, but for a
// close, a drop or a send-back with a reason (plansvc's guard).
func Test_ChildOwnedStepFileEditRefused(t *testing.T) {
	parallel(t)
	h := guardPlan(t)
	childOn(t, h)
	path := h.planPath()
	if h.currentPlan().Get("1").Owner != "child kid1" {
		t.Fatal("no owner")
	}
	for name, edit := range map[string][2]string{
		"owner":  {"owner: child kid1", "owner: parent"},
		"status": {"## 1 [>] one", "## 1 [!] one\nreason: x"},
		"todo":   {"## 1 [>] one", "## 1 [ ] one"},
	} {
		out := fileCall(t, h, "write", map[string]any{"path": path, "old": edit[0], "new": edit[1]})
		if !strings.Contains(out, "child kid1 works it") {
			t.Errorf("%s: %s", name, out)
		}
	}
	// the same by bash: put back.
	cur, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(cur), "owner: child kid1", "owner: parent", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out := h.planCheck()
	if !strings.Contains(out, "child kid1 works it") {
		t.Errorf("bash owner: %s", out)
	}
	if n := h.currentPlan().Get("1"); n.Owner != "child kid1" || n.Status != taskgraph.Doing {
		t.Errorf("step 1: %+v", n)
	}
	// a forged owner on another step.
	b, _ := os.ReadFile(path)
	head, tail, _ := strings.Cut(string(b), two(h))
	forged := head + two(h) + "\nowner: child kid1" + strings.Replace(tail, "owner: parent\n", "", 1)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": forged}); !strings.Contains(out, "dun's to set") {
		t.Errorf("forged owner: %s", out)
	}
}

// A change in the file that no check has seen yet is not lost when dun
// writes the file from the store, and one made while a child's bash call
// runs is the child's, whichever check finds it: never taken as the root's.
func Test_PendingFileEditAttributed(t *testing.T) {
	parallel(t)
	h := guardPlan(t)
	path := h.planPath()
	edit := func(old, new string) {
		t.Helper()
		b, _ := os.ReadFile(path)
		if err := os.WriteFile(path, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// the root's edit, then a dunctl plan change: the edit is kept.
	edit(two(h), two(h)+" b")
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "three", "effort": "low", "done_when": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	if ti := h.currentPlan().Get("2").Title; ti != "two b" {
		t.Errorf("root edit lost: %q", ti)
	}
	child := spawnChild(t, h) // an in-process child (a discussion's): its bash edits are its own
	for name, check := range map[string]func() string{
		"dun's save":   func() string { _ = h.planEdit(func(*taskgraph.Graph) error { return nil }); return "" },
		"root's check": h.planCheck,
	} {
		h.bashing(child, 1)
		edit("## 3 [ ] three", "## 3 [ ] hacked")
		root := check()
		h.bashing(child, -1)
		if ti := h.currentPlan().Get("3").Title; ti != "three" {
			t.Errorf("%s: a child's edit kept: %q", name, ti)
		}
		if name == "root's check" && !strings.Contains(root, "put back") {
			t.Errorf("%s: root not told: %q", name, root)
		}
		if out := child.planCheckChild(); !strings.Contains(out, "put back") {
			t.Errorf("%s: child not told: %q", name, out)
		}
	}
}
