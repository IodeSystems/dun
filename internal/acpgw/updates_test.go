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

	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// The fake duns these tests run are fakedun_test.go's: this test binary
// as a dun of each kind, with that kind's build information.

// What each kind of install is, and what the desk is offered for it.
func TestInstallUpdateOrigins(t *testing.T) {
	tmp := t.TempDir()
	rel := fakeDun(t, "rel", filepath.Join(tmp, "rel", "dun"))
	gi := fakeDun(t, "gi", filepath.Join(tmp, "gi", "dun"))
	plain := fakeDun(t, "plain", filepath.Join(tmp, "plain", "dun"))
	// Built from a modified git checkout, stamped with it (-X main.srcDir).
	src := fakeDun(t, "src", filepath.Join(tmp, "src", "dun"))
	co := fakeDunCheckout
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
		u := installUpdate(Detected{ID: c.id, Kind: "dun", Source: src, Path: c.path, Version: c.version, Label: c.id}, "", c.latest, auto, false)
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
	if u := installUpdate(Detected{ID: "b", Kind: "dun", Path: "/opt/homebrew/bin/dun", Version: "v0.1.0"}, "", "v0.21.0", nil, true); u.Origin != OriginHomebrew || u.Command != "brew upgrade dun" || u.Action != "" {
		t.Errorf("homebrew: %+v", u)
	}
}

// The gateway's /updates over a host with a managed dun, a release dun and
// a source build: the check, the badge's count, the actions each origin
// allows, Update automatically, and a release that does not verify.
func TestUpdatesRoutes(t *testing.T) {
	t.Parallel()
	uh, home := t.TempDir(), t.TempDir()
	starts := filepath.Join(t.TempDir(), "starts")
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	relDir, srcDir := filepath.Join(uh, "rel"), filepath.Join(uh, "src")
	relDun := fakeDun(t, "rel", filepath.Join(relDir, "dun")) // v0.20.0
	_ = os.WriteFile(relDun+".to", []byte("v0.21.0"), 0o644)
	srcDun := fakeDun(t, "src-routes", filepath.Join(srcDir, "dun")) // v0.19.0-27-gabcdef1, srcDir /the/checkout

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
	// A release gateway: every row on release, the beta never looked at.
	if ins[OriginManaged].Channel != update.ChannelRelease || ins[OriginRelease].Channel != update.ChannelRelease || ans.Beta != "" {
		t.Fatalf("channels: %s", raw)
	}
	// dun-acp's own: this manifest has no dun-acp; no timer here.
	if ans.Self.Current != "v0.20.0" || ans.Self.State != "unknown" || ans.Self.Auto || ans.Self.Command != "dun-acp update" {
		t.Fatalf("self: %+v", ans.Self)
	}
	if a := g.agents(t); a.Updates == nil || a.Updates.Available != 2 {
		t.Fatalf("/agents' summary: %+v", a.Updates)
	}
	// The query updates and the mutation checkUpdates answer what GET
	// /updates does (apiops.go).
	_, _, now := upd("GET", "/updates", "")
	sameJSON(t, "updates", []byte(now), mustFields(t, g.hs, updatesDoc, nil)["updates"])
	sameJSON(t, "checkUpdates", []byte(now), mustFields(t, g.hs, `mutation { dun { v1 { checkUpdates { ...U } } } }`+updatesFrag, nil)["checkUpdates"])

	// Update automatically: a release dun's only; kept in the home.
	if _, code, raw := upd("POST", "/updates/auto", `{"id":"`+ins[OriginSource].ID+`","on":true}`); code != 400 {
		t.Fatalf("auto on a source build: %d", code)
	} else if _, msg, code := op(t, g.hs, `mutation($b: dun_UpdateActInput) { dun { v1 { setUpdateAuto(body: $b) { available } } } }`,
		map[string]any{"b": map[string]any{"id": ins[OriginSource].ID, "on": true}}, "setUpdateAuto"); code != 400 || msg != strings.TrimSpace(raw) {
		t.Fatalf("the mutation setUpdateAuto on a source build: %d %q; the route's %q", code, msg, raw)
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
	if _, msg, code := op(t, g.hs, `mutation($b: dun_UpdateActInput) { dun { v1 { runUpdate(body: $b) { available } } } }`,
		map[string]any{"b": map[string]any{"id": ins[OriginSource].ID}}, "runUpdate"); code != 409 || !strings.Contains(msg, "does not update") {
		t.Fatalf("the mutation runUpdate on a source build: %d %s", code, msg)
	}
	_, code, raw = g.do(t, "POST", "/updates/self", "")
	if _, msg, ocode := op(t, g.hs, `mutation { dun { v1 { updateSelf { available } } } }`, nil, "updateSelf"); code != 409 || ocode != 409 || msg != strings.TrimSpace(raw) {
		t.Fatalf("self with no timer: route %d %s; the mutation %d %s", code, raw, ocode, msg)
	}
	if b, err := os.ReadFile(srcDun + ".runs"); err == nil {
		t.Fatalf("the source build ran: %s", b)
	}

	// The release dun: its own dun update, as the user, in the background.
	if _, code, raw := upd("POST", "/updates/run", `{"id":"`+ins[OriginRelease].ID+`"}`); code != 200 {
		t.Fatalf("run: %d %s", code, raw)
	}
	var r InstallUpdate
	testwait.Eventually(t, func() bool {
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
	testwait.Eventually(t, func() bool { // the refresh after it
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

	// A switch of channel on a dun whose dun update has no --channel (Carl
	// 2026-12-17, on his Mac: the gateway logged the failure, the desk hung):
	// the run ends, failed, on the row, and the next press is taken.
	_ = os.WriteFile(relDun+".nochannel", nil, 0o644)
	for i := 0; i < 2; i++ {
		if i == 0 {
			if _, code, raw := upd("POST", "/updates/channel", `{"id":"`+r.ID+`","channel":"release"}`); code != 200 {
				t.Fatalf("switch %d: %d %s", i, code, raw)
			}
		} else { // the second by the mutation: the same run, the same end
			mustFields(t, g.hs, `mutation($b: dun_UpdateActInput) { dun { v1 { setUpdateChannel(body: $b) { available } } } }`,
				map[string]any{"b": map[string]any{"id": r.ID, "channel": "release"}})
		}
		testwait.Until(t, "the switch's end", 0, func() bool {
			ans, _, _ = upd("GET", "/updates", "")
			r = byOrigin(ans)[OriginRelease]
			return r.Run != nil && r.Run.State != "running"
		})
		if r.Run.State != "failed" || !strings.Contains(r.Run.Error, "has no --channel") || r.Run.Channel != update.ChannelRelease {
			t.Fatalf("switch %d: %+v", i, r.Run)
		}
	}
	_ = os.Remove(relDun + ".nochannel")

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

// A dun the person turned off on this host is not offered an update: its
// row is out of /updates' installs and out of the badge's count, and both
// are back when it is shown again (docs/dun-acp.md "A window per host").
func TestUpdatesSkipHiddenDuns(t *testing.T) {
	t.Parallel()
	uh, home := t.TempDir(), t.TempDir()
	starts := filepath.Join(t.TempDir(), "starts")
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	relDir := filepath.Join(uh, "rel")
	relDun := fakeDun(t, "rel", filepath.Join(relDir, "dun")) // v0.20.0
	_ = os.WriteFile(relDun+".to", []byte("v0.21.0"), 0o644)

	g := newDetGW(t, Config{}, home, uh, relDir, m)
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
	rel.publish(t, "v0.21.0", starts, nil)
	ans, code, raw := upd("POST", "/updates/check", "")
	if code != 200 || ans.Release != "v0.21.0" || len(ans.Installs) != 2 || ans.Available != 2 {
		t.Fatalf("check: %d %s", code, raw)
	}
	var relID string
	for _, u := range ans.Installs {
		if u.Origin == OriginRelease {
			relID = u.ID
		}
	}
	if relID == "" {
		t.Fatalf("no release dun: %s", raw)
	}

	// Turned off: the row is not offered and the badge drops by one.
	if err := g.s.SetHidden(context.Background(), relID, true); err != nil {
		t.Fatalf("hide: %v", err)
	}
	ans, code, raw = upd("GET", "/updates", "")
	if code != 200 || len(ans.Installs) != 1 || ans.Installs[0].ID == relID || ans.Available != 1 {
		t.Fatalf("hidden: %d %s", code, raw)
	}
	if a := g.agents(t); a.Updates == nil || a.Updates.Available != 1 {
		t.Fatalf("/agents' badge: %+v", a.Updates)
	}

	// Shown again: both are offered, and the count is back.
	if err := g.s.SetHidden(context.Background(), relID, false); err != nil {
		t.Fatalf("show: %v", err)
	}
	ans, code, raw = upd("GET", "/updates", "")
	if code != 200 || len(ans.Installs) != 2 || ans.Available != 2 {
		t.Fatalf("shown again: %d %s", code, raw)
	}
	if a := g.agents(t); a.Updates == nil || a.Updates.Available != 2 {
		t.Fatalf("/agents' badge after: %+v", a.Updates)
	}
}

// The update timer's step: dun update for a release dun whose Update
// automatically is on, and only when the release is newer.
func TestAutoUpdates(t *testing.T) {
	t.Parallel()
	home, dir := t.TempDir(), t.TempDir()
	on := fakeDun(t, "rel", filepath.Join(dir, "on", "dun")) // v0.20.0
	off := fakeDun(t, "rel", filepath.Join(dir, "off", "dun"))
	src := fakeDun(t, "src-auto", filepath.Join(dir, "src", "dun")) // v0.20.0, srcDir /c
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
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "dun")
	_ = os.WriteFile(p, []byte("#!/bin/sh\necho 'dun: unknown command \"update\" — for a headless task: dun -p \"update\"' >&2\nexit 2\n"), 0o755)
	r := RunDunUpdate(context.Background(), p, nil)
	if r.State != "failed" || !strings.Contains(r.Error, "has no dun update") {
		t.Fatalf("%+v", r)
	}
}

// Each install is compared with the newest build of the channel it
// follows: an unstable build with the unstable channel, a release build
// with the release.
func TestInstallUpdateChannels(t *testing.T) {
	rel := fakeDun(t, "rel", filepath.Join(t.TempDir(), "dun"))
	const b1, b2 = "v0.24.3-dev.459.g1a2b3c4", "v0.24.3-dev.470.gdef5678"
	if ch := installChannel(Detected{Version: b1}, nil, ""); ch != update.ChannelUnstable {
		t.Fatalf("a beta build's channel: %q", ch)
	}
	if ch := installChannel(Detected{Version: "v0.24.2"}, nil, ""); ch != update.ChannelRelease {
		t.Fatalf("a release build's channel: %q", ch)
	}
	// dun update --channel recorded in dun's home: what both follow.
	dunHome := t.TempDir()
	if err := update.SetChannel(dunHome, update.ChannelUnstable); err != nil {
		t.Fatal(err)
	}
	if ch := installChannel(Detected{Version: "v0.24.2"}, nil, dunHome); ch != update.ChannelUnstable {
		t.Fatalf("a release build switched to beta: %q", ch)
	}
	_ = update.SetChannel(dunHome, update.ChannelRelease)
	if ch := installChannel(Detected{Version: b1}, nil, dunHome); ch != update.ChannelRelease {
		t.Fatalf("a beta build switched to release: %q", ch)
	}
	for _, c := range []struct {
		id, version, channel, latest, source string
		state, action                        string
		eligible                             bool
	}{
		// A beta dun is offered the newer beta: its dun update follows beta.
		{id: "beta-behind", version: b1, channel: update.ChannelUnstable, latest: b2, state: "available", action: "self-update"},
		// The newest beta is current, though a release (v0.25.0) is newer.
		{id: "beta-newest", version: b2, channel: update.ChannelUnstable, latest: b2, state: "current", action: "self-update"},
		// The managed dun on a beta gateway: its install, against the beta.
		{id: "managed-beta", version: b1, channel: update.ChannelUnstable, latest: b2, source: SourceManaged, state: "available", action: "install"},
		{id: "managed-beta-newest", version: b2, channel: update.ChannelUnstable, latest: b2, source: SourceManaged, state: "current", action: "install"},
		// A release dun: unchanged, against the release.
		{id: "release", version: "v0.24.2", channel: update.ChannelRelease, latest: "v0.25.0", state: "available", action: "self-update", eligible: true},
	} {
		src := c.source
		if src == "" {
			src = SourcePATH
		}
		u := installUpdate(Detected{ID: c.id, Kind: "dun", Source: src, Path: rel, Version: c.version, Label: c.id}, c.channel, c.latest, nil, true)
		if u.State != c.state || u.Action != c.action || u.Channel != c.channel || u.AutoEligible != c.eligible || u.Latest != c.latest {
			t.Errorf("%s: %+v", c.id, u)
		}
	}
	if d := describeRun(SelfUpdateRun{State: "current", From: b2, Channel: update.ChannelUnstable}); d != b2+" is the newest unstable build" {
		t.Errorf("describeRun: %q", d)
	}
}

// A beta gateway (Carl 2026-12-17: the desk offered a beta dun v0.25.0, and
// Update did nothing visible): the managed dun, a beta dun on PATH and
// dun-acp itself are compared with the newest beta, not the newer release;
// a press that finds the newest beta says so; a new beta is offered.
func TestUpdatesUnstableChannel(t *testing.T) {
	t.Parallel()
	uh, home := t.TempDir(), t.TempDir()
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	m.UnstableURL, m.Version = rel.srv.URL+"/download/unstable/"+update.UnstableManifestName, "v0.24.3-dev.459.g1a2b3c4"
	const b1, b2 = "v0.24.3-dev.459.g1a2b3c4", "v0.24.3-dev.470.gdef5678"
	rel.publish(t, "v0.25.0", "", nil)
	rel.publishUnstable(b1)
	relDir := filepath.Join(uh, "rel")
	betaDun := fakeDun(t, "rel", filepath.Join(relDir, "dun"))
	_ = os.WriteFile(betaDun+".version", []byte(b1), 0o644)

	g := newDetGW(t, Config{}, home, uh, relDir, m)
	if _, code, body := g.do(t, "POST", "/agents/install", `{"kind":"dun"}`); code != 200 {
		t.Fatalf("install: %d %s", code, body)
	}
	if a := waitInstall(t, g); a.Install.State != "done" || a.Install.Version != b1 {
		t.Fatalf("managed: %+v", a.Install)
	}
	g.s.Version, g.s.Release = b1, false
	c := &update.Checker{ManifestURL: rel.srv.URL + "/dun-manifest.json", Keys: []update.PublicKey{rel.pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	bc := &update.Checker{Channel: update.ChannelUnstable, UnstableURL: m.UnstableURL, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Unstable: bc, Platform: update.Platform(runtime.GOOS, runtime.GOARCH), Env: cleanEnv(os.Environ())})

	upd := func(method, path, body string) (UpdatesAnswer, string) {
		t.Helper()
		_, code, raw := g.do(t, method, path, body)
		if code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, code, raw)
		}
		var ans UpdatesAnswer
		_ = json.Unmarshal([]byte(raw), &ans)
		return ans, raw
	}
	byOrigin := func(ans UpdatesAnswer) map[string]InstallUpdate {
		out := map[string]InstallUpdate{}
		for _, u := range ans.Installs {
			out[u.Origin] = u
		}
		return out
	}
	var ans UpdatesAnswer
	var raw string
	upd("POST", "/updates/check", "")
	testwait.Until(t, "the beta's check", 0, func() bool { // fetched in the background once a row is on beta
		ans, raw = upd("GET", "/updates", "")
		return ans.Unstable != ""
	})
	ins := byOrigin(ans)
	if ans.Release != "v0.25.0" || ans.Unstable != b1 || ans.Available != 0 {
		t.Fatalf("answer: %s", raw)
	}
	if mu := ins[OriginManaged]; mu.Channel != update.ChannelUnstable || mu.State != "current" || mu.Latest != b1 {
		t.Fatalf("managed: %+v", mu)
	}
	if bu := ins[OriginRelease]; bu.Channel != update.ChannelUnstable || bu.State != "current" || bu.Action != "self-update" || !bu.CanChannel || bu.AutoEligible {
		t.Fatalf("beta dun: %+v", bu)
	}
	if s := ans.Self; s.Channel != update.ChannelUnstable || s.Latest != b1 || s.State != "current" {
		t.Fatalf("self: %+v", s)
	}

	// Update on the managed dun with the newest beta: the press says so.
	upd("POST", "/updates/run", `{"id":"`+ins[OriginManaged].ID+`"}`)
	waitInstall(t, g)
	ans, raw = upd("GET", "/updates", "")
	if r := byOrigin(ans)[OriginManaged].Run; r == nil || r.State != "current" || r.Channel != update.ChannelUnstable || r.At.IsZero() {
		t.Fatalf("the press: %s", raw)
	}

	// A new beta: offered to all three.
	rel.publishUnstable(b2)
	later := func() time.Time { return time.Now().Add(update.MinForced) } // Force waits a minute between checks
	c.Now, bc.Now = later, later
	ans, raw = upd("POST", "/updates/check", "")
	ins = byOrigin(ans)
	if ans.Unstable != b2 || ins[OriginManaged].State != "available" || ins[OriginManaged].Latest != b2 ||
		ins[OriginRelease].State != "available" ||
		ans.Self.State != "available" || ans.Self.Latest != b2 || ans.Available != 3 {
		t.Fatalf("a new beta: %s", raw)
	}

	// Switching channels. The managed dun is not switched alone.
	post := func(body string) (int, string) {
		t.Helper()
		_, code, raw := g.do(t, "POST", "/updates/channel", body)
		return code, raw
	}
	if code, raw := post(`{"id":"` + ins[OriginManaged].ID + `","channel":"release"}`); code != 409 || !strings.Contains(raw, "follows dun-acp's channel") {
		t.Fatalf("managed: %d %s", code, raw)
	}
	if code, raw := post(`{"id":"self","channel":"stable"}`); code != 409 || !strings.Contains(raw, update.ChannelWords) {
		t.Fatalf("bogus channel: %d %s", code, raw)
	}
	// A release dun: its own dun update --channel.
	if code, raw := post(`{"id":"` + ins[OriginRelease].ID + `","channel":"release"}`); code != 200 {
		t.Fatalf("dun to release: %d %s", code, raw)
	}
	var r InstallUpdate
	testwait.Until(t, "the switch's run", 0, func() bool {
		ans, _ = upd("GET", "/updates", "")
		r = byOrigin(ans)[OriginRelease]
		return r.Run != nil && r.Run.State != "running"
	})
	if r.Run.State != "current" || r.Run.Channel != update.ChannelRelease {
		t.Fatalf("dun's switch: %+v", r.Run)
	}
	if b, _ := os.ReadFile(betaDun + ".runs"); !strings.Contains(string(b), "update --channel release --json") {
		t.Fatalf("invoked as %q", b)
	}
	// dun-acp: recorded in its update.json (no timer here, so nothing runs).
	if code, raw := post(`{"id":"self","channel":"release"}`); code != 200 {
		t.Fatalf("self to release: %d %s", code, raw)
	}
	if ch := update.ChannelOf(home, b1); ch != update.ChannelRelease {
		t.Fatalf("self's channel: %s", ch)
	}
	if l, _ := os.ReadFile(filepath.Join(home, "update.log")); !strings.Contains(string(l), "following channel release from now on (was unstable)") {
		t.Fatalf("update.log: %s", l)
	}
	if ans, raw = upd("GET", "/updates", ""); ans.Self.Channel != update.ChannelRelease || !ans.Self.CanChannel || ans.NoUnstable != "" {
		t.Fatalf("self after: %s", raw)
	}
	// A platform the beta has no build for: Beta is not offered, and refused.
	g.s.EnableUpdates(&Updates{Checker: c, Unstable: bc, Platform: "plan9_amd64", Env: cleanEnv(os.Environ())})
	testwait.Until(t, "the beta seen", 0, func() bool {
		ans, raw = upd("GET", "/updates", "")
		return ans.Unstable != ""
	})
	if ans.NoUnstable != "no unstable build for plan9/amd64" {
		t.Fatalf("noBeta: %s", raw)
	}
	if code, raw := post(`{"id":"self","channel":"unstable"}`); code != 409 || !strings.Contains(raw, "no unstable build for plan9/amd64") {
		t.Fatalf("self to beta on plan9: %d %s", code, raw)
	}
	if ch := update.ChannelOf(home, b1); ch != update.ChannelRelease {
		t.Fatalf("refused, yet recorded: %s", ch)
	}
}
