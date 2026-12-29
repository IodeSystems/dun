package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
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
	testwait.Until(t, what, 0, f)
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

// Conduct: an import dispatches step 1 only (2 needs it); the child's
// report is joined (check, files, scope); the parent closes 1 and 2 is
// dispatched; every step closed writes the result.
func Test_ConductDispatchJoin(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, ws, link := stepHarness(t, rec.opt, func(c *Config) { c.Conduct = true; c.SubContext = SubContextFiles })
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
	kidAt(t, h, "1")
	if h.kidOn("2") != nil {
		t.Fatal("step 2 dispatched before step 1, which it needs")
	}
	sp := link.got()
	if len(sp) != 1 || !strings.Contains(sp[0].Brief, "The plan's notes (your parent's research):\nResearch: the flag") || !strings.Contains(sp[0].Brief, `"files_changed"`) {
		t.Errorf("brief: %+v", sp)
	}
	// The main session may not start a todo step under conduct.
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "2"}); !strings.Contains(msg, "conductor mode") {
		t.Errorf("start under conduct: %q", msg)
	}
	reportStep(t, h, "1", "wrote it\n```json\n{\"files_changed\": [\"flag.txt\"]}\n```", &proto.StepRun{Rounds: 3, Written: []string{"flag.txt"}})
	if k := rec.kinds(); !eqs(k, "dispatch:1", "done:1", "join:1") {
		t.Fatalf("events: %v", k)
	}
	j, _ := rec.last(stepJoined)
	if j.Command != "test -f flag.txt" || j.Exit == nil || *j.Exit != 0 || j.OK == nil || !*j.OK || !j.Conduct {
		t.Errorf("join: %+v", j)
	}
	d, _ := rec.last(stepDispatched)
	if d.Context != SubContextFiles || d.Isolation != ConductShared || d.Attempt != 1 || d.Session != "kid1" {
		t.Errorf("dispatch: %+v", d)
	}
	note := h.liftQueued("", "")
	if !strings.Contains(note, "[conduct] dun's join of step 1") || !strings.Contains(note, "It conforms") {
		t.Errorf("notice: %q", note)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "checked"}); msg != "" {
		t.Fatal(msg)
	}
	reportStep(t, h, "2", "documented", &proto.StepRun{Rounds: 1})
	if j, _ := rec.last(stepJoined); j.Step != "2" {
		t.Fatalf("no join of step 2: %v", rec.kinds())
	}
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
		res.Steps[0].Check == nil || !res.Steps[0].Check.OK || res.Steps[0].Rounds != 3 || len(res.Steps[0].Runs) != 1 ||
		res.Steps[0].Report == "" || res.SubContext != SubContextFiles || res.Plan != src {
		t.Errorf("result:\n%s", b)
	}
}

// A join that does not conform says why; reopen sends the step to a new
// child with the reason and the report, twice; the third is a block.
func Test_ConductReopenLimit(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, _, link := stepHarness(t, rec.opt, func(c *Config) { c.Conduct = true })
	plan := "# Plan: x\n\n## 1 [ ] a\nagent: sub\nfiles: src/\ndone when: `test -f nope.txt`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	joins := func() int {
		c := 0
		for _, k := range rec.kinds() {
			if k == "join:1" {
				c++
			}
		}
		return c
	}
	// Each attempt: the check sends its child back doneRetries times, then
	// the report goes and is joined.
	attempt := func() {
		t.Helper()
		for i := 0; i <= doneRetries; i++ {
			reportStep(t, h, "1", "ok", &proto.StepRun{Rounds: 1})
		}
	}
	attempt()
	if n := joins(); n != 1 {
		t.Fatalf("joins %d, want 1", n)
	}
	if note := h.liftQueued("", ""); !strings.Contains(note, "It does not conform") || !strings.Contains(note, "[ ] with reason: on step 1 in $DUN_PLAN") {
		t.Errorf("notice: %q", note)
	}
	for i := 1; i <= maxReopens; i++ {
		out, msg := planDo(t, h, "plan.reopen", map[string]any{"id": "1", "reason": "nope.txt is missing"})
		if msg != "" || !strings.Contains(out, "sent back") {
			t.Fatalf("reopen %d: %q %q", i, out, msg)
		}
		attempt()
		if n := joins(); n != i+1 {
			t.Fatalf("joins %d, want %d", n, i+1)
		}
	}
	r, _ := rec.last(stepReopened)
	if r.Reason != "nope.txt is missing" || r.Attempt != 3 {
		t.Errorf("reopen event: %+v", r)
	}
	sp := link.got()
	if len(sp) != 3 || !strings.Contains(sp[2].Brief, "This step was sent back (attempt 3): nope.txt is missing") ||
		!strings.Contains(sp[2].Brief, "The previous attempt's report:\nok") {
		t.Errorf("reopen brief: %+v", sp)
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
	h, _, _ := stepHarness(t, rec.opt, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: y\n", "", false); err != nil {
		t.Fatal(err)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Todo {
		t.Fatalf("dispatched without conduct: %+v", s)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	reportStep(t, h, "1", "ok", &proto.StepRun{Rounds: 1})
	if k := rec.kinds(); !eqs(k, "dispatch:1", "done:1") {
		t.Errorf("events: %v", k)
	}
	note := h.liftQueued("", "")
	if !strings.Contains(note, "Check it against done when") || strings.Contains(note, "[conduct]") {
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
	h.stat("1").runs = []*stepRun{{Session: "kid1", FilesChanged: []string{"flag.txt"}}}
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
	if !ok || j.Step != "1" || j.OK == nil || *j.OK || j.Exit == nil || *j.Exit == 0 || j.Session != "" {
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

// A step child's report is checked against done when's command before it
// goes to the model; on a failure the child is sent back by message, at
// most doneRetries times; then the report goes with the failure in it
// (i_1m9y3zg98ayyyngwwbqx6k: a child reported done while its check
// failed).
func Test_ChildChecksBeforeDone(t *testing.T) {
	parallel(t)
	rec := &stepRec{}
	h, _, link := stepHarness(t, rec.opt, func(c *Config) { c.Conduct = true })

	// Never passes: two retries, then the report says so.
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `test -f nope.txt`\n", "", false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= doneRetries; i++ {
		reportStep(t, h, "1", "done", &proto.StepRun{Rounds: 1})
	}
	if n := len(link.sentTo("kid1")); n != doneRetries {
		t.Errorf("sent back %d times, want %d", n, doneRetries)
	}
	if _, ok := rec.last(stepJoined); !ok {
		t.Fatal("no join after the last report")
	}
	if note := h.liftQueued("", ""); !strings.Contains(note, "[dun] Step 1's done-when check still fails after 2 tries: done when's check `test -f nope.txt` exited 1") {
		t.Fatalf("the notice: %q", note)
	}

	// Passes the second time (the check makes its marker the first): sent
	// back once, and the report is the child's own.
	rec2 := &stepRec{}
	h2, ws2, link2 := stepHarness(t, rec2.opt, func(c *Config) { c.Conduct = true })
	cmd := "test -f " + filepath.Join(ws2, "m") + " || { touch " + filepath.Join(ws2, "m") + "; false; }"
	if _, err := h2.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `"+cmd+"`\n", "", false); err != nil {
		t.Fatal(err)
	}
	reportStep(t, h2, "1", "done", &proto.StepRun{Rounds: 1})
	reportStep(t, h2, "1", "done", &proto.StepRun{Rounds: 1})
	if n := len(link2.sentTo("kid1")); n != 1 {
		t.Errorf("sent back %d times, want 1", n)
	}
	if note := h2.liftQueued("", ""); strings.Contains(note, "[dun] Step") {
		t.Errorf("a check that passed on the retry left a note: %q", note)
	}
	if j, _ := rec2.last(stepJoined); j.OK == nil || !*j.OK {
		t.Errorf("the join: %+v", j)
	}
}

// Every close runs done when's check once, conduct or not: a close of a
// step no child reported on runs it (a failing one keeps the step open);
// a report whose check passed is not checked again at the close, and the
// join takes the report's check (no second run).
func Test_CloseRunsCheckOnce(t *testing.T) {
	parallel(t)
	for _, conduct := range []bool{true, false} {
		h, ws, _ := stepHarness(t, func(c *Config) { c.Conduct = conduct; c.NoPlanAdvance = true })
		runs := filepath.Join(ws, "runs.txt")
		count := func() int {
			b, _ := os.ReadFile(runs)
			return strings.Count(string(b), "r")
		}
		plan := "# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: `echo r >> runs.txt; test -f ok.txt`\n\n## 2 [ ] b\ndone when: `false`\n"
		if _, err := h.PlanImport(plan, "", false); err != nil {
			t.Fatal(err)
		}
		if !conduct {
			if _, err := h.agentRunWith("1", stepDispatch{}); err != nil {
				t.Fatal(err)
			}
		}
		kidAt(t, h, "1")
		// No report yet: the close runs the check, which fails.
		if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "x"}); !strings.Contains(msg, "step 1 stays open") {
			t.Errorf("conduct %v: close before a report: %q", conduct, msg)
		}
		if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "2", "account": "x"}); !strings.Contains(msg, "step 2 stays open") {
			t.Errorf("conduct %v: close of a step with no child: %q", conduct, msg)
		}
		if n := count(); n != 1 {
			t.Errorf("conduct %v: %d runs before the report, want 1", conduct, n)
		}
		if err := os.WriteFile(filepath.Join(ws, "ok.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		reportStep(t, h, "1", "done", &proto.StepRun{Rounds: 1})
		if n := count(); n != 2 {
			t.Errorf("conduct %v: %d runs after the report, want 2 (one at the report, the join takes it)", conduct, n)
		}
		if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "x"}); msg != "" {
			t.Errorf("conduct %v: close after a passing report: %q", conduct, msg)
		}
		if n := count(); n != 2 {
			t.Errorf("conduct %v: %d runs after the close, want 2", conduct, n)
		}
	}
}

// Conduct gives every ready step to a sub-agent, whatever its agent: line
// (none, main): the main session works none, so a step left to it would
// wait in silence. A delegated step is its owner's, not dispatched.
func Test_ConductDispatchesStepsWithoutAgentSub(t *testing.T) {
	parallel(t)
	h, _, link := stepHarness(t, func(c *Config) { c.Conduct = true; c.ConductMax = 2 })
	plan := "# Plan: x\n\n## 1 [ ] a\nfiles: a.txt\ndone when: `true`\n\n## 2 [ ] b\nagent: main · files: b.txt\ndone when: `true`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	kidAt(t, h, "1")
	kidAt(t, h, "2")
	if n := len(link.got()); n != 2 {
		t.Errorf("%d spawns, want 2", n)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "x"}); msg != "" {
		t.Fatal(msg)
	}
}
