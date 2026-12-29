package update

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// A manifest is what one dun release publishes beside its archives
// (dun-manifest.json, signed as a whole by dun-manifest.json.minisig): the
// downloads of dun, dun-acp (the gateway, cmd/dun-acp) and dun's tools
// (raglit) at the versions tested together. Each file names its
// URL, sha256 and size per os_arch:
//
//	{"schema": 1, "version": "v0.4.0", "published": "2026-11-02T10:00:00Z",
//	 "summary": "one line on what changed",
//	 "key_next": {"key": "RWQ…", "signature": "untrusted comment: …"},
//	 "artifacts": {"dun": {"version": "v0.4.0", "files": {"linux_amd64":
//	   {"url": "https://…/dun_linux_amd64.tar.gz", "sha256": "…", "size": 123}}}}}
//
// key_next is how the signing key rotates: the next key, endorsed by the key
// that signs this manifest (a minisign signature over the key's base64
// line). A client that verifies such a manifest trusts the next key from
// then on (State.Keys), so a later manifest signed by it verifies.
//
// Two names (docs/notes/build-once-promote.md): the top "version" is the
// release's name; an artifact's "version" is the tag its binary was built
// as, what that binary stamps and prints first in --version, and "commit"
// (since 2026-12-29; omitted before) the commit built. They are equal in a
// release built at its own tag. A final that ships an rc's bytes names
// artifacts built as the rc: an older client compares the artifact's
// version with its own stamp, so it installs those bytes once and never
// again.
//
// A new binary is a new key in "artifacts", never a new schema: every client
// since v0.1.1 parses every entry the same way (a release version, files with
// an http(s) URL, a sha256 and a size) and looks up only the names it knows,
// so "dun-acp" (added 2026-12-11) is read by old dun builds and ignored.
// TestManifest_OldClients pins this.

// Schema is the manifest format this build reads.
const Schema = 1

// Limits on what is read from the network.
const (
	MaxManifest = 1 << 20
	MaxSig      = 4 << 10
	MaxArchive  = 512 << 20
)

type Manifest struct {
	Schema    int                 `json:"schema"`
	Product   string              `json:"product,omitempty"` // absent = "dun"
	Version   string              `json:"version"`
	Published string              `json:"published"`
	Summary   string              `json:"summary,omitempty"`
	Channel   string              `json:"channel,omitempty"` // "unstable" (or "dev") in the unstable manifest (channels.go); a signed one refuses any but release (or "rc")
	Commit    string              `json:"commit,omitempty"`  // the commit built (an unstable build's)
	KeyNext   *Endorsement        `json:"key_next,omitempty"`
	Artifacts map[string]Artifact `json:"artifacts"`
}

type Artifact struct {
	Version string          `json:"version"`          // the tag the binary was built as (its build identity)
	Commit  string          `json:"commit,omitempty"` // the commit built; "" in a manifest from before 2026-12-29, and a tool's
	Files   map[string]File `json:"files"`
}

type File struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Endorsement is a key signed by another.
type Endorsement struct {
	Key       string `json:"key"`       // the base64 key line
	Signature string `json:"signature"` // a .minisig over Key's bytes
}

// Platform is a files key: "linux_amd64".
func Platform(goos, goarch string) string { return goos + "_" + goarch }

// ParseManifest reads and checks a manifest's shape. It does not verify a
// signature: VerifyManifest does, and the embedded one (release.Deps) is
// trusted as part of the binary.
func ParseManifest(b []byte) (*Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if m.Schema != Schema {
		return nil, fmt.Errorf("manifest: schema %d, this build reads %d", m.Schema, Schema)
	}
	for name, a := range m.Artifacts {
		if _, err := ParseVersion(a.Version); err != nil {
			return nil, fmt.Errorf("manifest: %s: %w", name, err)
		}
		for plat, f := range a.Files {
			if err := f.check(); err != nil {
				return nil, fmt.Errorf("manifest: %s %s: %w", name, plat, err)
			}
		}
	}
	return &m, nil
}

func (f File) check() error {
	u, err := url.Parse(f.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("bad url %q", f.URL)
	}
	if h, err := hex.DecodeString(f.SHA256); err != nil || len(h) != 32 {
		return fmt.Errorf("bad sha256 %q", f.SHA256)
	}
	if f.Size <= 0 || f.Size > MaxArchive {
		return fmt.Errorf("bad size %d", f.Size)
	}
	return nil
}

// PublishedAt is the manifest's publication time (zero when unset).
func (m *Manifest) PublishedAt() time.Time {
	t, _ := time.Parse(time.RFC3339, m.Published)
	return t
}

// File is name's download for plat, if the manifest has one.
func (m *Manifest) File(name, plat string) (Artifact, File, bool) {
	a, ok := m.Artifacts[name]
	if !ok {
		return Artifact{}, File{}, false
	}
	f, ok := a.Files[plat]
	return a, f, ok
}

// checkSigned is what VerifyManifest asks of a signed manifest once its
// signature and trusted comment hold.
func checkSigned(m *Manifest) error {
	if m.Product != "" && m.Product != "dun" {
		return &VerifyError{fmt.Sprintf("the manifest is for product %q, not dun", m.Product)}
	}
	// An unstable build is never a release, whatever signs it (channels.go).
	// "rc" is the beta channel's new name (CanonicalChannel), which a
	// signed rc manifest may say once the manifests switch (step 2 of
	// docs/decisions.md "Channels dev, rc, release"); the release channel
	// refuses it (verifiedSigned), as it refuses an rc's version.
	if m.Channel != "" && m.Channel != ChannelRelease && m.Channel != ChannelRC {
		return &VerifyError{fmt.Sprintf("the manifest is for channel %q, not a release", m.Channel)}
	}
	if m.PublishedAt().IsZero() {
		return &VerifyError{"manifest: no publication time"}
	}
	return nil
}

// VerifyManifest checks body's signature with one of keys, then parses it.
// The signature's trusted comment must be "dun <version> manifest" (what
// make release writes), and a "product" field, if present, must be "dun".
// It returns the manifest, and the next key when key_next is present and
// endorsed by the key that signed the manifest.
func VerifyManifest(body []byte, sig string, keys []PublicKey) (*Manifest, *PublicKey, error) {
	if len(keys) == 0 {
		return nil, nil, ErrNoKey
	}
	signer, parsed, err := verifyAnySig(body, sig, keys)
	if err != nil {
		return nil, nil, &VerifyError{"the manifest's signature: " + err.Error()}
	}
	m, err := ParseManifest(body)
	if err != nil {
		return nil, nil, &VerifyError{err.Error()}
	}
	if _, err := ParseVersion(m.Version); err != nil {
		return nil, nil, &VerifyError{"manifest version: " + err.Error()}
	}
	// The key also signs other products' manifests (para). Bind this one to
	// dun before anything is trusted or recorded from it.
	if want := "dun " + m.Version + " manifest"; parsed.Trusted != want {
		return nil, nil, &VerifyError{fmt.Sprintf("the manifest is for %q, not dun (want %q)", parsed.Trusted, want)}
	}
	if err := checkSigned(m); err != nil {
		return nil, nil, err
	}
	if m.KeyNext == nil {
		return m, nil, nil
	}
	next, err := ParsePublicKey(m.KeyNext.Key)
	if err != nil {
		return nil, nil, &VerifyError{"key_next: " + err.Error()}
	}
	if _, err := VerifyAny([]byte(m.KeyNext.Key), m.KeyNext.Signature, []PublicKey{signer}); err != nil {
		return nil, nil, &VerifyError{"key_next is not endorsed by the manifest's key: " + err.Error()}
	}
	return m, &next, nil
}

// VerifyError is a check that failed on what was downloaded — a signature,
// a checksum, an archive — as opposed to a network that did not answer. It
// is said to the person; an unreachable network is not.
type VerifyError struct{ why string }

func (e *VerifyError) Error() string { return e.why }

// IsVerify reports whether err is a failed check.
func IsVerify(err error) bool {
	var v *VerifyError
	return errors.As(err, &v)
}

// Version is a parsed vMAJOR.MINOR.PATCH[-pre][+build].
type Version struct {
	n   [3]int
	pre string
}

// ParseVersion reads a release version; anything else ("dev", a git
// describe with a commit count) is an error.
func ParseVersion(s string) (Version, error) {
	rest, ok := strings.CutPrefix(s, "v")
	if !ok {
		return Version{}, fmt.Errorf("not a release version: %q", s)
	}
	rest, _, _ = strings.Cut(rest, "+")
	core, pre, _ := strings.Cut(rest, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("not a release version: %q", s)
	}
	var v Version
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || (len(p) > 1 && p[0] == '0') {
			return Version{}, fmt.Errorf("not a release version: %q", s)
		}
		v.n[i] = n
	}
	v.pre = pre
	return v, nil
}

// Compare is -1, 0 or 1. A pre-release is before its release; two
// pre-releases compare by semver's rule: identifier by identifier (split on
// '.'), numbers as numbers and before words, words as strings, and a
// shorter list before a longer one it begins (dev.9 < dev.10 < dev.10.g1; dev < rc).
func (a Version) Compare(b Version) int {
	for i := range a.n {
		if a.n[i] != b.n[i] {
			if a.n[i] < b.n[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	}
	return comparePre(a.pre, b.pre)
}

func comparePre(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, y := as[i], bs[i]
		xn, xerr := strconv.ParseUint(x, 10, 64)
		yn, yerr := strconv.ParseUint(y, 10, 64)
		switch {
		case xerr == nil && yerr == nil:
			if xn != yn {
				if xn < yn {
					return -1
				}
				return 1
			}
		case xerr == nil:
			return -1
		case yerr == nil:
			return 1
		default:
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(as) < len(bs):
		return -1
	case len(as) > len(bs):
		return 1
	}
	return 0
}
