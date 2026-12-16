// Package isoprofile is a session's isolation profile as dun carries it
// (aw4 i_1m9zsm0bh0bznfmgm0s9qp; docs/dun-acp.md "Isolation profiles"):
// one of agentkit's profiles (isolation.ProfileNames: open, loose,
// balanced, secure, paranoid), named exactly by its stamp (name, revision,
// content hash: isolation.LookupProfile). dun defines no profile of its
// own. This package is dun's side of it: reading a ref, comparing two
// profiles on agentkit's ladder, the minimum a system and a host set (the
// stricter applies), and the system settings that hold the minimums and
// the person's confirmations of a loosening.
//
// None is the absence of a profile (agentkit: "a Spec that names no
// profile behaves exactly as it did before profiles existed"): below open.
package isoprofile

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/isolation"
)

// Stamp names a profile exactly: agentkit's. The zero Stamp is None.
type Stamp = isolation.ProfileStamp

// NoneName is how None is spelled where a value is needed (an ACP choice,
// a select): no profile.
const NoneName = "none"

// None is no profile.
var None = Stamp{}

// IsNone reports whether s names no profile.
func IsNone(s Stamp) bool { return s.Name == "" }

// IsRef reports whether ref names one of agentkit's profiles ("secure",
// "balanced@v0.50"): what tells a box profile from the engine's tool
// profile (default, lean) on --profile.
func IsRef(ref string) bool {
	name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(ref)), "@")
	return slices.Contains(isolation.ProfileNames, name)
}

// Lookup is ref's stamp: "secure", "secure@v0.51", or "none"/"" (None).
func Lookup(ref string) (Stamp, error) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	if ref == "" || ref == NoneName {
		return None, nil
	}
	return isolation.LookupProfile(ref)
}

// Ref is s as a ref with its revision ("secure@v0.51"), "" for None.
func Ref(s Stamp) string {
	if IsNone(s) {
		return ""
	}
	return s.Name + "@" + s.Revision
}

// Name is s's name, NoneName for None.
func Name(s Stamp) string {
	if IsNone(s) {
		return NoneName
	}
	return s.Name
}

// Verify checks that s is a profile this release resolves to the same
// tables: its revision is known here and its hash is that revision's. A
// stamp saved by another release whose tables differ is refused, never
// read as the name alone.
func Verify(s Stamp) error {
	if IsNone(s) {
		return nil
	}
	got, err := isolation.LookupProfile(s.Name + "@" + s.Revision)
	if err != nil {
		return err
	}
	if got.Hash != s.Hash {
		return fmt.Errorf("profile %s: hash %s, but this release's %s@%s is %s", s.Name, s.Hash, got.Name, got.Revision, got.Hash)
	}
	return nil
}

// rank is s's place on agentkit's ladder (isolation.ProfileNames, weakest
// first: each stronger profile denies everything a weaker one denies,
// dimension by dimension); None is -1.
func rank(s Stamp) int {
	if IsNone(s) {
		return -1
	}
	return slices.Index(isolation.ProfileNames, s.Name)
}

// The directions of a change, as agentkit's profile updates label them
// (isolation/profiledirection.go).
const (
	Same    = "same"
	Tighten = "tighten"
	Loosen  = "loosen"
)

// Direction is which way moving from one profile to another goes. Two
// revisions of one name are not ordered by anything agentkit exports, so
// a move between them counts as a loosening: it is asked, never assumed
// to be safe.
func Direction(from, to Stamp) string {
	switch {
	case from == to:
		return Same
	case IsNone(from) != IsNone(to) || from.Name != to.Name:
		if rank(to) > rank(from) {
			return Tighten
		}
		return Loosen
	}
	return Loosen // the same name in another revision
}

// Below reports whether p is looser than min: starting at it, or moving a
// session to it, needs the person's confirmation.
func Below(p, min Stamp) bool { return Direction(min, p) == Loosen }

// Stricter is the stricter of a and b: the minimum that applies when a
// system and a host each set one. Two revisions of one name: the later
// revision in agentkit's list.
func Stricter(a, b Stamp) Stamp {
	if a.Name == b.Name && a.Revision != b.Revision {
		revs := isolation.ProfileRevisions()
		if slices.Index(revs, b.Revision) > slices.Index(revs, a.Revision) {
			return b
		}
		return a
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}

// Profiles is every profile of this release's revision, weakest first.
func Profiles() []Stamp {
	out := make([]Stamp, 0, len(isolation.ProfileNames))
	for _, n := range isolation.ProfileNames {
		if s, err := isolation.LookupProfile(n); err == nil {
			out = append(out, s)
		}
	}
	return out
}

// The system settings (op set in the system's log, approved with a
// passkey or the authenticator's code, as every system change is).
const (
	// SystemSubject holds the system's minimum: a Stamp in JSON; empty
	// (or None) is none.
	SystemSubject = "profile.minimum"
	hostPrefix    = "profile.minimum."
	loosenPrefix  = "profile.loosen."
)

// HostSubject holds host's minimum (hostID: acpsys.HostID of its signing
// key; its first 16 hex, as trust's subjects).
func HostSubject(hostID string) string { return hostPrefix + short(hostID) }

// LoosenSubject is the subject of the person's confirmations of a
// loosening on host: one subject per host, each confirmation a change
// History keeps.
func LoosenSubject(hostID string) string { return loosenPrefix + short(hostID) }

func short(id string) string {
	if len(id) > 16 {
		return id[:16]
	}
	return id
}

// ReadSetting is a minimum setting's value: None for no value or None's.
// A value that is not a stamp this release resolves to the same tables is
// an error: the caller fails closed.
func ReadSetting(v []byte) (Stamp, error) {
	if len(strings.TrimSpace(string(v))) == 0 {
		return None, nil
	}
	var s Stamp
	if err := json.Unmarshal(v, &s); err != nil {
		return None, fmt.Errorf("profile setting: %w", err)
	}
	if err := Verify(s); err != nil {
		return None, err
	}
	return s, nil
}

// Minimum is the minimums that apply on a host.
type Minimum struct {
	System Stamp `json:"system"`
	Host   Stamp `json:"host"`
	// Err is why a setting could not be read ("" none): every start and
	// change is then asked, as if below the minimum.
	Err string `json:"error,omitempty"`
}

// Effective is the stricter of the two.
func (m Minimum) Effective() Stamp { return Stricter(m.System, m.Host) }

// Needs reports whether p needs the person's confirmation against m.
func (m Minimum) Needs(p Stamp) bool { return m.Err != "" || Below(p, m.Effective()) }

// MinimumOf reads the minimums from a system's settings for hostID.
func MinimumOf(settings map[string][]byte, hostID string) Minimum {
	var m Minimum
	var errs []string
	var err error
	if m.System, err = ReadSetting(settings[SystemSubject]); err != nil {
		errs = append(errs, "the system's: "+err.Error())
	}
	if m.Host, err = ReadSetting(settings[HostSubject(hostID)]); err != nil {
		errs = append(errs, "this host's: "+err.Error())
	}
	m.Err = strings.Join(errs, "; ")
	return m
}

// Loosening is a confirmation's value: the person's word that one session
// (or one session about to start: Session "") may run at Profile, below
// the minimum or wider than it was. Request is the desk's nonce, used
// once.
type Loosening struct {
	Request string `json:"request"`
	Agent   string `json:"agent,omitempty"`
	Session string `json:"session,omitempty"` // "" a new session
	Profile string `json:"profile"`           // Ref, or "" for None
	Hash    string `json:"hash,omitempty"`
	From    string `json:"from,omitempty"` // the session's profile, mid-session
	Minimum string `json:"minimum,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// ErrNeedsConfirmation is a loosening asked without the person's
// confirmation.
var ErrNeedsConfirmation = errors.New("needs your confirmation")
