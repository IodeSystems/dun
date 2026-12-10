package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/leanplan"
)

// Conductor mode and the step sub-agents' measures (docs/plan-format.md,
// docs/lean.md "Conductor"; Carl 2026-11-28: "an outside planner writes a
// plan; dun executes it", and fixed seed plans to tune sub-agent runs by).
//
// Every step a child works is recorded (stepStat): each run's tokens,
// rounds, reads and rereads, its report, the files it changed and the
// deviations it reported; the parent's own steps get the parent's tokens
// while they are its. The result file (leanimport.go) and the plan_step
// events are made from it.
//
// With conduct on (--conduct, DUN_CONDUCT=1), dun gives every ready step to
// a sub-agent, at most ConductMax at once, and the main session does not
// work steps. A child's run ends in a join, ordered stages (joinStages):
// merge, conformance (done when's command, files within the step's scope,
// provides present), deviations (recorded, and noted on every dependent
// step's body). The main session reads the join with the report and closes
// the step or reopens it (dunctl plan reopen N --reason): a reopen sends it
// back to a new sub-agent with the reason and the previous report, at most
// leanMaxReopens times; then the step is blocked and the main session
// decides. When every step is closed it does the final verification.
//
// Isolation per dispatch (stepDispatch.iso): shared (the parent's tree, the
// only one built), worktree and copy. Phase 2 fills in joinMerge for the
// two others (merge the child's tree back, a conflict sent back as a
// reopen); until then they are refused at start (ConductSettings). In a
// shared tree more than one child runs at once only on steps whose files:
// (write sets) do not overlap (leanOverlapping, agentlimits.go).

// The context modes of a step's sub-agent (DUN_SUB_CONTEXT).
const (
	SubContextStep  = "step"             // the step's section only
	SubContextNotes = "step+notes"       // and the plan's notes and its needs' risks
	SubContextFiles = "step+notes+files" // and the files earlier steps changed, with their hashes now
)

// The isolations a dispatch takes (DUN_CONDUCT_ISOLATION).
const (
	ConductShared   = "shared"   // the parent's tree: children at once only on disjoint files:
	ConductWorktree = "worktree" // a git worktree per step (subisolation.go); phase 2
	ConductCopy     = "copy"     // a snapshot dir, for a workspace not in git; phase 2
)

// leanMaxReopens is how often a step is sent back before it is blocked.
const leanMaxReopens = 2

// The kinds of a PlanStepNote.
const (
	stepDispatched = "dispatch"
	stepDone       = "done"
	stepJoined     = "join"
	stepReopened   = "reopen"
	stepBlocked    = "block"
	stepFinished   = "finish"
)

// ParseSubContext reads DUN_SUB_CONTEXT ("" is step+notes).
func ParseSubContext(v string) (string, error) {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "":
		return SubContextNotes, nil
	case SubContextStep, SubContextNotes, SubContextFiles:
		return v, nil
	}
	return "", fmt.Errorf("DUN_SUB_CONTEXT %q: want %s, %s or %s", v, SubContextStep, SubContextNotes, SubContextFiles)
}

// ConductSettings checks conduct's concurrency and isolation as cmd/dun
// resolved them (max 0: the registry's; iso "": shared): the isolation as
// it is kept, or why it is refused.
func ConductSettings(max int, iso string) (string, error) {
	switch iso = strings.ToLower(strings.TrimSpace(iso)); iso {
	case "":
		iso = ConductShared
	case ConductShared:
	case ConductWorktree, ConductCopy:
		return "", fmt.Errorf("conduct isolation %q is not built yet (merging a child's tree back is phase 2): use %s", iso, ConductShared)
	default:
		return "", fmt.Errorf("conduct isolation %q: want %s, %s or %s", iso, ConductShared, ConductWorktree, ConductCopy)
	}
	// max > 1 in a shared tree: steps run at once only when their files:
	// do not overlap (leanConductNext); others wait (Carl 2026-11-28).
	_ = max
	return iso, nil
}

// StepTokens is a run's tokens: In the prompt tokens the provider
// processed (not from its cache), Cached those it served from its cache,
// Out those generated.
type StepTokens struct {
	In     int `json:"in"`
	Cached int `json:"cached"`
	Out    int `json:"out"`
}

func (a StepTokens) add(b StepTokens) StepTokens {
	return StepTokens{In: a.In + b.In, Cached: a.Cached + b.Cached, Out: a.Out + b.Out}
}

func tokensOf(u agent.TokenUsage) StepTokens {
	return StepTokens{In: u.Processed, Cached: u.Cached, Out: u.Generated}
}

// StepCost is what a run's responses cost, as the gateway reported them
// (llm.Usage.Cost, the same figure the spend meter sums). Amount is nil
// when no response of the run reported a cost: unknown, never $0. Rounds is
// how many responses did, against the run's own rounds (fewer: partial).
// Currency is the reported one ("USD", "USD estimate"); "mixed" with a nil
// Amount when a run saw two currencies.
type StepCost struct {
	Amount   *float64
	Currency string
	Rounds   int
}

// StepWho is what a child ran on: its model, provider, the tier that picked
// the model ("" none did) and the effort its requests send.
type StepWho struct {
	Model, Provider, Tier, Effort string
}

// PlanStepNote is a step's sub-agent work moving (proto.PlanStep).
type PlanStepNote struct {
	Kind, Step               string
	Child, Attempt           int
	Context, Isolation       string
	Who                      StepWho
	Cost                     StepCost
	Conduct                  bool
	Tokens                   StepTokens
	Rounds, Reads, Rereads   int
	Command                  string
	Exit                     *int
	Output                   string
	OK                       *bool
	Problems                 []string
	FilesChanged, Deviations []string
	Reason                   string
}

// stepRun is one child's run on a step.
type stepRun struct {
	Child     int        `json:"child"`
	Attempt   int        `json:"attempt"`
	Context   string     `json:"context"`
	Isolation string     `json:"isolation"`
	Tokens    StepTokens `json:"tokens"`
	Rounds    int        `json:"rounds"`
	Reads     int        `json:"reads"`
	Rereads   int        `json:"rereads"`
	// What it ran on, set at dispatch (a resumed child: at its end).
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	Tier     string `json:"tier,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// Cost is the sum of the costs its responses reported, in CostCurrency;
	// absent: none reported (unknown, not free). CostRounds is how many
	// responses reported one, against Rounds.
	Cost         *float64 `json:"cost,omitempty"`
	CostCurrency string   `json:"cost_currency,omitempty"`
	CostRounds   int      `json:"cost_rounds,omitempty"`
	// Report is the saved report's path; Summary its first line.
	Report       string   `json:"report,omitempty"`
	Summary      string   `json:"summary,omitempty"`
	FilesChanged []string `json:"files_changed,omitempty"`
	Deviations   []string `json:"deviations,omitempty"`
	// CheckExit and CheckOK are done when's check at this run's join (nil:
	// no command, or no join yet).
	CheckExit  *int      `json:"check_exit,omitempty"`
	CheckOK    *bool     `json:"check_ok,omitempty"`
	Started    time.Time `json:"started"`
	Ended      time.Time `json:"ended,omitzero"`
	reportText string
}

// stepCheck is a join's check of done when.
type stepCheck struct {
	Command  string    `json:"command,omitempty"`
	Exit     *int      `json:"exit,omitempty"`
	Output   string    `json:"output,omitempty"`
	OK       bool      `json:"ok"`
	Problems []string  `json:"problems,omitempty"`
	At       time.Time `json:"at"`
}

// stepStat is everything recorded of one step.
type stepStat struct {
	runs    []*stepRun
	reopens []string
	check   *stepCheck
	// main is the parent's own tokens and rounds while the step was its.
	main       StepTokens
	mainRounds int
	// closedMain: the main session closed it (dunctl plan close). sincePrev
	// is the root's tokens and rounds since the previous close, or the import.
	closedMain      bool
	sincePrev       StepTokens
	sincePrevRounds int
	// pending is a reopen waiting for its dispatch.
	pending *stepDispatch
	// crossed are other steps' children's writes into this step's files
	// while its child ran (leanCrossWrite): its run's deviations at its end.
	crossed []string
}

// stepDispatch is how a step is given to a child: its attempt, the
// isolation, and for a reopen the reason and the previous report.
type stepDispatch struct {
	attempt      int
	iso          string
	reason, prev string
	// tier, model, effort are a call's own choice (dunctl agent run
	// --tier, --model, --effort; leantier.go): above the step's effort.
	tier, model, effort string
}

// leanTrack is a lean child's reads and writes, for its run's measures and
// its report's files.
type leanTrack struct {
	mu     sync.Mutex
	usage  agent.TokenUsage
	rounds int
	// cost sums the reported response costs by currency; costRounds counts
	// the responses that reported one.
	cost       map[string]float64
	costRounds int
	reads      int
	rereads    int
	seen       map[string]bool
	// told are the files its brief listed with their hash (step+notes+files):
	// reading one still at that hash is a reread.
	told    map[string]string
	written []string
}

func (t *leanTrack) noteUsage(u agent.TokenUsage) {
	t.mu.Lock()
	t.usage = u
	t.rounds++
	t.mu.Unlock()
}

// noteCost adds one response's reported cost; one with none is left out
// (not reported is never $0).
func (t *leanTrack) noteCost(u llm.Usage) {
	if !u.Cost.Reported {
		return
	}
	t.mu.Lock()
	if t.cost == nil {
		t.cost = map[string]float64{}
	}
	t.cost[u.Cost.Currency] += u.Cost.Amount
	t.costRounds++
	t.mu.Unlock()
}

// stepCost is the run's cost so far. Callers hold t.mu.
func (t *leanTrack) stepCost() StepCost {
	c := StepCost{Rounds: t.costRounds}
	switch len(t.cost) {
	case 0:
	case 1:
		for cur, v := range t.cost {
			v := v
			c.Amount, c.Currency = &v, cur
		}
	default:
		c.Currency = "mixed"
	}
	return c
}

// setCost keeps c on the run.
func (r *stepRun) setCost(c StepCost) {
	r.Cost, r.CostCurrency, r.CostRounds = c.Amount, c.Currency, c.Rounds
}

// who is what the child runs on; an empty model or provider is the
// session's, named from its endpoint.
func (s *subAgent) who() StepWho {
	w := StepWho{Model: s.model, Provider: s.provider, Tier: s.tier, Effort: s.effective}
	if w.Effort == "" {
		w.Effort = s.effort
	}
	if p := s.parent; p != nil {
		if w.Model == "" {
			w.Model = p.cfg.Endpoint.Model
		}
		if w.Provider == "" {
			w.Provider = p.cfg.Provider
		}
	}
	return w
}

func (r *stepRun) setWho(w StepWho) {
	r.Model, r.Provider, r.Tier, r.Effort = w.Model, w.Provider, w.Tier, w.Effort
}

func (t *leanTrack) noteRead(abs string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.reads++
	if t.seen[abs] {
		t.rereads++
		return
	}
	if t.seen == nil {
		t.seen = map[string]bool{}
	}
	t.seen[abs] = true
	if h, ok := t.told[abs]; ok && h == fileHash(abs) {
		t.rereads++
	}
}

func (t *leanTrack) noteWrite(abs string) {
	t.mu.Lock()
	if !slices.Contains(t.written, abs) {
		t.written = append(t.written, abs)
	}
	t.mu.Unlock()
}

// fileHash is the first 12 hex of a file's sha256; "" when it cannot be read.
func fileHash(abs string) string {
	b, err := os.ReadFile(abs)
	if err != nil {
		return ""
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])[:12]
}

// leanConductOn: conduct is on for this (root) harness.
func (h *Harness) leanConductOn() bool {
	if h.parent != nil {
		return false
	}
	return h.cfg.Conduct || h.nudgeOn(nudgeConduct)
}

// leanConductMax is how many children conduct runs at once: conduct.max,
// clamped to agents.max (agentlimits.go).
func (h *Harness) leanConductMax() int {
	n := h.cfg.ConductMax
	if n <= 0 {
		n = max(h.nudgeKnob(nudgeConduct, "max"), 1)
	}
	return min(n, h.agentsMax())
}

func (h *Harness) leanConductIso() string { return orStr(h.cfg.ConductIso, ConductShared) }

func (h *Harness) leanSubContext() string {
	if c, err := ParseSubContext(h.cfg.SubContext); err == nil {
		return c
	}
	return SubContextNotes
}

// leanStat is step id's record, made on first use. Caller holds lean.mu.
func (r *Harness) leanStat(id string) *stepStat {
	if r.lean.stats == nil {
		r.lean.stats = map[string]*stepStat{}
	}
	s := r.lean.stats[id]
	if s == nil {
		s = &stepStat{}
		r.lean.stats[id] = s
	}
	return s
}

// leanPending: step id waits for a reopen's dispatch (not the parent's).
func (r *Harness) leanPending(id string) bool {
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	s := r.lean.stats[id]
	return s != nil && s.pending != nil
}

// leanStepNote is the plan_step event.
func (r *Harness) leanStepNote(n PlanStepNote) {
	n.Conduct = r.leanConductOn()
	if f := r.cfg.OnPlanStep; f != nil {
		f(n)
	}
}

// leanNoteRound counts the root's round toward the parent's own step.
func (h *Harness) leanNoteRound(u agent.TokenUsage) {
	if h.parent != nil {
		return
	}
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	d := tokensOf(u)
	last := tokensOf(h.lean.rootUsage)
	h.lean.rootUsage = u
	h.lean.rootRounds++
	if h.lean.mine == "" {
		return
	}
	s := h.leanStat(h.lean.mine)
	s.main = s.main.add(StepTokens{In: d.In - last.In, Cached: d.Cached - last.Cached, Out: d.Out - last.Out})
	s.mainRounds++
}

// leanMarkClosed records that the main session closed step id: its since_prev
// is what the root spent since the previous close (or the import), and the
// mark moves on.
func (h *Harness) leanMarkClosed(id string) {
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	now := tokensOf(h.lean.rootUsage)
	s := h.leanStat(id)
	s.closedMain = true
	s.sincePrev = StepTokens{In: now.In - h.lean.closeMark.In, Cached: now.Cached - h.lean.closeMark.Cached, Out: now.Out - h.lean.closeMark.Out}
	s.sincePrevRounds = h.lean.rootRounds - h.lean.closeRounds
	h.lean.closeMark, h.lean.closeRounds = now, h.lean.rootRounds
}

// withLeanTrack counts a child's reads and writes (leanTrack), and notes
// every session's in the root's touched set (ragboost.go).
func withLeanTrack(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		out, err := inner(ctx, tc)
		sa := h.self
		if err != nil || byHand(ctx) || strings.HasPrefix(out.Text, "ERROR") {
			return out, err
		}
		name := tc.Function.Name
		if name != "file_read" && name != leanRead && name != leanWrite {
			return out, err
		}
		var a struct {
			Path string `json:"path"`
		}
		if json.Unmarshal([]byte(tc.Function.Arguments), &a) != nil || a.Path == "" {
			return out, err
		}
		abs := a.Path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(h.Workspace(), abs)
		}
		abs = filepath.Clean(abs)
		h.noteTouch(abs, name == leanWrite) // the session set, for search (ragboost.go)
		if sa == nil {
			return out, err
		}
		if name == leanWrite {
			sa.track.noteWrite(abs)
		} else {
			sa.track.noteRead(abs)
		}
		return out, err
	}
}

// leanBusy is how many children work steps now, and joins in flight.
// Caller does not hold lean.mu.
func (r *Harness) leanBusy() int {
	r.lean.mu.Lock()
	nums := make(map[string]int, len(r.lean.steps))
	for k, v := range r.lean.steps {
		nums[k] = v
	}
	n := r.lean.joining
	r.lean.mu.Unlock()
	for _, num := range nums {
		if sa := r.agentByID(num); sa != nil {
			if st, _, _, _ := sa.snapshot(); st == agentRunning {
				n++
			}
		}
	}
	return n
}

// leanConductTick dispatches what conduct can: reopened steps first, then
// ready ones, up to the max; says when every step is closed, or when
// nothing can go on. After every plan change (leanSettle).
func (r *Harness) leanConductTick() {
	if !r.lean.conductMu.TryLock() {
		r.lean.mu.Lock()
		r.lean.tickAgain = true
		r.lean.mu.Unlock()
		return
	}
	defer func() {
		r.lean.mu.Lock()
		again := r.lean.tickAgain
		r.lean.tickAgain = false
		r.lean.mu.Unlock()
		r.lean.conductMu.Unlock()
		if again {
			r.leanConductTick()
		}
	}()
	for r.leanBusy() < r.leanConductMax() && r.agentSlotFree() {
		id, d := r.leanConductNext()
		if id == "" {
			break
		}
		if _, err := r.leanAgentRunWith(id, d); err != nil {
			r.leanNotice(fmt.Sprintf("[conduct] step %s could not be given to a sub-agent: %v", id, err))
			r.lean.mu.Lock()
			r.leanStat(id).pending = nil
			r.lean.mu.Unlock()
			break
		}
	}
	r.leanConductState()
}

// leanConductNext is the next step to dispatch and how: a reopened step
// (its pending dispatch), else the first ready step no child works.
func (r *Harness) leanConductNext() (string, stepDispatch) {
	pl := r.leanPlanNow()
	r.lean.mu.Lock()
	for _, n := range pl.Nodes {
		if s := r.lean.stats[n.ID]; s != nil && s.pending != nil && (n.Status == taskgraph.Todo || n.Status == taskgraph.Doing) {
			d := *s.pending
			r.lean.mu.Unlock()
			if !r.leanStepHasChild(n.ID) && len(r.leanOverlapping(pl, n.ID)) == 0 {
				return n.ID, d
			}
			r.lean.mu.Lock()
		}
	}
	r.lean.mu.Unlock()
	for _, id := range leanplan.Ready(pl) {
		n := pl.Get(id)
		// Only "agent: sub" steps go to a child; agent: main is the main
		// session's (default, F17).
		if leanplan.Agent(n) != "sub" || childOwned(n) || r.leanStepHasChild(id) {
			continue
		}
		// Shared tree: overlapping files wait for the busy step (serialized,
		// not refused); a step with no files: runs alone.
		if r.leanConductIso() == ConductShared && len(r.leanOverlapping(pl, id)) > 0 {
			continue
		}
		return id, stepDispatch{}
	}
	return "", stepDispatch{}
}

// leanConductState says, once, that every step is closed (the final
// verification is the main session's; the result file is written), or
// that nothing can go on.
func (r *Harness) leanConductState() {
	pl := r.leanPlanNow()
	if len(pl.Nodes) == 0 || r.leanBusy() > 0 {
		return
	}
	open, blocked := 0, []string{}
	for _, n := range pl.Nodes {
		switch n.Status {
		case taskgraph.Blocked:
			blocked = append(blocked, n.ID)
			open++
		case taskgraph.Todo, taskgraph.Doing:
			open++
		}
	}
	r.lean.mu.Lock()
	finished := r.lean.finished
	r.lean.finished = open == 0
	r.lean.mu.Unlock()
	switch {
	case open == 0 && !finished:
		path, err := r.LeanWriteResult("finish", "")
		where := path
		if err != nil {
			where = "not written: " + err.Error()
		}
		r.leanStepNote(PlanStepNote{Kind: stepFinished})
		r.notifyEnded("[conduct] every step is closed. Do the final verification of the goal: run its checks against each requirement; " +
			"if one fails, add or reopen a step (dunctl plan reopen N --reason \"…\"). Then end your turn. The result file: " + where)
	case open > 0 && len(blocked) > 0 && len(leanplan.Ready(pl)) == 0:
		r.leanNotice(fmt.Sprintf("[conduct] nothing can be dispatched: blocked %s. You decide: dunctl agent run --step N gives it to a "+
			"sub-agent again, dunctl plan start N works it here, dunctl plan drop N --reason \"…\" drops it.", strings.Join(blocked, ", ")))
	}
}

// leanAgentRunWith starts a child on step id as d says (leanAgentRun is d's
// zero value: a first attempt, shared), or queues it over agents.max
// (agentlimits.go): the answer says so, and the start is a notice.
func (h *Harness) leanAgentRunWith(id string, d stepDispatch) (string, error) {
	if h.parent != nil {
		return "", errors.New(depthRefusal())
	}
	pl := h.leanPlanNow()
	s := pl.Get(id)
	if s == nil {
		return "", fmt.Errorf("no step %s: dunctl plan show lists them", id)
	}
	switch s.Status {
	case taskgraph.Done, taskgraph.Dropped:
		return "", fmt.Errorf("step %s is [%s]: nothing to work", id, leanplan.Box(s.Status))
	}
	// The gate is the step's field (F17): only "agent: sub" steps go to a
	// sub-agent. A main step belongs to the main session: dunctl plan start
	// works it here, and conduct skips it (leanConductNext).
	if leanplan.Agent(s) != "sub" {
		return "", fmt.Errorf("step %s is agent: %s (the default): only \"agent: sub\" steps go to a sub-agent; the main agent works it here (dunctl plan start %s)", id, leanplan.Agent(s), id)
	}
	if err := leanCheckCall(d); err != nil {
		return "", err
	}
	if h.spawnQueuedFor(id) {
		return "", fmt.Errorf("step %s is queued already: it starts when a running sub-agent finishes (dunctl agent ls; dunctl agent stop %s takes it out)", id, id)
	}
	// Shared tree: a step whose files overlap a busy step's may overwrite
	// its work. The conductor never dispatches such a pair (leanConductNext);
	// a manual run is warned, not refused.
	warn := ""
	if over := h.leanOverlapping(pl, id); len(over) > 0 && orStr(d.iso, h.leanConductIso()) == ConductShared {
		warn = fmt.Sprintf(" Note: its files overlap step %s's, worked now in the same tree; the two may overwrite each other's changes.", strings.Join(over, ", "))
	}
	e := &queuedSpawn{what: "sub-agent on step " + id, step: id,
		start: func(later bool) (string, error) {
			out, err := h.leanAgentStart(id, d)
			if err == nil && later {
				h.leanSettle() // started from the queue: the plan moves as agent.run's does
			}
			return out, err
		},
		// Out of every ready list while it waits (leanStepHasChild counts it).
		onQueue: func() {
			if s.Status != taskgraph.Doing {
				_ = h.leanPlanEdit(func(p *taskgraph.Graph) error { return leanplan.SetStatus(p, id, taskgraph.Doing, "") })
			}
		}}
	out, queued, err := h.spawnGated(e)
	if err != nil {
		return "", err
	}
	if queued {
		return "Step " + id + " is " + out + warn, nil
	}
	return out + warn, nil
}

// leanAgentStart starts the child on step id (the slot is the caller's).
func (h *Harness) leanAgentStart(id string, d stepDispatch) (string, error) {
	pl := h.leanPlanNow()
	s := pl.Get(id)
	if s == nil {
		return "", fmt.Errorf("no step %s: dunctl plan show lists them", id)
	}
	switch s.Status {
	case taskgraph.Done, taskgraph.Dropped:
		return "", fmt.Errorf("step %s is [%s]: nothing to work", id, leanplan.Box(s.Status))
	}
	// The step's own isolation: names it, the session's conduct isolation
	// applies; the call's d.iso was never a way to set one (F17).
	if d.iso = leanplan.Isolation(s); d.iso == "" {
		d.iso = h.leanConductIso()
	}
	mode, err := conductSpawnMode(d.iso)
	if err != nil {
		return "", err
	}
	h.lean.mu.Lock()
	if num, ok := h.lean.steps[id]; ok {
		if sa := h.agentByID(num); sa != nil && !sa.isDismissed() {
			h.lean.mu.Unlock()
			return "", fmt.Errorf("step %s already has child %d; dunctl agent tell %s \"…\" or dunctl agent stop %s", id, num, id, id)
		}
	}
	h.lean.mu.Unlock()
	if s.Status != taskgraph.Doing {
		if err := h.leanPlanEdit(func(p *taskgraph.Graph) error { return leanplan.SetStatus(p, id, taskgraph.Doing, "") }); err != nil {
			return "", err
		}
		pl = h.leanPlanNow() // the brief shows it [>]
	}
	h.lean.mu.Lock()
	st := h.leanStat(id)
	d.attempt = len(st.runs) + 1
	st.pending = nil
	h.lean.mu.Unlock()
	mode2 := h.leanSubContext()
	brief, told := h.leanBriefFor(pl, id, mode2, d)
	tier, prov, model, spawnEff := h.leanSpawnChoice(s.Effort, d)
	// The child's rounds take spawnEff (the call's, else the step's
	// decimal) on its own model; "" leaves its tier's default.
	ctx := context.WithValue(context.Background(), leanSpawnKey{}, leanSpawn{step: id, rules: leanplan.Rules(s) == "workspace", effort: spawnEff})
	sa, err := h.spawnAgentFor(ctx, brief, tier, prov, model, spawnEff, mode, "")
	if err != nil {
		return "", err
	}
	sa.track.mu.Lock()
	sa.track.told = told
	sa.track.mu.Unlock()
	// The step shows who works it: "owner: child N" (agentkit v0.44.1).
	_ = h.leanPlanEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(id); n != nil {
			n.Owner = leanChildOwner(sa.num)
		}
		return nil
	})
	h.lean.mu.Lock()
	if h.lean.steps == nil {
		h.lean.steps = map[string]int{}
	}
	h.lean.steps[id] = sa.num
	who := sa.who()
	nr := &stepRun{Child: sa.num, Attempt: d.attempt, Context: mode2, Isolation: d.iso, Started: time.Now().UTC()}
	nr.setWho(who)
	st.runs = append(st.runs, nr)
	h.lean.mu.Unlock()
	kind := stepDispatched
	if d.reason != "" {
		kind = stepReopened
	}
	h.leanStepNote(PlanStepNote{Kind: kind, Step: id, Child: sa.num, Attempt: d.attempt, Context: mode2, Isolation: d.iso, Who: who, Reason: d.reason})
	eff := ""
	if sa.effective != "" {
		eff = " at effort " + sa.effective
	}
	if h.leanConductOn() {
		return fmt.Sprintf("Started child %d on step %s%s (attempt %d). Its report and dun's check of it arrive as a notice.", sa.num, id, eff, d.attempt), nil
	}
	return fmt.Sprintf("Started child %d on step %s%s. Its report arrives as a notice; then check it and close the step "+
		"(dunctl plan close %s --account \"…\"). Meanwhile do other work, or end your turn: its report wakes you.", sa.num, id, eff, id), nil
}

// conductSpawnMode is the agent spawn's isolation for a dispatch's.
func conductSpawnMode(iso string) (string, error) {
	switch iso {
	case "", ConductShared:
		return "", nil
	case ConductWorktree:
		return IsoWorktree, nil // phase 2: its join merges the branch back
	}
	return "", fmt.Errorf("isolation %q is not built yet", iso)
}

// leanBriefFor is the child's brief in context mode mode, and the files it
// lists with their hashes (step+notes+files; for reread counting).
func (h *Harness) leanBriefFor(pl *taskgraph.Graph, id, mode string, d stepDispatch) (string, map[string]string) {
	brief := leanBrief(pl, id)
	var extra strings.Builder
	var told map[string]string
	r := h.leanRoot()
	if mode != SubContextStep {
		r.lean.mu.Lock()
		pre := r.lean.preamble
		r.lean.mu.Unlock()
		if pre != "" {
			extra.WriteString("\n\nThe plan's notes (your parent's research):\n" + pre)
		}
		var risks []string
		for _, need := range pl.Get(id).Needs {
			if v := leanplan.Risks(pl.Get(need)); v != "" {
				risks = append(risks, "step "+need+": "+v)
			}
		}
		if len(risks) > 0 {
			extra.WriteString("\n\nRisks of the steps it needs:\n- " + strings.Join(risks, "\n- "))
		}
	}
	if mode == SubContextFiles {
		told = map[string]string{}
		var lines []string
		r.lean.mu.Lock()
		for _, n := range pl.Nodes {
			s := r.lean.stats[n.ID]
			if n.ID == id || s == nil {
				continue
			}
			for _, run := range s.runs {
				for _, f := range run.FilesChanged {
					abs := f
					if !filepath.IsAbs(abs) {
						abs = filepath.Join(h.Workspace(), f)
					}
					if _, ok := told[abs]; ok {
						continue
					}
					hash := fileHash(abs)
					if hash == "" {
						continue
					}
					told[abs] = hash
					lines = append(lines, fmt.Sprintf("%s · sha256 %s · step %s", f, hash, n.ID))
				}
			}
		}
		r.lean.mu.Unlock()
		if len(lines) > 0 {
			extra.WriteString("\n\nFiles earlier steps changed, with their hash now (a file not changed since then needs no reread unless you need its text):\n- " +
				strings.Join(lines, "\n- "))
		}
	}
	if d.reason != "" {
		prev := d.prev
		if len(prev) > 4000 {
			prev = safeCut(prev[:4000]) + " …"
		}
		fmt.Fprintf(&extra, "\n\nThis step was sent back (attempt %d): %s", d.attempt, d.reason)
		if prev != "" {
			extra.WriteString("\nThe previous attempt's report:\n" + prev)
		}
	}
	if extra.Len() == 0 {
		return brief, told
	}
	// Before the report request, which stays the brief's end.
	head, tail, ok := strings.Cut(brief, "\n\nWhen it is done,")
	if !ok {
		return brief + extra.String(), told
	}
	return head + extra.String() + "\n\nWhen it is done," + tail, told
}

// leanStructured is the JSON block a report ends with (leanBrief asks for it).
type leanStructured struct {
	FilesChanged []string `json:"files_changed"`
	Deviations   []string `json:"deviations"`
}

// parseStructured is the report's last ```json block that has either key.
func parseStructured(report string) (leanStructured, bool) {
	var out leanStructured
	rest := report
	found := false
	for {
		i := strings.Index(rest, "```json")
		if i < 0 {
			break
		}
		body := rest[i+len("```json"):]
		j := strings.Index(body, "```")
		if j < 0 {
			break
		}
		var s leanStructured
		raw := []byte(strings.TrimSpace(body[:j]))
		if json.Unmarshal(raw, &s) == nil && (bytes.Contains(raw, []byte(`"files_changed"`)) || bytes.Contains(raw, []byte(`"deviations"`))) {
			out, found = s, true
		}
		rest = body[j+3:]
	}
	var devs []string
	for _, d := range out.Deviations {
		if d = strings.TrimSpace(d); d != "" && !strings.EqualFold(d, "none") {
			devs = append(devs, d)
		}
	}
	out.Deviations = devs
	return out, found
}

// leanChildDone records a child's run on step (its report, measures, files
// and deviations) and tells the parent: the report as before, or with conduct
// on, the report after its join.
func (s *subAgent) leanChildDone(step string) {
	r := s.parent.leanRoot()
	body := s.leanReportBody(step)
	s.mu.Lock()
	report := s.reply
	s.mu.Unlock()
	ws := r.Workspace()
	sr, _ := parseStructured(report)
	files := map[string]bool{}
	var changed []string
	add := func(p string) {
		if p = strings.TrimSpace(p); p == "" {
			return
		}
		if filepath.IsAbs(p) {
			if rel, err := filepath.Rel(ws, p); err == nil && !strings.HasPrefix(rel, "..") {
				p = rel
			}
		}
		p = filepath.ToSlash(filepath.Clean(p))
		if !files[p] {
			files[p] = true
			changed = append(changed, p)
		}
	}
	s.track.mu.Lock()
	for _, w := range s.track.written {
		add(w)
	}
	u, rounds, reads, rereads := s.track.usage, s.track.rounds, s.track.reads, s.track.rereads
	cost := s.track.stepCost()
	s.track.mu.Unlock()
	for _, f := range sr.FilesChanged {
		add(f)
	}
	var run *stepRun
	var node *taskgraph.Node
	if pl := r.leanPlanNow(); pl != nil {
		node = pl.Get(step)
	}
	r.lean.mu.Lock()
	st := r.leanStat(step)
	for _, x := range st.runs {
		if x.Child == s.num {
			run = x
		}
	}
	if run == nil { // a child from before this process (a resume)
		run = &stepRun{Child: s.num, Attempt: len(st.runs) + 1, Started: s.started}
		st.runs = append(st.runs, run)
	}
	run.Tokens, run.Rounds, run.Reads, run.Rereads = tokensOf(u), rounds, reads, rereads
	run.setCost(cost)
	if run.Model == "" {
		run.setWho(s.who())
	}
	run.FilesChanged, run.Deviations = changed, append(sr.Deviations, st.crossed...)
	st.crossed = nil
	run.Ended = time.Now().UTC()
	run.reportText = report
	if node != nil {
		run.Report = node.Result
	}
	run.Summary = headLine(report, 200)
	snap := *run
	r.lean.mu.Unlock()
	r.leanStepNote(PlanStepNote{Kind: stepDone, Step: step, Child: s.num, Attempt: snap.Attempt, Context: snap.Context,
		Isolation: snap.Isolation, Tokens: snap.Tokens, Rounds: rounds, Reads: reads, Rereads: rereads,
		Who: StepWho{Model: snap.Model, Provider: snap.Provider, Tier: snap.Tier, Effort: snap.Effort}, Cost: cost,
		FilesChanged: changed, Deviations: snap.Deviations})
	if !r.leanConductOn() {
		s.parent.notifyChildEnded(s.num, body+leanReportTail(step))
		return
	}
	r.lean.mu.Lock()
	r.lean.joining++
	r.lean.mu.Unlock()
	go func() {
		defer RecoverSide("lean_join")
		jc := &joinCtx{r: r, step: step, node: node, run: &snap, report: report}
		r.leanJoin(jc)
		s.parent.notifyChildEnded(s.num, body+jc.notice())
		r.lean.mu.Lock()
		r.lean.joining--
		r.lean.mu.Unlock()
		r.leanSettle()
	}()
}

// joinCtx is one join: the step, the run, and what the stages found.
type joinCtx struct {
	r        *Harness
	step     string
	node     *taskgraph.Node
	run      *stepRun
	report   string
	check    stepCheck
	problems []string // the run does not conform: why
	noted    []string // the dependent steps a deviation was noted on
	devs     []string // the deviations: the child's and the scope's
}

// joinStage is one stage of a join, in order (joinStages).
type joinStage struct {
	name string
	run  func(*joinCtx)
}

// joinStages are a join's stages: merge the child's tree in, check it
// conforms to the step's contract, handle its deviations. The last stage,
// close or reopen, is the main session's (joinCtx.notice says how).
func joinStages() []joinStage {
	return []joinStage{
		{"merge", joinMerge},
		{"conformance", joinConform},
		{"deviations", joinDeviations},
	}
}

// leanJoin runs the stages and records the check and the event.
func (r *Harness) leanJoin(jc *joinCtx) {
	for _, st := range joinStages() {
		st.run(jc)
	}
	jc.check.OK = len(jc.problems) == 0
	jc.check.Problems = jc.problems
	jc.check.At = time.Now().UTC()
	r.lean.mu.Lock()
	c := jc.check
	r.leanStat(jc.step).check = &c
	r.lean.mu.Unlock()
	ok := jc.check.OK
	r.lean.mu.Lock()
	for _, x := range r.leanStat(jc.step).runs {
		if x.Child == jc.run.Child && x.Attempt == jc.run.Attempt {
			x.CheckExit, x.CheckOK = jc.check.Exit, &ok
		}
	}
	r.lean.mu.Unlock()
	r.leanStepNote(PlanStepNote{Kind: stepJoined, Step: jc.step, Child: jc.run.Child, Attempt: jc.run.Attempt,
		Context: jc.run.Context, Isolation: jc.run.Isolation, Command: jc.check.Command, Exit: jc.check.Exit,
		Output: jc.check.Output, OK: &ok, Problems: jc.problems, FilesChanged: jc.run.FilesChanged, Deviations: jc.devs})
}

// joinMerge brings the child's tree into the parent's: nothing to do in a
// shared tree. Phase 2: worktree (merge its branch) and copy (copy its
// changed files back), a conflict as a problem the reopen carries.
func joinMerge(jc *joinCtx) {
	switch jc.run.Isolation {
	case "", ConductShared:
	default:
		jc.problems = append(jc.problems, "merge: isolation "+jc.run.Isolation+" is not built yet; the child's tree was not merged")
	}
}

// leanCheckTimeout is the default bound of a done-when check (a join's, and
// dunctl plan close's unless --check-timeout or DUN_CHECK_TIMEOUT says
// otherwise). The ctl client waits this and a margin (internal/ctl).
const leanCheckTimeout = ctl.DefaultCheckTimeout

// joinConform checks the run against the step's contract: done when's
// command exits 0; the files changed are within files: (when given); each
// provides item that is a path exists.
func joinConform(jc *joinCtx) {
	n := jc.node
	if n == nil {
		jc.problems = append(jc.problems, "the step is gone from the plan")
		return
	}
	if c := jc.r.runDoneCheck(context.Background(), n, checkTimeoutDefault()); c.Command != "" {
		jc.check.Command, jc.check.Exit, jc.check.Output = c.Command, c.Exit, c.Output
		if c.Problem != "" {
			jc.problems = append(jc.problems, c.Problem)
		}
	}
	if scope := leanplan.Files(n); len(scope) > 0 {
		for _, f := range jc.run.FilesChanged {
			if !inScope(f, scope) {
				jc.problems = append(jc.problems, fmt.Sprintf("changed %s, outside the step's files: %s", f, strings.Join(scope, ", ")))
				jc.devs = append(jc.devs, "changed "+f+" outside files: "+strings.Join(scope, ", "))
				jc.r.leanCrossWrite(jc, f)
			}
		}
	}
	ws := jc.r.Workspace()
	for _, p := range leanplan.Provides(n) {
		if !looksLikePath(p) {
			continue
		}
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(ws, p)
		}
		if _, err := os.Stat(abs); err != nil {
			jc.problems = append(jc.problems, "provides "+p+": not found")
		}
	}
}

// doneCheck is the result of done when's command.
type doneCheck struct {
	Command string // "": done when names no command
	Exit    *int
	Output  string
	Problem string // "": it passed
	// TimedOut: the deadline ended it (the step stays open).
	TimedOut bool
}

// runDoneCheck runs the command in node n's done when (if it has one), for
// a conductor join and for the main session's own close. ctx ends it (its
// process group is killed); timeout bounds it.
func (h *Harness) runDoneCheck(ctx context.Context, n *taskgraph.Node, timeout time.Duration) doneCheck {
	cmd := leanplan.CheckCommand(n.DoneWhen)
	if cmd == "" {
		return doneCheck{}
	}
	c := doneCheck{Command: cmd}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	res := h.checkBackend().Run(ctx, cmd, nil)
	cause := ctx.Err()
	cancel()
	code := res.Code
	c.Exit = &code
	out := strings.TrimSpace(res.Output)
	if len(out) > 1200 {
		out = "… " + safeCutFront(out[len(out)-1200:])
	}
	c.Output = out
	switch {
	case errors.Is(cause, context.DeadlineExceeded):
		c.Problem = fmt.Sprintf("done when's check `%s` timed out after %s (limit %s) and was killed", cmd, time.Since(start).Round(time.Second), timeout)
		c.TimedOut = true
	case errors.Is(cause, context.Canceled):
		c.Problem = fmt.Sprintf("done when's check `%s` was cancelled after %s and killed", cmd, time.Since(start).Round(time.Second))
	case res.Failed():
		why := fmt.Sprintf("exited %d", code)
		if res.Err != "" {
			why = res.Err
		}
		c.Problem = fmt.Sprintf("done when's check `%s` %s", cmd, why)
	}
	return c
}

// leanCloseRuns reports whether closing n runs its done-when check here
// (leanCloseCheck): n is open, not a child's, and conduct is off. The
// command may still be "" (done when names none).
func (h *Harness) leanCloseRuns(n *taskgraph.Node) bool {
	return n != nil && n.Status != taskgraph.Done && !childOwned(n) && !h.leanStepHasChild(n.ID) && !h.leanConductOn()
}

// leanCloseCheck is the check of a step the main session closes itself
// (dunctl plan close N): done when's command runs as a conductor join's
// does, the result is recorded (the step's check, the plan_step join event),
// and a failing check refuses the close, so the step stays open. Like
// reopen's refusals it names why and the next move. A step with no command,
// a child's, or one already done is let through; with conduct on the join
// has run already.
func (h *Harness) leanCloseCheck(ctx context.Context, id string, timeout time.Duration) (ran bool, err error) {
	n := h.leanPlanNow().Get(id)
	if !h.leanCloseRuns(n) {
		return false, nil
	}
	c, attached := h.leanFlightCheck(ctx, n, timeout)
	if c.Command == "" {
		return false, nil
	}
	if c.Problem != "" && ctx.Err() != nil {
		return true, errors.New(c.Problem) // the client left: nobody reads it, nothing recorded
	}
	ok := c.Problem == ""
	if attached && ok {
		return true, nil // the check's starter records it
	}
	var problems []string
	if !ok {
		problems = []string{c.Problem}
	}
	h.lean.mu.Lock()
	h.leanStat(id).check = &stepCheck{Command: c.Command, Exit: c.Exit, Output: c.Output, OK: ok, Problems: problems, At: time.Now().UTC()}
	h.lean.mu.Unlock()
	h.leanStepNote(PlanStepNote{Kind: stepJoined, Step: id, Command: c.Command, Exit: c.Exit, Output: c.Output, OK: &ok, Problems: problems})
	if ok {
		return true, nil
	}
	msg := fmt.Sprintf("step %s stays open: %s", id, c.Problem)
	if c.Output != "" {
		msg += "\n" + oneLineTail(c.Output, 400)
	}
	if c.TimedOut {
		return true, errors.New(msg + fmt.Sprintf("\nThe step stays open. Close again with `dunctl plan close %s --check-timeout 10m --account \"…\"`, or make done when's command faster or narrower (a single package, -run). Do not wrap close in `timeout`: dun bounds it.", id))
	}
	return true, errors.New(msg + fmt.Sprintf("\nFix it and close again, or dunctl plan block %s --reason \"…\" if the check cannot pass.", id))
}

// checkBackend runs a join's check: the session's backend, but never its
// persistent shell (the model may be using it): a one-off host command in
// the same dir and environment.
func (h *Harness) checkBackend() ExecBackend {
	switch b := h.ExecBackend().(type) {
	case *HostShell:
		return HostExec{Dir: b.Dir, Env: b.Env, Live: b.Live}
	case nil:
		return HostExec{Dir: h.Workspace()}
	default:
		return b
	}
}

// inScope: path f (workspace-relative) is one of scope's paths, below a
// scope dir ("internal/" or "internal"), or matches a scope glob ("*.go",
// "cmd/*/main.go"; "dir/**" is everything below dir).
func inScope(f string, scope []string) bool {
	for _, s := range scope {
		s = filepath.ToSlash(strings.TrimPrefix(s, "./"))
		if d, ok := strings.CutSuffix(s, "/**"); ok {
			s = d + "/"
		}
		switch {
		case f == s || f == strings.TrimSuffix(s, "/"):
			return true
		case strings.HasPrefix(f, strings.TrimSuffix(s, "/")+"/"):
			return true
		}
		if ok, _ := filepath.Match(s, f); ok {
			return true
		}
		if ok, _ := filepath.Match(s, filepath.Base(f)); ok && !strings.Contains(s, "/") {
			return true
		}
	}
	return false
}

// looksLikePath: a provides item that names a file (no spaces, a dot or a
// slash), which a join checks exists; others are recorded only.
func looksLikePath(p string) bool {
	return !strings.ContainsAny(p, " \t()") && strings.ContainsAny(p, "./")
}

// joinDeviations records the run's deviations and notes them on every
// dependent step: an open one's body gets the note (so its brief carries
// it when it starts), and a child working one is told (by the save:
// leanQueueTells).
func joinDeviations(jc *joinCtx) {
	jc.devs = append(slices.Clone(jc.run.Deviations), jc.devs...)
	if len(jc.devs) == 0 {
		return
	}
	note := fmt.Sprintf(leanplan.NotePrefix+"%s (child %d): its work differs from its contract:\n- %s",
		jc.step, jc.run.Child, strings.Join(jc.devs, "\n- "))
	_ = jc.r.leanPlanEdit(func(p *taskgraph.Graph) error {
		for _, n := range p.Nodes {
			if !slices.Contains(n.Needs, jc.step) || (n.Status != taskgraph.Todo && n.Status != taskgraph.Doing) {
				continue
			}
			if strings.Contains(n.Details, note) {
				continue
			}
			n.Details = strings.TrimSpace(n.Details + "\n\n" + note)
			jc.noted = append(jc.noted, n.ID)
		}
		return nil
	})
}

// notice is the join for the parent, after the report: what the stages
// found and how to close or reopen.
func (jc *joinCtx) notice() string {
	var b strings.Builder
	b.WriteString("\n[conduct] dun's join of step " + jc.step + ":")
	if c := jc.check; c.Command != "" && c.Exit != nil {
		fmt.Fprintf(&b, "\ncheck: `%s` exit %d", c.Command, *c.Exit)
		if c.Output != "" {
			b.WriteString("\n" + oneLineTail(c.Output, 400))
		}
	} else if jc.node != nil {
		b.WriteString("\ncheck: done when names no command (no `backticked` command): check it yourself: " + jc.node.DoneWhen)
	}
	if len(jc.run.FilesChanged) > 0 {
		b.WriteString("\nfiles changed: " + strings.Join(jc.run.FilesChanged, ", "))
	}
	if len(jc.devs) > 0 {
		b.WriteString("\ndeviations: " + strings.Join(jc.devs, "; "))
		if len(jc.noted) > 0 {
			b.WriteString(" (noted on step " + strings.Join(jc.noted, ", ") + ")")
		}
	}
	if len(jc.problems) == 0 {
		b.WriteString("\nIt conforms. Close it: dunctl plan close " + jc.step + " --account \"…\"")
	} else {
		b.WriteString("\nIt does not conform:\n- " + strings.Join(jc.problems, "\n- "))
		b.WriteString("\nSend it back: dunctl plan reopen " + jc.step + " --reason \"…\"")
	}
	jc.r.lean.mu.Lock()
	left := leanMaxReopens - len(jc.r.leanStat(jc.step).reopens)
	jc.r.lean.mu.Unlock()
	fmt.Fprintf(&b, " (or the other: close it, or reopen it with the reason; %d reopens left, then it is blocked and yours to decide).", max(left, 0))
	return b.String()
}

// oneLineTail is s's last max chars on one line.
func oneLineTail(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	return "… " + safeCutFront(s[len(s)-max:])
}

// leanReopen is `dunctl plan reopen N --reason`: the step goes back to a
// sub-agent with the reason and the previous report; past leanMaxReopens it
// is blocked instead, and the main session decides.
func (h *Harness) leanReopen(id, reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", errors.New(`a reason: dunctl plan reopen N --reason "<what is wrong>"`)
	}
	n := h.leanPlanNow().Get(id)
	if n == nil {
		return "", fmt.Errorf("no step %s: dunctl plan show lists them", id)
	}
	h.lean.mu.Lock()
	st := h.leanStat(id)
	var prev string
	if len(st.runs) > 0 {
		prev = st.runs[len(st.runs)-1].reportText
	}
	runs, count := len(st.runs), len(st.reopens)
	h.lean.mu.Unlock()
	if runs == 0 {
		return "", fmt.Errorf("step %s has no sub-agent's report to send back: dunctl agent run --step %s gives it to one", id, id)
	}
	switch n.Status {
	case taskgraph.Dropped:
		return "", fmt.Errorf("step %s is dropped", id)
	case taskgraph.Blocked:
		return "", fmt.Errorf("step %s is blocked: dunctl agent run --step %s gives it to a sub-agent again", id, id)
	}
	if h.leanStepHasChild(id) {
		if sa, err := h.leanAgentOn(id); err == nil {
			sa.quit()
		}
		h.leanStepEnded(id)
	}
	if count >= leanMaxReopens {
		why := fmt.Sprintf("sent back %d times; the last reason: %s", count, reason)
		err := h.leanPlanEdit(func(p *taskgraph.Graph) error {
			return leanplan.SetStatus(p, id, taskgraph.Blocked, why)
		})
		if err != nil {
			return "", err
		}
		h.leanStepNote(PlanStepNote{Kind: stepBlocked, Step: id, Reason: why})
		h.leanSettle()
		return fmt.Sprintf("Step %s is [!] blocked: %s. It is yours to decide: dunctl agent run --step %s (a sub-agent again), "+
			"dunctl plan start %s (work it here), or dunctl plan drop %s --reason \"…\".", id, why, id, id, id), nil
	}
	if n.Status == taskgraph.Done {
		if err := h.leanPlanEdit(func(p *taskgraph.Graph) error { return leanplan.SetStatus(p, id, taskgraph.Todo, "") }); err != nil {
			return "", err
		}
	}
	d := stepDispatch{reason: reason, prev: prev}
	h.lean.mu.Lock()
	st.reopens = append(st.reopens, reason)
	st.pending = &d
	h.lean.finished = false
	h.lean.mu.Unlock()
	if h.leanConductOn() {
		h.leanSettle() // the tick dispatches it
		return fmt.Sprintf("Step %s is sent back (reopen %d of %d): a sub-agent gets it with your reason and the previous report.",
			id, count+1, leanMaxReopens), nil
	}
	out, err := h.leanAgentRunWith(id, d)
	if err != nil {
		return "", err
	}
	h.leanSettle()
	return fmt.Sprintf("Step %s is sent back (reopen %d of %d). ", id, count+1, leanMaxReopens) + out, nil
}
