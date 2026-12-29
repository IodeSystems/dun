package planfile

import (
	"strings"
	"testing"
	"time"
)

// A step's deadline reads a time or a duration, its actions and its
// fallback; what cannot run is refused with the line's reason.
func TestDeadline_Fields(t *testing.T) {
	text := "# Plan: p\n\n## 1 [>] wait\ndeadline: 2026-12-30 17:00 · warn: 30m\non_deadline: escalate, alternate · fallback: 2\ndone when: green\n\n## 2 [!] by hand\nblocked by: step 1 · reason: the fallback\ndone when: up\n"
	g, pre, probs := ParsePreamble(text)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", Problems(probs))
	}
	var d *Living
	for _, l := range Livings(g, pre) {
		if l.Kind == KindDeadline {
			l := l
			d = &l
		}
	}
	if d == nil || d.Key != "deadline-1" || d.Due.Warn != 30*time.Minute || !d.Due.Do.Escalate || !d.Due.Do.Alternate || d.Due.Do.Tell || d.Due.Fallback != "2" {
		t.Fatalf("the deadline: %+v", d)
	}
	if want := time.Date(2026, 12, 30, 17, 0, 0, 0, time.Local); !d.Due.At.Equal(want) {
		t.Errorf("at %v", d.Due.At)
	}
	rel, _, probs := ParsePreamble("# Plan: p\n\n## 1 [>] wait\ndeadline: 4h\ndone when: green\n")
	if len(probs) > 0 {
		t.Fatal(Problems(probs))
	}
	for _, l := range Livings(rel, "") {
		if l.Kind == KindDeadline && (l.Due.In != 4*time.Hour || !l.Due.Do.Tell || !l.Due.When(time.Unix(0, 0)).Equal(time.Unix(0, 0).Add(4*time.Hour))) {
			t.Errorf("a relative deadline: %+v", l.Due)
		}
	}
	for _, c := range []struct{ text, want string }{
		{"## 1 [>] a\ndeadline: soon\ndone when: x\n", "is not a deadline"},
		{"## 1 [>] a\ndeadline: 4h · on deadline: alternate\ndone when: x\n", "add fallback"},
		{"## 1 [>] a\ndeadline: 4h · on deadline: panic\ndone when: x\n", "tell, escalate and alternate"},
		{"## 1 [>] a\nwarn: 30m\ndone when: x\n", "is a deadline's"},
		{"## 1 [>] a\ndeadline: 4h · on deadline: alternate · fallback: 9\ndone when: x\n", "no step 9"},
		{"## 1 [>] a\ndeadline: 4h · on deadline: alternate · fallback: 2\ndone when: x\n\n## 2 [ ] b\ndone when: y\n", "starts on its own"},
		{"## 1 [>] a\ndeadline: 4h · fallback: 1\ndone when: x\n", "other than this one"},
	} {
		_, _, probs := ParsePreamble("# Plan: p\n\n" + c.text)
		if p := Problems(probs); p == nil || !strings.Contains(p.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.text, p, c.want)
		}
	}
	// Closed, the step's deadline is gone, and its fallback is not checked.
	done, pre, probs := ParsePreamble("# Plan: p\n\n## 1 [-] a\nreason: switched\ndeadline: 4h · on deadline: alternate · fallback: 2\ndone when: x\n\n## 2 [ ] b\ndone when: y\n")
	if len(probs) > 0 {
		t.Fatal(Problems(probs))
	}
	for _, l := range Livings(done, pre) {
		if l.Kind == KindDeadline {
			t.Errorf("a dropped step's deadline: %+v", l)
		}
	}
}
