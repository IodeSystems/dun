package harness

import (
	"context"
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
// `dun plan …` over the control socket, on the host and in a container.

var (
	leanDunOnce sync.Once
	leanDunPath string
	leanDunErr  error
)

// builtDun is a static dun built from this module, once per test run.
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
	old := leanBinary
	leanBinary = func() (string, error) { return leanDunPath, nil }
	t.Cleanup(func() { leanBinary = old })
	return leanDunPath
}

func TestLean_CLIThroughBash_Host(t *testing.T) {
	builtDun(t)
	h, _ := leanHarness(t)
	out := fileCall(t, h, "bash", map[string]any{"command": `dun plan add "build it" --effort low --done-when "make passes" && ` +
		`dun plan start 1 && dun plan show && dun plan --help | head -1 && dun plan close 1 --account "it passed" && dun plan show 1`})
	for _, want := range []string{"Added step 1 [ ] build it.", "Step 1 is [>] doing.", "1 [>] build it · effort: low",
		"dun plan add \"<title>\"", "Step 1 is [x] done.", "account: it passed"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `echo "the body" | dun plan add "two" --needs 1 --done-when x; dun plan show 2; dun ask "q"; echo code=$?`})
	if !strings.Contains(out, "the body") || !strings.Contains(out, "no parent") || !strings.Contains(out, "code=1") {
		t.Errorf("body from stdin, ask from the root:\n%s", out)
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `DUN_SESSION_TOKEN=nope dun plan show; echo code=$?`})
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
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("UID", strconv.Itoa(os.Getuid()))
	t.Setenv("GID", strconv.Itoa(os.Getgid()))
	ws := t.TempDir()
	sess := filepath.Join(t.TempDir(), "leandocker.jsonl")
	tmp := MkIsoTmp(sess)
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: sess, Client: &scriptRunner{},
		Exec: DockerExec{Dir: ws, Image: "alpine:latest", TmpDir: tmp}, NonInteractive: true, Lean: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	out := fileCall(t, h, "bash", map[string]any{"command": `id -u; test -S "$DUN_CTL" && echo sock; test -w "$DUN_PLAN" && echo planw; dun plan add "in a box" --done-when "it runs" && dun plan show`, "timeout": 60})
	if !strings.Contains(out, strconv.Itoa(os.Getuid())) || !strings.Contains(out, "sock") || !strings.Contains(out, "Added step 1 [ ] in a box.") ||
		!strings.Contains(out, "planw") || !strings.Contains(out, "1 [>] in a box") {
		t.Errorf("in the container:\n%s", out)
	}
}
