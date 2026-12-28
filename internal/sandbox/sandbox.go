// Package sandbox is a session's sandbox as dun carries it
// (aw4 i_1m9zsm0bh0bznfmgm0s9qp; docs/dun-acp.md "Sandboxes"):
// one of agentkit's isolation profiles (isolation.ProfileNames: open, loose,
// balanced, secure, paranoid), named exactly by its stamp (name, revision,
// content hash: isolation.LookupProfile). dun calls it a sandbox ("profile"
// is the work-style profile, harness/profiles.go) and defines none of its
// own. This package is dun's side of it: reading a ref, comparing two
// sandboxes (agentkit's CompareProfiles, by their content: a loosening is
// what one allows that the other denies, on any dimension), the minimum a
// system and a host set (both apply), the default a new session that names
// none starts at (the host's, else the system's, never below the minimum),
// and the system settings that store the minimums, the defaults and the
// person's confirmations of a loosening. agentkit's
// ladder (ProfileNames) is kept only to order sandboxes for display.
//
// None is the absence of a sandbox (agentkit: "a Spec that names no
// profile behaves exactly as it did before profiles existed"): below open.
package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/isolation"
)

// Stamp names a sandbox exactly: agentkit's. The zero Stamp is None.
type Stamp = isolation.ProfileStamp

// NoneName is how None is spelled where a value is needed (an ACP choice,
// a select): no sandbox.
const NoneName = "none"

// None is no sandbox.
var None = Stamp{}

// IsNone reports whether s names no sandbox.
func IsNone(s Stamp) bool { return s.Name == "" }

// IsRef reports whether ref names one of agentkit's sandboxes ("secure",
// "balanced@v0.50"): what tells a sandbox from the work-style profile
// (vanilla, task-driver) on --profile, the sandbox's flag before 2026-12-17.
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

// Verify checks that s is a sandbox this release resolves to the same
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
// no sandbox, the loosest: moving from it loosens nothing, moving to it
// loosens what the old sandbox denied (from open: only what a sandboxed box
// always carries). A stamp this release cannot verify, or a partly set
// one, is an error.
func Compare(from, to Stamp) (isolation.ProfileComparison, error) {
	return isolation.CompareProfiles(from, to)
}

// Loosens reports whether moving from one sandbox to another loosens it on
// any dimension (Compare's Loosens): it is asked of the person. A stamp
// this release cannot compare is a loosening: asked, never assumed safe.
func Loosens(from, to Stamp) bool {
	c, err := Compare(from, to)
	return err != nil || c.Loosens
}

// Widens is the dimensions moving from one sandbox to another loosens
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
// first. An ordering for display and for picking one of two sandboxes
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

// All is every sandbox of this release's revision, weakest first.
func All() []Stamp {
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
	SystemSubject = "sandbox.minimum"
	hostPrefix    = "sandbox.minimum."
	loosenPrefix  = "sandbox.loosen."
	// SystemDefaultSubject stores the system's default: a Stamp in JSON;
	// empty (or None) is unset.
	SystemDefaultSubject = "sandbox.default"
	hostDefaultPrefix    = "sandbox.default."
	// The subjects' names before 2026-12-17, read when the new one has no
	// value. Deprecated: a change is made to the new subject.
	oldSystemSubject = "profile.minimum"
	oldHostPrefix    = "profile.minimum."
)

// setting is settings[subject], else settings[old] when subject has none.
func setting(settings map[string][]byte, subject, old string) []byte {
	if v, ok := settings[subject]; ok {
		return v
	}
	return settings[old]
}

// HostSubject holds host's minimum (hostID: acpsys.HostID of its signing
// key; its first 16 hex, as trust's subjects).
func HostSubject(hostID string) string { return hostPrefix + short(hostID) }

// HostDefaultSubject stores host's default (hostID as HostSubject's).
func HostDefaultSubject(hostID string) string { return hostDefaultPrefix + short(hostID) }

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

// ReadSetting is a minimum's or a default's setting value: None for no value or None's.
// A value that is not a stamp this release resolves to the same tables is
// an error: the caller fails closed.
func ReadSetting(v []byte) (Stamp, error) {
	if len(strings.TrimSpace(string(v))) == 0 {
		return None, nil
	}
	var s Stamp
	if err := json.Unmarshal(v, &s); err != nil {
		return None, fmt.Errorf("sandbox setting: %w", err)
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

// Breach is a minimum a sandbox is looser than, and the dimensions it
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
	if m.System, err = ReadSetting(setting(settings, SystemSubject, oldSystemSubject)); err != nil {
		errs = append(errs, "the system's: "+err.Error())
	}
	if m.Host, err = ReadSetting(setting(settings, HostSubject(hostID), oldHostPrefix+short(hostID))); err != nil {
		errs = append(errs, "this host's: "+err.Error())
	}
	m.Err = strings.Join(errs, "; ")
	return m
}

// Default is the defaults set on a host: the sandbox a new session that
// names none starts at. A starting point, not a floor: a pick looser than
// it and at or above the minimum asks nothing.
type Default struct {
	System Stamp `json:"system"`
	Host   Stamp `json:"host"`
	// Err is why a setting could not be read ("" none): that default is
	// skipped (the minimum still binds).
	Err string `json:"error,omitempty"`
}

// Pick is the default that applies: the host's, else the system's; None
// when neither is set.
func (d Default) Pick() Stamp {
	if !IsNone(d.Host) {
		return d.Host
	}
	return d.System
}

// DefaultOf reads the defaults from a system's settings for hostID.
func DefaultOf(settings map[string][]byte, hostID string) Default {
	var d Default
	var errs []string
	var err error
	if d.System, err = ReadSetting(settings[SystemDefaultSubject]); err != nil {
		errs = append(errs, "the system's: "+err.Error())
	}
	if d.Host, err = ReadSetting(settings[HostDefaultSubject(hostID)]); err != nil {
		errs = append(errs, "this host's: "+err.Error())
	}
	d.Err = strings.Join(errs, "; ")
	return d
}

// Start is the sandbox a new root session that names none starts at:
// d's pick, else m's effective minimum (the rule before defaults); the
// minimum too when the pick is looser than either minimum. A sub-agent
// or plan owner does not use it: it starts at its parent's.
func Start(m Minimum, d Default) Stamp {
	p := d.Pick()
	if IsNone(p) || len(m.Breaches(p)) > 0 {
		return m.Effective()
	}
	return p
}

// Loosening is a confirmation's value: the person's word that one session
// (or one session about to start: Session "") may run at Sandbox, below
// the minimum or wider than it was. Request is the desk's nonce, used
// once.
type Loosening struct {
	Request string `json:"request"`
	Agent   string `json:"agent,omitempty"`
	Session string `json:"session,omitempty"` // "" a new session
	Sandbox string `json:"sandbox"`           // Ref, or "" for None
	// OldSandbox is the field's name before 2026-12-17 ("profile"), read
	// when Sandbox is not set (Normal). Deprecated: write sandbox.
	OldSandbox string `json:"profile,omitempty"`
	Hash       string `json:"hash,omitempty"`
	From       string `json:"from,omitempty"` // the session's sandbox, mid-session

	Minimum string `json:"minimum,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// Normal is l with OldSandbox read into Sandbox when Sandbox is unset.
func (l Loosening) Normal() Loosening {
	if l.Sandbox == "" {
		l.Sandbox = l.OldSandbox
	}
	l.OldSandbox = ""
	return l
}

// ErrNeedsConfirmation is a loosening asked without the person's
// confirmation.
var ErrNeedsConfirmation = errors.New("needs your confirmation")
