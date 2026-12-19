package update

import (
	"fmt"
)

// Accepts is the publish check (docs/decisions.md "Channels dev, rc,
// release", step 1): would this updater, a build of u.Current following
// u's channel, take a build of version offered by the manifest body
// (nil: by its name alone), as if body were fetched from the channel's URL
// (UnstableURL, RCURL or ManifestURL) with the signature sig ("": none
// given, so a signed channel's manifest is checked for all but its
// signature)? It is the code an update runs (ParseUnstable,
// VerifyManifest, the release channel's refusal of an rc or a dev build,
// Publishes and the downgrade refusal), and it fetches nothing, installs
// nothing and reads or records no update.json: the replay floor of a
// client's own history is that client's, not the publisher's. nil when it
// would take it. On 2026-12-18 v0.26.0-dev.487's updater refused
// v0.26.0-rc.2.dev.N ("not an unstable build's"), and the installs that
// ran it were stranded; ci.yml asks the last published updater of each
// channel this before a dev build is published (tools/check-accepts.sh).
func (u *Updater) Accepts(version string, body []byte, sig string) error {
	if _, err := ParseVersion(version); err != nil {
		return fmt.Errorf("the version %q: %w", version, err)
	}
	cur, err := ParseVersion(u.Current)
	if err != nil {
		return fmt.Errorf("this build %q is a development build: it takes no update", u.Current)
	}
	ch := u.channel()
	offered := version
	if body != nil {
		m, err := u.parseOffered(body, sig)
		if err != nil {
			return err
		}
		if m.Version != version {
			return fmt.Errorf("the manifest is %s's, not %s's", m.Version, version)
		}
		a, _, ok := m.File(u.artifact(), u.Platform)
		if !ok {
			return fmt.Errorf("the manifest names no %s for %s", u.artifact(), u.Platform)
		}
		if _, err := ParseVersion(a.Version); err != nil {
			return &VerifyError{u.artifact() + "'s version: " + err.Error()}
		}
		offered = a.Version
	}
	if !Publishes(ch, offered) {
		return fmt.Errorf("%s is not a build the %s channel publishes", offered, ch)
	}
	av, _ := ParseVersion(offered)
	switch c := av.Compare(cur); {
	case c == 0:
		return fmt.Errorf("%s is this build: nothing to take", offered)
	case c < 0 && !u.leaving():
		return fmt.Errorf("%s is older than this %s: a downgrade is refused", offered, u.Current)
	}
	return nil
}

// parseOffered checks body as the channel's update checks a fetched
// manifest, but for what is a client's own (its replay record).
func (u *Updater) parseOffered(body []byte, sig string) (*Manifest, error) {
	if u.unstable() {
		if u.UnstableURL == "" {
			return nil, fmt.Errorf("this build has no unstable channel")
		}
		return ParseUnstable(body, u.UnstableURL)
	}
	var m *Manifest
	if sig != "" {
		var err error
		if m, _, err = VerifyManifest(body, sig, u.Keys); err != nil {
			return nil, err
		}
	} else {
		var err error
		if m, err = ParseManifest(body); err != nil {
			return nil, &VerifyError{err.Error()}
		}
		if _, err := ParseVersion(m.Version); err != nil {
			return nil, &VerifyError{"manifest version: " + err.Error()}
		}
		if err := checkSigned(m); err != nil {
			return nil, err
		}
	}
	if !u.rc() && (IsRC(m.Version) || IsUnstable(m.Version) || m.Channel == ChannelRC) {
		return nil, &VerifyError{fmt.Sprintf("the release manifest is %s's, not a release's", m.Version)}
	}
	return m, nil
}
