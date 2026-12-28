package sandbox

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/iodesystems/agentkit/isolation"

	"github.com/iodesystems/dun/internal/acpsys"
)

func must(t *testing.T, ref string) Stamp {
	t.Helper()
	s, err := Lookup(ref)
	if err != nil {
		t.Fatalf("Lookup(%q): %v", ref, err)
	}
	return s
}

func TestLookupIsAgentkitsStamp(t *testing.T) {
	s := must(t, "Secure")
	want, _ := isolation.LookupProfile("secure")
	if s != want || s.Hash == "" || s.Revision != isolation.ProfileRevision {
		t.Fatalf("Lookup(Secure) = %+v, want %+v", s, want)
	}
	if !IsNone(must(t, "none")) || !IsNone(must(t, "")) {
		t.Fatal("none and \"\" are no sandbox")
	}
	if _, err := Lookup("strict"); err == nil {
		t.Fatal("a name agentkit has not is refused: dun invents no sandbox")
	}
	if !IsRef("balanced@v0.50") || IsRef("default") || IsRef("lean") {
		t.Fatal("IsRef tells a sandbox from the work-style profile")
	}
}

// A loosening is agentkit's CompareProfiles, by content: what the new
// sandbox allows that the old denies, on any dimension. None (no sandbox)
// denies nothing.
func TestALooseningIsByContent(t *testing.T) {
	open, bal, sec := must(t, "open"), must(t, "balanced"), must(t, "secure")
	old := must(t, "balanced@v0.50")
	for _, c := range []struct {
		from, to Stamp
		loosens  bool
	}{
		{bal, sec, false}, {sec, bal, true}, {bal, bal, false},
		{None, open, false}, {open, None, true}, {None, None, false},
		// Two revisions of one name whose tables allow the same: no
		// loosening either way (the old rule asked of any revision change).
		{bal, old, false}, {old, bal, false},
	} {
		if got := Loosens(c.from, c.to); got != c.loosens {
			t.Errorf("Loosens(%s, %s) = %v, want %v", Name(c.from), Ref(c.to), got, c.loosens)
		}
	}
	if w := Widens(sec, bal); len(w) == 0 || !slices.Contains(isolation.ProfileDimensions, w[0]) {
		t.Fatalf("Widens(secure, balanced) = %v", w)
	}
	if w := Widens(bal, sec); len(w) != 0 {
		t.Fatalf("a tightening widens nothing: %v", w)
	}
	// No sandbox: from balanced up it widens every dimension; from open
	// only what a profiled box always carries (agentkit, by content).
	if w := Widens(bal, None); !slices.Equal(w, isolation.ProfileDimensions) {
		t.Fatalf("balanced to none widens every dimension: %v", w)
	}
	if w := Widens(open, None); !slices.Equal(w, []string{isolation.DimFilesystem, isolation.DimSyscalls, isolation.DimSecrets}) {
		t.Fatalf("open to none: %v", w)
	}
	if _, err := Compare(Stamp{Name: "secure"}, bal); err == nil {
		t.Fatal("a partly set stamp is an error")
	}
	// Every minimum binds: a breach each, naming its minimum.
	m := Minimum{System: open, Host: sec}
	if b := m.Breaches(None); len(b) != 2 || b[0].Minimum != open || b[1].Minimum != sec || !slices.Equal(b[0].Dimensions, Widens(open, None)) {
		t.Fatalf("breaches %+v", b)
	}
	if b := m.Breaches(must(t, "paranoid")); len(b) != 0 {
		t.Fatalf("paranoid breaches nothing: %+v", b)
	}
	forged := bal
	forged.Hash = "0000000000000000"
	var he *isolation.ProfileHashError
	if _, err := Compare(bal, forged); !errors.As(err, &he) || !Loosens(bal, forged) {
		t.Fatalf("a stamp this release cannot verify is a loosening (asked): %v", err)
	}
	var re *isolation.ProfileRefError
	if err := Verify(Stamp{Name: "secure"}); !errors.As(err, &re) {
		t.Fatalf("a stamp with no revision is refused: %v", err)
	}
	if Stricter(bal, sec) != sec || Stricter(sec, bal) != sec || Stricter(sec, None) != sec || Stricter(None, None) != None {
		t.Fatal("Stricter")
	}
	if Stricter(old, bal) != bal || Stricter(bal, old) != bal {
		t.Fatal("two revisions of the same tables: the later is shown")
	}
}

func TestMinimumIsTheStricterAndFailsClosed(t *testing.T) {
	sec, bal := must(t, "secure"), must(t, "balanced")
	enc := func(s Stamp) []byte { b, _ := json.Marshal(s); return b }
	host := "0123456789abcdef0123"
	m := MinimumOf(map[string][]byte{SystemSubject: enc(bal), HostSubject(host): enc(sec)}, host)
	if m.Effective() != sec || m.Err != "" {
		t.Fatalf("minimum %+v", m)
	}
	if !m.Needs(bal) || m.Needs(sec) || m.Needs(must(t, "paranoid")) {
		t.Fatal("below the minimum needs a confirmation; at or above does not")
	}
	if HostSubject(host) != "sandbox.minimum.0123456789abcdef" {
		t.Fatal(HostSubject(host))
	}
	// The subjects before 2026-12-17 are read when the new ones have no value.
	if old := MinimumOf(map[string][]byte{"profile.minimum": enc(bal), "profile.minimum.0123456789abcdef": enc(sec)}, host); old.Effective() != sec || old.System != bal {
		t.Fatalf("the old subjects: %+v", old)
	}
	if both := MinimumOf(map[string][]byte{SystemSubject: nil, "profile.minimum": enc(sec)}, host); !IsNone(both.System) {
		t.Fatalf("the new subject, set (to none), wins over the old: %+v", both)
	}
	forged := bal
	forged.Hash = "0000000000000000"
	m = MinimumOf(map[string][]byte{SystemSubject: enc(forged)}, host)
	if m.Err == "" || !m.Needs(must(t, "paranoid")) {
		t.Fatalf("a stamp whose hash is not this release's fails closed: %+v", m)
	}
	if m := MinimumOf(nil, host); !IsNone(m.Effective()) || m.Needs(None) {
		t.Fatal("no setting: no minimum")
	}
}

func TestStartIsTheHostsDefaultThenTheSystemsThenTheMinimum(t *testing.T) {
	open, bal, sec, par := must(t, "open"), must(t, "balanced"), must(t, "secure"), must(t, "paranoid")
	enc := func(s Stamp) []byte { b, _ := json.Marshal(s); return b }
	host := "0123456789abcdef0123"
	start := func(set map[string][]byte) Stamp { return Start(MinimumOf(set, host), DefaultOf(set, host)) }
	if HostDefaultSubject(host) != "sandbox.default.0123456789abcdef" || SystemDefaultSubject != "sandbox.default" {
		t.Fatal(HostDefaultSubject(host))
	}
	if got := start(nil); !IsNone(got) {
		t.Fatalf("no settings: none, as before defaults: %v", got)
	}
	if got := start(map[string][]byte{SystemSubject: enc(bal)}); got != bal {
		t.Fatalf("no default: the minimum: %v", got)
	}
	if got := start(map[string][]byte{SystemSubject: enc(open), SystemDefaultSubject: enc(sec)}); got != sec {
		t.Fatalf("the system's default: %v", got)
	}
	if got := start(map[string][]byte{SystemDefaultSubject: enc(sec), HostDefaultSubject(host): enc(par)}); got != par {
		t.Fatalf("the host's default wins over the system's: %v", got)
	}
	if got := start(map[string][]byte{SystemDefaultSubject: enc(par), HostDefaultSubject(host): enc(bal)}); got != bal {
		t.Fatalf("the host's default wins even when looser than the system's: %v", got)
	}
	if got := start(map[string][]byte{HostSubject(host): enc(sec), HostDefaultSubject(host): enc(open)}); got != sec {
		t.Fatalf("a default below the host's minimum: the minimum: %v", got)
	}
	if got := start(map[string][]byte{SystemSubject: enc(sec), HostSubject(host): enc(open), HostDefaultSubject(host): enc(bal)}); got != sec {
		t.Fatalf("a default below the system's minimum: the minimum: %v", got)
	}
	forged := sec
	forged.Hash = "0000000000000000"
	set := map[string][]byte{SystemSubject: enc(bal), HostDefaultSubject(host): enc(forged)}
	if d := DefaultOf(set, host); d.Err == "" || !IsNone(d.Host) {
		t.Fatalf("an unreadable default is skipped, with why: %+v", d)
	}
	if got := start(set); got != bal {
		t.Fatalf("an unreadable default: the minimum: %v", got)
	}
}

func TestConfirmedInChecksWhatWasApproved(t *testing.T) {
	dev, host := []byte("device-key"), []byte("host-key")
	l := Loosening{Request: "r1", Agent: "dun", Sandbox: "open@v0.51", Hash: must(t, "open").Hash}
	val, _ := json.Marshal(l)
	subj := LoosenSubject("abcdef0123456789ff")
	entry := acpsys.Change{Op: acpsys.OpSet, Subject: subj, Value: val, By: dev, At: 7,
		Approvals: []acpsys.Approval{{Method: acpsys.ApprovePasskey, Host: host}}}
	st := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: dev, Name: "carl's laptop"}}}
	log := &acpsys.LogCopy{Entries: []acpsys.Change{entry}}

	c, ok := ConfirmedIn(log, st, subj, l)
	if !ok || c.By != "carl's laptop" || c.Method != acpsys.ApprovePasskey {
		t.Fatalf("ConfirmedIn = %+v %v", c, ok)
	}
	other := l
	other.Sandbox = "loose@v0.51"
	if _, ok := ConfirmedIn(log, st, subj, other); ok {
		t.Fatal("a confirmation of one sandbox is not one of another")
	}
	// A desk before 2026-12-17 wrote the field as "profile".
	oldVal, _ := json.Marshal(map[string]string{"request": "r1", "agent": "dun", "profile": l.Sandbox, "hash": l.Hash})
	oldEntry := entry
	oldEntry.Value = oldVal
	if _, ok := ConfirmedIn(&acpsys.LogCopy{Entries: []acpsys.Change{oldEntry}}, st, subj, l); !ok {
		t.Fatal("a confirmation's old profile field is read as its sandbox")
	}
	other = l
	other.Session = "s2"
	if _, ok := ConfirmedIn(log, st, subj, other); ok {
		t.Fatal("a confirmation is the session's it names")
	}
	unapproved := entry
	unapproved.Approvals = nil
	if _, ok := ConfirmedIn(&acpsys.LogCopy{Entries: []acpsys.Change{unapproved}}, st, subj, l); ok {
		t.Fatal("a change waiting for its approval confirms nothing")
	}
	byHost := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindHost, Key: dev}}}
	if _, ok := ConfirmedIn(log, byHost, subj, l); ok {
		t.Fatal("only a device confirms")
	}
}
