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

func TestLeanLoop_LsStopNext(t *testing.T) {
	now := time.Now()
	f := &listLoops{loops: []LoopInfo{
		{ID: 4, Every: 10 * time.Minute, Next: now.Add(12 * time.Minute), Runs: 3, Text: "check the deploy\nand more"},
		{ID: 5, Every: -1, Runs: 1, Text: "watch the queue", Gate: "make check"},
	}}
	h, _ := leanHarness(t, func(c *Config) { c.Loops = f })
	tok := h.lean.token

	out, msg := ctlCall(t, h, tok, "loop.ls", nil)
	if msg != "" || !strings.Contains(out, "loop 4 · every 10m · run 3 · next ") || !strings.Contains(out, "(in 12m) · check the deploy") ||
		strings.Contains(out, "and more") || !strings.Contains(out, "loop 5 · self-paced · gate `make check` (runs only when it exits 0) · run 1 · running now") {
		t.Fatalf("ls: %q %q", out, msg)
	}
	out, msg = ctlCall(t, h, tok, "loop.next", map[string]any{"interval": "15m", "reason": "build"})
	if msg != "" || !strings.HasPrefix(out, "Loop 4: next run in 15m") || f.calls[0] != "15m0s|go|build" {
		t.Errorf("next: %q %q %v", out, msg, f.calls)
	}
	if _, msg = ctlCall(t, h, tok, "loop.next", map[string]any{"interval": "soon"}); !strings.Contains(msg, "not a duration") || len(f.calls) != 1 {
		t.Errorf("bad interval: %q", msg)
	}
	// A gate is the user's: refused, with nothing sent to dund.
	if _, msg = ctlCall(t, h, tok, "loop.next", map[string]any{"interval": "15m", "gate": "make check"}); !strings.Contains(msg, "only by the user") || len(f.calls) != 1 {
		t.Errorf("gate: %q %v", msg, f.calls)
	}
	if out, msg = ctlCall(t, h, tok, "loop.stop", nil); msg != "" || out != "Loop 4 stopped." || f.calls[1] != "0s|stop|" {
		t.Errorf("stop: %q %q %v", out, msg, f.calls)
	}

	// A child lists, and does not pace or stop.
	child := ctl.NewToken()
	h.lean.srv.Allow(child, ctl.Caller{Session: "c1", Role: ctl.RoleChild, Ref: h})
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
	off, _ := leanHarness(t)
	if _, msg = ctlCall(t, off, off.lean.token, "loop.ls", nil); !strings.Contains(msg, "needs dund") {
		t.Errorf("no dund: %q", msg)
	}
}

// A firing's bracket (dund scheduledText) names dunctl in lean; the
// prompt after it is left as it is.
func TestLeanLoop_FiringWording(t *testing.T) {
	for in, want := range map[string]string{
		"[loop 3, run 2, self-paced: loop_ctl sets the next run (else 20m) or stops it] watch; loop_ctl can stop it]": "[loop 3, run 2, self-paced: `dunctl loop next <interval>` sets the next run (else 20m), `dunctl loop stop` ends it] watch; loop_ctl can stop it]",
		"[loop 3, run 2, every 10m: loop_ctl can stop it] poll":                                                       "[loop 3, run 2, every 10m: `dunctl loop stop` ends it] poll",
		"[scheduled 14:00 for 15:00] loop_ctl can stop it]":                                                           "[scheduled 14:00 for 15:00] loop_ctl can stop it]",
		"[loop 3, run 2, every 10m, gate passed (exit 0; 2 runs gated out): loop_ctl can stop it] poll\n\nGate output (exit 0):\n```\n$ x]\n```": "[loop 3, run 2, every 10m, gate passed (exit 0; 2 runs gated out): `dunctl loop stop` ends it] poll\n\nGate output (exit 0):\n```\n$ x]\n```",
		"[loop 3, run 2, self-paced, gate passed (exit 0): loop_ctl sets the next run (else 20m) or stops it] w": "[loop 3, run 2, self-paced, gate passed (exit 0): `dunctl loop next <interval>` sets the next run (else 20m), `dunctl loop stop` ends it] w",
	} {
		if got := leanLoopText(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}
