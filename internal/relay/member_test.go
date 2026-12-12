package relay

import (
	"testing"
	"time"
)

// Member is what a signed bug report is checked against (internal/bugreport):
// a member of an admitted system yes; another system's member, a stranger,
// or a revoked system no; an open relay checks nothing.
func TestMemberOfAdmittedSystem(t *testing.T) {
	op := newKey(t)
	r := newInviteRelay(t, op, t.TempDir())
	dev, host, stranger := newKey(t), newKey(t), newKey(t)
	sys, other := newSys(), newSys()
	if st, out := r.redeem(r.invite(2, time.Now().Add(time.Hour)), sys, dev, pubOf(host)); st != 200 {
		t.Fatalf("redeem: %d %v", st, out)
	}
	for _, c := range []struct {
		name string
		sys  string
		key  []byte
		ok   bool
	}{
		{"the redeeming device", sys, pubOf(dev), true},
		{"a member it named", sys, pubOf(host), true},
		{"a stranger", sys, pubOf(stranger), false},
		{"a member, naming another system", other, pubOf(dev), false},
	} {
		checked, ok := r.s.Member(c.sys, c.key)
		if !checked || ok != c.ok {
			t.Errorf("%s: checked %v ok %v, want ok %v", c.name, checked, ok, c.ok)
		}
	}
	open := New(t.Logf)
	if checked, _ := open.Member(sys, pubOf(dev)); checked {
		t.Error("an open relay says it checked")
	}
}
