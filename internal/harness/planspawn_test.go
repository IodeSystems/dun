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
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/std/testwait"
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
// session's folder under /until plan; the sandbox and model asked go to
// dund, which clamps them to this session's grant (internal/dund
// grants.go); open plans have no cap. The person's /plan spawn says so
// (Person: dund decides whether to believe it).
func TestPlanSpawn_ChecksAndAsksDund(t *testing.T) {
	parallel(t)
	balanced, err := sandbox.Lookup("balanced")
	if err != nil {
		t.Fatal(err)
	}
	link := &ownerLink{}
	h, ws := harness(t, func(c *Config) { c.Peers = link; c.Sandbox = balanced })
	tok := h.control.token

	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": "# Plan: x\n\n## 1 [ ] no check\n"}); !strings.Contains(msg, "nothing spawned") {
		t.Fatalf("a bad plan: %q", msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "sandbox": "nosuch"}); !strings.Contains(msg, "--sandbox") {
		t.Fatalf("a sandbox that is none: %q", msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "folder": "nope"}); !strings.Contains(msg, "not a directory") {
		t.Fatalf("a missing folder: %q", msg)
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatalf("refused spawns reached dund: %+v", spawns)
	}

	out, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan})
	if msg != "" || !strings.Contains(out, "site:120000") {
		t.Fatalf("spawn: %q %q", out, msg)
	}
	sub := filepath.Join(ws, "site")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "folder": "site", "sandbox": "secure", "model": "m2",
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
	if first.Folder != ws || first.Ticket != "" || first.Budget != nil || first.Until != "plan turns 20" ||
		len(first.Args) != 0 || first.Sandbox != "" || first.Text != spawnPlan {
		t.Fatalf("first: %+v", first)
	}
	if second.Folder != sub || second.Model != "m2" || second.Sandbox != "secure" ||
		!slices.Equal(second.Args, []string{"--worktree"}) || second.Budget == nil || *second.Budget != 3.5 {
		t.Fatalf("second: %+v", second)
	}

	// The person's /plan spawn, a path in the workspace.
	if err := os.WriteFile(filepath.Join(ws, "p.md"), []byte(spawnPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := h.PlanSpawnCmd(context.Background(), " p.md --folder=site --budget 0", "t1"); err != nil || !strings.Contains(out, "tells you") {
		t.Fatalf("/plan spawn: %q %v", out, err)
	}
	if _, err := h.PlanSpawnCmd(context.Background(), "--folder site", "t2"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("no plan: %v", err)
	}
	spawns, _ = link.got()
	if last := spawns[len(spawns)-1]; last.Ticket != "t1" || last.Folder != sub || last.Budget == nil || *last.Budget != 0 {
		t.Fatalf("the person's: %+v", last)
	}
}

// A session dund started with --no-spawn (its grant withholds the spawn
// right) refuses plan spawn and agent run in words; dund refuses too.
func TestPlanSpawn_NoSpawnGrant(t *testing.T) {
	parallel(t)
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoSpawn = true })
	tok := h.control.token
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan}); !strings.Contains(msg, "withheld the spawn right") {
		t.Fatalf("plan spawn: %q", msg)
	}
	if _, err := h.agentRunBrief("do x", stepDispatch{}); err == nil || !strings.Contains(err.Error(), "withheld the spawn right") {
		t.Fatalf("agent run: %v", err)
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatalf("reached dund: %+v", spawns)
	}
}

// A plan's budget in the one budget's words: its cost is dund's (the
// pause and ask), its turns its owner's run's cap, its time its owner's
// deadline; a bare amount is the cost, as before.
func TestPlanSpawn_TheOneBudget(t *testing.T) {
	parallel(t)
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link })
	tok := h.control.token
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "budget": "turns 40 time 2h cost $3"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "budget": "time 30m"}); msg != "" {
		t.Fatal(msg)
	}
	spawns, _ := link.got()
	if len(spawns) != 2 {
		t.Fatalf("spawns %+v", spawns)
	}
	a, b := spawns[0], spawns[1]
	if a.Until != "plan turns 40" || a.Budget == nil || *a.Budget != 3 || !slices.Equal(a.Args[len(a.Args)-2:], []string{"--deadline", "2h0m0s"}) {
		t.Fatalf("full: %+v", a)
	}
	if b.Until != "plan turns 20" || b.Budget != nil || !slices.Contains(b.Args, "30m0s") {
		t.Fatalf("time only: %+v", b)
	}
}

// No dund, no spawn.
func TestPlanSpawn_NeedsDund(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if _, msg := ctlCall(t, h, h.control.token, "plan.spawn", map[string]any{"text": spawnPlan}); !strings.Contains(msg, "needs dund") {
		t.Fatalf("%q", msg)
	}
}

// An owner tells its originator, once each: a step blocked on someone (not
// one waiting on another step), then the plan done. A session that was not
// spawned says nothing.
func TestPlanOwner_ReportsBlockedAndDone(t *testing.T) {
	parallel(t)
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	if _, err := h.PlanImport(spawnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := planDo(t, h, "plan.block", map[string]any{"id": "1", "reason": "waits on 2's stub", "blocked_by": "step 2"}); msg != "" {
		t.Fatal(msg)
	}
	if _, reports := link.got(); len(reports) != 0 {
		t.Fatalf("not an owner, yet: %q", reports)
	}

	if err := h.SetPlanOwner(""); err != nil {
		t.Fatal(err)
	}
	if !h.planOwned() {
		t.Fatal("not an owner")
	}
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := planDo(t, h, "plan.block", map[string]any{"id": "1", "reason": "needs the DNS key", "blocked_by": "you", "ready_when": "the key is in .env", "ask": "The DNS key?"}); msg != "" {
		t.Fatal(msg)
	}
	testwait.Until(t, "the blocked word", 0, func() bool { _, r := link.got(); return len(r) == 1 })
	_, reports := link.got()
	if !strings.Contains(reports[0], "step 1 is blocked on the person: Build it — needs the DNS key (ready when: the key is in .env)") ||
		!strings.Contains(reports[0], "ship the site · 0 of 2 steps closed") {
		t.Fatalf("blocked: %q", reports[0])
	}
	// Another change with the step still blocked: not said again.
	if _, msg := planDo(t, h, "plan.drop", map[string]any{"id": "2", "reason": "published by hand"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "built"}); msg != "" {
		t.Fatal(msg)
	}
	testwait.Until(t, "the done word", 0, func() bool { _, r := link.got(); return len(r) == 2 })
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
	parallel(t)
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	if _, err := h.PlanImport(spawnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwner(""); err != nil {
		t.Fatal(err)
	}
	h.PlanOwnerStopped("interrupted (after until step 2 of 20)")
	h.PlanOwnerStopped("no progress in 2 turns (until step 4 of 20)")
	testwait.Until(t, "the stop word", 0, func() bool { _, r := link.got(); return len(r) == 1 })
	_, reports := link.got()
	if reports[0] != "[plan] my run stopped before the plan was done: no progress in 2 turns (until step 4 of 20) · ship the site · 0 of 2 steps closed" {
		t.Fatalf("%q", reports[0])
	}
}

// The plans limit as dund reads it: running at least 1, the budget in
// cents read as USD (plansvc.ParseBudget reads a flag's).
func TestPlanKnobs(t *testing.T) {
	parallel(t)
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

// A delegated step: delegateSpawn spawns its step as a plan owned by a
// new session, its root the step; the owner's system prompt gets the
// owner's section (the MCP instructions' text) once plan-owner lands; and
// the root closes only once the person approved, when its done-when names
// no command.
func TestDelegatedOwner_SpawnPromptAndRootRule(t *testing.T) {
	parallel(t)
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	tok := h.control.token
	out, err := h.delegateSpawn(context.Background(), plansvc.DelegateOpts{Title: "Answer the vendor", DoneWhen: "it is sent",
		Body: "Their email is in mail.txt.", Budget: "1"})
	if err != nil || !strings.Contains(out, `Spawned "Answer the vendor"`) {
		t.Fatalf("delegate: %q %v", out, err)
	}
	if _, err := h.delegateSpawn(context.Background(), plansvc.DelegateOpts{}); err == nil {
		t.Fatal("no title")
	}
	if _, err := h.delegateSpawn(context.Background(), plansvc.DelegateOpts{Title: "x", For: "9"}); err == nil || !strings.Contains(err.Error(), "no step 9") {
		t.Fatalf("for a step not there: %v", err)
	}
	spawns, _ := link.got()
	if len(spawns) != 1 {
		t.Fatalf("spawns: %+v", spawns)
	}
	first := spawns[0]
	if first.Root != plansvc.DelegatedStep || first.Ticket != "" || first.Budget == nil || *first.Budget != 1 || first.Until != "plan turns 20" ||
		!strings.Contains(first.Text, "# Plan: Answer the vendor") || !strings.Contains(first.Text, "done when: it is sent") || !strings.Contains(first.Text, "mail.txt") {
		t.Fatalf("first: %+v", first)
	}
	if _, msg := ctlCall(t, h, tok, "task.create", map[string]any{"title": "Second"}); msg == "" {
		t.Fatal("task.create is gone")
	}

	// The owner's side: the prompt's section, and the root rule.
	if strings.Contains(h.system(), "# You own") {
		t.Fatal("not an owner yet")
	}
	if _, err := h.PlanImport(first.Text, "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwner(plansvc.DelegatedStep); err != nil {
		t.Fatal(err)
	}
	want := plansvc.OwnerPrompt(plansvc.DelegatedStep)
	if !strings.Contains(h.system(), want) {
		t.Fatalf("the owner's section is not in the prompt:\n%s", h.system())
	}
	testwait.Until(t, "the rebuilt prompt", 0, func() bool {
		h.turnMu.Lock()
		defer h.turnMu.Unlock()
		return strings.Contains(h.Session.System, want)
	})
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "sent it"}); !strings.Contains(msg, "the person judges it") {
		t.Fatalf("unapproved close: %q", msg)
	}
	if out := h.PlanAnswerCmd(`{"step":"1","line":"(asked \"done?\"): you approved account.md."}`); !strings.Contains(out, "answered") {
		t.Fatalf("answer: %q", out)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "sent it"}); msg != "" {
		t.Fatalf("approved close: %q", msg)
	}
}

// A delegated step's agent: line names its owner's agent, and dun's owners
// are dun (dund runs dun beside it, docs/dun-acp.md): an agent dun cannot
// run — another ACP agent (a gateway's), or main/sub, which say who works a
// step dun keeps — is refused with a word, before an owner is made, and the
// plan writer hears it. None named, or dun's own, spawns as usual.
func Test_DelegatedAgentRefusedFromDund(t *testing.T) {
	parallel(t)
	link := &refsLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	const plan = "# Plan: Hand it off\n\n" +
		"## 1 [ ] Codex's step\ndelegate: spawn\nagent: codex\ndone when: `true`\n\n" +
		"## 2 [ ] Sub's step\ndelegate: spawn\nagent: sub\ndone when: `true`\n\n" +
		"## 3 [ ] Dun's step\ndelegate: spawn\nagent: dun\ndone when: `true`\n\n" +
		"## 4 [ ] No agent\ndelegate: spawn\ndone when: `true`\n\n" +
		"## 5 [ ] Main's step\ndelegate: spawn\nagent: main\ndone when: `true`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}

	// The engine's own route: the step's agent: line goes with it, and a
	// dun-ownerless one is refused, not dropped.
	for _, tc := range []struct{ id, want string }{
		{"1", `agent "codex"`},
		{"2", `agent "sub"`},
		{"5", `agent "main"`},
	} {
		if _, err := h.delegateStep(tc.id); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("step %s: %v", tc.id, err)
		}
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatalf("a refused delegation spawned an owner: %+v", spawns)
	}
	if n := h.currentPlan().Get("2"); planfile.Delegate(n) != "spawn" || planfile.DelegateAgent(n) != "sub" {
		t.Fatalf("a refused delegation moved the step: delegate %q, agent %q", planfile.Delegate(n), planfile.DelegateAgent(n))
	}
	for _, id := range []string{"3", "4"} {
		out, err := h.delegateStep(id)
		if err != nil || !strings.Contains(out, "Spawned") {
			t.Fatalf("step %s: %q %v", id, out, err)
		}
	}
	if spawns, _ := link.got(); len(spawns) != 2 {
		t.Fatalf("spawns: %+v", spawns)
	}

	// The plan writer's word: an agent: line written onto a step's
	// delegate: spawn in the file is refused to the writer, as the engine's
	// own route is.
	w, _ := harness(t, func(c *Config) { c.Peers = &refsLink{}; c.NoPlanAdvance = true })
	const own = "# Plan: Hand it off\n\n## 1 [ ] Sum it up\ndone when: `true`\n"
	if _, err := w.PlanImport(own, "", false); err != nil {
		t.Fatal(err)
	}
	written := "# Plan: Hand it off\n\n## 1 [ ] Sum it up\ndelegate: spawn\nagent: sub\ndone when: `true`\n"
	if err := w.planWrite(written); err != nil {
		t.Fatal(err)
	}
	note := w.takeMoveNote()
	if !strings.Contains(note, "[plan] step 1 was not delegated:") || !strings.Contains(note, `agent "sub"`) {
		t.Fatalf("the writer's word: %q", note)
	}
	if n := w.currentPlan().Get("1"); planfile.Delegate(n) != "spawn" {
		t.Fatalf("the step keeps its line to fix: %q", planfile.Delegate(n))
	}
}

// A plan spawned whole: the root rule holds its goal step (the one no
// other step needs), not the steps under it; a session that owns no
// handed-over plan closes any step on its own account.
func TestSpawnedOwner_RootRuleAtTheGoalStepOnly(t *testing.T) {
	parallel(t)
	const text = "# Plan: Ship\n\n## 1 [ ] Build\ndone when: it builds\n\n## 2 [ ] Ship it\nneeds: 1\ndone when: the person is happy\n"
	h, _ := harness(t, func(c *Config) { c.Peers = &ownerLink{}; c.NoPlanAdvance = true })
	if _, err := h.PlanImport(text, "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwner(""); err != nil {
		t.Fatal(err)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "built"}); msg != "" {
		t.Fatalf("a deeper step: %q", msg)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "2", "account": "shipped"}); !strings.Contains(msg, "the person judges it") {
		t.Fatalf("the root: %q", msg)
	}

	mine, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := mine.PlanImport(text, "", false); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1", "2"} {
		if _, msg := planDo(t, mine, "plan.close", map[string]any{"id": id, "account": "done"}); msg != "" {
			t.Fatalf("not an owner, step %s: %q", id, msg)
		}
	}
}
