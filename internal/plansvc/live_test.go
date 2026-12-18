package plansvc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/testwait"
)

// liveFix is a Live over one plan, "p", whose text the test sets, with
// a runner that answers from outs (by command) and the notices it told.
type liveFix struct {
	t      *testing.T
	l      *Live
	dir    string
	folder string

	mu      sync.Mutex
	text    string
	outs    map[string]ExecResult
	runs    map[string]int
	told    []Notice
	fields  []string
	changed int
}

func newLiveFix(t *testing.T, text string) *liveFix {
	f := &liveFix{t: t, dir: t.TempDir(), folder: t.TempDir(), text: text, outs: map[string]ExecResult{}, runs: map[string]int{}}
	f.l = NewLive(LiveHost{
		Plan: func(id string) (*taskgraph.Graph, string, bool) {
			if id != "p" {
				return nil, "", false
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			g, pre, probs := planfile.ParsePreamble(f.text)
			if len(probs) > 0 {
				t.Errorf("the plan: %v", planfile.Problems(probs))
			}
			return g, pre, true
		},
		Dir:    func(string) string { return f.dir },
		Folder: func(string) string { return f.folder },
		Runner: func(string) Runner {
			return RunnerFunc(func(_ context.Context, cmd string) ExecResult {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.runs[cmd]++
				r, ok := f.outs[cmd]
				if !ok {
					return ExecResult{Code: 127, Failed: true, Streams: true, Stderr: "not found: " + cmd}
				}
				return r
			})
		},
		Tell: func(_ string, n Notice) { f.mu.Lock(); f.told = append(f.told, n); f.mu.Unlock() },
		Name: func(string) string { return "Ship it" },
		SetField: func(_ context.Context, id, key, field, value, by string) (bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			g, pre, _ := planfile.ParsePreamble(f.text)
			pre2, err := planfile.SetLivingField(g, pre, key, field, value)
			if err != nil {
				return false, err
			}
			f.text = planfile.MarkdownWith(g, pre2)
			f.fields = append(f.fields, key+" "+field+"="+value+" by "+by)
			return false, nil
		},
		Changed: func(string, string) { f.mu.Lock(); f.changed++; f.mu.Unlock() },
	})
	t.Cleanup(f.l.Close)
	return f
}

func (f *liveFix) out(cmd, stdout string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outs[cmd] = ExecResult{Output: stdout, Streams: true, Stdout: stdout}
}

func (f *liveFix) setText(s string) { f.mu.Lock(); f.text = s; f.mu.Unlock() }

func (f *liveFix) notices() []Notice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Notice(nil), f.told...)
}

func (f *liveFix) ran(cmd string) int { f.mu.Lock(); defer f.mu.Unlock(); return f.runs[cmd] }

func (f *liveFix) file(name string) string {
	b, _ := os.ReadFile(filepath.Join(f.dir, name))
	return string(b)
}

func (f *liveFix) poke(key string) LiveRun {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := f.l.Poke(ctx, "p", key, true)
	if err != nil {
		f.t.Fatalf("poke %s: %v", key, err)
	}
	return r
}

const livePlanText = `# Plan: ship it
artifact: status.md · render: ./status.sh · on: plan change

## 1 [!] wait for CI
blocked by: CI · reason: the build runs
watch: ci-state · every: 5m
on change: when it is green, unblock this step
artifact: ci.md
render: ci-log
on: watch
done when: it is green

## 2 [ ] write it up
needs: 1
artifact: notes.md
done when: notes.md reads well
`

// A watch's first run is its baseline; a changed output wakes the owner
// with on change and the output, and renders the artifacts on: watch; the
// same output again tells nothing.
func TestLive_WatchWakesOnChange(t *testing.T) {
	f := newLiveFix(t, livePlanText)
	f.out("ci-state", "running\n")
	f.out("ci-log", "log 1\n")
	f.out("./status.sh", "# Status\n")
	f.l.Load("p")
	testwait.Until(t, "the baseline ran", 5*time.Second, func() bool { return f.ran("ci-state") == 1 })
	testwait.Until(t, "status.md rendered", 5*time.Second, func() bool { return f.file("status.md") == "# Status\n" })
	if n := f.notices(); len(n) != 0 {
		t.Fatalf("the baseline told %v", n)
	}
	f.out("ci-state", "green\n")
	r := f.poke("step-1")
	if !r.Changed || r.By != "you" || r.Trigger != "poke" {
		t.Errorf("the run: %+v", r)
	}
	ns := f.notices()
	if len(ns) != 1 || !ns[0].Wake || ns[0].Step != "1" || ns[0].To != ToSession {
		t.Fatalf("notices %+v", ns)
	}
	text := ns[0].Text()
	for _, want := range []string{"[dun] Ship it step 1: watch changed by dun", "on change: when it is green, unblock this step", "green"} {
		if !strings.Contains(text, want) {
			t.Errorf("the notice lacks %q:\n%s", want, text)
		}
	}
	testwait.Until(t, "ci.md rendered on the watch", 5*time.Second, func() bool { return f.file("ci.md") == "log 1\n" })
	f.poke("step-1")
	if n := f.notices(); len(n) != 1 {
		t.Errorf("the same output told again: %v", n)
	}
	runs, err := f.l.Runs("p", "step-1")
	if err != nil || len(runs) != 3 || runs[0].N != 3 || !runs[1].Changed || runs[2].Changed {
		t.Errorf("history %+v %v", runs, err)
	}
	if out, _ := f.l.RunOutput("p", "step-1", 2); string(out) != "green\n" {
		t.Errorf("run 2's output %q", out)
	}
	it, err := f.l.Item("p", "step-1")
	if err != nil || it.Mode != "watch" || it.Every != "5m" || it.Checked == "" || it.Changed == "" || it.Next == "" || it.Last == nil || it.Last.N != 3 {
		t.Errorf("item %+v %v", it, err)
	}
}

// A scripted artifact renders on plan change, keeps stdout only, and a
// hand edit of its file is flagged and overwritten by the next render;
// plan.mmd is written on each change.
func TestLive_ScriptedAndDerived(t *testing.T) {
	f := newLiveFix(t, livePlanText)
	f.out("ci-state", "running\n")
	f.mu.Lock()
	f.outs["./status.sh"] = ExecResult{Output: "noise\n# Status\n", Streams: true, Stdout: "# Status\n", Stderr: "noise\n"}
	f.mu.Unlock()
	f.l.Load("p")
	testwait.Until(t, "status.md rendered", 5*time.Second, func() bool { return f.file("status.md") == "# Status\n" })
	testwait.Until(t, "plan.mmd written", 5*time.Second, func() bool { return strings.Contains(f.file("plan.mmd"), "flowchart TD") })
	mmd := f.file("plan.mmd")
	for _, want := range []string{`s1["1 · wait for CI"]:::something`, `s2["2 · write it up"]:::something`, "s1 --> s2", "classDef you"} {
		if !strings.Contains(mmd, want) {
			t.Errorf("plan.mmd lacks %q:\n%s", want, mmd)
		}
	}
	// The load can start a second render (plan.mmd's write is no plan
	// change, but the load's own sync may be); a render still running when
	// the hand edit lands would write over it and record its own version.
	testwait.Until(t, "no render running", 5*time.Second, func() bool {
		it, _ := f.l.Item("p", "status.md")
		return !it.Running
	})
	if err := os.WriteFile(filepath.Join(f.dir, "status.md"), []byte("by hand\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if it, _ := f.l.Item("p", "status.md"); !it.HandEdited || it.Mode != "scripted" || it.Format != "markdown" || it.Script != "status.sh" {
		t.Errorf("a hand edit: %+v", it)
	}
	if err := f.l.WriteRaw("p", "status.md", "x", "", "you"); err == nil || !strings.Contains(err.Error(), "scripted") {
		t.Errorf("a scripted artifact is not edited as a file: %v", err)
	}
	before := f.ran("./status.sh")
	f.setText(strings.Replace(livePlanText, "## 1 [!] wait for CI\nblocked by: CI · reason: the build runs", "## 1 [!] wait for CI\nblocked by: you · reason: the build runs\nask: is it green?", 1))
	f.l.Sync("p")
	testwait.Until(t, "rendered again on the plan's change", 5*time.Second, func() bool { return f.ran("./status.sh") > before && f.file("status.md") == "# Status\n" })
	testwait.Until(t, "plan.mmd again", 5*time.Second, func() bool { return strings.Contains(f.file("plan.mmd"), `s1["1 · wait for CI"]:::you`) })
	testwait.Until(t, "plan.mmd's second render kept", 5*time.Second, func() bool { r, _ := f.l.Runs("p", "plan.mmd"); return len(r) == 2 })
	if r, _ := f.l.Runs("p", "status.md"); len(r) == 0 || r[0].Stderr != "noise" {
		t.Errorf("the stderr tail: %+v", r)
	}
}

// A render costs no turns: a derived and a scripted artifact write their
// file and their history, on load and on a plan change, and tell nobody.
// A turn is woken by a notice (Wake: TestLive_WatchWakesOnChange shows a
// watch's change doing exactly that), so telling nothing is the proof.
func TestLive_RendersStartNoTurn(t *testing.T) {
	f := newLiveFix(t, "# Plan: x\nartifact: status.md · render: ./status.sh · on: plan change\n\n## 1 [ ] write it\nartifact: notes.md\ndone when: it reads well\n")
	f.out("./status.sh", "# Status\n")
	f.l.Load("p")
	testwait.Until(t, "status.md rendered", 5*time.Second, func() bool { return f.file("status.md") == "# Status\n" })
	testwait.Until(t, "plan.mmd written", 5*time.Second, func() bool { return strings.Contains(f.file("plan.mmd"), "flowchart TD") })
	if n := f.notices(); len(n) != 0 {
		t.Errorf("the load's renders told: %+v", n)
	}
	before := f.ran("./status.sh")
	f.l.Sync("p")
	testwait.Until(t, "the plan change rendered again", 5*time.Second, func() bool { return f.ran("./status.sh") > before })
	if n := f.notices(); len(n) != 0 {
		t.Errorf("the plan change's renders told: %+v", n)
	}
	if r, _ := f.l.Runs("p", "plan.mmd"); len(r) == 0 {
		t.Error("the derived artifact kept no run")
	}
}

// A raw artifact: the person's edit is kept as theirs and told to the
// owner (waking it: the step is open); an edit from an older version is a
// conflict; the owner's own edit is seen and kept as the owner's.
func TestLive_RawEdits(t *testing.T) {
	f := newLiveFix(t, livePlanText)
	f.out("ci-state", "x")
	f.out("./status.sh", "x")
	f.out("ci-log", "x")
	f.l.Load("p")
	if err := os.WriteFile(filepath.Join(f.dir, "notes.md"), []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	it, _ := f.l.Item("p", "notes.md")
	if it.Mode != "raw" || it.Version == "" {
		t.Fatalf("raw: %+v", it)
	}
	if err := f.l.WriteRaw("p", "notes.md", "draft, edited\n", it.Version, "you"); err != nil {
		t.Fatal(err)
	}
	if err := f.l.WriteRaw("p", "notes.md", "late\n", it.Version, "you"); err != ErrConflict {
		t.Errorf("an edit from an older version: %v", err)
	}
	var edit *Notice
	for _, n := range f.notices() {
		if strings.Contains(n.Event, "notes.md edited") {
			edit = &n
		}
	}
	if edit == nil || !edit.Wake || edit.By != "you" || edit.Step != "2" || !strings.Contains(edit.Text(), "+ draft, edited") {
		t.Fatalf("the owner told: %+v", edit)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "notes.md"), []byte("the owner's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runs, _ := f.l.Runs("p", "notes.md")
	if len(runs) != 3 || runs[0].By != "owner" || runs[1].By != "you" || runs[2].By != "owner" || runs[0].Kind != "edit" {
		t.Errorf("history: %+v", runs)
	}
	if _, err := f.l.Poke(context.Background(), "p", "notes.md", true); err == nil {
		t.Error("a raw artifact runs nothing")
	}
}

// Failures back off: a failing render is not run again by a plan change
// within its wait, a poke runs it anyway; pause stops the triggers and
// resume starts again.
func TestLive_BackoffAndPause(t *testing.T) {
	if Backoff(time.Minute, 0) != time.Minute || Backoff(time.Minute, 1) != time.Minute || Backoff(time.Minute, 2) != 2*time.Minute ||
		Backoff(time.Minute, 3) != 4*time.Minute || Backoff(time.Minute, 50) != 6*time.Hour || Backoff(12*time.Hour, 9) != 12*time.Hour {
		t.Errorf("Backoff: %v %v %v", Backoff(time.Minute, 2), Backoff(time.Minute, 50), Backoff(12*time.Hour, 9))
	}
	f := newLiveFix(t, "# Plan: x\nartifact: a.md · render: broken · on: plan change\n\n## 1 [ ] a\ndone when: it is\n")
	f.l.Load("p")
	testwait.Until(t, "the first run", 5*time.Second, func() bool { return f.ran("broken") == 1 })
	if r := f.poke("a.md"); r.OK() || r.Error != "exited 127" || r.Stderr != "not found: broken" {
		t.Errorf("a failed run: %+v", r)
	}
	f.l.Sync("p")
	testwait.Never(t, "a plan change runs it while it backs off", 200*time.Millisecond, func() bool { return f.ran("broken") > 2 })
	if it, _ := f.l.Item("p", "a.md"); it.Fails != 2 {
		t.Errorf("fails %d", it.Fails)
	}
	if err := f.l.Pause("p", "a.md", true); err != nil {
		t.Fatal(err)
	}
	f.out("broken", "fixed")
	if it, _ := f.l.Item("p", "a.md"); !it.Paused || it.Fails != 2 {
		t.Errorf("paused: %+v", it)
	}
	// A poke runs an item that is paused and backing off, and its pass
	// clears the fails: what follows is stopped by the pause alone, not by
	// the backoff above it.
	if r := f.poke("a.md"); !r.OK() {
		t.Errorf("the poke while paused: %+v", r)
	}
	if it, _ := f.l.Item("p", "a.md"); it.Fails != 0 {
		t.Errorf("the poke's pass left the fails: %+v", it)
	}
	// While it is paused a plan change renders nothing: the command is not
	// run and the file as it stands is left alone.
	if err := os.WriteFile(filepath.Join(f.dir, "a.md"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := f.ran("broken")
	f.l.Sync("p")
	testwait.Never(t, "a plan change renders a paused artifact", 500*time.Millisecond, func() bool { return f.ran("broken") > before })
	if b := f.file("a.md"); b != "old\n" {
		t.Errorf("the paused file: %q", b)
	}
	if err := f.l.Pause("p", "a.md", false); err != nil {
		t.Fatal(err)
	}
	f.l.Sync("p")
	testwait.Until(t, "resumed, it renders", 5*time.Second, func() bool { return f.file("a.md") == "fixed" })
}

// A script in a file is edited as the file; an inline one as the field,
// through the host. Each edit is in the history as the person's, and the
// item runs again.
func TestLive_EditScript(t *testing.T) {
	f := newLiveFix(t, livePlanText)
	f.out("ci-state", "x")
	f.out("ci-log", "x")
	if err := os.WriteFile(filepath.Join(f.folder, "status.sh"), []byte("#!/bin/sh\necho one\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.out("./status.sh", "one\n")
	f.l.Load("p")
	s, err := f.l.Script("p", "status.md")
	if err != nil || s.File != "status.sh" || s.Text != "#!/bin/sh\necho one\n" || s.Field != planfile.MetaRender {
		t.Fatalf("script %+v %v", s, err)
	}
	if err := f.l.EditScript(context.Background(), "p", "status.md", "#!/bin/sh\necho two\n", "you"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.folder, "status.sh")); string(b) != "#!/bin/sh\necho two\n" {
		t.Errorf("the file: %q", b)
	}
	if info, _ := os.Stat(filepath.Join(f.folder, "status.sh")); info.Mode().Perm() != 0o755 {
		t.Errorf("its mode: %v", info.Mode())
	}
	runs, _ := f.l.Runs("p", "status.md")
	found := false
	for _, r := range runs {
		found = found || r.Kind == "script" && r.By == "you"
	}
	if !found {
		t.Errorf("the edit is not in the history: %+v", runs)
	}
	f.out("ci-state 2", "y")
	if err := f.l.EditScript(context.Background(), "p", "step-1", "ci-state 2", "you"); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the new command ran", 5*time.Second, func() bool { return f.ran("ci-state 2") >= 1 })
	f.mu.Lock()
	fields := strings.Join(f.fields, "; ")
	f.mu.Unlock()
	if fields != "step-1 watch=ci-state 2 by you" {
		t.Errorf("the field edits: %s", fields)
	}
	// A new command is a new baseline: nothing is told.
	for _, n := range f.notices() {
		if n.Event == "watch changed" {
			t.Errorf("a new command's first run told: %+v", n)
		}
	}
	if _, err := f.l.Script("p", "notes.md"); err == nil {
		t.Error("a raw artifact has no script")
	}
}

// The runs kept are the last Keep.
func TestLive_KeepsTheLastRuns(t *testing.T) {
	f := newLiveFix(t, "# Plan: x\nwatch: tick · every: 1h\n\n## 1 [ ] a\ndone when: it is\n")
	f.l.H.Keep = 3
	f.out("tick", "same")
	for range 5 {
		f.poke("watch-1")
	}
	runs, _ := f.l.Runs("p", "watch-1")
	if len(runs) != 3 || runs[0].N != 5 && runs[0].N != 6 {
		t.Errorf("kept %+v", runs)
	}
}

func TestShellRunner_Streams(t *testing.T) {
	dir := t.TempDir()
	r := ShellRunner(dir).Run(context.Background(), "echo out; echo err >&2; pwd >&2; exit 3")
	if !r.Streams || r.Stdout != "out\n" || !strings.HasPrefix(r.Stderr, "err\n") || !strings.Contains(r.Stderr, dir) || r.Code != 3 || !r.Failed {
		t.Errorf("%+v", r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if r := ShellRunner(dir).Run(ctx, "exec sleep 30"); !r.Failed || r.Code != -1 {
		t.Errorf("killed: %+v", r)
	}
}

func TestPlanMermaid_Classes(t *testing.T) {
	g, _ := planfile.Parse(`# Plan: x

## 1 [x] one
done when: it is
account: it was

## 2 [!] two "quoted" <b>
blocked by: alice · reason: her review
done when: it is

## 3 [ ] three
needs: 1, 2
done when: it is

## 4 [ ] four
needs: 1
done when: it is

## 5 [-] five
reason: not needed
done when: it is
`)
	m := PlanMermaid(g)
	for _, want := range []string{
		`s1["1 · one"]:::done`, `s2["2 · two #quot;quoted#quot; #lt;b#gt;"]:::someone`, `s3["3 · three"]:::something`,
		`s4["4 · four"]:::agent`, `s5["5 · five"]:::dropped`, "s1 --> s3", "s2 --> s3", "s1 --> s4",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("lacks %q:\n%s", want, m)
		}
	}
	for by, want := range map[string]string{"you": WaitYou, "Bob": WaitSomeone, "CI": WaitSomething, "step 2": WaitSomething, "the deploy": WaitSomething} {
		n := &taskgraph.Node{ID: "1", Status: taskgraph.Blocked}
		planfile.SetMeta(n, planfile.MetaBlockedBy, by)
		if got := WaitClass(&taskgraph.Graph{Nodes: []*taskgraph.Node{n}}, n); got != want {
			t.Errorf("blocked by %q: %s, want %s", by, got, want)
		}
	}
}
