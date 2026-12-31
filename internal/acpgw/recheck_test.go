package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/internal/update/updatetest"
	"github.com/iodesystems/std/testwait"
)

// replaceAt puts body at p as an installer does: written beside it and
// renamed over it.
func replaceAt(t *testing.T, p string, body []byte) {
	t.Helper()
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, body, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
}

func updatesOf(t *testing.T, g *detGW, method, path, body string) (UpdatesAnswer, int, string) {
	t.Helper()
	_, code, raw := g.do(t, method, path, body)
	var ans UpdatesAnswer
	_ = json.Unmarshal([]byte(raw), &ans)
	return ans, code, raw
}

func installAt(ans UpdatesAnswer, path string) (InstallUpdate, bool) {
	for _, u := range ans.Installs {
		if u.Path == path {
			return u, true
		}
	}
	return InstallUpdate{}, false
}

// waits is a Detector.After the test holds: each wait is counted, and
// during (if set) runs inside it, as a writer still writing the file.
type waits struct {
	mu     sync.Mutex
	n      int
	during func()
}

func (w *waits) after(time.Duration) <-chan time.Time {
	w.mu.Lock()
	w.n++
	f := w.during
	w.during = nil
	w.mu.Unlock()
	if f != nil {
		f()
	}
	return settled(0)
}

func (w *waits) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.n
}

func (w *waits) set(f func()) {
	w.mu.Lock()
	w.during = f
	w.mu.Unlock()
}

// A dun installed again at its path (install.sh over a release) is shown
// at its new version by the next /updates, with no Refresh: a stat per
// install on each look, a probe only of a file that changed and then kept
// still; a file still being written is not probed half-written; one that
// is gone is not shown at its old version.
func TestUpdatesSeeAFileChange(t *testing.T) {
	t.Parallel()
	uh, home := t.TempDir(), t.TempDir()
	startsFile := filepath.Join(t.TempDir(), "starts")
	bin := filepath.Join(uh, ".local", "bin")
	exe, _ := os.Executable()
	script := func(v string) []byte { return []byte(fakeDunScript(exe, v, startsFile)) }
	dun := filepath.Join(bin, "dun")
	_ = os.MkdirAll(bin, 0o755)
	replaceAt(t, dun, script("v0.19.0"))

	srv, key := updatetest.NewServer(), updatetest.NewKey()
	t.Cleanup(srv.Close)
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	updatetest.Release{Version: "v0.20.3", Platform: plat, Binaries: map[string][]byte{"dun": script("v0.20.3")}}.Publish(srv, key)

	w := &waits{}
	g := newDetGW(t, Config{}, home, uh, bin, nil, func(d *Detector) { d.After = w.after })
	c := &update.Checker{ManifestURL: srv.ManifestURL(), Keys: []update.PublicKey{key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: plat})

	ans, code, raw := updatesOf(t, g, "POST", "/updates/check", "")
	u, ok := installAt(ans, dun)
	if code != 200 || !ok || u.Current != "v0.19.0" || u.State != "available" {
		t.Fatalf("before: %d %s", code, raw)
	}
	probes, id := starts(t, startsFile), u.ID

	// Nothing changed: a stat, no wait, no probe.
	updatesOf(t, g, "GET", "/updates", "")
	g.agents(t)
	if w.count() != 0 || starts(t, startsFile) != probes {
		t.Fatalf("unchanged: %d waits, %d probes", w.count(), starts(t, startsFile)-probes)
	}

	// Installed again at the same path (the same size: the inode and the
	// modification time tell it apart).
	replaceAt(t, dun, script("v0.20.3"))
	ans, _, raw = updatesOf(t, g, "GET", "/updates", "")
	if u, ok = installAt(ans, dun); !ok || u.Current != "v0.20.3" || u.State != "current" || ans.Available != 0 {
		t.Fatalf("after the install: %s", raw)
	}
	if w.count() != 1 || starts(t, startsFile) != probes+1 {
		t.Fatalf("after the install: %d waits, %d probes", w.count(), starts(t, startsFile)-probes)
	}
	if a, ok := agentNamed(g.agents(t), u.ID); !ok || a.Version != "v0.20.3" {
		t.Fatalf("/agents: %+v", a)
	}

	// Still being written at the first look: it waits again, and probes
	// only what it settled as.
	replaceAt(t, dun, script("v0.21.0"))
	w.set(func() { replaceAt(t, dun, script("v0.21.1")) })
	ans, _, raw = updatesOf(t, g, "GET", "/updates", "")
	if u, ok = installAt(ans, dun); !ok || u.Current != "v0.21.1" || u.State != "newer" {
		t.Fatalf("written in two goes: %s", raw)
	}
	if w.count() != 3 || starts(t, startsFile) != probes+2 {
		t.Fatalf("written in two goes: %d waits, %d probes", w.count(), starts(t, startsFile)-probes)
	}

	// Gone: not listed at its old version, not offered.
	if err := os.Remove(dun); err != nil {
		t.Fatal(err)
	}
	ans, _, raw = updatesOf(t, g, "GET", "/updates", "")
	if _, ok = installAt(ans, dun); ok {
		t.Fatalf("a removed dun is listed: %s", raw)
	}
	if _, ok := agentNamed(g.agents(t), id); ok {
		t.Fatal("a removed dun is offered")
	}
}

// A dun whose probe does not answer in time (a busy box) keeps its
// /updates row, at the version its last answer said, with why; the next
// background look probes it again and the row moves on
// (TestReleaseInstallOverAnOldDun under load, i_1mb1vknw0fn6xc6st6j71s).
// The gate: the new file's fake blocks on a FIFO until the test removes it.
func TestUpdatesKeepAnInstallThatDidNotAnswer(t *testing.T) {
	t.Parallel()
	watch := watchEvery(time.Hour) // testlint:timer no tick: the test runs the watcher's look itself
	uh, home := t.TempDir(), t.TempDir()
	startsFile := filepath.Join(t.TempDir(), "starts")
	bin := filepath.Join(uh, ".local", "bin")
	exe, _ := os.Executable()
	dun := filepath.Join(bin, "dun")
	_ = os.MkdirAll(bin, 0o755)
	replaceAt(t, dun, []byte(fakeDunScript(exe, "v0.19.0", startsFile)))

	srv, key := updatetest.NewServer(), updatetest.NewKey()
	t.Cleanup(srv.Close)
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	updatetest.Release{Version: "v0.20.3", Platform: plat, Binaries: map[string][]byte{"dun": []byte(fakeDunScript(exe, "v0.20.3", startsFile))}}.Publish(srv, key)
	g := newDetGW(t, Config{}, home, uh, bin, nil, watch, func(d *Detector) {
		d.Timeout = time.Second // testlint:timer the gated probe's bound: it never answers within it
	})
	c := &update.Checker{ManifestURL: srv.ManifestURL(), Keys: []update.PublicKey{key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: plat})
	if _, code, raw := updatesOf(t, g, "POST", "/updates/check", ""); code != 200 {
		t.Fatalf("check: %d %s", code, raw)
	}
	// Its first probe is bound by the same 1 s: on a busy box (-race, the
	// package's tests in parallel) it may not answer in time either, and
	// the background look probes it again.
	testwait.Until(t, "the row at v0.19.0", 0, func() bool {
		ans, _, _ := updatesOf(t, g, "GET", "/updates", "")
		if u, ok := installAt(ans, dun); ok && u.Current == "v0.19.0" {
			return true
		}
		g.s.watchLook()
		return false
	})

	// Installed again; its probe does not answer.
	gate := filepath.Join(t.TempDir(), "gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	replaceAt(t, dun, []byte("#!/bin/sh\n"+fakeGateEnv+"='"+gate+"' "+strings.TrimPrefix(fakeDunScript(exe, "v0.20.3", startsFile), "#!/bin/sh\n")))
	ans, _, raw := updatesOf(t, g, "GET", "/updates", "")
	u, ok := installAt(ans, dun)
	if !ok || u.Current != "v0.19.0" || !strings.Contains(u.Note, "did not answer initialize within 1s") {
		t.Fatalf("the install that did not answer: %s", raw)
	}

	// It answers again: the background look's probe moves the row on.
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the row at the version it answers", 0, func() bool {
		g.s.watchLook()
		ans, _, _ := updatesOf(t, g, "GET", "/updates", "")
		u, ok := installAt(ans, dun)
		return ok && u.Current == "v0.20.3" && u.State == "current" && !strings.Contains(u.Note, "Not answering")
	})
}
