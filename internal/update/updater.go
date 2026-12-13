package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// The daily check of a release build: fetch the newest release's manifest
// and its signature, verify them with a key this build trusts, refuse one
// older than what was seen before (a replayed manifest) or than this build,
// and when it names a newer dun for this platform, install it over this
// binary — the running process keeps its own file, and the next start, or
// dund's upgrade, gets the new one.

// Interval is how often the check runs at most.
const Interval = 24 * time.Hour

// State is what the check keeps between runs, in StateFile.
type State struct {
	Checked   time.Time `json:"checked"`
	Version   string    `json:"version,omitempty"`   // the newest manifest's version seen
	Published string    `json:"published,omitempty"` // and its publication time
	Keys      []string  `json:"keys,omitempty"`      // next keys endorsed by a trusted one
	Staged    string    `json:"staged,omitempty"`    // the version last installed
	Error     string    `json:"error,omitempty"`     // what the last check ran into
	// Channel is the channel followed (beta.go): "" is the build's own.
	Channel string `json:"channel,omitempty"`
	// The newest beta manifest seen, kept apart from the release's: a beta
	// never raises the release's replay floor.
	BetaVersion   string `json:"beta_version,omitempty"`
	BetaPublished string `json:"beta_published,omitempty"`
}

// StateFile is the check's state in dun's home.
func StateFile(home string) string { return filepath.Join(home, "update.json") }

// LoadState reads the check's state ("" fields when there is none).
func LoadState(path string) State { return loadState(path) }

func loadState(path string) State {
	var s State
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func saveState(path string, s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, append(b, '\n'), 0o600)
}

// Updater is one release build's check.
type Updater struct {
	ManifestURL string
	Keys        []PublicKey // the keys compiled into this build
	Current     string      // this build's version
	Exe         string      // this binary's file, which the new build replaces
	Home        string      // where StateFile lives
	Platform    string      // Platform(runtime.GOOS, runtime.GOARCH)
	Fetch       *Fetcher
	Now         func() time.Time
	// Artifact is the manifest entry this binary is, and the file in its
	// archive: "dun" when empty, "dun-acp" for the gateway (cmd/dun-acp).
	Artifact string
	// KeepPrevious keeps the binary an install replaces at Exe+PrevSuffix,
	// for Rollback.
	KeepPrevious bool
	// Channel is the channel followed: ChannelBeta reads the unsigned beta
	// manifest at BetaURL (beta.go); anything else the signed release's at
	// ManifestURL, and BetaURL is never fetched.
	Channel string
	BetaURL string
}

// PrevSuffix names the binary an update replaced, beside it.
const PrevSuffix = ".prev"

func (u *Updater) artifact() string {
	if u.Artifact == "" {
		return "dun"
	}
	return u.Artifact
}

// Result is what a check did. Staged: a new build is at Exe.
type Result struct {
	Checked bool
	Staged  bool
	From    string
	To      string
	Summary string
	// Previous is where the replaced build was kept (KeepPrevious).
	Previous string
}

// ErrNotDue: the last check was less than Interval ago.
var ErrNotDue = errors.New("checked less than a day ago")

// Run checks once, unless the last check was less than Interval ago.
func (u *Updater) Run(ctx context.Context) (Result, error) {
	now := time.Now
	if u.Now != nil {
		now = u.Now
	}
	if d := now().Sub(loadState(StateFile(u.Home)).Checked); d >= 0 && d < Interval {
		return Result{}, ErrNotDue
	}
	return u.RunNow(ctx)
}

// RunNow is Run without the daily limit (dun-acp update, run by its timer
// or by hand).
func (u *Updater) RunNow(ctx context.Context) (res Result, err error) {
	now := time.Now
	if u.Now != nil {
		now = u.Now
	}
	sf := StateFile(u.Home)
	st := loadState(sf)
	cur, err := ParseVersion(u.Current)
	if err != nil {
		return Result{}, fmt.Errorf("this build: %w", err)
	}
	// Record the attempt first: a check that fails (offline, a bad
	// manifest) is not retried on every start.
	st.Checked = now()
	if err := saveState(sf, st); err != nil {
		return Result{}, err
	}
	res = Result{Checked: true, From: u.Current}
	defer func() { // what the last check ran into, for dun doctor
		st.Error = ""
		if err != nil {
			st.Error = err.Error()
		}
		_ = saveState(sf, st)
	}()

	floor := &cur
	if u.leavingBeta() {
		floor = nil // back to the newest release, whatever its version
	}
	m, err := u.verified(ctx, &st, sf, floor)
	if err != nil {
		return res, err
	}

	name := u.artifact()
	a, file, ok := m.File(name, u.Platform)
	if !ok {
		return res, nil // no build for this platform in this release
	}
	av, err := ParseVersion(a.Version)
	if err != nil {
		return res, &VerifyError{name + "'s version: " + err.Error()}
	}
	switch c := av.Compare(cur); {
	case c == 0:
		return res, nil
	case c < 0 && !u.leavingBeta():
		return res, &VerifyError{fmt.Sprintf("the manifest offers %s %s, older than this %s: a downgrade is refused", name, a.Version, u.Current)}
	}
	if u.KeepPrevious {
		if res.Previous, err = KeepPrevious(u.Exe); err != nil {
			return res, err
		}
	}
	if _, err := u.Fetch.Install(ctx, file, name, u.Exe); err != nil {
		return res, err
	}
	st.Staged = a.Version
	res.Staged, res.To, res.Summary = true, a.Version, m.Summary
	return res, nil
}

// Available is what dun-acp update --check prints: the newest release's
// entry for this binary, verified as RunNow verifies it, and whether it is
// newer than Current. It installs nothing and records nothing.
func (u *Updater) Available(ctx context.Context) (string, bool, error) {
	var m *Manifest
	var err error
	if u.beta() {
		m, err = u.latestBeta(ctx)
	} else {
		m, err = Latest(ctx, u.Fetch, u.ManifestURL, u.Keys, u.Home)
	}
	if err != nil {
		return "", false, err
	}
	a, _, ok := m.File(u.artifact(), u.Platform)
	if !ok {
		return "", false, fmt.Errorf("release %s has no %s for %s", m.Version, u.artifact(), u.Platform)
	}
	av, err := ParseVersion(a.Version)
	if err != nil {
		return "", false, &VerifyError{u.artifact() + "'s version: " + err.Error()}
	}
	cur, err := ParseVersion(u.Current)
	if err != nil {
		return a.Version, false, nil // a development build is never behind
	}
	if u.leavingBeta() {
		return a.Version, av.Compare(cur) != 0, nil
	}
	return a.Version, av.Compare(cur) > 0, nil
}

// KeepPrevious puts a second name on exe's file, exe+PrevSuffix (replacing
// one kept before), so the rename that installs the new build leaves the
// old one there. A hard link costs nothing; a copy where links fail.
func KeepPrevious(exe string) (string, error) {
	prev := exe + PrevSuffix
	tmp := exe + ".prev-tmp"
	if err := linkOrCopy(exe, tmp); err != nil {
		return "", fmt.Errorf("keep the previous build: %w", err)
	}
	if err := os.Rename(tmp, prev); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("keep the previous build: %w", err)
	}
	return prev, nil
}

func linkOrCopy(src, dst string) error {
	_ = os.Remove(dst)
	if os.Link(src, dst) == nil {
		return nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(dst, b, st.Mode().Perm())
}

// Rollback swaps exe and the build an update replaced (exe+PrevSuffix): the
// previous build runs at the next start, and the one rolled back from is
// kept as the new .prev, so a second Rollback undoes the first.
func Rollback(exe string) error {
	prev := exe + PrevSuffix
	if _, err := os.Stat(prev); err != nil {
		return fmt.Errorf("no previous build at %s", prev)
	}
	tmp := exe + ".rollback-tmp"
	if err := linkOrCopy(exe, tmp); err != nil {
		return err
	}
	if err := os.Rename(prev, exe); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, prev)
}

// verified fetches the newest release's manifest and its signature,
// verifies them with the keys this build trusts and any next key endorsed
// before, refuses one older than a manifest seen before or than floor (a
// replay; floor is this build, nil for a channel switch), and records it as
// seen in st (saved to sf).
func (u *Updater) verified(ctx context.Context, st *State, sf string, floor *Version) (*Manifest, error) {
	if u.beta() {
		return u.verifiedBeta(ctx, st, sf)
	}
	body, err := u.Fetch.Small(ctx, u.ManifestURL, MaxManifest)
	if err != nil {
		return nil, err
	}
	sig, err := u.Fetch.Small(ctx, u.ManifestURL+".minisig", MaxSig)
	if err != nil {
		return nil, err
	}
	keys := append([]PublicKey(nil), u.Keys...)
	for _, line := range st.Keys {
		if k, err := ParsePublicKey(line); err == nil {
			keys = append(keys, k)
		}
	}
	m, next, err := VerifyManifest(body, string(sig), keys)
	if err != nil {
		return nil, err
	}
	mv, _ := ParseVersion(m.Version)
	// Replay: a signed manifest stays valid for ever, so one older than a
	// manifest seen before, or than this build, is refused.
	if prev, err := ParseVersion(st.Version); err == nil && mv.Compare(prev) < 0 {
		return nil, &VerifyError{fmt.Sprintf("the manifest is %s, older than %s seen before (a replay?)", m.Version, st.Version)}
	}
	if p, err := time.Parse(time.RFC3339, st.Published); err == nil && m.PublishedAt().Before(p) {
		return nil, &VerifyError{fmt.Sprintf("the manifest was published %s, before one seen %s (a replay?)", m.Published, st.Published)}
	}
	if floor != nil && mv.Compare(*floor) < 0 {
		return nil, &VerifyError{fmt.Sprintf("the manifest is %s, older than this build %s (a replay?)", m.Version, u.Current)}
	}
	st.Version, st.Published = m.Version, m.Published
	if next != nil && !slices.Contains(st.Keys, next.Line()) {
		st.Keys = append(st.Keys, next.Line())
	}
	if err := saveState(sf, *st); err != nil {
		return nil, err
	}
	return m, nil
}

// Switch is /upgrade --channel=release on a build of another channel (a
// source build; Carl 2026-11-10, docs/decisions.md): it installs the newest
// release's dun at Exe now, whatever this build's version — an explicit
// switch may go to an older version than Current (v0.4.1-30-g… → v0.4.1),
// and Current need not be a release version at all. The manifest's replay
// check stays; the daily interval does not apply.
func (u *Updater) Switch(ctx context.Context) (Result, error) {
	sf := StateFile(u.Home)
	st := loadState(sf)
	res := Result{Checked: true, From: u.Current}
	m, err := u.verified(ctx, &st, sf, nil)
	if err != nil {
		return res, err
	}
	a, file, ok := m.File("dun", u.Platform)
	if !ok {
		return res, fmt.Errorf("release %s has no dun for %s", m.Version, u.Platform)
	}
	if _, err := ParseVersion(a.Version); err != nil {
		return res, &VerifyError{"dun's version: " + err.Error()}
	}
	if err := os.MkdirAll(filepath.Dir(u.Exe), 0o755); err != nil {
		return res, err
	}
	if _, err := u.Fetch.Install(ctx, file, "dun", u.Exe); err != nil {
		return res, err
	}
	st.Staged = a.Version
	_ = saveState(sf, st)
	res.Staged, res.To, res.Summary = true, a.Version, m.Summary
	return res, nil
}

// InstallNew installs the newest release's Artifact at dst(its version), a
// file of its own per version, never over one that may be running: the way
// dun-acp keeps the dun it manages (docs/dun-acp.md "Agents on a host").
// Every check RunNow makes is made: the manifest's signature with Keys (and
// a next key endorsed before), the replay refusals, the archive's size and
// sha256. Current is the version installed now ("" when none is): the same
// version installs nothing, an older one is refused as a downgrade. dst's
// folder is made (0755). The version is checked with SafeVersion before it
// names a path.
func (u *Updater) InstallNew(ctx context.Context, dst func(version string) string) (Result, error) {
	sf := StateFile(u.Home)
	st := loadState(sf)
	res := Result{Checked: true, From: u.Current}
	var cur *Version
	if u.Current != "" {
		v, err := ParseVersion(u.Current)
		if err != nil {
			return res, fmt.Errorf("the installed %s: %w", u.artifact(), err)
		}
		cur = &v
	}
	m, err := u.verified(ctx, &st, sf, nil)
	if err != nil {
		return res, err
	}
	name := u.artifact()
	a, file, ok := m.File(name, u.Platform)
	if !ok {
		return res, fmt.Errorf("release %s has no %s for %s", m.Version, name, u.Platform)
	}
	av, err := ParseVersion(a.Version)
	if err != nil || !SafeVersion(a.Version) {
		return res, &VerifyError{fmt.Sprintf("%s's version %q is not a release version", name, a.Version)}
	}
	if cur != nil {
		switch c := av.Compare(*cur); {
		case c == 0:
			return res, nil
		case c < 0 && !u.leavingBeta():
			return res, &VerifyError{fmt.Sprintf("the manifest offers %s %s, older than the installed %s: a downgrade is refused", name, a.Version, u.Current)}
		}
	}
	path := dst(a.Version)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return res, err
	}
	if _, err := u.Fetch.Install(ctx, file, name, path); err != nil {
		return res, err
	}
	res.Staged, res.To, res.Summary = true, a.Version, m.Summary
	return res, nil
}

// SafeVersion: v is a release version made only of what a file name may
// hold (vMAJOR.MINOR.PATCH, a pre-release of letters, digits, '.' and '-'),
// so it may name a folder.
func SafeVersion(v string) bool { return safeVersion.MatchString(v) }

var safeVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z][0-9A-Za-z.-]{0,63})?$`)

// Latest fetches and verifies the newest release's manifest at url, with the
// keys this build trusts and any next key endorsed before (in StateFile), and
// installs nothing and records nothing: what /version shows as "latest".
func Latest(ctx context.Context, f *Fetcher, url string, keys []PublicKey, home string) (*Manifest, error) {
	body, err := f.Small(ctx, url, MaxManifest)
	if err != nil {
		return nil, err
	}
	sig, err := f.Small(ctx, url+".minisig", MaxSig)
	if err != nil {
		return nil, err
	}
	keys = append([]PublicKey(nil), keys...)
	for _, line := range loadState(StateFile(home)).Keys {
		if k, err := ParsePublicKey(line); err == nil {
			keys = append(keys, k)
		}
	}
	m, _, err := VerifyManifest(body, string(sig), keys)
	return m, err
}
