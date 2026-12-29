// Package relswitch is /upgrade's off|on and --channel=release, for the
// TUI and dund alike (internal/tui/channel.go has the why; Carl
// 2026-11-10, docs/decisions.md). The TUI switches its own binary and asks
// dund to move to it; dund's /upgrade (internal/dund/commands.go)
// switches dund's binary and moves itself.
package relswitch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/update"
)

// Updates is /upgrade off|on: release updates for every dun of this user
// (the global config). The line says what changed.
func Updates(on bool) (string, error) {
	c := dunconfig.LoadConfig()
	c.NoUpdates = !on
	if err := dunconfig.SaveConfig(c); err != nil {
		return "", err
	}
	line := "updates off — dun no longer checks for new releases · /upgrade on to check again"
	if on {
		line = "updates on — dun checks for a new release once a day · /upgrade off to stop"
	}
	if !buildinfo.IsRelease() {
		line += " (this dun is " + buildinfo.SelfOrigin().String() + ": it does not update from releases; /upgrade --channel=release switches it to them)"
	}
	return line, nil
}

// NewSwitcher is the release check that installs at target. A source
// build has no release.PublicKey; the manifest is signed with the same
// key as the registry (release/key.go).
func NewSwitcher(target string) (*update.Updater, error) {
	keyFile, manifestURL, allowHTTP := source()
	keys, err := update.ParseKeys(keyFile)
	if err != nil {
		return nil, errors.New("this build carries no release key")
	}
	return &update.Updater{ManifestURL: manifestURL, Keys: keys, Current: buildinfo.Version, Commit: buildinfo.Commit, Exe: target,
		Home: dunconfig.DunHome(), Platform: update.Platform(runtime.GOOS, runtime.GOARCH), Fetch: &update.Fetcher{AllowHTTP: allowHTTP}}, nil
}

// Switched is a switch's outcome: where the release went, its version,
// and the lines that say so (the caller adds when it takes over).
type Switched struct {
	Target, To string
	Lines      []string
}

// ToRelease installs the newest release where update.SwitchTarget says
// for the binary at exe, with the updater newSwitcher makes for the
// target. It may be older than this build; both versions are said.
func ToRelease(exe string, newSwitcher func(target string) (*update.Updater, error)) (Switched, error) {
	target, launcher := update.SwitchTarget(exe)
	u, err := newSwitcher(target)
	if err != nil {
		return Switched{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	res, err := u.Switch(ctx)
	if err != nil {
		return Switched{}, err
	}
	lines := []string{"dun release " + res.To + " is installed at " + target + " (was the source build " + res.From + ")"}
	if launcher {
		lines = append(lines, "this dun ran from the launcher's build "+exe+", which the launcher rebuilds from the checkout: it was left as it is")
	}
	switch first, onPath := update.Shadow(target, os.Getenv("PATH")); {
	case first != "":
		what := "a dun"
		if update.IsLauncher(first) {
			what = "the launcher"
		}
		lines = append(lines, "warning: "+what+" at "+first+" comes first on PATH, so `dun` runs it, not "+target+
			" — it was not removed; remove it or put "+filepath.Dir(target)+" before "+filepath.Dir(first)+" on PATH")
	case !onPath:
		lines = append(lines, "warning: "+filepath.Dir(target)+" is not on PATH; add it, e.g. export PATH=\""+filepath.Dir(target)+":$PATH\"")
	}
	return Switched{Target: target, To: res.To, Lines: lines}, nil
}
