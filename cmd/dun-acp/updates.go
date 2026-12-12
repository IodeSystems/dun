package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/update"
)

// What the desk is told about updates (docs/relay.md "Updating"): the
// gateway's look at the newest release (update.Checker), and how dun-acp's
// own update runs here (the timer service install wrote).

// releaseChecker is the release check of this build's source: dun's signed
// releases and the key compiled in. nil when the build has no key.
func releaseChecker(dir string) *update.Checker {
	keyFile, manifestURL, allowHTTP := updateSource()
	keys, err := update.ParseKeys(keyFile)
	if err != nil || len(keys) == 0 {
		return nil
	}
	c := &update.Checker{ManifestURL: manifestURL, Keys: keys, Home: dir, Fetch: &update.Fetcher{AllowHTTP: allowHTTP}}
	if v := os.Getenv("DUN_ACP_UPDATE_CHECK_EVERY"); v != "" { // tests
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.Every = d
		}
	}
	return c
}

// gatewayUpdates is serve's /updates: unit is the gateway's service name
// (the update timer is <unit>-update).
func gatewayUpdates(dir, unit string, env []string) *acpgw.Updates {
	c := releaseChecker(dir)
	if c == nil {
		return nil
	}
	r := newRestarter()
	u := &acpgw.Updates{Checker: c, Platform: update.Platform(runtime.GOOS, runtime.GOARCH), Env: env,
		AskDund: acpgw.AskDundUpgrade}
	u.Timer = func() (bool, string) { return r.timer(unit) }
	if on, _ := r.timer(unit); on {
		u.RunSelf = func() error { return r.startUpdate(unit) }
	}
	return u
}

// timer says whether unit's update timer is installed, and its interval.
func (r *restarter) timer(unit string) (bool, string) {
	if r.goos == "darwin" {
		p := filepath.Join(r.agentsDir, agentLabel(unit)+"-update.plist")
		b, err := os.ReadFile(p)
		if err != nil {
			return false, ""
		}
		s := string(b)
		if i := strings.Index(s, "<key>StartInterval</key><integer>"); i >= 0 {
			rest := s[i+len("<key>StartInterval</key><integer>"):]
			if j := strings.Index(rest, "<"); j > 0 {
				if n, err := strconv.Atoi(rest[:j]); err == nil {
					return true, "every " + (time.Duration(n) * time.Second).String()
				}
			}
		}
		return true, ""
	}
	f, err := os.Open(filepath.Join(r.unitDir, unit+"-update.timer"))
	if err != nil {
		return false, ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "OnUnitActiveSec="); ok {
			if n, err := strconv.Atoi(strings.TrimSuffix(v, "s")); err == nil {
				return true, "every " + (time.Duration(n) * time.Second).String()
			}
			return true, "every " + v
		}
	}
	return true, ""
}

// startUpdate runs unit's update service now, as its timer would: the same
// dun-acp update, in its own unit (it restarts the gateway when it
// installs one).
func (r *restarter) startUpdate(unit string) error {
	if r.goos == "darwin" {
		return r.run("launchctl", "kickstart", fmt.Sprintf("gui/%d/%s-update", r.uid, agentLabel(unit)))
	}
	return r.run("systemctl", "--user", "start", "--no-block", unit+"-update.service")
}

// autoUpdates runs dun update for each release dun whose Update
// automatically is on (acpgw.AutoUpdates), after the managed dun: the
// update timer's step; one from before dun update gets the release
// installed over it (acpgw.InstallRelease). With none on, it fetches
// nothing; with dun's /upgrade off, it runs nothing.
func autoUpdates(ctx context.Context, dir string) {
	c := releaseChecker(dir)
	if c == nil || !acpgw.AnyAutoUpdate(dir) {
		return
	}
	got := c.Get(ctx)
	if got.Manifest == nil {
		if got.Err != nil {
			note(dir, "dun installs: no release info: %v", got.Err)
		}
		return
	}
	a, _, ok := got.Manifest.File("dun", update.Platform(runtime.GOOS, runtime.GOARCH))
	if !ok {
		return
	}
	au := &acpgw.AutoUpdates{Home: dir, Latest: a.Version,
		Logf:    func(f string, args ...any) { note(dir, f, args...) },
		Install: acpgw.InstallRelease(managedDun(dir), acpgw.AskDundUpgrade)}
	au.Do(ctx)
}

// checkInstalls is dun-acp update --check's lines on the host's duns.
func checkInstalls(ctx context.Context, dir string) {
	c := releaseChecker(dir)
	if c == nil {
		return
	}
	got := c.Get(ctx)
	latest := ""
	if got.Manifest != nil {
		if a, _, ok := got.Manifest.File("dun", update.Platform(runtime.GOOS, runtime.GOARCH)); ok {
			latest = a.Version
		}
	}
	m := managedDun(dir)
	d := newDetector(dir, m)
	d.Logf = func(string, ...any) {}
	cfg, err := acpgw.LoadConfig(filepath.Join(dir, "agents.json"))
	if err != nil {
		log.Printf("dun-acp: %v", err)
	}
	for _, u := range acpgw.InstallUpdates(d.Detect(ctx, cfg, false), latest, dir) {
		state := map[string]string{"current": "up to date", "available": "update available: " + u.Latest,
			"newer": "newer than the release", "source": "can't tell", "unknown": "can't tell"}[u.State]
		fmt.Printf("dun:    %s [%s] %s", u.Label, u.Origin, state)
		if u.Auto {
			fmt.Print(" (updates automatically)")
		}
		fmt.Println()
		if u.Command != "" && u.State == "available" {
			fmt.Printf("        %s\n", u.Command)
		}
	}
}
