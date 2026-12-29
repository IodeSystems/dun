package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/budget"
	"github.com/iodesystems/dun/internal/fsutil"
)

// The session's one budget (internal/budget; docs/sessions.md "Budgets",
// docs/decisions.md "One budget"): turns, wall time and cost, set with
// /budget. Each limit stops the run and reports back when it is reached,
// through the path that already did so:
//
//   - turns: the cap of a run dun drives itself (until.go untilCapOf):
//     an /until run's "turns N" (kept, as an alias), else this budget's
//     turns, else 20. Reached, the run stops with the turns as the reason.
//     A person's own message is not a run's turn to refuse.
//   - wall time: the session's deadline (deadline.go): /limits deadline
//     and --deadline are aliases. The model is warned at 50/75/90%; at it
//     the run stops and the model writes a status.
//   - cost: the session's spend in USD, every model's (its sub-agents and
//     side calls too), on the spend meter (spendmeter.SetSessionBudget):
//     a cost that crosses it stops the run with the budget as the reason,
//     said once per budget (cmd/dun gateUsage), and every turn checks it
//     before its first request (budgetRefusal). /context config --budget,
//     the per-model budget it folds in, is the default for a session that
//     sets none: saved with the model, as before.
//
// Kept beside the session (<session>.budget.json): a resumed engine has
// the same limits, its deadline at the same time, and its meter seeded
// from the ledger (cmd/dun) counts the spend so far.

type sessionBudget struct {
	mu     sync.Mutex
	loaded bool
	// turns: the budget's turns, used when an /until names none.
	turns int
	// cost: the session's own cost budget; costSet: it was given (0 then
	// is none, over the model's saved one).
	cost    float64
	costSet bool
}

type budgetDisk struct {
	Turns     int     `json:"turns,omitempty"`
	Cost      float64 `json:"cost,omitempty"`
	CostSet   bool    `json:"cost_set,omitempty"`
	WallAt    string  `json:"wall_at,omitempty"`    // RFC3339; the deadline set by /budget or /limits
	WallStart string  `json:"wall_start,omitempty"` // when it was set
	WallOff   bool    `json:"wall_off,omitempty"`   // set to none, over --deadline
}

func budgetFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".budget.json"
}

// budgetLoad reads the sidecar once (root): the turns and the cost, and a
// deadline set in the session, put back in force.
func (h *Harness) budgetLoad() {
	b := &h.sbud
	b.mu.Lock()
	if b.loaded {
		b.mu.Unlock()
		return
	}
	b.loaded = true
	var d budgetDisk
	ok := false
	if f := h.cfg.SessionFile; f != "" {
		if raw, err := os.ReadFile(budgetFile(f)); err == nil && json.Unmarshal(raw, &d) == nil {
			ok = true
		}
	}
	if ok {
		b.turns, b.cost, b.costSet = d.Turns, d.Cost, d.CostSet
	}
	b.mu.Unlock()
	dl := &h.deadline
	if !ok || (d.WallAt == "" && !d.WallOff) {
		// A deadline from --deadline or DUN_DEADLINE (a plan's time
		// budget: planspawn.go) is the session's from its first start:
		// kept, so a restarted engine does not count it again from zero.
		if !h.cfg.Deadline.IsZero() && h.cfg.SessionFile != "" {
			dl.mu.Lock()
			dl.set, dl.at, dl.start = true, h.cfg.Deadline, h.cfg.DeadlineStart
			dl.mu.Unlock()
			h.budgetSave()
		}
		return
	}
	at, _ := time.Parse(time.RFC3339, d.WallAt)
	start, _ := time.Parse(time.RFC3339, d.WallStart)
	switch {
	case d.WallOff:
		dl.mu.Lock()
		dl.set, dl.at, dl.start = true, time.Time{}, time.Time{}
		dl.mu.Unlock()
	case !at.IsZero():
		dl.mu.Lock()
		dl.set, dl.at, dl.start = true, at, start
		dl.mu.Unlock()
	}
}

// budgetSave writes the sidecar (root).
func (h *Harness) budgetSave() {
	r := h
	f := r.cfg.SessionFile
	if f == "" {
		return
	}
	r.sbud.mu.Lock()
	d := budgetDisk{Turns: r.sbud.turns, Cost: r.sbud.cost, CostSet: r.sbud.costSet}
	r.sbud.mu.Unlock()
	dl := &r.deadline
	dl.mu.Lock()
	if dl.set {
		if dl.at.IsZero() {
			d.WallOff = true
		} else {
			d.WallAt, d.WallStart = dl.at.UTC().Format(time.RFC3339), dl.start.UTC().Format(time.RFC3339)
		}
	}
	dl.mu.Unlock()
	if d == (budgetDisk{}) {
		_ = os.Remove(budgetFile(f))
		return
	}
	b, _ := json.Marshal(d)
	_ = fsutil.WriteAtomic(budgetFile(f), append(b, '\n'), 0o600)
}

// budgetTurns is the budget's turns (0 none): the cap of an /until run
// that names none.
func (h *Harness) budgetTurns() int {
	r := h
	r.budgetLoad()
	r.sbud.mu.Lock()
	defer r.sbud.mu.Unlock()
	return r.sbud.turns
}

// costBudget is the session's cost budget in USD (0 none): its own, else
// the model's saved one (/context config --budget).
func (h *Harness) costBudget() float64 {
	r := h
	r.budgetLoad()
	r.sbud.mu.Lock()
	own, set := r.sbud.cost, r.sbud.costSet
	r.sbud.mu.Unlock()
	if set {
		return own
	}
	return modelBudget()
}

// applyCostBudget puts the cost budget in force on the spend meter.
func (h *Harness) applyCostBudget() {
	r := h
	if r.cfg.Spend == nil {
		return
	}
	r.cfg.Spend.SetSessionBudget(r.costBudget())
}

// Budget is the session's budget in force: the turns of a run (an
// /until's own, else the budget's), the wall time (the deadline's, from
// when it was set) and the cost.
func (h *Harness) Budget() budget.Limits {
	r := h
	r.budgetLoad()
	var l budget.Limits
	r.until.mu.Lock()
	if c := untilHas(r.until.conds, UntilTurns); c != nil {
		l.Turns = c.N
	}
	r.until.mu.Unlock()
	if l.Turns == 0 {
		l.Turns = r.budgetTurns()
	}
	if at, start := r.deadlineWindow(); !at.IsZero() {
		l.Wall = at.Sub(start)
	}
	l.Cost = r.costBudget()
	return l
}

// budgetUsed is what the session has used of it: the run's turns, the
// time since the deadline was set, the spend so far.
func (h *Harness) budgetUsed() budget.Used {
	r := h
	var u budget.Used
	r.until.mu.Lock()
	u.Turns = r.until.turn
	r.until.mu.Unlock()
	if at, start := r.deadlineWindow(); !at.IsZero() {
		u.Wall = r.deadlineNow().Sub(start)
	}
	if r.cfg.Spend != nil {
		u.Cost, u.CostKnown = r.cfg.Spend.SessionSpendUSD()
	}
	return u
}

// budgetUsage is /budget's argument form.
const budgetUsage = "usage: /budget [" + budget.Usage + "]"

// BudgetCmd is /budget: bare, the budget and what is used of it; else the
// limits it names (turns, time, cost), each replacing the one in force;
// off clears them all. A change re-arms the limit: the run may go on, and
// reaching the new one is reported again.
func (h *Harness) BudgetCmd(action string) (string, error) {
	r := h
	r.budgetLoad()
	action = strings.TrimSpace(action)
	if action == "" {
		return r.budgetStatus(), nil
	}
	l, set, err := budget.Parse(action)
	if err != nil {
		return "", fmt.Errorf("%v\n%s", err, budgetUsage)
	}
	if !set.Any() {
		return "", fmt.Errorf("%s", budgetUsage)
	}
	if err := r.setBudget(l, set); err != nil {
		return "", err
	}
	return r.budgetStatus(), nil
}

// setBudget puts the limits set names in force.
func (h *Harness) setBudget(l budget.Limits, set budget.Set) error {
	if set.Turns {
		if l.Turns > untilMaxTurns {
			return fmt.Errorf("turns %d: at most %d", l.Turns, untilMaxTurns)
		}
		// An /until's own turns is this budget's turns: kept one.
		u := &h.until
		u.mu.Lock()
		if c := untilHas(u.conds, UntilTurns); c != nil {
			if l.Turns > 0 {
				c.N = l.Turns
			} else {
				var keep []UntilCond
				for _, x := range u.conds {
					if x.Kind != UntilTurns {
						keep = append(keep, x)
					}
				}
				u.conds = keep
			}
			h.untilSave(u)
		}
		u.mu.Unlock()
		h.sbud.mu.Lock()
		h.sbud.turns = l.Turns
		h.sbud.mu.Unlock()
		h.untilChanged()
	}
	if set.Wall {
		arg := "off"
		if l.Wall > 0 {
			arg = l.Wall.String()
		}
		if _, err := h.DeadlineCmd(arg); err != nil {
			return err
		}
	}
	if set.Cost {
		h.sbud.mu.Lock()
		h.sbud.cost, h.sbud.costSet = l.Cost, true
		h.sbud.mu.Unlock()
		h.applyCostBudget()
	}
	h.budgetSave()
	return nil
}

// TreeSpendLink is dund's tree_spend: the reported spend in USD of every
// session under this one by SpawnedBy (docs/sessions.md "A tree's"); ok
// false when none reported.
type TreeSpendLink interface {
	TreeSpend(ctx context.Context) (spent float64, ok bool, err error)
}

// treeSpendWait bounds /budget's ask of dund: it answers from memory.
const treeSpendWait = 5 * time.Second

// budgetStatus is the budget in words, against what is used: the cost
// against its tree's spend (dund checks it), the sessions it started
// beside it when they spent. Off the input reader: it may ask dund.
func (h *Harness) budgetStatus() string {
	l := h.Budget()
	u := h.budgetUsed()
	under := 0.0
	if link, ok := h.cfg.Peers.(TreeSpendLink); ok && l.Cost > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), treeSpendWait)
		v, known, err := link.TreeSpend(ctx)
		cancel()
		if err == nil && known && v > 0 {
			under = v
			u.Cost, u.CostKnown = u.Cost+v, true
		}
	}
	out := "budget: " + l.Line(u)
	if under > 0 {
		out += " (the sessions it started " + budget.Money(under) + " of it)"
	}
	if l.Cost > 0 {
		h.sbud.mu.Lock()
		own := h.sbud.costSet
		h.sbud.mu.Unlock()
		if !own {
			out += " (the cost is the model's, /context config --budget)"
		}
	}
	if l.None() {
		out += " · " + strings.TrimPrefix(budgetUsage, "usage: ")
	}
	return out
}
