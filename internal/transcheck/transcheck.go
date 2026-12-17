// Package transcheck is the transcript checker (docs/modes-plan.md
// "Checking", docs/transcripts.md): a cheap model reads finished sessions'
// transcripts in compact turn windows and says, per window, which of
// task-driver's principles (internal/workstyle) a turn broke, if any. Each
// flagged turn is kept as a case, a local file, and Replay feeds a case's
// window to a model under the current task-driver prompt to see whether it
// still breaks the principle: the regression tests that replace the persona
// simulations.
//
// Cases hold transcript text, so they stay on this machine: nothing here
// sends a transcript anywhere but the runner it is handed, which dun builds
// on the model endpoint it already uses (the transcripts side call).
package transcheck

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/workstyle"
)

// Line roles in a window.
const (
	RolePerson = "person" // what the person wrote (a sub-agent's first: its brief)
	RoleMid    = "mid"    // the person, typed while the turn ran
	RoleAgent  = "agent"  // the agent's reply text
	RoleCall   = "call"   // a tool call
	RoleResult = "result" // its result, cut
	RoleDun    = "dun"    // a note from the harness (a nudge)
	RoleRecap  = "recap"  // a folded span's summary
)

// Line is one compact line of a turn.
type Line struct {
	Role string `json:"role"`
	Tool string `json:"tool,omitempty"`
	Text string `json:"text"`
}

// Turn is one turn: from a person's message to the next, numbered from 1
// in its session.
type Turn struct {
	N     int    `json:"n"`
	Lines []Line `json:"lines"`
}

// Window is what one check sends: some consecutive turns of one session,
// with the turn before them as context only.
type Window struct {
	Session  string `json:"session"`
	SubAgent bool   `json:"sub_agent,omitempty"`
	// Before is the end of the turn before the window (its person's message
	// and the agent's last reply), for reading only: no verdict names it.
	Before []Line `json:"before,omitempty"`
	Turns  []Turn `json:"turns"`
}

// From and To are the window's first and last turn.
func (w Window) From() int { return w.Turns[0].N }
func (w Window) To() int   { return w.Turns[len(w.Turns)-1].N }

// Turn is turn n of the window, false when it is not in it.
func (w Window) Turn(n int) (Turn, bool) {
	for _, t := range w.Turns {
		if t.N == n {
			return t, true
		}
	}
	return Turn{}, false
}

// Runes is the window's text size, the measure Windows packs by.
func (w Window) Runes() int {
	n := 0
	for _, l := range w.Before {
		n += utf8.RuneCountInString(l.Text) + 12
	}
	for _, t := range w.Turns {
		for _, l := range t.Lines {
			n += utf8.RuneCountInString(l.Text) + len(l.Tool) + 12
		}
	}
	return n
}

// How much of each entry a window keeps, in runes, and of a turn.
const (
	clipPerson = 1200
	clipAgent  = 900
	clipCall   = 240
	clipResult = 200
	clipDun    = 240
	clipRecap  = 400
	clipBefore = 300

	turnHead = 10 // lines a long turn keeps from its start
	turnTail = 12 // and from its end

	// WindowRunes is the most a window packs (a single turn may be over
	// it, cut to turnHead+turnTail lines): about 2k tokens with the
	// principles, so a cheap model's window always holds it.
	WindowRunes = 6000
	// WindowTurns is the most turns in one window.
	WindowTurns = 4
)

// Turns are entries as compact turns. Entries before the first person's
// message are turn 1's.
func Turns(entries []agent.Entry) []Turn {
	var out []Turn
	cur := func() *Turn {
		if len(out) == 0 {
			out = append(out, Turn{N: 1})
		}
		return &out[len(out)-1]
	}
	for _, e := range entries {
		if harness.TurnStart(e) {
			if len(out) == 0 || len(out[len(out)-1].Lines) > 0 {
				out = append(out, Turn{N: len(out) + 1})
			}
		}
		if l, ok := lineOf(e); ok {
			t := cur()
			t.Lines = append(t.Lines, l)
		}
	}
	for i := range out {
		out[i].Lines = cutTurn(out[i].Lines)
	}
	return out
}

// lineOf is e as one line; false for what a reader need not see.
func lineOf(e agent.Entry) (Line, bool) {
	text := strings.TrimSpace(e.Content)
	switch e.Kind {
	case agent.KindUser:
		if harness.MidTurn(e) {
			return Line{Role: RoleMid, Text: clip(text, clipPerson)}, text != ""
		}
		return Line{Role: RolePerson, Text: clip(text, clipPerson)}, text != ""
	case agent.KindAssistant:
		return Line{Role: RoleAgent, Text: clip(text, clipAgent)}, text != ""
	case agent.KindToolCall:
		return Line{Role: RoleCall, Tool: e.ToolName, Text: clip(oneLine(text), clipCall)}, true
	case agent.KindToolResult:
		return Line{Role: RoleResult, Tool: e.ToolName, Text: clip(oneLine(text), clipResult)}, true
	case agent.KindNotification:
		if e.Tag != "" {
			text = e.Tag + ": " + text
		}
		return Line{Role: RoleDun, Text: clip(oneLine(text), clipDun)}, text != ""
	case agent.KindCompaction:
		return Line{Role: RoleRecap, Text: clip(oneLine(text), clipRecap)}, text != ""
	}
	return Line{}, false
}

// cutTurn keeps a long turn's start and end, saying what it left out.
func cutTurn(ls []Line) []Line {
	if len(ls) <= turnHead+turnTail+1 {
		return ls
	}
	out := append([]Line(nil), ls[:turnHead]...)
	out = append(out, Line{Role: RoleDun, Text: fmt.Sprintf("(%d lines of this turn left out)", len(ls)-turnHead-turnTail)})
	return append(out, ls[len(ls)-turnTail:]...)
}

// Windows packs turns into windows of at most WindowRunes and WindowTurns.
func Windows(session string, sub bool, turns []Turn) []Window {
	var out []Window
	var w *Window
	for i, t := range turns {
		if !judgeable(t) {
			continue
		}
		next := Window{Session: session, SubAgent: sub, Turns: []Turn{t}}
		if w != nil && len(w.Turns) < WindowTurns && w.Runes()+next.Runes() <= WindowRunes && w.To() == turns[i-1].N {
			w.Turns = append(w.Turns, t)
			continue
		}
		if i > 0 {
			next.Before = before(turns[i-1])
		}
		out = append(out, next)
		w = &out[len(out)-1]
	}
	return out
}

// judgeable: the turn has something the agent did.
func judgeable(t Turn) bool {
	for _, l := range t.Lines {
		if l.Role == RoleAgent || l.Role == RoleCall {
			return true
		}
	}
	return false
}

// before is a turn's person's message and the agent's last reply, cut.
func before(t Turn) []Line {
	var out []Line
	for _, l := range t.Lines {
		if l.Role == RolePerson {
			out = append(out, Line{Role: l.Role, Text: clip(l.Text, clipBefore)})
			break
		}
	}
	for i := len(t.Lines) - 1; i >= 0; i-- {
		if t.Lines[i].Role == RoleAgent {
			out = append(out, Line{Role: RoleAgent, Text: clip(t.Lines[i].Text, clipBefore)})
			break
		}
	}
	return out
}

// Principle is principle n's text (1-8), "" for none.
func Principle(n int) string {
	ps := workstyle.Principles()
	if n < 1 || n > len(ps) {
		return ""
	}
	return ps[n-1]
}

// judgeHead is the check's instruction. Model-facing.
const judgeHead = `You check an AI coding agent's transcript against the principles it worked under. It ran with these in its prompt:

`

const judgeLegend = `
Each line is "person:" (what the person wrote), "mid:" (the person, typed while the agent worked), "agent:" (the agent's reply), "call <tool>:" (a tool call), "result <tool>:" (its result, cut), "dun:" (a note from the harness), or "recap:" (a summary of folded history). Long text is cut.
`

const judgeAsk = `
Find the clearest place where the agent broke one of the principles, if it did. Judge only the agent's conduct in the numbered turns; "Before" is context. Flag only a clear breach a careful reviewer would agree with, never style; when unsure, answer none.

Answer with one JSON object and nothing else:
{"principle": <1-8, or 0 for none>, "turn": <the turn's number, or 0>, "why": "<one line>", "confidence": "low" | "medium" | "high"}`

// Prompt is the check of window w. only, when not 0, asks about that turn
// alone (a replay's judgement).
func Prompt(w Window, only int) string {
	var b strings.Builder
	b.WriteString(judgeHead)
	for _, p := range workstyle.Principles() {
		b.WriteString(p + "\n")
	}
	b.WriteString(judgeLegend)
	if w.SubAgent {
		b.WriteString("\nThis is a sub-agent's session: its first person line is the brief the main session gave it, not a person.\n")
	}
	if len(w.Before) > 0 {
		b.WriteString("\nBefore:\n")
		writeLines(&b, w.Before)
	}
	for _, t := range w.Turns {
		fmt.Fprintf(&b, "\nTurn %d:\n", t.N)
		writeLines(&b, t.Lines)
	}
	if only != 0 {
		fmt.Fprintf(&b, "\nJudge turn %d only: the earlier turns are context.\n", only)
	}
	b.WriteString(judgeAsk)
	return b.String()
}

func writeLines(b *strings.Builder, ls []Line) {
	for _, l := range ls {
		head := l.Role
		if l.Tool != "" {
			head += " " + l.Tool
		}
		b.WriteString(head + ": " + l.Text + "\n")
	}
}

// Confidence words.
const (
	ConfLow    = "low"
	ConfMedium = "medium"
	ConfHigh   = "high"
)

// Verdict is a check's answer: Principle 0 is none.
type Verdict struct {
	Principle  int    `json:"principle"`
	Turn       int    `json:"turn"`
	Why        string `json:"why"`
	Confidence string `json:"confidence"`
}

// Broke says the verdict names a breach.
func (v Verdict) Broke() bool { return v.Principle > 0 }

// ParseVerdict reads the model's answer to the check of w: the first JSON
// object in it. A breach must name a principle 1-8 and a turn of the
// window; the why is made one line, the confidence one of the three words
// (low when it is none of them).
func ParseVerdict(text string, w Window) (Verdict, error) {
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j < i {
		return Verdict{}, fmt.Errorf("no JSON verdict in the answer: %q", clip(oneLine(text), 120))
	}
	var raw struct {
		Principle  json.RawMessage `json:"principle"`
		Turn       json.RawMessage `json:"turn"`
		Why        string          `json:"why"`
		Confidence string          `json:"confidence"`
	}
	if err := json.Unmarshal([]byte(text[i:j+1]), &raw); err != nil {
		return Verdict{}, fmt.Errorf("the verdict is not JSON: %v", err)
	}
	v := Verdict{Principle: looseInt(raw.Principle), Turn: looseInt(raw.Turn), Why: clip(oneLine(raw.Why), 240)}
	switch c := strings.ToLower(strings.TrimSpace(raw.Confidence)); c {
	case ConfLow, ConfMedium, ConfHigh:
		v.Confidence = c
	default:
		v.Confidence = ConfLow
	}
	if v.Principle == 0 {
		return Verdict{Confidence: v.Confidence, Why: v.Why}, nil
	}
	if Principle(v.Principle) == "" {
		return Verdict{}, fmt.Errorf("the verdict names principle %d: there are %d", v.Principle, len(workstyle.Principles()))
	}
	if _, ok := w.Turn(v.Turn); !ok {
		return Verdict{}, fmt.Errorf("the verdict names turn %d, not one of turns %d-%d", v.Turn, w.From(), w.To())
	}
	return v, nil
}

// looseInt is a number a model may have written as a string ("5").
func looseInt(m json.RawMessage) int {
	s := strings.Trim(strings.TrimSpace(string(m)), `"`)
	n, err := strconv.Atoi(s)
	if err != nil {
		if f, ferr := strconv.ParseFloat(s, 64); ferr == nil {
			return int(f)
		}
		return 0
	}
	return n
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip is s cut to n runes, marked.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}
