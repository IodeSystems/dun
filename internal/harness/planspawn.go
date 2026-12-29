package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"
)

// Spawned plan owners (docs/sessions.md "Spawned plan owners"; aw4
// i_1ma0rwrba00jpkcfb2j31h). A session, or the person in one, starts a NEW
// session that owns a plan: `dunctl plan spawn <plan.md|->` (the model's)
// or `/plan spawn <plan.md>` (the person's). dund creates it (the peer op
// plan_spawn): the plan is imported as its plan, its stop condition is
// /until plan, and a kickoff message starts its first turn. The owner works
// it as any session works its plan, and closes its steps itself when their
// checks pass (Carl 2026-12-16: no one confirms; docs/decisions.md).
//
// The owner tells its originator when the plan is done, when a step is
// blocked on someone, and when its run stopped short (PlanOwnerLink.Report:
// dund's scheduler delivers it as a "[scheduled … from session …]"
// message, which wakes an originator that is asleep). Each such word goes
// once (planOwnerState.Reported, kept beside the session).
//
// The spawn's limits are dund's (internal/grant; docs/security.md "Who
// enforces a grant"): the engine passes the sandbox and model asked, dund
// clamps them to this session's grant and says what it set. Open plans have no cap: dund runs at most plans.running
// owners at once and queues the rest (dund planslots.go), and pauses a plan
// whose spend reaches its budget (--budget, else plans.budget).

// PlanSpawnRequest is what the engine asks dund for (proto.PlanSpawnReq).
type PlanSpawnRequest struct {
	Text, Folder string
	// Args are the flags that are no grant's (--worktree, --deadline).
	Args  []string
	Until string
	// Sandbox and Model are asked ("" the spawner's): dund clamps the
	// sandbox to this session's grant.
	Sandbox, Model string
	// Budget is the plan's spend budget in USD: nil, dund's plans.budget;
	// 0, none.
	Budget *float64
	// Ticket is dund's on the person's /plan spawn (proto.ControlCmd.Ticket):
	// the spawn is the person's when dund gave it.
	Ticket string
	// Root is its plan's root when it was handed one step (a delegated
	// step: plansvc.DelegatedStep; "" a plan spawned whole).
	Root string
	// A brief's child (agentRunBrief): Brief its task, in place of Text;
	// Provider a saved provider's name; Effort the call's on the scale;
	// Skills the ones it wears; Rules "workspace" loads its folder's
	// rules, "" leaves them out. Step (a step's child, 6d: stepchild.go)
	// is this session's step it works, `<session>#<step>`.
	Brief, Provider, Effort, Rules, Step string
	Skills                               []string
	// Subject (6e; subject.go) is what a discussion or an artifact chat is
	// of, as this session keys it: dund answers with the open child keyed
	// so, or spawns one. Say is a discussion's first message (its Brief is
	// its system prompt's). Find: look it up, start none (ID "" none).
	Subject, Say string
	Find         bool
}

// PlanSpawned is the owner dund started; Note is dund's word on its run
// ("It is queued: 3 spawned sessions are running (plans.running 3)…"; the budget).
type PlanSpawned struct {
	ID, Name, Note string
	// Found: a spawn with a Subject found the open child keyed so; this
	// call started nothing.
	Found bool
}

// PlanOwnerLink is a PeerLink that starts plan owners and carries an
// owner's word to its originator (cmd/dun's peerLink). A link without it
// (no dund) has no spawn.
type PlanOwnerLink interface {
	SpawnOwner(ctx context.Context, req PlanSpawnRequest) (PlanSpawned, error)
	// ReportOwner sends text to whoever spawned this session; to is who
	// that is ("you" for the person: nothing is sent, the session shows it).
	ReportOwner(ctx context.Context, text string) (to string, err error)
}

// PlanSpawnOpts is one spawn: the plan (Text, or Path read here), and
// the owner's folder, model and sandbox; Budget its spend budget
// as written ("$2", "2.50", "0" none; "" dund's default); Worktree: it
// works in a git worktree of its own (--worktree), so another owner in
// its folder does not wait for it. Person: the person typed it (/plan
// spawn); Ticket dund's on that command, sent on with the spawn.
type PlanSpawnOpts struct {
	Text, Path, Folder, Model, Sandbox, Budget, Ticket string
	Worktree, Person                                   bool
	// Root: the plan is a delegated step's (delegateSpawn), its root this
	// step.
	Root string
}

// PlanSpawn starts a session that owns the plan.
func (h *Harness) PlanSpawn(ctx context.Context, o PlanSpawnOpts) (string, error) {
	out, _, err := h.planSpawn(ctx, o)
	return out, err
}

// planSpawn is PlanSpawn, and the owner dund made.
func (h *Harness) planSpawn(ctx context.Context, o PlanSpawnOpts) (string, PlanSpawned, error) {
	if h.noSpawn() {
		return "", PlanSpawned{}, errors.New(h.noSpawnWords("plan owners", "dunctl plan spawn"))
	}
	link, _ := h.cfg.Peers.(PlanOwnerLink)
	if link == nil {
		return "", PlanSpawned{}, errors.New("plan spawn needs dund: this session runs without it, so it cannot start another session")
	}
	ws := h.cfg.Workspace
	text := o.Text
	if text == "" && o.Path != "" {
		p := o.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(ws, p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return "", PlanSpawned{}, fmt.Errorf("plan spawn: %w", err)
		}
		text = string(b)
	}
	if strings.TrimSpace(text) == "" {
		return "", PlanSpawned{}, errors.New("plan spawn: the plan is empty (a file, or - for stdin)")
	}
	g, _, probs := planfile.ParsePreamble(text)
	if len(probs) > 0 {
		return "", PlanSpawned{}, fmt.Errorf("plan spawn: %d problem(s), nothing spawned:\n%w", len(probs), planfile.Problems(probs))
	}
	if len(g.Nodes) == 0 {
		return "", PlanSpawned{}, errors.New("plan spawn: the plan has no steps (\"## <id> [ ] <title>\" starts one)\n" + planfile.Form)
	}
	if o.Sandbox != "" {
		if _, err := sandbox.Lookup(o.Sandbox); err != nil {
			return "", PlanSpawned{}, fmt.Errorf("plan spawn: --sandbox: %w", err)
		}
	}
	folder := strings.TrimSpace(o.Folder)
	switch {
	case folder == "":
		folder = ws
	case !filepath.IsAbs(folder):
		folder = filepath.Join(ws, folder)
	}
	folder = filepath.Clean(folder)
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		return "", PlanSpawned{}, fmt.Errorf("plan spawn: --folder %s is not a directory", folder)
	}
	var args []string
	if o.Worktree {
		args = append(args, "--worktree")
	}
	// The plan's budget (internal/budget): its cost is dund's plan budget
	// (pause and ask), its turns the owner's run's cap, its time the
	// owner's deadline; what it does not name is the default.
	lim, err := plansvc.ParseLimits(o.Budget)
	if err != nil {
		return "", PlanSpawned{}, fmt.Errorf("plan spawn: %w", err)
	}
	var budget *float64
	turns := plansvc.OwnerTurns(len(g.Nodes))
	until := plansvc.OwnerUntil(len(g.Nodes))
	if lim != nil {
		budget = lim.Cost
		if lim.Turns != nil && *lim.Turns > 0 {
			turns = min(*lim.Turns, untilMaxTurns)
			until = fmt.Sprintf("plan turns %d", turns)
		}
		if lim.Wall != nil && *lim.Wall > 0 {
			args = append(args, "--deadline", lim.Wall.String())
		}
	}
	got, err := link.SpawnOwner(ctx, PlanSpawnRequest{Text: text, Folder: folder, Args: args, Sandbox: strings.TrimSpace(o.Sandbox),
		Model: strings.TrimSpace(o.Model), Until: until, Budget: budget, Ticket: o.Ticket, Root: o.Root})
	if err != nil {
		return "", PlanSpawned{}, fmt.Errorf("plan spawn: %w", err)
	}
	goal := g.Goal
	if goal == "" {
		goal = "(no goal line)"
	}
	who := "this session"
	if o.Person {
		who = "you"
	}
	if o.Root != "" {
		return plansvc.CreatedText(got.Name, got.ID, folder, goal, who, got.Note), got, nil
	}
	out := fmt.Sprintf("Spawned session %s (%s) in %s to own the plan %q (%d steps), running /until plan (up to %d turns). "+
		"It closes its own steps as their checks pass, and tells %s when the plan is done, when a step is blocked on someone, or when its run stops short.",
		got.Name, got.ID, folder, goal, len(g.Nodes), turns, who)
	if got.Note != "" {
		out += " " + got.Note
	}
	return out, got, nil
}

// PlanKnobs is the plans limit as dund reads it (dund planslots.go): the
// owners run at once (at least 1) and the default budget in USD (0 none),
// from config.json's nudges and the env.
func PlanKnobs(file map[string]dunconfig.NudgeSetting, getenv func(string) string) (running int, budget float64) {
	d, _ := nudgeDef(nudgePlans)
	st := ResolveNudge(d, NudgeInput{File: file, Getenv: getenv})
	return max(st.Knob("running"), 1), float64(st.Knob("budget")) / 100
}

// AgentsMax is agents.max as dund reads it (dund briefchild.go): one
// session's spawned children running at once (at least 1), from
// config.json's nudges and the env. A session's /limits is its engine's,
// for its in-process children only.
func AgentsMax(file map[string]dunconfig.NudgeSetting, getenv func(string) string) int {
	d, _ := nudgeDef(nudgeAgents)
	return max(ResolveNudge(d, NudgeInput{File: file, Getenv: getenv}).Knob("max"), 1)
}

// DiscussionsMax is agents.discussions as dund reads it (dund subject.go):
// the discussions one session has open at once (at least 1), counted apart
// from agents.max.
func DiscussionsMax(file map[string]dunconfig.NudgeSetting, getenv func(string) string) int {
	d, _ := nudgeDef(nudgeAgents)
	return max(ResolveNudge(d, NudgeInput{File: file, Getenv: getenv}).Knob("discussions"), 1)
}

// dunOwnerAgent is the agent a dun plan owner runs: dun's own. dun acp
// always runs dund beside it, so its owners are dund's (docs/dun-acp.md
// "dun is offered nothing here"); on a gateway the field names one of the
// host's ACP agents instead.
const dunOwnerAgent = "dun"

// delegateAgentErr refuses a delegated step's agent: line when dun's
// engine cannot honour it: dun's owners are dun, so an agent that is not
// dun's own — another ACP agent (a gateway's), or main/sub, which say who
// works a step dun keeps — is refused here with a word for the plan writer
// rather than dropped in silence (the gateway passes it to its owner).
func delegateAgentErr(agent string) error {
	a := strings.TrimSpace(agent)
	if a == "" || strings.EqualFold(a, dunOwnerAgent) {
		return nil
	}
	return fmt.Errorf("delegate: agent %q: dun's owners are dun (dund runs dun beside it), so a delegated step cannot be handed to %q. "+
		"Leave agent: out for dun to own the step, or drop the delegate: line and dun works the step itself (agent: sub hands it to one of its own sub-agents)", a, a)
}

// delegateSpawn starts a session that owns one step of this plan (its
// delegate: line): the step as a plan of its own (plansvc.DelegatedPlan),
// its root the step, spawned as PlanSpawn spawns one. o.For is the step
// here that is to need the owner's root; checked before the owner is made.
func (h *Harness) delegateSpawn(ctx context.Context, o plansvc.DelegateOpts) (string, error) {
	if err := delegateAgentErr(o.Agent); err != nil {
		return "", err
	}
	text, err := plansvc.DelegatedPlan(o.Title, o.DoneWhen, o.Body)
	if err != nil {
		return "", err
	}
	forStep := strings.TrimSpace(o.For)
	if forStep != "" {
		n := h.currentPlan().Get(forStep)
		switch {
		case h.isChild():
			return "", errors.New("delegate: the plan is your parent's; ask it to delegate the step")
		case h.noSpawn():
			return "", errors.New("delegate: " + h.noSpawnWords("plan owners", "the delegate: line"))
		case n == nil:
			return "", fmt.Errorf("delegate: no step %s in this plan", forStep)
		case n.Status == taskgraph.Done || n.Status == taskgraph.Dropped:
			return "", fmt.Errorf("delegate: step %s is %s", forStep, n.Status)
		case h.planRefs() == nil:
			return "", fmt.Errorf("delegate: %w", plansvc.ErrNoRefs)
		}
	}
	out, got, err := h.planSpawn(ctx, PlanSpawnOpts{Text: text, Folder: o.Folder, Model: o.Model, Sandbox: o.Sandbox,
		Budget: o.Budget, Worktree: o.Worktree, Root: plansvc.DelegatedStep})
	if err != nil {
		return "", errors.New(strings.Replace(err.Error(), "plan spawn:", "delegate:", 1))
	}
	if forStep != "" {
		need, err := h.planVerbs().NeedsOn(ctx, forStep, []string{plansvc.DelegatedRef(got.ID)})
		if err != nil {
			return out + fmt.Sprintf(" Step %s does not need it: %v (add %s to its needs: in $DUN_PLAN).", forStep, err, plansvc.DelegatedRef(got.ID)), nil
		}
		out += " " + need
	}
	return out, nil
}

// ── the owner's side ────────────────────────────────────────────────────

// planOwnerState is the owner's sidecar (<session>.owner.json): that
// this session owns its plan, its root, and the words already sent, by
// key. Who spawned it is not here: dund's registry (SpawnedBy) is the one
// spawner record: it addresses the owner's asks (dund planAsk) and
// routes its reports (plan_report). A sidecar
// written before 2026-12-28 has "by" and "by_name": read, ignored, and
// gone at its next write.
type planOwnerState struct {
	// Root is its plan's root when it was handed one step
	// (plansvc.DelegatedStep; "" a plan spawned whole, whose root is
	// plansvc.RootStep's): its close is held to the root rule
	// (plansvc.RootRule). The key stays "task", as sidecars out there have it.
	Root     string   `json:"task,omitempty"`
	Reported []string `json:"reported,omitempty"`
	// Ask: its root is an ask step's (plansvc.AskOwned): it asks the
	// person itself, briefed (docs/asks.md).
	Ask bool `json:"ask,omitempty"`
}

// planOwnerMem is the root's owner state in memory, read on first use.
type planOwnerMem struct {
	mu     sync.Mutex
	loaded bool
	st     *planOwnerState // nil: not a spawned owner
}

func planOwnerFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".owner.json"
}

// ownerLocked is the state, read once; po.mu is held.
func (h *Harness) ownerLocked() *planOwnerState {
	po := &h.owner
	if !po.loaded {
		po.loaded = true
		if h.cfg.SessionFile != "" {
			if b, err := os.ReadFile(planOwnerFile(h.cfg.SessionFile)); err == nil {
				var st planOwnerState
				if json.Unmarshal(b, &st) == nil {
					po.st = &st
				}
			}
		}
	}
	return po.st
}

func (h *Harness) ownerSaveLocked() {
	if h.cfg.SessionFile == "" || h.owner.st == nil {
		return
	}
	b, err := json.MarshalIndent(h.owner.st, "", "  ")
	if err == nil {
		err = fsutil.WriteAtomic(planOwnerFile(h.cfg.SessionFile), b, 0o600)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "dun: plan owner: %v\n", err)
	}
}

// SetPlanOwner records that this session owns its plan, and its plan's
// root when it was handed one step: dund's control plan-owner, sent once
// as it spawns the session. The system prompt gets the owner's section
// then (ownerSection), once: the same control again changes nothing.
func (h *Harness) SetPlanOwner(root string) error { return h.SetPlanOwnerAsk(root, false) }

// SetPlanOwnerAsk is SetPlanOwner, ask true when its plan's root is an ask
// step's (the control's ask: plansvc.OwnerControl.Ask).
func (h *Harness) SetPlanOwnerAsk(root string, ask bool) error {
	r := h.root()
	r.owner.mu.Lock()
	st := r.ownerLocked()
	changed := st == nil || st.Root != root || st.Ask != ask
	if st == nil {
		st = &planOwnerState{}
		r.owner.st = st
	}
	st.Root, st.Ask = root, ask
	r.ownerSaveLocked()
	r.owner.mu.Unlock()
	if changed {
		r.applyTools() // the prompt's owner section (profiles.go system)
	}
	return nil
}

// ownerSection is the system prompt's section for a session that owns a
// plan, whole or one step of another (plansvc.OwnerPrompt: the MCP instructions' text), ""
// for any other. Root only.
func (h *Harness) ownerSection() string {
	if h.isChild() {
		return ""
	}
	h.owner.mu.Lock()
	defer h.owner.mu.Unlock()
	st := h.ownerLocked()
	if st == nil {
		return ""
	}
	return plansvc.OwnerPromptAsk(st.Root, st.Ask)
}

// askOwner is this session's owner state when it owns an ask step (its
// root is the person's decision), nil else. Root only.
func (h *Harness) askOwner() *planOwnerState {
	if h.isChild() {
		return nil
	}
	h.owner.mu.Lock()
	defer h.owner.mu.Unlock()
	st := h.ownerLocked()
	if st == nil || !st.Ask {
		return nil
	}
	c := *st
	return &c
}

// ownerRoot is this session's plan's root when it owns a plan someone
// handed it ("" not an owner, or no one goal step): the step it was handed,
// else plansvc.RootStep of g.
func (h *Harness) ownerRoot(g *taskgraph.Graph) string {
	r := h.root()
	r.owner.mu.Lock()
	st := r.ownerLocked()
	r.owner.mu.Unlock()
	if st == nil {
		return ""
	}
	return plansvc.OwnedRoot(st.Root, g)
}

// ownerWord is one thing to tell the originator, once by key.
type ownerWord struct{ key, text string }

// planOwnerCheck tells the originator what this plan change made news:
// the plan done, or a step newly blocked on someone. Root only; the sends
// run off the caller's goroutine (a plan change holds no lock here, but a
// link waits on dund).
func (h *Harness) planOwnerCheck() {
	if h.isChild() {
		return
	}
	h.owner.mu.Lock()
	st := h.ownerLocked()
	h.owner.mu.Unlock()
	if st == nil {
		return
	}
	h.offCaller(func() {
		defer RecoverSide("plan_owner_check")
		g, err := planStore{h}.View(context.Background())
		if err != nil {
			return
		}
		h.ownerSend(ownerWords(g))
	})
}

// PlanOwnerStopped is the owner's /until run stopping with why: when the
// plan is not done and no step waits on someone (those were said), the
// originator hears that it stopped short. An interrupt is the person's, who
// is here: nothing is sent.
func (h *Harness) PlanOwnerStopped(why string) {
	if h.isChild() || strings.HasPrefix(why, "interrupted") {
		return
	}
	h.owner.mu.Lock()
	st := h.ownerLocked()
	h.owner.mu.Unlock()
	if st == nil {
		return
	}
	g, err := planStore{h}.View(context.Background())
	if err != nil {
		return
	}
	sum := PlanCountsIn(g)
	// A step waiting on another plan's step is not stopped short: the
	// other step's close wakes this session (xneeds.go).
	if sum.Steps == 0 || sum.Closed == sum.Steps || len(blockedOnSomeone(g)) > 0 || waitsOnPlans(&g) {
		return
	}
	h.ownerSend([]ownerWord{{key: "stopped:" + planKeyOf(g), text: fmt.Sprintf(
		"[plan] my run stopped before the plan was done: %s · %s · %s", why, goalOr(g.Goal), sum.Progress())}})
}

// ownerSend sends the words not sent before, each once: marked sent first
// (so two plan changes at once do not both send it), unmarked when the send
// fails (the next change tries again).
func (h *Harness) ownerSend(words []ownerWord) {
	h.owner.mu.Lock()
	st := h.ownerLocked()
	var fresh []ownerWord
	for _, w := range words {
		if st != nil && !slices.Contains(st.Reported, w.key) {
			st.Reported = append(st.Reported, w.key)
			fresh = append(fresh, w)
		}
	}
	if len(fresh) > 0 {
		h.ownerSaveLocked()
	}
	h.owner.mu.Unlock()
	if len(fresh) == 0 {
		return
	}
	link, _ := h.cfg.Peers.(PlanOwnerLink)
	if link == nil {
		return
	}
	h.offCaller(func() {
		defer RecoverSide("plan_owner_report")
		for _, w := range fresh {
			if _, err := link.ReportOwner(context.Background(), w.text); err != nil {
				fmt.Fprintf(os.Stderr, "dun: plan owner: the word to the originator did not go: %v\n", err)
				h.owner.mu.Lock()
				if st := h.ownerLocked(); st != nil {
					st.Reported = slices.DeleteFunc(st.Reported, func(k string) bool { return k == w.key })
					h.ownerSaveLocked()
				}
				h.owner.mu.Unlock()
			}
		}
	})
}

// offCaller runs f off the caller's goroutine, in h.bg (Close waits for
// it); once Close has begun, on the caller's: what f owes is still done.
func (h *Harness) offCaller(f func()) {
	if !h.bg.Go(f) {
		f()
	}
}

// ownerWords is what g says to an originator: done, or each step blocked
// on someone (keyed by the step, its blocker and its reason, so a step
// blocked again for another reason is said again).
func ownerWords(g taskgraph.Graph) []ownerWord {
	sum := PlanCountsIn(g)
	if sum.Steps == 0 {
		return nil
	}
	if sum.Closed == sum.Steps {
		return []ownerWord{{key: "done:" + planKeyOf(g), text: fmt.Sprintf("[plan] done: %s · %s", goalOr(g.Goal), sum.Progress())}}
	}
	var out []ownerWord
	for _, n := range blockedOnSomeone(g) {
		by := planfile.BlockedBy(n)
		who := by
		if by == "" || planfile.OnPerson(by) {
			who = "the person"
		}
		line := fmt.Sprintf("[plan] step %s is blocked on %s: %s — %s", n.ID, who, n.Title, strings.TrimSpace(n.Why))
		if rw := planfile.ReadyWhen(n); rw != "" {
			line += " (ready when: " + rw + ")"
		}
		line += fmt.Sprintf(" · %s · %s", goalOr(g.Goal), sum.Progress())
		out = append(out, ownerWord{key: "blocked:" + n.ID + ":" + by + ":" + n.Why, text: line})
	}
	return out
}

// stepOrChild is a blocker that is plan work, not someone: "step 3",
// "child 2".
var stepOrChild = regexp.MustCompile(`(?i)^\s*(step|child)\s+\S+\s*$`)

// blockedOnSomeone is g's blocked steps that wait on someone: a person
// (you, a name) or anything not another step or a child. A step with no
// blocker waits on the person unless a child owns it (docs/plan-format.md
// "blocked by").
func blockedOnSomeone(g taskgraph.Graph) []*taskgraph.Node {
	var out []*taskgraph.Node
	for _, n := range g.Nodes {
		if n.Status != taskgraph.Blocked || proto.IsAskNode(n.Details) {
			continue
		}
		by := planfile.BlockedBy(n)
		if stepOrChild.MatchString(by) {
			continue
		}
		if _, _, child := planChildNum(n.Owner); by == "" && child {
			continue
		}
		out = append(out, n)
	}
	return out
}

func goalOr(goal string) string {
	if strings.TrimSpace(goal) == "" {
		return "the plan"
	}
	return goal
}

// planKeyOf is g's steps and their states: a done said for one plan is
// not taken for another (an import that replaced it).
func planKeyOf(g taskgraph.Graph) string {
	var b strings.Builder
	b.WriteString(g.Goal + "|")
	for _, n := range g.Nodes {
		b.WriteString(n.ID + ":" + string(n.Status) + ";")
	}
	return b.String()
}

// ── a plan's summary, for dund ─────────────────────────────────────────

// PlanCounts is a plan in a line: its goal, its steps (the fold's ask
// node left out), how many are closed (done or dropped), and the steps
// blocked on the person.
type PlanCounts struct {
	Goal         string
	Steps        int
	Closed       int
	BlockedOnYou []string
	// Low is the open low-priority steps, counted apart: not in Steps
	// (planfile priority.go).
	Low int
}

// Open reports whether the plan has a step not closed.
func (s PlanCounts) Open() bool { return s.Steps > s.Closed }

// Progress is "2 of 5 steps closed".
func (s PlanCounts) Progress() string {
	return fmt.Sprintf("%d of %d steps closed", s.Closed, s.Steps)
}

// PlanCountsIn is g's summary.
func PlanCountsIn(g taskgraph.Graph) PlanCounts {
	s := PlanCounts{Goal: g.Goal}
	for _, n := range g.Nodes {
		if proto.IsAskNode(n.Details) {
			continue
		}
		if planfile.OpenLow(n) {
			s.Low++
			continue
		}
		s.Steps++
		switch n.Status {
		case taskgraph.Done, taskgraph.Dropped:
			s.Closed++
		case taskgraph.Blocked:
			if by := planfile.BlockedBy(n); planfile.OnPerson(by) {
				s.BlockedOnYou = append(s.BlockedOnYou, n.ID)
			}
		}
	}
	return s
}

// PlanCountsOf is a session's plan summary read from its sidecar (dund:
// the open plan owners an originator has); ok false with no plan.
func PlanCountsOf(sessionFile string) (PlanCounts, bool) {
	b, err := os.ReadFile(PlanFile(sessionFile))
	if err != nil {
		return PlanCounts{}, false
	}
	var d planFileData
	if json.Unmarshal(b, &d) != nil {
		return PlanCounts{}, false
	}
	return PlanCountsIn(d.Graph), true
}

// PlanSpawnCmd is the person's `/plan spawn <plan.md> [--folder DIR]
// [--model M] [--sandbox S]`: the originator is the person ("you").
// ticket is dund's on the command (proto.ControlCmd.Ticket).
// --profile is --sandbox's name before 2026-12-17 (deprecated).
func (h *Harness) PlanSpawnCmd(ctx context.Context, args, ticket string) (string, error) {
	o := PlanSpawnOpts{Person: true, Ticket: ticket}
	f := strings.Fields(args)
	for i := 0; i < len(f); i++ {
		name, val, eq := strings.Cut(f[i], "=")
		var dst *string
		switch name {
		case "--worktree":
			o.Worktree = true
			continue
		case "--budget":
			dst = &o.Budget
		case "--folder":
			dst = &o.Folder
		case "--model":
			dst = &o.Model
		case "--sandbox", "--profile": // --profile: deprecated, its name before 2026-12-17
			dst = &o.Sandbox
		default:
			if strings.HasPrefix(f[i], "--") || o.Path != "" {
				return "", errors.New(planSpawnUsage)
			}
			o.Path = f[i]
			continue
		}
		if !eq {
			if i+1 >= len(f) {
				return "", fmt.Errorf("%s needs a value\n%s", name, planSpawnUsage)
			}
			i++
			val = f[i]
		}
		*dst = val
	}
	if o.Path == "" {
		return "", errors.New(planSpawnUsage)
	}
	return h.PlanSpawn(ctx, o)
}

const planSpawnUsage = "usage: /plan spawn <plan.md> [--folder <dir>] [--model <model>] [--sandbox <sandbox>] [--budget <$>] [--worktree]"
