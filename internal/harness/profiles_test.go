package harness

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// harness is a root with a persistent shell and a session file.
func harness(t *testing.T, opts ...func(*Config)) (*Harness, string) {
	t.Helper()
	testHome(t)
	testUserHome(t)
	ws := t.TempDir()
	sess := filepath.Join(t.TempDir(), "sess-"+strings.ReplaceAll(t.Name(), "/", "_")+".jsonl")
	cfg := Config{Workspace: ws, SessionFile: sess, Client: &scriptRunner{},
		Exec: &HostShell{Dir: ws}, NonInteractive: true}
	for _, o := range opts {
		o(&cfg)
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h, ws
}

// call is one control-socket call with token.
func ctlCall(t *testing.T, h *Harness, token, method string, params map[string]any) (string, string) {
	t.Helper()
	raw, _ := json.Marshal(params)
	rep, err := ctl.Call(context.Background(), h.control.sock, ctl.Request{Method: method, Token: token, Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Error != nil {
		return "", rep.Error.Message
	}
	var tx ctl.Text
	_ = json.Unmarshal(rep.Result, &tx)
	return tx.Text, ""
}

func Test_ToolsAndPrompt(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
	if got := strings.Join(h.ToolNames(), ","); got != "bash,read,signal_state,write" {
		t.Fatalf("tools: %s", got)
	}
	// None of the default servers starts on its own, and none is listed in
	// the prompt (mcpctl.go).
	for _, s := range h.specs {
		if s.Autostart {
			t.Errorf("server: %s autostart %v", s.ID, s.Autostart)
		}
	}
	if strings.Contains(h.Session.System, "MCP servers") {
		t.Errorf("an MCP section with no server on:\n%s", h.Session.System)
	}
	sys := h.Session.System
	if sys != systemHead+flowAlone+systemTail+execDirRule("bash", h.cfg.Exec)+systemClip+systemAlone || !strings.Contains(sys, "Each bash starts in the project dir "+ws) ||
		!strings.Contains(sys, "read reads the rest") || strings.Contains(sys, "file_read") {
		t.Errorf("prompt:\n%s", sys)
	}
	if execInlineMax != 20000 {
		t.Errorf("systemClip says 20000; execInlineMax is %d", execInlineMax)
	}
	// dunctl recap is named up front, not only in a reactive note
	// (i_1m99g3s3m9qw91121yv5f0, improvement 1, 2026-12-07), with the cap the
	// socket enforces (recapctl.go), so a summary is not written only to be
	// refused.
	if !strings.Contains(sys, "`dunctl recap`") || !strings.Contains(sys, "under 8000 characters") {
		t.Errorf("no dunctl recap clause:\n%s", sys)
	}
	if recapSummaryMax != 8000 {
		t.Errorf("systemClip says 8000; recapSummaryMax is %d", recapSummaryMax)
	}
	// The plan file, made at start with the header.
	b, err := os.ReadFile(h.planPath())
	if rest, _, _ := planfile.SplitContents(string(b)); err != nil || !strings.HasPrefix(string(b), planfile.ContentsOpen) || !strings.HasPrefix(rest, planfile.Header) {
		t.Errorf("plan file: %v\n%s", err, b)
	}
	// Out of the workspace, in the session's directory; $DUN_PLAN in bash,
	// and as read's path.
	if want := filepath.Join(plansvc.DunSessionDir("", h.SessionID()), "plan.md"); h.planPath() != want {
		t.Errorf("plan path %s, want %s", h.planPath(), want)
	}
	if _, err := os.Stat(filepath.Join(ws, ".dun")); err == nil {
		t.Error("dun wrote .dun/ into the workspace")
	}
	if out := fileCall(t, h, "bash", map[string]any{"command": `echo "plan=$DUN_PLAN"`}); !strings.Contains(out, "plan="+h.planPath()) {
		t.Errorf("DUN_PLAN: %s", out)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": "$DUN_PLAN"}); !strings.Contains(out, "# Plan:") {
		t.Errorf("read $DUN_PLAN: %s", out)
	}
	// bash runs as exec, read as file_read.
	if out := fileCall(t, h, "bash", map[string]any{"command": "echo hi > a.txt && cat a.txt"}); !strings.Contains(out, "hi") {
		t.Errorf("bash: %s", out)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": "a.txt"}); !strings.Contains(out, "hi") {
		t.Errorf("read: %s", out)
	}
	if out := fileCall(t, h, "jobs", map[string]any{"command": "true"}); !strings.Contains(out, `no tool "jobs"`) {
		t.Errorf("a dun tool by its own name: %s", out)
	}
}

func Test_WriteModes(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
	if out := fileCall(t, h, "write", map[string]any{"path": "d/f.txt", "content": "one two two\n"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("create: %s", out)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": "d/f.txt", "old": "two", "new": "2"}); !strings.Contains(out, "appears 2 times") {
		t.Errorf("ambiguous old: %s", out)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": "d/f.txt", "old": "one", "new": "1"}); strings.HasPrefix(out, "ERROR") {
		t.Errorf("edit: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "d/f.txt")); string(b) != "1 two two\n" {
		t.Errorf("after edit: %q", b)
	}
	md := "# Doc\n\n## Setup steps\n\nold body\n\n## Other\n\nkeep\n"
	fileCall(t, h, "write", map[string]any{"path": "r.md", "content": md})
	if out := fileCall(t, h, "write", map[string]any{"path": "r.md", "section": "setup-steps", "content": "new body"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("section: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "r.md")); string(b) != "# Doc\n\n## Setup steps\nnew body\n\n## Other\n\nkeep\n" {
		t.Errorf("after section: %q", b)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": "r.md", "section": "nope", "content": "x"}); !strings.Contains(out, `no section "nope"`) {
		t.Errorf("missing section: %s", out)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": "r.md"}); !strings.Contains(out, "{path, content}") {
		t.Errorf("no form: %s", out)
	}
}

// The plan through the file: planDo, write (validated, refused whole)
// and through bash (reverted, with a notice).
func Test_PlanWrites(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	tok := h.control.token
	out, msg := planDo(t, h, "plan.add", map[string]any{"title": "build", "effort": "high", "done_when": "go build passes", "body": "see main.go"})
	if msg != "" || h.currentPlan().Get("1") == nil {
		t.Fatalf("add: %q %q", out, msg)
	}
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "x", "needs": []string{"9"}, "done_when": "y"}); !strings.Contains(msg, "no step 9") {
		t.Errorf("bad need: %q", msg)
	}
	if out, msg := planDo(t, h, "plan.start", map[string]any{"id": "1"}); msg != "" || h.currentPlan().Get("1").Status != taskgraph.Doing {
		t.Errorf("start: %q %q", out, msg)
	}
	// The model's own start: no longer a step dun gave it, so no owner line
	// (owner: parent is auto-advance's; advance.go startByModel).
	if out, _ := ctlCall(t, h, tok, "plan.show", map[string]any{"id": "1"}); !strings.Contains(out, "## 1 [>] build\neffort: high\ndone when: go build passes\n\nsee main.go") {
		t.Errorf("show 1: %q", out)
	}
	rel := h.planPath()
	before, _ := os.ReadFile(h.planPath())
	// write: a deletion is refused, the file unchanged.
	if out := fileCall(t, h, "write", map[string]any{"path": rel, "content": "# Plan: x\n"}); !strings.Contains(out, "step 1 is gone") {
		t.Errorf("write deleting a step: %s", out)
	}
	if after, _ := os.ReadFile(h.planPath()); string(after) != string(before) {
		t.Error("a refused write changed the file")
	}
	// write by section: a close with its account is the close (the verbs
	// make it once the rest of the edit is kept).
	if out := fileCall(t, h, "write", map[string]any{"path": rel, "section": "1", "content": "## 1 [x] build\ndone when: go build passes\naccount: it built\n"}); strings.HasPrefix(out, "ERROR") || !strings.Contains(out, "[x] done") {
		t.Errorf("section close: %s", out)
	}
	if s := h.currentPlan().Get("1"); s == nil || s.Status != taskgraph.Done || s.Account != "it built" {
		t.Errorf("step 1: %+v", s)
	}
	// bash around write: an invalid change is put back, with a notice.
	valid, _ := os.ReadFile(h.planPath())
	out = fileCall(t, h, "bash", map[string]any{"command": "printf '\\n## 1 [ ] again\\n' >> " + rel})
	if !strings.Contains(out, "is not valid, so it was put back") || !strings.Contains(out, "step 1 id is used twice") {
		t.Errorf("bypass: %s", out)
	}
	if after, _ := os.ReadFile(h.planPath()); string(after) != string(valid) {
		t.Errorf("not reverted:\n%s", after)
	}
	// A valid bash edit is the plan.
	fileCall(t, h, "bash", map[string]any{"command": "printf '\\n## 2 [ ] test\\ndone when: go test passes\\n' >> " + rel})
	if h.currentPlan().Get("2") == nil {
		t.Error("a valid bash edit was not taken")
	}
}

// The socket: 0600, the env bash gets, a wrong token, a child's token on a
// parent's operation, and a child's ask.
func Test_SocketSecurity(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	st, err := os.Stat(h.control.sock)
	if err != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket %s: %v %v", h.control.sock, st, err)
	}
	if !strings.HasPrefix(h.control.sock, IsoTmpDir(h.cfg.SessionFile)) {
		t.Errorf("socket not in the isolation tmp: %s", h.control.sock)
	}
	// HostShell: bash sees the socket and the token, and dunctl is first on
	// PATH, in a dir that holds nothing else (dun itself is not there).
	out := fileCall(t, h, "bash", map[string]any{"command": `test -S "$DUN_CTL" && echo sock; echo "s=$DUN_SESSION t=${#DUN_SESSION_TOKEN}"; ` +
		`d=$(dirname "$(command -v dunctl)"); [ "${PATH%%:*}" = "$d" ] && echo first; echo "ls=$(ls -A "$d" | tr '\n' ,)"`})
	if !strings.Contains(out, "sock") || !strings.Contains(out, "s="+h.SessionID()+" t=64") || !strings.Contains(out, "first") ||
		!strings.Contains(out, "ls=dunctl,\n") {
		t.Errorf("bash env: %s", out)
	}
	if _, msg := ctlCall(t, h, ctl.NewToken(), "plan.show", nil); !strings.Contains(msg, "not allowed") {
		t.Errorf("wrong token: %q", msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "ask", map[string]any{"question": "q"}); !strings.Contains(msg, "non-interactive") {
		t.Errorf("ask from a non-interactive root: %q", msg)
	}
	// An in-process child (a discussion's, an artifact chat's): its own
	// token on the parent's socket, the child tools and prompt.
	sa, err := h.spawnAgentFor(context.Background(), "child work", "", "", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	if child == nil || child.control.token == "" || child.control.token == h.control.token || child.control.sock != h.control.sock {
		t.Fatalf("child token/sock: %+v", child)
	}
	if got := strings.Join(child.ToolNames(), ","); got != "bash,read,signal_state,write" || !strings.HasPrefix(child.Session.System, systemChild) {
		t.Errorf("child tools %s, prompt %q", got, child.Session.System)
	}
	for _, m := range []string{"plan.show", "plan.go", "agent.run", "agent.stop"} {
		if _, msg := ctlCall(t, h, child.control.token, m, map[string]any{"id": "1", "step": "1", "title": "x", "done_when": "y", "account": "z", "message": "m"}); !strings.Contains(msg, "not allowed") {
			t.Errorf("child token on %s: %q", m, msg)
		}
	}
	if out, msg := ctlCall(t, h, child.control.token, "ask", map[string]any{"question": "which db?"}); msg != "" || !strings.Contains(out, "End your turn") {
		t.Errorf("child ask: %q %q", out, msg)
	}
	out, _ = ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"child": "1"})
	if !strings.Contains(out, "Dismissed agent #1") {
		t.Errorf("stop: %q", out)
	}
	if _, msg := ctlCall(t, h, child.control.token, "ask", map[string]any{"question": "q"}); !strings.Contains(msg, "not allowed") {
		t.Errorf("a stopped child's token still works: %q", msg)
	}
}

// A step's child (6d): a session dund starts; the owner line names it; its
// report arrives as a notice and is saved; the step is not closed by it.
func Test_StepChildReport(t *testing.T) {
	parallel(t)
	h, _, link := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	planDo(t, h, "plan.add", map[string]any{"title": "child work", "effort": "low", "agent": "sub", "done_when": "it says ok", "report": "the word it said"})
	out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"})
	if msg != "" || !strings.Contains(out, "Started child site:kid1 (kid1) on step 1") {
		t.Fatalf("agent run: %q %q", out, msg)
	}
	// The store (<session>.plan.json) has the owner, and the file shows it.
	if b, _ := os.ReadFile(h.planPath()); h.currentPlan().Get("1").Owner != "child kid1" || !strings.Contains(string(b), "owner: child kid1") {
		t.Errorf("owner line:\n%s", b)
	}
	if b, _ := os.ReadFile(PlanFile(h.cfg.SessionFile)); !strings.Contains(string(b), `"owner": "child kid1"`) {
		t.Errorf("plan.json:\n%s", b)
	}
	if sp := link.got(); len(sp) != 1 || !strings.Contains(sp[0].Brief, "## 1 [>] child work") || !strings.Contains(sp[0].Brief, "\nReport back: the word it said") {
		t.Errorf("brief: %+v", sp)
	}
	reportStep(t, h, "1", "ok", &proto.StepRun{Rounds: 1})
	queued := queuedText(h)
	if !strings.Contains(queued, "step 1: child site:kid1 (kid1) done after") ||
		!strings.Contains(queued, "done when: it says ok") || !strings.Contains(queued, "[x] with account: on step 1 in $DUN_PLAN") {
		t.Errorf("notices:\n%s", queued)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Doing {
		t.Errorf("a report closed the step: %+v", s)
	}
	// The whole report is saved, the step's result names it, the notice
	// gives the path.
	rel := h.reportPath("1")
	if b, err := os.ReadFile(rel); err != nil || string(b) != "ok\n" {
		t.Errorf("report file %s: %q %v", rel, b, err)
	}
	if got := h.currentPlan().Get("1").Result; got != rel || !strings.Contains(queued, "The whole report: "+rel) {
		t.Errorf("result %q; notices:\n%s", got, queued)
	}
	if b, _ := os.ReadFile(h.planPath()); !strings.Contains(string(b), "result: "+rel) || !strings.Contains(string(b), "report: the word it said") {
		t.Errorf("plan file:\n%s", b)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); !strings.Contains(msg, "already has child site:kid1") {
		t.Errorf("second child on a step: %q", msg)
	}
	if out, _ = ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"step": "1"}); !strings.Contains(out, "dund ends it") {
		t.Errorf("stop: %q", out)
	}
}

func Test_EffortPerStep(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if w := h.requestEffort("xhigh"); w != "" {
		t.Errorf("no step: %q", w)
	}
	_ = h.planEdit(func(p *taskgraph.Graph) error {
		if _, err := planfile.Add(p, "a", "low-low", nil, "x", "", ""); err != nil {
			return err
		}
		return planfile.SetStatus(p, "1", "doing", "")
	})
	if w := h.requestEffort("xhigh"); w != "low" {
		t.Errorf("[>] low: %q", w)
	}
	h.noteResult(true)
	h.noteResult(false) // not in a row
	h.noteResult(true)
	if w := h.requestEffort("xhigh"); w != "low" {
		t.Errorf("not in a row: %q", w)
	}
	h.noteResult(true)
	// A step-up raises the thinking rung, not the level (USER 2026-12-07).
	if w := h.requestEffort("xhigh"); w != "low" || h.control.bump != 1 {
		t.Errorf("after 2 failed: %q, rung %d", w, h.control.bump)
	}
	for range 20 {
		h.noteResult(true)
	}
	if w := h.requestEffort("xhigh"); w != "low" || h.control.bump != maxThinkRungs {
		t.Errorf("ceiling: %q, rung %d", w, h.control.bump)
	}
	// A new step resets the step-up.
	_ = h.planEdit(func(p *taskgraph.Graph) error {
		if _, err := planfile.Add(p, "b", "high", nil, "y", "", ""); err != nil {
			return err
		}
		if err := planfile.SetStatus(p, "1", "done", "ok"); err != nil {
			return err
		}
		return planfile.SetStatus(p, "2", "doing", "")
	})
	if w := h.requestEffort("xhigh"); w != "high" {
		t.Errorf("new step: %q", w)
	}
	// The person's /effort in this session wins.
	h.effortHere.Store(true)
	if w := h.requestEffort("xhigh"); w != "" {
		t.Errorf("/effort set: %q", w)
	}
}

// A job handed off: pid, N.out, N.in, and its end as a notice.
func Test_Jobs(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	out := fileCall(t, h, "bash", map[string]any{"command": "read x; echo got $x", "timeout": 1, "stdin": true})
	dir := h.jobsDir()
	if !strings.Contains(out, "background job 1, pid ") || !strings.Contains(out, filepath.Join(dir, "1.out")) ||
		!strings.Contains(out, filepath.Join(dir, "1.in")) || strings.Contains(out, "jobs(") {
		t.Fatalf("handoff: %s", out)
	}
	if err := exec.Command("sh", "-c", "echo hello > "+filepath.Join(dir, "1.in")).Run(); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the job's answer", 0, func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, "1.out"))
		return strings.Contains(string(b), "got hello")
	})
	testwait.Until(t, "the job's end", 0, func() bool { return h.BackgroundRunning() == 0 })
	out = fileCall(t, h, "bash", map[string]any{"command": "true"})
	if !strings.Contains(out, "background job 1 succeeded") && !strings.Contains(out, "background job 1 ") {
		t.Errorf("end notice not lifted into the next result: %s", out)
	}
}

func Test_PromptFlowPerMode(t *testing.T) {
	parallel(t)
	alone, _ := harness(t)
	ask, _ := harness(t, func(c *Config) { c.NonInteractive = false })
	if s := alone.Session.System; !strings.Contains(s, flowAlone) || strings.Contains(s, "confirm the approach") {
		t.Errorf("non-interactive prompt:\n%s", s)
	}
	if s := ask.Session.System; !strings.Contains(s, flowAsk) || strings.Contains(s, "no one reads your messages") ||
		strings.Contains(s, "confirm the approach") || !strings.Contains(s, "Ask the user only before actions with external effects") {
		t.Errorf("interactive prompt:\n%s", s)
	}
	for _, s := range []string{alone.Session.System, ask.Session.System} {
		if strings.Contains(s, "more than a few steps") {
			t.Errorf("plan is not optional:\n%s", s)
		}
	}
	if strings.Contains(systemChild, "plan add") || strings.Contains(systemChild, "Work in order") {
		t.Errorf("child prompt tells the child to plan:\n%s", systemChild)
	}
}
