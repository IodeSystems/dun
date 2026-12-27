package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/spendmeter"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// clearRunner answers "ok" to every call and records each request. With
// exec, its first call runs `sleep 30` with a 1s grace instead: a
// background job #1 that outlives the turn.
type clearRunner struct {
	exec bool
	mu   sync.Mutex
	n    int
	reqs [][]llm.Message
}

func (r *clearRunner) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.n++
	var name, args string
	switch n := r.n; {
	case r.exec && n == 1:
		name, args = "bash", `{"command":"sleep 30","timeout":1}`
	}
	r.reqs = append(r.reqs, msgs)
	r.mu.Unlock()
	out := make(chan llm.StreamChunk, 4)
	if name != "" {
		tc := &llm.ToolCall{ID: "c" + strconv.Itoa(r.n), Type: "function"}
		tc.Function.Name, tc.Function.Arguments = name, args
		out <- llm.StreamChunk{ToolCall: tc}
	} else {
		out <- llm.StreamChunk{Content: "ok"}
	}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	close(out)
	return out, nil
}

// last is the newest request's text, system prompt left out.
func (r *clearRunner) last() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	if len(r.reqs) > 0 {
		for _, m := range r.reqs[len(r.reqs)-1] {
			if m.Role != "system" {
				b.WriteString(m.Role + ": " + m.Content + "\n")
			}
		}
	}
	return b.String()
}

// clearRig is an engine whose first turn ran and made a plan step of the
// old task: with exec, job #1 runs on after it.
func clearRig(t *testing.T, exec bool) (*engineRig, *clearRunner) {
	t.Helper()
	return clearRigPlan(t, exec, true)
}

// clearRigPlan is clearRig with the old task a plan step (plan) or not.
func clearRigPlan(t *testing.T, exec, plan bool) (*engineRig, *clearRunner) {
	t.Helper()
	r := &clearRunner{exec: exec}
	g := newEngineRig(t, r, func(c *harness.Config) {
		c.Exec = &harness.HostShell{Dir: c.Workspace}
		c.NoPlanAdvance = true
	})
	// Stop the kept job muted: its completion notice would wake a turn that
	// writes into the TempDir while it is removed. Cleanups run LIFO, so
	// this runs before the engine closes and the TempDir goes.
	t.Cleanup(func() {
		g.h.StopJobsForClear("user")
		testwait.Within(5*time.Second, func() bool { return len(g.h.RunningJobs()) == 0 })
	})
	g.waitFor("ready", isType("ready"))
	g.send(&proto.User{Content: "the old task"})
	g.waitFor("the turn's done", isType("done"))
	if exec && len(g.h.RunningJobs()) != 1 {
		t.Fatalf("job #1 should run on after the turn: %+v", g.h.RunningJobs())
	}
	if plan {
		if _, err := g.h.PlanImport("# Plan: the old task\n\n## 1 [ ] the old task\ndone when: it is done\n", "", false); err != nil {
			t.Fatal(err)
		}
	}
	return g, r
}

func (g *engineRig) slash(line string) { g.send(&proto.ControlCmd{ID: "slash", Action: line}) }

// noReset fails if a reset comes within a moment.
func (g *engineRig) noReset(why string) {
	g.t.Helper()
	deadline := time.After(300 * time.Millisecond) // testlint:timer a window: no reset within it
	for {
		select {
		case ev := <-g.events:
			g.seen = append(g.seen, ev)
			if ev["type"] == "reset" {
				g.t.Fatalf("%s: the conversation was cleared", why)
			}
		case <-deadline:
			return
		}
	}
}

// Only an open plan step (the old task): a bare /clear asks about the
// plan alone, clears nothing, and the message names the line to send.
// Sending nothing is the cancel: the items are still there.
func TestEngineClearAsksAboutPlanOnly(t *testing.T) {
	g, _ := clearRig(t, false)
	g.slash("clear")
	q := g.waitFor("the question", isType("clear_confirm"))
	if q["jobs"] != nil {
		t.Errorf("no job runs, yet jobs = %v", q["jobs"])
	}
	plan, _ := q["plan"].([]any)
	if len(plan) != 1 || plan[0].(map[string]any)["kind"] != "node" || !strings.Contains(plan[0].(map[string]any)["title"].(string), "the old task") {
		t.Errorf("plan = %v, want the step for the old task", q["plan"])
	}
	msg, _ := q["message"].(string)
	if !strings.Contains(msg, "/clear plan=keep|drop") || strings.Contains(msg, "jobs=") {
		t.Errorf("message = %q", msg)
	}
	g.noReset("the question")
	if len(g.h.ClearItems()) != 1 {
		t.Errorf("unanswered, the items must stay: %+v", g.h.ClearItems())
	}
}

// Jobs and plan: a bare /clear asks about both; a line that answers one
// asks about the other alone; keep for both clears, the job runs on, and
// the new conversation's first request says what was kept.
func TestEngineClearKeepTellsTheNewConversation(t *testing.T) {
	g, r := clearRig(t, true)
	g.slash("clear")
	q := g.waitFor("the question", isType("clear_confirm"))
	jobs, _ := q["jobs"].([]any)
	plan, _ := q["plan"].([]any)
	if len(jobs) != 1 || jobs[0].(map[string]any)["command"] != "sleep 30" || len(plan) != 1 {
		t.Fatalf("both asked: jobs %v plan %v", q["jobs"], q["plan"])
	}
	g.slash("clear plan=keep")
	q = g.waitFor("the jobs question", isType("clear_confirm"))
	if q["plan"] != nil || q["jobs"] == nil {
		t.Errorf("plan answered: jobs %v plan %v", q["jobs"], q["plan"])
	}
	g.noReset("half an answer")

	g.slash("clear jobs=keep plan=keep")
	g.waitFor("reset", isType("reset"))
	if len(g.h.RunningJobs()) != 1 {
		t.Fatal("a kept job must run on")
	}
	g.send(&proto.User{Content: "the new task"})
	g.waitFor("the new turn's done", isType("done"))
	got := r.last()
	for _, want := range []string{"kept these from before it", "`sleep 30`", "plan 1 the old task", "user: the new task"} {
		if !strings.Contains(got, want) {
			t.Errorf("the new conversation's request lacks %q:\n%s", want, got)
		}
	}
}

// Stop and drop: the job is killed without a completion notice, the asks
// are dropped, and the new conversation hears of neither.
func TestEngineClearStopAndDrop(t *testing.T) {
	g, r := clearRig(t, true)
	g.slash("clear drop")
	g.waitFor("reset", isType("reset"))
	// The job's end: once it is done, its completion notice, had it said
	// one, is queued, and the new turn below would carry it.
	done, ok := g.h.JobDone(1)
	if !ok {
		t.Fatal("no job #1")
	}
	select {
	case <-done:
	case <-testwait.After(t):
		t.Fatal("a stopped job still runs")
	}
	if items := g.h.ClearItems(); len(items) != 0 {
		t.Errorf("dropped items remain: %+v", items)
	}
	g.send(&proto.User{Content: "the new task"})
	g.waitFor("the new turn's done", isType("done"))
	got := r.last()
	for _, gone := range []string{"background job #1", "sleep 30", "the old task", "kept these"} {
		if strings.Contains(got, gone) {
			t.Errorf("the new conversation's request has %q:\n%s", gone, got)
		}
	}
}

// A /clear argument that is not one is answered with the usage, and
// nothing is cleared.
func TestEngineClearBadArg(t *testing.T) {
	g, _ := clearRig(t, false)
	g.slash("clear everything")
	c := g.waitFor("the usage", isType("control"))
	if msg, _ := c["message"].(string); !strings.HasPrefix(msg, clearUsage) {
		t.Errorf("reply = %q", msg)
	}
	g.noReset("a bad argument")
}

func TestParseClear(t *testing.T) {
	for in, want := range map[string]clearChoice{
		"":                    {},
		"keep":                {"keep", "keep"},
		"drop":                {"stop", "drop"},
		"stop":                {"stop", "drop"},
		"jobs=keep":           {jobs: "keep"},
		"plan=drop":           {plan: "drop"},
		"jobs=stop plan=keep": {"stop", "keep"},
		"Jobs=Drop":           {jobs: "stop"},
		"keep plan=drop":      {"keep", "drop"},
	} {
		got, err := parseClear(strings.Fields(in))
		if err != nil || got != want {
			t.Errorf("parseClear(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"all", "jobs=", "plan=maybe", "agents=keep"} {
		if _, err := parseClear([]string{bad}); err == nil {
			t.Errorf("parseClear(%q) took it", bad)
		}
	}
}

// No plan step and no job: a bare /clear asks nothing and clears at once;
// the old message is gone from the new conversation (USER 2026-11-24).
func TestEngineClearNothingOpenWithoutAsking(t *testing.T) {
	g, r := clearRigPlan(t, false, false)
	if len(g.h.ClearItems()) != 0 {
		t.Fatalf("no plan, yet items: %+v", g.h.ClearItems())
	}
	g.slash("clear")
	g.waitFor("reset", isType("reset"))
	for _, ev := range g.seen {
		if ev["type"] == "clear_confirm" {
			t.Fatal("asked with nothing open")
		}
	}
	g.send(&proto.User{Content: "the new task"})
	g.waitFor("the new turn's done", isType("done"))
	got := r.last()
	if strings.Contains(got, "the old task") || strings.Contains(got, "kept these") {
		t.Errorf("the new conversation's request has the old message:\n%s", got)
	}
}

// A /clear names the conversation it starts: the session carries a
// bumped id in its meta, the reset event names it, entries written
// after the clear resolve under it, and the pre-clear entries are not
// offered under the new id.
func TestClearBumpsTheConversationTheDeskNames(t *testing.T) {
	g, _ := clearRigPlan(t, false, false)
	// Never cleared: the first id, derived from the session id.
	if got := g.h.ConversationID(); got != "s.c1" {
		t.Fatalf("before the clear, ConversationID() = %q, want s.c1", got)
	}
	if got := harness.SessionConversationID(g.h.Workspace(), "s"); got != "s.c1" {
		t.Fatalf("before the clear, the session resolves to %q, want s.c1", got)
	}
	has := func(hist []harness.HistoryItem, want string) bool {
		for _, it := range hist {
			if strings.Contains(it.Content, want) {
				return true
			}
		}
		return false
	}
	if !has(g.h.HistoryForConversation("s.c1"), "the old task") {
		t.Fatalf("the old task does not resolve under s.c1 before the clear: %+v", g.h.HistoryForConversation("s.c1"))
	}
	if hist := g.h.HistoryForConversation("s.c2"); len(hist) != 0 {
		t.Fatalf("s.c2 resolves before it exists: %+v", hist)
	}

	g.slash("clear")
	ev := g.waitFor("reset", isType("reset"))
	if ev["conversation"] != "s.c2" {
		t.Fatalf("reset names conversation %v, want s.c2", ev["conversation"])
	}
	if got := g.h.ConversationID(); got != "s.c2" {
		t.Fatalf("after the clear, ConversationID() = %q, want s.c2", got)
	}
	if meta := harness.LoadSessionMeta(g.h.Workspace(), "s"); meta.Conversation != "s.c2" {
		t.Fatalf("the session's meta carries conversation %q, want s.c2", meta.Conversation)
	}
	// Absence: nothing written after the clear yet, and the pre-clear
	// entries belong to s.c1, so neither id offers the old task.
	if hist := g.h.HistoryForConversation("s.c2"); len(hist) != 0 {
		t.Fatalf("s.c2 offers entries before any is written: %+v", hist)
	}
	if hist := g.h.HistoryForConversation("s.c1"); len(hist) != 0 {
		t.Fatalf("the cleared conversation still resolves under s.c1: %+v", hist)
	}

	g.send(&proto.User{Content: "the new task"})
	g.waitFor("the new turn's done", isType("done"))
	hist := g.h.HistoryForConversation("s.c2")
	if !has(hist, "the new task") {
		t.Errorf("the new task does not resolve under s.c2: %+v", hist)
	}
	if has(hist, "the old task") {
		t.Errorf("the new conversation offers the pre-clear entry: %+v", hist)
	}
	if hist := g.h.HistoryForConversation("s.c1"); len(hist) != 0 {
		t.Errorf("the pre-clear conversation still resolves: %+v", hist)
	}
}

// A cleared conversation's plan and artifacts are not the
// successor's: a plan node made in s.c1 is not offered to s.c2
// after the clear (even kept), the cleared conversation's plan
// stays readable under s.c1, and a plan made in s.c2 does not
// leak back into s.c1.
func TestClearedConversationsPlanIsNotTheSuccessors(t *testing.T) {
	g, _ := clearRig(t, false)                        // plan step "the old task" in s.c1
	sess := filepath.Join(g.h.Workspace(), "s.jsonl") // newEngineRig's SessionFile
	if got := g.h.ConversationID(); got != "s.c1" {
		t.Fatalf("before the clear, ConversationID() = %q, want s.c1", got)
	}
	if snap := g.h.Plan(); len(snap.Rows) != 1 || !strings.Contains(snap.Rows[0].Title, "the old task") {
		t.Fatalf("before the clear, Plan() = %+v, want the old task", snap)
	}
	if _, err := os.ReadFile(filepath.Join(plansvc.DunSessionDir("", "s"), plansvc.PlanName)); err != nil {
		t.Fatalf("the first conversation's plan.md is missing: %v", err)
	}

	g.slash("clear plan=keep")
	ev := g.waitFor("reset", isType("reset"))
	if ev["conversation"] != "s.c2" {
		t.Fatalf("reset names conversation %v, want s.c2", ev["conversation"])
	}
	if got := g.h.ConversationID(); got != "s.c2" {
		t.Fatalf("after the clear, ConversationID() = %q, want s.c2", got)
	}
	// The successor is offered no node: not in the plan, not as a
	// clear item, and with no sidecar of its own.
	if snap := g.h.Plan(); snap.Total != 0 || len(snap.Rows) != 0 {
		t.Errorf("the successor is offered the cleared plan: %+v", snap)
	}
	if items := g.h.ClearItems(); len(items) != 0 {
		t.Errorf("the successor has clear items: %+v", items)
	}
	if _, ok := harness.PlanForConversation(sess, "s.c2"); ok {
		t.Errorf("s.c2 has a plan sidecar before it makes a plan")
	}
	if b, err := os.ReadFile(filepath.Join(plansvc.DunSessionDir("", "s"), "c2", plansvc.PlanName)); err == nil && strings.Contains(string(b), "the old task") {
		t.Errorf("the successor's plan.md has the cleared plan:\n%s", b)
	}
	// The cleared conversation still has its own, open.
	old, ok := harness.PlanForConversation(sess, "s.c1")
	if !ok || len(old.Nodes) != 1 || !strings.Contains(old.Nodes[0].Title, "the old task") {
		t.Fatalf("the cleared conversation's plan under s.c1 = %+v, ok %v", old, ok)
	}
	if old.Nodes[0].Status == "done" || old.Nodes[0].Status == "dropped" {
		t.Errorf("the cleared conversation's node is %s, want open", old.Nodes[0].Status)
	}
	if b, err := os.ReadFile(filepath.Join(plansvc.DunSessionDir("", "s"), plansvc.PlanName)); err != nil || !strings.Contains(string(b), "the old task") {
		t.Errorf("the cleared conversation's plan.md = %q, %v", b, err)
	}

	// A plan made in the successor is the successor's alone.
	if _, err := g.h.PlanImport("# Plan: the new task\n\n## 1 [ ] the new task\ndone when: it is done\n", "", false); err != nil {
		t.Fatal(err)
	}
	if snap := g.h.Plan(); len(snap.Rows) != 1 || !strings.Contains(snap.Rows[0].Title, "the new task") {
		t.Fatalf("the successor's Plan() = %+v, want the new task", snap)
	}
	if got, ok := harness.PlanForConversation(sess, "s.c2"); !ok || len(got.Nodes) != 1 || !strings.Contains(got.Nodes[0].Title, "the new task") {
		t.Errorf("the successor's plan under s.c2 = %+v, ok %v", got, ok)
	}
	if got, ok := harness.PlanForConversation(sess, "s.c1"); !ok || len(got.Nodes) != 1 || !strings.Contains(got.Nodes[0].Title, "the old task") {
		t.Errorf("s.c1's plan changed by the successor's: %+v, ok %v", got, ok)
	}
}

// A clear resets the context figure and keeps the session's lifetime
// spend: the reset answer carries the cleared conversation's context
// (its last usage's Active) and the session's lifetime spend, and the
// successor turn's usage carries the new conversation's context against
// the same lifetime cost — the clear zeroes neither the meter nor the
// cost, and the successor's context is not the cleared one's.
func TestClearResetsTheContextAndKeepsTheSpend(t *testing.T) {
	meter := spendmeter.NewMeter()
	g := newEngineRig(t, &clearRunner{}, func(c *harness.Config) { c.Spend = meter })
	g.waitFor("ready", isType("ready"))

	g.send(&proto.User{Content: strings.Repeat("the old task, in some detail ", 300)})
	first := g.waitFor("the first turn's usage", isType("usage"))
	g.waitFor("the first turn's done", isType("done"))
	firstActive, _ := first["active"].(float64)
	if firstActive <= 0 {
		t.Fatalf("the first turn's usage has no context figure: %v", first)
	}
	// A response's cost, as the llm.Client.OnUsage hook cmd/dun wires
	// notes it into the meter (harness.Config.Spend): the session's
	// lifetime spend after the first turn.
	meter.Note(llm.Usage{Cost: llm.Cost{Reported: true, Amount: 1.25, Currency: "USD"}})

	g.slash("clear")
	reset := g.waitFor("reset", isType("reset"))
	if got, _ := reset["context"].(float64); got != firstActive {
		t.Errorf("reset context = %v, want the cleared conversation's %v", reset["context"], firstActive)
	}
	spend, _ := reset["spend"].(map[string]any)
	if spend == nil || spend["session_cost"] != 1.25 {
		t.Fatalf("reset spend = %v, want the session's lifetime spend 1.25", reset["spend"])
	}

	g.send(&proto.User{Content: "new"})
	next := g.waitFor("the successor turn's usage", isType("usage"))
	g.waitFor("the successor turn's done", isType("done"))
	nextActive, _ := next["active"].(float64)
	if nextActive <= 0 || nextActive == firstActive {
		t.Errorf("successor usage active = %v, want the new conversation's, not the cleared %v", nextActive, firstActive)
	}
	ns, _ := next["spend"].(map[string]any)
	if ns == nil || ns["session_cost"] != 1.25 {
		t.Errorf("successor usage spend = %v, want the same lifetime spend 1.25", next["spend"])
	}
}
