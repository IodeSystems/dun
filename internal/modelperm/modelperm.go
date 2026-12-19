// Package modelperm is the question dun asks before work moves to a model
// the person did not pick (aw4 i_1m9yg0fd4fr56dbt93de4x,
// i_1m9yvy1fv077jsw1be6daj; docs/dun-acp.md "Model approvals"): one that
// costs more than the model in use, or one that cannot honour zero data
// retention. Its options, its words and the reading of an answer are here;
// the harness asks it (harness/modelgate.go), and a surface that shows a
// permission its own way (ACP's session/request_permission) tells it apart
// by its options, as fileperm's allow question is.
package modelperm

import (
	"fmt"
	"slices"
	"strings"
)

// The answers, in the order the question offers them: the narrowest allow
// first (the recommended one), Deny last.
const (
	AllowOnce    = "Allow once"
	AllowSession = "Allow for this session"
	Deny         = "Deny"
)

// Options are the question's answers and the one recommended.
func Options() (opts []string, recommended []string) {
	return []string{AllowOnce, AllowSession, Deny}, []string{AllowOnce}
}

// IsApproval reports whether opts are this question's.
func IsApproval(opts []string) bool {
	o, _ := Options()
	return slices.Equal(opts, o)
}

// Answer is the person's answer, read.
type Answer int

const (
	Denied Answer = iota
	Once
	Session
)

// Parse reads an answer: one of the options (with a note after " — ", as
// the TUI sends one), else the person's own words, a no with the words as
// its note. No word list reads intent: money and data are not guessed at.
func Parse(ans string) (Answer, string) {
	a := strings.TrimSpace(ans)
	for _, o := range []struct {
		label string
		ans   Answer
	}{{AllowSession, Session}, {AllowOnce, Once}, {Deny, Denied}} {
		if a == o.label {
			return o.ans, ""
		}
		if rest, ok := strings.CutPrefix(a, o.label+" — "); ok {
			return o.ans, strings.TrimSpace(rest)
		}
	}
	return Denied, a
}

// Price is a model's rates in USD per million tokens, as dun's price
// table has them (dunconfig.LoadPrices over the shim's built-in list).
type Price struct {
	Input, Output float64
}

// Words is p as the question says it: "$4 / $20 per Mtok in/out";
// "price unknown" when !ok, "free (your hosts)" for a local model.
func (p Price) Words(ok bool) string {
	switch {
	case !ok:
		return "price unknown"
	case p.Input == 0 && p.Output == 0:
		return "no per-token price"
	}
	return fmt.Sprintf("$%g / $%g per Mtok in/out", p.Input, p.Output)
}

// Costlier says whether a move from one price to another needs the
// person: the target costs more in or out, or either price is unknown
// (Carl 2026-12-15: "model cost increase should be approved, model lateral
// and downgrade is fine"; an unknown price counts as higher, on either
// side, since then it cannot be shown to be no increase). The same model
// is never asked about: the caller checks that first.
func Costlier(from Price, fromOK bool, to Price, toOK bool) bool {
	if !fromOK || !toOK {
		return true
	}
	return to.Input > from.Input || to.Output > from.Output
}

// Move is one move the question is about.
type Move struct {
	// Who wants it: "The main agent", "Step 3's sub-agent", "The fold side
	// call".
	Who string
	// What it is for: "a sub-agent", "a retry".
	What string
	// To is the model asked for, in words ("gpt-5 on openai"); From the one
	// in use.
	To, From string
	// Costlier: To costs more than From (or a price is unknown).
	Costlier           bool
	ToPrice, FromPrice Price
	ToOK, FromOK       bool
	// NoZDR: To's provider cannot honour zero data retention.
	NoZDR    bool
	Provider string
	// Why is what led here, "" none ("tier low failed: …").
	Why string
}

// Reason is the move's reason in a line, without who: "costs more
// ($4 / $20 … → $10 / $50 …)", "dun cannot show the move costs no more
// (…: price unknown)", "can't honour zero data retention", or both. An
// unknown price is named as what it is — dun cannot show the move costs
// no more, because the price is unknown on that side — never asserted as
// "costs more" beside "price unknown"; the same model is never printed
// twice.
func (m Move) Reason() string {
	var r []string
	if m.Costlier {
		r = append(r, m.costReason())
	}
	if m.NoZDR {
		r = append(r, "can't honour zero data retention")
	}
	return strings.Join(r, " and ")
}

// costReason is the cost half of Reason. Both prices known: "costs more"
// with each model and its price. A price unknown on either side: dun
// cannot show the move costs no more, and says so — the sides are named,
// and when both are the same model, it is named once.
func (m Move) costReason() string {
	pair := m.From + ": " + m.FromPrice.Words(m.FromOK)
	if m.From != m.To {
		pair += " → " + m.To + ": " + m.ToPrice.Words(m.ToOK)
	}
	if m.FromOK && m.ToOK {
		return "costs more (" + pair + ")"
	}
	return "dun cannot show the move costs no more (" + pair + ")"
}

// Question is the question the person is asked: the move and its reason,
// then what the answer covers — one ask about this move, Allow once for
// it and nothing else, Allow for this session for that model this
// session — and that a sub-agent staying on the session's own model is
// never asked (Carl 2026-12-18, "are we blocking all subagent runs this
// way?": no, and the ask says so).
func (m Move) Question() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s wants %s on %s", m.Who, m.What, m.To)
	if m.Why != "" {
		b.WriteString(" (" + m.Why + ")")
	}
	b.WriteString(", which " + m.Reason())
	if m.NoZDR {
		p := m.Provider
		if p == "" {
			p = "its provider"
		}
		b.WriteString(": " + p + " may keep this work's data")
	}
	b.WriteString(". This is one ask about this move: " + AllowOnce + " covers it and nothing else, " +
		AllowSession + " covers that model for this session. A sub-agent that stays on this session's own model is never asked. Allow it?")
	return b.String()
}
