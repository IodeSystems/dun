package harness

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/isoprofile"
	"github.com/iodesystems/dun/internal/tasksvc"
	"github.com/iodesystems/dun/internal/testwait"
)

// ownerLink is a PeerLink that starts plan owners (cmd/dun's peerLink).
type ownerLink struct {
	fakePeers
	mu      sync.Mutex
	spawns  []PlanSpawnRequest
	reports []string
}

func (l *ownerLink) SpawnOwner(_ context.Context, req PlanSpawnRequest) (PlanSpawned, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.spawns = append(l.spawns, req)
	return PlanSpawned{ID: "20261216-120000", Name: "site:120000"}, nil
}

func (l *ownerLink) ReportOwner(_ context.Context, text string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reports = append(l.reports, text)
	return "dun:110000", nil
}

func (l *ownerLink) got() ([]PlanSpawnRequest, []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.spawns), slices.Clone(l.reports)
}

const spawnPlan = `# Plan: ship the site

## 1 [ ] Build it
done when: ` + "`true`" + `

## 2 [ ] Publish it
needs: 1
done when: ` + "`true`" + `
`

// dunctl plan spawn: the plan is checked here, the owner runs in this
// session's folder at this session's isolation profile (or a stricter one,
// never a looser one), under /until plan, and agents.owners is the cap
// dund holds it to. The person's /plan spawn says so (Person).
func TestPlanSpawn_ChecksAndNarrowsOnly(t *testing.T) {
	balanced, err := isoprofile.Lookup("balanced")
	if err != nil {
		t.Fatal(err)
	}
	link := &ownerLink{}
	h, ws := harness(t, func(c *Config) { c.Peers = link; c.BoxProfile = balanced })
	tok := h.control.token

	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": "# Plan: x\n\n## 1 [ ] no check\n"}); !strings.Contains(msg, "nothing spawned") {
		t.Fatalf("a bad plan: %q", msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "profile": "open"}); !strings.Contains(msg, "only narrows") {
		t.Fatalf("a looser profile: %q", msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "folder": "nope"}); !strings.Contains(msg, "not a directory") {
		t.Fatalf("a missing folder: %q", msg)
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatalf("refused spawns reached dund: %+v", spawns)
	}

	out, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan})
	if msg != "" || !strings.Contains(out, "site:120000") || !strings.Contains(out, "balanced") {
		t.Fatalf("spawn: %q %q", out, msg)
	}
	sub := filepath.Join(ws, "site")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "folder": "site", "profile": "secure", "model": "m2",
		"budget": "$3.50", "worktree": true}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "budget": "lots"}); !strings.Contains(msg, `--budget "lots"`) {
		t.Fatalf("a bad budget: %q", msg)
	}
	spawns, _ := link.got()
	if len(spawns) != 2 {
		t.Fatalf("spawns: %+v", spawns)
	}
	first, second := spawns[0], spawns[1]
	if first.Folder != ws || first.Person || first.Budget != nil || first.Until != "plan turns 20" ||
		!slices.Equal(first.Args, []string{"--profile", isoprofile.Ref(balanced)}) || first.Text != spawnPlan {
		t.Fatalf("first: %+v", first)
	}
	if second.Folder != sub || !slices.Contains(second.Args, "m2") || !slices.ContainsFunc(second.Args, func(a string) bool { return strings.HasPrefix(a, "secure@") }) ||
		second.Args[len(second.Args)-1] != "--worktree" || second.Budget == nil || *second.Budget != 3.5 {
		t.Fatalf("second: %+v", second)
	}

	// The person's /plan spawn, a path in the workspace.
	if err := os.WriteFile(filepath.Join(ws, "p.md"), []byte(spawnPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := h.PlanSpawnCmd(context.Background(), " p.md --folder=site --budget 0"); err != nil || !strings.Contains(out, "tells you") {
		t.Fatalf("/plan spawn: %q %v", out, err)
	}
	if _, err := h.PlanSpawnCmd(context.Background(), "--folder site"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("no plan: %v", err)
	}
	spawns, _ = link.got()
	if last := spawns[len(spawns)-1]; !last.Person || last.Folder != sub || last.Budget == nil || *last.Budget != 0 {
		t.Fatalf("the person's: %+v", last)
	}
}

// No dund, no spawn.
func TestPlanSpawn_NeedsDund(t *testing.T) {
	h, _ := harness(t)
	if _, msg := ctlCall(t, h, h.control.token, "plan.spawn", map[string]any{"text": spawnPlan}); !strings.Contains(msg, "needs dund") {
		t.Fatalf("%q", msg)
	}
}

// An owner tells its originator, once each: a step blocked on someone (not
// one waiting on another step), then the plan done. A session that was not
// spawned says nothing.
func TestPlanOwner_ReportsBlockedAndDone(t *testing.T) {
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	tok := h.control.token
	if _, err := h.PlanImport(spawnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, tok, "plan.block", map[string]any{"id": "1", "reason": "waits on 2's stub", "blocked_by": "step 2"}); msg != "" {
		t.Fatal(msg)
	}
	if _, reports := link.got(); len(reports) != 0 {
		t.Fatalf("not an owner, yet: %q", reports)
	}

	if err := h.SetPlanOwner("20261216-110000", "dun:110000", ""); err != nil {
		t.Fatal(err)
	}
	if by, name := h.PlanOwnerOf(); by != "20261216-110000" || name != "dun:110000" {
		t.Fatalf("owner of: %q %q", by, name)
	}
	if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.block", map[string]any{"id": "1", "reason": "needs the DNS key", "blocked_by": "you", "ready_when": "the key is in .env"}); msg != "" {
		t.Fatal(msg)
	}
	testwait.Until(t, "the blocked word", 5*time.Second, func() bool { _, r := link.got(); return len(r) == 1 })
	_, reports := link.got()
	if !strings.Contains(reports[0], "step 1 is blocked on the person: Build it — needs the DNS key (ready when: the key is in .env)") ||
		!strings.Contains(reports[0], "ship the site · 0 of 2 steps closed") {
		t.Fatalf("blocked: %q", reports[0])
	}
	// Another change with the step still blocked: not said again.
	if _, msg := ctlCall(t, h, tok, "plan.drop", map[string]any{"id": "2", "reason": "published by hand"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.close", map[string]any{"id": "1", "account": "built"}); msg != "" {
		t.Fatal(msg)
	}
	testwait.Until(t, "the done word", 5*time.Second, func() bool { _, r := link.got(); return len(r) == 2 })
	_, reports = link.got()
	if reports[1] != "[plan] done: ship the site · 2 of 2 steps closed" {
		t.Fatalf("done: %q", reports[1])
	}
	// Kept beside the session: a resumed engine does not say it again.
	b, err := os.ReadFile(planOwnerFile(h.cfg.SessionFile))
	if err != nil || !strings.Contains(string(b), `"done:`) {
		t.Fatalf("sidecar: %s %v", b, err)
	}
	h.PlanOwnerStopped("plan drained (until step 3 of 20)")
	testwait.Never(t, "a stop word after done", 200*time.Millisecond, func() bool { _, r := link.got(); return len(r) > 2 })
}

// A run that stops short (a stall, the turn cap) is said; an interrupt,
// the person's own, is not.
func TestPlanOwner_StoppedShort(t *testing.T) {
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	if _, err := h.PlanImport(spawnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwner("you", "", ""); err != nil {
		t.Fatal(err)
	}
	h.PlanOwnerStopped("interrupted (after until step 2 of 20)")
	h.PlanOwnerStopped("no progress in 2 turns (until step 4 of 20)")
	testwait.Until(t, "the stop word", 5*time.Second, func() bool { _, r := link.got(); return len(r) == 1 })
	_, reports := link.got()
	if reports[0] != "[plan] my run stopped before the plan was done: no progress in 2 turns (until step 4 of 20) · ship the site · 0 of 2 steps closed" {
		t.Fatalf("%q", reports[0])
	}
}

// The plans limit as dund reads it: running at least 1, the budget in
// cents read as USD (tasksvc.ParseBudget reads a flag's).
func TestPlanKnobs(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if r, b := PlanKnobs(nil, env(nil)); r != defaultPlansRunning || b != 2 {
		t.Fatalf("defaults: %d %v", r, b)
	}
	if r, b := PlanKnobs(nil, env(map[string]string{"DUN_PLANS_RUNNING": "0", "DUN_PLANS_BUDGET": "350"})); r != 1 || b != 3.5 {
		t.Fatalf("env: %d %v", r, b)
	}
	file := map[string]dunconfig.NudgeSetting{"plans": {Knobs: map[string]int{"running": 6, "budget": 0}}}
	if r, b := PlanKnobs(file, env(nil)); r != 6 || b != 0 {
		t.Fatalf("file: %d %v", r, b)
	}
}

// A task: /task new and dunctl task create spawn a one-goal plan owned by
// a new session, the task's step named; the owner's system prompt gets
// the owner's section (the MCP instructions' text) once plan-owner lands;
// and the task's step closes only once the person approved, when its
// done-when names no command.
func TestTaskOwner_SpawnPromptAndRatchet(t *testing.T) {
	link := &ownerLink{}
	h, ws := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	tok := h.control.token
	if err := os.WriteFile(filepath.Join(ws, "notes.md"), []byte("Their email is in mail.txt."), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := h.TaskCmd(context.Background(), `new Answer the vendor --done-when "it is sent" --context notes.md --budget 1`)
	if err != nil || !strings.Contains(out, `Created the task "Answer the vendor"`) {
		t.Fatalf("/task new: %q %v", out, err)
	}
	if _, msg := ctlCall(t, h, tok, "task.create", map[string]any{"title": "Second", "context_text": "from stdin"}); msg != "" {
		t.Fatal(msg)
	}
	if _, err := h.TaskCmd(context.Background(), `new`); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("no title: %v", err)
	}
	spawns, _ := link.got()
	if len(spawns) != 2 {
		t.Fatalf("spawns: %+v", spawns)
	}
	first, second := spawns[0], spawns[1]
	if first.Task != tasksvc.TaskStep || !first.Person || first.Budget == nil || *first.Budget != 1 || first.Until != "plan turns 20" ||
		!strings.Contains(first.Text, "# Plan: Answer the vendor") || !strings.Contains(first.Text, "done when: it is sent") || !strings.Contains(first.Text, "mail.txt") {
		t.Fatalf("first: %+v", first)
	}
	if second.Task != tasksvc.TaskStep || second.Person || !strings.Contains(second.Text, "from stdin") {
		t.Fatalf("second: %+v", second)
	}

	// The owner's side: the prompt's section, and the ratchet.
	if strings.Contains(h.system(), "# You own") {
		t.Fatal("not an owner yet")
	}
	if _, err := h.PlanImport(first.Text, "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwner("you", "", tasksvc.TaskStep); err != nil {
		t.Fatal(err)
	}
	want := tasksvc.OwnerPrompt("you", "", tasksvc.TaskStep)
	if !strings.Contains(h.system(), want) {
		t.Fatalf("the owner's section is not in the prompt:\n%s", h.system())
	}
	testwait.Until(t, "the rebuilt prompt", 5*time.Second, func() bool {
		h.turnMu.Lock()
		defer h.turnMu.Unlock()
		return strings.Contains(h.Session.System, want)
	})
	if _, msg := ctlCall(t, h, tok, "plan.close", map[string]any{"id": "1", "account": "sent it"}); !strings.Contains(msg, "the person judges it") {
		t.Fatalf("unapproved close: %q", msg)
	}
	if out := h.PlanAnswerCmd(`{"step":"1","line":"(asked \"done?\"): you approved account.md."}`); !strings.Contains(out, "answered") {
		t.Fatalf("answer: %q", out)
	}
	if _, msg := ctlCall(t, h, tok, "plan.close", map[string]any{"id": "1", "account": "sent it"}); msg != "" {
		t.Fatalf("approved close: %q", msg)
	}
}
