package plansvc

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/iodesystems/dun/proto"
)

// A proposal's answer is read by its own chat (docs/product.md, Carl
// 2026-12-24). The person may answer a pending proposal in words, in its
// chat or in the main chat (whose agent hands them over); the proposal's
// sub-agent reads what they mean and records it: Interpret. The host
// checks the words were the person's (dund: among what they said to the
// session, its heard record) before it is called; Interpret keeps the
// reading on the record, citing the message, and for approved it is the
// person's answer, through the one answer path (Answer): the approval
// then says how it came (its note, and Interpreted on the decision).
// Withdrawn and revised are the chat's own acts (dunctl withdraw, dunctl
// revise), done before; their reading is kept beside them.
//
// A question's answer is read the same way (Carl 2026-12-28): answered is
// the person's answer to a question waiting on them, through Answer, its
// line citing their words and message. Their words are the answer; a
// Note is a draft of the chat's that their words confirmed ("yes"), and
// is the answer then.

// Interpret keeps in, the reading of the person's words about session's
// proposal id (its id or its step), on its record; approved, it answers
// it for the person. The line the session's engine was sent, for
// approved; else what was kept.
func (a *Asks) Interpret(principal, session, id string, in proto.Interpretation, to AnswerTo) (string, error) {
	in.Words, in.Note, in.Message = oneLine(in.Words), oneLine(in.Note), strings.TrimSpace(in.Message)
	if in.Words == "" || in.Message == "" {
		return "", errors.New("interpret needs the person's words, quoted from their message, and the message")
	}
	in.At = time.Now().UTC().Format(time.RFC3339)
	if r, ok := a.anyOf(session, id); ok && MakesActs(r.StepAsk) { // never read from words: the person answers it on its card
		return "", errPersonOnly(r)
	}
	switch in.As {
	case proto.InterpretApproved:
		r, ok := a.pendingOf(session, id)
		if !ok {
			return "", fmt.Errorf("interpret: %s is no pending proposal of this session", id)
		}
		yes := true
		note := fmt.Sprintf("approved in words, read by its chat: %q (the person's message %s)", in.Words, in.Message)
		if in.Note != "" {
			note += "; " + in.Note
		}
		got, err := a.Answer(principal, r, proto.PlanAnswer{ID: r.ID, Approve: &yes, Note: note, Version: AskVersion(r.StepAsk)}, to)
		if err != nil {
			return "", err
		}
		a.interpretedDecision(r.ID, in)
		return got.Sent, nil
	case proto.InterpretAnswered:
		r, ok := a.questionOf(session, id)
		if !ok {
			return "", fmt.Errorf("interpret: %s is no question of this session waiting on the person", id)
		}
		if r.Kind == proto.AskApprove {
			return "", fmt.Errorf("interpret: %s asks the person to approve a document: they answer it on its card", id)
		}
		answer := in.Words
		if in.Note != "" { // a draft their words confirmed
			answer = in.Note
		}
		p := proto.PlanAnswer{ID: r.ID, Note: answer}
		if l := optionNamed(r.Options, answer); l != "" {
			p.Choice, p.Note = l, ""
		}
		got, err := a.answer(principal, r, p, to, fmt.Sprintf(" (in words, read by its chat: %q, the person's message %s)", in.Words, in.Message))
		if err != nil {
			return "", err
		}
		return got.Sent, nil
	case proto.InterpretRevised, proto.InterpretRetargeted:
		a.mu.Lock()
		defer a.mu.Unlock()
		i := slices.IndexFunc(a.asks, func(r Rec) bool {
			return (r.ID == id || r.Step == id) && r.Session == session && (len(r.Artifacts) > 0 || in.As == proto.InterpretRevised)
		})
		if i < 0 {
			return "", fmt.Errorf("interpret: %s is no pending proposal or question of this session", id)
		}
		a.asks[i].Interpreted = append(a.asks[i].Interpreted, in)
		a.saveLocked()
		return "kept on " + a.asks[i].ID + ": " + in.As, nil
	case proto.InterpretWithdrawn:
		a.mu.Lock()
		defer a.mu.Unlock()
		for i := len(a.decided) - 1; i >= 0; i-- {
			d := &a.decided[i]
			if d.Session != session || d.Status != proto.ProposalWithdrawn || d.ID != id && !slices.ContainsFunc(d.Edits, func(e proto.ProposalEdit) bool { return e.Step == id }) {
				continue
			}
			d.Interpreted = append(d.Interpreted, in)
			a.saveLocked()
			return "kept on " + d.ID + ": withdrawn", nil
		}
		return "", fmt.Errorf("interpret: %s is not withdrawn: withdraw it first (dunctl withdraw %s --reason \"…\")", id, id)
	}
	return "", fmt.Errorf("interpret: --as is approved, revised, retargeted, withdrawn or answered, not %q", in.As)
}

// questionOf is session's question id (its id or its step) waiting on
// the person: an ask with no artifacts.
func (a *Asks) questionOf(session, id string) (Rec, bool) {
	for _, r := range a.All() {
		if (r.ID == id || r.Step == id) && r.Session == session && len(r.Artifacts) == 0 {
			return r, true
		}
	}
	return Rec{}, false
}

// optionNamed is the label of the option of os that s names (case,
// spacing and punctuation aside), "" none.
func optionNamed(os []proto.StepAskOption, s string) string {
	w := heardNorm(s)
	for _, o := range os {
		if w != "" && heardNorm(o.Label) == w {
			return o.Label
		}
	}
	return ""
}

// pendingOf is session's pending proposal id (its id or its step).
func (a *Asks) pendingOf(session, id string) (Rec, bool) {
	for _, r := range a.All() {
		if (r.ID == id || r.Step == id) && r.Session == session && len(r.Artifacts) > 0 {
			return r, true
		}
	}
	return Rec{}, false
}

// interpretedDecision adds in to proposal id's decision.
func (a *Asks) interpretedDecision(id string, in proto.Interpretation) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.decided {
		if a.decided[i].ID == id {
			a.decided[i].Interpreted = append(a.decided[i].Interpreted, in)
			a.saveLocked()
			return
		}
	}
}

// Heard is the person's words to sessions, as a host received them from
// the person's own clients (never an agent's or a program's): what an
// Interpret is checked against. The last HeardMax of each session, kept
// in memory and, when it has a State, written whole to it on every Add,
// so a restart reads the same words back (OpenHeard). A Heard with no
// State keeps the in-memory-only behaviour.
type Heard struct {
	mu sync.Mutex
	st State
	by map[string][]string
}

// HeardMax is how many of a session's messages Heard keeps.
const HeardMax = 50

// HeardState is the State name the heard record is kept under.
const HeardState = "heard.json"

// OpenHeard reads the heard record kept in st. A missing file starts
// empty; a file that does not read is kept aside (.bad) and the record
// starts empty: a reading is refused for words not on record, not the
// host for stopping. A nil st gives an in-memory-only Heard.
func OpenHeard(st State) Heard {
	if st == nil {
		return Heard{}
	}
	b, err := st.ReadState(HeardState)
	if err != nil || len(b) == 0 {
		return Heard{st: st}
	}
	var by map[string][]string
	if err := json.Unmarshal(b, &by); err != nil {
		log.Printf("tasks: heard: %s: %v (kept as %s.bad)", HeardState, err, HeardState)
		_ = st.WriteState(HeardState+".bad", b)
		_ = st.WriteState(HeardState, nil)
		return Heard{st: st}
	}
	for s, l := range by {
		if len(l) > HeardMax {
			by[s] = l[len(l)-HeardMax:]
		}
	}
	return Heard{st: st, by: by}
}

// Add keeps text, the person's message to session, and writes the whole
// record to its State at once: a reading is valid only if the message
// is on disk, so the write is not deferred.
func (h *Heard) Add(session, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.by == nil {
		h.by = map[string][]string{}
	}
	l := append(h.by[session], text)
	if len(l) > HeardMax {
		l = l[len(l)-HeardMax:]
	}
	h.by[session] = l
	if h.st != nil {
		if b, err := json.Marshal(h.by); err == nil {
			if err := h.st.WriteState(HeardState, b); err != nil {
				log.Printf("tasks: heard: %v", err)
			}
		}
	}
}

// Said reports whether words, as quoted, are in a message the person
// sent session: whole words, case and spacing aside.
func (h *Heard) Said(session, words string) bool {
	w := heardNorm(words)
	if w == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.by[session] {
		if strings.Contains(" "+heardNorm(t)+" ", " "+w+" ") {
			return true
		}
	}
	return false
}

// heardNorm is s lower case, its punctuation spaces, its spaces collapsed.
func heardNorm(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// anyOf is session's open ask id (its id or its step), any kind.
func (a *Asks) anyOf(session, id string) (Rec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.asks {
		if (r.ID == id || r.Step == id) && r.Session == session {
			return r, true
		}
	}
	return Rec{}, false
}
