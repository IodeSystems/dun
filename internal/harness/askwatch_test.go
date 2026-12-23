package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// A watch on an externally blocked step (docs/sessions.md "Watches and
// artifacts"): the session's plan carries a step [!] blocked by someone
// outside the person's control with a watch script and an interval, and
// the host's Live runs it as dund wires it (internal/dund/live.go: the
// plan from the session's sidecar, the commands in the session's folder,
// the notices delivered). The first run is the baseline and tells no one;
// when the watched output changes, 'Check now' — the desk's poke,
// Live.Poke — runs the watch at once, the interval's own next run still
// ahead, and dun surfaces the on-change prompt and the new output; the
// same output tells nobody again.
func TestWatchOnABlockedStepSurfacesChangedOutputAndCheckNowRunsIt(t *testing.T) {
	parallel(t)
	h, ws := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	const text = "# Plan: ship\n\n## 1 [!] review\nblocked by: Dana\nreason: her review\n" +
		"watch: cat state.txt · every: 10m\non change: when it is green, close this step\ndone when: `true`\n"
	if _, err := h.PlanImport(text, "", false); err != nil {
		t.Fatal(err)
	}

	// Given: the step is blocked on someone outside the person's control
	// and carries a watch script and an interval; the listing reads it as
	// dun's move (checking), not the person's.
	n := h.currentPlan().Get("1")
	if n == nil || n.Status != taskgraph.Blocked {
		t.Fatalf("step 1: %+v", n)
	}
	if by := planfile.BlockedBy(n); by != "Dana" || planfile.OnPerson(by) {
		t.Errorf("blocked by %q: not someone outside the person's control", by)
	}
	if w := planfile.Meta(n, planfile.MetaWatch); w != "cat state.txt" {
		t.Errorf("the step's watch: %q", w)
	}
	if e := planfile.Meta(n, planfile.MetaEvery); e != "10m" {
		t.Errorf("the step's interval: %q", e)
	}
	if mv := plansvc.StepMove(n, "", false); mv != proto.MoveChecking {
		t.Errorf("the move: %q, want %q", mv, proto.MoveChecking)
	}

	// The host's wiring, as dund's is: the plan from the session's
	// sidecar, the runs kept in a session directory, the commands in the
	// session's folder, the notices captured here.
	f := h.cfg.SessionFile
	dir := t.TempDir()
	id := h.SessionID()
	var mu sync.Mutex
	var told []plansvc.Notice
	live := plansvc.NewLive(plansvc.LiveHost{
		Plan: func(string) (*taskgraph.Graph, string, bool) {
			g, ok := PlanOf(f)
			if !ok {
				return nil, "", false
			}
			return &g, PreambleOf(f), true
		},
		Dir:    func(string) string { return dir },
		Folder: func(string) string { return ws },
		Tell: func(_ string, nn plansvc.Notice) {
			mu.Lock()
			told = append(told, nn)
			mu.Unlock()
		},
	})
	t.Cleanup(live.Close)
	notices := func() []plansvc.Notice {
		mu.Lock()
		defer mu.Unlock()
		return append([]plansvc.Notice(nil), told...)
	}

	if err := os.WriteFile(filepath.Join(ws, "state.txt"), []byte("red\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	live.Load(id)
	testwait.Until(t, "the watch's baseline", 10*time.Second, func() bool {
		it, err := live.Item(id, "step-1")
		return err == nil && it.Checked != "" && !it.Running
	})
	if ns := notices(); len(ns) != 0 {
		t.Fatalf("the baseline told %v", ns)
	}

	// When the watched output changes: Check now runs the watch at once —
	// the run is the person's (by "you", trigger "poke") and the
	// interval's own next run is still 10m ahead — and dun surfaces the
	// on-change prompt and the new output, as a wake to the step's worker.
	if err := os.WriteFile(filepath.Join(ws, "state.txt"), []byte("green\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := live.Poke(ctx, id, "step-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "run" || !r.OK() || !r.Changed || r.By != "you" || r.Trigger != "poke" {
		t.Errorf("Check now's run: %+v", r)
	}
	it, err := live.Item(id, "step-1")
	if err != nil {
		t.Fatal(err)
	}
	if next, err := time.Parse(time.RFC3339, it.Next); err != nil || time.Until(next) < time.Minute {
		t.Errorf("the run was not at once: the interval's next run is %q (parse: %v)", it.Next, err)
	}
	if out, err := live.RunOutput(id, "step-1", r.N); err != nil || string(out) != "green\n" {
		t.Errorf("the new output kept: %q (%v)", out, err)
	}
	ns := notices()
	if len(ns) != 1 {
		t.Fatalf("notices: %v", ns)
	}
	nn := ns[0]
	if !nn.Wake || nn.Step != "1" || nn.To != plansvc.ToSession || nn.Event != "watch changed" {
		t.Errorf("the notice: %+v", nn)
	}
	got := nn.Text()
	for _, want := range []string{"step 1: watch changed by dun", "on change: when it is green, close this step", "watch: cat state.txt", "output now:", "green"} {
		if !strings.Contains(got, want) {
			t.Errorf("what dun surfaced lacks %q:\n%s", want, got)
		}
	}

	// The same output tells nobody again: Check now still runs the watch,
	// and nothing re-surfaces.
	r2, err := live.Poke(ctx, id, "step-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Trigger != "poke" || r2.Changed {
		t.Errorf("the second run: %+v", r2)
	}
	if ns := notices(); len(ns) != 1 {
		t.Errorf("the same output told again: %v", ns)
	}
}
