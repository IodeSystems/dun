package plansvc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// deadlineFix is a liveFix whose host keeps escalations and makes the
// switch in the plan's text, as dund does through the engine.
type deadlineFix struct {
	*liveFix
	asks     []proto.StepAsk
	switches []string
}

func newDeadlineFix(t *testing.T, text string) *deadlineFix {
	f := &deadlineFix{liveFix: newLiveFix(t, text)}
	f.l.H.Escalate = func(_ string, a proto.StepAsk) error {
		f.mu.Lock()
		f.asks = append(f.asks, a)
		f.mu.Unlock()
		return nil
	}
	f.l.H.Alternate = func(id, step, fb string, done func(error)) {
		f.mu.Lock()
		g, pre, _ := planfile.ParsePreamble(f.text)
		if err := SwitchToFallback(step, fb)(g); err != nil {
			f.mu.Unlock()
			done(err) // refused, as the engine answers
			return
		}
		f.text = planfile.MarkdownWith(g, pre)
		f.switches = append(f.switches, step+">"+fb)
		f.mu.Unlock()
		go func() { f.l.Sync(id); done(nil) }() // the plan event, then the engine's ok
	}
	return f
}

func (f *deadlineFix) asked() []proto.StepAsk {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.StepAsk(nil), f.asks...)
}

func (f *deadlineFix) switched() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.switches...)
}

func (f *deadlineFix) entry(key string) bool {
	_, ok := f.l.eng.Get(ekey("p", key))
	return ok
}

// A watch's result is its status line, written by dun at each run: the
// baseline, a change and a failure each update it, and only the change
// wakes the owner.
func TestDeadline_WatchStatusLineNoTurn(t *testing.T) {
	f := newDeadlineFix(t, `# Plan: ship it

## 1 [!] wait for CI
blocked by: CI · reason: the build runs
watch: ci-state · every: 5m
done when: it is green
`)
	f.out("ci-state", "\n  running: build 41  \nmore\n")
	f.l.Load("p")
	testwait.Until(t, "the baseline's status line", 0, func() bool { return f.l.StepWatch("p", "1").Watch == "running: build 41" })
	if n := f.notices(); len(n) != 0 {
		t.Fatalf("the baseline told %v", n)
	}
	f.out("ci-state", "green: build 41\n")
	f.poke("step-1")
	if s := f.l.StepWatch("p", "1"); s.Watch != "green: build 41" || s.WatchAt.IsZero() {
		t.Errorf("after the change: %+v", s)
	}
	if n := f.notices(); len(n) != 1 || !n[0].Wake {
		t.Errorf("the change wakes the owner once: %+v", n)
	}
	f.mu.Lock()
	delete(f.outs, "ci-state")
	f.mu.Unlock()
	f.poke("step-1")
	if s := f.l.StepWatch("p", "1"); !strings.HasPrefix(s.Watch, "check failed: ") {
		t.Errorf("a failed run's line: %q", s.Watch)
	}
	if n := f.notices(); len(n) != 1 {
		t.Errorf("a failed run told: %+v", n)
	}
	if got := statusLine(strings.Repeat("x", 200)); len([]rune(got)) != statusMax || !strings.HasSuffix(got, "…") {
		t.Errorf("a long line: %q", got)
	}
}

const escalateText = `# Plan: ship it

## 1 [!] wait for the release build
blocked by: CI · reason: the build runs
watch: ci-state · every: 5m
deadline: 2020-01-02 17:00 · on deadline: escalate
done when: it is green
`

// A deadline that passed escalates once: one ask, dund's, with the
// status and a recommendation; the owner is told, not woken; a restart
// does not ask again.
func TestDeadline_PassedEscalatesOnce(t *testing.T) {
	f := newDeadlineFix(t, escalateText)
	f.out("ci-state", "running: build 41\n")
	f.l.Load("p")
	testwait.Until(t, "the status line", 0, func() bool { return f.l.StepWatch("p", "1").Watch != "" })
	testwait.Until(t, "the escalation", 0, func() bool { return len(f.asked()) == 1 })
	a := f.asked()[0]
	if !a.Deadline || a.Step != "1" || a.Session != "p" || a.Kind != proto.AskChoose || a.Recommend != DeadlineMoreLabel() || a.Why == "" {
		t.Errorf("the ask %+v", a)
	}
	if !strings.Contains(a.Question, "passed its deadline") || !strings.Contains(a.Question, "wait for the release build") {
		t.Errorf("the question %q", a.Question)
	}
	testwait.Until(t, "the owner told", 0, func() bool {
		for _, n := range f.notices() {
			if n.Event == "deadline passed" {
				return true
			}
		}
		return false
	})
	for _, n := range f.notices() {
		if n.Event == "deadline passed" && n.Wake {
			t.Errorf("escalate alone wakes no one: %+v", n)
		}
	}
	if s := f.l.StepWatch("p", "1"); s.Due.IsZero() || s.Did != "escalated" {
		t.Errorf("the step's deadline: %+v", s)
	}
	if f.entry("deadline-1") {
		if e, _ := f.l.eng.Get(ekey("p", "deadline-1")); !e.At.IsZero() {
			t.Errorf("fired, it is due again at %v", e.At)
		}
	}
	f.l.Sync("p")
	if got := len(f.asked()); got != 1 {
		t.Errorf("a sync asked again: %d", got)
	}
	// A restart reads what fired.
	f.l.Close()
	g := newDeadlineFix(t, escalateText)
	g.dir = f.dir
	g.out("ci-state", "running: build 41\n")
	g.l.Load("p") // its watch waits for its schedule: it ran before the restart
	if e, ok := g.l.eng.Get(ekey("p", "deadline-1")); !ok || !e.At.IsZero() {
		t.Errorf("after a restart the fired deadline is on the clock: %v %+v", ok, e)
	}
	if s := g.l.StepWatch("p", "1"); s.Did != "escalated" {
		t.Errorf("after a restart: %+v", s)
	}
	if got := len(g.asked()); got != 0 {
		t.Errorf("a restart asked again: %d", got)
	}
}

// on deadline: alternate drops the step, opens its fallback, moves what
// needed the step onto the fallback; the deadline then goes with the step.
// The fallback chosen on the escalation does the same.
func TestDeadline_AlternateRunsFallback(t *testing.T) {
	f := newDeadlineFix(t, `# Plan: ship it

## 1 [>] wait for the release build
watch: ci-state · every: 5m
deadline: 2020-01-02 17:00 · on deadline: alternate, escalate · fallback: 3
done when: it is green

## 2 [ ] announce it
needs: 1
done when: posted

## 3 [!] build it by hand
blocked by: step 1 · reason: the fallback of step 1
done when: the build is up
`)
	f.out("ci-state", "running\n")
	f.l.Load("p")
	testwait.Until(t, "the switch", 0, func() bool { return len(f.switched()) == 1 })
	if s := f.switched(); s[0] != "1>3" {
		t.Errorf("switched %v", s)
	}
	g, _, _ := planfile.ParsePreamble(func() string { f.mu.Lock(); defer f.mu.Unlock(); return f.text }())
	if n := g.Get("1"); n.Status != "dropped" || !strings.Contains(n.Why, "switched to step 3") {
		t.Errorf("step 1 %+v", n)
	}
	if n := g.Get("3"); n.Status != "todo" || planfile.BlockedBy(n) != "" {
		t.Errorf("step 3 %+v", n)
	}
	if n := g.Get("2"); len(n.Needs) != 1 || n.Needs[0] != "3" {
		t.Errorf("step 2 needs %v", n.Needs)
	}
	testwait.Until(t, "the escalation says so", 0, func() bool { return len(f.asked()) == 1 })
	if a := f.asked()[0]; !strings.Contains(a.Question, "dun switched to step 3") || a.Recommend != DeadlineKeep || a.Step != "3" {
		t.Errorf("the ask %+v", a)
	}
	testwait.Until(t, "the deadline gone with its step", 0, func() bool { return !f.entry("deadline-1") })

	// Chosen by the person instead.
	h := newDeadlineFix(t, `# Plan: ship it

## 1 [>] wait for the release build
deadline: 2020-01-02 17:00 · on deadline: escalate · fallback: 2
done when: it is green

## 2 [-] build it by hand
reason: the fallback of step 1
done when: the build is up
`)
	h.l.Load("p")
	testwait.Until(t, "the escalation", 0, func() bool { return len(h.asked()) == 1 })
	a := h.asked()[0]
	if a.Recommend != DeadlineSwitchLabel("2") {
		t.Errorf("recommend %q", a.Recommend)
	}
	if _, err := h.l.DeadlineAnswer(context.Background(), "p", a, "Something else"); err == nil {
		t.Error("a choice not offered was taken")
	}
	sent, err := h.l.DeadlineAnswer(context.Background(), "p", a, DeadlineSwitchLabel("2"))
	if err != nil || !strings.Contains(sent, "Switch to step 2") {
		t.Fatalf("answer: %q %v", sent, err)
	}
	if s := h.switched(); len(s) != 1 || s[0] != "1>2" {
		t.Errorf("switched %v", s)
	}
}

// A deadline met early does nothing: the step closes before it, and its
// entry goes; a closed step's deadline never gets one.
func TestDeadline_MetEarlyCancels(t *testing.T) {
	open := `# Plan: ship it

## 1 [>] wait for the release build
deadline: 2099-01-02 17:00 · warn: 30m · on deadline: escalate, tell
done when: it is green
`
	f := newDeadlineFix(t, open)
	f.l.Load("p")
	if !f.entry("deadline-1") {
		t.Fatal("an open step's deadline has no entry")
	}
	if s := f.l.StepWatch("p", "1"); s.Due.Year() != 2099 || s.Did != "" {
		t.Errorf("the deadline %+v", s)
	}
	f.setText(strings.Replace(open, "## 1 [>]", "## 1 [x]", 1) + "account: it went green\n")
	f.l.Sync("p")
	if f.entry("deadline-1") {
		t.Error("the step closed, its deadline is still on the clock")
	}
	if s := f.l.StepWatch("p", "1"); !s.Due.IsZero() {
		t.Errorf("a met deadline is shown: %+v", s)
	}

	// Closed with a deadline long passed: nothing is asked or told.
	g := newDeadlineFix(t, `# Plan: ship it

## 1 [x] wait for the release build
deadline: 2020-01-02 17:00 · on deadline: escalate, tell
done when: it is green
account: green before the deadline
`)
	g.l.Load("p")
	if g.entry("deadline-1") || len(g.asked()) != 0 || len(g.notices()) != 0 {
		t.Errorf("a closed step's deadline ran: entry %v asks %v notices %v", g.entry("deadline-1"), g.asked(), g.notices())
	}
}

// A switch the engine refuses escalates: the same ask, its why the reason,
// whatever on deadline says; the owner is woken with it.
func TestDeadline_RefusedSwitchEscalates(t *testing.T) {
	f := newDeadlineFix(t, `# Plan: ship it

## 1 [>] wait for the release build
deadline: 2020-01-02 17:00 · on deadline: alternate · fallback: 2
done when: it is green

## 2 [!] build it by hand
blocked by: step 1 · reason: the fallback of step 1
done when: the build is up
`)
	f.l.H.Alternate = func(_, _, _ string, done func(error)) {
		go done(errors.New("step 2, the fallback, is done"))
	}
	f.l.Load("p")
	testwait.Until(t, "the escalation", 0, func() bool { return len(f.asked()) == 1 })
	a := f.asked()[0]
	if !a.Deadline || a.Step != "1" || !strings.Contains(a.Why, "was refused: step 2, the fallback, is done") || a.Recommend != DeadlineSwitchLabel("2") {
		t.Errorf("the ask %+v", a)
	}
	testwait.Until(t, "the owner woken with the reason", 0, func() bool {
		for _, n := range f.notices() {
			if n.Event == "deadline switch" && n.Wake && strings.Contains(strings.Join(n.Body, "\n"), "refused") {
				return true
			}
		}
		return false
	})
	testwait.Until(t, "what ran kept", 0, func() bool { return strings.Contains(f.l.StepWatch("p", "1").Did, "refused; escalated") })
}

// The engine answers a deadline's switch when it does: an answer under way
// when the host closes is finished before Close returns (its state kept,
// nothing written after); one that comes after Close does nothing, no
// state written and no owner told.
func TestDeadline_SwitchAnswerAndClose(t *testing.T) {
	const plan = `# Plan: ship it

## 1 [>] wait for the release build
deadline: 2020-01-02 17:00 · on deadline: alternate, escalate · fallback: 2
done when: it is green

## 2 [!] build it by hand
blocked by: step 1 · reason: the fallback of step 1
done when: the build is up
`
	answers := make(chan func(error), 1)
	start := func() *deadlineFix {
		f := newDeadlineFix(t, plan)
		f.l.H.Alternate = func(_, _, _ string, done func(error)) { answers <- done } // the engine answers later
		f.l.Load("p")
		return f
	}

	// Under way at Close: Close waits for it.
	f := start()
	done := <-answers
	inEscalate, release := make(chan struct{}), make(chan struct{})
	f.l.H.Escalate = func(string, proto.StepAsk) error { close(inEscalate); <-release; return nil }
	answered := make(chan struct{})
	go func() { done(nil); close(answered) }()
	<-inEscalate
	closed := make(chan struct{})
	go func() { f.l.Close(); close(closed) }()
	close(release)
	<-closed
	if st := readState(f.dir, "deadline-1"); !strings.Contains(st.Did, "switched to step 2") {
		t.Fatalf("Close returned before the answer under way was kept: %+v", st)
	}
	<-answered

	// After Close: nothing.
	g := start()
	late := <-answers
	before := readState(g.dir, "deadline-1")
	told := len(g.notices())
	g.l.Close()
	late(nil)
	if st := readState(g.dir, "deadline-1"); st.Did != before.Did {
		t.Fatalf("an answer after Close wrote the state: %q, was %q", st.Did, before.Did)
	}
	if n := len(g.notices()); n != told {
		t.Fatalf("an answer after Close told the owner: %d notices, was %d", n, told)
	}
}
