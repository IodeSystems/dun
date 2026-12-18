package main

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/loopdetector"
	"github.com/iodesystems/dun/internal/dunconfig"
)

// The same block, enough copies for the guard, as stream deltas.
func exactLoop(w llm.StreamWatcher) *llm.RepetitionInfo {
	block := "the parcel runs north along the east line of lot seven.\n"
	for i := 0; i < 40; i++ {
		if r := w.Watch(llm.ChannelContent, block); r != nil {
			return r
		}
	}
	return nil
}

func toolLoop(l *loopWatcher, c *llm.Client) *llm.RepetitionInfo {
	var h []llm.Message
	for i := 0; i < 13; i++ {
		tc := llm.ToolCall{ID: "c" + strings.Repeat("x", i)}
		tc.Function.Name, tc.Function.Arguments = "read", `{"path":"a"}`
		h = append(h, llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{tc}}, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: "same"})
	}
	tw := l.begin(c, h).(llm.ToolCallWatcher)
	return tw.WatchToolCall("read", `{"path":"a"}`)
}

// count finds loops and cuts only what the guard cuts: Install's detector would
// replace the guard, and a negative Tolerance would then cut nothing at all.
func TestLoops_CountKeepsTheGuard(t *testing.T) {
	l := &loopWatcher{}
	c := llm.NewClient("http://x/v1", "", "m")
	t.Setenv("DUN_LOOP_DETECT", "")
	l.install(c, dunconfig.LoopConfig{})
	if r := exactLoop(c.Watch(nil)); r == nil {
		t.Error("the same bytes back to back were not cut")
	}
	if r := toolLoop(l, c); r != nil {
		t.Errorf("a tool loop was cut: %v", r)
	}
	if d := l.d.Counters().Detected; d["tool"] == 0 {
		t.Errorf("the tool loop was not counted: %v", d)
	}
}

func TestLoops_CutAndOff(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("DUN_LOOP_DETECT", "")
	l := &loopWatcher{}
	c := llm.NewClient("http://x/v1", "", "m")
	l.install(c, dunconfig.LoopConfig{})
	msg, save, err := l.command("cut")
	if err != nil || save == nil || save.Loops.Mode != loopsCut || !strings.Contains(msg, "cutting at 3") {
		t.Fatalf("cut: %q %+v %v", msg, save, err)
	}
	if r := toolLoop(l, c); r == nil {
		t.Error("cut: a tool loop was not cut")
	}
	if _, _, err := l.command("tools count"); err != nil {
		t.Fatal(err)
	}
	if r := toolLoop(l, c); r != nil {
		t.Errorf("tools count: a tool loop was cut: %v", r)
	}
	if _, _, err := l.command("off"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Watch(nil).(llm.ToolCallWatcher); ok {
		t.Error("off: still watching tool calls")
	}
	if r := exactLoop(c.Watch(nil)); r == nil {
		t.Error("off: the guard went too")
	}
}

func TestLoops_Command(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("DUN_LOOP_DETECT", "")
	l := &loopWatcher{}
	l.load(dunconfig.LoopConfig{})
	if msg, save, err := l.command(""); err != nil || save != nil || !strings.HasPrefix(msg, "loops: counting") {
		t.Fatalf("status: %q %v", msg, err)
	}
	if _, save, err := l.command("tolerance 5"); err != nil || save.Loops.Tolerance != 5 {
		t.Fatalf("tolerance: %+v %v", save, err)
	}
	if _, save, err := l.command("tolerance default"); err != nil || save.Loops.Tolerance != 0 {
		t.Fatalf("default: %+v %v", save, err)
	}
	for _, bad := range []string{"tolerance 1", "tools soon", "fast", "cut now"} {
		if _, _, err := l.command(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

// A knob saved is the knob: DUN_LOOP_DETECT's mode, the session's, is not
// written to config.json as the person's.
func TestLoops_SavesOnlyTheKnobSet(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("DUN_LOOP_DETECT", "cut")
	l := &loopWatcher{}
	l.load(dunconfig.LoopConfig{})
	_, save, err := l.command("tolerance 6")
	if err != nil {
		t.Fatal(err)
	}
	if save.Loops.Tolerance != 6 || save.Loops.Mode != "" {
		t.Errorf("saved %+v: the mode is the environment's", save.Loops)
	}
	if _, save, _ = l.command("off"); save.Loops.Mode != dunconfig.LoopsOff {
		t.Errorf("off saved as %+v", save.Loops)
	}
}

// The environment wins at start, and a mode that is not one is ignored.
func TestLoops_Load(t *testing.T) {
	t.Setenv("DUN_LOOP_DETECT", "cut")
	l := &loopWatcher{}
	l.load(dunconfig.LoopConfig{Mode: dunconfig.LoopsOff})
	if l.cfg.EffectiveMode() != loopsCut {
		t.Errorf("env: %q", l.cfg.EffectiveMode())
	}
	t.Setenv("DUN_LOOP_DETECT", "")
	l = &loopWatcher{}
	l.load(dunconfig.LoopConfig{Mode: "sometimes"})
	if l.cfg.EffectiveMode() != dunconfig.LoopsCount {
		t.Errorf("junk: %q", l.cfg.EffectiveMode())
	}
}

// The llm guard's compress rule is off in dun: 20KB of dots is not cut, in any mode.
func TestLoops_CompressCutIsOff(t *testing.T) {
	// The compress kind is off in every mode. 20 KB of dots is still a loop:
	// agentkit's short kind (v0.49.0) cuts it in cut mode, and nothing cuts in
	// count or off mode.
	dots := strings.Repeat(".", 20<<10)
	for _, mode := range []string{"", dunconfig.LoopsOff, dunconfig.LoopsCount, loopsCut} {
		c := &llm.Client{}
		l := &loopWatcher{}
		l.install(c, dunconfig.LoopConfig{Mode: mode})
		w := l.begin(c, nil)
		var cut *llm.RepetitionInfo
		for i := 0; i < len(dots) && cut == nil; i += 64 {
			cut = w.Watch(llm.ChannelContent, dots[i:i+64])
		}
		switch {
		case mode == loopsCut && cut == nil:
			t.Fatalf("mode %q: 20 KB of dots was never cut", mode)
		case mode == loopsCut && cut.Kind != loopdetector.KindShort:
			t.Fatalf("mode %q: dots cut by %q, want the short kind (compress stays off)", mode, cut.Kind)
		case mode != loopsCut && cut != nil:
			t.Fatalf("mode %q: dots cut: %v", mode, cut)
		}
	}
}
