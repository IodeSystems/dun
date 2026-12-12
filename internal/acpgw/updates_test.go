package acpgw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/update"
)

// The fake duns these tests run are tools/testfixtures' (fakeDunJob and
// beside it): a Go program, so its build info is real (release, go
// install, source). --version prints its version; update is a fake of
// dun's own updater (it moves to the version in <exe>.to, writes
// <exe>.version and logs to <exe>.runs); anything else runs this test
// binary ($ACPGW_FAKE_DUN_AGENT, TestMain) as the fake ACP agent at its
// version. A test that lets one write beside itself runs a copy.

// fakeDun is the fixture name, copied to dst when dst is not "".
func fakeDun(t *testing.T, name, dst string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("runs the fake dun builds")
	}
	if dst == "" {
		return testfixture.Path(t, name)
	}
	return testfixture.Copy(t, name, dst)
}

// What each kind of install is, and what the desk is offered for it.
func TestInstallUpdateOrigins(t *testing.T) {
	tmp := t.TempDir()
	rel := fakeDun(t, "acpgw-fakedun-rel", "")
	gi := fakeDun(t, "acpgw-fakedun-gi", "")
	plain := fakeDun(t, "acpgw-fakedun-plain", "")
	// Built from a modified git checkout, stamped with it (-X main.srcDir).
	src := fakeDun(t, "acpgw-fakedun-src", "")
	co := testfixture.Fact(t, "acpgw-fakedun-src", "srcdir")
	script := filepath.Join(tmp, "script", "dun")
	_ = os.MkdirAll(filepath.Dir(script), 0o755)
	_ = os.WriteFile(script, []byte("#!/bin/sh\necho hi\n"), 0o755)
	launcher := filepath.Join(tmp, "launch", "dun")
	_ = os.MkdirAll(filepath.Dir(launcher), 0o755)
	_ = os.WriteFile(launcher, []byte("#!/bin/sh\n# dun launcher\nexec x\n"), 0o755)

	auto := map[string]AutoInstall{"rel": {On: true}, "gi": {On: true}}
	for _, c := range []struct {
		id, path, version, latest string
		source                    string
		origin, state, action     string
		cmd                       string // a prefix
		eligible, auto            bool
	}{
		{id: "rel", path: rel, version: "v0.20.0", latest: "v0.21.0", origin: OriginRelease, state: "available", action: "self-update", cmd: rel + " update", eligible: true, auto: true},
		{id: "relcur", path: rel, version: "v0.21.0", latest: "v0.21.0", origin: OriginRelease, state: "current", action: "self-update", eligible: true},
		{id: "relold", path: rel, version: "v0.19.0", latest: "v0.21.0", origin: OriginRelease, state: "available", cmd: "dun", eligible: true},
		{id: "reldev", path: rel, version: "v0.22.0", latest: "v0.21.0", origin: OriginRelease, state: "newer", action: "self-update", eligible: true},
		{id: "gi", path: gi, version: "v1.2.3", latest: "v1.3.0", origin: OriginGoInstall, state: "available", cmd: "go install example.com/fakedun/cmd/dun@v1.3.0"},
		{id: "src", path: src, version: "v0.19.0-27-gabcdef1-dirty", latest: "v0.21.0", origin: OriginSource, state: "source"},
		{id: "plain", path: plain, version: "dev", latest: "v0.21.0", origin: OriginUnknown, state: "unknown"},
		{id: "script", path: script, version: "v0.18.0", latest: "v0.21.0", origin: OriginUnknown, state: "available"},
		{id: "launch", path: launcher, version: "v0.18.0", latest: "v0.21.0", origin: OriginLauncher, state: "source"},
		{id: "managed", path: rel, version: "v0.20.0", latest: "v0.21.0", source: SourceManaged, origin: OriginManaged, state: "available", action: "install"},
		{id: "nolatest", path: rel, version: "v0.20.0", latest: "", origin: OriginRelease, state: "unknown", action: "self-update", eligible: true},
	} {
		src := c.source
		if src == "" {
			src = SourcePATH
		}
		u := installUpdate(Detected{ID: c.id, Kind: "dun", Source: src, Path: c.path, Version: c.version, Label: c.id}, c.latest, auto, false)
		if u.Origin != c.origin || u.State != c.state || u.Action != c.action || !strings.HasPrefix(u.Command, c.cmd) || u.AutoEligible != c.eligible || u.Auto != c.auto {
			t.Errorf("%s: %+v", c.id, u)
		}
		if c.id == "src" && (!u.Modified || len(u.Revision) != 7 || u.SrcDir != co || !strings.Contains(u.Note, "Built from source ("+u.Revision+", modified)") || !strings.Contains(u.Command, "git pull")) {
			t.Errorf("source build: %+v", u)
		}
		if c.id == "gi" && u.Command != "go install example.com/fakedun/cmd/dun@v1.3.0" {
			t.Errorf("go install: %q", u.Command)
		}
	}
	// A file at a Homebrew path is told brew's command, whatever it is.
	if u := installUpdate(Detected{ID: "b", Kind: "dun", Path: "/opt/homebrew/bin/dun", Version: "v0.1.0"}, "v0.21.0", nil, true); u.Origin != OriginHomebrew || u.Command != "brew upgrade dun" || u.Action != "" {
		t.Errorf("homebrew: %+v", u)
	}
}

// The gateway's /updates over a host with a managed dun, a release dun and
// a source build: the check, the badge's count, the actions each origin
// allows, Update automatically, and a release that does not verify.
func TestUpdatesRoutes(t *testing.T) {
	uh, home := t.TempDir(), t.TempDir()
	starts := filepath.Join(t.TempDir(), "starts")
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	relDir, srcDir := filepath.Join(uh, "rel"), filepath.Join(uh, "src")
	relDun := fakeDun(t, "acpgw-fakedun-rel", filepath.Join(relDir, "dun")) // v0.20.0
	_ = os.WriteFile(relDun+".to", []byte("v0.21.0"), 0o644)
	srcDun := fakeDun(t, "acpgw-fakedun-src-routes", filepath.Join(srcDir, "dun")) // v0.19.0-27-gabcdef1, srcDir /the/checkout

	g := newDetGW(t, Config{}, home, uh, relDir+string(os.PathListSeparator)+srcDir, m)
	rel.publish(t, "v0.20.0", starts, nil)
	if _, code, body := g.do(t, "POST", "/agents/install", `{"kind":"dun"}`); code != 200 {
		t.Fatalf("install: %d %s", code, body)
	}
	if a := waitInstall(t, g); a.Install.State != "done" {
		t.Fatalf("managed: %+v", a.Install)
	}
	g.s.Version, g.s.Release = "v0.20.0", true
	c := &update.Checker{ManifestURL: rel.srv.URL + "/dun-manifest.json", Keys: []update.PublicKey{rel.pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: update.Platform(runtime.GOOS, runtime.GOARCH), Env: cleanEnv(os.Environ())})

	upd := func(method, path, body string) (UpdatesAnswer, int, string) {
		t.Helper()
		_, code, raw := g.do(t, method, path, body)
		var ans UpdatesAnswer
		_ = json.Unmarshal([]byte(raw), &ans)
		return ans, code, raw
	}
	byOrigin := func(ans UpdatesAnswer) map[string]InstallUpdate {
		out := map[string]InstallUpdate{}
		for _, u := range ans.Installs {
			out[u.Origin] = u
		}
		return out
	}
	rel.publish(t, "v0.21.0", starts, nil)
	ans, code, raw := upd("POST", "/updates/check", "")
	if code != 200 || ans.Release != "v0.21.0" || ans.Error != "" {
		t.Fatalf("check: %d %s", code, raw)
	}
	ins := byOrigin(ans)
	if len(ins) != 3 || ins[OriginManaged].State != "available" || ins[OriginRelease].State != "available" || ins[OriginRelease].Action != "self-update" ||
		ins[OriginSource].State != "source" || ins[OriginSource].Action != "" || ans.Available != 2 {
		t.Fatalf("installs: %s", raw)
	}
	// dun-acp's own: this manifest has no dun-acp; no timer here.
	if ans.Self.Current != "v0.20.0" || ans.Self.State != "unknown" || ans.Self.Auto || ans.Self.Command != "dun-acp update" {
		t.Fatalf("self: %+v", ans.Self)
	}
	if a := g.agents(t); a.Updates == nil || a.Updates.Available != 2 {
		t.Fatalf("/agents' summary: %+v", a.Updates)
	}

	// Update automatically: a release dun's only; kept in the home.
	if _, code, _ := upd("POST", "/updates/auto", `{"id":"`+ins[OriginSource].ID+`","on":true}`); code != 400 {
		t.Fatalf("auto on a source build: %d", code)
	}
	if _, code, _ := upd("POST", "/updates/auto", `{"id":"`+ins[OriginManaged].ID+`","on":true}`); code != 400 {
		t.Fatalf("auto on the managed dun: %d", code)
	}
	if ans, code, raw := upd("POST", "/updates/auto", `{"id":"`+ins[OriginRelease].ID+`","on":true}`); code != 200 || !byOrigin(ans)[OriginRelease].Auto {
		t.Fatalf("auto on: %d %s", code, raw)
	}
	if st := loadUpdateSettings(home); !st.Auto[ins[OriginRelease].ID].On || st.Auto[ins[OriginRelease].ID].Path != relDun {
		t.Fatalf("settings: %+v", st)
	}

	// Nothing to run for a source build.
	if _, code, raw := upd("POST", "/updates/run", `{"id":"`+ins[OriginSource].ID+`"}`); code != 409 || !strings.Contains(raw, "does not update") {
		t.Fatalf("run a source build: %d %s", code, raw)
	}
	if b, err := os.ReadFile(srcDun + ".runs"); err == nil {
		t.Fatalf("the source build ran: %s", b)
	}

	// The release dun: its own dun update, as the user, in the background.
	if _, code, raw := upd("POST", "/updates/run", `{"id":"`+ins[OriginRelease].ID+`"}`); code != 200 {
		t.Fatalf("run: %d %s", code, raw)
	}
	var r InstallUpdate
	testwait.Within(0, func() bool {
		ans, _, _ = upd("GET", "/updates", "")
		r = byOrigin(ans)[OriginRelease]
		return r.Run != nil && r.Run.State != "running"
	})
	if r.Run == nil || r.Run.State != "done" || r.Run.To != "v0.21.0" || r.Run.From != "v0.20.0" {
		t.Fatalf("release run: %+v", r.Run)
	}
	if b, _ := os.ReadFile(relDun + ".runs"); strings.TrimSpace(string(b)) != "update --json" {
		t.Fatalf("invoked as %q", b)
	}
	testwait.Within(0, func() bool { // the refresh after it
		if r.State == "current" {
			return true
		}
		ans, _, _ = upd("GET", "/updates", "")
		r = byOrigin(ans)[OriginRelease]
		return r.State == "current"
	})
	if r.State != "current" || r.Current != "v0.21.0" || ans.Available != 1 {
		t.Fatalf("after: %+v (%d available)", r, ans.Available)
	}
	if l, _ := os.ReadFile(filepath.Join(home, "update.log")); !strings.Contains(string(l), "updated v0.20.0 to v0.21.0") {
		t.Fatalf("update.log: %s", l)
	}
	if st := loadUpdateSettings(home); st.Auto[r.ID].Last == nil || st.Auto[r.ID].Last.To != "v0.21.0" {
		t.Fatalf("last run not kept: %+v", st)
	}

	// The managed dun: dun-acp's own install, the same as the timer's.
	if _, code, raw := upd("POST", "/updates/run", `{"id":"`+ins[OriginManaged].ID+`"}`); code != 200 {
		t.Fatalf("run managed: %d %s", code, raw)
	}
	waitInstall(t, g)
	ans, _, _ = upd("GET", "/updates", "")
	if mu := byOrigin(ans)[OriginManaged]; mu.State != "current" || mu.Current != "v0.21.0" || ans.Available != 0 {
		t.Fatalf("managed after: %+v (%d)", mu, ans.Available)
	}

	// A release signed with another key: no update info, not wrong info.
	other := newRelease(t)
	rel.mu.Lock()
	rel.files["/dun-manifest.json.minisig"] = []byte(update.Sign(other.priv, other.pub.ID, rel.files["/dun-manifest.json"], "dun v0.21.0 manifest"))
	rel.mu.Unlock()
	c.Now = func() time.Time { return time.Now().Add(update.MinForced) } // Force waits a minute between checks
	ans, _, raw = upd("POST", "/updates/check", "")
	if ans.Release != "" || ans.Error == "" || ans.Available != 0 {
		t.Fatalf("bad signature: %s", raw)
	}
	for _, u := range ans.Installs {
		if u.State != "unknown" && u.State != "source" {
			t.Fatalf("bad signature, %s: %+v", u.ID, u)
		}
	}
}

// The update timer's step: dun update for a release dun whose Update
// automatically is on, and only when the release is newer.
func TestAutoUpdates(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	on := fakeDun(t, "acpgw-fakedun-rel", filepath.Join(dir, "on", "dun")) // v0.20.0
	off := fakeDun(t, "acpgw-fakedun-rel", filepath.Join(dir, "off", "dun"))
	src := fakeDun(t, "acpgw-fakedun-src-auto", filepath.Join(dir, "src", "dun")) // v0.20.0, srcDir /c
	for _, p := range []string{on, off, src} {
		_ = os.WriteFile(p+".to", []byte("v0.21.0"), 0o644)
	}
	if err := editUpdateSettings(home, func(st *updateSettings) {
		st.Auto["on"] = AutoInstall{Path: on, On: true}
		st.Auto["off"] = AutoInstall{Path: off, On: false}
		st.Auto["src"] = AutoInstall{Path: src, On: true} // written by hand: never run
	}); err != nil {
		t.Fatal(err)
	}
	if !AnyAutoUpdate(home) {
		t.Fatal("AnyAutoUpdate")
	}
	var logs []string
	off_ := true
	a := &AutoUpdates{Home: home, Latest: "v0.21.0", Logf: func(f string, args ...any) { logs = append(logs, f) }, Off: func() bool { return off_ }}
	// dun's /upgrade off: Update automatically runs nothing, even with a newer release.
	if ran := a.Do(context.Background()); len(ran) != 0 {
		t.Fatalf("/upgrade off, ran %v", ran)
	}
	off_ = false
	a.Latest = "v0.20.0"
	if ran := a.Do(context.Background()); len(ran) != 0 {
		t.Fatalf("nothing newer, ran %v", ran)
	}
	a.Latest = "v0.21.0"
	ran := a.Do(context.Background())
	if len(ran) != 1 || ran["on"].State != "done" || ran["on"].To != "v0.21.0" || !ran["on"].Auto {
		t.Fatalf("ran %+v", ran)
	}
	for _, p := range []string{off, src} {
		if _, err := os.Stat(p + ".runs"); err == nil {
			t.Fatalf("%s was run", p)
		}
	}
	if st := loadUpdateSettings(home); st.Auto["on"].Last == nil || st.Auto["on"].Last.To != "v0.21.0" || !st.Auto["on"].On {
		t.Fatalf("settings after: %+v", st.Auto["on"])
	}
	// Now current: not run again.
	if ran := a.Do(context.Background()); len(ran) != 0 {
		t.Fatalf("again: %v", ran)
	}
	if b, _ := os.ReadFile(on + ".runs"); strings.Count(string(b), "\n") != 1 {
		t.Fatalf("runs: %q", b)
	}
}

// dun update's answer, read: an older dun's refusal says what it lacks.
func TestRunDunUpdateOld(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "dun")
	_ = os.WriteFile(p, []byte("#!/bin/sh\necho 'dun: unknown command \"update\" — for a headless task: dun -p \"update\"' >&2\nexit 2\n"), 0o755)
	r := RunDunUpdate(context.Background(), p, nil)
	if r.State != "failed" || !strings.Contains(r.Error, "has no dun update") {
		t.Fatalf("%+v", r)
	}
}
