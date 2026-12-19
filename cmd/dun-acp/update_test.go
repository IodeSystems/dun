package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

// fakeWorld is a restarter whose commands, environment and exit are recorded.
type fakeWorld struct {
	*restarter
	ran     [][]string
	spawned [][]string
	exited  int
	env     map[string]string
	fail    error
}

func newFake(t *testing.T, goos string) *fakeWorld {
	f := &fakeWorld{env: map[string]string{}, exited: -1}
	f.restarter = &restarter{
		goos:   goos,
		getenv: func(k string) string { return f.env[k] },
		run: func(name string, args ...string) error {
			f.ran = append(f.ran, append([]string{name}, args...))
			return f.fail
		},
		spawn: func(name string, args ...string) error {
			f.spawned = append(f.spawned, append([]string{name}, args...))
			return nil
		},
		exe:       func() (string, error) { return "/bin/dun-acp", nil },
		exit:      func(code int) { f.exited = code },
		unitDir:   filepath.Join(t.TempDir(), "systemd", "user"),
		agentsDir: filepath.Join(t.TempDir(), "LaunchAgents"),
		uid:       1000,
	}
	return f
}

func TestRestart(t *testing.T) {
	home := t.TempDir()
	for _, c := range []struct {
		name, goos, mode string
		setup            func(f *fakeWorld)
		ran              [][]string
		exit             int
	}{
		{name: "auto, nothing installed", goos: "linux", mode: "auto"},
		{name: "auto, a systemd unit", goos: "linux", mode: "auto", setup: func(f *fakeWorld) {
			os.MkdirAll(f.unitDir, 0o755)
			os.WriteFile(filepath.Join(f.unitDir, "dun-acp.service"), []byte("[Unit]"), 0o644)
		}, ran: [][]string{{"systemctl", "--user", "try-restart", "dun-acp.service"}}},
		{name: "auto, under systemd with no gateway unit", goos: "linux", mode: "auto", setup: func(f *fakeWorld) {
			f.env["INVOCATION_ID"] = "abc"
		}, exit: exitUpdated},
		{name: "auto, a launchd agent", goos: "darwin", mode: "auto", setup: func(f *fakeWorld) {
			os.MkdirAll(f.agentsDir, 0o755)
			os.WriteFile(filepath.Join(f.agentsDir, "com.iodesystems.dun-acp.plist"), []byte("<plist/>"), 0o644)
		}, ran: [][]string{{"launchctl", "kickstart", "-k", "gui/1000/com.iodesystems.dun-acp"}}},
		{name: "systemd, by name", goos: "linux", mode: "systemd", ran: [][]string{{"systemctl", "--user", "try-restart", "dun-acp.service"}}},
		{name: "exit", goos: "linux", mode: "exit", exit: exitUpdated},
		{name: "none", goos: "linux", mode: "none", setup: func(f *fakeWorld) { f.env["INVOCATION_ID"] = "abc" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, c.goos)
			if c.setup != nil {
				c.setup(f)
			}
			if err := f.after(home, c.mode, "dun-acp"); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(f.ran, c.ran) {
				t.Fatalf("ran %v, want %v", f.ran, c.ran)
			}
			want := c.exit
			if want == 0 {
				want = -1
			}
			if f.exited != want {
				t.Fatalf("exit %d, want %d", f.exited, want)
			}
		})
	}
	f := newFake(t, "linux")
	f.fail = errors.New("no bus")
	if err := f.after(home, "systemd", "dun-app"); err == nil {
		t.Fatal("a failed systemctl was not reported")
	}
	if err := f.after(home, "reboot", "dun-acp"); err == nil {
		t.Fatal("an unknown mode")
	}
	if b, _ := os.ReadFile(filepath.Join(home, "update.log")); !strings.Contains(string(b), "restarted dun-acp.service if it was running (systemctl --user)") {
		t.Fatalf("update.log: %s", b)
	}
}

func TestServiceInstall(t *testing.T) {
	f := newFake(t, "linux")
	s := service{unit: "dun-acp", exe: "/home/me/.local/bin/dun-acp", args: []string{"serve", "--hostless", "--public-url", "https://dun.example.org", "--origin", "a b"},
		home: "/home/me/acp home", updates: true, every: 2 * time.Hour}
	if err := f.install(s, true); err != nil {
		t.Fatal(err)
	}
	read := func(n string) string {
		b, err := os.ReadFile(filepath.Join(f.unitDir, n))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	svc := read("dun-acp.service")
	for _, want := range []string{
		`ExecStart=/home/me/.local/bin/dun-acp serve --hostless --public-url https://dun.example.org --origin "a b"` + "\n",
		`Environment="DUN_ACP_HOME=/home/me/acp home"`,
		"Restart=on-failure",
	} {
		if !strings.Contains(svc, want) {
			t.Fatalf("dun-acp.service lacks %q:\n%s", want, svc)
		}
	}
	if u := read("dun-acp-update.service"); !strings.Contains(u, "ExecStart=/home/me/.local/bin/dun-acp update --restart systemd --unit dun-acp\n") || !strings.Contains(u, "Type=oneshot") {
		t.Fatalf("update service:\n%s", u)
	}
	if tm := read("dun-acp-update.timer"); !strings.Contains(tm, "OnUnitActiveSec=7200s") || !strings.Contains(tm, "WantedBy=timers.target") {
		t.Fatalf("timer:\n%s", tm)
	}
	want := [][]string{
		{"systemctl", "--user", "daemon-reload"},
		{"systemctl", "--user", "enable", "dun-acp.service"},
		{"systemctl", "--user", "restart", "dun-acp.service"},
		{"systemctl", "--user", "enable", "--now", "dun-acp-update.timer"},
	}
	if len(f.ran) < len(want) || !reflect.DeepEqual(f.ran[:len(want)], want) {
		t.Fatalf("ran %v", f.ran)
	}

	// No timer, not started: one file, nothing run.
	f = newFake(t, "linux")
	s.updates = false
	if err := f.install(s, false); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(f.unitDir); len(ents) != 1 || len(f.ran) != 0 {
		t.Fatalf("files %v, ran %v", ents, f.ran)
	}

	// A Mac: two agents, the update one on an interval.
	f = newFake(t, "darwin")
	s.updates = true
	if err := f.install(s, true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(f.agentsDir, "com.iodesystems.dun-acp-update.plist"))
	if err != nil || !strings.Contains(string(b), "<key>StartInterval</key><integer>7200</integer>") || !strings.Contains(string(b), "<string>launchd</string>") {
		t.Fatalf("update agent: %s %v", b, err)
	}
	b, _ = os.ReadFile(filepath.Join(f.agentsDir, "com.iodesystems.dun-acp.plist"))
	if !strings.Contains(string(b), "<string>a b</string>") || !strings.Contains(string(b), "<string>/home/me/acp home</string>") {
		t.Fatalf("agent: %s", b)
	}
}

func TestSdQuote(t *testing.T) {
	for in, want := range map[string]string{
		"serve":                  "serve",
		"https://x.example:8443": "https://x.example:8443",
		"a b":                    `"a b"`,
		`say "hi"`:               `"say \"hi\""`,
		"100%":                   "100%%",
		"$HOME":                  "$$HOME",
		"":                       `""`,
	} {
		if got := sdQuote(in); got != want {
			t.Errorf("sdQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestWatchFlag(t *testing.T) {
	if got := joinWatch([]string{"--watch", "6h", "--restart", "exit"}); !reflect.DeepEqual(got, []string{"--watch=6h", "--restart", "exit"}) {
		t.Fatalf("%v", got)
	}
	if got := joinWatch([]string{"--watch", "--check"}); !reflect.DeepEqual(got, []string{"--watch", "--check"}) {
		t.Fatalf("%v", got)
	}
	w := &watchFlag{every: defaultEvery}
	if err := w.Set("true"); err != nil || !w.on || w.every != time.Hour {
		t.Fatalf("%+v %v", w, err)
	}
	if err := w.Set("30m"); err != nil || w.every != 30*time.Minute {
		t.Fatalf("%+v %v", w, err)
	}
	if err := w.Set("5s"); err == nil {
		t.Fatal("a 5s watch")
	}
}

// A development build does not update, and says why.
func TestDevBuildDoesNotUpdate(t *testing.T) {
	if released() {
		t.Skip("a test binary is never a release")
	}
	if _, err := acpUpdater(t.TempDir(), "/x/dun-acp", update.ChannelRelease); err == nil || !strings.Contains(err.Error(), "development build") {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(versionLine(), "(development build)") {
		t.Fatal(versionLine())
	}
}

// --channel is kept in update.json, so the timer's plain dun-acp update
// follows it; a development build records it and still refuses to update
// itself. An unknown channel is refused.
func TestUpdateChannelPersists(t *testing.T) {
	if updatable() {
		t.Skip("a test binary is never a release or an unstable build")
	}
	dir := t.TempDir()
	t.Setenv("DUN_ACP_HOME", dir)
	if err := updateCmd(dir, []string{"--channel", "nightly"}); err == nil || !strings.Contains(err.Error(), update.ChannelWords) {
		t.Fatalf("an unknown channel: %v", err)
	}
	err := updateCmd(dir, []string{"--channel", "beta", "--restart", "none"})
	if err == nil || !strings.Contains(err.Error(), "development build") {
		t.Fatalf("%v", err)
	}
	if c := update.ChannelOf(dir, version); c != update.ChannelBeta {
		t.Fatalf("channel %q after --channel beta", c)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "update.log"))
	if !strings.Contains(string(log), "following channel beta from now on (was release)") {
		t.Fatalf("update.log: %s", log)
	}
	_ = updateCmd(dir, []string{"--channel", "release", "--restart", "none"})
	if c := update.ChannelOf(dir, version); c != update.ChannelRelease {
		t.Fatalf("channel %q after --channel release", c)
	}
	_ = updateCmd(dir, []string{"--channel", "unstable", "--restart", "none"})
	if c := update.ChannelOf(dir, version); c != update.ChannelUnstable {
		t.Fatalf("channel %q after --channel unstable", c)
	}
	// The new names (docs/decisions.md "Channels dev, rc, release"): rc is
	// beta, dev unstable, recorded in the old words.
	_ = updateCmd(dir, []string{"--channel", "rc", "--restart", "none"})
	if c := update.ChannelOf(dir, version); c != update.ChannelBeta {
		t.Fatalf("channel %q after --channel rc", c)
	}
	_ = updateCmd(dir, []string{"--channel", "dev", "--restart", "none"})
	if c := update.ChannelOf(dir, version); c != update.ChannelUnstable {
		t.Fatalf("channel %q after --channel dev", c)
	}

	// A home on the old beta (the dev builds, before three channels), run
	// by its old update unit (--channel beta --restart …, tools/hz/staging's;
	// no terminal): it stays on unstable. Typed in a terminal, beta is the rcs.
	defer func(f func() bool) { fromTerminal = f }(fromTerminal)
	fromTerminal = func() bool { return false }
	old := t.TempDir()
	t.Setenv("DUN_ACP_HOME", old)
	_ = os.WriteFile(update.StateFile(old), []byte(`{"channel":"beta"}`), 0o600)
	_ = updateCmd(old, []string{"--channel", "beta", "--restart", "systemd", "--unit", "dun-beta-host"})
	if c := update.ChannelOf(old, version); c != update.ChannelUnstable || !update.OldBetaUnit(old) {
		t.Fatalf("an old unit's --channel beta: %q", c)
	}
	fromTerminal = func() bool { return true }
	_ = updateCmd(old, []string{"--channel", "beta", "--restart", "systemd", "--unit", "dun-beta-host"})
	if c := update.ChannelOf(old, version); c != update.ChannelBeta || update.OldBetaUnit(old) {
		t.Fatalf("--channel beta in a terminal: %q", c)
	}
}

// dun-acp update run by hand restarts the unit service install made for
// its home, not dun-acp's: a second gateway (dun-acp-beta) updated by hand
// once started the disabled dun-acp.service (2026-12-14).
func TestUpdateFindsItsHomesUnit(t *testing.T) {
	dir := t.TempDir()
	if u := serviceUnit(dir); u != "" {
		t.Fatalf("none recorded: %q", u)
	}
	if err := writeServiceUnit(dir, "dun-acp-beta"); err != nil {
		t.Fatal(err)
	}
	if u := serviceUnit(dir); u != "dun-acp-beta" {
		t.Fatalf("recorded: %q", u)
	}
	_ = os.WriteFile(filepath.Join(dir, serviceFile), []byte(`{"unit":"bad unit; rm"}`), 0o600)
	if u := serviceUnit(dir); u != "" {
		t.Fatalf("an invalid name is not used: %q", u)
	}
}

// dun-acp update --check-accepts: the publish check, by this build's own
// updater, with nothing fetched or recorded. As v0.26.0-dev.487 (the
// updater that refused v0.26.0-rc.2.dev.N on 2026-12-18), this code takes
// it, by name and by the manifest as published; --channel takes the new
// names too.
func TestUpdateCheckAccepts(t *testing.T) {
	defer func(v string) { version = v }(version)
	version = "v0.26.0-dev.487.g0f26ef1"
	dir := t.TempDir()
	next := "v0.26.0-rc.2.dev.565.g0245469"
	_, unstableURL := channelSources()
	base := unstableURL[:strings.LastIndex(unstableURL, "/")+1]
	m := `{"schema":1,"version":"` + next + `","published":"2026-12-19T05:28:23Z","channel":"unstable","commit":"0245469009d08dcb5a393eaf4aab047a577c7e2d",
	"artifacts":{"dun-acp":{"version":"` + next + `","files":{"` + update.Platform(runtime.GOOS, runtime.GOARCH) + `":{"url":"` + base + `dun-acp.tar.gz","sha256":"` + strings.Repeat("ab", 32) + `","size":1}}}}}`
	mf := filepath.Join(t.TempDir(), "dun-unstable-manifest.json")
	if err := os.WriteFile(mf, []byte(m), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []string{"unstable", "dev"} {
		if err := updateCmd(dir, []string{"--check-accepts", next, "--channel", ch}); err != nil {
			t.Fatalf("by name on %s: %v", ch, err)
		}
		if err := updateCmd(dir, []string{"--check-accepts", next, "--manifest", mf, "--channel", ch}); err != nil {
			t.Fatalf("by manifest on %s: %v", ch, err)
		}
	}
	// The channel followed when none is given: this build's own (unstable).
	if err := updateCmd(dir, []string{"--check-accepts", next}); err != nil {
		t.Fatalf("on its own channel: %v", err)
	}
	if err := updateCmd(dir, []string{"--check-accepts", "v0.26.0-dev.400.gabc"}); err == nil || !strings.Contains(err.Error(), "refuses") || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("an older build: %v", err)
	}
	if err := updateCmd(dir, []string{"--check-accepts", "v0.26.0-dev.566.gabc", "--manifest", mf, "--channel", "dev"}); err == nil || !strings.Contains(err.Error(), "not v0.26.0-dev.566.gabc's") {
		t.Fatalf("another version's manifest: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("--check-accepts wrote to the home: %v", entries)
	}
}
