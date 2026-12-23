package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

// Plan hand-off (docs/plan-format.md, Carl 2026-11-28): a plan written
// outside the session (another agent, a seed plan of an eval) becomes the
// session's plan, and the session's end writes what came of it as JSON.
//
// In: `dun --plan <file>` (at start), `dunctl plan import <file>` (the
// socket's plan.import) and the engine's control command plan-import (a
// dund client's: cmd/dun servers.go). Each is PlanImport.
//
// Out: WriteResult, at the session's end (Close), when conduct sees
// every step closed, and on `dunctl plan result`.

// PlanImport makes text the session's plan. path is the file it came
// from ("" none: the result then goes to the plan dir). Every problem of
// the text is reported at once, with its line. A plan that has steps
// already is kept unless replace; a replace is refused while a child works
// a step.
func (h *Harness) PlanImport(text, path string, replace bool) (string, error) {
	r := h.root()
	next, pre, err := plansvc.ParseImport(text)
	if err != nil {
		return "", err
	}
	if path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	r.control.mu.Lock()
	stored := r.stored()
	if err := plansvc.CheckReplace(stored, replace); err != nil {
		r.control.mu.Unlock()
		return "", err
	}
	r.control.mu.Unlock()
	if replace {
		for _, n := range stored.Nodes {
			if r.stepHasChild(n.ID) {
				return "", fmt.Errorf("step %s has a working sub-agent: dunctl agent stop %s first, then replace the plan", n.ID, n.ID)
			}
		}
	}
	if replace {
		plansvc.KeepDropped(stored, next) // a removed step keeps its history, dropped
	}
	r.control.mu.Lock()
	r.setPreamble(pre)
	err = r.save(next, "")
	if err == nil {
		r.control.importPath = path
		r.control.stats, r.control.finished, r.control.endWritten = nil, false, false
		r.control.steps = nil
		r.control.linted = nil
	}
	r.control.mu.Unlock()
	if err != nil {
		return "", err
	}
	r.release()
	from := "the plan"
	if path != "" {
		from = path
	}
	how := "dunctl plan show lists it."
	if r.conductOn() {
		how = "Conductor mode: dun gives each ready step to a sub-agent; their reports arrive as notices."
	}
	out := fmt.Sprintf("Imported %d step(s) from %s as this session's plan ($DUN_PLAN). %s", len(next.Nodes), from, how)
	r.AsideWith("[plan] "+out, AsideOpts{Key: "plan-import", Tag: "plan"})
	r.settlePlan()
	return out + r.readyLine() + r.importAsks(h, next) + r.lint(), nil
}

// importAsks hands each ask the imported plan writes on a step blocked by
// you (an ask: line) to dund, as a save of the plan file does (planFileAsk):
// without it the step reads "waiting on you" and no one is asked. A child's
// import asks nothing, as its writes do not. "" when all were kept, else a
// line for each that was not.
func (r *Harness) importAsks(h *Harness, g *taskgraph.Graph) string {
	if h != r {
		return ""
	}
	var b strings.Builder
	for _, n := range g.Nodes {
		if planfile.AskKey(n) == "" || !plansvc.AsksPerson(n) {
			continue
		}
		if res := r.planFileAsk(n.ID); res != "" {
			b.WriteString("\n" + res)
		}
	}
	return b.String()
}

// resultPath is where the result file goes: DUN_PLAN_RESULT, else beside
// the imported file (<name>.result.json: plan.md's is plan.result.json),
// else <plan dir>/plan.result.json.
func (r *Harness) resultPath() string {
	if p := os.Getenv("DUN_PLAN_RESULT"); p != "" {
		return p
	}
	r.control.mu.Lock()
	src := r.control.importPath
	r.control.mu.Unlock()
	if src != "" {
		return strings.TrimSuffix(src, filepath.Ext(src)) + ".result.json"
	}
	return filepath.Join(r.planDir(), "plan.result.json")
}

// PlanResult is the result file (docs/plan-format.md "Result file").
type PlanResult struct {
	Version    int          `json:"version"`
	Reason     string       `json:"reason"` // end, finish, command
	WrittenAt  time.Time    `json:"written_at"`
	Session    string       `json:"session"`
	Plan       string       `json:"plan,omitempty"` // the imported file
	Goal       string       `json:"goal,omitempty"`
	Conduct    bool         `json:"conduct"`
	ConductMax int          `json:"conduct_max,omitempty"`
	Isolation  string       `json:"isolation,omitempty"`
	SubContext string       `json:"sub_context"`
	Steps      []ResultStep `json:"steps"`
	Totals     ResultTotals `json:"totals"`
}

// ResultStep is one step in the result file.
type ResultStep struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Effort   string `json:"effort,omitempty"`
	DoneWhen string `json:"done_when"`
	// Account (done) or Reason (blocked, dropped).
	Account string `json:"account,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// By: "sub-agent" (a child ran it), "main" (the parent's own), "" neither.
	By string `json:"by"`
	// Summary is the last report's first line, Report its saved path.
	Summary string     `json:"summary,omitempty"`
	Report  string     `json:"report,omitempty"`
	Check   *stepCheck `json:"check,omitempty"`
	// Tokens are its runs' and the parent's while it was the parent's.
	Tokens StepTokens `json:"tokens"`
	Rounds int        `json:"rounds"`
	// Cost is its runs' reported costs summed (nil: no run has one; the
	// runs' own cost fields say which). CostCurrency is theirs, "mixed"
	// with a nil Cost when they differ; CostUnknown counts the runs with no
	// reported cost.
	Cost         *float64 `json:"cost,omitempty"`
	CostCurrency string   `json:"cost_currency,omitempty"`
	CostUnknown  int      `json:"cost_unknown_runs,omitempty"`
	// SincePrev: when the main session closed the step, what it spent since
	// the previous close (or the import); counts work done before the step
	// was started. Tokens and Rounds stay the while-doing figures.
	SincePrev       *StepTokens `json:"since_prev,omitempty"`
	SincePrevRounds int         `json:"since_prev_rounds,omitempty"`
	Reopens         int         `json:"reopens"`
	ReopenReasons   []string    `json:"reopen_reasons,omitempty"`
	FilesChanged    []string    `json:"files_changed,omitempty"`
	Deviations      []string    `json:"deviations,omitempty"`
	Runs            []stepRun   `json:"runs,omitempty"`
}

// ResultTotals sums the steps, and the session's tokens: the parent's
// whole session (Main) and every child's (Sub).
type ResultTotals struct {
	Steps   int        `json:"steps"`
	Done    int        `json:"done"`
	Open    int        `json:"open"`
	Blocked int        `json:"blocked"`
	Dropped int        `json:"dropped"`
	Reopens int        `json:"reopens"`
	Rounds  int        `json:"rounds"`
	Main    StepTokens `json:"main_tokens"`
	Sub     StepTokens `json:"sub_tokens"`
	Tokens  StepTokens `json:"tokens"`
	// Cost sums the children's reported costs (Sub's tokens' price); nil
	// when none reported one. CostUnknown counts the runs that reported
	// none: their tokens are in Sub and not in Cost. ByModel splits the same
	// by model, "provider/model" ("model" with no provider).
	Cost         *float64          `json:"cost,omitempty"`
	CostCurrency string            `json:"cost_currency,omitempty"`
	CostUnknown  int               `json:"cost_unknown_runs,omitempty"`
	ByModel      []ModelStepTotals `json:"by_model,omitempty"`
}

// ModelStepTotals is the children's work on one model.
type ModelStepTotals struct {
	Model       string     `json:"model"`
	Runs        int        `json:"runs"`
	Tokens      StepTokens `json:"tokens"`
	Cost        *float64   `json:"cost,omitempty"`
	CostUnknown int        `json:"cost_unknown_runs,omitempty"`
}

// costSum adds run costs in one currency; a second currency makes the sum
// unknown ("mixed").
type costSum struct {
	amount  float64
	cur     string
	have    bool
	mixed   bool
	unknown int
}

func (c *costSum) add(r *stepRun) {
	if r.Cost == nil {
		c.unknown++
		return
	}
	if c.have && c.cur != r.CostCurrency {
		c.mixed = true
	}
	c.have, c.cur = true, r.CostCurrency
	c.amount += *r.Cost
}

func (c *costSum) value() (*float64, string) {
	switch {
	case c.mixed:
		return nil, "mixed"
	case c.have:
		v := c.amount
		return &v, c.cur
	}
	return nil, ""
}

// PlanResult is the result as it stands.
func (h *Harness) PlanResult(reason string) PlanResult {
	r := h.root()
	pl := r.currentPlan()
	// A child still alive: its latest measures.
	r.control.mu.Lock()
	type live struct {
		run *stepRun
		num int
	}
	var lives []live
	for _, s := range r.control.stats {
		for _, run := range s.runs {
			lives = append(lives, live{run, run.Child})
		}
	}
	r.control.mu.Unlock()
	for _, l := range lives {
		if sa := r.agentByID(l.num); sa != nil {
			sa.track.mu.Lock()
			u, rounds, reads, rereads := sa.track.usage, sa.track.rounds, sa.track.reads, sa.track.rereads
			cost := sa.track.stepCost()
			sa.track.mu.Unlock()
			r.control.mu.Lock()
			if rounds >= l.run.Rounds {
				l.run.Tokens, l.run.Rounds, l.run.Reads, l.run.Rereads = tokensOf(u), rounds, reads, rereads
				l.run.setCost(cost)
			}
			r.control.mu.Unlock()
		}
	}
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	out := PlanResult{Version: 1, Reason: reason, WrittenAt: time.Now().UTC(), Session: r.SessionID(), Plan: r.control.importPath,
		Goal: pl.Goal, Conduct: r.conductOn(), SubContext: r.subContext(), Steps: []ResultStep{}}
	if out.Conduct {
		out.ConductMax, out.Isolation = r.conductMax(), r.conductIso()
	}
	out.Totals.Main = tokensOf(r.control.rootUsage)
	var all costSum
	byModel := map[string]*ModelStepTotals{}
	var modelOrder []string
	for _, n := range pl.Nodes {
		rs := ResultStep{ID: n.ID, Title: n.Title, Status: string(n.Status), Effort: n.Effort, DoneWhen: n.DoneWhen,
			Account: n.Account, Report: n.Result}
		if n.Status == taskgraph.Blocked || n.Status == taskgraph.Dropped {
			rs.Reason = n.Why
		}
		if s := r.control.stats[n.ID]; s != nil {
			rs.Tokens, rs.Rounds = s.main, s.mainRounds
			if s.mainRounds > 0 {
				rs.By = "main"
			}
			if s.closedMain {
				sp := s.sincePrev
				rs.SincePrev, rs.SincePrevRounds = &sp, s.sincePrevRounds
				if rs.By == "" {
					rs.By = "main"
				}
			}
			var sc costSum
			for _, run := range s.runs {
				sc.add(run)
				all.add(run)
				key := run.Model
				if run.Provider != "" {
					key = run.Provider + "/" + run.Model
				}
				m := byModel[key]
				if m == nil {
					m = &ModelStepTotals{Model: key}
					byModel[key] = m
					modelOrder = append(modelOrder, key)
				}
				m.Runs++
				m.Tokens = m.Tokens.add(run.Tokens)
				if run.Cost == nil {
					m.CostUnknown++
				} else {
					v := *run.Cost
					if m.Cost != nil {
						v += *m.Cost
					}
					m.Cost = &v
				}
				rs.By = "sub-agent"
				rs.Tokens = rs.Tokens.add(run.Tokens)
				rs.Rounds += run.Rounds
				rs.Summary = run.Summary
				rs.FilesChanged = mergeList(rs.FilesChanged, run.FilesChanged)
				rs.Deviations = append(rs.Deviations, run.Deviations...)
				rs.Runs = append(rs.Runs, *run)
				out.Totals.Sub = out.Totals.Sub.add(run.Tokens)
			}
			rs.Cost, rs.CostCurrency = sc.value()
			rs.CostUnknown = sc.unknown
			rs.Reopens, rs.ReopenReasons = len(s.reopens), append([]string(nil), s.reopens...)
			if s.check != nil {
				c := *s.check
				rs.Check = &c
			}
		}
		out.Totals.Steps++
		switch n.Status {
		case taskgraph.Done:
			out.Totals.Done++
		case taskgraph.Blocked:
			out.Totals.Blocked++
		case taskgraph.Dropped:
			out.Totals.Dropped++
		default:
			out.Totals.Open++
		}
		out.Totals.Reopens += rs.Reopens
		out.Totals.Rounds += rs.Rounds
		out.Steps = append(out.Steps, rs)
	}
	out.Totals.Tokens = out.Totals.Main.add(out.Totals.Sub)
	out.Totals.Cost, out.Totals.CostCurrency = all.value()
	out.Totals.CostUnknown = all.unknown
	for _, k := range modelOrder {
		out.Totals.ByModel = append(out.Totals.ByModel, *byModel[k])
	}
	return out
}

func mergeList(a, b []string) []string {
	for _, x := range b {
		found := false
		for _, y := range a {
			found = found || x == y
		}
		if !found {
			a = append(a, x)
		}
	}
	return a
}

// WriteResult writes the result file (path "" is resultPath) and
// returns its path.
func (h *Harness) WriteResult(reason, path string) (string, error) {
	r := h.root()
	if path == "" {
		path = r.resultPath()
	} else if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	b, err := json.MarshalIndent(r.PlanResult(reason), "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := fsutil.WriteAtomic(path, append(b, '\n'), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// end writes the result file as the session ends (Close), once, when
// the plan has steps.
func (h *Harness) end() {
	if h.parent != nil {
		return
	}
	h.control.mu.Lock()
	done := h.control.endWritten
	h.control.endWritten = true
	h.control.mu.Unlock()
	if done || len(h.currentPlan().Nodes) == 0 {
		return
	}
	_, _ = h.WriteResult("end", "")
}
