package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/leanplan"
)

// Plan hand-off (docs/plan-format.md, Carl 2026-11-28): a plan written
// outside the session (another agent, a seed plan of an eval) becomes the
// session's plan, and the session's end writes what came of it as JSON.
//
// In: `dun --plan <file>` (at start), `dunctl plan import <file>` (the
// socket's plan.import) and the engine's control command plan-import (a
// dund client's: cmd/dun servers.go). Each is LeanPlanImport.
//
// Out: LeanWriteResult, at the session's end (Close), when conduct sees
// every step closed, and on `dunctl plan result`.

// LeanPlanImport makes text the session's plan. path is the file it came
// from ("" none: the result then goes to the plan dir). Every problem of
// the text is reported at once, with its line. A plan that has steps
// already is kept unless replace; a replace is refused while a child works
// a step.
func (h *Harness) LeanPlanImport(text, path string, replace bool) (string, error) {
	return h.leanImport(text, path, replace, false)
}

// leanImport is LeanPlanImport; quiet leaves out its aside (a caller that
// tells the model itself: legacyresume.go).
func (h *Harness) leanImport(text, path string, replace, quiet bool) (string, error) {
	r := h.leanRoot()
	if strings.TrimSpace(text) == "" {
		return "", errors.New("plan import: the plan is empty")
	}
	g, pre, probs := leanplan.ParsePreamble(text)
	if len(probs) > 0 {
		return "", fmt.Errorf("plan import: %d problem(s), nothing imported:\n%w", len(probs), leanplan.Problems(probs))
	}
	if len(g.Nodes) == 0 {
		return "", errors.New("plan import: the plan has no steps (\"## <id> [ ] <title>\" starts one)\n" + leanplan.Form)
	}
	if path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	r.lean.mu.Lock()
	stored := r.leanStored()
	if n := len(stored.Nodes); n > 0 && !replace {
		r.lean.mu.Unlock()
		return "", fmt.Errorf("this session's plan has %d step(s) already; --replace replaces it (dunctl plan import <file> --replace)", n)
	}
	r.lean.mu.Unlock()
	if replace {
		for _, n := range stored.Nodes {
			if r.leanStepHasChild(n.ID) {
				return "", fmt.Errorf("step %s has a working sub-agent: dunctl agent stop %s first, then replace the plan", n.ID, n.ID)
			}
		}
	}
	next := leanplan.Merge(nil, g)
	r.lean.mu.Lock()
	r.leanSetPreamble(pre)
	err := r.leanSave(next, "")
	if err == nil {
		r.lean.importPath = path
		r.lean.stats, r.lean.finished, r.lean.endWritten = nil, false, false
		r.lean.steps = nil
		r.lean.linted = nil
	}
	r.lean.mu.Unlock()
	if err != nil {
		return "", err
	}
	r.leanRelease()
	from := "the plan"
	if path != "" {
		from = path
	}
	how := "dunctl plan show lists it."
	if r.leanConductOn() {
		how = "Conductor mode: dun gives each ready step to a sub-agent; their reports arrive as notices."
	}
	out := fmt.Sprintf("Imported %d step(s) from %s as this session's plan ($DUN_PLAN). %s", len(next.Nodes), from, how)
	if !quiet {
		r.AsideWith("[plan] "+out, AsideOpts{Key: "plan-import", Tag: "plan"})
	}
	r.leanSettle()
	return out + r.leanReadyLine() + r.leanLint(), nil
}

// leanResultPath is where the result file goes: DUN_PLAN_RESULT, else beside
// the imported file (<name>.result.json: plan.md's is plan.result.json),
// else <plan dir>/plan.result.json.
func (r *Harness) leanResultPath() string {
	if p := os.Getenv("DUN_PLAN_RESULT"); p != "" {
		return p
	}
	r.lean.mu.Lock()
	src := r.lean.importPath
	r.lean.mu.Unlock()
	if src != "" {
		return strings.TrimSuffix(src, filepath.Ext(src)) + ".result.json"
	}
	return filepath.Join(r.leanPlanDir(), "plan.result.json")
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

// LeanPlanResult is the result as it stands.
func (h *Harness) LeanPlanResult(reason string) PlanResult {
	r := h.leanRoot()
	pl := r.leanPlanNow()
	// A child still alive: its latest measures.
	r.lean.mu.Lock()
	type live struct {
		run *stepRun
		num int
	}
	var lives []live
	for _, s := range r.lean.stats {
		for _, run := range s.runs {
			lives = append(lives, live{run, run.Child})
		}
	}
	r.lean.mu.Unlock()
	for _, l := range lives {
		if sa := r.agentByID(l.num); sa != nil {
			sa.track.mu.Lock()
			u, rounds, reads, rereads := sa.track.usage, sa.track.rounds, sa.track.reads, sa.track.rereads
			cost := sa.track.stepCost()
			sa.track.mu.Unlock()
			r.lean.mu.Lock()
			if rounds >= l.run.Rounds {
				l.run.Tokens, l.run.Rounds, l.run.Reads, l.run.Rereads = tokensOf(u), rounds, reads, rereads
				l.run.setCost(cost)
			}
			r.lean.mu.Unlock()
		}
	}
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	out := PlanResult{Version: 1, Reason: reason, WrittenAt: time.Now().UTC(), Session: r.SessionID(), Plan: r.lean.importPath,
		Goal: pl.Goal, Conduct: r.leanConductOn(), SubContext: r.leanSubContext(), Steps: []ResultStep{}}
	if out.Conduct {
		out.ConductMax, out.Isolation = r.leanConductMax(), r.leanConductIso()
	}
	out.Totals.Main = tokensOf(r.lean.rootUsage)
	var all costSum
	byModel := map[string]*ModelStepTotals{}
	var modelOrder []string
	for _, n := range pl.Nodes {
		rs := ResultStep{ID: n.ID, Title: n.Title, Status: string(n.Status), Effort: n.Effort, DoneWhen: n.DoneWhen,
			Account: n.Account, Report: n.Result}
		if n.Status == taskgraph.Blocked || n.Status == taskgraph.Dropped {
			rs.Reason = n.Why
		}
		if s := r.lean.stats[n.ID]; s != nil {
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

// LeanWriteResult writes the result file (path "" is leanResultPath) and
// returns its path.
func (h *Harness) LeanWriteResult(reason, path string) (string, error) {
	r := h.leanRoot()
	if path == "" {
		path = r.leanResultPath()
	} else if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	b, err := json.MarshalIndent(r.LeanPlanResult(reason), "", "  ")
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

// leanEnd writes the result file as the session ends (Close), once, when
// the plan has steps.
func (h *Harness) leanEnd() {
	if h.parent != nil {
		return
	}
	h.lean.mu.Lock()
	done := h.lean.endWritten
	h.lean.endWritten = true
	h.lean.mu.Unlock()
	if done || len(h.leanPlanNow().Nodes) == 0 {
		return
	}
	_, _ = h.LeanWriteResult("end", "")
}
