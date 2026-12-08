package harness

import (
	"context"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/leanplan"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The dun CLI through bash, end to end: a dun built from this tree (static),
// `dunctl plan …` over the control socket, on the host and in a container.

var (
	leanDunOnce sync.Once
	leanDunPath string
	leanDunErr  error
)

// builtDun is a static dun built from this module, once per test run. A
// serial test's harnesses run it as dunctl; a parallel test passes it on
// (Config.LeanBin, withDun): leanBinary is every test's.
func builtDun(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds dun")
	}
	leanDunOnce.Do(func() {
		dir, err := os.MkdirTemp("", "lean-dun-")
		if err != nil {
			leanDunErr = err
			return
		}
		leanDunPath = filepath.Join(dir, "dun")
		cmd := exec.Command("go", "build", "-o", leanDunPath, "./cmd/dun")
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			leanDunErr = err
			t.Logf("%s", out)
		}
	})
	if leanDunErr != nil {
		t.Fatalf("build dun: %v", leanDunErr)
	}
	if isParallel(t) {
		return leanDunPath
	}
	old := leanBinary
	leanBinary = func() (string, error) { return leanDunPath, nil }
	t.Cleanup(func() { leanBinary = old })
	return leanDunPath
}

// withDun is a leanHarness option: bash runs the dun builtDun built.
func withDun(t *testing.T) func(*Config) {
	p := builtDun(t)
	return func(c *Config) { c.LeanBin = p }
}

func TestLean_CLIThroughBash_Host(t *testing.T) {
	parallel(t)
	h, _ := leanHarness(t, withDun(t))
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl plan add "build it" --effort low --done-when "make passes" && ` +
		`dunctl plan start 1 && dunctl plan show && dunctl plan --help | head -2 && dunctl plan close 1 --account "it passed" && dunctl plan show 1`})
	for _, want := range []string{"Added step 1 [ ] build it.", "Step 1 is [>] doing.", "1 [>] build it · effort: low",
		"The plan is the file $DUN_PLAN", "dunctl plan add \"<title>\"", "Step 1 is [x] done.", "account: it passed"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `echo "the body" | dunctl plan add "two" --needs 1 --done-when x; dunctl plan show 2; dunctl ask "q"; echo code=$?`})
	if !strings.Contains(out, "the body") || !strings.Contains(out, "non-interactive") || !strings.Contains(out, "code=1") {
		t.Errorf("body from stdin, ask from the root:\n%s", out)
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `DUN_SESSION_TOKEN=nope dunctl plan show; echo code=$?`})
	if !strings.Contains(out, "not allowed") || !strings.Contains(out, "code=1") {
		t.Errorf("wrong token from bash:\n%s", out)
	}
}

// In a DockerExec container: the socket in the read-only isolation tmp
// mount is reachable, as uid:gid of the host user, and the mounted dun
// reaches it. Skipped without docker or the alpine image.
func TestLean_CLIThroughBash_Docker(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("no docker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "docker", "image", "inspect", "alpine:latest").Run(); err != nil {
		t.Skip("no alpine:latest image")
	}
	builtDun(t)
	testHome(t)
	testUserHome(t)
	t.Setenv("UID", strconv.Itoa(os.Getuid()))
	t.Setenv("GID", strconv.Itoa(os.Getgid()))
	ws := t.TempDir()
	sess := filepath.Join(t.TempDir(), "leandocker.jsonl")
	tmp := MkIsoTmp(sess)
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: sess, Client: &scriptRunner{},
		Exec: DockerExec{Dir: ws, Image: "alpine:latest", TmpDir: tmp}, NonInteractive: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	out := fileCall(t, h, "bash", map[string]any{"command": `id -u; test -S "$DUN_CTL" && echo sock; test -w "$DUN_PLAN" && echo planw; dunctl plan add "in a box" --done-when "it runs" && dunctl plan show`, "timeout": 60})
	if !strings.Contains(out, strconv.Itoa(os.Getuid())) || !strings.Contains(out, "sock") || !strings.Contains(out, "Added step 1 [ ] in a box.") ||
		!strings.Contains(out, "planw") || !strings.Contains(out, "1 [>] in a box") {
		t.Errorf("in the container:\n%s", out)
	}
}

// The lean prompt says one rule for the plan: the file is the edit surface,
// close/drop/reopen are verbs, go (or agent run) starts sub-agents, and
// writing effort or owner starts nothing (models wrote owner: and effort:
// and waited for a sub-agent).
func TestLeanSystemTail_PlanRule(t *testing.T) {
	// The rule lives in the plan file's header (read when planning) and the
	// request line (USER 2026-12-05); the header writes commands bare.
	planRules := leanRequests + strings.NewReplacer("dunctl plan close|drop|reopen N", "`dunctl plan close|drop|reopen N`",
		"dunctl agent run --step N", "`dunctl agent run --step N`", "Edit this file", "Edit $DUN_PLAN").Replace(leanplan.Header)
	for _, want := range []string{"Edit $DUN_PLAN", "`dunctl plan close|drop|reopen N`", "`dunctl plan go`",
		"`dunctl agent run --step N`", "Writing effort or owner starts nothing", "owner is dun's"} {
		if !strings.Contains(planRules, want) {
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(leanSystemTail, "dunctl plan add") || strings.Contains(leanFlowAlone, "dunctl plan add") {
		t.Error("two ways to add a step")
	}
}

// Both examples and the prompt rule use a backticked command: models copy
// the example, and a done when with no backticked command is never run.
func TestLeanSystemTail_BacktickedDoneWhen(t *testing.T) {
	if !strings.Contains(leanplan.Header, "`go test ./x` passes") || !strings.Contains(leanplan.Header, "a command in backticks") {
		t.Error("prompt example or rule has no backticked command")
	}
	for _, v := range ctl.Verbs {
		if v.Group == "plan" && v.Name == "add" && !strings.Contains(v.Example, "'`go test ./parser` passes'") {
			t.Errorf("plan add example: %s", v.Example)
		}
	}
}
