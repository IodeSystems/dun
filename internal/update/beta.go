package update

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// The beta channel (Carl 2026-12-12, docs/relay.md "The beta channel",
// docs/decisions.md): every dev that passes CI is built and published,
// unsigned, to a rolling GitHub prerelease (tag beta) with its own manifest,
// dun-beta-manifest.json, for the staging box beta.dun. A client follows it
// only when its channel is beta:
//
//   - the channel is the update.json's "channel" when set (dun-acp update
//     --channel beta|release writes it, so the timer keeps following it),
//     else the build's own (a beta build follows beta, anything else
//     release);
//   - a beta manifest is read only on channel beta, only from the URL
//     compiled into the build (release.BetaManifestURL: TLS to GitHub), and
//     only if it says "channel": "beta". It has no signature: what is
//     trusted is GitHub's TLS and the repository's CI. Every archive's
//     sha256 and size are checked against it as for a release, and the
//     archives it names must sit beside it (the same release's downloads);
//   - a release manifest that says "channel": "beta" is refused, signed or
//     not, and on channel release the beta URL is never fetched;
//   - leaving beta (channel release on a beta build) installs the newest
//     release even when its version is lower than the beta's: the one
//     downgrade allowed, since the release is signed and its replay checks
//     stay.

// The channels.
const (
	ChannelRelease = "release"
	ChannelBeta    = "beta"
)

// BetaManifestName is the beta manifest's file name in the rolling release.
const BetaManifestName = "dun-beta-manifest.json"

// ValidChannel: c is a channel a client may follow.
func ValidChannel(c string) bool { return c == ChannelRelease || c == ChannelBeta }

// ChannelOf is the channel the client whose state is in home follows: the
// one update.json records (SetChannel), else its build's own (stamp: the
// main.channel it was built with; "beta" follows beta, anything else
// release).
func ChannelOf(home, stamp string) string {
	if c := loadState(StateFile(home)).Channel; ValidChannel(c) {
		return c
	}
	if stamp == ChannelBeta {
		return ChannelBeta
	}
	return ChannelRelease
}

// SetChannel records the channel in home's update.json: every later update
// (the timer's too) follows it.
func SetChannel(home, channel string) error {
	if !ValidChannel(channel) {
		return fmt.Errorf("channel %q: release or beta", channel)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	sf := StateFile(home)
	st := loadState(sf)
	st.Channel = channel
	return saveState(sf, st)
}

// IsBeta: v is a beta build's version (vX.Y.Z-beta.N…, what CI stamps).
func IsBeta(v string) bool {
	pv, err := ParseVersion(v)
	return err == nil && (pv.pre == "beta" || strings.HasPrefix(pv.pre, "beta."))
}

// ParseBeta reads the beta manifest fetched from url. Nothing signs it: it
// must say it is a beta ("channel": "beta"), be dun's, carry a publication
// time and beta versions, and every dun and dun-acp archive it names must
// be in the same folder as url (the rolling release's downloads), so the
// manifest cannot send a client elsewhere.
func ParseBeta(body []byte, url string) (*Manifest, error) {
	m, err := ParseManifest(body)
	if err != nil {
		return nil, &VerifyError{err.Error()}
	}
	if m.Channel != ChannelBeta {
		return nil, &VerifyError{fmt.Sprintf("the beta manifest says channel %q, not beta", m.Channel)}
	}
	if m.Product != "" && m.Product != "dun" {
		return nil, &VerifyError{fmt.Sprintf("the manifest is for product %q, not dun", m.Product)}
	}
	if !IsBeta(m.Version) {
		return nil, &VerifyError{fmt.Sprintf("the beta manifest's version %q is not a beta's", m.Version)}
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
		if !IsBeta(a.Version) {
			return nil, &VerifyError{fmt.Sprintf("the beta manifest's %s %q is not a beta's", name, a.Version)}
		}
		for plat, f := range a.Files {
			if !strings.HasPrefix(f.URL, dir) || strings.Contains(f.URL[len(dir):], "/") {
				return nil, &VerifyError{fmt.Sprintf("the beta manifest's %s %s is at %s, not beside the manifest (%s)", name, plat, f.URL, dir)}
			}
		}
	}
	return m, nil
}

// beta is the updater's channel beta: Channel says so and BetaURL is set.
func (u *Updater) beta() bool { return u.Channel == ChannelBeta }

// leavingBeta: on channel release with a beta build installed, the newest
// release is installed whatever its version.
func (u *Updater) leavingBeta() bool { return !u.beta() && IsBeta(u.Current) }

// verifiedBeta fetches the beta manifest from BetaURL and checks it
// (ParseBeta); one older than a beta seen before is refused, and it is
// recorded as seen. The release's record (Version, Published) is not
// touched: a beta never raises the release's replay floor.
func (u *Updater) verifiedBeta(ctx context.Context, st *State, sf string) (*Manifest, error) {
	if u.BetaURL == "" {
		return nil, fmt.Errorf("this build has no beta channel")
	}
	body, err := u.Fetch.Small(ctx, u.BetaURL, MaxManifest)
	if err != nil {
		return nil, err
	}
	m, err := ParseBeta(body, u.BetaURL)
	if err != nil {
		return nil, err
	}
	mv, _ := ParseVersion(m.Version)
	if prev, err := ParseVersion(st.BetaVersion); err == nil && mv.Compare(prev) < 0 {
		return nil, &VerifyError{fmt.Sprintf("the beta manifest is %s, older than %s seen before", m.Version, st.BetaVersion)}
	}
	st.BetaVersion, st.BetaPublished = m.Version, m.Published
	if err := saveState(sf, *st); err != nil {
		return nil, err
	}
	return m, nil
}

// latestBeta is the beta manifest, checked, recording nothing (--check).
func (u *Updater) latestBeta(ctx context.Context) (*Manifest, error) {
	if u.BetaURL == "" {
		return nil, fmt.Errorf("this build has no beta channel")
	}
	body, err := u.Fetch.Small(ctx, u.BetaURL, MaxManifest)
	if err != nil {
		return nil, err
	}
	return ParseBeta(body, u.BetaURL)
}

// NoBetaFor is why channel beta cannot be followed by artifact on plat:
// the beta m names no build of it there (CI builds the beta for some
// platforms only: Makefile BETA_TARGETS). nil when it does.
func NoBetaFor(m *Manifest, artifact, plat string) error {
	if _, _, ok := m.File(artifact, plat); ok {
		return nil
	}
	return fmt.Errorf("no beta build for %s", strings.Replace(plat, "_", "/", 1))
}

// CheckBeta fetches the beta manifest at url, checks it (ParseBeta) and
// says whether it has artifact for plat: what a switch to channel beta asks
// first, so that no client follows a channel that can never install.
func CheckBeta(ctx context.Context, f *Fetcher, url, artifact, plat string) error {
	if url == "" {
		return fmt.Errorf("this build has no beta channel")
	}
	body, err := f.Small(ctx, url, MaxManifest)
	if err != nil {
		return fmt.Errorf("the beta manifest: %w", err)
	}
	m, err := ParseBeta(body, url)
	if err != nil {
		return err
	}
	return NoBetaFor(m, artifact, plat)
}
