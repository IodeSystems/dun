// Package managedrun is what a running dun and dun-acp's managed updater
// share about the managed dun's folders (internal/acpgw/managed.go):
//
//	<root>/managed.json            {"current": "v0.20.0", "previous": ...}
//	<root>/v0.20.0/dun
//	<root>/v0.20.0/.inuse          held (flock, shared) by each dund and
//	                               engine that runs this folder's dun
//
// A dund started from a managed folder kept running after the updater
// removed that folder (2026-12-23, Carl's beta desk): its engines are
// spawned from its own --dun path, which was gone, and every prompt
// failed. So a process that runs from a version folder holds that
// folder's .inuse lock for its life (Hold), the updater keeps a folder
// whose lock is held (InUse), and dund follows managed.json's current
// at its next quiet moment (Target).
//
// Why a lock and not dund's hello build or a pid file: the kernel drops a
// flock when the process ends, so a crash leaves nothing stale to read;
// it is per process, so every engine counts, adopted ones of an older
// build too, with no dund to ask; and the updater (dun-acp update, a
// timer, no connection to dund) checks it with one syscall per folder.
// The lock file's descriptor is close-on-exec, so a dund that re-execs
// into another build lets go of the old folder.
package managedrun

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/update"
)

// StateFile is managed.json, in the root beside the version folders.
const StateFile = "managed.json"

// lockName is the file in a version folder its users hold.
const lockName = ".inuse"

// Folder is the managed root and version exe runs from: exe is
// <root>/<version>/dun and <root>/managed.json is there. ok false: exe
// is not a managed dun (one the person installed, a build tree, a test).
func Folder(exe string) (root, version string, ok bool) {
	if exe == "" || filepath.Base(exe) != "dun" {
		return "", "", false
	}
	dir := filepath.Dir(exe)
	version, root = filepath.Base(dir), filepath.Dir(dir)
	if !update.SafeVersion(version) {
		return "", "", false
	}
	if fi, err := os.Stat(filepath.Join(root, StateFile)); err != nil || !fi.Mode().IsRegular() {
		return "", "", false
	}
	return root, version, true
}

// Current is managed.json's current version under root and its dun,
// when that file is there.
func Current(root string) (version, exe string, ok bool) {
	b, err := os.ReadFile(filepath.Join(root, StateFile))
	if err != nil {
		return "", "", false
	}
	var st struct {
		Current string `json:"current"`
	}
	if json.Unmarshal(b, &st) != nil || !update.SafeVersion(st.Current) {
		return "", "", false
	}
	exe = filepath.Join(root, st.Current, "dun")
	if fi, err := os.Stat(exe); err != nil || !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 {
		return "", "", false
	}
	return st.Current, exe, true
}

// Target is the managed dun a process running exe should move to: the
// current one, when exe is a managed dun of another version. ok false:
// exe is not managed, is current already, or current's file is missing.
func Target(exe string) (path, version string, ok bool) {
	root, mine, ok := Folder(exe)
	if !ok {
		return "", "", false
	}
	cur, p, ok := Current(root)
	if !ok || cur == mine {
		return "", "", false
	}
	return p, cur, true
}

// Hold marks exe's version folder in use for this process's life, when
// exe is a managed dun; a no-op otherwise, and where there is no flock.
// The returned func lets go (tests; a process just exits).
func Hold(exe string) (release func()) {
	if _, _, ok := Folder(exe); !ok {
		return func() {}
	}
	return holdShared(filepath.Join(filepath.Dir(exe), lockName))
}

// InUse reports whether a process holds version folder dir (Hold). While
// it returns with locked true, dir is held for removal: a Hold that comes
// after fails until unlock (it is advisory, and a start from a folder
// being removed fails anyway). unlock is never nil.
func InUse(dir string) (inUse bool, unlock func()) {
	return tryExclusive(filepath.Join(dir, lockName))
}
