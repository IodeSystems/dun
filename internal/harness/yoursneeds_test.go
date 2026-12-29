package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// Carl 2026-12-28: checking a done ask, the person wants a watched plan
// item first. Prompt words, no new command: the discussion tells its
// parent in plain words; the parent's notice names the ask by id and
// words and says what to do; the parent sets it working with the asks
// set it has, plans the step, and sets it done once the step is.
func TestDiscussYours_NotDoneUntilMoreWork(t *testing.T) {
	parallel(t)
	h, link := asksHarness(t)
	const plan1 = "# Plan: cache\n\n## 1 [x] Build the cache\ndone when: it builds\naccount: it builds\n"
	if _, err := h.PlanImport(plan1, "", false); err != nil {
		t.Fatal(err)
	}
	personSays(h, "m1", "build the cache")
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"build the cache"}, "kinds": []string{"request"}, "done_whens": []string{"the cache builds"}}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "done", "resolution": "built", "steps": []string{"1"}}); msg != "" {
		t.Fatal(msg)
	}
	r, err := h.DiscussYours(context.Background(), "ya1", true, "")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	for _, want := range []string{"isn't done until <the work>, with a watch: <the condition>, every <how often>", "Your parent plans the step and its watch; you do not"} {
		if !strings.Contains(sa.prompt, want) {
			t.Fatalf("the brief has no %q:\n%s", want, sa.prompt)
		}
	}
	child := sa.harness()
	// The discussion moves no ask itself, its own or another.
	for _, id := range []string{"ya1", "ya2"} {
		if _, msg := ctlCall(t, child, child.control.token, "asks.set", map[string]any{"id": id, "state": "working"}); !strings.Contains(msg, "dunctl asks suggest ya1") {
			t.Fatalf("the discussion set %s: %q", id, msg)
		}
	}
	note := "The person says ya1 isn't done until the deploy is watched, with a watch: prod is green, every 5m. Set it working, plan it, and set it done when that is met."
	link.loop = h
	if _, msg := ctlCall(t, child, child.control.token, "msg", map[string]any{"to": h.SessionID(), "message": note}); msg != "" {
		t.Fatal(msg)
	}
	var q queued
	testwait.Until(t, "the parent's notice", 0, func() bool { var ok bool; q, ok = inboxNotice(h); return ok })
	if q.kind != queuedNotice {
		t.Fatalf("the parent's notice: %+v", q)
	}
	ns := []string{q.text}
	for _, want := range []string{`the discussion of your ask ya1 ("build the cache"), says:` + "\n" + note,
		`set it working (dunctl asks set ya1 --state working --progress "<what is left>")`, "with watch: and every:", "set ya1 done when that step is"} {
		if !strings.Contains(ns[0], want) {
			t.Fatalf("the parent's notice has no %q:\n%s", want, ns[0])
		}
	}
	// The parent: working, the step planned, done when it is.
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "working", "progress": "waiting on step 2: the deploy watched", "steps": []string{"2"}}); msg != "" {
		t.Fatal(msg)
	}
	if it, _ := link.s.Get("alice", "ya1"); it.State != proto.YoursWorking {
		t.Fatalf("not back to working: %+v", it)
	}
	step2 := "\n## 2 [ ] Watch the deploy until prod is green\ndone when: prod is green\nwatch: echo pending · every: 5m\n"
	if err := h.planWrite(plan1 + step2); err != nil {
		t.Fatal(err)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "done"}); !strings.Contains(msg, "step 2") {
		t.Fatalf("done with step 2 open: %q", msg)
	}
	if err := h.planWrite(plan1 + strings.Replace(step2, "## 2 [ ] ", "## 2 [x] ", 1) + "account: green at 12:04\n"); err != nil {
		t.Fatal(err)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "done"}); msg != "" {
		t.Fatal(msg)
	}
	if it, _ := link.s.Get("alice", "ya1"); it.State != proto.YoursDone {
		t.Fatalf("not done for the person to check: %+v", it)
	}
}
