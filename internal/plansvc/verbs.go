package plansvc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// The verbs (docs/sessions.md "Plan file"): show, add, start, close,
// block, drop, needs, reopen, import, and an ask's step side (ask.go). Each
// changes a plan through its Plan's Edit, which validates the result
// against the stored plan (taskgraph's rules and planfile's transitions
// table) and saves it. The ratchet: close needs an account and, when done
// when names a backticked command, that command passing; reopen needs a
// reason and is capped (MaxReopens), then the step is blocked for a
// decision.
//
// What differs by host is behind Host: dun's engine refuses a start under
// conduct, takes back a step it gave its caller, hands a reopened step to
// a sub-agent; a gateway does none of that (Base).

// Plan is one plan as the verbs see it.
type Plan interface {
	// Stored is the plan as stored, archived steps too: a copy.
	Stored() *taskgraph.Graph
	// Edit changes the plan with f, validates it against the stored one
	// and saves it; on an error nothing changes.
	Edit(ctx context.Context, f func(*taskgraph.Graph) error) error
}

// MaxReopens is how many times a step is sent back before a reopen blocks
// it instead.
const MaxReopens = 2

// Host is what a verb asks of the host it runs in. Embed Base for the
// defaults: nothing refused, a close's check run on Runner.
type Host interface {
	// Refuse refuses moving n (nil: no such step) to to, before anything
	// runs.
	Refuse(n *taskgraph.Node, to taskgraph.Status) error
	// Take reports whether a start of n is the caller taking a step the
	// host already gave it ([>] with no one else on it): the verb then
	// says so and changes nothing.
	Take(n *taskgraph.Node, to taskgraph.Status) bool
	// CloseCheck runs n's done-when check for a close, when the host runs
	// it here (ran false: not run, or no command). An error refuses the
	// close.
	CloseCheck(ctx context.Context, n *taskgraph.Node, timeout time.Duration) (ran bool, err error)
	// CloseTodo refuses closing todo step n (a close starts a todo step
	// first) when it is someone else's.
	CloseTodo(n *taskgraph.Node) error
	// Ended is after a status change was kept: the host's records and
	// releases; what it returns is added to the verb's answer.
	Ended(id string, to taskgraph.Status) string
	// Settled is after any verb's kept change (dun: the next step goes to
	// whoever works it).
	Settled()

	// Reopens is how many times step id was sent back.
	Reopens(id string) int
	// ReopenCheck refuses a reopen the host cannot make (dun: a step with
	// no sub-agent's report to send back), before the status is looked at.
	ReopenCheck(n *taskgraph.Node) error
	// ReopenBlocked is the refusal of a reopen of blocked step id.
	ReopenBlocked(id string) error
	// ReopenStop ends the work on step id now, before it is sent back.
	ReopenStop(id string)
	// ReopenCapped is after a reopen past MaxReopens blocked the step:
	// the answer.
	ReopenCapped(id, why string) string
	// ReopenSend sends step id back with reason, the count-th time (from
	// 0): the host records it and hands the step to its worker. The answer.
	ReopenSend(ctx context.Context, id, reason string, count int) (string, error)
}

// Base is a Host with nothing refused and nothing extra: a close's check
// runs on Runner, single-flight in Flights, and is told to Record.
type Base struct {
	Runner  Runner
	Flights *Flights
	// Key is a step's flight key ("" plan: the step id).
	Plan string
	// Record is told a close's check that ran (nil: not recorded).
	Record Checked
	// Reopened is the reopen count by step (nil: none kept).
	Reopened func(id string) int
}

var _ Host = Base{}

func (Base) Refuse(*taskgraph.Node, taskgraph.Status) error { return nil }
func (Base) Take(*taskgraph.Node, taskgraph.Status) bool    { return false }
func (Base) CloseTodo(*taskgraph.Node) error                { return nil }
func (Base) Ended(string, taskgraph.Status) string          { return "" }
func (Base) Settled()                                       {}
func (Base) ReopenCheck(*taskgraph.Node) error              { return nil }
func (Base) ReopenStop(string)                              {}

// CloseCheck runs n's check when n is open and Runner is set.
func (b Base) CloseCheck(ctx context.Context, n *taskgraph.Node, timeout time.Duration) (bool, error) {
	if n == nil || n.Status == taskgraph.Done || b.Runner == nil {
		return false, nil
	}
	f := b.Flights
	if f == nil {
		f = &Flights{}
	}
	return CloseCheck(ctx, f, FlightKey(b.Plan, n.ID), b.Runner, n, timeout, b.Record)
}

// FlightKey is a step's single-flight key in plan ("" the host's one plan).
func FlightKey(plan, step string) string {
	if plan == "" {
		return step
	}
	return plan + "\x00" + step
}

func (b Base) Reopens(id string) int {
	if b.Reopened == nil {
		return 0
	}
	return b.Reopened(id)
}

func (Base) ReopenBlocked(id string) error {
	return fmt.Errorf("step %s is blocked: dunctl plan start %s takes it back", id, id)
}

func (Base) ReopenCapped(id, why string) string {
	return fmt.Sprintf("Step %s is [!] blocked: %s. It is yours to decide: dunctl plan start %s (work it again), "+
		"or dunctl plan drop %s --reason \"…\".", id, why, id, id)
}

func (Base) ReopenSend(_ context.Context, id, _ string, count int) (string, error) {
	return fmt.Sprintf("Step %s is sent back (reopen %d of %d): it is [ ] todo again, with your reason.", id, count+1, MaxReopens), nil
}

// Verbs are the verbs on one plan in one host.
type Verbs struct {
	Plan Plan
	Host Host // nil: Base{}
}

func (v Verbs) host() Host {
	if v.Host == nil {
		return Base{}
	}
	return v.Host
}

// ReadyLine is " Ready: 3, 4." after a change, "" for none.
func (v Verbs) ReadyLine() string { return ReadyLine(v.Plan.Stored()) }

// ReadyLine is g's ready steps as " Ready: 3, 4.", "" for none.
func ReadyLine(g *taskgraph.Graph) string {
	ready := planfile.Ready(g)
	if len(ready) == 0 {
		return ""
	}
	return " Ready: " + strings.Join(ready, ", ") + "."
}

// Show is the plan, one line per step then what is ready; or step id's
// whole section.
func (v Verbs) Show(id string) (string, error) {
	pl := v.Plan.Stored()
	if id == "" {
		return planfile.Show(pl), nil
	}
	if pl.Get(id) == nil {
		return "", fmt.Errorf("no step %s", id)
	}
	return planfile.Section(pl, id), nil
}

// AddArgs is one plan add: the step's fields. Effort, agent and isolation
// are lower-cased; files and skills are lists (comma separated or not).
type AddArgs struct {
	Title, Effort, DoneWhen, Report, Body string
	Needs                                 []string
	Agent, Isolation, Risks               string
	Files, Skills                         []string
}

// AddStep adds a's step to pl, as todo.
func AddStep(pl *taskgraph.Graph, a AddArgs) (*taskgraph.Node, error) {
	s, err := planfile.Add(pl, a.Title, a.Effort, a.Needs, a.DoneWhen, a.Report, a.Body)
	if err != nil {
		return s, err
	}
	planfile.SetMeta(s, planfile.MetaAgent, strings.ToLower(strings.TrimSpace(a.Agent)))
	planfile.SetMeta(s, planfile.MetaIsolation, strings.ToLower(strings.TrimSpace(a.Isolation)))
	planfile.SetMeta(s, planfile.MetaFiles, strings.Join(planfile.List(strings.Join(a.Files, ",")), ", "))
	planfile.SetMeta(s, planfile.MetaRisks, strings.Join(strings.Fields(a.Risks), " "))
	planfile.SetMeta(s, planfile.MetaSkills, strings.Join(planfile.List(strings.Join(a.Skills, ",")), ", "))
	return s, nil
}

// Add adds a step, as todo: the answer ("Added step 3 [ ] Fix it.").
func (v Verbs) Add(ctx context.Context, a AddArgs) (*taskgraph.Node, string, error) {
	var added *taskgraph.Node
	err := v.Plan.Edit(ctx, func(pl *taskgraph.Graph) error {
		s, err := AddStep(pl, a)
		added = s
		return err
	})
	if err != nil {
		return nil, "", err
	}
	v.host().Settled()
	return added, fmt.Sprintf("Added step %s [ ] %s.", added.ID, added.Title), nil
}

// StatusArgs is one start, close, block or drop.
type StatusArgs struct {
	ID string
	To taskgraph.Status
	// Why: the account (close), the reason (block, drop).
	Why string
	// BlockedBy and ReadyWhen: a block's blocker fields (who or what it
	// waits on, and what frees it); cleared by any other move.
	BlockedBy, ReadyWhen string
	// CheckTimeout bounds a close's done-when check (0: DefaultCheckTimeout).
	CheckTimeout time.Duration
}

// StatusWord is a status as an answer says it ("[x] done").
func StatusWord(s taskgraph.Status) string {
	switch s {
	case taskgraph.Doing:
		return "[>] doing"
	case taskgraph.Done:
		return "[x] done"
	case taskgraph.Blocked:
		return "[!] blocked"
	case taskgraph.Dropped:
		return "[-] dropped"
	}
	return "[ ] todo"
}

// ApplyStatus moves step a.ID to a.To in pl, as SetStatus's edit does: a
// close of a todo step starts it first (closeTodo may refuse that), and
// the blocker fields are set with a block and cleared otherwise.
func ApplyStatus(pl *taskgraph.Graph, a StatusArgs, closeTodo func(*taskgraph.Node) error) error {
	if n := pl.Get(a.ID); n != nil && a.To == taskgraph.Done && n.Status == taskgraph.Todo {
		if closeTodo != nil {
			if err := closeTodo(n); err != nil {
				return err
			}
		}
		if err := planfile.SetStatus(pl, a.ID, taskgraph.Doing, ""); err != nil {
			return err
		}
	}
	if err := planfile.SetStatus(pl, a.ID, a.To, a.Why); err != nil {
		return err
	}
	if n := pl.Get(a.ID); n != nil {
		// The blocker fields are a blocked step's: set with the block,
		// cleared when it leaves blocked (i_1m9y3x3xp65t1qjcac5hfs).
		by, rw := strings.Join(strings.Fields(a.BlockedBy), " "), strings.Join(strings.Fields(a.ReadyWhen), " ")
		if a.To != taskgraph.Blocked {
			by, rw = "", ""
		}
		planfile.SetMeta(n, planfile.MetaBlockedBy, by)
		planfile.SetMeta(n, planfile.MetaReadyWhen, rw)
	}
	return nil
}

// SetStatus is start, close, block and drop. A close runs the step's
// done-when check first (Host.CloseCheck), and a failing one refuses it.
func (v Verbs) SetStatus(ctx context.Context, a StatusArgs) (string, error) {
	h := v.host()
	done := StatusWord(a.To)
	n := v.Plan.Stored().Get(a.ID)
	if err := h.Refuse(n, a.To); err != nil {
		return "", err
	}
	if h.Take(n, a.To) {
		return fmt.Sprintf("Step %s is %s.", a.ID, done), nil
	}
	ran := false
	if a.To == taskgraph.Done {
		if ctx == nil {
			ctx = context.Background()
		}
		timeout := a.CheckTimeout
		if timeout <= 0 {
			timeout = DefaultCheckTimeout
		}
		var err error
		if ran, err = h.CloseCheck(ctx, v.Plan.Stored().Get(a.ID), timeout); err != nil {
			return "", err
		}
	}
	// Another close that waited on the same check may apply it first: the
	// step is closed by that check, and this close succeeded too.
	already := false
	err := v.Plan.Edit(ctx, func(pl *taskgraph.Graph) error {
		if n := pl.Get(a.ID); ran && n != nil && n.Status == taskgraph.Done {
			already = true
			return nil
		}
		return ApplyStatus(pl, a, h.CloseTodo)
	})
	if err != nil {
		return "", err
	}
	if already {
		return fmt.Sprintf("Step %s is %s.", a.ID, done) + v.ReadyLine(), nil
	}
	extra := h.Ended(a.ID, a.To)
	h.Settled()
	return fmt.Sprintf("Step %s is %s.", a.ID, done) + extra + v.ReadyLine(), nil
}

// Needs sets the steps step id waits on, replacing its needs; ["none"] or
// none clears them.
func (v Verbs) Needs(ctx context.Context, id string, needs []string) (string, error) {
	if len(needs) == 1 && strings.EqualFold(needs[0], "none") {
		needs = nil
	}
	err := v.Plan.Edit(ctx, func(pl *taskgraph.Graph) error {
		return planfile.SetNeeds(pl, id, needs)
	})
	if err != nil {
		return "", err
	}
	v.host().Settled()
	list := "none"
	if len(needs) > 0 {
		list = strings.Join(needs, ",")
	}
	return fmt.Sprintf("Step %s needs: %s.", id, list) + v.ReadyLine(), nil
}

// Reopen sends step id back with reason: a done step goes to todo again,
// and the host hands it to its worker (Host.ReopenSend). Past MaxReopens it
// is blocked instead, and its owner decides.
func (v Verbs) Reopen(ctx context.Context, id, reason string) (string, error) {
	h := v.host()
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", errors.New(`a reason: dunctl plan reopen N --reason "<what is wrong>"`)
	}
	n := v.Plan.Stored().Get(id)
	if n == nil {
		return "", fmt.Errorf("no step %s: dunctl plan show lists them", id)
	}
	count := h.Reopens(id)
	if err := h.ReopenCheck(n); err != nil {
		return "", err
	}
	switch n.Status {
	case taskgraph.Dropped:
		return "", fmt.Errorf("step %s is dropped", id)
	case taskgraph.Blocked:
		return "", h.ReopenBlocked(id)
	}
	h.ReopenStop(id)
	if count >= MaxReopens {
		why := fmt.Sprintf("sent back %d times; the last reason: %s", count, reason)
		err := v.Plan.Edit(ctx, func(p *taskgraph.Graph) error {
			// A done step goes back through todo: done cannot go to
			// blocked by the transitions table.
			if n := p.Get(id); n != nil && n.Status == taskgraph.Done {
				if err := planfile.SetStatus(p, id, taskgraph.Todo, ""); err != nil {
					return err
				}
			}
			return planfile.SetStatus(p, id, taskgraph.Blocked, why)
		})
		if err != nil {
			return "", err
		}
		return h.ReopenCapped(id, why), nil
	}
	if n.Status == taskgraph.Done {
		if err := v.Plan.Edit(ctx, func(p *taskgraph.Graph) error { return planfile.SetStatus(p, id, taskgraph.Todo, "") }); err != nil {
			return "", err
		}
	}
	return h.ReopenSend(ctx, id, reason, count)
}

// ParseImport reads a plan text for import: every problem at once, with
// its line, and nothing imported on any; a plan with no steps is refused.
// The graph is merged into an empty plan (planfile.Merge), ready to save.
func ParseImport(text string) (*taskgraph.Graph, string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, "", errors.New("plan import: the plan is empty")
	}
	g, pre, probs := planfile.ParsePreamble(text)
	if len(probs) > 0 {
		return nil, "", fmt.Errorf("plan import: %d problem(s), nothing imported:\n%w", len(probs), planfile.Problems(probs))
	}
	if len(g.Nodes) == 0 {
		return nil, "", errors.New("plan import: the plan has no steps (\"## <id> [ ] <title>\" starts one)\n" + planfile.Form)
	}
	return planfile.Merge(nil, g), pre, nil
}

// CheckReplace refuses an import over a plan that has steps already,
// unless replace.
func CheckReplace(stored *taskgraph.Graph, replace bool) error {
	if n := len(stored.Nodes); n > 0 && !replace {
		return fmt.Errorf("this session's plan has %d step(s) already; --replace replaces it (dunctl plan import <file> --replace)", n)
	}
	return nil
}
