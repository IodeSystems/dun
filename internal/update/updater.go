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
	// Channel is the channel followed (channels.go): "" is the build's own.
	Channel string `json:"channel,omitempty"`
	// Channels is 3 when Channel was written with three channels; a "beta"
	// without it is from before them, and means unstable (normalize).
	Channels int `json:"channels,omitempty"`
	// FromOldBeta: Channel came from the old "beta" (the dev builds), and
	// nothing has chosen a channel since (SetChannel clears it): an old
	// update unit's --channel beta is still its word for unstable
	// (OldBetaUnit). For the transition; dropped with the old beta tag.
	FromOldBeta bool `json:"from_old_beta,omitempty"`
	// The newest unstable manifest seen, and the newest beta-channel (rc)
	// manifest, each kept apart from the release's: neither raises the
	// release's replay floor, nor the release theirs.
	UnstableVersion   string `json:"unstable_version,omitempty"`
	UnstablePublished string `json:"unstable_published,omitempty"`
	RCVersion         string `json:"rc_version,omitempty"`
	RCPublished       string `json:"rc_published,omitempty"`
	// The unstable record before three channels, read into the unstable
	// one (normalize) and never written again.
	LegacyBetaVersion   string `json:"beta_version,omitempty"`
	LegacyBetaPublished string `json:"beta_published,omitempty"`
	// Proved is the last build an update's check saw serve a desk here
	// (dun-acp's check, cmd/dun-acp/proof.go; docs/relay.md "Checking an
	// update"); Check is the last check, running or done.
	Proved *Proved `json:"proved,omitempty"`
	Check  *Check  `json:"check,omitempty"`
}

// Proved is a build a check passed: its file id (device:inode), version,
// the routes it served, and whether its relay link was up.
type Proved struct {
	File    string    `json:"file"`
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Routes  []string  `json:"routes,omitempty"`
	Link    bool      `json:"link,omitempty"`
}

// Check is one check of the build at Exe. State: CheckRunning,
// CheckProved, CheckFailed (Reason).
type Check struct {
	File    string    `json:"file"`
	Version string    `json:"version,omitempty"`
	At      time.Time `json:"at"`
	State   string    `json:"state"`
	Reason  string    `json:"reason,omitempty"`
}

// Check states.
const (
	CheckRunning = "checking"
	CheckProved  = "proved"
	CheckFailed  = "failed"
)

// EditState changes home's update.json with f.
func EditState(home string, f func(*State)) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	sf := StateFile(home)
	st := loadState(sf)
	f(&st)
	return saveState(sf, st)
}

// StateFile is the check's state in dun's home.
func StateFile(home string) string { return filepath.Join(home, "update.json") }

// LoadState reads the check's state ("" fields when there is none).
func LoadState(path string) State { return loadState(path) }

func loadState(path string) State { return normalize(loadRawState(path)) }

// loadRawState is update.json as written.
func loadRawState(path string) State {
	var s State
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// normalize reads a state from before three channels as one with them
// (channels.go): its "beta" channel is unstable, its beta record the
// unstable one. Nothing is written; the next save writes it so.
func normalize(s State) State {
	if s.Channel == legacyUnstableChannel && s.Channels != channelsScheme {
		s.Channel, s.FromOldBeta = ChannelUnstable, true
	}
	s.Channel = CanonicalChannel(s.Channel) // "dev" or "rc", the new names
	if s.LegacyBetaVersion != "" {
		if s.UnstableVersion == "" {
			s.UnstableVersion, s.UnstablePublished = s.LegacyBetaVersion, s.LegacyBetaPublished
		}
		s.LegacyBetaVersion, s.LegacyBetaPublished = "", ""
	}
	if s.Channel != "" {
		s.Channels = channelsScheme
	}
	return s
}

// saveState writes s, whose Channel is in three channels' words (it came
// from loadState, or was set so), and says so (Channels).
func saveState(path string, s State) error {
	if s.Channel != "" {
		s.Channels = channelsScheme
	}
	s.LegacyBetaVersion, s.LegacyBetaPublished = "", ""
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
	// Channel is the channel followed (channels.go): ChannelUnstable reads
	// the unsigned unstable manifest at UnstableURL, ChannelBeta the signed
	// manifest at RCURL (verified as a release's), anything else the signed
	// release's at ManifestURL; no other channel's URL is fetched.
	Channel     string
	UnstableURL string
	RCURL       string
	// Commit is this build's commit (main.commit; "" when not stamped):
	// with Current, its build identity. Its release name is read, not
	// given (ReleaseName, names.go).
	Commit string
}

// PrevSuffix names the binary an update replaced, beside it.
const PrevSuffix = ".prev"

func (u *Updater) artifact() string {
	if u.Artifact == "" {
		return "dun"
	}
	return u.Artifact
}

// Result is what a check did. Staged: a new build is at Exe. Named: the
// build in place is now named that release (an rc's bytes promoted to its
// final), and nothing was downloaded.
type Result struct {
	Checked bool
	Staged  bool
	Named   string
	// Latest is the newest release the check read (the manifest's
	// version, a release name), what Available returns too; "" when no
	// manifest was read.
	Latest  string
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
	if _, err := ParseVersion(u.Current); err != nil {
		return Result{}, fmt.Errorf("this build: %w", err)
	}
	rel := u.ReleaseName()
	cur, err := ParseVersion(rel)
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
	if u.leaving() {
		floor = nil // to the channel's newest, whatever its version
	}
	m, err := u.verified(ctx, &st, sf, floor)
	if err != nil {
		return res, err
	}
	res.Latest = m.Version

	name := u.artifact()
	a, file, ok := m.File(name, u.Platform)
	if !ok {
		return res, nil // no build for this platform in this release
	}
	if _, err := ParseVersion(a.Version); err != nil {
		return res, &VerifyError{name + "'s version: " + err.Error()}
	}
	switch o, err := u.judge(m, a, u.Exe); {
	case err != nil:
		return res, err
	case o == offerNothing:
		return res, nil
	case o == offerRelabel:
		if res.Named, err = u.relabel(u.Exe, m, a, file); res.Named != "" {
			res.Summary = m.Summary
		}
		return res, err
	}
	if u.KeepPrevious {
		if res.Previous, err = KeepPrevious(u.Exe); err != nil {
			return res, err
		}
	}
	if _, err := u.Fetch.Install(ctx, file, name, u.Exe); err != nil {
		return res, err
	}
	_ = recordInstall(u.Exe, m, a, file, now())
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
	switch {
	case u.unstable():
		m, err = FetchUnstable(ctx, u.Fetch, u.UnstableURL)
	case u.rc():
		m, err = FetchRC(ctx, u.Fetch, u.RCURL, u.Keys, u.Home)
	default:
		m, err = Latest(ctx, u.Fetch, u.ManifestURL, u.Keys, u.Home)
	}
	if err != nil {
		return "", false, err
	}
	a, _, ok := m.File(u.artifact(), u.Platform)
	if !ok {
		return "", false, fmt.Errorf("release %s has no %s for %s", m.Version, u.artifact(), u.Platform)
	}
	if _, err := ParseVersion(a.Version); err != nil {
		return "", false, &VerifyError{u.artifact() + "'s version: " + err.Error()}
	}
	if _, err := ParseVersion(u.Current); err != nil {
		return m.Version, false, nil // a development build is never behind
	}
	// A downgrade is not newer; a relabel downloads nothing: not newer bytes.
	o, _ := u.judge(m, a, u.Exe)
	return m.Version, o == offerInstall, nil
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
	// Its install record goes with it (installed.go): the install writes
	// exe's anew, by a rename, so this link keeps the old one.
	if err := linkInstalled(exe, prev); err != nil {
		return "", fmt.Errorf("keep the previous build's record: %w", err)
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
// kept as the new .prev, so a second Rollback undoes the first. Their
// install records swap with them.
func Rollback(exe string) error {
	prev := exe + PrevSuffix
	if _, err := os.Stat(prev); err != nil {
		return fmt.Errorf("no previous build at %s", prev)
	}
	tmp := exe + ".rollback-tmp"
	if err := linkOrCopy(exe, tmp); err != nil {
		return err
	}
	if err := linkInstalled(exe, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(prev, exe); err != nil {
		_ = os.Remove(tmp)
		_ = os.Remove(InstalledFile(tmp))
		return err
	}
	if err := os.Rename(tmp, prev); err != nil {
		return err
	}
	if err := MoveInstalled(prev, exe); err != nil { // prev's record is still the old prev's
		return err
	}
	return MoveInstalled(tmp, prev)
}

// verified fetches the newest manifest of the channel followed and checks
// it. A release's (or, on beta, the rc channel's): the manifest and its
// signature, verified with the keys this build trusts and any next key
// endorsed before, refused when older than a manifest of that channel seen
// before or than floor (a replay; floor is this build, nil for a channel
// switch), and recorded as seen in st (saved to sf). On release, an rc's
// or an unstable build's manifest is refused: GitHub's latest release never is
// one.
func (u *Updater) verified(ctx context.Context, st *State, sf string, floor *Version) (*Manifest, error) {
	switch {
	case u.unstable():
		return u.verifiedUnstable(ctx, st, sf)
	case u.rc():
		if u.RCURL == "" {
			return nil, errors.New("this build has no beta channel")
		}
		return u.verifiedSigned(ctx, st, sf, floor, u.RCURL, &st.RCVersion, &st.RCPublished)
	}
	return u.verifiedSigned(ctx, st, sf, floor, u.ManifestURL, &st.Version, &st.Published)
}

// verifiedSigned is verified for a signed manifest at url, whose channel's
// newest seen is *seenV, published *seenP.
func (u *Updater) verifiedSigned(ctx context.Context, st *State, sf string, floor *Version, url string, seenV, seenP *string) (*Manifest, error) {
	body, err := u.Fetch.Small(ctx, url, MaxManifest)
	if err != nil {
		return nil, err
	}
	sig, err := u.Fetch.Small(ctx, url+".minisig", MaxSig)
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
	if !u.rc() && (IsRC(m.Version) || IsUnstable(m.Version) || m.Channel == ChannelRC) {
		return nil, &VerifyError{fmt.Sprintf("the release manifest is %s's, not a release's", m.Version)}
	}
	mv, _ := ParseVersion(m.Version)
	// Replay: a signed manifest stays valid for ever, so one older than a
	// manifest seen before, or than this build, is refused.
	if prev, err := ParseVersion(*seenV); err == nil && mv.Compare(prev) < 0 {
		return nil, &VerifyError{fmt.Sprintf("the manifest is %s, older than %s seen before (a replay?)", m.Version, *seenV)}
	}
	if p, err := time.Parse(time.RFC3339, *seenP); err == nil && m.PublishedAt().Before(p) {
		return nil, &VerifyError{fmt.Sprintf("the manifest was published %s, before one seen %s (a replay?)", m.Published, *seenP)}
	}
	if floor != nil {
		if fv, name := u.floorOf(m, *floor); mv.Compare(fv) < 0 {
			return nil, &VerifyError{fmt.Sprintf("the manifest is %s, older than this build %s (a replay?)", m.Version, name)}
		}
	}
	*seenV, *seenP = m.Version, m.Published
	if next != nil && !slices.Contains(st.Keys, next.Line()) {
		st.Keys = append(st.Keys, next.Line())
	}
	if err := saveState(sf, *st); err != nil {
		return nil, err
	}
	return m, nil
}

// floorOf is the replay floor m is held to, and its name: floor (this
// build's release name), or this build's tag when m's artifact is this
// very build. A host renamed v0.27.0 (a promoted final's record) on beta
// meets beta-channel's v0.27.0-rc.2, its own bytes, until the final's
// manifest replaces it there: not a replay (docs/notes/build-once-promote.md
// "Promotion"). Any other build is held to the release name.
func (u *Updater) floorOf(m *Manifest, floor Version) (Version, string) {
	if a, _, ok := m.File(u.artifact(), u.Platform); ok && u.sameBuild(a) {
		if bv, err := ParseVersion(u.Current); err == nil {
			return bv, u.Current
		}
	}
	return floor, u.ReleaseName()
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
	if err := ofRelease(m, a, "dun"); err != nil {
		return res, err
	}
	if err := os.MkdirAll(filepath.Dir(u.Exe), 0o755); err != nil {
		return res, err
	}
	if _, err := u.Fetch.Install(ctx, file, "dun", u.Exe); err != nil {
		return res, err
	}
	_ = recordInstall(u.Exe, m, a, file, u.now())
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
	if u.Current != "" {
		if _, err := ParseVersion(u.Current); err != nil {
			return res, fmt.Errorf("the installed %s: %w", u.artifact(), err)
		}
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
	if _, err := ParseVersion(a.Version); err != nil || !SafeVersion(a.Version) {
		return res, &VerifyError{fmt.Sprintf("%s's version %q is not a release version", name, a.Version)}
	}
	if err := ofRelease(m, a, name); err != nil {
		return res, err
	}
	if u.Current != "" {
		// The installed build's folder is its build tag; its record is there.
		bin := dst(u.Current)
		switch o, err := u.judge(m, a, bin); {
		case err != nil:
			return res, err
		case o == offerNothing:
			return res, nil
		case o == offerRelabel:
			var err error
			if res.Named, err = u.relabel(bin, m, a, file); res.Named != "" {
				res.Summary = m.Summary
			}
			return res, err
		}
	}
	path := dst(a.Version)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return res, err
	}
	if _, err := u.Fetch.Install(ctx, file, name, path); err != nil {
		return res, err
	}
	_ = recordInstall(path, m, a, file, u.now())
	res.Staged, res.To, res.Summary = true, a.Version, m.Summary
	return res, nil
}

func (u *Updater) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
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
