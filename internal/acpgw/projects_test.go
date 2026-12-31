package acpgw

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"
)

func TestSubprojectSection(t *testing.T) {
	t.Parallel()
	doc := "# Repo\n\nRules.\n\n## Subprojects\n\nIntro.\n\n### Startup\nMake a worktree goal/{slug}.\n\n#### Detail\nkept\n\n### Teardown\nRebase on main.\n```\n## Not a heading\n```\nAsk me.\n\n## Other\n### Startup\nnot this\n"
	if got := subprojectSection(doc, "startup"); got != "Make a worktree goal/{slug}.\n\n#### Detail\nkept" {
		t.Errorf("startup: %q", got)
	}
	if got := subprojectSection(doc, "teardown"); got != "Rebase on main.\n```\n## Not a heading\n```\nAsk me." {
		t.Errorf("teardown: %q", got)
	}
	if got := subprojectSection("## Subprojects\n### Teardown\nx\n", "startup"); got != "" {
		t.Errorf("no startup: %q", got)
	}
	if got := subprojectSection("### Startup\nloose\n", "startup"); got != "" {
		t.Errorf("outside the section: %q", got)
	}
	if got := subprojectSection("# Subprojects\n## Startup\nlevel one\n# Next\n", "startup"); got != "level one" {
		t.Errorf("other levels: %q", got)
	}
}

func TestSlugsAndTitles(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Fix the login redirect for SSO users. It loops.": "fix-login-redirect-sso-users",
		"Please add a dark mode":                          "add-dark-mode",
		"the a an":                                        "the-a-an",
		"日本語":                                             "goal",
		"Café menu: v2!":                                  "caf-menu-v2",
		"Don't break prod":                                "dont-break-prod",
		"supercalifragilisticexpialidocious-and-a-very-long-word-indeed": "supercalifragilisticexpialidocious-very",
	} {
		if got := slugOf(in); got != want {
			t.Errorf("slugOf(%q) = %q, want %q", in, got, want)
		}
		if !validSlug(slugOf(in)) {
			t.Errorf("slugOf(%q) is not valid", in)
		}
	}
	for s, ok := range map[string]bool{"fix-login": true, "v2.1_x": true, "-x": false, "x-": false, "a--b": false, "A": false, "a/b": false, "": false, "..": false} {
		if validSlug(s) != ok {
			t.Errorf("validSlug(%q) = %v", s, !ok)
		}
	}
	if got := titleOf("## Fix it\nmore"); got != "Fix it" {
		t.Errorf("title: %q", got)
	}
	if got := titleOf(strings.Repeat("word ", 30)); !strings.HasSuffix(got, "…") || len([]rune(got)) > 81 {
		t.Errorf("long title: %q", got)
	}
}

// projectsServer is a gateway with the fake agent and a home of its own,
// the user's home being a temporary folder too.
func projectsServer(t *testing.T) (*Server, *httptest.Server, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, hs := mcpServer(t, nil)
	return s, hs, home
}

func projectCall(t *testing.T, hs *httptest.Server, method, path string, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, hs.URL+path, r)
	req.Header.Set("Authorization", "Bearer tok")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func projectTree(t *testing.T, hs *httptest.Server) []*ProjectNode {
	t.Helper()
	code, b := projectCall(t, hs, "GET", "/projects", nil)
	if code != 200 {
		t.Fatalf("GET /projects: %d %s", code, b)
	}
	var out struct {
		Projects []*ProjectNode `json:"projects"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out.Projects
}

func mkdirs(t *testing.T, ps ...string) {
	t.Helper()
	for _, p := range ps {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProjectsMark(t *testing.T) {
	_, hs, home := projectsServer(t)
	work, deep, other := filepath.Join(home, "work"), filepath.Join(home, "work", "a", "b"), t.TempDir()
	mkdirs(t, deep, filepath.Join(home, "work", "loop"))
	// A symlink loop under a project does not matter: nothing is walked.
	_ = os.Symlink(work, filepath.Join(work, "loop", "up"))
	if code, b := projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": work}); code != 200 {
		t.Fatalf("mark: %d %s", code, b)
	}
	if code, _ := projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": work}); code != http.StatusConflict {
		t.Errorf("twice: %d", code)
	}
	if code, _ := projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": other}); code != http.StatusForbidden {
		t.Errorf("outside the home: %d", code)
	}
	if code, _ := projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": home}); code != http.StatusBadRequest {
		t.Errorf("the home itself: %d", code)
	}
	if code, _ := projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": "rel/x"}); code != http.StatusBadRequest {
		t.Errorf("relative: %d", code)
	}
	// A folder in a project is its subproject, however deep.
	if code, b := projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": deep}); code != 200 {
		t.Fatalf("mark deep: %d %s", code, b)
	}
	tr := projectTree(t, hs)
	if len(tr) != 1 || !tr[0].Root || tr[0].Path != work || len(tr[0].Children) != 1 || tr[0].Children[0].Rel != "a/b" || tr[0].Children[0].Root {
		t.Fatalf("tree: %+v", tr)
	}
	// Outside the home with allowOutsideHome, set by hand on the host.
	os.WriteFile(filepath.Join(home, ".allow"), nil, 0o600)
	s := hs.Config.Handler.(*Server)
	_ = s.projects.update(func(f *projectsFile) error { f.AllowOutsideHome = true; return nil })
	if code, b := projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": other}); code != 200 {
		t.Errorf("allowed outside: %d %s", code, b)
	}
	// Unmarking the top keeps its subproject, now a top one; nothing on disk goes.
	if code, _ := projectCall(t, hs, "POST", "/projects/unmark", map[string]string{"path": work}); code != 200 {
		t.Fatal("unmark")
	}
	tr = projectTree(t, hs)
	if len(tr) != 2 || tr[0].Path != deep || !tr[0].Root {
		t.Fatalf("after unmark: %+v", tr)
	}
	if _, err := os.Stat(work); err != nil {
		t.Fatal("unmark removed the folder")
	}
}

// waitLog waits until session sid's log has a message for which f is true.
func waitLog(t *testing.T, s *Server, sid string, what string, f func(m msg) bool) msg {
	t.Helper()
	var found msg
	if !testwait.Eventually(t, func() bool {
		a := s.agents["fake"]
		a.mu.Lock()
		var log []msg
		if x := a.sessions[sid]; x != nil {
			log = append(log, x.log...)
		}
		a.mu.Unlock()
		for _, m := range log {
			if f(m) {
				found = m
				return true
			}
		}
		return false
	}) {
		t.Fatalf("no %s in %s's log", what, sid)
	}
	return found
}

type logChunk struct {
	Kind  string
	Text  string
	Instr map[string]string
}

func chunkOf(m msg) (logChunk, bool) {
	var p struct {
		Update struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Text string                       `json:"text"`
				Meta map[string]map[string]string `json:"_meta"`
			} `json:"content"`
		} `json:"update"`
	}
	if m.method() != "session/update" || json.Unmarshal(m.get("params"), &p) != nil {
		return logChunk{}, false
	}
	return logChunk{p.Update.Kind, p.Update.Content.Text, p.Update.Content.Meta[metaInstructions]}, true
}

func newSub(t *testing.T, hs *httptest.Server, req subprojectReq) subprojectRes {
	t.Helper()
	code, b := projectCall(t, hs, "POST", "/projects/new", req)
	if code != 200 {
		t.Fatalf("new %+v: %d %s", req, code, b)
	}
	var r subprojectRes
	_ = json.Unmarshal(b, &r)
	return r
}

func TestNewSubprojectPlain(t *testing.T) {
	s, hs, home := projectsServer(t)
	work := filepath.Join(home, "work")
	mkdirs(t, work)
	projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": work})

	r := newSub(t, hs, subprojectReq{Parent: work, Prompt: "echo hello there"})
	if r.Slug != "echo-hello-there" || r.Path != filepath.Join(work, "echo-hello-there") || r.SessionID == "" || r.Session == "" || r.Agent != "fake" || r.StartupFrom != "" {
		t.Fatalf("made: %+v", r)
	}
	if ents, _ := os.ReadDir(r.Path); len(ents) != 0 {
		t.Errorf("the folder is not empty: %v", ents) // no GOAL.md
	}
	// The prompt went as the first message, alone, and the agent answered.
	waitLog(t, s, r.SessionID, "the prompt", func(m msg) bool {
		c, ok := chunkOf(m)
		return ok && c.Kind == "user_message_chunk" && c.Text == "echo hello there" && c.Instr == nil
	})
	waitLog(t, s, r.SessionID, "the answer", func(m msg) bool { c, _ := chunkOf(m); return c.Text == "hello there" })
	if r.Node == nil || r.Node.Status != statusActive || len(r.Node.Sessions) != 1 || r.Node.Sessions[0].ID != r.SessionID || r.Node.Prompt != "echo hello there" {
		t.Fatalf("node: %+v", r.Node)
	}
	// The same prompt again: a unique name. A typed name that is taken, or
	// not a name, is refused; a parent that is no project too.
	if r2 := newSub(t, hs, subprojectReq{Parent: work, Prompt: "echo hello there", Start: new(bool)}); r2.Slug != "echo-hello-there-2" || r2.SessionID != "" {
		t.Errorf("second: %+v", r2)
	}
	if code, _ := projectCall(t, hs, "POST", "/projects/new", subprojectReq{Parent: work, Prompt: "x", Slug: "echo-hello-there"}); code != http.StatusConflict {
		t.Errorf("taken: %d", code)
	}
	if code, _ := projectCall(t, hs, "POST", "/projects/new", subprojectReq{Parent: work, Prompt: "x", Slug: "Bad Name"}); code != http.StatusBadRequest {
		t.Errorf("bad name: %d", code)
	}
	if code, _ := projectCall(t, hs, "POST", "/projects/new", subprojectReq{Parent: home, Prompt: "x"}); code != http.StatusForbidden {
		t.Errorf("no project: %d", code)
	}
	if code, b := projectCall(t, hs, "GET", "/projects/slug?parent="+work+"&prompt=echo+hello+there", nil); code != 200 || !strings.Contains(string(b), `"slug":"echo-hello-there-3"`) {
		t.Errorf("slug: %d %s", code, b)
	}
	// Nested: a subproject of the subproject.
	r3 := newSub(t, hs, subprojectReq{Parent: r.Path, Prompt: "echo deeper", Slug: "deeper"})
	tr := projectTree(t, hs)
	if len(tr) != 1 || len(tr[0].Children) != 2 || tr[0].Children[0].Path != r.Path || len(tr[0].Children[0].Children) != 1 || tr[0].Children[0].Children[0].Path != r3.Path {
		t.Fatalf("tree: %+v", tr)
	}
	// Done with no teardown anywhere: done.
	if code, b := projectCall(t, hs, "POST", "/projects/status", map[string]string{"path": r3.Path, "action": "done"}); code != 200 {
		t.Fatalf("done: %d %s", code, b)
	}
	if n := nodeAt(projectTree(t, hs), r3.Path); n.Status != statusDone || n.Done.IsZero() || n.Teardown != nil {
		t.Fatalf("done node: %+v", n)
	}
	projectCall(t, hs, "POST", "/projects/status", map[string]string{"path": r3.Path, "action": "reopen"})
	if n := nodeAt(projectTree(t, hs), r3.Path); n.Status != statusActive || !n.Done.IsZero() {
		t.Fatalf("reopened: %+v", n)
	}
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	mkdirs(t, dir)
	gitT(t, dir, "init", "-q", "-b", "main")
	gitT(t, dir, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init")
}

// With no startup instructions, the gateway makes the worktree itself,
// kept out of the parent's checkout.
func TestNewSubprojectWorktree(t *testing.T) {
	_, hs, home := projectsServer(t)
	repo := filepath.Join(home, "repo")
	gitRepo(t, repo)
	projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": repo})
	code, b := projectCall(t, hs, "GET", "/projects/slug?parent="+repo+"&prompt=fix+it", nil)
	if code != 200 || !strings.Contains(string(b), `"git":true`) {
		t.Fatalf("slug: %s", b)
	}
	r := newSub(t, hs, subprojectReq{Parent: repo, Prompt: "fix it", Worktree: true, Start: new(bool)})
	if r.Branch != "goal/fix" {
		t.Fatalf("branch: %+v", r)
	}
	if got := gitT(t, r.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "goal/fix" {
		t.Errorf("worktree on %s", got)
	}
	if st := gitT(t, repo, "status", "--porcelain"); st != "" {
		t.Errorf("the parent's checkout sees it: %q", st)
	}
	if n := nodeAt(projectTree(t, hs), r.Path); n.Git == nil || !n.Git.Worktree || n.Git.Branch != "goal/fix" {
		t.Errorf("git: %+v", n.Git)
	}
	// The branch is taken now: the same name is not free.
	if code, b := projectCall(t, hs, "GET", "/projects/slug?parent="+repo+"&slug=fix", nil); code != 200 || !strings.Contains(string(b), `"free":false`) {
		t.Errorf("taken: %s", b)
	}
	gitT(t, repo, "worktree", "remove", r.Path)
	if code, b := projectCall(t, hs, "GET", "/projects/slug?parent="+repo+"&slug=fix", nil); !strings.Contains(string(b), "branch goal/fix exists") {
		t.Errorf("the branch: %d %s", code, b)
	}
}

const agentsMD = `# Work

Build with make.

## Subprojects

### Startup
Make a git worktree on branch goal/{slug} here.

### Teardown
ask
`

// Startup, teardown (asking the person, then reporting done), a stalled
// teardown, and one that stays open.
func TestStartupAndTeardown(t *testing.T) {
	s, hs, home := projectsServer(t)
	work := filepath.Join(home, "work")
	mkdirs(t, work)
	os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte(agentsMD), 0o644)
	projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": work})
	if n := projectTree(t, hs)[0]; n.StartupFrom != filepath.Join(work, "AGENTS.md") || n.TeardownFrom != "" {
		t.Fatalf("the top: %+v", n)
	}

	r := newSub(t, hs, subprojectReq{Parent: work, Prompt: "echo go", Slug: "login"})
	if r.StartupFrom != filepath.Join(work, "AGENTS.md") || r.Node.TeardownFrom != filepath.Join(work, "AGENTS.md") {
		t.Fatalf("made: %+v %+v", r, r.Node)
	}
	// The first message: the instructions (marked, filled in), then the prompt.
	m := waitLog(t, s, r.SessionID, "the startup block", func(m msg) bool { c, _ := chunkOf(m); return c.Instr != nil })
	c, _ := chunkOf(m)
	if c.Instr["kind"] != "startup" || c.Instr["from"] != "work" || !strings.Contains(c.Text, "branch goal/login here") || !strings.HasPrefix(c.Text, "[Startup instructions from the project work") {
		t.Fatalf("startup block: %+v", c)
	}
	waitLog(t, s, r.SessionID, "the prompt", func(m msg) bool { c, _ := chunkOf(m); return c.Kind == "user_message_chunk" && c.Text == "echo go" })
	waitLog(t, s, r.SessionID, "the agent's reading", func(m msg) bool {
		c, _ := chunkOf(m)
		return c.Text == "instructions:Make a git worktree on branch goal/login here.|"
	})
	waitLog(t, s, r.SessionID, "the answer", func(m msg) bool { c, _ := chunkOf(m); return c.Text == "go" })

	// Done: the teardown goes to its session; it is finishing; the agent asks.
	if code, b := projectCall(t, hs, "POST", "/projects/status", map[string]string{"path": r.Path, "action": "done"}); code != 200 {
		t.Fatalf("done: %d %s", code, b)
	}
	n := nodeAt(projectTree(t, hs), r.Path)
	if n.Status != statusFinishing || n.Teardown == nil || n.Teardown.Session != "fake:"+r.SessionID {
		t.Fatalf("finishing: %+v", n)
	}
	waitLog(t, s, r.SessionID, "the teardown block", func(m msg) bool { c, _ := chunkOf(m); return c.Instr["kind"] == "teardown" })
	if !testwait.Eventually(t, func() bool { return nodeAt(projectTree(t, hs), r.Path).Sessions[0].State == "asking" }) {
		t.Fatalf("not asking: %+v", nodeAt(projectTree(t, hs), r.Path).Sessions)
	}
	// A desk opens the session, gets the question, answers it.
	d := dial(t, hs)
	d.init()
	d.request("session/load", map[string]any{"sessionId": r.SessionID, "cwd": r.Path, "mcpServers": []any{}})
	g, _ := d.until("the question", isMethod("session/request_permission"))
	d.respond(g.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	waitLog(t, s, r.SessionID, "the answer", func(m msg) bool { c, _ := chunkOf(m); return c.Text == "answer:allow" })
	// The agent reports done, with its tool.
	b := mcpBinding{agent: "fake", sid: r.SessionID}
	out, _ := s.projectTool(context.Background(), b, "dun_project_status", json.RawMessage(`{"status":"done"}`))
	if !strings.Contains(toolTextOf(out), "is done now") {
		t.Fatalf("report: %v", out)
	}
	if n := nodeAt(projectTree(t, hs), r.Path); n.Status != statusDone || n.Outcome == nil || n.Outcome.Status != "done" || n.Teardown != nil {
		t.Fatalf("done: %+v", n)
	}

	// A subproject that is a parent overrides the teardown for its own:
	// "echo …" ends the turn with no report, so the teardown stalls.
	r2 := newSub(t, hs, subprojectReq{Parent: work, Prompt: "echo two", Slug: "two"})
	os.WriteFile(filepath.Join(r2.Path, "AGENTS.md"), []byte("## Subprojects\n### Teardown\necho tidied\n"), 0o644)
	r3 := newSub(t, hs, subprojectReq{Parent: r2.Path, Prompt: "echo three", Slug: "three"})
	waitLog(t, s, r3.SessionID, "the startup, inherited from the top", func(m msg) bool {
		c, _ := chunkOf(m)
		return c.Instr["kind"] == "startup" && strings.Contains(c.Text, "goal/three")
	})
	waitLog(t, s, r3.SessionID, "the first turn's end", func(m msg) bool { c, _ := chunkOf(m); return c.Text == "three" })
	testwait.Until(t, "the first turn over", 0, func() bool { return nodeAt(projectTree(t, hs), r3.Path).Sessions[0].State == "idle" })
	projectCall(t, hs, "POST", "/projects/status", map[string]string{"path": r3.Path, "action": "done"})
	waitLog(t, s, r3.SessionID, "the overriding teardown", func(m msg) bool { c, _ := chunkOf(m); return c.Text == "tidied" })
	var stalled *ProjectNode
	if !testwait.Eventually(t, func() bool {
		stalled = nodeAt(projectTree(t, hs), r3.Path)
		n := stalled
		return n.Status == statusFinishing && n.Teardown != nil && n.Teardown.Stalled && strings.HasSuffix(n.Teardown.From, "two/AGENTS.md")
	}) {
		t.Fatalf("not stalled: %+v %+v", stalled, stalled.Teardown)
	}
	// It reports open, with the reason: active again.
	out, _ = s.projectTool(context.Background(), mcpBinding{agent: "fake", sid: r3.SessionID}, "dun_project_status", json.RawMessage(`{"status":"open","reason":"tests fail on main"}`))
	if !strings.Contains(toolTextOf(out), "is active now") {
		t.Fatalf("open: %v", out)
	}
	if n := nodeAt(projectTree(t, hs), r3.Path); n.Status != statusActive || n.Outcome.Reason != "tests fail on main" || n.Teardown != nil {
		t.Fatalf("open: %+v", n)
	}
	// open with no reason is refused; force-done is done.
	out, _ = s.projectTool(context.Background(), mcpBinding{agent: "fake", sid: r3.SessionID}, "dun_project_status", json.RawMessage(`{"status":"open"}`))
	if !strings.Contains(toolTextOf(out), "needs a reason") {
		t.Errorf("no reason: %v", out)
	}
	projectCall(t, hs, "POST", "/projects/status", map[string]string{"path": r3.Path, "action": "force-done"})
	if n := nodeAt(projectTree(t, hs), r3.Path); n.Status != statusDone {
		t.Errorf("force-done: %+v", n)
	}
}

func toolTextOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// The tools, as a session calls them: list, make a subproject of its own
// project (with startup), read the instructions; and offered by dun-acp-msg.
func TestProjectTools(t *testing.T) {
	s, hs, home := projectsServer(t)
	work := filepath.Join(home, "work")
	mkdirs(t, work)
	os.WriteFile(filepath.Join(work, "CLAUDE.md"), []byte(agentsMD), 0o644)
	projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": work})
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(work)
	b := mcpBinding{agent: "fake", sid: sid}
	ctx := context.Background()

	out, _ := s.projectTool(ctx, b, "dun_subproject", json.RawMessage(`{"prompt":"echo from a tool","slug":"tooled"}`))
	text := toolTextOf(out)
	if !strings.Contains(text, filepath.Join(work, "tooled")) || !strings.Contains(text, "startup instructions from "+filepath.Join(work, "CLAUDE.md")) || !strings.Contains(text, "started with the prompt") {
		t.Fatalf("dun_subproject: %s", text)
	}
	out, _ = s.projectTool(ctx, b, "dun_projects", nil)
	if text = toolTextOf(out); !strings.Contains(text, "work [active] "+work) || !strings.Contains(text, "(you are here)") || !strings.Contains(text, "from a tool [active]") {
		t.Fatalf("dun_projects: %s", text)
	}
	out, _ = s.projectTool(ctx, b, "dun_project_instructions", json.RawMessage(`{"path":"`+filepath.Join(work, "tooled")+`"}`))
	if text = toolTextOf(out); !strings.Contains(text, "branch goal/{slug}") || !strings.Contains(text, "Its teardown when done") {
		t.Fatalf("dun_project_instructions: %s", text)
	}
	// The top project has no status to report.
	out, _ = s.projectTool(ctx, b, "dun_project_status", json.RawMessage(`{"status":"done"}`))
	if !strings.Contains(toolTextOf(out), "top project") {
		t.Errorf("top: %s", toolTextOf(out))
	}
	// A session in no project.
	other := filepath.Join(home, "other")
	mkdirs(t, other)
	sid2 := d.newSessionIn(other)
	out, _ = s.projectTool(ctx, mcpBinding{agent: "fake", sid: sid2}, "dun_subproject", json.RawMessage(`{"prompt":"x"}`))
	if !strings.Contains(toolTextOf(out), "in no project") {
		t.Errorf("no project: %s", toolTextOf(out))
	}
	// Listed by the messaging server.
	res, _ := s.msg.mcpAnswer(ctx, b, "tools/list", nil)
	names := toolTextOf(res)
	for _, n := range []string{"dun_projects", "dun_subproject", "dun_project_status", "dun_project_instructions", "dun_send"} {
		if !strings.Contains(names, `"`+n+`"`) {
			t.Errorf("tools/list has no %s", n)
		}
	}
}
