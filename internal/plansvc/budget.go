package plansvc

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/budget"

	"github.com/iodesystems/dun/proto"
)

// The spend budget (docs/sessions.md "Budgets"). A plan whose reported
// spend reaches its budget pauses: its /until run is turned off, its
// deliveries wait, its agent gives its slot back once its turn ends, and
// an ask goes to the person with three options: Add $X, Stop the plan,
// Keep going this once. The spend is the cost the gateway reports; dun
// prices nothing itself, so a model that reports no cost cannot trip it,
// and the plan's row says "spend unknown".

// The knobs' defaults (the plans limit: harness nudges.go reads them).
const (
	// DefaultRunning: plan owners run at once. Open plans have no cap
	// (Carl 2026-12-16: "collect my obligations on slack, and end up with
	// 16 tasks that need resolving"): an owner asleep is files, not a
	// process. What bounds them is a model's throughput and spend.
	DefaultRunning = 3
	// DefaultBudgetCents: a spawned plan's budget when none is given, $2.
	DefaultBudgetCents = 200
)

// Why a plan is paused (Budget.Paused).
const (
	PausedBudget  = "budget"  // its spend reached its budget: the ask is open
	PausedStopped = "stopped" // the person stopped it at its budget
)

// Budget is one owner's spend and its budget, as its host keeps it (the
// JSON is dund's registry record's fields, flat).
type Budget struct {
	// Limit is the budget in USD (0: none); Add what "Add $X" adds (the
	// budget it was spawned with).
	Limit float64 `json:"budget,omitempty"`
	Add   float64 `json:"budget_add,omitempty"`
	// Once: the person said go on this once, until the owner next gives
	// its slot back.
	Once bool `json:"budget_once,omitempty"`
	// Paused is PausedBudget, PausedStopped or "".
	Paused string `json:"plan_paused,omitempty"`
	// Spent is the spend its agent last reported (nil: none reported);
	// SpendUnknown: calls were made and none reported a cost.
	Spent        *float64 `json:"spent,omitempty"`
	SpendUnknown bool     `json:"spend_unknown,omitempty"`
	// tree is the spend of its tree (its own and its children's) at the
	// last Over: the ask's figure. Not kept: the host sums it each time.
	tree float64
}

// NewBudget is a budget of limit USD (0 none).
func NewBudget(limit float64) Budget { return Budget{Limit: limit, Add: limit} }

// usdCost: a cost in this currency is the gateway's USD (reported, or its
// estimate).
func usdCost(cur string) bool { return cur == llm.CurrencyUSD || cur == llm.CurrencyUSDEstimate }

// Note keeps the spend an agent's spend event reports, and trips the
// budget at its own spend (Over): true when this note paused the plan.
// A host that knows the owner's tree (dund) calls Over again with the
// tree's spend; the tree's is never less than the owner's own.
func (b *Budget) Note(p *proto.Spend) (tripped bool) {
	if p == nil {
		return false
	}
	if p.Session != nil && usdCost(p.Currency) {
		v := *p.Session
		b.Spent, b.SpendUnknown = &v, false
	} else if p.Calls > 0 && p.CostedCalls == 0 {
		b.SpendUnknown = true
	}
	own := 0.0
	if b.Spent != nil {
		own = *b.Spent
	}
	return b.Over(max(own, b.tree))
}

// Over trips the budget at tree, the spend of the owner's tree: true
// when this call paused the plan (the host turns its run off and asks:
// Ask).
func (b *Budget) Over(tree float64) (tripped bool) {
	b.tree = tree
	if b.Limit > 0 && b.Paused == "" && !b.Once && tree >= b.Limit {
		b.Paused = PausedBudget
		return true
	}
	return false
}

// Released is the owner giving its slot back: "this once" ends with it.
func (b *Budget) Released() { b.Once = false }

// spent is what the ask says was spent: its tree's at the last Over,
// else its own.
func (b Budget) spent() float64 {
	own := 0.0
	if b.Spent != nil {
		own = *b.Spent
	}
	return max(own, b.tree)
}

func (b Budget) add() float64 {
	if b.Add > 0 {
		return b.Add
	}
	return b.Limit
}

// The budget ask's choices.
const (
	BudgetStop = "Stop the plan"
	BudgetOnce = "Keep going this once"
)

// BudgetAddLabel is the "Add $X" choice.
func BudgetAddLabel(add float64) string { return "Add $" + Money(add) }

// Money is an amount in USD as the person reads it: "2", "0.42".
func Money(v float64) string {
	if v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	return fmt.Sprintf("%.2f", v)
}

// Ask is the budget ask for session's plan (its goal): the person's
// three options.
func (b Budget) Ask(session, goal string, at time.Time) proto.StepAsk {
	add := b.add()
	return proto.StepAsk{Session: session, Step: proto.BudgetStep, StepTitle: "its spend budget", Goal: goal,
		Kind: proto.AskChoose, Budget: true, At: at.UTC().Format(time.RFC3339),
		Question: fmt.Sprintf("This plan and the sessions it started have spent $%s of its $%s budget, as the gateway reports it. It is paused: go on?", Money(b.spent()), Money(b.Limit)),
		Options: []proto.StepAskOption{
			{Label: BudgetAddLabel(add), Detail: fmt.Sprintf("the budget becomes $%s, and the plan goes on", Money(b.Limit+add))},
			{Label: BudgetStop, Detail: "it does no more work; its steps stay as they are"},
			{Label: BudgetOnce, Detail: "it goes on until its run stops; past the budget, its next start asks again"},
		}}
}

// BudgetOutcome is what an answer to the budget ask does: Stop, the plan
// does no more work (the host ends its run and tells its originator
// StopWord); else Message goes to the owner, after its run is started
// again. Sent is what the person is told was sent.
type BudgetOutcome struct {
	Stop     bool
	Message  string
	StopWord string
	Sent     string
}

// CheckChoice refuses a choice that is not one of the ask's.
func (b Budget) CheckChoice(choice string) error {
	switch choice {
	case BudgetAddLabel(b.add()), BudgetStop, BudgetOnce:
		return nil
	}
	return fmt.Errorf("pick one: %s, %s or %s", BudgetAddLabel(b.add()), BudgetStop, BudgetOnce)
}

// Sent is the line a choice is shown as.
func budgetSent(choice string) string { return fmt.Sprintf("the plan's budget: you chose %q", choice) }

// Answer applies the person's choice to b.
func (b *Budget) Answer(choice string) (BudgetOutcome, error) {
	if err := b.CheckChoice(choice); err != nil {
		return BudgetOutcome{}, err
	}
	limit, spent, add := b.Limit, b.spent(), b.add()
	out := BudgetOutcome{Sent: budgetSent(choice)}
	switch choice {
	case BudgetStop:
		b.Paused = PausedStopped
		out.Stop = true
		out.StopWord = fmt.Sprintf("[plan] stopped by the person at its budget ($%s of $%s spent)", Money(spent), Money(limit))
	case BudgetOnce:
		b.Paused, b.Once = "", true
		out.Message = fmt.Sprintf("[plan budget] The plan reached its $%s budget ($%s spent) and was paused; the person said to keep going this once. Carry on with the plan.", Money(limit), Money(spent))
	default:
		b.Limit += add
		b.Paused = ""
		out.Message = fmt.Sprintf("[plan budget] The plan reached its $%s budget ($%s spent) and was paused; the person added $%s (the budget is $%s now). Carry on with the plan.", Money(limit), Money(spent), Money(add), Money(b.Limit))
	}
	return out, nil
}

// ParseBudget reads a budget's cost in USD: "$2", "2", "2.50"; "0",
// "none" or "off" is no budget. "" is nil: the default. The whole form
// ("turns 40 time 2h cost $2", internal/budget) is ParseLimits'; here a
// form that names no cost is nil, the default cost.
func ParseBudget(s string) (*float64, error) {
	l, err := ParseLimits(s)
	if err != nil || l == nil {
		return nil, err
	}
	return l.Cost, nil
}

// Limits is a plan's or a spawn's budget as given (internal/budget): each
// field nil when not named (the default).
type Limits struct {
	Turns *int
	Wall  *time.Duration
	Cost  *float64
}

// ParseLimits reads a spawn's --budget: a bare amount is the cost (its
// form before 2026-12-17), or any of turns <N>, time <45m>, cost <$2>
// (docs/sessions.md "Budgets"); "off" or "none" is no budget at all. ""
// is nil: the defaults.
func ParseLimits(s string) (*Limits, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	l, set, err := budget.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("--budget %q: %v", s, err)
	}
	out := &Limits{}
	if set.Turns {
		out.Turns = &l.Turns
	}
	if set.Wall {
		out.Wall = &l.Wall
	}
	if set.Cost {
		out.Cost = &l.Cost
	}
	return out, nil
}

// ValidBudget: v is an amount a budget can be (0 or more, finite).
func ValidBudget(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

// BudgetNote is the spawn's word on a budget.
func BudgetNote(limit float64) string {
	if limit <= 0 {
		return ""
	}
	return fmt.Sprintf("Its spend budget is $%s, as the gateway reports cost: at it, the plan pauses and the person is asked; a model that reports no cost cannot trip it.", Money(limit))
}
