package sandbox

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/isolation"
)

// TestMain: a box's agent is this test binary (agentPath): started so, it
// serves the box and exits.
func TestMain(m *testing.M) {
	isolation.MaybeServeBoxAgent()
	os.Exit(m.Run())
}

// needBoxes skips where a box cannot be made at all: no bwrap, or a bwrap
// that cannot make a user namespace (agentkit's broker_bwrap_test
// pattern), or no pasta for a box with a network. Anything else that stops
// a box is a failure.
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
}

// needCgroup skips where there is no delegated cgroup for the limits
// balanced and up require (agentkit's cgroupParent pattern).
func needCgroup(t *testing.T) {
	t.Helper()
	if _, err := isolation.DelegatedCgroup(cgroupName); err != nil {
		t.Skipf("no delegated cgroup to make a parent in: %v", err)
	}
}

func run(t *testing.T, b *Box, dir, script string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	p, err := b.Exec(t.Context(), isolation.ExecSpec{Argv: []string{"sh", "-c", script}, Dir: dir, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatal(err)
	}
	st, err := p.Wait()
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), st.Code
}

// A box at balanced does not read the gateway's home, dun's home or the
// person's ssh keys, and writes its tree, which the host sees.
func TestABalancedBoxReadsNoCredentialsAndWritesItsTree(t *testing.T) {
	needBoxes(t)
	needCgroup(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	gw := filepath.Join(home, ".config", "dun-acp")
	dun := filepath.Join(t.TempDir(), "dunhome")
	t.Setenv("DUN_HOME", dun)
	for _, f := range []string{filepath.Join(gw, "http-token"), filepath.Join(home, ".ssh", "id_ed25519"), filepath.Join(dun, "keys.json")} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("SECRET"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tree := t.TempDir()
	b, err := Open(t.Context(), BoxSpec{Stamp: must(t, "balanced"), Tree: tree})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Release()
	if b.Resolution.Profile == nil || b.Resolution.Profile.Name != "balanced" {
		t.Fatalf("the box's profile: %+v", b.Resolution.Profile)
	}
	out, code := run(t, b, tree, `cat `+filepath.Join(gw, "http-token")+` `+filepath.Join(home, ".ssh", "id_ed25519")+` `+filepath.Join(dun, "keys.json")+` || echo unread; echo made > f`)
	if strings.Contains(out, "SECRET") || !strings.Contains(out, "unread") || code != 0 {
		t.Fatalf("the box read a credential: %q (exit %d)", out, code)
	}
	if got, err := os.ReadFile(filepath.Join(tree, "f")); err != nil || string(got) != "made\n" {
		t.Fatalf("the tree's write on the host: %q %v", got, err)
	}
}

// A session's own directory mounted writable stays writable at balanced
// and is read-only at secure, which denies a writable mount outside the
// tree: agentkit's table, read through ExplainProfile.
func TestSecureBindsTheSessionsDirectoriesReadOnly(t *testing.T) {
	dir := t.TempDir()
	for name, rw := range map[string]bool{"balanced": true, "secure": false} {
		spec, err := agentkitSpec(BoxSpec{Stamp: must(t, name), Tree: t.TempDir(), Mounts: []Mount{{Path: dir, Write: true}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(spec.Mounts) != 1 || spec.Mounts[0].RW != rw {
			t.Errorf("%s: mounts %+v, want rw %v", name, spec.Mounts, rw)
		}
	}
}

// Where the box cannot be made the start is refused, never run on the
// host: paranoid wants a VM, which a Linux host without lima has not, and
// a host without bwrap has no box at all. Either way it is unavailable.
func TestParanoidIsUnavailableHere(t *testing.T) {
	err := Check(context.Background(), BoxSpec{Stamp: must(t, "paranoid"), Tree: t.TempDir()})
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "nothing runs") {
		t.Fatalf("paranoid here: %v", err)
	}
	if err := Check(context.Background(), BoxSpec{Stamp: None, Tree: t.TempDir()}); err != nil {
		t.Fatalf("none needs no box: %v", err)
	}
}

// A tree that holds a credential store is refused from balanced up: the
// tree is bound over what the box hides. open allows the host's data.
func TestATreeHoldingTheGatewaysHomeIsRefusedFromBalanced(t *testing.T) {
	tree := t.TempDir()
	gw := filepath.Join(tree, "gw")
	if err := os.Mkdir(gw, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DUN_ACP_HOME", gw)
	if err := TreeHoldsProtected(must(t, "balanced"), tree); err == nil || !strings.Contains(err.Error(), gw) {
		t.Fatalf("balanced: %v", err)
	}
	if err := TreeHoldsProtected(must(t, "secure"), tree); err == nil {
		t.Fatal("secure: not refused")
	}
	if err := TreeHoldsProtected(must(t, "open"), tree); err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := agentkitSpec(BoxSpec{Stamp: must(t, "balanced"), Tree: tree}, ""); err == nil {
		t.Fatal("the box's spec was made for a tree holding the gateway's home")
	}
}

// A protected directory the box would see (outside its hidden ones) is
// added to Spec.Hide; one already hidden is not.
func TestAProtectedDirectoryOutsideTheHiddenOnesIsHidden(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	gw := t.TempDir()
	t.Setenv("DUN_ACP_HOME", gw)
	old := bwrapHidden
	bwrapHidden = nil // as if the temp dir were not one the box empties
	t.Cleanup(func() { bwrapHidden = old })
	got := hidden()
	if !slices.Contains(got, gw) {
		t.Errorf("hidden %v lacks the gateway's home %s", got, gw)
	}
	if slices.Contains(got, filepath.Join(home, ".ssh")) {
		t.Errorf("hidden %v names ~/.ssh, which the box's $HOME already hides", got)
	}
}
