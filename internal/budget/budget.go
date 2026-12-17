// Package budget is dun's one budget (docs/modes-plan.md "What the harness
// enforces", docs/sessions.md "Budgets", docs/decisions.md "One budget"):
// turns, wall time and cost, the same three at both scopes, a session and
// a plan. When one is reached the run stops and reports back.
//
//   - Turns: the turns a run takes, the run that dun or dund drives (an
//     /until run, a plan owner's): it was `/until … turns N`.
//   - Wall time: from when it was set; it was `/limits deadline` and
//     `--deadline`.
//   - Cost: the spend the gateway reports, in USD (reported and estimated
//     count together); it was the per-model budget (`/context config
//     --budget`) on a session, and `--budget $X` on a plan or a
//     sub-agent's spawn.
//
// A zero field is no limit. A sub-agent's budget is its spawn's, and what
// it spends counts toward its parent's (and so its parent plan's).
package budget

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Limits is a budget: each field 0 for none.
type Limits struct {
	Turns int           `json:"turns,omitempty"`
	Wall  time.Duration `json:"wall,omitempty"`
	Cost  float64       `json:"cost,omitempty"` // USD
}

// None reports whether l limits nothing.
func (l Limits) None() bool { return l.Turns == 0 && l.Wall == 0 && l.Cost == 0 }

// Set is which of a parse's fields it named: a field it did not name is
// left as it was by Apply.
type Set struct{ Turns, Wall, Cost bool }

// Any reports whether s names a field.
func (s Set) Any() bool { return s.Turns || s.Wall || s.Cost }

// Apply is l with p's fields that s names.
func (l Limits) Apply(p Limits, s Set) Limits {
	if s.Turns {
		l.Turns = p.Turns
	}
	if s.Wall {
		l.Wall = p.Wall
	}
	if s.Cost {
		l.Cost = p.Cost
	}
	return l
}

// Usage is the words a budget is written in.
const Usage = "turns <N> | time <45m> | cost <$2>, any of them (off clears one: cost off); off clears all"

// Parse reads a budget: "turns 20 time 45m cost $2", any of them in any
// order, "N turns" as well, "off" or "none" for no budget (every field
// set to none), and a bare amount ("$2", "2.50"), which is the cost (the
// spawn --budget's form before 2026-12-17). A field given "off" is set to
// none. "" names nothing.
func Parse(s string) (Limits, Set, error) {
	var l Limits
	var set Set
	f := strings.Fields(strings.ToLower(s))
	if len(f) == 0 {
		return l, set, nil
	}
	if len(f) == 1 {
		switch f[0] {
		case "off", "none", "0":
			return Limits{}, Set{true, true, true}, nil
		}
		if v, ok := money(f[0]); ok {
			return Limits{Cost: v}, Set{Cost: true}, nil
		}
	}
	for i := 0; i < len(f); i++ {
		k := f[i]
		// "20 turns"
		if n, err := strconv.Atoi(k); err == nil && i+1 < len(f) && (f[i+1] == "turns" || f[i+1] == "turn") {
			if n < 0 {
				return l, set, fmt.Errorf("turns %d: a whole number, 0 or more", n)
			}
			l.Turns, set.Turns = n, true
			i++
			continue
		}
		if i+1 >= len(f) {
			return l, set, fmt.Errorf("%q needs a value: %s", k, Usage)
		}
		v := f[i+1]
		i++
		off := v == "off" || v == "none"
		switch k {
		case "turns", "turn":
			n, err := strconv.Atoi(v)
			if off {
				n, err = 0, nil
			}
			if err != nil || n < 0 {
				return l, set, fmt.Errorf("turns %q: a whole number, 0 or more", v)
			}
			l.Turns, set.Turns = n, true
		case "time", "wall", "deadline":
			d, err := time.ParseDuration(v)
			if off {
				d, err = 0, nil
			}
			if err != nil || d < 0 {
				return l, set, fmt.Errorf("time %q: a duration such as 45m or 2h", v)
			}
			l.Wall, set.Wall = d, true
		case "cost", "spend", "budget":
			c, ok := money(v)
			if off {
				c, ok = 0, true
			}
			if !ok {
				return l, set, fmt.Errorf("cost %q: an amount in USD, as $2 or 2.50", v)
			}
			l.Cost, set.Cost = c, true
		default:
			return l, set, fmt.Errorf("%q: %s", k, Usage)
		}
	}
	return l, set, nil
}

// money reads "$2", "2", "2.50": 0 or more, finite.
func money(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimPrefix(s, "$"), 64)
	return v, err == nil && v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v)
}

// Money is an amount in USD as the person reads it: "$2", "$0.42".
func Money(v float64) string {
	if v == float64(int64(v)) {
		return "$" + strconv.FormatInt(int64(v), 10)
	}
	return fmt.Sprintf("$%.2f", v)
}

// Dur is d as "1h05m", "45m" or "40s".
func Dur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh%02dm", h, m)
	case m > 0 && s == 0:
		return fmt.Sprintf("%dm", m)
	case m > 0:
		return fmt.Sprintf("%dm%02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

// String is l in Parse's words: "turns 20 time 45m cost $2", "none".
func (l Limits) String() string {
	var p []string
	if l.Turns > 0 {
		p = append(p, "turns "+strconv.Itoa(l.Turns))
	}
	if l.Wall > 0 {
		p = append(p, "time "+Dur(l.Wall))
	}
	if l.Cost > 0 {
		p = append(p, "cost "+Money(l.Cost))
	}
	if len(p) == 0 {
		return "none"
	}
	return strings.Join(p, " ")
}

// Used is what a budget's run has used. CostKnown: a cost was reported
// (a model that reports none cannot reach a cost budget).
type Used struct {
	Turns     int
	Wall      time.Duration
	Cost      float64
	CostKnown bool
}

// Reached is the first of l's limits u has reached, in words ("" none):
// "its 20 turns", "its 45m", "its $2 spend budget ($2.13 spent)".
func (l Limits) Reached(u Used) string {
	switch {
	case l.Turns > 0 && u.Turns >= l.Turns:
		return fmt.Sprintf("its %d turns", l.Turns)
	case l.Wall > 0 && u.Wall >= l.Wall:
		return "its " + Dur(l.Wall) + " of wall time"
	case l.Cost > 0 && u.CostKnown && u.Cost+1e-9 >= l.Cost:
		return fmt.Sprintf("its %s spend budget (%s spent)", Money(l.Cost), Money(u.Cost))
	}
	return ""
}

// Line is l against u, for a status: "turns 8 of 20 · time 12m of 45m ·
// cost $0.31 of $2", "none".
func (l Limits) Line(u Used) string {
	var p []string
	if l.Turns > 0 {
		p = append(p, fmt.Sprintf("turns %d of %d", u.Turns, l.Turns))
	}
	if l.Wall > 0 {
		p = append(p, "time "+Dur(u.Wall)+" of "+Dur(l.Wall))
	}
	if l.Cost > 0 {
		spent := "unknown (no cost reported)"
		if u.CostKnown {
			spent = Money(u.Cost)
		}
		p = append(p, "cost "+spent+" of "+Money(l.Cost))
	}
	if len(p) == 0 {
		return "none"
	}
	return strings.Join(p, " · ")
}
