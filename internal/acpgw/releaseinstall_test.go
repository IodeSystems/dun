package acpgw

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/internal/update/updatetest"
	"github.com/iodesystems/std/testwait"
)

// fixture is an old dun: "dun-v0.19.0" and "dun-v0.20.3" are the real
// releases (internal/testfixture fetched and verified them, on demand, into
// the user's cache: v0.19.0 is from before dun update), "dun-source" a
// source build of an old dun (fakedun_test.go's stand-in). The tests build
// none.
func fixture(t *testing.T, name string) string {
	t.Helper()
	if name == "dun-source" {
		return fakeDun(t, "old-src", filepath.Join(t.TempDir(), "dun"))
	}
	return testfixture.Release(t, strings.TrimPrefix(name, "dun-"))
}

// place copies fixture src to dir/name with mode and returns its path.
func place(t *testing.T, src, dir, name string, mode os.FileMode) string {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil { // past the umask
		t.Fatal(err)
	}
	return p
}

// relFixture is a host with an old release dun (v0.19.0, no dun update)
// and a release of v0.20.3 to install over it: its archive as published,
// in a manifest signed with a test key.
type relFixture struct {
	srv           *updatetest.Server
	key           updatetest.Key
	m             *Managed
	old, new, src []byte
	tgz           []byte // v0.20.3's archive
	plat          string
}

func newRelFixture(t *testing.T, home string) *relFixture {
	t.Helper()
	f := &relFixture{srv: updatetest.NewServer(), key: updatetest.NewKey(), plat: update.Platform(runtime.GOOS, runtime.GOARCH)}
	t.Cleanup(f.srv.Close)
	var err error
	if f.old, err = os.ReadFile(fixture(t, "dun-v0.19.0")); err != nil {
		t.Fatal(err)
	}
	if f.new, err = os.ReadFile(fixture(t, "dun-v0.20.3")); err != nil {
		t.Fatal(err)
	}
	if f.src, err = os.ReadFile(fixture(t, "dun-source")); err != nil {
		t.Fatal(err)
	}
	if f.tgz, err = os.ReadFile(testfixture.ReleaseTarball(t, "v0.20.3")); err != nil {
		t.Fatal(err)
	}
	f.publish()
	f.m = &Managed{Dir: filepath.Join(home, "agents"), Home: home, ManifestURL: f.srv.ManifestURL(), Keys: []update.PublicKey{f.key.Pub},
		Fetch: &update.Fetcher{AllowHTTP: true}, Platform: f.plat}
	return f
}

func (f *relFixture) publish() {
	updatetest.Release{Version: "v0.20.3", Platform: f.plat, Archives: map[string][]byte{"dun": f.tgz}}.Publish(f.srv, f.key)
}

// signWithAnother re-signs the manifest with a key nobody trusts.
func (f *relFixture) signWithAnother() {
	updatetest.Release{Version: "v0.20.3", Platform: f.plat, Archives: map[string][]byte{"dun": f.tgz}}.Publish(f.srv, updatetest.NewKey())
}

func sameBytes(t *testing.T, p string, want []byte) bool {
	t.Helper()
	b, err := os.ReadFile(p)
	return err == nil && bytes.Equal(b, want)
}

// A release dun from before dun update gets Update: dun-acp installs the
// signed release over it (the managed install's checks), the old one kept
// as dun.prev, the mode kept, a running dund asked to move; through a
// symlink when the link leads to the person's own file. Refused: a
// release that does not verify, a folder it can't write, a source build.
func TestReleaseInstallOverAnOldDun(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("installs real releases, 74 MB each (3-8 s): not in -short")
	}
	// The watcher's tick probes again an install whose probe did not
	// answer in time (a busy box): the row after the install is waited for.
	watch := watchEvery(20 * time.Millisecond)
	uh, home := testfixture.ShmDir(t), testfixture.ShmDir(t) // 74 MB binaries, fsynced: on a tmpfs
	f := newRelFixture(t, home)
	bin, links, other, ro, srcDir := filepath.Join(uh, "bin"), filepath.Join(uh, "links"), filepath.Join(uh, "other"), filepath.Join(uh, "ro"), filepath.Join(uh, "src")
	dun := place(t, fixture(t, "dun-v0.19.0"), bin, "dun", 0o750)
	target := place(t, fixture(t, "dun-v0.19.0"), other, "dun", 0o755)
	_ = os.MkdirAll(links, 0o755)
	if err := os.Symlink(target, filepath.Join(links, "dun")); err != nil {
		t.Fatal(err)
	}
	roDun := place(t, fixture(t, "dun-v0.19.0"), ro, "dun", 0o755)
	srcDun := place(t, fixture(t, "dun-source"), srcDir, "dun", 0o755)
	_ = os.Chmod(ro, 0o555)
	t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })

	path := strings.Join([]string{bin, links, ro, srcDir}, string(os.PathListSeparator))
	g := newDetGW(t, Config{}, home, uh, path, f.m, watch)
	var mu sync.Mutex
	var asked []string
	ran := make(chan SelfUpdateRun, 4)
	c := &update.Checker{ManifestURL: f.srv.ManifestURL(), Keys: []update.PublicKey{f.key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: f.plat,
		AskDund: func(exe, ver string) bool { mu.Lock(); asked = append(asked, exe+" "+ver); mu.Unlock(); return true },
		ran:     func(_ string, r SelfUpdateRun) { ran <- r }})
	wait := func() SelfUpdateRun {
		t.Helper()
		return testwait.Recv(t, "the update's end", 0, ran)
	}

	ans, code, raw := updatesOf(t, g, "POST", "/updates/check", "")
	u, ok := installAt(ans, dun)
	if code != 200 || !ok || u.Origin != OriginRelease || u.Action != ActionReleaseInstall || u.State != "available" ||
		u.Current != "v0.19.0" || !strings.Contains(u.Note, "dun.prev") || strings.Contains(u.Note, "has no dun update") {
		t.Fatalf("the old release dun: %d %s", code, raw)
	}
	if s, ok := installAt(ans, srcDun); !ok || s.Origin != OriginSource || s.Action != "" {
		t.Fatalf("the source build: %+v", s)
	}
	press := func(u InstallUpdate) (int, string) {
		_, code, raw := updatesOf(t, g, "POST", "/updates/run", `{"id":"`+u.ID+`"}`)
		return code, raw
	}

	// A release signed with another key: nothing replaced, the run says why.
	f.signWithAnother()
	if code, raw := press(u); code != 200 {
		t.Fatalf("press: %d %s", code, raw)
	}
	if r := wait(); r.State != "failed" || !strings.Contains(r.Error, "key") {
		t.Fatalf("another key: %+v", r)
	}
	if !sameBytes(t, dun, f.old) {
		t.Fatal("a release that did not verify was installed")
	}
	if _, err := os.Stat(dun + ".prev"); err == nil {
		t.Fatal("a .prev without an install")
	}
	_ = os.Remove(update.StateFile(home)) // the bad manifest's seen-state must not block the next
	f.publish()

	// A folder dun-acp can't write: refused at the press.
	if os.Getuid() != 0 {
		ru, _ := installAt(ans, roDun)
		if code, raw := press(ru); code != 409 || !strings.Contains(raw, "dun-acp can't write "+roDun) {
			t.Fatalf("read-only folder: %d %s", code, raw)
		}
	}
	// A source build: never.
	su, _ := installAt(ans, srcDun)
	if code, raw := press(su); code != 409 || !strings.Contains(raw, "does not update") {
		t.Fatalf("source build: %d %s", code, raw)
	}

	// The press: installed, kept, mode kept, dund asked, shown current.
	if code, raw := press(u); code != 200 {
		t.Fatalf("press: %d %s", code, raw)
	}
	r := wait()
	if r.State != "done" || r.To != "v0.20.3" || r.From != "v0.19.0" || r.Prev != dun+".prev" {
		t.Fatalf("run: %+v", r)
	}
	if !sameBytes(t, dun, f.new) || !sameBytes(t, dun+".prev", f.old) {
		t.Fatal("not the verified artifact, or the old one not kept")
	}
	if fi, _ := os.Stat(dun); fi.Mode().Perm() != 0o750 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if left, _ := filepath.Glob(filepath.Join(bin, ".dun*")); len(left) != 0 {
		t.Fatalf("left beside it: %v", left)
	}
	// Its install record followed it into place (docs/notes/build-once-promote.md).
	if rec, ok := update.ReadInstalled(dun); !ok || rec.Release != "v0.20.3" || rec.Build != "v0.20.3" {
		t.Fatalf("install record: %+v %v", rec, ok)
	}
	mu.Lock()
	if len(asked) != 1 || asked[0] != dun+" v0.20.3" {
		t.Fatalf("dund asked: %v", asked)
	}
	mu.Unlock()
	testwait.Until(t, "the installed dun's row, current", 0, func() bool {
		ans, _, raw = updatesOf(t, g, "GET", "/updates", "")
		u, ok = installAt(ans, dun)
		return ok && u.Current == "v0.20.3" && u.State == "current"
	})
	if u.Run == nil || u.Run.State != "done" || u.Run.Prev != dun+".prev" {
		t.Fatalf("after: %s", raw)
	}
	if l, _ := os.ReadFile(filepath.Join(home, "update.log")); !strings.Contains(string(l), "release install "+u.ID) {
		t.Fatalf("update.log: %s", l)
	}

	// Through a symlink: the person's own file it leads to is replaced, the
	// link stays.
	lu, ok := installAt(ans, target)
	if !ok || lu.Action != ActionReleaseInstall {
		t.Fatalf("the linked dun: %s", raw)
	}
	if code, raw := press(lu); code != 200 {
		t.Fatalf("press the link: %d %s", code, raw)
	}
	if r := wait(); r.State != "done" || !sameBytes(t, target, f.new) || !sameBytes(t, target+".prev", f.old) {
		t.Fatalf("the linked dun: %+v", r)
	}
	if fi, err := os.Lstat(filepath.Join(links, "dun")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced, not its file")
	}
}

// What replaceTarget refuses, whoever asks: another user's file (through a
// link), what is not a regular file, a source build, the managed dun.
func TestReplaceTargetRefuses(t *testing.T) {
	t.Parallel()
	uh, home := testfixture.ShmDir(t), testfixture.ShmDir(t)
	f := newRelFixture(t, home)
	src := place(t, fixture(t, "dun-source"), filepath.Join(uh, "src"), "dun", 0o755)
	managed := place(t, fixture(t, "dun-v0.19.0"), filepath.Join(f.m.Dir, "dun", "v0.19.0"), "dun", 0o755)
	links := filepath.Join(uh, "links")
	_ = os.MkdirAll(links, 0o755)
	for name, to := range map[string]string{"dir": uh, "sh": "/bin/sh"} {
		_ = os.Symlink(to, filepath.Join(links, name))
	}
	cases := []struct{ found, want string }{
		{src, "no longer a release build (source)"},
		{managed, "is the managed dun"},
		{filepath.Join(links, "dir"), "not a regular file"},
		{filepath.Join(uh, "nothing"), "no such file"},
	}
	if os.Getuid() != 0 {
		cases = append(cases, struct{ found, want string }{filepath.Join(links, "sh"), "belongs to another user"})
	}
	for _, c := range cases {
		if _, _, err := f.m.replaceTarget(c.found); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.found, err, c.want)
		}
	}
	// ReplaceRelease checks the same before it fetches anything.
	if _, err := f.m.ReplaceRelease(context.Background(), src, "v0.19.0", nil); err == nil || !strings.Contains(err.Error(), "no longer a release build") {
		t.Fatalf("ReplaceRelease over a source build: %v", err)
	}
	if !sameBytes(t, src, f.src) {
		t.Fatal("the source build was touched")
	}
}

// Update automatically for a dun from before dun update: the release is
// installed over it by the timer's step, never with dun's /upgrade off.
func TestAutoUpdatesInstallOverAnOldDun(t *testing.T) {
	t.Parallel()
	uh, home := testfixture.ShmDir(t), testfixture.ShmDir(t)
	f := newRelFixture(t, home)
	dun := place(t, fixture(t, "dun-v0.19.0"), filepath.Join(uh, "bin"), "dun", 0o755)
	if err := editUpdateSettings(home, func(st *updateSettings) { st.Auto["dun.bin"] = AutoInstall{Path: dun, On: true} }); err != nil {
		t.Fatal(err)
	}
	off := true
	var asked []string
	a := &AutoUpdates{Home: home, Latest: "v0.20.3", Logf: t.Logf, Off: func() bool { return off },
		Install: InstallRelease(f.m, func(exe, ver string) bool { asked = append(asked, exe+" "+ver); return true })}
	if ran := a.Do(context.Background()); len(ran) != 0 || !sameBytes(t, dun, f.old) {
		t.Fatalf("/upgrade off: ran %v", ran)
	}
	off = false
	ran := a.Do(context.Background())
	if r := ran["dun.bin"]; r.State != "done" || r.To != "v0.20.3" || !r.Auto || r.Prev != dun+".prev" {
		t.Fatalf("ran %+v", ran)
	}
	if !sameBytes(t, dun, f.new) || !sameBytes(t, dun+".prev", f.old) || len(asked) != 1 {
		t.Fatalf("not installed (asked %v)", asked)
	}
	if st := loadUpdateSettings(home); st.Auto["dun.bin"].Last == nil || st.Auto["dun.bin"].Last.To != "v0.20.3" {
		t.Fatalf("last run: %+v", st.Auto["dun.bin"])
	}
	// Now the newest: nothing runs.
	if ran := a.Do(context.Background()); len(ran) != 0 {
		t.Fatalf("again: %v", ran)
	}
}

// The gateway's own install shows the row at what it installed (its
// install record's build) when the new file's probe does not answer in
// time: not the replaced file's version as "available" beside a finished
// run. The gate: the new file's fake blocks on a FIFO.
func TestReleaseInstallShowsWhatItInstalled(t *testing.T) {
	t.Parallel()
	watch := watchEvery(time.Hour) // testlint:timer no tick: the probe stays blocked until the test looks
	uh, home := t.TempDir(), t.TempDir()
	self, _ := os.Executable()
	gate := filepath.Join(t.TempDir(), "gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	// A release dun from before dun update, and a release whose dun's
	// probe blocks on the gate; both with a release build's information.
	script := func(v, env string) []byte {
		return []byte("#!/bin/sh\n# a fake release dun\n" + env + fakeDunEnvVar + "='" + v + "' " + fakeDunExeEnv + "=\"$0\" exec '" + self + "' \"$@\"\n")
	}
	rel := fakeDunKinds["rel"].build
	bin := filepath.Join(uh, "bin")
	dun := updatetest.FakeBuild(t, filepath.Join(bin, "dun"), script("v0.19.0", ""), rel)
	gated := script("v0.20.3", fakeGateEnv+"='"+gate+"' ")
	updatetest.FakeBuild(t, filepath.Join(t.TempDir(), "dun"), gated, rel)

	srv, key := updatetest.NewServer(), updatetest.NewKey()
	t.Cleanup(srv.Close)
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	updatetest.Release{Version: "v0.20.3", Platform: plat, Binaries: map[string][]byte{"dun": gated}}.Publish(srv, key)
	m := &Managed{Dir: filepath.Join(home, "agents"), Home: home, ManifestURL: srv.ManifestURL(), Keys: []update.PublicKey{key.Pub},
		Fetch: &update.Fetcher{AllowHTTP: true}, Platform: plat}
	g := newDetGW(t, Config{}, home, uh, bin, m, watch, func(d *Detector) {
		d.Timeout = time.Second // testlint:timer the gated probe's bound: it never answers within it
	})
	ran := make(chan SelfUpdateRun, 1)
	c := &update.Checker{ManifestURL: srv.ManifestURL(), Keys: []update.PublicKey{key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: plat, ran: func(_ string, r SelfUpdateRun) { ran <- r }})

	if _, code, raw := updatesOf(t, g, "POST", "/updates/check", ""); code != 200 {
		t.Fatalf("check: %d %s", code, raw)
	}
	// The old dun's probe is bound by the same 1 s: on a busy box (-race,
	// the package's tests in parallel) it may not answer in time, and the
	// background look probes it again.
	var u InstallUpdate
	testwait.Until(t, "the old dun's row", 0, func() bool {
		ans, _, _ := updatesOf(t, g, "GET", "/updates", "")
		var ok bool
		if u, ok = installAt(ans, dun); ok && u.Current == "v0.19.0" {
			return true
		}
		g.s.watchLook()
		return false
	})
	if u.Action != ActionReleaseInstall {
		t.Fatalf("before: %+v", u)
	}
	if _, code, raw := updatesOf(t, g, "POST", "/updates/run", `{"id":"`+u.ID+`"}`); code != 200 {
		t.Fatalf("press: %d %s", code, raw)
	}
	if r := testwait.Recv(t, "the install's end", 0, ran); r.State != "done" || r.To != "v0.20.3" {
		t.Fatalf("run: %+v", r)
	}
	ans, _, raw := updatesOf(t, g, "GET", "/updates", "")
	if u, ok := installAt(ans, dun); !ok || u.Current != "v0.20.3" || u.State != "current" || !strings.Contains(u.Note, "Not answering") {
		t.Fatalf("after the install, its probe blocked: %s", raw)
	}
}
