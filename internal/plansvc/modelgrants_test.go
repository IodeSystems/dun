package plansvc

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

var bigMove = proto.ModelMove{Asker: "brief:aa", From: "local/small", To: "local/big", Question: "Allow big?"}

func openGrants(dir string) (*Asks, *ModelGrants) {
	a := OpenAsks(DirState(dir), dir)
	return a, OpenModelGrants(DirState(dir), a)
}

// A move is asked once per fingerprint: a retry gets the same ask, another
// brief a new one; the ask and an Allow once outlive a restart; the once
// is spent by the first matching spawn.
func TestModelGrants_OnceIsForItsMoveAndOutlivesARestart(t *testing.T) {
	dir := t.TempDir()
	at := time.Now()
	asks, g := openGrants(dir)
	v := g.Check("alice", "s1", bigMove, at)
	if v.Verdict != proto.ModelWait || v.Ask == "" || !v.New {
		t.Fatalf("first: %+v", v)
	}
	if again := g.Check("alice", "s1", bigMove, at); again.Ask != v.Ask || again.New {
		t.Fatalf("a retry asks again: %+v", again)
	}
	other := bigMove
	other.Asker = "brief:bb"
	ov := g.Check("alice", "s1", other, at)
	if ov.Ask == v.Ask || !ov.New {
		t.Fatalf("another brief shares the ask: %+v", ov)
	}
	if n := len(asks.All()); n != 2 {
		t.Fatalf("open asks: %d", n)
	}

	// Restart: the ask is still open, with its id.
	asks, g = openGrants(dir)
	r, ok := asks.Get("alice", v.Ask)
	if !ok || r.Kind != proto.AskModel || r.Move == nil || r.Move.To != "local/big" || len(r.Options) != 3 {
		t.Fatalf("after a restart: %+v %v", r, ok)
	}
	if again := g.Check("alice", "s1", bigMove, at); again.Ask != v.Ask {
		t.Fatalf("after a restart, a retry asks again: %+v", again)
	}
	if _, err := g.Answer(r, "Yes", "", at); err == nil {
		t.Fatal("a choice not of the options")
	}
	gr, err := g.Answer(r, proto.ModelAllowOnce, "", at)
	if err != nil || gr.Told {
		t.Fatalf("answer: %+v %v", gr, err)
	}
	if _, err := g.Answer(r, proto.ModelAllowOnce, "", at); !errors.Is(err, ErrNoAsk) {
		t.Fatalf("answered twice: %v", err)
	}
	if u := g.Untold("s1"); len(u) != 1 || u[0].Ask != v.Ask {
		t.Fatalf("untold: %+v", u)
	}

	// Restart: the once is kept, and spent by the first spawn.
	_, g = openGrants(dir)
	if len(g.Untold("s1")) != 1 {
		t.Fatal("the untold answer went at a restart")
	}
	g.MarkTold(v.Ask)
	if len(g.Untold("s1")) != 0 {
		t.Fatal("told, still untold")
	}
	if a := g.Check("alice", "s1", other, at); a.Verdict != proto.ModelWait || a.Ask != ov.Ask {
		t.Fatalf("the once allowed another brief: %+v", a)
	}
	if a := g.Check("alice", "s1", bigMove, at); a.Verdict != proto.ModelAllow {
		t.Fatalf("the once: %+v", a)
	}
	if a := g.Check("alice", "s1", bigMove, at); a.Verdict != proto.ModelWait || a.Ask == v.Ask || !a.New {
		t.Fatalf("the once allowed twice: %+v", a)
	}
}

// Allow for this session covers the move for any asker in its session;
// a Deny refuses its fingerprint with the person's words, no new ask; a
// forgotten session's grants go.
func TestModelGrants_SessionAndDeny(t *testing.T) {
	dir := t.TempDir()
	at := time.Now()
	asks, g := openGrants(dir)
	v := g.Check("alice", "s1", bigMove, at)
	r, _ := asks.Get("alice", v.Ask)
	if _, err := g.Answer(r, proto.ModelAllowSession, "", at); err != nil {
		t.Fatal(err)
	}
	other := bigMove
	other.Asker = "step:3"
	for range 2 {
		if a := g.Check("alice", "s1", other, at); a.Verdict != proto.ModelAllow {
			t.Fatalf("for the session: %+v", a)
		}
	}
	if a := g.Check("alice", "s2", other, at); a.Verdict != proto.ModelWait {
		t.Fatalf("another session: %+v", a)
	}

	d := bigMove
	d.To = "cloud/huge"
	dv := g.Check("alice", "s1", d, at)
	r, _ = asks.Get("alice", dv.Ask)
	if _, err := g.Answer(r, proto.ModelDeny, "too dear", at); err != nil {
		t.Fatal(err)
	}
	if a := g.Check("alice", "s1", d, at); a.Verdict != proto.ModelRefused || a.Note != "too dear" || a.New {
		t.Fatalf("denied: %+v", a)
	}
	g.DropSession("s1")
	if a := g.Check("alice", "s1", d, at); a.Verdict != proto.ModelWait {
		t.Fatalf("a forgotten session's deny: %+v", a)
	}
}

// An engine's plan_ask cannot make a model ask: it is the host's own.
func TestEngine_RefusesAModelAsk(t *testing.T) {
	for _, a := range []proto.StepAsk{
		{Step: "1", Kind: proto.AskModel, Question: "q"},
		{Step: "1", Kind: proto.AskChoose, Question: "q", Move: &proto.ModelMove{Fingerprint: "x"}},
	} {
		if _, err := Engine(&a, "s1", nil, time.Now()); err == nil {
			t.Fatalf("made: %+v", a)
		}
	}
}

// A model ask is kept at load; a kind this host does not know goes (as an
// older host drops a model ask).
func TestOpenAsks_KeepsModelDropsUnknown(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	a.Put("alice", proto.StepAsk{Session: "s1", Kind: proto.AskModel, Question: "q", Move: &proto.ModelMove{Fingerprint: "f"}})
	a.Put("alice", proto.StepAsk{Session: "s1", Step: "1", Kind: "someday", Question: "q"})
	got := OpenAsks(DirState(dir), dir).All()
	if len(got) != 1 || got[0].Kind != proto.AskModel {
		t.Fatalf("at load: %+v", got)
	}
}

// A model ask's options say what each grants; an answer names one by its
// label, or by its choice's own name (an ask kept before the words).
func TestModelAsk_OptionsSayWhatTheyGrant(t *testing.T) {
	m := bigMove
	m.FromName, m.ToName = "small on local", "big on local"
	a := ModelAsk("s1", "f", m, time.Now())
	got := []string{a.Options[0].Label, a.Options[1].Label, a.Options[2].Label}
	want := []string{"Allow once", "Allow big on local instead of small on local, this session", "Deny for this session"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("options %q", got)
	}
	for in, c := range map[string]string{want[1]: proto.ModelAllowSession, want[2]: proto.ModelDeny, proto.ModelDeny: proto.ModelDeny, "Allow once": proto.ModelAllowOnce} {
		if got, err := ModelChoice(a, in); err != nil || got != c {
			t.Fatalf("%q: %q %v", in, got, err)
		}
	}
	if _, err := ModelChoice(a, "Allow everything"); err == nil {
		t.Fatal("a choice not of the options")
	}
	if b := ModelAsk("s1", "f", bigMove, time.Now()); b.Options[1].Label != "Allow local/big instead of local/small, this session" {
		t.Fatalf("no names: %q", b.Options[1].Label)
	}
}
