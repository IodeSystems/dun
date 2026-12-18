package harness

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	akiso "github.com/iodesystems/agentkit/isolation"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/sandbox"
)

// needBoxes skips where a box cannot be made at all: no bwrap, a bwrap
// that cannot make a user namespace (agentkit's broker_bwrap_test
// pattern), no pasta for a box with a network, or no delegated cgroup for
// the limits balanced and up require. Anything else is a failure.
func needBoxes(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("no bwrap here")
	}
	if out, err := exec.Command("bwrap", "--unshare-user", "--ro-bind", "/", "/", "true").CombinedOutput(); err != nil {
		t.Skipf("bwrap cannot make a user namespace here: %v %s", err, out)
	}
	if _, err := exec.LookPath("pasta"); err != nil {
		t.Skip("no pasta here: a box with a network cannot start")
	}
	if _, err := akiso.DelegatedCgroup("dun_sessions"); err != nil {
		t.Skipf("no delegated cgroup to make a parent in: %v", err)
	}
}

func stampOf(t *testing.T, ref string) sandbox.Stamp {
	t.Helper()
	s, err := sandbox.Lookup(ref)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A shell at a sandbox is the persistent shell, in the box: an export
// carries to the next command, the directory resets, the exit code is the
// command's, the tree is written, and the person's home is not there.
func TestABoxedShellIsThePersistentShellInTheBox(t *testing.T) {
	needBoxes(t)
	home := os.Getenv("HOME")
	secret := filepath.Join(home, "secret-"+filepath.Base(t.TempDir()))
	if err := os.WriteFile(secret, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(secret) })
	dir := t.TempDir()
	sh := &HostShell{Dir: dir, Box: &sandbox.BoxSpec{Stamp: stampOf(t, "balanced"), Tree: dir}}
	defer sh.Close()
	ctx := context.Background()
	if r := sh.Run(ctx, "export DUNX=kept; mkdir -p sub && cd sub && echo made > f", nil); r.Failed() {
		t.Fatalf("first: %+v", r)
	}
	if r := sh.Run(ctx, `printf '%s %s' "$DUNX" "$(pwd)"`, nil); strings.TrimSpace(r.Output) != "kept "+dir {
		t.Fatalf("the export carries and the directory resets: %q", r.Output)
	}
	if r := sh.Run(ctx, "exit 7", nil); r.Code != 7 {
		t.Fatalf("exit 7: %+v", r)
	}
	if r := sh.Run(ctx, "cat "+secret+" || echo unread", nil); strings.Contains(r.Output, "SECRET") || !strings.Contains(r.Output, "unread") {
		t.Fatalf("the box read the person's home: %q", r.Output)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "sub", "f")); err != nil || string(b) != "made\n" {
		t.Fatalf("the tree on the host: %q %v", b, err)
	}
}

// A sub-agent is hosted in its parent's process, so isolation is per exec:
// one at a stricter sandbox than its parent's runs its commands in a box
// of its own at that sandbox. secure has no network and binds the
// session's directories read-only; the parent's balanced box has an
// interface out and writes its plan dir.
func TestAStricterSubAgentIsConfinedMoreThanItsParent(t *testing.T) {
	needBoxes(t)
	testHome(t)
	dir := t.TempDir()
	kid := &scriptRunner{rounds: []roundFn{textRound("done")}}
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
		Endpoint: Endpoint{URL: "http://claude.test/v1", Model: "big"},
		Exec:     &HostShell{Dir: dir},
		ClientFor: func(provider, model string) (ChildClient, error) {
			return ChildClient{Runner: kid, Endpoint: Endpoint{URL: "http://local.test/v1", Model: model}}, nil
		},
		Providers:   []string{"claude", "local"},
		SessionFile: filepath.Join(dir, "s.jsonl"),
		Sandbox:     stampOf(t, "balanced"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	ctx := context.WithValue(context.Background(), spawnKey{}, stepSpawn{sandbox: "secure"})
	sa, err := h.spawnAgent(ctx, "say done", "local", "qwen3-8b", "low-low", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if got := sa.h.cfg.Sandbox; got.Name != "secure" {
		t.Fatalf("the child's sandbox: %+v", got)
	}
	// The interfaces in its network namespace, and whether it writes the
	// session's plan dir (a mount outside the tree).
	probe := `n=$(grep -c : /proc/net/dev); touch "$(dirname "$DUN_PLAN")/w$$" 2>/dev/null && echo "$n writes" || echo "$n read-only"`
	parent := strings.TrimSpace(h.cfg.Exec.Run(context.Background(), probe, nil).Output)
	child := strings.TrimSpace(sa.h.cfg.Exec.Run(context.Background(), probe, nil).Output)
	if !strings.HasSuffix(parent, " writes") || strings.HasPrefix(parent, "1 ") {
		t.Errorf("the parent at balanced: %q, want an interface out and its plan dir written", parent)
	}
	if child != "1 read-only" {
		t.Errorf("the child at secure: %q, want only loopback and its plan dir read-only", child)
	}
}

// A command's stdin FIFO is made where the box can open it (FIFODir: the
// jobs dir, which the box mounts), not in the host's temp dir.
func TestABoxedShellReadsItsStdinFIFO(t *testing.T) {
	needBoxes(t)
	dir, jobs := t.TempDir(), t.TempDir()
	sh := &HostShell{Dir: dir, Box: &sandbox.BoxSpec{Stamp: stampOf(t, "balanced"), Tree: dir, Mounts: []sandbox.Mount{{Path: jobs, Write: true}}}, fifoDir: jobs}
	defer sh.Close()
	p, err := mkStdinFIFO(sh.FIFODir())
	if err != nil || filepath.Dir(p) != jobs {
		t.Fatalf("the FIFO %q in %s: %v", p, jobs, err)
	}
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("fed\n"); err != nil {
		t.Fatal(err)
	}
	sh.SetStdinPath(p)
	if r := sh.Run(context.Background(), "head -1", nil); strings.TrimSpace(r.Output) != "fed" {
		t.Fatalf("the command's stdin: %+v", r)
	}
}

// A session whose sandbox cannot run here does not start: paranoid wants a
// VM (unavailable on a Linux host without lima, and with no bwrap there
// is no box at all), and Docker is not an agentkit box.
func TestAStartItsSandboxCannotRunIsRefused(t *testing.T) {
	testHome(t)
	dir := t.TempDir()
	for name, ex := range map[string]ExecBackend{
		"paranoid": &HostShell{Dir: dir},
		"balanced": DockerExec{Dir: dir, Image: "x"},
	} {
		_, err := Start(context.Background(), Config{Workspace: dir, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
			Exec: ex, SessionFile: filepath.Join(dir, name+".jsonl"), Sandbox: stampOf(t, name)})
		if err == nil || !strings.Contains(err.Error(), "sandbox "+name) {
			t.Errorf("%s with %T: %v", name, ex, err)
		}
	}
}

// The file tools run in the engine, not the box: from balanced up they
// refuse a protected path (the gateway's home) without asking, and leave
// the session's own directories, in dun's home, open.
func TestFileToolsRefuseTheGatewaysHomeFromBalanced(t *testing.T) {
	home := testHome(t)
	gw := t.TempDir()
	t.Setenv("DUN_ACP_HOME", gw)
	token := filepath.Join(gw, "http-token")
	h := &Harness{cfg: Config{SessionFile: filepath.Join(t.TempDir(), "s.jsonl"), Sandbox: stampOf(t, "balanced")}}
	if got := h.sandboxProtects(token); got != gw {
		t.Errorf("the gateway's token at balanced: protected by %q, want %s", got, gw)
	}
	if got := h.sandboxProtects(filepath.Join(home, "keys.json")); got != home {
		t.Errorf("dun's home at balanced: protected by %q, want %s", got, home)
	}
	if got := h.sandboxProtects(filepath.Join(h.sessionDir(), "plan.md")); got != "" {
		t.Errorf("the session's own plan: protected by %q", got)
	}
	h.cfg.Sandbox = stampOf(t, "open")
	if got := h.sandboxProtects(token); got != "" {
		t.Errorf("at open the person's grant decides: protected by %q", got)
	}
}
