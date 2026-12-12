package acpgw

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

// fakeDunSrc is a dun for the update tests, as a Go program, so its build
// info is real (release, go install, source): --version prints its
// version, update is a fake of dun's own updater (it moves to the version
// in <exe>.to, writes <exe>.version and logs to <exe>.runs), and anything
// else runs the test binary as the fake ACP agent at its version.
const fakeDunSrc = `package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
)

var version = "v0.0.0"
var testBin = ""

func exe() string { e, _ := os.Executable(); return e }

func ver() string {
	if b, err := os.ReadFile(exe() + ".version"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return version
}

func main() {
	a := os.Args[1:]
	if len(a) > 0 && a[0] == "--version" {
		fmt.Println("dun " + ver())
		return
	}
	if len(a) > 0 && a[0] == "update" {
		cur := ver()
		f, _ := os.OpenFile(exe()+".runs", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, strings.Join(a, " "))
		f.Close()
		res := map[string]any{"origin": "release", "current": cur}
		if b, err := os.ReadFile(exe() + ".to"); err == nil && strings.TrimSpace(string(b)) != cur {
			to := strings.TrimSpace(string(b))
			os.WriteFile(exe()+".version", []byte(to), 0o644)
			now := time.Now().Add(time.Second)
			os.Chtimes(exe(), now, now)
			res["updated"], res["to"], res["note"] = true, to, "running sessions keep the build they started on"
		}
		json.NewEncoder(os.Stdout).Encode(res)
		return
	}
	env := append(os.Environ(), "ACPGW_FAKE_AGENT=1", "ACPGW_FAKE_NAME=dun", "ACPGW_FAKE_VERSION="+ver())
	syscall.Exec(testBin, append([]string{testBin}, a...), env)
}
`

func goTool(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("builds binaries")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
}

func goEnv(extra ...string) []string {
	return append(append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off"), extra...)
}

// buildDun builds the fake dun at out from a fresh copy of its module
// (dir: "" a temp one), with args before the package ("-tags", "release").
func buildDun(t *testing.T, out, dir, version string, args ...string) string {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	writeFakeModule(t, dir, "example.com/fakedun")
	self, _ := os.Executable()
	ld := "-X main.version=" + version + " -X main.testBin=" + self
	cmd := exec.Command("go", append(append([]string{"build", "-o", out}, args...), "-ldflags", ld, ".")...)
	if i := indexOf(args, "-ldflags"); i >= 0 { // the caller's -ldflags, added to ours
		a := append([]string{}, args...)
		a[i+1] += " " + ld
		cmd = exec.Command("go", append(append([]string{"build", "-o", out}, a...), ".")...)
	}
	cmd.Dir = dir
	cmd.Env = goEnv()
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, b)
	}
	return out
}

func indexOf(a []string, s string) int {
	for i, v := range a {
		if v == s {
			return i
		}
	}
	return -1
}

func writeFakeModule(t *testing.T, dir, module string) {
	t.Helper()
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+module+"\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(fakeDunSrc), 0o644); err != nil {
		t.Fatal(err)
	}
}

// goInstallDun is the fake dun as `go install example.com/fakedun@v1.2.3`
// builds it: from a module proxy on disk.
func goInstallDun(t *testing.T) string {
	t.Helper()
	proxy := t.TempDir()
	mod := "example.com/fakedun"
	v := "v1.2.3"
	d := filepath.Join(proxy, mod, "@v")
	_ = os.MkdirAll(d, 0o755)
	gomod := "module " + mod + "\n\ngo 1.22\n"
	_ = os.WriteFile(filepath.Join(d, "list"), []byte(v+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(d, v+".info"), []byte(`{"Version":"`+v+`","Time":"2026-12-01T00:00:00Z"}`), 0o644)
	_ = os.WriteFile(filepath.Join(d, v+".mod"), []byte(gomod), 0o644)
	zf, err := os.Create(filepath.Join(d, v+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	for name, body := range map[string]string{"go.mod": gomod, "main.go": fakeDunSrc} {
		w, _ := zw.Create(mod + "@" + v + "/" + name)
		_, _ = w.Write([]byte(body))
	}
	zw.Close()
	zf.Close()
	bin := t.TempDir()
	cmd := exec.Command("go", "install", mod+"@"+v)
	cmd.Dir = t.TempDir()
	cmd.Env = goEnv("GOPROXY=file://"+proxy, "GOSUMDB=off", "GONOSUMDB=*", "GOBIN="+bin, "GOFLAGS=-mod=mod")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go install: %v\n%s", err, b)
	}
	return filepath.Join(bin, "fakedun")
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, b)
	}
}

// What each kind of install is, and what the desk is offered for it.
func TestInstallUpdateOrigins(t *testing.T) {
	goTool(t)
	tmp := t.TempDir()
	rel := buildDun(t, filepath.Join(tmp, "rel", "dun"), "", "v0.20.0", "-trimpath", "-buildvcs=false", "-tags", "release")
	gi := goInstallDun(t)
	plain := buildDun(t, filepath.Join(tmp, "plain", "dun"), "", "dev", "-buildvcs=false")
	co := filepath.Join(tmp, "checkout")
	writeFakeModule(t, co, "example.com/fakedun")
	git(t, co, "init", "-q")
	git(t, co, "add", ".")
	git(t, co, "commit", "-qm", "x")
	_ = os.WriteFile(filepath.Join(co, "extra.go"), []byte("package main\n"), 0o644) // dirty
	src := buildDun(t, filepath.Join(tmp, "src", "dun"), co, "v0.19.0-27-gabcdef1-dirty", "-ldflags", "-X main.srcDir="+co)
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
	goTool(t)
	uh, home := t.TempDir(), t.TempDir()
	starts := filepath.Join(t.TempDir(), "starts")
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	relDir, srcDir := filepath.Join(uh, "rel"), filepath.Join(uh, "src")
	relDun := buildDun(t, filepath.Join(relDir, "dun"), "", "v0.20.0", "-trimpath", "-buildvcs=false", "-tags", "release")
	_ = os.WriteFile(relDun+".to", []byte("v0.21.0"), 0o644)
	srcDun := buildDun(t, filepath.Join(srcDir, "dun"), "", "v0.19.0-27-gabcdef1", "-buildvcs=false", "-ldflags", "-X main.srcDir=/the/checkout")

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
	for i := 0; i < 200; i++ {
		ans, _, _ = upd("GET", "/updates", "")
		if r = byOrigin(ans)[OriginRelease]; r.Run != nil && r.Run.State != "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if r.Run == nil || r.Run.State != "done" || r.Run.To != "v0.21.0" || r.Run.From != "v0.20.0" {
		t.Fatalf("release run: %+v", r.Run)
	}
	if b, _ := os.ReadFile(relDun + ".runs"); strings.TrimSpace(string(b)) != "update --json" {
		t.Fatalf("invoked as %q", b)
	}
	for i := 0; i < 100 && r.State != "current"; i++ { // the refresh after it
		time.Sleep(50 * time.Millisecond)
		ans, _, _ = upd("GET", "/updates", "")
		r = byOrigin(ans)[OriginRelease]
	}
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
	goTool(t)
	home, dir := t.TempDir(), t.TempDir()
	on := buildDun(t, filepath.Join(dir, "on", "dun"), "", "v0.20.0", "-trimpath", "-buildvcs=false", "-tags", "release")
	off := buildDun(t, filepath.Join(dir, "off", "dun"), "", "v0.20.0", "-trimpath", "-buildvcs=false", "-tags", "release")
	src := buildDun(t, filepath.Join(dir, "src", "dun"), "", "v0.20.0", "-buildvcs=false", "-ldflags", "-X main.srcDir=/c")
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
