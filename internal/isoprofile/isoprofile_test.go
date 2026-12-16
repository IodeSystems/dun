package isoprofile

import (
	"encoding/json"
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
		t.Fatal("none and \"\" are no profile")
	}
	if _, err := Lookup("strict"); err == nil {
		t.Fatal("a name agentkit has not is refused: dun invents no profile")
	}
	if !IsRef("balanced@v0.50") || IsRef("default") || IsRef("lean") {
		t.Fatal("IsRef tells a box profile from the tool profile")
	}
}

func TestDirectionFollowsTheLadder(t *testing.T) {
	open, bal, sec := must(t, "open"), must(t, "balanced"), must(t, "secure")
	old := must(t, "balanced@v0.50")
	for _, c := range []struct {
		from, to Stamp
		want     string
	}{
		{bal, sec, Tighten}, {sec, bal, Loosen}, {bal, bal, Same},
		{None, open, Tighten}, {open, None, Loosen}, {None, None, Same},
		{bal, old, Loosen}, {old, bal, Loosen}, // revisions are not ordered: asked
	} {
		if got := Direction(c.from, c.to); got != c.want {
			t.Errorf("Direction(%s, %s) = %s, want %s", Name(c.from), Ref(c.to), got, c.want)
		}
	}
	if Stricter(bal, sec) != sec || Stricter(sec, None) != sec || Stricter(None, None) != None {
		t.Fatal("Stricter")
	}
	if Stricter(old, bal) != bal || Stricter(bal, old) != bal {
		t.Fatal("the later revision of one name is the stricter minimum")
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
	if HostSubject(host) != "profile.minimum.0123456789abcdef" {
		t.Fatal(HostSubject(host))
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

func TestConfirmedInChecksWhatWasApproved(t *testing.T) {
	dev, host := []byte("device-key"), []byte("host-key")
	l := Loosening{Request: "r1", Agent: "dun", Profile: "open@v0.51", Hash: must(t, "open").Hash}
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
	other.Profile = "loose@v0.51"
	if _, ok := ConfirmedIn(log, st, subj, other); ok {
		t.Fatal("a confirmation of one profile is not one of another")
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
