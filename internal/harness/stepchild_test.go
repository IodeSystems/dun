package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// stepLink is dund as a step's spawner sees it: each spawn gets its own
// session id (kid1, kid2, …), and each send is recorded.
type stepLink struct {
	mu     sync.Mutex
	spawns []PlanSpawnRequest
	sent   []string // to|text
}

func (l *stepLink) List(context.Context) ([]PeerSession, error) { return nil, nil }

func (l *stepLink) Send(_ context.Context, _ int, to, text string, wake bool) (PeerSent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, to+"|"+text)
	return PeerSent{ID: to, Name: to, Started: wake}, nil
}

func (l *stepLink) SpawnOwner(_ context.Context, req PlanSpawnRequest) (PlanSpawned, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.spawns = append(l.spawns, req)
	id := fmt.Sprintf("kid%d", len(l.spawns))
	return PlanSpawned{ID: id, Name: "site:" + id}, nil
}

func (l *stepLink) ReportOwner(context.Context, string) (string, error) { return "you", nil }

func (l *stepLink) got() []PlanSpawnRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.spawns)
}

// sentTo is what was sent to session to, in order.
func (l *stepLink) sentTo(to string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, s := range l.sent {
		if t, text, _ := strings.Cut(s, "|"); t == to {
			out = append(out, text)
		}
	}
	return out
}

// stepHarness is a harness whose step children dund spawns (link).
func stepHarness(t *testing.T, opts ...func(*Config)) (*Harness, string, *stepLink) {
	t.Helper()
	link := &stepLink{}
	h, ws := harness(t, append([]func(*Config){func(c *Config) { c.Peers = link; c.Client = newGate() }}, opts...)...)
	return h, ws, link
}

// kidAt waits for step's child and returns it.
func kidAt(t *testing.T, h *Harness, step string) *stepKid {
	t.Helper()
	var k *stepKid
	waitUntil(t, "a child on step "+step, func() bool { k = h.kidOn(step); return k != nil })
	return k
}

// reportStep is dund's settle report of step's child: its reply and run,
// sent to the spawner as dund does (proto.PeerMsg.Step). A reply with no
// closing block gets an empty one: a report (noReport). It returns once
// the report's notice is made (control.joining back to 0).
func reportStep(t *testing.T, h *Harness, step, reply string, run *proto.StepRun) *stepKid {
	t.Helper()
	if _, ok := parseStructured(reply); !ok {
		reply += "\n" + emptyBlock
	}
	return sendStepReport(t, h, proto.StepReport{Step: step, Reply: reply, Run: run})
}

// emptyBlock is a report's closing block with nothing in it.
const emptyBlock = "```json\n{\"files_changed\": [], \"deviations\": []}\n```"

// sendStepReport is reportStep's report as given: rep goes as dund sends
// it, whatever it holds.
func sendStepReport(t *testing.T, h *Harness, rep proto.StepReport) *stepKid {
	t.Helper()
	k := kidAt(t, h, rep.Step)
	h.StepReported(k.id, k.name, rep, "")
	waitUntil(t, "step "+rep.Step+"'s report joined", func() bool {
		h.control.mu.Lock()
		defer h.control.mu.Unlock()
		return h.control.joining == 0
	})
	return k
}

// 6d test 1: under conduct (conduct.max 2), two steps with disjoint
// files: get children at once; a third whose files: overlap a running
// one's waits, and starts when that one's step is closed. Each child is
// one spawn request to dund, with its step `<session>#N`.
func TestStepChild_ConductRunsDisjointAtOnceOverlapInOrder(t *testing.T) {
	parallel(t)
	h, ws, link := stepHarness(t, func(c *Config) { c.Conduct = true; c.ConductMax = 2 })
	for _, f := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(ws, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plan := "# Plan: x\n\n## 1 [ ] a\nagent: sub\nfiles: a.txt\ndone when: `test -f a.txt`\n\n" +
		"## 2 [ ] b\nagent: sub\nfiles: b.txt\ndone when: `test -f b.txt`\n\n" +
		"## 3 [ ] a again\nagent: sub\nfiles: a.txt\ndone when: `true`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	k1, k2 := kidAt(t, h, "1"), kidAt(t, h, "2")
	if k1.id == k2.id {
		t.Fatalf("one child on two steps: %s", k1.id)
	}
	spawns := link.got()
	if len(spawns) != 2 || spawns[0].Step != h.SessionID()+"#1" || spawns[1].Step != h.SessionID()+"#2" || spawns[0].Brief == "" {
		t.Fatalf("spawns: %+v", spawns)
	}
	if n := h.currentPlan().Get("1"); n.Owner != "child kid1" || n.Status != taskgraph.Doing {
		t.Errorf("step 1: owner %q status %v", n.Owner, n.Status)
	}
	if k := h.kidOn("3"); k != nil {
		t.Fatalf("step 3 started beside step 1, whose files: it shares: %+v", k)
	}
	reportStep(t, h, "1", "did a", &proto.StepRun{Rounds: 1})
	if k := h.kidOn("3"); k != nil {
		t.Fatal("step 3 started before step 1 closed")
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "checked"}); msg != "" {
		t.Fatal(msg)
	}
	k3 := kidAt(t, h, "3")
	if k3.id != "kid3" {
		t.Errorf("step 3's child: %+v", k3)
	}
}

// 6d test 2: the join runs on the report: a pass says it conforms; a
// failed done when says it does not, and a reopen sends the step to a new
// child with the reason in its brief.
func TestStepChild_JoinPassAndReopen(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, ws, link := stepHarness(t, rec.opt, func(c *Config) { c.Conduct = true })
	plan := "# Plan: x\n\n## 1 [ ] a\nagent: sub\nfiles: a.txt\ndone when: `test -f a.txt`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	// Failed: a.txt is missing (an isolated step's check is the join's;
	// here, in the shared tree, it first sends the child back).
	for i := 0; i <= doneRetries; i++ {
		reportStep(t, h, "1", "done", &proto.StepRun{Rounds: 1})
	}
	if back := link.sentTo("kid1"); len(back) != doneRetries || !strings.Contains(back[0], "done-when check") {
		t.Fatalf("sent back: %q", back)
	}
	waitUntil(t, "join 1", func() bool { _, ok := rec.last(stepJoined); return ok })
	if note := h.liftQueued("", ""); !strings.Contains(note, "It does not conform") {
		t.Errorf("notice: %q", note)
	}
	out, msg := planDo(t, h, "plan.reopen", map[string]any{"id": "1", "reason": "a.txt is missing"})
	if msg != "" || !strings.Contains(out, "sent back") {
		t.Fatalf("reopen: %q %q", out, msg)
	}
	k := kidAt(t, h, "1")
	if k.id != "kid2" {
		t.Fatalf("the reopened step's child: %+v", k)
	}
	if sp := link.got(); len(sp) != 2 || !strings.Contains(sp[1].Brief, "This step was sent back (attempt 2): a.txt is missing") {
		t.Fatalf("reopen spawn: %+v", sp)
	}
	// Passed: a.txt is there.
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	reportStep(t, h, "1", `{"status":"done","files_changed":["a.txt"]}`, &proto.StepRun{Rounds: 2, Written: []string{filepath.Join(ws, "a.txt")}})
	j, _ := rec.last(stepJoined)
	if j.OK == nil || !*j.OK || j.Attempt != 2 {
		t.Errorf("join: %+v", j)
	}
	if note := h.liftQueued("", ""); !strings.Contains(note, "It conforms") {
		t.Errorf("notice: %q", note)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "checked"}); msg != "" {
		t.Fatal(msg)
	}
	if h.currentPlan().Get("1").Status != taskgraph.Done {
		t.Errorf("step 1: %+v", h.currentPlan().Get("1"))
	}
}

// 6d test 3: a report's write into another running step's files: is a
// deviation of both; that step's child is told to re-read the file, by
// the one message verb.
func TestStepChild_CrossWriteTellsTheOther(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, _, link := stepHarness(t, rec.opt, func(c *Config) { c.NoPlanAdvance = true })
	plan := "# Plan: x\n\n## 1 [ ] a\nagent: sub\nfiles: a.txt\ndone when: `true`\n\n## 2 [ ] b\nagent: sub\nfiles: b.txt\ndone when: `true`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1", "2"} {
		if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": id}); msg != "" {
			t.Fatal(msg)
		}
	}
	reportStep(t, h, "1", "did a", &proto.StepRun{Rounds: 1, Written: []string{"a.txt", "b.txt"}})
	told := link.sentTo("kid2")
	if len(told) != 1 || !strings.Contains(told[0], "re-read b.txt: step 1 wrote it") {
		t.Fatalf("step 2's child was told %q", told)
	}
	d1, _ := rec.last(stepDone)
	if d1.Step != "1" || !strings.Contains(strings.Join(d1.Deviations, ";"), "changed b.txt, in step 2's files") {
		t.Errorf("step 1's deviations: %+v", d1.Deviations)
	}
	if note := h.liftQueued("", ""); !strings.Contains(note, "deviations: changed b.txt") {
		t.Errorf("notice: %q", note)
	}
	reportStep(t, h, "2", "did b", &proto.StepRun{Rounds: 1, Written: []string{"b.txt"}})
	d2, _ := rec.last(stepDone)
	if d2.Step != "2" || !strings.Contains(strings.Join(d2.Deviations, ";"), "step 1's child changed b.txt") {
		t.Errorf("step 2's deviations: %+v", d2.Deviations)
	}
}

// 6d test 5: a step's stats are the report's: tokens, rounds, reads,
// rereads, files changed, cost.
func TestStepChild_StatsFromTheReport(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, _, _ := stepHarness(t, rec.opt, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\nfiles: a.txt\ndone when: `true`\n", "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	cost := 0.25
	reportStep(t, h, "1", "done", &proto.StepRun{TokensIn: 900, TokensCached: 300, TokensOut: 120, Rounds: 4, Reads: 3, Rereads: 1,
		Written: []string{"a.txt"}, Cost: &cost, Currency: "USD", CostRounds: 4})
	d, ok := rec.last(stepDone)
	if !ok || d.Session != "kid1" || d.Tokens.In != 900 || d.Tokens.Cached != 300 || d.Tokens.Out != 120 || d.Rounds != 4 ||
		d.Reads != 3 || d.Rereads != 1 || strings.Join(d.FilesChanged, ",") != "a.txt" || d.Cost.Amount == nil || *d.Cost.Amount != 0.25 {
		t.Fatalf("done: %+v", d)
	}
	res := h.PlanResult("command")
	if s := res.Steps[0]; s.Rounds != 4 || len(s.Runs) != 1 || s.Runs[0].Session != "kid1" || s.Runs[0].Reads != 3 {
		t.Errorf("result: %+v", s)
	}
	if h.ChildrenRunning() != 0 {
		t.Errorf("%d children running after the report", h.ChildrenRunning())
	}
}

// Stop: agent stop clears the owner line (dund then stops the child) and
// the step stays [>]; a late report from it is a plain message.
func TestStepChild_StopClearsTheOwnerLine(t *testing.T) {
	parallel(t)
	h, _, _ := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `true`\n", "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	k := kidAt(t, h, "1")
	out, msg := ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"step": "1"})
	if msg != "" || !strings.Contains(out, "dund ends it") {
		t.Fatalf("stop: %q %q", out, msg)
	}
	if n := h.currentPlan().Get("1"); n.Owner != "" || n.Status != taskgraph.Doing {
		t.Errorf("step 1 after stop: owner %q status %v", n.Owner, n.Status)
	}
	h.StepReported(k.id, k.name, proto.StepReport{Step: "1", Reply: "late"}, "")
	if h.kidOn("1") != nil || h.ChildrenRunning() != 0 {
		t.Error("a stopped child's report was joined")
	}
}

// A turn with no report (Carl's beta 2026-12-30: 28 children waiting on a
// parent never told): the child is asked once for its report, its parent
// told nothing; the next such turn goes to the parent as a notice, the
// step stays [>] and its outcome says so. A failed turn (dund's Ended)
// counts as one; a reopen's new child gets its own once.
func TestStepChild_NoReportAsksOnceThenTellsTheParent(t *testing.T) {
	parallel(t)
	h, _, link := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `true`\n", "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	before := queuedText(h)
	k := sendStepReport(t, h, proto.StepReport{Step: "1", Reply: "Let me read the parser next.", Run: &proto.StepRun{Rounds: 3}})
	back := link.sentTo(k.id)
	if len(back) != 1 || !strings.Contains(back[0], "Your turn ended without a report (its reply has no closing block)") ||
		!strings.Contains(back[0], "files_changed") {
		t.Fatalf("asked: %q", back)
	}
	if got := queuedText(h); got != before {
		t.Errorf("the parent was told before the child was asked:\n%s", strings.TrimPrefix(got, before))
	}
	if h.ChildrenRunning() != 1 {
		t.Errorf("%d children running after the ask, want 1", h.ChildrenRunning())
	}
	sendStepReport(t, h, proto.StepReport{Step: "1", Ended: "its turn failed: max rounds"})
	if back := link.sentTo(k.id); len(back) != 1 {
		t.Errorf("asked again: %q", back)
	}
	note := strings.TrimPrefix(queuedText(h), before)
	if !strings.Contains(note, "step 1: child site:kid1 (kid1) ended its turn without a report (its turn failed: max rounds)") ||
		!strings.Contains(note, "dunctl msg kid1") || !strings.Contains(note, "done when: `true`") {
		t.Errorf("the parent's notice:\n%s", note)
	}
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Doing || n.Owner != "child kid1" {
		t.Errorf("step 1: status %v owner %q", n.Status, n.Owner)
	}
	if o, _ := plansvc.ReadOutcome(h.planDir(), "1"); o.Summary != "site:kid1 ended its turn without a report: its turn failed: max rounds" {
		t.Errorf("outcome: %+v", o)
	}
	if h.ChildrenRunning() != 0 {
		t.Errorf("%d children running after the notice", h.ChildrenRunning())
	}
	// A report with its block is one: joined, nobody asked.
	sendStepReport(t, h, proto.StepReport{Step: "1", Reply: "Done: read it. Check `true` passed.\n" + emptyBlock})
	if back := link.sentTo(k.id); len(back) != 1 {
		t.Errorf("a report was asked for again: %q", back)
	}
	// A question is no missing report.
	sendStepReport(t, h, proto.StepReport{Step: "1", Reply: "Which parser?", Run: &proto.StepRun{Asked: true}})
	if back := link.sentTo(k.id); len(back) != 1 {
		t.Errorf("a question was asked for a report: %q", back)
	}
}

// A parent restarted since it started a step's child (control.steps is
// one process's) reads the child's report as its step's while the owner
// line names it, not as a stranger's "no longer its".
func TestStepChild_ReportAfterTheParentRestarted(t *testing.T) {
	parallel(t)
	h, _, _ := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `true`\n", "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	k := kidAt(t, h, "1")
	h.control.mu.Lock()
	delete(h.control.steps, "1") // a new engine: nothing recorded
	h.control.mu.Unlock()
	h.StepReported(k.id, k.name, proto.StepReport{Step: "1", Reply: "Done: did a.\n" + emptyBlock}, "")
	waitUntil(t, "step 1's report joined", func() bool {
		return strings.Contains(queuedText(h), "step 1: child site:kid1 (kid1) done after")
	})
	if strings.Contains(queuedText(h), "is no longer its") {
		t.Errorf("read as a stranger's:\n%s", queuedText(h))
	}
	// Another session's report on it is still a stranger's.
	h.StepReported("other", "other", proto.StepReport{Step: "1", Reply: "hi"}, "")
	if k := h.kidOn("1"); k == nil || k.id != "kid1" {
		t.Errorf("step 1's child: %+v", k)
	}
}

// Without dund there is no step child: refused in words.
func TestStepChild_NeedsDund(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true; c.Client = newGate() })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `true`\n", "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); !strings.Contains(msg, "needs dund") {
		t.Errorf("without dund: %q", msg)
	}
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Todo {
		t.Errorf("a refused start left step 1 %v", n.Status)
	}
}

// A bash write into another busy step's files: is seen (the write tool's
// was, a bash one was not): the child stamps the plan's files: around each
// bash call (stepwatch.go), so its run's Written names it; the parent's
// report gives the deviation for both and the re-read message. A change
// between two calls is no one's.
func TestStepChild_BashWriteIsAFileChanged(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, ws, link := stepHarness(t, rec.opt, func(c *Config) { c.NoPlanAdvance = true })
	plan := "# Plan: x\n\n## 1 [ ] a\nagent: sub\nfiles: a.txt\ndone when: `true`\n\n## 2 [ ] b\nagent: sub\nfiles: b.txt\ndone when: `true`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1", "2"} {
		if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": id}); msg != "" {
			t.Fatal(msg)
		}
	}
	var files []string
	for _, a := range link.got()[1].Args {
		if v, ok := strings.CutPrefix(a, "--step-files="); ok {
			files = strings.Split(v, ",")
		}
	}
	if strings.Join(files, ",") != "a.txt,b.txt" {
		t.Fatalf("step 2's spawn: %v", link.got()[1].Args)
	}
	// Step 2's child, in the same tree.
	kid, _ := harness(t, func(c *Config) {
		c.Workspace, c.Exec = ws, &HostShell{Dir: ws}
		c.StepOf, c.StepFiles, c.NoPlanAdvance = "20261228-100000#2", files, true
		c.SessionFile = testSessionFile(t, t.TempDir())
	})
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("by step 1\n"), 0o644); err != nil { // before its call: no one's
		t.Fatal(err)
	}
	callTool(t, kid, "exec", map[string]any{"command": "echo ok > b.txt; echo two >> a.txt"})
	callTool(t, kid, "exec", map[string]any{"command": "true"})
	run := kid.StepRun()
	if strings.Join(run.Written, ",") != filepath.Join(ws, "a.txt")+","+filepath.Join(ws, "b.txt") {
		t.Fatalf("the child's writes: %v", run.Written)
	}
	reportStep(t, h, "2", "did b", run)
	if told := link.sentTo("kid1"); len(told) != 1 || !strings.Contains(told[0], "re-read a.txt: step 2 wrote it") {
		t.Fatalf("step 1's child was told %q", told)
	}
	d2, _ := rec.last(stepDone)
	if d2.Step != "2" || !strings.Contains(strings.Join(d2.Deviations, ";"), "changed a.txt, in step 1's files") {
		t.Errorf("step 2's deviations: %+v", d2.Deviations)
	}
	reportStep(t, h, "1", "did a", &proto.StepRun{Rounds: 1})
	if d1, _ := rec.last(stepDone); d1.Step != "1" || !strings.Contains(strings.Join(d1.Deviations, ";"), "step 2's child changed a.txt") {
		t.Errorf("step 1's deviations: %+v", d1.Deviations)
	}
}

// The watch: a file the call made is new, one it removed is gone, one
// touched to the same content is not changed, and a glob's or a dir's
// files are watched.
func TestStepWatch_Stamp(t *testing.T) {
	parallel(t)
	ws := t.TempDir()
	write := func(rel, s string) {
		t.Helper()
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "a")
	write("api/x.go", "x")
	write("cmd/dun/main.go", "m")
	w := newStepWatch(ws, []string{"a.txt", "api/", "cmd/*/main.go", "new.txt"})
	if c := w.stamp(); len(c) != 0 {
		t.Fatalf("nothing changed: %v", c)
	}
	write("a.txt", "a") // same content, a new mtime
	write("api/y.go", "y")
	write("cmd/dun/main.go", "m2")
	write("new.txt", "n")
	write("other.txt", "o") // in no entry
	if err := os.Remove(filepath.Join(ws, "api/x.go")); err != nil {
		t.Fatal(err)
	}
	got := w.stamp()
	want := []string{filepath.Join(ws, "api/x.go"), filepath.Join(ws, "api/y.go"), filepath.Join(ws, "cmd/dun/main.go"), filepath.Join(ws, "new.txt")}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("changed: %v, want %v", got, want)
	}
	if newStepWatch(ws, nil) != nil {
		t.Error("no entries: a watch")
	}
}

// A closed step keeps its closing worker: stepRelease records worked by
// beside the cleared owner, on a close and on a drop, from a spawned
// child and from an in-process child's owner line alone. stepStop
// records nothing, and a redispatch clears a stale worked by. A step
// with no child records none.
func TestStepReleaseRecordsWorker(t *testing.T) {
	parallel(t)
	h, _, _ := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `true`\n\n## 2 [ ] b\ndone when: `true`\n\n## 3 [ ] c\nagent: sub\ndone when: `true`\n\n## 4 [ ] d\ndone when: `true`\n", "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	kidAt(t, h, "1")
	if _, msg := ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if n := h.currentPlan().Get("1"); n.Owner != "" || planfile.WorkedBy(n) != "" {
		t.Fatalf("stop recorded a worker: owner %q worked by %q", n.Owner, planfile.WorkedBy(n))
	}
	// A stale worked by from an earlier close does not survive a redispatch.
	_ = h.planEdit(func(p *taskgraph.Graph) error {
		planfile.SetMeta(p.Get("1"), planfile.MetaWorkedBy, "child kid1")
		return nil
	})
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	k2 := kidAt(t, h, "1")
	if n := h.currentPlan().Get("1"); n.Owner != "child "+k2.id || planfile.WorkedBy(n) != "" {
		t.Fatalf("redispatch: owner %q worked by %q", n.Owner, planfile.WorkedBy(n))
	}
	reportStep(t, h, "1", "did a", &proto.StepRun{Rounds: 1})
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "checked"}); msg != "" {
		t.Fatal(msg)
	}
	n := h.currentPlan().Get("1")
	if n.Status != taskgraph.Done || n.Owner != "" || planfile.WorkedBy(n) != "child "+k2.id {
		t.Fatalf("closed step: status %v owner %q worked by %q", n.Status, n.Owner, planfile.WorkedBy(n))
	}
	if b, err := os.ReadFile(h.planPath()); err != nil || !strings.Contains(string(b), "worked by: child "+k2.id) {
		t.Fatalf("plan file: %v\n%s", err, b)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "2", "account": "done"}); msg != "" {
		t.Fatal(msg)
	}
	if n := h.currentPlan().Get("2"); planfile.WorkedBy(n) != "" {
		t.Fatalf("a step with no child recorded %q", planfile.WorkedBy(n))
	}
	// A drop records the closing worker too: dispatch, then drop.
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "3"}); msg != "" {
		t.Fatal(msg)
	}
	k3 := kidAt(t, h, "3")
	if _, msg := planDo(t, h, "plan.drop", map[string]any{"id": "3", "reason": "not needed"}); msg != "" {
		t.Fatal(msg)
	}
	if n := h.currentPlan().Get("3"); n.Status != taskgraph.Dropped || n.Owner != "" || planfile.WorkedBy(n) != "child "+k3.id {
		t.Fatalf("dropped step: status %v owner %q worked by %q", n.Status, n.Owner, planfile.WorkedBy(n))
	}
	if b, err := os.ReadFile(h.planPath()); err != nil || !strings.Contains(string(b), "worked by: child "+k3.id) {
		t.Fatalf("plan file: %v\n%s", err, b)
	}
	// An in-process child has no stepKid: its owner line alone names
	// the closing worker, and the owner is released on close.
	_ = h.planEdit(func(p *taskgraph.Graph) error {
		n := p.Get("4")
		n.Status, n.Owner = taskgraph.Doing, "child 7"
		return nil
	})
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "4", "account": "done"}); msg != "" {
		t.Fatal(msg)
	}
	if n := h.currentPlan().Get("4"); n.Status != taskgraph.Done || n.Owner != "" || planfile.WorkedBy(n) != "child 7" {
		t.Fatalf("in-process close: status %v owner %q worked by %q", n.Status, n.Owner, planfile.WorkedBy(n))
	}
}
