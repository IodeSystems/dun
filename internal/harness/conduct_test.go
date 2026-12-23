package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/testwait"
)

const seedPlan = `# Plan: ship the flag

Research: the flag lives in cmd/main.go.

## 1 [ ] add the flag
effort: low · agent: sub · needs:
done when: ` + "`test -f flag.txt`" + ` exits 0
risks: the name clashes
files: flag.txt, docs/
provides: flag.txt

Write flag.txt.

## 2 [ ] document it
effort: low · agent: sub · needs: 1
done when: ` + "`true`" + `
`

// stepRec records plan_step events.
type stepRec struct {
	mu  sync.Mutex
	evs []PlanStepNote
}

func (s *stepRec) opt(c *Config) {
	c.OnPlanStep = func(n PlanStepNote) { s.mu.Lock(); s.evs = append(s.evs, n); s.mu.Unlock() }
}

func (s *stepRec) kinds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.evs {
		out = append(out, e.Kind+":"+e.Step)
	}
	return out
}

func (s *stepRec) last(kind string) (PlanStepNote, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.evs) - 1; i >= 0; i-- {
		if s.evs[i].Kind == kind {
			return s.evs[i], true
		}
	}
	return PlanStepNote{}, false
}

// waitUntil polls f for up to 10s.
func waitUntil(t *testing.T, what string, f func() bool) {
	t.Helper()
	testwait.Until(t, what, 10*time.Second, f)
}

// Import: every problem at once with its line; a plan with steps is kept
// unless replace; legacy refuses.
func Test_PlanImportGuards(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	bad := "# Plan: x\n\n## 1 [ ] a\neffort: huge\n\n## 2 [ ] b\nneeds: 9\ndone when: y\n\n## 2 [x] c\ndone when: z\n"
	_, err := h.PlanImport(bad, "", false)
	if err == nil {
		t.Fatal("a bad plan was imported")
	}
	for _, want := range []string{"line 3: step 1", "done when", "line 6: step 2", "needs 9", "line 10", "used twice", "account"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
	if len(h.currentPlan().Nodes) != 0 {
		t.Fatal("a refused import changed the plan")
	}
	src := filepath.Join(t.TempDir(), "seed.md")
	out, err := h.PlanImport(seedPlan, src, false)
	if err != nil || !strings.Contains(out, "Imported 2 step(s)") {
		t.Fatalf("import: %q %v", out, err)
	}
	pl := h.currentPlan()
	if pl.Goal != "ship the flag" || planfile.Risks(pl.Get("1")) != "the name clashes" ||
		strings.Join(planfile.Files(pl.Get("1")), ",") != "flag.txt,docs/" || strings.Join(planfile.Provides(pl.Get("1")), ",") != "flag.txt" {
		t.Errorf("plan: %+v %+v", pl, pl.Get("1"))
	}
	if b, _ := os.ReadFile(h.planPath()); !strings.Contains(string(b), "Research: the flag") || !strings.Contains(string(b), "files: flag.txt, docs/") {
		t.Errorf("plan file:\n%s", b)
	}
	if _, err := h.PlanImport(seedPlan, src, false); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Errorf("second import: %v", err)
	}
	one := "# Plan: other\n\n## 1 [ ] only\ndone when: x\n"
	// A replace keeps the step it removes, dropped (Carl 2026-12-22).
	if _, err := h.PlanImport(one, "", true); err != nil || h.currentPlan().Get("1").Title != "only" || h.currentPlan().Get("2") == nil ||
		h.currentPlan().Get("2").Status != taskgraph.Dropped {
		t.Errorf("replace: %v %+v", err, h.currentPlan().Nodes)
	}
	// Through the socket: the same.
	if _, msg := ctlCall(t, h, h.control.token, "plan.import", map[string]any{"text": seedPlan}); !strings.Contains(msg, "--replace") {
		t.Errorf("socket import: %q", msg)
	}
}

// Conduct: an import dispatches step 1 only (2 needs it); the child's run is
// joined (check, files, scope); the parent closes 1 and 2 is dispatched;
// every step closed writes the result.
func Test_ConductDispatchJoin(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, ws := harness(t, rec.opt, func(c *Config) { c.Conduct = true; c.SubContext = SubContextFiles })
	if !strings.Contains(h.Session.System, "Conductor mode") {
		t.Error("the prompt has no conductor line")
	}
	if err := os.WriteFile(filepath.Join(ws, "flag.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "seed.md")
	if _, err := h.PlanImport(seedPlan, src, false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the join of step 1", func() bool { _, ok := rec.last(stepJoined); return ok })
	if k := rec.kinds(); !eqs(k, "dispatch:1", "done:1", "join:1") {
		t.Fatalf("events: %v", k)
	}
	j, _ := rec.last(stepJoined)
	if j.Command != "test -f flag.txt" || j.Exit == nil || *j.Exit != 0 || j.OK == nil || !*j.OK || !j.Conduct {
		t.Errorf("join: %+v", j)
	}
	d, _ := rec.last(stepDispatched)
	if d.Context != SubContextFiles || d.Isolation != ConductShared || d.Attempt != 1 {
		t.Errorf("dispatch: %+v", d)
	}
	sa := h.agentByID(1)
	sa.mu.Lock()
	brief := sa.prompt
	sa.mu.Unlock()
	if !strings.Contains(brief, "The plan's notes (your parent's research):\nResearch: the flag") || !strings.Contains(brief, `"files_changed"`) {
		t.Errorf("brief:\n%s", brief)
	}
	// The main session may not start a todo step under conduct.
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "2"}); !strings.Contains(msg, "conductor mode") {
		t.Errorf("start under conduct: %q", msg)
	}
	waitUntil(t, "the join's notice", func() bool { return h.ChildrenRunning() == 0 })
	note := h.liftQueued("")
	if !strings.Contains(note, "[conduct] dun's join of step 1") || !strings.Contains(note, "It conforms") {
		t.Errorf("notice: %q", note)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "checked"}); msg != "" {
		t.Fatal(msg)
	}
	waitUntil(t, "step 2's join", func() bool { j, _ := rec.last(stepJoined); return j.Step == "2" })
	waitUntil(t, "joins", func() bool { return h.ChildrenRunning() == 0 })
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "2", "account": "checked"}); msg != "" {
		t.Fatal(msg)
	}
	if _, ok := rec.last(stepFinished); !ok {
		t.Fatalf("no finish: %v", rec.kinds())
	}
	b, err := os.ReadFile(strings.TrimSuffix(src, ".md") + ".result.json")
	if err != nil {
		t.Fatal(err)
	}
	var res PlanResult
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	if res.Reason != "finish" || !res.Conduct || res.Totals.Done != 2 || len(res.Steps) != 2 || res.Steps[0].By != "sub-agent" ||
		res.Steps[0].Check == nil || !res.Steps[0].Check.OK || res.Steps[0].Rounds == 0 || len(res.Steps[0].Runs) != 1 ||
		res.Steps[0].Report == "" || res.SubContext != SubContextFiles || res.Plan != src {
		t.Errorf("result:\n%s", b)
	}
}

// A join that does not conform says why; reopen sends the step back with
// the reason and the report, twice; the third is a block.
func Test_ConductReopenLimit(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, _ := harness(t, rec.opt, func(c *Config) { c.Conduct = true })
	plan := "# Plan: x\n\n## 1 [ ] a\nagent: sub\nfiles: src/\ndone when: `test -f nope.txt`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	joined := func(n int) func() bool {
		return func() bool {
			c := 0
			for _, k := range rec.kinds() {
				if k == "join:1" {
					c++
				}
			}
			return c == n && h.ChildrenRunning() == 0
		}
	}
	waitUntil(t, "join 1", joined(1))
	if note := h.liftQueued(""); !strings.Contains(note, "It does not conform") || !strings.Contains(note, "[ ] with reason: on step 1 in $DUN_PLAN") {
		t.Errorf("notice: %q", note)
	}
	for i := 1; i <= maxReopens; i++ {
		out, msg := planDo(t, h, "plan.reopen", map[string]any{"id": "1", "reason": "nope.txt is missing"})
		if msg != "" || !strings.Contains(out, "sent back") {
			t.Fatalf("reopen %d: %q %q", i, out, msg)
		}
		waitUntil(t, "the reopened run's join", joined(i+1))
	}
	r, _ := rec.last(stepReopened)
	if r.Reason != "nope.txt is missing" || r.Attempt != 3 {
		t.Errorf("reopen event: %+v", r)
	}
	sa := h.agentByID(3)
	sa.mu.Lock()
	brief := sa.prompt
	sa.mu.Unlock()
	if !strings.Contains(brief, "This step was sent back (attempt 3): nope.txt is missing") || !strings.Contains(brief, "The previous attempt's report:\nok") {
		t.Errorf("reopen brief:\n%s", brief)
	}
	out, msg := planDo(t, h, "plan.reopen", map[string]any{"id": "1", "reason": "still missing"})
	if msg != "" || !strings.Contains(out, "blocked") {
		t.Fatalf("third reopen: %q %q", out, msg)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Blocked {
		t.Errorf("step 1: %+v", s)
	}
	if _, ok := rec.last(stepBlocked); !ok {
		t.Error("no block event")
	}
	res := h.PlanResult("command")
	if res.Steps[0].Reopens != 2 || len(res.Steps[0].Runs) != 3 || res.Totals.Blocked != 1 {
		t.Errorf("result: %+v", res.Steps[0])
	}
	for i, run := range res.Steps[0].Runs {
		if run.CheckExit == nil || *run.CheckExit == 0 || run.CheckOK == nil || *run.CheckOK {
			t.Errorf("run %d: check exit/ok not recorded: %+v %+v", i, run.CheckExit, run.CheckOK)
		}
	}
}

// Off: a child's report is the report as before; the run is recorded.
func Test_StepRecordedWithoutConduct(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, _ := harness(t, rec.opt, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: y\n", "", false); err != nil {
		t.Fatal(err)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Todo {
		t.Fatalf("dispatched without conduct: %+v", s)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	waitUntil(t, "the child's run", func() bool { _, ok := rec.last(stepDone); return ok && h.ChildrenRunning() == 0 })
	if k := rec.kinds(); !eqs(k, "dispatch:1", "done:1") {
		t.Errorf("events: %v", k)
	}
	// The child's report is queued after its run ends: the import's
	// notice can come first, and the report after it.
	var note string
	waitUntil(t, "the child's report queued", func() bool {
		note += h.liftQueued("")
		return strings.Contains(note, "Check it against done when")
	})
	if strings.Contains(note, "[conduct]") {
		t.Errorf("notice: %q", note)
	}
	path, err := h.WriteResult("command", "")
	if err != nil || filepath.Base(path) != "plan.result.json" {
		t.Fatalf("result: %s %v", path, err)
	}
}

func TestConductSettings(t *testing.T) {
	parallel(t)
	if iso, err := ConductSettings(0, ""); err != nil || iso != ConductShared {
		t.Errorf("default: %s %v", iso, err)
	}
	// More than 1 in a shared tree: steps with disjoint files: (agentlimits_test.go).
	if _, err := ConductSettings(2, "shared"); err != nil {
		t.Errorf("max 2 shared: %v", err)
	}
	for _, iso := range []string{"worktree", "copy"} {
		if _, err := ConductSettings(1, iso); err == nil || !strings.Contains(err.Error(), "not built") {
			t.Errorf("%s: %v", iso, err)
		}
	}
	if _, err := ConductSettings(1, "vm"); err == nil {
		t.Error("vm accepted")
	}
	for in, want := range map[string]string{"": SubContextNotes, "step": SubContextStep, "STEP+NOTES+FILES": SubContextFiles} {
		if got, err := ParseSubContext(in); err != nil || got != want {
			t.Errorf("%q: %s %v", in, got, err)
		}
	}
	if _, err := ParseSubContext("all"); err == nil {
		t.Error("all accepted")
	}
}

// The context modes: step is the section alone; step+notes adds the
// preamble and the needs' risks; step+notes+files the files earlier steps
// changed, with their hashes.
func Test_BriefContextModes(t *testing.T) {
	parallel(t)
	h, ws := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport(seedPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "flag.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.control.mu.Lock()
	h.stat("1").runs = []*stepRun{{Child: 1, FilesChanged: []string{"flag.txt"}}}
	h.control.mu.Unlock()
	pl := h.currentPlan()
	step, _ := h.briefFor(pl, "2", SubContextStep, stepDispatch{})
	notes, _ := h.briefFor(pl, "2", SubContextNotes, stepDispatch{})
	files, told := h.briefFor(pl, "2", SubContextFiles, stepDispatch{})
	if step != brief(pl, "2") {
		t.Errorf("step:\n%s", step)
	}
	if !strings.Contains(notes, "Research: the flag") || !strings.Contains(notes, "step 1: the name clashes") || strings.Contains(notes, "sha256") {
		t.Errorf("notes:\n%s", notes)
	}
	hash := fileHash(filepath.Join(ws, "flag.txt"))
	if !strings.Contains(files, "flag.txt · sha256 "+hash+" · step 1") || told[filepath.Join(ws, "flag.txt")] != hash {
		t.Errorf("files:\n%s\n%v", files, told)
	}
	if !strings.HasSuffix(files, "\nReport back: "+defaultReport) {
		t.Errorf("the report request is not last:\n%s", files)
	}
	// A reread: a told file at its hash, or one read twice.
	var tr track
	tr.told = told
	tr.noteRead(filepath.Join(ws, "flag.txt"))
	tr.noteRead(filepath.Join(ws, "other"))
	tr.noteRead(filepath.Join(ws, "other"))
	if tr.reads != 3 || tr.rereads != 2 {
		t.Errorf("reads %d rereads %d", tr.reads, tr.rereads)
	}
}

func TestParseStructuredAndScope(t *testing.T) {
	parallel(t)
	r := "did it\n```json\n{\"files_changed\": [\"a.go\"], \"deviations\": [\"none\"]}\n```\nlater\n```json\n{\"files_changed\": [\"b.go\"], \"deviations\": [\"renamed Foo\"]}\n```"
	s, ok := parseStructured(r)
	if !ok || strings.Join(s.FilesChanged, ",") != "b.go" || strings.Join(s.Deviations, ",") != "renamed Foo" {
		t.Errorf("%+v %v", s, ok)
	}
	if _, ok := parseStructured("```json\n{\"x\": 1}\n```"); ok {
		t.Error("a block without the keys")
	}
	scope := []string{"internal/", "*.md", "cmd/*/main.go", "docs/**", "go.mod"}
	for f, want := range map[string]bool{"internal/a/b.go": true, "README.md": true, "x/y.md": true, "cmd/dun/main.go": true,
		"docs/a/b": true, "go.mod": true, "go.sum": false, "cmd/dun/x.go": false} {
		if inScope(f, scope) != want {
			t.Errorf("%s: want %v", f, want)
		}
	}
}

// The main session's own close runs done when's command, records it as a
// join (event, check), and a failing check keeps the step open.
func Test_MainCloseRunsCheck(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, _ := harness(t, rec.opt, func(c *Config) { c.NoPlanAdvance = true })
	plan := "# Plan: x\n\n## 1 [ ] a\ndone when: `test -f here.txt`\n\n## 2 [ ] b\ndone when: no command\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	_, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "done"})
	if !strings.Contains(msg, "step 1 stays open") || !strings.Contains(msg, "exited") {
		t.Fatalf("failing close: %q", msg)
	}
	if s := h.currentPlan().Get("1"); s.Status == taskgraph.Done {
		t.Fatalf("step 1 closed despite a failing check")
	}
	j, ok := rec.last(stepJoined)
	if !ok || j.Step != "1" || j.OK == nil || *j.OK || j.Exit == nil || *j.Exit == 0 || j.Child != 0 {
		t.Errorf("failing join event: %+v", j)
	}
	if err := os.WriteFile(filepath.Join(h.Workspace(), "here.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "done"}); msg != "" {
		t.Fatalf("passing close: %q", msg)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Done {
		t.Errorf("step 1: %+v", s)
	}
	j, _ = rec.last(stepJoined)
	if j.OK == nil || !*j.OK || j.Exit == nil || *j.Exit != 0 {
		t.Errorf("passing join event: %+v", j)
	}
	res := h.PlanResult("command")
	if c := res.Steps[0].Check; c == nil || !c.OK {
		t.Errorf("result check: %+v", res.Steps[0].Check)
	}
	// No command: no check, no event.
	n := len(rec.kinds())
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "2", "account": "ok"}); msg != "" {
		t.Fatalf("close 2: %q", msg)
	}
	if len(rec.kinds()) != n {
		t.Errorf("a step with no command emitted an event: %v", rec.kinds())
	}
}

// A step the main session closes from todo is the main session's, and
// since_prev holds what it spent since the previous close.
func Test_ResultClosedFromTodoIsMain(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, _ := harness(t, rec.opt, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\ndone when: y\n\n## 2 [ ] b\ndone when: y\n", "", false); err != nil {
		t.Fatal(err)
	}
	h.noteStepRound(agent.TokenUsage{Processed: 100, Generated: 10})
	h.noteStepRound(agent.TokenUsage{Processed: 250, Generated: 30})
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	h.noteStepRound(agent.TokenUsage{Processed: 300, Generated: 35})
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "2", "account": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	res := h.PlanResult("command")
	for i, want := range []int{2, 1} {
		s := res.Steps[i]
		if s.By != "main" || s.SincePrev == nil || s.SincePrevRounds != want {
			t.Errorf("step %d: by=%q since_prev=%+v rounds=%d", i+1, s.By, s.SincePrev, s.SincePrevRounds)
		}
		if s.Rounds != 0 {
			t.Errorf("step %d: rounds %d, want the while-doing figure (0)", i+1, s.Rounds)
		}
	}
	if sp := res.Steps[0].SincePrev; sp.In != 250 || sp.Out != 30 {
		t.Errorf("step 1 since_prev: %+v", sp)
	}
	if sp := res.Steps[1].SincePrev; sp.In != 50 || sp.Out != 5 {
		t.Errorf("step 2 since_prev: %+v", sp)
	}
}

// A step child runs its done-when check before its report goes, and is
// sent back to the step on a failure, at most doneRetries times; then the
// report goes with the failure in it (i_1m9y3zg98ayyyngwwbqx6k: a child
// reported done while its check failed).
func Test_ChildChecksBeforeDone(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, ws := harness(t, rec.opt, func(c *Config) { c.Conduct = true })
	joined := func() bool { _, ok := rec.last(stepJoined); return ok && h.ChildrenRunning() == 0 }

	// Never passes: two retries, then the report says so.
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `test -f nope.txt`\n", "", false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "step 1's join", joined)
	sa := h.agentByID(1)
	report := sa.replyText()
	if !strings.Contains(report, "[dun] Step 1's done-when check still fails after 2 tries: done when's check `test -f nope.txt` exited 1") {
		t.Fatalf("the report: %q", report)
	}
	if n := sentBack(sa); n != doneRetries {
		t.Errorf("sent back %d times, want %d", n, doneRetries)
	}

	// Passes the second time (it makes its marker the first): sent back
	// once, and the report is the child's own.
	h2, ws2 := harness(t, func(c *Config) { c.Conduct = true })
	_ = ws
	rec2 := &stepRec{}
	h2.cfg.OnPlanStep = func(n PlanStepNote) { rec2.mu.Lock(); rec2.evs = append(rec2.evs, n); rec2.mu.Unlock() }
	cmd := "test -f " + filepath.Join(ws2, "m") + " || { touch " + filepath.Join(ws2, "m") + "; false; }"
	if _, err := h2.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `"+cmd+"`\n", "", false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the second plan's join", func() bool { _, ok := rec2.last(stepJoined); return ok && h2.ChildrenRunning() == 0 })
	sb := h2.agentByID(1)
	if r := sb.replyText(); strings.Contains(r, "[dun]") {
		t.Errorf("a check that passed on the retry left a note: %q", r)
	}
	if n := sentBack(sb); n != 1 {
		t.Errorf("sent back %d times, want 1", n)
	}
	if j, _ := rec2.last(stepJoined); j.OK == nil || !*j.OK {
		t.Errorf("the join: %+v", j)
	}
}

// sentBack is how many times a child's own check sent it back, this run.
func sentBack(sa *subAgent) int {
	sa.mu.Lock()
	defer sa.mu.Unlock()
	return sa.sentBack
}
