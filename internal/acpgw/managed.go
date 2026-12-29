package acpgw

// The dun that dun-acp installs and updates itself (docs/dun-acp.md "Agents
// on a host (as built)"): from dun's signed release, checked as dun-acp
// update checks its own (internal/update), into a folder of dun-acp's own,
// one folder per version, never on PATH and never over a dun the person
// installed:
//
//	<ManagedDir>/dun/v0.20.0/dun
//	<ManagedDir>/dun/v0.19.0/dun     the previous one, for a rollback
//	<ManagedDir>/dun/managed.json    {"current": "v0.20.0", "previous": "v0.19.0"}
//
// A session runs on the file it started with (its pin), so an update does
// not move a running session; the previous version stays for a rollback
// and for sessions pinned to it, and older ones are removed unless a dund
// or an engine runs from them (prune, internal/managedrun).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/managedrun"
	"github.com/iodesystems/dun/internal/update"
)

// ManagedDir is where dun-acp keeps the agents it installs:
// $DUN_ACP_HOME/agents when that is set (a gateway with a home of its own,
// tests), else $XDG_DATA_HOME/dun-acp/agents, else
// ~/.local/share/dun-acp/agents. A Mac uses the same (XDG) path: dun-acp
// itself is in ~/.local/bin there too, and one layout is one to document.
func ManagedDir() (string, error) {
	if d := os.Getenv("DUN_ACP_HOME"); d != "" {
		return filepath.Join(d, "agents"), nil
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "dun-acp", "agents"), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".local", "share", "dun-acp", "agents"), nil
}

// Managed is the managed dun: where it is and where its releases come from.
type Managed struct {
	Dir string // ManagedDir()
	// Where dun's signed releases are and the keys their manifest must be
	// signed with: dun-acp update's (cmd/dun-acp updateSource).
	ManifestURL string
	Keys        []update.PublicKey
	Fetch       *update.Fetcher
	Platform    string
	// Home holds update.json, the manifests seen and the keys endorsed,
	// shared with dun-acp update: one replay check for both.
	Home string
	// The channels (docs/relay.md "Channels"): the managed dun follows the
	// gateway's channel, update.json's in Home, else the gateway build's
	// own (update.BuildChannel of the gateway's ChannelName, read per call,
	// else of Version, the gateway's version: docs/notes/build-once-promote.md).
	// Channel,
	// when set, overrides both. RCURL and UnstableURL are the compiled-in
	// beta and unstable manifests.
	RCURL       string
	UnstableURL string
	Version     string
	ChannelName func() string
	Channel     string
}

// channel is the channel the managed dun follows now.
func (m *Managed) channel() string {
	if update.ValidChannel(m.Channel) {
		return update.CanonicalChannel(m.Channel)
	}
	name := m.Version
	if m.ChannelName != nil {
		name = m.ChannelName()
	}
	return update.ChannelOf(m.Home, name)
}

// managedState is managed.json.
type managedState struct {
	Current   string    `json:"current"`
	Previous  string    `json:"previous,omitempty"`
	Installed time.Time `json:"installed,omitempty"`
}

const managedFile = managedrun.StateFile

func (m *Managed) dunDir() string { return filepath.Join(m.Dir, "dun") }

// statePath is managed.json, which a gateway watches to notice an update.
func (m *Managed) statePath() string { return filepath.Join(m.dunDir(), managedFile) }

// DunPath is version's dun.
func (m *Managed) DunPath(version string) string {
	return filepath.Join(m.dunDir(), version, "dun")
}

func (m *Managed) state() managedState {
	var st managedState
	if b, err := os.ReadFile(m.statePath()); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if !update.SafeVersion(st.Current) {
		st.Current = ""
	}
	if !update.SafeVersion(st.Previous) {
		st.Previous = ""
	}
	return st
}

func (m *Managed) save(st managedState) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(m.statePath(), append(b, '\n'), 0o644)
}

// Current is the managed dun's version and file, when one is installed.
func (m *Managed) Current() (version, path string, ok bool) {
	if m == nil {
		return "", "", false
	}
	st := m.state()
	if st.Current == "" {
		return "", "", false
	}
	p := m.DunPath(st.Current)
	if fi, err := os.Stat(p); err != nil || fi.IsDir() {
		return "", "", false
	}
	return st.Current, p, true
}

// Previous is the version a rollback goes back to, if it is still there.
func (m *Managed) Previous() (string, bool) {
	st := m.state()
	if st.Previous == "" {
		return "", false
	}
	if _, err := os.Stat(m.DunPath(st.Previous)); err != nil {
		return "", false
	}
	return st.Previous, true
}

// ErrNoRelease: there is nowhere to install from (no key in this build).
var ErrNoRelease = errors.New("this dun-acp has no release key to install from")

// Install installs the newest release's dun, or updates the one installed:
// a new folder for the new version, managed.json moved to it, the one
// before kept as previous, older ones removed. progress, if set, is told
// the download's bytes. Nothing is installed that did not pass every check;
// a failure leaves the installed dun as it was.
func (m *Managed) Install(ctx context.Context, progress func(done, total int64)) (update.Result, error) {
	if m == nil || len(m.Keys) == 0 || m.ManifestURL == "" {
		return update.Result{}, ErrNoRelease
	}
	if err := os.MkdirAll(m.dunDir(), 0o755); err != nil {
		return update.Result{}, err
	}
	unlock, err := lockFile(filepath.Join(m.dunDir(), ".lock"))
	if err != nil {
		return update.Result{}, err
	}
	defer unlock()
	st := m.state()
	cur := st.Current
	if _, _, ok := m.Current(); !ok {
		cur = "" // its file is gone: install afresh
	}
	f := *m.Fetch
	f.Progress = progress
	u := &update.Updater{
		ManifestURL: m.ManifestURL, Keys: m.Keys, Current: cur, Home: m.Home,
		Platform: m.Platform, Fetch: &f, Artifact: "dun",
		Channel: m.channel(), RCURL: m.RCURL, UnstableURL: m.UnstableURL,
	}
	res, err := u.InstallNew(ctx, m.DunPath)
	if err != nil || !res.Staged {
		return res, err
	}
	next := managedState{Current: res.To, Previous: cur, Installed: time.Now().UTC()}
	if next.Previous == "" && st.Current != "" && st.Current != res.To {
		next.Previous = st.Current
	}
	if err := m.save(next); err != nil {
		return res, err
	}
	res.Previous = next.Previous
	m.prune(next)
	return res, nil
}

// Rollback makes the previous version current again, and the one rolled
// back from the previous (a second rollback undoes the first).
func (m *Managed) Rollback() (from, to string, err error) {
	if err := os.MkdirAll(m.dunDir(), 0o755); err != nil {
		return "", "", err
	}
	unlock, err := lockFile(filepath.Join(m.dunDir(), ".lock"))
	if err != nil {
		return "", "", err
	}
	defer unlock()
	st := m.state()
	prev, ok := m.Previous()
	if !ok {
		return "", "", fmt.Errorf("no previous managed dun in %s", m.dunDir())
	}
	next := managedState{Current: prev, Previous: st.Current, Installed: time.Now().UTC()}
	return st.Current, prev, m.save(next)
}

// prune removes the version folders that are neither current nor previous
// nor in use: a dund or an engine running a folder's dun holds it
// (managedrun.Hold), and such a folder stays until a later prune finds it
// free. A dund started from one spawns its engines from that path, so
// removing it under a running dund failed every prompt (2026-12-23); that
// dund moves to current at its next quiet moment (managedrun.Target) and
// lets go. A session pinned to a removed one is told its install is gone
// when it is next started. It returns the folders kept for being in use.
func (m *Managed) prune(st managedState) (kept []string) {
	ents, err := os.ReadDir(m.dunDir())
	if err != nil {
		return nil
	}
	for _, e := range ents {
		n := e.Name()
		if !e.IsDir() || !update.SafeVersion(n) || n == st.Current || n == st.Previous {
			continue
		}
		dir := filepath.Join(m.dunDir(), n)
		busy, unlock := managedrun.InUse(dir)
		if busy {
			kept = append(kept, n)
			continue
		}
		_ = os.RemoveAll(dir) // held exclusively meanwhile: no Hold starts on it
		unlock()
	}
	return kept
}

// stamp is managed.json's modification time: a gateway re-detects its
// agents when it changes (an update by the timer, a rollback).
func (m *Managed) stamp() time.Time {
	if m == nil {
		return time.Time{}
	}
	fi, err := os.Stat(m.statePath())
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
