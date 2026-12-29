package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Three channels (Carl 2026-12-17, docs/relay.md "Channels",
// docs/decisions.md "Three channels: unstable, beta, release"), one per
// step of the branch model (dev → vX.Y.x rc tags → final tags):
//
//   - release: the newest final release (GitHub's latest release: ManifestURL),
//     signed. What every release build follows unless told otherwise.
//   - beta: the newest release candidate, or the newest final when it is
//     newer than every rc (sign-release.sh puts whichever is newest on the
//     rolling prerelease tagged beta-channel: RCURL). A full signed release
//     build, verified exactly as a release (minisign, the trusted comment
//     "dun <version> manifest", sha256 and size), its own replay record
//     (rc_version) kept apart from the release's.
//   - unstable: every dev that passes CI (ci.yml's unstable job, to the
//     rolling prerelease tagged unstable, dun-unstable-manifest.json:
//     UnstableURL). UNSIGNED: what is trusted is GitHub's TLS and the
//     repository's CI. It must say "channel": "unstable", carry dev
//     versions (the newest tag plus a dev suffix: vX.Y.Z-rc.N.dev.M.g<sha>
//     after an rc, vX.Y.Z-dev.M.g<sha> after a final's X.Y.(Z-1)), and
//     name archives beside it, each
//     checked by sha256 and size. Built for some platforms only (Makefile
//     UNSTABLE_TARGETS).
//
// The channel followed is the update.json's "channel" when set (dun update
// --channel / dun-acp update --channel write it, so the timer keeps
// following it), else the build's own (BuildChannel).
//
// No downgrade within a channel. A build the channel does not publish (an
// rc or a dev build on release, a dev build on beta, an rc or a release on
// unstable) is replaced by the channel's newest whatever its version: that
// is what a switch asks for (beta → release installs the newest final even
// when it is older than the rc; unstable → beta or release likewise). The
// release's signature and replay checks stay.
//
// Before three channels (v0.26 and its dev builds) "beta" named the dev
// builds: their manifest was dun-beta-manifest.json on the tag beta, with
// vX.Y.Z-beta.N versions and "channel": "beta". For one release those are
// still read as unstable: an update.json "beta" written then (no
// "channels": 3 beside it) means unstable, and is rewritten so on its
// owner's first read (ChannelOf); a -beta.N version is an unstable
// build's; and when the unstable manifest is not there (404), the old one
// is read instead, accepted only as an unstable manifest.

// The channels.
const (
	ChannelRelease  = "release"
	ChannelBeta     = "beta"
	ChannelUnstable = "unstable"
)

// The channels' new names (docs/decisions.md "Channels dev, rc, release",
// step 1): dev is unstable, rc is beta. Every place a channel is read
// takes them (a flag, update.json, the desk's request, a manifest's
// "channel"), and CanonicalChannel turns them into the old names, which
// are all that is written or passed on, so a build that knows only the old
// names reads what this one writes. Nothing is published under the new
// names yet.
const (
	ChannelDev = "dev"
	ChannelRC  = "rc"
)

// CanonicalChannel is c in the words the code and its files use: dev →
// unstable, rc → beta, anything else as it is.
func CanonicalChannel(c string) string {
	switch c {
	case ChannelDev:
		return ChannelUnstable
	case ChannelRC:
		return ChannelBeta
	}
	return c
}

// UnstableManifestName is the unstable manifest's file name in the rolling
// release (tag UnstableTag).
const (
	UnstableManifestName = "dun-unstable-manifest.json"
	UnstableTag          = "unstable"
)

// The dev builds' manifest before three channels, still read as unstable
// for one release (legacyUnstableURL).
const (
	legacyUnstableName    = "dun-beta-manifest.json"
	legacyUnstableTag     = "beta"
	legacyUnstableChannel = "beta"
)

// channelsScheme is State.Channels when the channel was written with three
// channels.
const channelsScheme = 3

// Channels are the channels, most stable first.
var Channels = []string{ChannelRelease, ChannelBeta, ChannelUnstable}

// ValidChannel: c is a channel a client may follow, by its old name or its
// new one (CanonicalChannel).
func ValidChannel(c string) bool {
	c = CanonicalChannel(c)
	return c == ChannelRelease || c == ChannelBeta || c == ChannelUnstable
}

// ChannelWords is what a refused channel is told it may be.
const ChannelWords = "release, rc (or beta) or dev (or unstable)"

// IsUnstable: v is an unstable (dev) build's version, what CI stamps
// (Carl 2026-12-17: the newest tag plus a dev suffix,
// tools/unstable-version.sh): vX.Y.Z-rc.N.dev.M… after the rc vX.Y.Z-rc.N,
// vX.Y.Z-dev.M… after the final vX.Y.(Z-1) (or on a release line with no
// tag yet); or, for one release, the vX.Y.Z-beta.N… of a dev build from
// before three channels. Any pre-release with a "dev" identifier is one,
// wherever it stands (hasDev): v0.26.0-dev.487 knew only -dev.M… and
// refused v0.26.0-rc.2.dev.N, stranding the installs that ran it
// (2026-12-18), so a dev suffix after some other tag's pre-release is
// taken now, before CI ever stamps one.
func IsUnstable(v string) bool {
	pv, err := ParseVersion(v)
	if err != nil {
		return false
	}
	return hasDev(pv.pre) || isPre(pv.pre, "beta")
}

// hasDev: the pre-release pre has the identifier dev (dev.M…, rc.N.dev.M…).
func hasDev(pre string) bool {
	return pre != "" && slices.Contains(strings.Split(pre, "."), "dev")
}

// IsLegacyUnstable: v is a dev build's version from before three channels
// (vX.Y.Z-beta.N…), whose dun update knows "beta" as the dev builds.
func IsLegacyUnstable(v string) bool {
	pv, err := ParseVersion(v)
	return err == nil && isPre(pv.pre, "beta")
}

// IsRC: v is a release candidate's version (vX.Y.Z-rc.N), not an unstable
// build made after one (vX.Y.Z-rc.N.dev.M…).
func IsRC(v string) bool {
	pv, err := ParseVersion(v)
	return err == nil && isPre(pv.pre, "rc") && !hasDev(pv.pre)
}

func isPre(pre, word string) bool { return pre == word || strings.HasPrefix(pre, word+".") }

// BuildChannel is the channel a build of version follows when update.json
// names none: unstable for a dev build, beta for a release candidate,
// release for anything else.
func BuildChannel(version string) string {
	switch {
	case IsUnstable(version):
		return ChannelUnstable
	case IsRC(version):
		return ChannelBeta
	}
	return ChannelRelease
}

// Publishes: channel publishes builds of version's kind (release finals,
// beta rcs and finals, unstable dev builds). A build it does not publish
// is replaced by the channel's newest, whatever its version.
func Publishes(channel, version string) bool {
	switch CanonicalChannel(channel) {
	case ChannelUnstable:
		return IsUnstable(version)
	case ChannelBeta:
		return !IsUnstable(version)
	}
	return !IsUnstable(version) && !IsRC(version)
}

// ChannelOf is the channel the client whose state is in home follows, the
// client being a build of version: the one update.json records (SetChannel),
// else BuildChannel(version). Only a client's own home is read with it: a
// "beta" from before three channels is rewritten "unstable" here, which an
// older build would not understand (ReadChannel reads another's).
func ChannelOf(home, version string) string {
	sf := StateFile(home)
	raw := loadRawState(sf)
	st := normalize(raw)
	if ValidChannel(st.Channel) {
		if raw.Channel != st.Channel || raw.Channels != channelsScheme {
			_ = saveState(sf, st)
		}
		return st.Channel
	}
	return BuildChannel(version)
}

// ReadChannel is ChannelOf without the rewrite: the channel of another
// build's home (a release dun's, seen from dun-acp).
func ReadChannel(home, version string) string {
	if c := loadState(StateFile(home)).Channel; ValidChannel(c) {
		return c
	}
	return BuildChannel(version)
}

// SetChannel records the channel in home's update.json: every later update
// (the timer's too) follows it.
func SetChannel(home, channel string) error {
	if !ValidChannel(channel) {
		return fmt.Errorf("channel %q: %s", channel, ChannelWords)
	}
	channel = CanonicalChannel(channel) // what a build knowing only the old names reads
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	sf := StateFile(home)
	st := loadState(sf)
	st.Channel, st.FromOldBeta = channel, false
	return saveState(sf, st)
}

// OldBetaUnit: home followed the old "beta" (the dev builds, before three
// channels) and nothing has chosen a channel since, so an update unit
// written then, which runs dun-acp update --channel beta --restart …,
// still means unstable by it, not the release candidates: such a unit
// keeps working as it is (docs/relay.md "Channels"). Dropped with the old
// beta tag, after v0.27.0 has been out a while.
func OldBetaUnit(home string) bool {
	return loadState(StateFile(home)).FromOldBeta
}

// ParseUnstable reads the unstable manifest fetched from url. Nothing signs
// it: it must say it is unstable ("channel": "unstable"; "beta" on the old
// manifest, legacyUnstableName), be dun's, carry a publication time and
// unstable versions, and every dun and dun-acp archive it names must be in
// the same folder as url (the rolling release's downloads), so the manifest
// cannot send a client elsewhere.
func ParseUnstable(body []byte, url string) (*Manifest, error) {
	m, err := ParseManifest(body)
	if err != nil {
		return nil, &VerifyError{err.Error()}
	}
	want, ok := ChannelUnstable, m.Channel == ChannelUnstable || m.Channel == ChannelDev
	if strings.HasSuffix(url, "/"+legacyUnstableName) {
		want, ok = legacyUnstableChannel, m.Channel == legacyUnstableChannel
	}
	if !ok {
		return nil, &VerifyError{fmt.Sprintf("the unstable manifest says channel %q, not %s", m.Channel, want)}
	}
	if m.Product != "" && m.Product != "dun" {
		return nil, &VerifyError{fmt.Sprintf("the manifest is for product %q, not dun", m.Product)}
	}
	if !IsUnstable(m.Version) {
		return nil, &VerifyError{fmt.Sprintf("the unstable manifest's version %q is not an unstable build's", m.Version)}
	}
	if m.PublishedAt().IsZero() {
		return nil, &VerifyError{"manifest: no publication time"}
	}
	dir := url[:strings.LastIndex(url, "/")+1]
	for _, name := range []string{"dun", "dun-acp"} {
		a, ok := m.Artifacts[name]
		if !ok {
			continue
		}
		if !IsUnstable(a.Version) {
			return nil, &VerifyError{fmt.Sprintf("the unstable manifest's %s %q is not an unstable build's", name, a.Version)}
		}
		for plat, f := range a.Files {
			if !strings.HasPrefix(f.URL, dir) || strings.Contains(f.URL[len(dir):], "/") {
				return nil, &VerifyError{fmt.Sprintf("the unstable manifest's %s %s is at %s, not beside the manifest (%s)", name, plat, f.URL, dir)}
			}
		}
	}
	return m, nil
}

// legacyUnstableURL is where the dev builds' manifest was before three
// channels, beside url's rolling release (…/unstable/dun-unstable-manifest.json
// → …/beta/dun-beta-manifest.json); "" when url is not shaped so.
func legacyUnstableURL(url string) string {
	base, ok := strings.CutSuffix(url, "/"+UnstableTag+"/"+UnstableManifestName)
	if !ok {
		return ""
	}
	return base + "/" + legacyUnstableTag + "/" + legacyUnstableName
}

// FetchUnstable fetches the unstable manifest from url and checks it
// (ParseUnstable). When it is not there (404), the old one beside it
// (legacyUnstableURL) is read instead, for one release.
func FetchUnstable(ctx context.Context, f *Fetcher, url string) (*Manifest, error) {
	if url == "" {
		return nil, errors.New("this build has no unstable channel")
	}
	body, err := f.Small(ctx, url, MaxManifest)
	if IsNotFound(err) {
		if old := legacyUnstableURL(url); old != "" {
			if b, oerr := f.Small(ctx, old, MaxManifest); oerr == nil {
				return ParseUnstable(b, old)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return ParseUnstable(body, url)
}

// FetchRC fetches the beta channel's signed manifest from url and verifies
// it as a release's (Latest: the keys compiled in and a next key endorsed
// before, the trusted comment, the product); it records nothing.
func FetchRC(ctx context.Context, f *Fetcher, url string, keys []PublicKey, home string) (*Manifest, error) {
	if url == "" {
		return nil, errors.New("this build has no beta channel")
	}
	return Latest(ctx, f, url, keys, home)
}

// unstable and rc: the updater's channel.
func (u *Updater) unstable() bool { return u.channel() == ChannelUnstable }
func (u *Updater) rc() bool       { return u.channel() == ChannelBeta }

// leaving: the build installed is not one the channel followed publishes,
// so the channel's newest is installed whatever its version (Publishes).
// Its kind is its release name's (names.go): a final that ships an rc's
// bytes is a final.
func (u *Updater) leaving() bool { return u.leavingAs(u.ReleaseName()) }

func (u *Updater) leavingAs(release string) bool { return !Publishes(u.channel(), release) }

func (u *Updater) channel() string {
	if ValidChannel(u.Channel) {
		return CanonicalChannel(u.Channel)
	}
	return ChannelRelease
}

// verifiedUnstable fetches the unstable manifest (FetchUnstable); one older
// than an unstable manifest seen before is refused, and it is recorded as
// seen. The release's record is not touched: an unstable build never raises
// the release's replay floor.
func (u *Updater) verifiedUnstable(ctx context.Context, st *State, sf string) (*Manifest, error) {
	m, err := FetchUnstable(ctx, u.Fetch, u.UnstableURL)
	if err != nil {
		return nil, err
	}
	mv, _ := ParseVersion(m.Version)
	if prev, err := ParseVersion(st.UnstableVersion); err == nil && mv.Compare(prev) < 0 {
		return nil, &VerifyError{fmt.Sprintf("the unstable manifest is %s, older than %s seen before", m.Version, st.UnstableVersion)}
	}
	st.UnstableVersion, st.UnstablePublished = m.Version, m.Published
	if err := saveState(sf, *st); err != nil {
		return nil, err
	}
	return m, nil
}

// NoBuildFor is why channel cannot be followed by artifact on plat: its
// newest, m, names no build of it there (the unstable builds are for some
// platforms only: Makefile UNSTABLE_TARGETS). nil when it does.
func NoBuildFor(m *Manifest, channel, artifact, plat string) error {
	if _, _, ok := m.File(artifact, plat); ok {
		return nil
	}
	return fmt.Errorf("no %s build for %s", channel, strings.Replace(plat, "_", "/", 1))
}

// CheckChannel is what a switch to channel asks first, so that no client
// follows a channel that can never install: the channel's newest manifest,
// fetched and checked as an update checks it (recording nothing), names u's
// artifact for u's platform. Release is not asked: every platform has it.
func (u *Updater) CheckChannel(ctx context.Context, channel string) error {
	var m *Manifest
	var err error
	switch CanonicalChannel(channel) {
	case ChannelUnstable:
		m, err = FetchUnstable(ctx, u.Fetch, u.UnstableURL)
	case ChannelBeta:
		m, err = FetchRC(ctx, u.Fetch, u.RCURL, u.Keys, u.Home)
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("the %s manifest: %w", channel, err)
	}
	return NoBuildFor(m, channel, u.artifact(), u.Platform)
}
