package update

import (
	"fmt"
	"strings"
)

// What an updater reads of the two names (docs/notes/build-once-promote.md
// "Who reads which"): it decides by release names (newer, older, the
// channel's kind, the replay floor) and fetches by build: a manifest whose
// artifact is this very build only renames it (relabel), downloading
// nothing.

// ReleaseName is the release name of the binary at bin, the build build at
// commit: its install record's release (ReleaseOf), when the record names
// this build; else build itself. What the updater decides by (judge,
// leaving, the replay floor, Accepts) and what a person reads.
func ReleaseName(bin, build, commit string) string {
	if bin != "" {
		if r := ReleaseOf(bin, build, commit); r != "" {
			return r
		}
	}
	return build
}

// ChannelName is the name the default channel is chosen by (BuildChannel,
// through ChannelOf or ReadChannel), and nothing else reads it:
// ReleaseName, else, for an rc's build with no record, the final that
// home's update.json says it came from. An updater from before the record
// (v0.26 and older) that installed a final shipping an rc's bytes staged
// this build and saw that final on the release channel, so that host
// follows release. It is never a name to decide an update by: an rc host
// whose update.json saw a final built at its own tag would be named that
// final and never install it.
func ChannelName(bin, home, build, commit string) string {
	if r := ReleaseName(bin, build, commit); r != build || home == "" || !IsRC(build) {
		return r
	}
	st := loadState(StateFile(home))
	if st.Staged == build && st.Version == FinalOf(build) {
		return st.Version
	}
	return build
}

// FinalOf is the final an rc (vX.Y.Z-rc.N) is a candidate for: vX.Y.Z
// (tools/mkmanifest -promote and tools/checkrelease read it too).
func FinalOf(rc string) string {
	v, _, _ := strings.Cut(rc, "-")
	return v
}

// ReleaseName is the release name of the build at u.Exe (Current, at
// Commit): its record's, else Current.
func (u *Updater) ReleaseName() string { return u.releaseOf(u.Exe) }

// ChannelName is ChannelName for the build at u.Exe: what its default
// channel is chosen by.
func (u *Updater) ChannelName() string { return ChannelName(u.Exe, u.Home, u.Current, u.Commit) }

// releaseOf is ReleaseName for the build Current at bin.
func (u *Updater) releaseOf(bin string) string {
	return ReleaseName(bin, u.Current, u.Commit)
}

// sameBuild: the artifact a is the build Current (at Commit, when both name
// one): the bytes in place.
func (u *Updater) sameBuild(a Artifact) bool {
	return a.Version == u.Current && (a.Commit == "" || u.Commit == "" || a.Commit == u.Commit)
}

// offer is what a manifest m offers the build Current, whose release name
// is rel, by its artifact a.
type offer int

const (
	offerNothing offer = iota // the same release, or an older one when leaving is not asked
	offerRelabel              // this build under another release name: the record is written, nothing downloaded
	offerInstall              // another build
)

// judge is what m's artifact a offers the build at bin. A newer release, or
// any other when the channel does not publish this build (leaving), is
// taken; an older one is refused as a downgrade. bin is where the build's
// record is (u.Exe; the managed dun's folder for InstallNew).
func (u *Updater) judge(m *Manifest, a Artifact, bin string) (offer, error) {
	rel := u.releaseOf(bin)
	rv, err := ParseVersion(rel)
	if err != nil {
		return offerNothing, fmt.Errorf("this build: %w", err)
	}
	mv, err := ParseVersion(m.Version)
	if err != nil {
		return offerNothing, &VerifyError{"manifest version: " + err.Error()}
	}
	if err := ofRelease(m, a, u.artifact()); err != nil {
		return offerNothing, err
	}
	if u.sameBuild(a) {
		// A newer name (an rc's bytes promoted to its final), or this name
		// with no record yet (inferred, or never written): write it once.
		if mv.Compare(rv) >= 0 && ReleaseOf(bin, u.Current, u.Commit) != m.Version {
			return offerRelabel, nil
		}
		return offerNothing, nil
	}
	switch c := mv.Compare(rv); {
	case c == 0 && !u.leavingAs(rel):
		return offerNothing, nil
	case c < 0 && !u.leavingAs(rel):
		return offerNothing, &VerifyError{fmt.Sprintf("the manifest offers %s %s, older than this %s: a downgrade is refused", u.artifact(), m.Version, rel)}
	}
	return offerInstall, nil
}

// relabel writes the record that names the build at bin m's release. It
// returns the new name, "" when the name was that already (a record
// written where there was none). A record not written is an error: the
// next check would relabel again.
func (u *Updater) relabel(bin string, m *Manifest, a Artifact, f File) (string, error) {
	was := u.releaseOf(bin)
	if err := recordInstall(bin, m, a, f, u.now()); err != nil {
		return "", fmt.Errorf("the install record of %s: %w", bin, err)
	}
	if was == m.Version {
		return "", nil
	}
	return m.Version, nil
}

// ofRelease: m's artifact a (name) is a build of m's release, the release
// itself (built at its own tag) or an rc of it (its bytes promoted). Any
// other is refused: a newer release naming an older line's build would be
// a downgrade under a new name.
func ofRelease(m *Manifest, a Artifact, name string) error {
	if a.Version == m.Version || (IsRC(a.Version) && FinalOf(a.Version) == m.Version) {
		return nil
	}
	return &VerifyError{fmt.Sprintf("the manifest %s offers %s %s, a build of another release: a downgrade is refused", m.Version, name, a.Version)}
}
