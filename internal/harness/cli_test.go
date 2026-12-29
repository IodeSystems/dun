package harness

import (
	"context"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/planfile"
)

// The dun CLI through bash, end to end: `dunctl plan …` over the control
// socket, on the host and in a container. dunctl is this test binary run by
// that name (TestMain, internal/ctlmain): the client dun is when bash runs
// it, with no dun built for the test.

// builtDun is the dunctl bash runs: this test binary (dunctlBinary's
// default, os.Executable; binDir links dunctl to it). A parallel test
// passes it on (Config.Bin, withDun).
func builtDun(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("runs the dunctl binary")
	}
	self, err := dunctlBinary()
	if err != nil {
		t.Fatal(err)
	}
	return self
}

// withDun is a harness option: bash runs builtDun's dunctl.
func withDun(t *testing.T) func(*Config) {
	p := builtDun(t)
	return func(c *Config) { c.Bin = p }
}

func Test_CLIThroughBash_Host(t *testing.T) {
	parallel(t)
	h, _ := harness(t, withDun(t))
	// The plan changes in the file (a bash edit, checked as the call ends or
	// as dunctl runs); dunctl shows it, and a removed verb answers with the
	// file's forms.
	out := fileCall(t, h, "bash", map[string]any{"command": `printf '\n## 1 [ ] build it\neffort: low\ndone when: make passes\n' >> "$DUN_PLAN" && ` +
		`dunctl plan show && dunctl plan --help | head -2; dunctl plan add "two"; echo code=$?; ` +
		`sed -i 's/^## 1 \[.\] build it$/## 1 [x] build it\naccount: it passed/' "$DUN_PLAN" && dunctl plan show 1`})
	for _, want := range []string{"1 [>] build it · effort: low", "The plan is the file $DUN_PLAN", `no verb "add"`, "code=2",
		"Step 1 is [x] done.", "account: it passed"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "q"; echo code=$?`})
	if !strings.Contains(out, "non-interactive") || !strings.Contains(out, "code=1") {
		t.Errorf("ask from the root:\n%s", out)
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `DUN_SESSION_TOKEN=nope dunctl plan show; echo code=$?`})
	if !strings.Contains(out, "not allowed") || !strings.Contains(out, "code=1") {
		t.Errorf("wrong token from bash:\n%s", out)
	}
}

// In a DockerExec container: the socket in the read-only isolation tmp
// mount is reachable, as uid:gid of the host user, and the mounted dun
// reaches it. Skipped without docker or the alpine image.
func Test_CLIThroughBash_Docker(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("no docker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // testlint:timer a probe: a slow docker skips, never fails
	defer cancel()
	if err := exec.CommandContext(ctx, "docker", "image", "inspect", "alpine:latest").Run(); err != nil {
		t.Skip("no alpine:latest image")
	}
	staticDunctl(t)
	testHome(t)
	testUserHome(t)
	t.Setenv("UID", strconv.Itoa(os.Getuid()))
	t.Setenv("GID", strconv.Itoa(os.Getgid()))
	ws := t.TempDir()
	sess := filepath.Join(t.TempDir(), "docker.jsonl")
	tmp := MkIsoTmp(sess)
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: sess, Client: &scriptRunner{},
		Exec: DockerExec{Dir: ws, Image: "alpine:latest", TmpDir: tmp}, NonInteractive: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	out := fileCall(t, h, "bash", map[string]any{"command": `id -u; test -S "$DUN_CTL" && echo sock; test -w "$DUN_PLAN" && echo planw; printf '\n## 1 [ ] in a box\ndone when: it runs\n' >> "$DUN_PLAN" && dunctl plan show`, "timeout": 60})
	if !strings.Contains(out, strconv.Itoa(os.Getuid())) || !strings.Contains(out, "sock") ||
		!strings.Contains(out, "planw") || !strings.Contains(out, "1 [>] in a box") {
		t.Errorf("in the container:\n%s", out)
	}
}

// The prompt says one rule for the plan: the file is the plan, a close
// [x] with its account runs the check, agent: sub is what hands a step to a
// sub-agent (models wrote owner: and effort: and waited for a sub-agent).
func TestSystemTail_PlanRule(t *testing.T) {
	parallel(t)
	// The rule lives in the plan file's header (read when planning) and the
	// request line (USER 2026-12-05); the header writes commands bare.
	planRules := requests + strings.NewReplacer("dunctl agent run --step N", "`dunctl agent run --step N`").Replace(planfile.Header)
	for _, want := range []string{"This file is the plan: edit it", "close [x] (with account:; its done-when check runs", "`dunctl plan go`",
		"`dunctl agent run --step N`", "agent: sub is the signal", "owner is dun's"} {
		if !strings.Contains(planRules, want) {
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(systemTail, "dunctl plan add") || strings.Contains(flowAlone, "dunctl plan add") {
		t.Error("two ways to add a step")
	}
}

// Both examples and the prompt rule use a backticked command: models copy
// the example, and a done when with no backticked command is never run.
func TestSystemTail_BacktickedDoneWhen(t *testing.T) {
	parallel(t)
	if !strings.Contains(planfile.Header, "`go test ./x` passes") || !strings.Contains(planfile.Header, "a command in backticks") {
		t.Error("prompt example or rule has no backticked command")
	}
	for _, v := range ctl.Verbs {
		if v.Group == "plan" && v.Name == "add" && !strings.Contains(v.Example, "'`go test ./parser` passes'") {
			t.Errorf("plan add example: %s", v.Example)
		}
	}
}

// staticDunctl is builtDun for a container: the images are alpine (musl),
// which run the test binary only when it is static, so a cgo build skips:
// CGO_ENABLED=0 go test -run Docker ./internal/harness/ runs them.
func staticDunctl(t *testing.T) string {
	t.Helper()
	p := builtDun(t)
	if dyn, err := dynamicELF(p); err != nil || dyn {
		t.Skipf("this test binary is dynamically linked (cgo; %v): alpine cannot run it as dunctl; CGO_ENABLED=0 go test runs it", err)
	}
	return p
}

// dynamicELF says the ELF file at path asks for a dynamic loader (a cgo
// build); a file that is not ELF is an error.
func dynamicELF(path string) (bool, error) {
	f, err := elf.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			return true, nil
		}
	}
	return false, nil
}
