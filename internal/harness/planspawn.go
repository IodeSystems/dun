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
	"github.com/iodesystems/dun/internal/isoprofile"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/tasksvc"
	"github.com/iodesystems/dun/internal/textfmt"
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
// The spawn is the spawner's: the owner runs at the spawner's isolation
// profile or a stricter one, never a looser one (a model action can only
// narrow; the person widens a session through the gateway's confirmation,
// not here). Open plans have no cap: dund runs at most plans.running
// owners at once and queues the rest (dund planslots.go), and pauses a plan
// whose spend reaches its budget (--budget, else plans.budget).

// PlanSpawnRequest is what the engine asks dund for (proto.PlanSpawnReq).
type PlanSpawnRequest struct {
	Text, Folder string
	Args         []string
	Until        string
	// Budget is the plan's spend budget in USD: nil, dund's plans.budget;
	// 0, none.
	Budget *float64
	Person bool
	// Task is the task's step when the owner owns a task (TaskCreate).
	Task string
}

// PlanSpawned is the owner dund started; Note is dund's word on its run
// ("queued: 3 plan owners are running (plans.running 3)"; the budget).
type PlanSpawned struct {
	ID, Name, Note string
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
// the owner's folder, model and isolation profile; Budget its spend budget
// as written ("$2", "2.50", "0" none; "" dund's default); Worktree: it
// works in a git worktree of its own (--worktree), so another owner in
// its folder does not wait for it. Person: the person typed it (/plan
// spawn).
type PlanSpawnOpts struct {
	Text, Path, Folder, Model, Profile, Budget string
	Worktree, Person                           bool
	// Task: the plan is a task's (TaskCreate), its step this one.
	Task string
}

// PlanSpawn starts a session that owns the plan.
func (h *Harness) PlanSpawn(ctx context.Context, o PlanSpawnOpts) (string, error) {
	out, _, err := h.planSpawn(ctx, o)
	return out, err
}

// planSpawn is PlanSpawn, and the owner dund made.
func (h *Harness) planSpawn(ctx context.Context, o PlanSpawnOpts) (string, PlanSpawned, error) {
	if h.isChild() {
		return "", PlanSpawned{}, errors.New("a sub-agent does not spawn plan owners: propose it in your result; your parent runs dunctl plan spawn")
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
	box, err := spawnBox(h.cfg.BoxProfile, o.Profile)
	if err != nil {
		return "", PlanSpawned{}, err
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
	if m := strings.TrimSpace(o.Model); m != "" {
		args = append(args, "--model", m)
	}
	if !isoprofile.IsNone(box) {
		args = append(args, "--profile", isoprofile.Ref(box))
	}
	if o.Worktree {
		args = append(args, "--worktree")
	}
	budget, err := tasksvc.ParseBudget(o.Budget)
	if err != nil {
		return "", PlanSpawned{}, fmt.Errorf("plan spawn: %w", err)
	}
	turns := tasksvc.OwnerTurns(len(g.Nodes))
	got, err := link.SpawnOwner(ctx, PlanSpawnRequest{Text: text, Folder: folder, Args: args,
		Until: tasksvc.OwnerUntil(len(g.Nodes)), Budget: budget, Person: o.Person, Task: o.Task})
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
	if o.Task != "" {
		return tasksvc.CreatedText(got.Name, got.ID, folder, goal, who, got.Note), got, nil
	}
	out := fmt.Sprintf("Spawned session %s (%s) in %s to own the plan %q (%d steps), isolation profile %s, running /until plan (up to %d turns). "+
		"It closes its own steps as their checks pass, and tells %s when the plan is done, when a step is blocked on someone, or when its run stops short.",
		got.Name, got.ID, folder, goal, len(g.Nodes), isoprofile.Name(box), turns, who)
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

// TaskCreateOpts is one task create: the task and its owner's options
// (tasksvc.CreateOpts), the context's file (read here, relative to the
// workspace; its text goes into the step's body), and Person: the person
// typed it (/task new).
type TaskCreateOpts struct {
	tasksvc.CreateOpts
	ContextPath string
	Person      bool
}

// TaskCreate starts a session that owns a task: a one-goal plan
// (tasksvc.TaskPlan) spawned as PlanSpawn spawns one, its step the task.
func (h *Harness) TaskCreate(ctx context.Context, o TaskCreateOpts) (string, error) {
	if p := strings.TrimSpace(o.ContextPath); p != "" && p != "-" {
		if !filepath.IsAbs(p) {
			p = filepath.Join(h.cfg.Workspace, p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("task create: --context: %w", err)
		}
		o.Context = string(b)
	}
	text, err := tasksvc.TaskPlan(o.TaskSpec)
	if err != nil {
		return "", err
	}
	// --for N: step N of this plan is to need the task's step; checked
	// before the task is made.
	forStep := strings.TrimSpace(o.For)
	if forStep != "" {
		n := h.currentPlan().Get(forStep)
		switch {
		case h.isChild():
			return "", errors.New("task create --for: the plan is your parent's; ask it to create the task")
		case n == nil:
			return "", fmt.Errorf("task create --for %s: no step %s in this plan", forStep, forStep)
		case n.Status == taskgraph.Done || n.Status == taskgraph.Dropped:
			return "", fmt.Errorf("task create --for %s: step %s is %s", forStep, forStep, n.Status)
		case h.planRefs() == nil:
			return "", fmt.Errorf("task create --for: %w", plansvc.ErrNoRefs)
		}
	}
	out, got, err := h.planSpawn(ctx, PlanSpawnOpts{Text: text, Folder: o.Folder, Model: o.Model, Profile: o.Profile,
		Budget: o.Budget, Worktree: o.Worktree, Person: o.Person, Task: tasksvc.TaskStep})
	if err != nil {
		return "", errors.New(strings.Replace(err.Error(), "plan spawn:", "task create:", 1))
	}
	if forStep != "" {
		need, err := h.planVerbs().NeedsOn(ctx, forStep, []string{tasksvc.TaskRef(got.ID)})
		if err != nil {
			return out + fmt.Sprintf(" Step %s does not need it: %v (dunctl plan needs %s --on %s).", forStep, err, forStep, tasksvc.TaskRef(got.ID)), nil
		}
		out += " " + need
	}
	return out, nil
}

// TaskCmd is the person's `/task new "<title>" [--done-when …] [--context
// <file>] [--folder <dir>] [--model <m>] [--budget <$>] [--profile <p>]
// [--worktree]`: the originator is the person ("you").
func (h *Harness) TaskCmd(ctx context.Context, args string) (string, error) {
	words, err := textfmt.SplitWords(args)
	if err != nil {
		return "", fmt.Errorf("%v\n%s", err, tasksvc.TaskUsage)
	}
	o, ctxFile, err := tasksvc.ParseTaskNew(words)
	if err != nil {
		return "", err
	}
	return h.TaskCreate(ctx, TaskCreateOpts{CreateOpts: o, ContextPath: ctxFile, Person: true})
}

// spawnBox is the owner's isolation profile: the spawner's, or asked when
// that is stricter. A looser one is refused: spawning is never a way to
// widen what a session may do.
func spawnBox(spawner isoprofile.Stamp, asked string) (isoprofile.Stamp, error) {
	if strings.TrimSpace(asked) == "" {
		return spawner, nil
	}
	s, err := isoprofile.Lookup(asked)
	if err != nil {
		return spawner, fmt.Errorf("plan spawn: --profile: %w", err)
	}
	if isoprofile.Loosens(spawner, s) {
		return spawner, fmt.Errorf("plan spawn: isolation profile %s refused: this session runs at %s, and a plan owner only narrows it (%s would widen %s). "+
			"Leave --profile out to run it at %s; only the person widens a session's profile",
			isoprofile.Name(s), isoprofile.Name(spawner), isoprofile.Name(s), widensWords(isoprofile.Widens(spawner, s)), isoprofile.Name(spawner))
	}
	return s, nil
}

// ── the owner's side ────────────────────────────────────────────────────

// planOwnerState is the owner's sidecar (<session>.owner.json): who
// spawned it, and the words already sent, by key.
type planOwnerState struct {
	By     string `json:"by"`
	ByName string `json:"by_name,omitempty"`
	// Task is the task's step when it owns a task (tasksvc.TaskStep): its
	// close is held to the task's ratchet (tasksvc.Ratchet).
	Task     string   `json:"task,omitempty"`
	Reported []string `json:"reported,omitempty"`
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
				if json.Unmarshal(b, &st) == nil && st.By != "" {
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

// SetPlanOwner records that this session owns its plan for by (a session
// id, or proto.PlanOwnerOf for the person), named byName, and the task's
// step when it owns a task: dund's control plan-owner, sent once as it
// spawns the session. The system prompt gets the owner's section then
// (ownerSection), once: the same control again changes nothing.
func (h *Harness) SetPlanOwner(by, byName, task string) error {
	by = strings.TrimSpace(by)
	if by == "" {
		return errors.New("plan-owner: no originator")
	}
	r := h.root()
	r.owner.mu.Lock()
	st := r.ownerLocked()
	changed := st == nil || st.By != by || st.ByName != byName || st.Task != task
	if st == nil || st.By != by {
		st = &planOwnerState{By: by}
		r.owner.st = st
	}
	st.ByName, st.Task = byName, task
	r.ownerSaveLocked()
	r.owner.mu.Unlock()
	if changed {
		r.applyTools() // the prompt's owner section (profiles.go system)
	}
	return nil
}

// ownerSection is the system prompt's section for a session that owns a
// plan or a task (tasksvc.OwnerPrompt: the MCP instructions' text), ""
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
	return tasksvc.OwnerPrompt(st.By, st.ByName, st.Task)
}

// ownerTask is the task's step when this session owns a task ("" none).
func (h *Harness) ownerTask() string {
	r := h.root()
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	if st := r.ownerLocked(); st != nil {
		return st.Task
	}
	return ""
}

// PlanOwnerOf is who spawned this session to own its plan ("" none), and
// that one's name.
func (h *Harness) PlanOwnerOf() (by, name string) {
	r := h.root()
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	if st := r.ownerLocked(); st != nil {
		return st.By, st.ByName
	}
	return "", ""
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
	go func() {
		defer RecoverSide("plan_owner_check")
		g, err := planStore{h}.View(context.Background())
		if err != nil {
			return
		}
		h.ownerSend(ownerWords(g))
	}()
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
	go func() {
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
	}()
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
// [--model M] [--profile P]`: the originator is the person ("you").
func (h *Harness) PlanSpawnCmd(ctx context.Context, args string) (string, error) {
	o := PlanSpawnOpts{Person: true}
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
		case "--profile":
			dst = &o.Profile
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

const planSpawnUsage = "usage: /plan spawn <plan.md> [--folder <dir>] [--model <model>] [--profile <isolation profile>] [--budget <$>] [--worktree]"
