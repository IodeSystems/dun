package harness

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
)

// listLoops is fakeLoops that lists, as dund's link does.
type listLoops struct {
	fakeLoops
	loops []LoopInfo
}

func (l *listLoops) LoopList(context.Context) ([]LoopInfo, error) { return l.loops, nil }

func TestLoop_LsStopNext(t *testing.T) {
	parallel(t)
	now := time.Now()
	f := &listLoops{loops: []LoopInfo{
		{ID: 4, Every: 10 * time.Minute, Next: now.Add(12 * time.Minute), Runs: 3, Text: "check the deploy\nand more"},
		{ID: 5, Every: -1, Runs: 1, Text: "watch the queue", Gate: "make check"},
	}}
	h, _ := harness(t, func(c *Config) { c.Loops = f })
	tok := h.control.token

	out, msg := ctlCall(t, h, tok, "loop.ls", nil)
	if msg != "" || !strings.Contains(out, "loop 4 · every 10m · run 3 · next ") || !strings.Contains(out, "m) · check the deploy") ||
		strings.Contains(out, "and more") || !strings.Contains(out, "loop 5 · self-paced · gate `make check` (runs only when it exits 0) · run 1 · running now") {
		t.Fatalf("ls: %q %q", out, msg)
	}
	// The time to the next run, read at now: not at the call's wall clock
	// (a loaded box took 30s to start the harness, and 12m read as 11m).
	if ls, err := loopLs(context.Background(), f, now); err != nil || !strings.Contains(ls, "(in 12m) · check the deploy") {
		t.Fatalf("ls at now: %q %v", ls, err)
	}
	out, msg = ctlCall(t, h, tok, "loop.next", map[string]any{"interval": "15m", "reason": "build"})
	if msg != "" || !strings.HasPrefix(out, "Loop 4: next run in 15m") || f.calls[0] != "15m0s|go|build" {
		t.Errorf("next: %q %q %v", out, msg, f.calls)
	}
	if _, msg = ctlCall(t, h, tok, "loop.next", map[string]any{"interval": "soon"}); !strings.Contains(msg, "not a duration") || len(f.calls) != 1 {
		t.Errorf("bad interval: %q", msg)
	}
	// A --gate on the other verbs is refused — a person's gate stands —
	// with nothing sent to dund.
	if _, msg = ctlCall(t, h, tok, "loop.next", map[string]any{"interval": "15m", "gate": "make check"}); !strings.Contains(msg, "stands") || len(f.calls) != 1 {
		t.Errorf("gate: %q %v", msg, f.calls)
	}
	if out, msg = ctlCall(t, h, tok, "loop.stop", nil); msg != "" || out != "Loop 4 stopped." || f.calls[1] != "0s|stop|" {
		t.Errorf("stop: %q %q %v", out, msg, f.calls)
	}

	// A child lists, and does not pace or stop.
	child := ctl.NewToken()
	h.control.srv.Allow(child, ctl.Caller{Session: "c1", Role: ctl.RoleChild, Ref: h})
	if _, msg = ctlCall(t, h, child, "loop.ls", nil); msg != "" {
		t.Errorf("child ls: %q", msg)
	}
	if _, msg = ctlCall(t, h, child, "loop.stop", nil); !strings.Contains(msg, "not allowed") {
		t.Errorf("child stop: %q", msg)
	}

	f.loops = nil
	if out, _ = ctlCall(t, h, tok, "loop.ls", nil); !strings.HasPrefix(out, "No loops") {
		t.Errorf("none: %q", out)
	}
	off, _ := harness(t)
	if _, msg = ctlCall(t, off, off.control.token, "loop.ls", nil); !strings.Contains(msg, "needs dund") {
		t.Errorf("no dund: %q", msg)
	}
}

// gateLoops is fakeLoops that also gates: the session's own gate.
type gateLoops struct{ fakeLoops }

func (g *gateLoops) LoopGate(_ context.Context, gate, reason string) (LoopState, error) {
	g.calls = append(g.calls, gate+"|"+reason)
	return LoopState{ID: 4}, g.err
}

// `dunctl loop gate` sets or removes this loop's own gate through the
// link; the other verbs still refuse a --gate.
func TestLoop_Gate(t *testing.T) {
	parallel(t)
	f := &gateLoops{}
	h, _ := harness(t, func(c *Config) { c.Loops = f })
	tok := h.control.token

	out, msg := ctlCall(t, h, tok, "loop.gate", map[string]any{"gate": "make check"})
	if msg != "" || out != "Gate set on loop 4: `make check` — runs before the next run, and the loop fires only when it exits 0." || len(f.calls) != 1 || f.calls[0] != "make check|" {
		t.Fatalf("gate: %q %q %v", out, msg, f.calls)
	}
	if out, msg = ctlCall(t, h, tok, "loop.gate", map[string]any{"gate": "", "reason": "done"}); msg != "" || out != "Gate removed from loop 4." || f.calls[1] != "|done" {
		t.Errorf("clear: %q %q %v", out, msg, f.calls)
	}
	if _, msg = ctlCall(t, h, tok, "loop.gate", nil); !strings.Contains(msg, "needs the command") {
		t.Errorf("no gate: %q", msg)
	}
	// A link that cannot gate says so, rather than failing silently.
	plain, _ := harness(t, func(c *Config) { c.Loops = &fakeLoops{} })
	if _, msg = ctlCall(t, plain, plain.control.token, "loop.gate", map[string]any{"gate": "make check"}); !strings.Contains(msg, "cannot set a gate") {
		t.Errorf("no gater: %q", msg)
	}
}

// setLoops is fakeLoops that also sets: a new loop of this session's own.
type setLoops struct{ fakeLoops }

func (s *setLoops) LoopSet(_ context.Context, spec LoopSpec, reason string) (LoopState, error) {
	gate := "<nil>"
	if spec.Gate != nil {
		gate = *spec.Gate
	}
	s.calls = append(s.calls, spec.Every.String()+"|"+spec.Cron+"|"+gate+"|"+spec.Text+"|"+reason)
	return LoopState{ID: 6, Next: time.Now().Add(max(spec.Every, time.Minute))}, s.err
}

// `dunctl loop set` makes a new loop of this session's own through the
// link: one trigger and the prompt (or a plan firing), recorded as the
// model's. The user's own loops stand against it.
func TestLoop_Set(t *testing.T) {
	parallel(t)
	f := &setLoops{}
	h, _ := harness(t, func(c *Config) { c.Loops = f })
	tok := h.control.token

	out, msg := ctlCall(t, h, tok, "loop.set", map[string]any{"every": "15m", "text": "check the deploy", "reason": "following it"})
	if msg != "" || !strings.HasPrefix(out, "Loop 6 set: check the deploy") || len(f.calls) != 1 || f.calls[0] != "15m0s||<nil>|check the deploy|following it" {
		t.Fatalf("set: %q %q %v", out, msg, f.calls)
	}
	// No trigger: self-paced, the model paces it.
	if _, msg = ctlCall(t, h, tok, "loop.set", map[string]any{"text": "watch the queue"}); msg != "" || f.calls[1] != "-1ns||<nil>|watch the queue|" {
		t.Errorf("self-paced: %q %v", msg, f.calls)
	}
	// A gate rides with it, and a plan firing keeps its typed text.
	g := "make check"
	if _, msg = ctlCall(t, h, tok, "loop.set", map[string]any{"every": "15m", "text": "poll", "gate": g}); msg != "" || f.calls[2] != "15m0s||make check|poll|" {
		t.Errorf("gate: %q %v", msg, f.calls)
	}
	// A plan firing needs no prompt, and a trigger: it starts no turn, so a
	// self-paced one would never be paced.
	if _, msg = ctlCall(t, h, tok, "loop.set", map[string]any{"every": "15m", "plan": true, "step": "3"}); msg != "" || f.calls[3] != "15m0s||<nil>|plan 3|" {
		t.Errorf("plan: %q %v", msg, f.calls)
	}
	if _, msg = ctlCall(t, h, tok, "loop.set", map[string]any{"plan": true, "step": "3"}); !strings.Contains(msg, "needs a trigger") || len(f.calls) != 4 {
		t.Errorf("self-paced plan: %q %v", msg, f.calls)
	}
	// One trigger only, and the prompt is required.
	if _, msg = ctlCall(t, h, tok, "loop.set", map[string]any{"every": "15m", "idle": "5m", "text": "x"}); !strings.Contains(msg, "one trigger") {
		t.Errorf("two triggers: %q", msg)
	}
	if _, msg = ctlCall(t, h, tok, "loop.set", map[string]any{"every": "15m"}); !strings.Contains(msg, "what the loop runs") {
		t.Errorf("no prompt: %q", msg)
	}
	if _, msg = ctlCall(t, h, tok, "loop.set", map[string]any{"every": "soon", "text": "x"}); !strings.Contains(msg, "not an interval") {
		t.Errorf("bad interval: %q", msg)
	}
	if _, msg = ctlCall(t, h, tok, "loop.set", map[string]any{"step": "2", "text": "x"}); !strings.Contains(msg, "--step is for --plan") {
		t.Errorf("step without plan: %q", msg)
	}
	// A child may not set one: a loop fires into the main session.
	child := ctl.NewToken()
	h.control.srv.Allow(child, ctl.Caller{Session: "c1", Role: ctl.RoleChild, Ref: h})
	if _, msg = ctlCall(t, h, child, "loop.set", map[string]any{"text": "x"}); !strings.Contains(msg, "not allowed") {
		t.Errorf("child set: %q", msg)
	}
	// A link that cannot set says so.
	plain, _ := harness(t, func(c *Config) { c.Loops = &fakeLoops{} })
	if _, msg = ctlCall(t, plain, plain.control.token, "loop.set", map[string]any{"text": "x"}); !strings.Contains(msg, "cannot set loops") {
		t.Errorf("no setter: %q", msg)
	}
}

// A firing's bracket (dund scheduledText) names dunctl; the
// prompt after it is left as it is.
func TestLoop_FiringWording(t *testing.T) {
	parallel(t)
	for in, want := range map[string]string{
		"[loop 3, run 2, self-paced: loop_ctl sets the next run (else 20m) or stops it] watch; loop_ctl can stop it]":                            "[loop 3, run 2, self-paced: `dunctl loop next <interval>` sets the next run (else 20m), `dunctl loop stop` ends it] watch; loop_ctl can stop it]",
		"[loop 3, run 2, every 10m: loop_ctl can stop it] poll":                                                                                  "[loop 3, run 2, every 10m: `dunctl loop stop` ends it] poll",
		"[scheduled 14:00 for 15:00] loop_ctl can stop it]":                                                                                      "[scheduled 14:00 for 15:00] loop_ctl can stop it]",
		"[loop 3, run 2, every 10m, gate passed (exit 0; 2 runs gated out): loop_ctl can stop it] poll\n\nGate output (exit 0):\n```\n$ x]\n```": "[loop 3, run 2, every 10m, gate passed (exit 0; 2 runs gated out): `dunctl loop stop` ends it] poll\n\nGate output (exit 0):\n```\n$ x]\n```",
		"[loop 3, run 2, self-paced, gate passed (exit 0): loop_ctl sets the next run (else 20m) or stops it] w":                                 "[loop 3, run 2, self-paced, gate passed (exit 0): `dunctl loop next <interval>` sets the next run (else 20m), `dunctl loop stop` ends it] w",
	} {
		if got := loopText(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}
