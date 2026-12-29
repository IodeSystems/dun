package harness

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"

	"github.com/iodesystems/std/testwait"
)

// A server that refuses to run must cost you that tool family and nothing else.
// Losing a session because raglit is misconfigured is a worse outcome than
// losing search.
func TestStart_FailingAutostartIsNotFatal(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace: dir,
		Servers: []mcpserver.Server{{
			ID: mcpserver.ServerDocs, Command: "sh", Timeout: 5, Autostart: true,
			Args: []string{"-c", "echo 'no project name' >&2; exit 1"},
		}},
		SessionFile: "",
	})
	if err != nil {
		t.Fatalf("a failing server should not fail Start: %v", err)
	}
	defer h.Close()
	// Start waits only serverGrace for an autostart server; a loaded
	// machine can spend longer spawning sh. Wait for the start to settle.
	h.WaitServers(context.Background())

	st, ok := serverState(h, mcpserver.ServerDocs)
	if !ok {
		t.Fatal("docs missing from Servers()")
	}
	if st.Running {
		t.Error("server exited, but reported running")
	}
	// The reason has to survive: "transport closed" alone sends the user
	// hunting, and the server already said exactly what was wrong.
	if !strings.Contains(st.Err, "no project name") {
		t.Errorf("start error lost the server's own explanation: %q", st.Err)
	}
}

// /rag on for a server that cannot start reports and carries on; the session
// keeps whatever tools it already had.
func TestStartServer_FailureLeavesSessionUsable(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace: dir,
		Servers: []mcpserver.Server{{
			ID: mcpserver.ServerDocs, Command: "definitely-not-a-real-binary-xyz", Timeout: 5,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.StartServer(context.Background(), mcpserver.ServerDocs); err == nil {
		t.Fatal("expected an error for a missing binary")
	}
	if h.Session == nil || h.Session.Dispatch == nil {
		t.Fatal("session was left unusable by a failed start")
	}
	if st, _ := serverState(h, mcpserver.ServerDocs); st.Err == "" || !st.Missing {
		t.Errorf("a command that is not installed was not recorded as missing for the UI: %+v", st)
	}
}

func haveBinary(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// toolFromPath points dun at the PATH's copy of one of its own tools
// ($DUN_<TOOL>: dun does not look on PATH for them), or skips the test.
func toolFromPath(t *testing.T, name string) {
	t.Helper()
	if !useToolOnPath(t, name) {
		t.Skip(name + " not on PATH")
	}
}

// useToolOnPath is toolFromPath for a test that does not skip: false when
// name is not on PATH.
func useToolOnPath(t *testing.T, name string) bool {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	t.Setenv(mcpserver.ToolEnv(name), p)
	return true
}

func serverState(h *Harness, id string) (ServerState, bool) {
	for _, st := range h.Servers() {
		if st.ID == id {
			return st, true
		}
	}
	return ServerState{}, false
}

// Rehoist moves workspace + exec + worktree atomically.
func TestRehoist_SwitchesHostToDocker(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace:   dir,
		DockerImage: "golang:1.23",
		Exec:        HostExec{Dir: dir},
		SessionFile: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Start: host exec.
	if h.Workspace() != dir {
		t.Fatalf("workspace = %q, want %q", h.Workspace(), dir)
	}
	if h.IsDocker() {
		t.Error("should start as host exec")
	}

	// Rehoist to docker — same workspace, same worktree (nil).
	h.Rehoist(dir, nil, true)

	if !h.IsDocker() {
		t.Error("should be docker after rehoist")
	}
	de, ok := h.ExecBackend().(DockerExec)
	if !ok {
		t.Fatal("exec backend is not DockerExec")
	}
	if de.Dir != dir {
		t.Errorf("DockerExec.Dir = %q, want %q", de.Dir, dir)
	}
	if de.Image != "golang:1.23" {
		t.Errorf("DockerExec.Image = %q, want golang:1.23", de.Image)
	}

	// Rehoist back to host.
	h.Rehoist(dir, nil, false)
	if h.IsDocker() {
		t.Error("should be host after rehoist off")
	}
	// The host backend is the PERSISTENT shell, not a fresh `sh -c` per call:
	// exports have to survive between exec calls.
	he, ok := h.ExecBackend().(*HostShell)
	if !ok {
		t.Fatalf("exec backend is not *HostShell: %T", h.ExecBackend())
	}
	if he.Dir != dir {
		t.Errorf("HostShell.Dir = %q, want %q", he.Dir, dir)
	}
}

// Rehoist with a worktree moves the workspace path and preserves docker mode.
func TestRehoist_SwitchesWorktree(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	mustRunGit(t, dir, "init")
	mustRunGit(t, dir, "config", "user.email", "test@test")
	mustRunGit(t, dir, "config", "user.name", "Test")
	os.Create(dir + "/README")
	mustRunGit(t, dir, "add", ".")
	mustRunGit(t, dir, "commit", "-m", "init")

	h, err := Start(context.Background(), Config{
		Workspace:   dir,
		DockerImage: "golang:1.23",
		Exec:        HostExec{Dir: dir},
		SessionFile: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// No worktree initially.
	if wt := h.Worktree(); wt != nil && wt.Branch != "" {
		t.Fatal("should have no worktree at start")
	}

	// Create a worktree and rehoist into it.
	wt, isRepo, err := NewWorktree(dir, nil)
	if err != nil || !isRepo {
		t.Fatalf("NewWorktree: isRepo=%v, err=%v", isRepo, err)
	}

	h.Rehoist(wt.Path, wt, false)

	if h.Workspace() != wt.Path {
		t.Errorf("workspace = %q, want %q", h.Workspace(), wt.Path)
	}
	if h.Worktree() != wt {
		t.Error("worktree not set")
	}
	he, ok := h.ExecBackend().(*HostShell)
	if !ok {
		t.Fatalf("not *HostShell: %T", h.ExecBackend())
	}
	if he.Dir != wt.Path {
		t.Errorf("HostShell.Dir = %q, want %q", he.Dir, wt.Path)
	}
}

// Rehoist preserves docker mode when switching worktrees.
func TestRehoist_PreservesDockerAcrossWorktree(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	mustRunGit(t, dir, "init")
	mustRunGit(t, dir, "config", "user.email", "test@test")
	mustRunGit(t, dir, "config", "user.name", "Test")
	os.Create(dir + "/README")
	mustRunGit(t, dir, "add", ".")
	mustRunGit(t, dir, "commit", "-m", "init")

	h, err := Start(context.Background(), Config{
		Workspace:   dir,
		DockerImage: "golang:1.23",
		Exec:        DockerExec{Dir: dir, Image: "golang:1.23"},
		SessionFile: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.IsDocker() {
		t.Fatal("should start as docker")
	}

	wt, isRepo, err := NewWorktree(dir, nil)
	if err != nil || !isRepo {
		t.Fatalf("NewWorktree: isRepo=%v, err=%v", isRepo, err)
	}

	h.Rehoist(wt.Path, wt, true)

	if !h.IsDocker() {
		t.Error("docker should be preserved after worktree switch")
	}
	de := h.ExecBackend().(DockerExec)
	if de.Dir != wt.Path {
		t.Errorf("DockerExec.Dir = %q, want %q", de.Dir, wt.Path)
	}
}

func mustRunGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

func TestFilterTools_NoFilter(t *testing.T) {
	parallel(t)
	tools := []mcpmgr.MCPTool{
		{Name: "search", ServerID: mcpserver.ServerDocs},
		{Name: "ingest", ServerID: mcpserver.ServerDocs},
		{Name: "doc_outline", ServerID: mcpserver.ServerStructure},
	}
	specs := []mcpserver.Server{{ID: mcpserver.ServerDocs}, {ID: mcpserver.ServerStructure}}
	got := filterTools(tools, specs)
	if len(got) != 3 {
		t.Fatalf("got %d tools, want 3", len(got))
	}
}

func TestFilterTools_DenyList(t *testing.T) {
	parallel(t)
	tools := []mcpmgr.MCPTool{
		{Name: "search", ServerID: mcpserver.ServerDocs},
		{Name: "ingest", ServerID: mcpserver.ServerDocs},
		{Name: "ocr", ServerID: mcpserver.ServerDocs},
		{Name: "doc_outline", ServerID: mcpserver.ServerStructure},
	}
	specs := []mcpserver.Server{
		{ID: mcpserver.ServerDocs, Disable: []string{"ingest", "ocr", "search_figures"}},
		{ID: mcpserver.ServerStructure},
	}
	got := filterTools(tools, specs)
	names := make([]string, len(got))
	for i, t := range got {
		names[i] = t.Name
	}
	// search passes, ingest/ocr filtered, doc_outline passes (no filter on structure)
	if len(got) != 2 {
		t.Fatalf("got %d tools (%v), want 2", len(got), names)
	}
	if got[0].Name != "search" || got[1].Name != "doc_outline" {
		t.Fatalf("got %v, want [search doc_outline]", names)
	}
}

func TestFilterTools_EmptyDenyPassesAll(t *testing.T) {
	parallel(t)
	tools := []mcpmgr.MCPTool{
		{Name: "search", ServerID: mcpserver.ServerDocs},
	}
	specs := []mcpserver.Server{{ID: mcpserver.ServerDocs, Disable: []string{}}}
	got := filterTools(tools, specs)
	// Empty Disable list = no filter → pass everything through
	if len(got) != 1 {
		t.Fatalf("got %d tools, want 1", len(got))
	}
}

// An added server that hangs (a login gate answering with a page, say) does
// not hold up the session past the grace: Start returns, and the failure
// arrives later through OnServerStarted.
func TestStart_AddedServerStartsInTheBackground(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out its server's 5 s timeout: not in -short")
	}
	parallel(t)
	dir := t.TempDir()
	reported := make(chan error, 1)
	t0 := time.Now()
	h, err := Start(context.Background(), Config{
		Workspace: dir, Waits: Waits{ServerGrace: 200 * time.Millisecond},
		Servers: []mcpserver.Server{{
			ID: "slow", Command: "sh", Timeout: 5, Autostart: true,
			Args: []string{"-c", "sleep 30"}, // never speaks MCP
		}},
		OnServerStarted: func(id string, err error) {
			if id == "slow" {
				reported <- err
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// Start returned before the server's own timeout ended it: had Start
	// waited for the server, its failure would be reported already. (A wall
	// clock bound here failed on a loaded runner: 1.04s against 1s.)
	select {
	case err := <-reported:
		t.Fatalf("Start waited %s for an added server (reported: %v)", time.Since(t0), err)
	default:
	}
	select {
	case err := <-reported:
		if err == nil {
			t.Error("a server that never spoke MCP was reported up")
		}
	case <-testwait.After(t):
		t.Fatal("no report for the background server")
	}
}

// dun handed raglit the workspace's top-level entries, which meant handing over
// build output: a 27 MB `dun` executable and a 25 MB `dun.test`, both gitignored,
// both sent to a pipeline that extracts, segments and embeds.
func TestIngestTargets_SendsWhatGitWouldShowYou(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "/binary\n*.test\n")
	write("main.go", "package main\n")
	write("README.md", "# hi\n")
	write("binary", "\x7fELF\x02\x01\x01\x00 not really but ignored\n")
	write("thing.test", "also ignored\n")
	write("untracked.md", "untracked but not ignored\n")
	run("add", "main.go", "README.md", ".gitignore")

	got := map[string]bool{}
	for _, p := range ingestTargets(dir) {
		got[filepath.Base(p)] = true
	}
	for _, want := range []string{"main.go", "README.md", "untracked.md"} {
		if !got[want] {
			t.Errorf("%s should be ingested", want)
		}
	}
	for _, never := range []string{"binary", "thing.test"} {
		if got[never] {
			t.Errorf("%s is gitignored build output and must NOT be sent to the indexer", never)
		}
	}

	// Not a git repo → the old top-level behaviour, minus .git and .dun.
	plain := t.TempDir()
	os.WriteFile(filepath.Join(plain, "a.md"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(plain, ".dun"), 0o755)
	for _, p := range ingestTargets(plain) {
		if filepath.Base(p) == ".dun" {
			t.Error("dun's own state directory must never be indexed")
		}
	}
}
