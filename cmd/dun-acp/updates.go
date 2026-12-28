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

// channelChecker is channel ch's look (update.Checker, checked as that
// channel's updater checks it: beta's signed rc manifest with the key
// compiled in, unstable's unsigned one), for the installs on it: the
// gateway's /updates fetches it only when one is. Release's is
// releaseChecker; nil when the build has no key (beta).
func channelChecker(dir, ch string) *update.Checker {
	if ch != update.ChannelBeta && ch != update.ChannelUnstable {
		return releaseChecker(dir)
	}
	keyFile, _, allowHTTP := updateSource()
	rcURL, unstableURL := channelSources()
	c := &update.Checker{Channel: ch, RCURL: rcURL, UnstableURL: unstableURL, Home: dir, Fetch: &update.Fetcher{AllowHTTP: allowHTTP}}
	if ch == update.ChannelBeta {
		keys, err := update.ParseKeys(keyFile)
		if err != nil || len(keys) == 0 {
			return nil
		}
		c.Keys = keys
	}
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
	u := &acpgw.Updates{Checker: c, Beta: channelChecker(dir, update.ChannelBeta), Unstable: channelChecker(dir, update.ChannelUnstable), DunHome: acpgw.DunHomeOf(env), Platform: update.Platform(runtime.GOOS, runtime.GOARCH), Env: env,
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

// startUpdate runs unit's update now, as its timer would: the same
// dun-acp update, which restarts the gateway when it installs one.
//
// On Linux it starts the timer's unit (systemd keeps its log, and an update
// run as the gateway's child would die in the gateway's cgroup when it
// restarts it); if systemd will not start it, it runs here. On macOS it
// always runs here, in its own session: a kickstart of the timer's agent
// left a corp Mac on v0.24.0 with Update now doing nothing (2026-12-15), and
// launchd's restart of the gateway's job does not reach a process outside
// its process group. Update now does what it says.
func (r *restarter) startUpdate(unit string) error {
	if r.goos != "darwin" {
		err := r.run("systemctl", "--user", "start", "--no-block", unit+"-update.service")
		if err == nil {
			return nil
		}
		if e := r.spawnUpdate(unit, "systemd"); e != nil {
			return fmt.Errorf("%w; and here: %v", err, e)
		}
		return nil
	}
	return r.spawnUpdate(unit, "launchd")
}

// spawnUpdate runs this binary's update for unit, detached.
func (r *restarter) spawnUpdate(unit, restart string) error {
	exe, err := r.exe()
	if err != nil {
		return err
	}
	return r.spawn(exe, "update", "--restart", restart, "--unit", unit)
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
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	latest := map[string]*string{}
	latestOn := func(ch string) string { // each channel's dun, fetched when first asked
		if v, ok := latest[ch]; ok {
			return *v
		}
		cc := c
		if ch != update.ChannelRelease {
			cc = channelChecker(dir, ch)
		}
		v := ""
		if cc == nil {
			latest[ch] = &v
			return v
		}
		if got := cc.Get(ctx); got.Manifest != nil {
			if a, _, ok := got.Manifest.File("dun", plat); ok {
				v = a.Version
			}
		}
		latest[ch] = &v
		return v
	}
	m := managedDun(dir)
	d := newDetector(dir, m)
	d.Logf = func(string, ...any) {}
	cfg, err := acpgw.LoadConfig(filepath.Join(dir, "agents.json"))
	if err != nil {
		log.Printf("dun-acp: %v", err)
	}
	for _, u := range acpgw.InstallUpdates(d.Detect(ctx, cfg, acpgw.LookAnswer), m, latestOn, dir) {
		state := map[string]string{"current": "up to date", "available": "update available: " + u.Latest,
			"newer": "newer than the " + u.Channel, "source": "can't tell", "unknown": "can't tell"}[u.State]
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
