package acpgw

// A release dun from before dun update (DunUpdateSince), updated by
// dun-acp (docs/relay.md "Updating", docs/decisions.md): such a dun has no
// updater a gateway can run, only its TUI's daily check. Carl 2026-12-11:
// his v0.19.0 at ~/.local/bin showed "update available" with nothing to
// press. Update on its row has dun-acp put the newest release's dun over it,
// with the managed dun's verified install (the signed manifest, minisign-
// checked, a replay or a downgrade refused; the archive's sha256 and size):
// written beside the file, synced, renamed over it with the file's mode,
// the one replaced kept as <name>.prev. Then a running dund is asked to move
// to it at its next quiet moment, as dun update asks.
//
// Only a release build, at a path that is not the managed dun's, in a
// folder the gateway's user may write, in a file that user owns (a symlink
// is followed to such a file, else refused). Never a source build, a go
// install or Homebrew's: those keep their instructions.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/update"
)

// ActionReleaseInstall is InstallUpdate.Action for a release dun without
// dun update: POST /updates/run has dun-acp install the release over it.
const ActionReleaseInstall = "release-install"

// ErrNotReplaceable wraps each refusal to put a release over a dun.
var ErrNotReplaceable = errors.New("dun-acp will not install over it")

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNotReplaceable, fmt.Sprintf(format, args...))
}

// canInstallRelease: m has a release to install from (a key, a manifest).
func (m *Managed) canInstallRelease() bool {
	return m != nil && len(m.Keys) > 0 && m.ManifestURL != ""
}

// replaceTarget is the file a release goes over for the dun found at found:
// found itself, or the file its symlinks lead to, when that is a regular
// file this process's user owns, in a folder that user may write, that is
// a release build and not the managed dun. It returns the file and its
// mode, or why not.
func (m *Managed) replaceTarget(found string) (string, os.FileMode, error) {
	target, err := filepath.EvalSymlinks(found)
	if err != nil {
		return "", 0, refuse("%s: %v", found, err)
	}
	fi, err := os.Lstat(target)
	if err != nil {
		return "", 0, refuse("%s: %v", target, err)
	}
	if !fi.Mode().IsRegular() {
		return "", 0, refuse("%s is not a regular file", target)
	}
	uid, _, ok := fileOwner(fi)
	switch {
	case !ok:
		return "", 0, refuse("this system does not say who owns %s", target)
	case uid != os.Getuid():
		what := target
		if target != found {
			what = found + " (a link to " + target + ")"
		}
		return "", 0, refuse("%s belongs to another user", what)
	}
	if m != nil && m.Dir != "" {
		if rel, err := filepath.Rel(m.Dir, target); err == nil && !strings.HasPrefix(rel, "..") {
			return "", 0, refuse("%s is the managed dun: it updates with dun-acp's own update", target)
		}
	}
	if origin, _ := classify(Detected{Path: target}); origin != OriginRelease {
		return "", 0, refuse("%s is no longer a release build (%s)", target, origin)
	}
	probe, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".dun-acp-probe-*")
	if err != nil {
		return "", 0, fmt.Errorf("%w: dun-acp can't write %s", ErrNotReplaceable, target)
	}
	probe.Close()
	_ = os.Remove(probe.Name())
	return target, fi.Mode(), nil
}

// ReplaceRelease installs the newest release's dun over the release dun
// found at found (version current), as described above. A Result with
// Staged false: it is the newest already. Nothing is replaced unless every
// check passed; a failure leaves the file as it was.
func (m *Managed) ReplaceRelease(ctx context.Context, found, current string, progress func(done, total int64)) (update.Result, error) {
	if !m.canInstallRelease() {
		return update.Result{}, ErrNoRelease
	}
	target, mode, err := m.replaceTarget(found)
	if err != nil {
		return update.Result{}, err
	}
	before := fileState(target)
	// One install at a time: the managed dun's lock, which the update
	// timer's process takes too.
	if err := os.MkdirAll(m.dunDir(), 0o755); err != nil {
		return update.Result{}, err
	}
	unlock, err := lockFile(filepath.Join(m.dunDir(), ".lock"))
	if err != nil {
		return update.Result{}, err
	}
	defer unlock()
	tmp := filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".dun-acp-new")
	_ = os.Remove(tmp)
	defer os.Remove(tmp) // gone after the rename; a failure's leftover otherwise
	defer os.Remove(update.InstalledFile(tmp))
	f := *m.Fetch
	f.Progress = progress
	u := &update.Updater{ManifestURL: m.ManifestURL, Keys: m.Keys, Current: current, Home: m.Home,
		Platform: m.Platform, Fetch: &f, Artifact: "dun"}
	res, err := u.InstallNew(ctx, func(string) string { return tmp })
	if err != nil || !res.Staged {
		return res, err
	}
	if err := os.Chmod(tmp, mode.Perm()); err != nil {
		return res, err
	}
	if err := syncFile(tmp); err != nil {
		return res, err
	}
	if fileState(target) != before {
		return res, fmt.Errorf("%s changed while the release downloaded: nothing was replaced; look again", target)
	}
	if res.Previous, err = update.KeepPrevious(target); err != nil {
		return res, err
	}
	if err := os.Rename(tmp, target); err != nil {
		return res, fmt.Errorf("put %s in place: %w", target, err)
	}
	// The install record InstallNew wrote beside tmp names the release
	// (update.Installed); it follows the binary.
	if err := update.MoveInstalled(tmp, target); err != nil {
		return res, fmt.Errorf("put %s's install record in place: %w", target, err)
	}
	if d, err := os.Open(filepath.Dir(target)); err == nil { // the rename survives a crash
		_ = d.Sync()
		d.Close()
	}
	return res, nil
}

func syncFile(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// releaseRun is a ReplaceRelease's result as an install's run.
func releaseRun(res update.Result, err error, current string) SelfUpdateRun {
	run := SelfUpdateRun{From: current}
	switch {
	case err != nil:
		run.State, run.Error = "failed", err.Error()
	case !res.Staged:
		run.State = "current"
	default:
		run.State, run.To, run.Prev = "done", res.To, res.Previous
		run.Note = "running sessions keep the build they started on; new ones start on " + res.To
	}
	return run
}
