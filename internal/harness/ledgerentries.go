package harness

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The ledger's entries (ledger.go, journal.go): a turn, and an ask as the
// asks ledger kept it — written no more since the legacy profile went, read
// back from an older session's ledger.

// Journal kinds of the ledger.
const (
	JournalAsk  = "ask"
	JournalTurn = "turn"
)

// askTurn is one turn that served an ask.
type askTurn struct {
	N           int       `json:"n"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	Shared      bool      `json:"shared,omitempty"`
	Interrupted bool      `json:"interrupted,omitempty"`
}

// AskLedger is one ask and what was done for it.
type AskLedger struct {
	N int `json:"n"`
	// Node: the plan node an ask was before the ledger (asksMigrate).
	Node  string    `json:"node,omitempty"`
	Title string    `json:"title"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
	Turns []askTurn `json:"turns,omitempty"`
	// NTurns counts every turn; Turns keeps the first askTurnsMax.
	NTurns  int         `json:"n_turns,omitempty"`
	Shared  int         `json:"shared,omitempty"`
	Facts   LedgerFacts `json:"facts"`
	Outcome string      `json:"outcome,omitempty"` // done | filed | dropped | gone; "" open
	Note    string      `json:"note,omitempty"`
	Closed  time.Time   `json:"closed,omitzero"`
	// Blocked is the question an open ask waits on the person for.
	Blocked string `json:"blocked,omitempty"`
	// Ended: the session ended with the ask open (the entry's only).
	Ended bool `json:"ended,omitempty"`
	// Source is the intake the ask was made from, word for word: Title and
	// Text were the model's (the asks tool's).
	Source []askMsg `json:"source,omitempty"`
	// Continued is what the person wrote later that the model merged into it.
	Continued []askMsg `json:"continued,omitempty"`
	// Nodes are the plan nodes that serve the ask (filed as, or linked).
	Nodes []string `json:"nodes,omitempty"`
}

// askMsg is one message the person typed; Note is the model's word on it
// (merge_into's text), never in place of it.
type askMsg struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	Note string    `json:"note,omitempty"`
}

// TurnLedger is a turn that served no ask.
type TurnLedger struct {
	N     int         `json:"n"`
	Start time.Time   `json:"start"`
	End   time.Time   `json:"end"`
	Facts LedgerFacts `json:"facts"`
}

// autoTag is a message dun or dund sent in the person's place.
var autoTag = regexp.MustCompile(`^\[[a-z][a-z0-9/_ .-]*\]`)

// outcomeWord is an ask's state in a row.
func (a AskLedger) outcomeWord() string {
	switch {
	case a.Ended:
		return "open at session end"
	case a.Outcome == "" && a.Blocked != "":
		return "blocked"
	case a.Outcome == "":
		return "open"
	}
	return a.Outcome
}

// turnSpan is "turn 12", "turns 12–15", or "".
func (a AskLedger) turnSpan() string {
	if len(a.Turns) == 0 {
		return ""
	}
	first, last := a.Turns[0].N, a.Turns[len(a.Turns)-1].N
	if first == last {
		return "turn " + strconv.Itoa(first)
	}
	return fmt.Sprintf("turns %d–%d", first, last)
}

// Row is the ask as /journal lists it: `ask 3 · done · "fix the flaky
// test" · turns 12–15 · 6 files (+120/−34) · 1 commit · 11 cmds (1 failed) · 9m`.
func (a AskLedger) Row() string {
	parts := []string{fmt.Sprintf("ask %d", a.N), a.outcomeWord(), strconv.Quote(workClip(a.Title, 40))}
	if s := a.turnSpan(); s != "" {
		parts = append(parts, s)
	}
	if s := a.Facts.Summary(); s != "" {
		parts = append(parts, s)
	}
	if a.Facts.WallMS > 0 {
		parts = append(parts, workDuration(time.Duration(a.Facts.WallMS)*time.Millisecond))
	}
	return strings.Join(parts, " · ")
}

// Full is the ask's entry in full.
func (a AskLedger) Full() string {
	var b strings.Builder
	b.WriteString(a.Row() + "\n\n")
	b.WriteString("asked " + a.At.Local().Format("Jan 2 15:04") + ":\n" + a.Text + "\n\n")
	if len(a.Source) > 0 && !(len(a.Source) == 1 && a.Source[0].Text == a.Text) {
		b.WriteString("from what the person wrote:\n")
		for _, m := range a.Source {
			b.WriteString(m.At.Local().Format("15:04") + "  " + m.Text + "\n")
		}
		b.WriteString("\n")
	}
	for _, m := range a.Continued {
		b.WriteString("continued " + m.At.Local().Format("Jan 2 15:04") + ":\n" + m.Text + "\n")
		if m.Note != "" {
			b.WriteString("(the model: " + m.Note + ")\n")
		}
		b.WriteString("\n")
	}
	switch {
	case a.Ended:
		b.WriteString("still open when the session ended\n")
	case a.Outcome == "" && a.Blocked != "":
		b.WriteString("blocked: " + a.Blocked + "\n")
	case a.Outcome == "":
		b.WriteString("open\n")
	default:
		fmt.Fprintf(&b, "%s %s", a.Outcome, a.Closed.Local().Format("Jan 2 15:04"))
		if a.Note != "" {
			b.WriteString(": " + a.Note)
		}
		b.WriteString("\n")
	}
	if len(a.Turns) > 0 {
		var ts []string
		for _, t := range a.Turns {
			s := fmt.Sprintf("%d (%s–%s", t.N, t.Start.Local().Format("15:04"), t.End.Local().Format("15:04"))
			if t.Shared {
				s += ", shared"
			}
			if t.Interrupted {
				s += ", interrupted"
			}
			ts = append(ts, s+")")
		}
		fmt.Fprintf(&b, "turns (%d): %s", a.NTurns, strings.Join(ts, ", "))
		if a.NTurns > len(a.Turns) {
			fmt.Fprintf(&b, " … +%d more", a.NTurns-len(a.Turns))
		}
		b.WriteString("\n")
		if a.Shared > 0 {
			fmt.Fprintf(&b, "%d of them served another ask too: their facts are counted in each\n", a.Shared)
		}
	}
	b.WriteString("\n" + a.Facts.Text())
	return b.String()
}

// Row is the turn as /journal lists it: "turn 14 · 6 files (+120/−34) ·
// 2 commits · 11 cmds (1 failed) · 4m".
func (t TurnLedger) Row() string {
	parts := []string{"turn " + strconv.Itoa(t.N)}
	if s := t.Facts.Summary(); s != "" {
		parts = append(parts, s)
	}
	if t.Facts.Interrupted {
		parts = append(parts, "interrupted")
	}
	parts = append(parts, workDuration(time.Duration(t.Facts.WallMS)*time.Millisecond))
	return strings.Join(parts, " · ")
}

// Full is the turn's entry in full.
func (t TurnLedger) Full() string {
	return fmt.Sprintf("%s\n%s–%s, no ask open\n\n%s", t.Row(), t.Start.Local().Format("Jan 2 15:04:05"),
		t.End.Local().Format("15:04:05"), t.Facts.Text())
}
