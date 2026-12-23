package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/project"
	"github.com/iodesystems/dun/internal/testwait"
)

// startIndexed starts a session whose code server is the fake poly-lsp in
// the given mode (fakeIndexReport; "" is an older build), and returns the
// harness, the fake's log, and the index reports dun made.
func startIndexed(t *testing.T, ws string, env ...string) (*Harness, string, chan string) {
	t.Helper()
	lsp, log := fakeBin(t, "poly-lsp-mcp", "poly-lsp", env...)
	msgs := make(chan string, 8)
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{}, SessionFile: testSessionFile(t, ws),
		Servers:       []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", ws}, Timeout: 20, Autostart: true}},
		OnServerIndex: func(id, msg string) { msgs <- msg },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h, log, msgs
}

func nextMsg(t *testing.T, msgs chan string) string {
	t.Helper()
	select {
	case m := <-msgs:
		return m
	case <-time.After(15 * time.Second):
		t.Fatal("no index report")
	}
	return ""
}

func codeState(h *Harness) ServerState {
	for _, st := range h.Servers() {
		if st.ID == mcpserver.ServerCode {
			return st
		}
	}
	return ServerState{}
}

// waitIndex waits for the code server's index to reach state.
func waitIndex(t *testing.T, h *Harness, state string) ServerState {
	t.Helper()
	var st ServerState
	if !testwait.Within(15*time.Second, func() bool {
		st = codeState(h)
		return st.Index == state
	}) {
		t.Fatalf("index never %s: %+v", state, codeState(h))
	}
	return st
}

// argLines are the fake's "args" lines: one per spawn.
func argLines(log string) []string {
	var out []string
	for _, l := range fakeLog(log) {
		if a, ok := strings.CutPrefix(l, "args "); ok {
			out = append(out, a)
		}
	}
	return out
}

// An index out of its startup budget, mostly other checkouts: dun leaves
// them out, saves that for the project, restarts the server with --exclude,
// and says what it did and how to undo it. The next session starts with the
// exclude and fits.
func TestIndex_BudgetExcludesAndRetries(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	env := []string{fakeIndexEnv + "=budget", fakeIndexOKEnv + "=.claude/worktrees"}
	h, log, msgs := startIndexed(t, ws, env...)
	msg := nextMsg(t, msgs)
	for _, want := range []string{"the index did not fit its startup budget — 30000ms read 4,100 of 22,012 indexable files",
		".claude/worktrees/ — 21,557 files, 97% of the index, 48 other git checkouts",
		"restarting without it", "To undo: /lsp include .claude/worktrees."} {
		if !strings.Contains(msg, want) {
			t.Errorf("the report lacks %q:\n%s", want, msg)
		}
	}
	if m := nextMsg(t, msgs); m != "" {
		t.Errorf("a ready small index said something: %q", m)
	}
	st := waitIndex(t, h, IndexReady)
	if len(st.Exclude) != 1 || st.Exclude[0] != ".claude/worktrees" || st.IndexBudget != "" {
		t.Fatalf("excludes: %+v, budget %q", st.Exclude, st.IndexBudget)
	}
	args := argLines(log)
	if len(args) != 2 || strings.Contains(args[0], "--exclude") || !strings.HasSuffix(args[1], "--exclude .claude/worktrees") {
		t.Fatalf("spawns: %q", args)
	}
	p := project.Resolve(ws)
	b, err := os.ReadFile(filepath.Join(p.WriteDir(), project.LocalServersFile))
	if err != nil || !strings.Contains(string(b), `"exclude"`) {
		t.Fatalf("not saved for the project: %s %v", b, err)
	}
	h.Close()

	// A later session: the saved exclude is on the first spawn.
	h2, log2, msgs2 := startIndexed(t, ws, env...)
	if m := nextMsg(t, msgs2); m != "" {
		t.Errorf("the later session reported %q", m)
	}
	waitIndex(t, h2, IndexReady)
	// The start must end (its tools listed) before the include: a restart
	// under a start still in flight stops the server and is skipped as
	// "already starting", leaving it down until that start times out.
	h2.WaitServers(context.Background())
	if args := argLines(log2); len(args) != 1 || !strings.HasSuffix(args[0], "--exclude .claude/worktrees") {
		t.Fatalf("later spawn: %q", args)
	}

	// The undo: include takes it back and restarts without it.
	path, changed, err := h2.SetIndexExclude(context.Background(), mcpserver.ServerCode, ".claude/worktrees/", false)
	if err != nil || !changed || path == "" {
		t.Fatalf("include: %q %v %v", path, changed, err)
	}
	if ex := h2.IndexExcludes(mcpserver.ServerCode); len(ex) != 0 {
		t.Fatalf("still excluded: %v", ex)
	}
	waitIndex(t, h2, IndexFailed) // the restart without the exclude; the spawn is logged by then
	if args := argLines(log2); len(args) != 2 || strings.Contains(args[1], "--exclude") {
		t.Fatalf("after include: %q", args)
	}
}

// An index out of budget with nothing obvious to leave out: dun changes
// nothing — it never raises the budget on its own (2026-11-09) — and says
// what the person can do. The person's /lsp budget is passed on.
func TestIndex_BudgetNeverRaised(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	env := []string{fakeIndexEnv + "=budget-plain", fakeIndexOKEnv + "=budget=48000ms"}
	h, log, msgs := startIndexed(t, ws, env...)
	msg := nextMsg(t, msgs)
	for _, want := range []string{"30000ms read 90,000 of 120,000 indexable files. No directory is an obvious one to leave out, so dun changed nothing",
		"src/", "docs/", "remedy: get under budget", "/lsp exclude <dir>, /lsp include <dir>, or /lsp budget <Nms|Nops>",
		"dun does not raise it"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the report lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "raised") {
		t.Errorf("the report says dun raised something:\n%s", msg)
	}
	st := waitIndex(t, h, IndexFailed)
	if st.IndexBudget != "" || len(st.Exclude) != 0 {
		t.Fatalf("dun changed the index settings: %+v", st)
	}
	// The report is made after dun decided (afterIndex): a restart, had it
	// chosen one, would be on its way, and it chose none.
	if args := argLines(log); len(args) != 1 || strings.Contains(args[0], "--index-budget") {
		t.Fatalf("spawns: %q", args)
	}
	if b, err := os.ReadFile(filepath.Join(project.Resolve(ws).WriteDir(), project.LocalServersFile)); err == nil && strings.Contains(string(b), "index_budget") {
		t.Fatalf("a budget was saved for the project: %s", b)
	}

	// The person's budget: saved, and the server restarts with it.
	if _, _, err := h.SetIndexBudget(context.Background(), mcpserver.ServerCode, "soon"); err == nil {
		t.Error("a budget that is not one was taken")
	}
	if _, changed, err := h.SetIndexBudget(context.Background(), mcpserver.ServerCode, "48000ms"); err != nil || !changed {
		t.Fatalf("budget 48000ms: %v %v", changed, err)
	}
	waitIndex(t, h, IndexReady)
	if args := argLines(log); len(args) != 2 || !strings.HasSuffix(args[1], "--index-budget 48000ms") {
		t.Fatalf("after /lsp budget: %q", args)
	}
	if _, changed, err := h.SetIndexBudget(context.Background(), mcpserver.ServerCode, "default"); err != nil || !changed {
		t.Fatalf("budget default: %v %v", changed, err)
	}
	if b := h.IndexBudget(mcpserver.ServerCode); b != "" {
		t.Fatalf("budget still %q", b)
	}
}

// The retry is made once: a second failure is reported, not retried.
func TestIndex_RetryFailsReports(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	h, log, msgs := startIndexed(t, ws, fakeIndexEnv+"=budget")
	if m := nextMsg(t, msgs); !strings.Contains(m, "dun left out") {
		t.Fatalf("first report: %s", m)
	}
	m := nextMsg(t, msgs)
	for _, want := range []string{"did not fit its startup budget", "again, after dun's change (excluded: .claude/worktrees)",
		"remedy: get under budget", "/lsp exclude <dir>, /lsp include <dir>, /lsp budget <Nms|Nops|default>"} {
		if !strings.Contains(m, want) {
			t.Errorf("second report lacks %q:\n%s", want, m)
		}
	}
	waitIndex(t, h, IndexFailed)
	// The second report is made after dun decided not to retry again.
	if n := len(argLines(log)); n != 2 {
		t.Fatalf("%d spawns, want 2", n)
	}
}

// The interim build (a file cap, no budget): the same excludes, and no
// --index-budget even when the project has one; with nothing obvious, dun
// changes nothing and says why, with the post-mortem and the remedy.
func TestIndex_InterimLimit(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	if _, err := mcpserver.UpdateLocalServer(ws, mcpserver.ServerCode, func(s *mcpserver.Spec) { s.IndexBudget = "48000ms" }); err != nil {
		t.Fatal(err)
	}
	h, log, msgs := startIndexed(t, ws, fakeIndexEnv+"=limit", fakeIndexOKEnv+"=.claude/worktrees")
	if m := nextMsg(t, msgs); !strings.Contains(m, "the index stopped at its limit — 22,012 indexable files, limit 10,000. dun left out") {
		t.Fatalf("report: %s", m)
	}
	waitIndex(t, h, IndexReady)
	for _, a := range argLines(log) {
		if strings.Contains(a, "--index-budget") {
			t.Fatalf("the interim build got --index-budget: %s", a)
		}
	}
	h.Close()

	testHome(t)
	ws = t.TempDir()
	h, log, msgs = startIndexed(t, ws, fakeIndexEnv+"=limit-plain")
	m := nextMsg(t, msgs)
	for _, want := range []string{"No directory is an obvious one", "src/", "docs/", "remedy:", "/lsp exclude <dir>"} {
		if !strings.Contains(m, want) {
			t.Errorf("report lacks %q:\n%s", want, m)
		}
	}
	st := waitIndex(t, h, IndexFailed)
	if len(st.Exclude) != 0 || st.IndexBudget != "" || !strings.Contains(st.IndexErr, "index limit") {
		t.Fatalf("%+v", st)
	}
	// The report is made after dun decided to change nothing.
	if n := len(argLines(log)); n != 1 {
		t.Fatalf("%d spawns, want 1", n)
	}
}

// A ready index with a checkout in it: one quiet line, with the command.
func TestIndex_NestedCheckoutWarning(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	_, _, msgs := startIndexed(t, ws, fakeIndexEnv+"=nested")
	m := nextMsg(t, msgs)
	if !strings.Contains(m, "the index holds .claude/worktrees/") || !strings.Contains(m, "To leave it out: /lsp exclude .claude/worktrees") ||
		strings.Contains(m, "\n") {
		t.Fatalf("warning: %q", m)
	}
}

// An older poly-lsp-mcp: no index state, and no --exclude even when the
// project has one saved (it would refuse the flag).
func TestIndex_OldBinary(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	if _, err := mcpserver.UpdateLocalServer(ws, mcpserver.ServerCode, func(s *mcpserver.Spec) { s.Exclude = []string{"vendor"} }); err != nil {
		t.Fatal(err)
	}
	lsp, log := fakeBin(t, "poly-lsp-mcp", "poly-lsp")
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{}, SessionFile: testSessionFile(t, ws),
		Servers: []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", ws}, Timeout: 20, Autostart: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.WaitServers(context.Background())
	st := codeState(h)
	if !st.Running || st.Index != "" {
		t.Fatalf("%+v", st)
	}
	if sup, _, err := IndexProtocol(lsp); sup.Protocol || sup.Budget || err != nil {
		t.Fatalf("an old build speaks the protocol? %+v %v", sup, err)
	}
	for _, l := range fakeLog(log) {
		if strings.Contains(l, "--exclude") {
			t.Fatalf("an old build got --exclude: %s", l)
		}
	}
}

// v0.5.3 lists --index-budget and --index-anyway under `mcp --help-all`
// only; an older build has no --help-all and its --help lists them.
func TestIndexProtocol_ReadsHelpAll(t *testing.T) {
	parallel(t)
	both := []string{fakeIndexEnv + "=budget", fakeAnywayEnv + "=1"}
	for name, c := range map[string]struct {
		env  []string
		want bool
	}{
		"only in --help-all":    {append([]string{fakeHelpAllEnv + "=1"}, both...), true},
		"older: --help only":    {append([]string{fakeNoHelpAllEnv + "=1"}, both...), true},
		"older, no index flags": {[]string{fakeNoHelpAllEnv + "=1"}, false},
	} {
		lsp, _ := fakeBin(t, "poly-lsp-mcp", "poly-lsp", c.env...)
		sup, _, err := IndexProtocol(lsp)
		if err != nil || sup.Budget != c.want || sup.Protocol != c.want || sup.Anyway != c.want {
			t.Errorf("%s: %+v %v", name, sup, err)
		}
	}
}

// While it builds, a running server says indexing.
func TestIndex_BuildingState(t *testing.T) {
	parallel(t)
	h := &Harness{}
	h.markIndexBuilding(mcpserver.ServerCode, true)
	var st ServerState
	h.srvMu.Lock()
	h.indexOf(mcpserver.ServerCode, &st)
	h.srvMu.Unlock()
	if st.Index != IndexBuilding {
		t.Fatalf("%+v", st)
	}
	h.markIndexBuilding(mcpserver.ServerCode, false)
	st = ServerState{}
	h.indexOf(mcpserver.ServerCode, &st)
	if st.Index != "" {
		t.Fatalf("%+v", st)
	}
}

func TestChooseExcludes(t *testing.T) {
	parallel(t)
	r := IndexReport{Files: 30000, Heaviest: []IndexDir{
		{Dir: "node_modules/", Files: 18000, Share: 0.6},
		{Dir: "src/", Files: 6000, Share: 0.2},
		{Dir: "third/", Files: 4000, Share: 0.1, NestedCheckouts: 1},
	}}
	got := chooseExcludes(r, 10000)
	if len(got) != 2 || got[0].Dir != "node_modules/" || got[1].Dir != "third/" {
		t.Fatalf("%+v", got)
	}
	// One is enough: the smallest set.
	if got := chooseExcludes(r, 15000); len(got) != 1 || got[0].Dir != "node_modules/" {
		t.Fatalf("%+v", got)
	}
	// Not enough even with all of them: none.
	if got := chooseExcludes(r, 2000); got != nil {
		t.Fatalf("%+v", got)
	}
	// A generated name under half the index is not obvious.
	r2 := IndexReport{Files: 20000, Heaviest: []IndexDir{{Dir: "build/", Files: 12000, Share: 0.4}}}
	if got := chooseExcludes(r2, 10000); got != nil {
		t.Fatalf("%+v", got)
	}
	for dir, want := range map[string]bool{"a/.claude/worktrees/": true, ".claude/worktrees/": true, "vendor/": true,
		"x/.venv/": true, "target/": true, ".git-rewrite/": true, ".github/": false, "src/": false, "pkg/build/": true} {
		if looksGenerated(dir) != want {
			t.Errorf("looksGenerated(%q) != %v", dir, want)
		}
	}
	if cleanExclude("../x") != "" || cleanExclude("/abs") != "" || cleanExclude("a/b/") != "a/b" {
		t.Error("cleanExclude")
	}
}

// A poly-lsp whose --daemon proxy keeps the hook is started as that proxy,
// with the project's options and the hook's env, for a workspace under
// $HOME, or anywhere for a build whose daemon admits any root; one without
// the marker, or an earlier daemon's workspace elsewhere (it would refuse
// it), is started in-process, as before.
func TestIndex_DaemonWhenTheHookIsKept(t *testing.T) {
	for _, c := range []struct{ marker, anyRoot, home, daemon bool }{
		{true, false, true, true}, {false, false, true, false}, {true, false, false, false}, {true, true, false, true}} {
		daemon := c.daemon
		testHome(t)
		ws := t.TempDir()
		testUserHome(t)
		if c.home {
			t.Setenv("HOME", filepath.Dir(ws))
		}
		env := []string{fakeIndexEnv + "=ready"}
		switch {
		case c.anyRoot:
			env = append(env, fakeDaemonEnv+"=anyroot")
		case c.marker:
			env = append(env, fakeDaemonEnv+"=1")
		}
		h, log, _ := startIndexed(t, ws, env...)
		waitIndex(t, h, IndexReady)
		args := argLines(log)
		if len(args) != 1 || strings.HasSuffix(args[0], " --daemon") != daemon {
			t.Errorf("%+v: spawns %q", c, args)
		}
		h.Close()
	}
}
