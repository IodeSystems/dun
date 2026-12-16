// Package isoprofile is a session's isolation profile as dun carries it
// (aw4 i_1m9zsm0bh0bznfmgm0s9qp; docs/dun-acp.md "Isolation profiles"):
// one of agentkit's profiles (isolation.ProfileNames: open, loose,
// balanced, secure, paranoid), named exactly by its stamp (name, revision,
// content hash: isolation.LookupProfile). dun defines no profile of its
// own. This package is dun's side of it: reading a ref, comparing two
// profiles (agentkit's CompareProfiles, by their content: a loosening is
// what one allows that the other denies, on any dimension), the minimum a
// system and a host set (both apply), and the system settings that hold
// the minimums and the person's confirmations of a loosening. agentkit's
// ladder (ProfileNames) is kept only to order profiles for display.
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

// Ref is s as a ref with its revision ("secure@v0.51": agentkit's
// ProfileStamp.Ref), "" for None.
func Ref(s Stamp) string {
	if IsNone(s) {
		return ""
	}
	return s.Ref()
}

// Name is s's name, NoneName for None.
func Name(s Stamp) string {
	if IsNone(s) {
		return NoneName
	}
	return s.Name
}

// Verify checks that s is a profile this release resolves to the same
// tables (agentkit's VerifyStamp: its revision is known here and its hash
// is that revision's; *isolation.ProfileRefError or
// *isolation.ProfileHashError otherwise). A stamp saved by another
// release whose tables differ is refused, never read as the name alone.
// None verifies.
func Verify(s Stamp) error {
	if IsNone(s) {
		return nil
	}
	return isolation.VerifyStamp(s)
}

// Compare is to judged against from, per dimension: agentkit's
// CompareProfiles, by the profiles' content at their revisions (so a
// revision that changed nothing is the same, and one that allows a thing
// its predecessor denied is a loosening). None is agentkit's zero stamp,
// no profile, the loosest: moving from it loosens nothing, moving to it
// loosens what the old profile denied (from open: only what a profiled box
// always carries). A stamp this release cannot verify, or a partly set
// one, is an error.
func Compare(from, to Stamp) (isolation.ProfileComparison, error) {
	return isolation.CompareProfiles(from, to)
}

// Loosens reports whether moving from one profile to another loosens it on
// any dimension (Compare's Loosens): it is asked of the person. A stamp
// this release cannot compare is a loosening: asked, never assumed safe.
func Loosens(from, to Stamp) bool {
	c, err := Compare(from, to)
	return err != nil || c.Loosens
}

// Widens is the dimensions moving from one profile to another loosens
// (Compare's LoosenedDimensions), for the words of a confirmation and its
// record; nil for a stamp this release cannot compare.
func Widens(from, to Stamp) []string {
	c, err := Compare(from, to)
	if err != nil {
		return nil
	}
	return c.LoosenedDimensions()
}

// Below reports whether p is looser than min: starting at it, or moving a
// session to it, needs the person's confirmation. No minimum (None)
// nothing is below.
func Below(p, min Stamp) bool { return !IsNone(min) && Loosens(min, p) }

// rank is s's place on agentkit's ladder (isolation.ProfileNames, weakest
// first), then its revision (agentkit's list, oldest first); None is
// first. An ordering for display and for picking one of two profiles
// whose content neither loosens nor settles: never what decides a
// loosening.
func rank(s Stamp) (int, int) {
	if IsNone(s) {
		return -1, -1
	}
	return slices.Index(isolation.ProfileNames, s.Name), slices.Index(isolation.ProfileRevisions(), s.Revision)
}

// Stricter is the stricter of a and b: what a sub-agent runs at (its
// parent's, or the one it was started with when that loosens nothing),
// and the minimum shown and new sessions start at when a system and a host
// each set one. By content: the one the other does not loosen. When
// neither loosens the other (the same tables) or each loosens the other
// on some dimension, the ladder orders them (the later revision of one
// name); Minimum.Needs checks against both minimums, so that pick never
// lets a loosening through.
func Stricter(a, b Stamp) Stamp {
	ab, ba := Loosens(a, b), Loosens(b, a)
	switch {
	case ab && !ba:
		return a
	case ba && !ab:
		return b
	}
	an, ar := rank(a)
	bn, br := rank(b)
	if bn > an || bn == an && br > ar {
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

// Effective is the stricter of the two: shown, and what a new session
// starts at.
func (m Minimum) Effective() Stamp { return Stricter(m.System, m.Host) }

// Breach is a minimum a profile is looser than, and the dimensions it
// loosens past it: the shape of agentkit's ProfileFloorBreach, which these
// minimums become when exec runs in boxes (HostPolicy.MinimumProfiles).
type Breach struct {
	Minimum    Stamp    `json:"minimum"`
	Dimensions []string `json:"dimensions"`
}

// Breaches are the minimums p is looser than, the system's then the
// host's: every minimum binds.
func (m Minimum) Breaches(p Stamp) []Breach {
	var out []Breach
	for _, min := range []Stamp{m.System, m.Host} {
		if Below(p, min) {
			out = append(out, Breach{Minimum: min, Dimensions: Widens(min, p)})
		}
	}
	return out
}

// Needs reports whether p needs the person's confirmation against m: a
// minimum unreadable, or one it breaches.
func (m Minimum) Needs(p Stamp) bool { return m.Err != "" || len(m.Breaches(p)) > 0 }

// Widens is the dimensions p loosens past any minimum, each once, in
// agentkit's order.
func (m Minimum) Widens(p Stamp) []string {
	set := map[string]bool{}
	for _, b := range m.Breaches(p) {
		for _, d := range b.Dimensions {
			set[d] = true
		}
	}
	var out []string
	for _, d := range isolation.ProfileDimensions {
		if set[d] {
			out = append(out, d)
		}
	}
	return out
}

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
