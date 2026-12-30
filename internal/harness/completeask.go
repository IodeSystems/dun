package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

// A complete ask (docs/product.md F22; docs/notes/complete-ask-and-critic.md;
// docs/sessions.md "A complete ask"). Before work starts on the person's
// first ask in a root session, and before a parent's brief spawns a child,
// one side call checks it for completeness: rewriteOnce (rephrase.go) with
// completeInstruction, kind "complete", on the session's side runner.
//
//   - The person's ask: COMPLETE runs the turn on their words. MISSING
//     starts work at once on the rewrite (product.md's goal: the person
//     does only what needs them): the rewrite and their words go to
//     ask-rewrite.md, the person sees one line ("Working from a completed
//     brief: … Reply to change it."), and their next message is the
//     brief's change. Only a BLOCKING open question (a wrong guess wastes
//     the work) holds the turn: the main agent's own ask node asks that one
//     question with a recommendation, and the answer's wake runs on the
//     rewrite with the answer (PlanAnswered → askRewriteAnswered).
//   - A brief to a child (agent run --brief): MISSING refuses the spawn
//     with the parts, to the parent; the same brief again spawns.
//
// Any failure of the call passes the words through: the check is never
// why a message is not acted on.

// completeInstruction is the check's prompt; the request follows it.
const completeInstruction = `Check the request below for completeness before work starts on it.
A complete request states: the goal; the flow it serves (a flow from the list below, when one fits); constraints; done when (how anyone checks it is done); out of scope; what was ruled out; open questions.

Reply in one of two forms and nothing else.

1. The single word COMPLETE, when the request is a question, a greeting, a command, or a task whose goal and done when are stated or plain from its words. Most short asks are complete.

2. Otherwise:
MISSING: <the parts it lacks, a comma list, from: goal, flow, constraints, done-when, out of scope, ruled out, open questions, files>
Goal: <one line>
Flow: <F-number and name, or none>
Constraints: <…>
Done when: <the check>
Out of scope: <…>
Ruled out: <…, or none>
Open questions: <…, or none>
BLOCKING: <the one question> | <option> | <option> | recommend: <option>

Write the BLOCKING line only for a question where a wrong guess wastes the work, at most one; for any other gap, choose and write the guess as "assumption: …". Keep the intent and every constraint exactly as stated. Never add a requirement the request does not imply. Keep the requester's voice. Name files only when the request does.
`

// completeness is the check's verdict: Complete, or the parts Missing,
// the Rewrite (its headed lines), and its one blocking question, if any,
// with its options and recommendation.
type completeness struct {
	Complete  bool
	Missing   []string
	Rewrite   string
	Blocking  string
	Options   []string
	Recommend string
}

// parseCompleteness reads the check's reply; ok false when it is neither
// form (the words pass through).
func parseCompleteness(out string) (completeness, bool) {
	out = strings.TrimSpace(strings.Trim(strings.TrimSpace(out), "`"))
	if strings.EqualFold(strings.TrimRight(out, "."), "complete") {
		return completeness{Complete: true}, true
	}
	first, rest, _ := strings.Cut(out, "\n")
	parts, ok := strings.CutPrefix(strings.TrimSpace(first), "MISSING:")
	if !ok {
		return completeness{}, false
	}
	var miss []string
	for _, p := range strings.Split(parts, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			miss = append(miss, p)
		}
	}
	if len(miss) == 0 {
		return completeness{Complete: true}, true
	}
	c := completeness{Missing: miss}
	var keep []string
	for _, l := range strings.Split(rest, "\n") {
		b, ok := strings.CutPrefix(strings.TrimSpace(l), "BLOCKING:")
		if !ok {
			keep = append(keep, l)
			continue
		}
		if c.Blocking != "" {
			continue // one question only
		}
		for i, part := range strings.Split(b, "|") {
			part = strings.TrimSpace(part)
			switch r, isRec := strings.CutPrefix(part, "recommend:"); {
			case i == 0:
				c.Blocking = part
			case isRec:
				c.Recommend = strings.TrimSpace(r)
			case part != "" && !strings.Contains(part, ","):
				c.Options = append(c.Options, part)
			}
		}
	}
	c.Rewrite = strings.TrimSpace(strings.Join(keep, "\n"))
	return c, true
}

// flowRow is a row of a product doc's flow table: "| F2 | Make an ask | …".
var flowRow = regexp.MustCompile(`^\|\s*(F\d+)\s*\|\s*([^|]+?)\s*\|`)

// productFlows are the workspace's flows (docs/product.md's table), one
// "F2 Make an ask" a line, "" when it has none.
func productFlows(ws string) string {
	if ws == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(ws, "docs", "product.md"))
	if err != nil {
		return ""
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if m := flowRow.FindStringSubmatch(l); m != nil {
			out = append(out, m[1]+" "+m[2])
		}
	}
	return strings.Join(out, "\n")
}

// checkComplete is the one completeness call on text; who says whose words
// they are. ok false: no model, the call failed, or its reply did not read.
func (h *Harness) checkComplete(ctx context.Context, who, text string) (completeness, bool) {
	if h.Session == nil || h.Session.Runner == nil {
		return completeness{}, false
	}
	flows := productFlows(h.Workspace())
	if flows == "" {
		flows = "(none: this project has no flow list; write none)"
	}
	prompt := completeInstruction + "\nFlows:\n" + flows + "\n\n" + who + ":\n" + text
	out, ok := h.rewriteOnce(ctx, "complete", prompt)
	if !ok {
		return completeness{}, false
	}
	return parseCompleteness(out)
}

// The states of an ask's rewrite (askRewrite.State).
const (
	rewriteAsked    = "asked"    // a blocking question waits on the person
	rewriteAccepted = "accepted" // answered: the next turn runs on Brief
	rewriteRunning  = "running"  // work runs on the rewrite; the person's next message changes it
	rewriteStarted  = "started"  // the check is over; messages run as typed
)

// askRewrite is the record of the session's one completeness check of the
// person's ask (<plan dir>/ask-rewrite.json): dun's, not settings.
type askRewrite struct {
	State    string   `json:"state"`
	Step     string   `json:"step,omitempty"`
	Words    string   `json:"words,omitempty"`
	Rewrite  string   `json:"rewrite,omitempty"`
	Missing  []string `json:"missing,omitempty"`
	Question string   `json:"question,omitempty"`
	Brief    string   `json:"brief,omitempty"`
}

func (h *Harness) askRewritePath() string { return filepath.Join(h.planDir(), "ask-rewrite.json") }

// askRewriteDoc is the brief's file: the rewrite beside their words, and
// their changes.
func (h *Harness) askRewriteDoc() string { return filepath.Join(h.planDir(), "ask-rewrite.md") }

func (h *Harness) readAskRewrite() askRewrite {
	var st askRewrite
	if b, err := os.ReadFile(h.askRewritePath()); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (h *Harness) saveAskRewrite(st askRewrite) error {
	if err := os.MkdirAll(h.planDir(), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(h.askRewritePath(), b, 0o600)
}

// completeAskOn: this session checks the person's first ask. A root
// session (dund's row has no spawner), interactive, with dund to keep an
// ask, the nudge on, and nothing said in it yet.
func (h *Harness) completeAskOn(ctx context.Context, text string) bool {
	t := strings.TrimSpace(text)
	if t == "" || strings.HasPrefix(t, "/") || len(strings.Fields(t)) <= 2 {
		return false
	}
	if !h.nudgeOn(nudgeCompleteAsk) || h.cfg.NonInteractive || h.cfg.Worker || h.cfg.StepOf != "" || h.cfg.Subject != "" ||
		h.askOwner() != nil || h.askNodeLink() == nil || h.Session == nil || h.Session.Store == nil {
		return false
	}
	if pl := h.currentPlan(); pl != nil && len(pl.Nodes) > 0 {
		return false
	}
	entries, err := h.Session.Store.Context(ctx, h.Session.SessionID)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Kind == agent.KindUser && PersonText(e.Content) {
			return false
		}
	}
	rows, ok := h.peerRows(ctx)
	if !ok {
		return false
	}
	self, ok := selfRow(rows)
	return ok && spawnerOf(self) == ""
}

// Completed is CompleteAsk's outcome: the text the turn runs on, Held (no
// turn now: a blocking question waits on the person), and Note, the line
// the person sees ("" none).
type Completed struct {
	Text string
	Held bool
	Note string
}

// CompleteAsk is the engine's hook before a person's message runs (cmd/dun
// turn). Best-effort: any failure runs the turn on text.
//
// dun's own notices come first: an intake list's (intake.go, F19) and the
// findings' (findings.go, F20) are acted on and taken out of the digest
// (takeNotices); the rest (the person's words, other notices) runs as it
// would, nothing left runs no turn. Then a meeting's notes are a list,
// not one ask; then the brief's check.
func (h *Harness) CompleteAsk(ctx context.Context, text string) Completed {
	var notes []string
	handled := false
	for _, take := range []func(context.Context, string) (string, string, bool){h.intakeNoticesTurn, h.findingsTurn} {
		rest, note, ok := take(ctx, text)
		if !ok {
			continue
		}
		handled, text = true, rest
		if note != "" {
			notes = append(notes, note)
		}
	}
	if handled && strings.TrimSpace(text) == "" {
		return Completed{Held: true, Note: strings.Join(notes, " ")}
	}
	c, ok := h.intakeTurn(ctx, text)
	if !ok {
		c = h.completeAsk(ctx, text)
	}
	if len(notes) > 0 {
		c.Note = strings.TrimSpace(strings.Join(notes, " ") + " " + c.Note)
	}
	return c
}

// takeNotices is text, a digest of notices ("\n\n" between them, tell)
// that may carry the person's words, with the blocks took says dun acted
// on taken out: rest is what is left for the turn, any whether one was
// taken. took gets each block and its first line, trimmed.
func takeNotices(text string, took func(block, head string) bool) (rest string, any bool) {
	if !strings.Contains(text, plansvc.NoticeMark) {
		return text, false
	}
	var left []string
	for _, block := range strings.Split(text, "\n\n") {
		head, _, _ := strings.Cut(strings.TrimSpace(block), "\n")
		if took(block, strings.TrimSpace(head)) {
			any = true
			continue
		}
		left = append(left, block)
	}
	if !any {
		return text, false
	}
	return strings.TrimSpace(strings.Join(left, "\n\n")), true
}

// completeAsk is CompleteAsk after intake and findings: the brief's check.
func (h *Harness) completeAsk(ctx context.Context, text string) Completed {
	// The record's read and write are one step against askRewriteAnswered:
	// dund's plan-answer runs off the input reader, so its wake can reach
	// the turn before the control's record does, or after.
	h.control.rewriteMu.Lock()
	st := h.readAskRewrite()
	switch st.State {
	case rewriteStarted:
		h.control.rewriteMu.Unlock()
		return Completed{Text: text}
	case rewriteRunning:
		if strings.HasPrefix(strings.TrimSpace(text), "[") { // dun's notice, not the person's reply
			h.control.rewriteMu.Unlock()
			return Completed{Text: text}
		}
		st.State = rewriteStarted
		_ = h.saveAskRewrite(st)
		h.control.rewriteMu.Unlock()
		doc := h.askRewriteDoc()
		if b, err := os.ReadFile(doc); err == nil {
			_ = writePlanFile(doc, string(b)+"\n## Changed by the person\n\n"+text+"\n")
		}
		return Completed{Text: "The person's reply to the completed brief (" + doc + "): it changes the brief where it says so.\n\n" + text,
			Note: "Brief changed by your reply: " + doc}
	case rewriteAccepted, rewriteAsked:
		wake := rewriteWake(text, st.Step)
		if st.State == rewriteAsked && wake {
			st.Brief = rewriteBrief(st, wakeAnswer(text, st.Step)) // the wake came first: its words are the answer
		}
		if st.State == rewriteAsked && !wake {
			// They wrote instead of answering: their words answer it.
			st.Brief = rewriteBrief(st, text)
			st.State = rewriteRunning
			_ = h.saveAskRewrite(st)
			h.control.rewriteMu.Unlock()
			_ = h.planEdit(func(g *taskgraph.Graph) error {
				if n := g.Get(st.Step); n != nil && n.Status == taskgraph.Blocked {
					return planfile.SetStatus(g, st.Step, taskgraph.Dropped, "the person answered in the chat")
				}
				return nil
			})
			h.settlePlan()
			return Completed{Text: h.briefText(st.Brief)}
		}
		st.State = rewriteRunning
		_ = h.saveAskRewrite(st)
		h.control.rewriteMu.Unlock()
		out := h.briefText(st.Brief)
		if !wake {
			out += "\n\nThey also wrote:\n\n" + text
		}
		return Completed{Text: out}
	}
	h.control.rewriteMu.Unlock()
	if !h.completeAskOn(ctx, text) {
		return Completed{Text: text}
	}
	c, ok := h.checkComplete(ctx, "The person's request", text)
	if !ok || c.Complete {
		_ = h.saveAskRewrite(askRewrite{State: rewriteStarted})
		return Completed{Text: text}
	}
	st = askRewrite{State: rewriteRunning, Words: text, Rewrite: c.Rewrite, Missing: c.Missing, Question: c.Blocking, Brief: c.Rewrite}
	if err := h.writeRewriteDoc(st); err != nil {
		_ = h.saveAskRewrite(askRewrite{State: rewriteStarted})
		return Completed{Text: text}
	}
	if c.Blocking == "" {
		// Work starts at once: the rewrite is a decision made for the
		// person, and they see it in one line.
		_ = h.saveAskRewrite(st)
		h.briefDecided(c.Missing, h.askRewriteDoc(), "nothing left out blocked the work, so it started without a question to you")
		return Completed{Text: h.briefText(st.Brief), Note: rewriteNote(c.Missing, h.askRewriteDoc())}
	}
	step, err := h.askBlocking(ctx, c)
	if err != nil {
		h.AsideWith("[ask] the open question on your ask was not asked ("+err.Error()+"): work starts on the rewrite", AsideOpts{Key: "ask-rewrite", Tag: "plan"})
		_ = h.saveAskRewrite(st)
		h.briefDecided(c.Missing, h.askRewriteDoc(), "the open question on your ask could not be asked ("+err.Error()+"), so work started on the rewrite")
		return Completed{Text: h.briefText(st.Brief), Note: rewriteNote(c.Missing, h.askRewriteDoc())}
	}
	st.State, st.Step = rewriteAsked, step
	if err := h.saveAskRewrite(st); err != nil {
		return Completed{Text: text}
	}
	return Completed{Held: true}
}

// rewriteNote is the line the person sees when work starts on a rewrite.
func rewriteNote(missing []string, doc string) string {
	return "Working from a completed brief: " + strings.Join(missing, ", ") + " filled in. Reply to change it. (" + doc + ")"
}

// briefText is the brief as the model gets it.
func (h *Harness) briefText(brief string) string {
	return "The person's ask, completed before work started (their words and the rewrite: " + h.askRewriteDoc() + "; they see that you work from it, and a reply from them changes it):\n\n" + brief
}

// rewriteWake: text is dun's wake for the answer on step ("[dun] step N
// (…) answered by you").
func rewriteWake(text, step string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return step != "" && strings.Contains(first, "[dun]") && strings.Contains(first, "step "+step+" (")
}

// wakeAnswer is the answer's words in dun's wake for step: the lines
// after its head, up to "Step N, …" (plansvc AnswerCommands).
func wakeAnswer(text, step string) string {
	_, body, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if i := strings.Index(body, "\nStep "+step+","); i >= 0 {
		body = body[:i]
	}
	return strings.TrimSpace(body)
}

// writeRewriteDoc writes the brief's file: the rewrite beside the
// person's words.
func (h *Harness) writeRewriteDoc(st askRewrite) error {
	var b strings.Builder
	b.WriteString("# Your ask, completed\n\nFilled in: " + strings.Join(st.Missing, ", ") + "\n\n")
	b.WriteString("## Rewrite\n\n" + st.Rewrite + "\n\n## Your words\n\n" + st.Words + "\n")
	if st.Question != "" {
		b.WriteString("\n## Open question\n\n" + st.Question + "\n")
	}
	if err := writePlanFile(h.askRewriteDoc(), b.String()); err != nil {
		return err
	}
	goal := ""
	for _, l := range strings.Split(st.Rewrite, "\n") {
		if g, ok := strings.CutPrefix(strings.TrimSpace(l), "Goal:"); ok {
			goal = strings.TrimSpace(g)
			break
		}
	}
	if goal != "" {
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			if g.Goal == "" || g.Goal == plansvc.AsksGoal {
				g.Goal = goal
			}
			return nil
		})
	}
	return nil
}

// askBlocking asks the person the rewrite's one blocking question, with
// its recommendation, as the main agent's own ask node: the step's id.
func (h *Harness) askBlocking(ctx context.Context, c completeness) (string, error) {
	opts := c.Options
	rec := c.Recommend
	if len(opts) < 2 {
		opts = nil // a question in their words
	}
	p := askParams{Question: c.Blocking, Options: opts,
		TLDR:  "Work on your ask waits on this one question; the rest is filled in (" + strings.Join(c.Missing, ", ") + ").",
		Why:   "a wrong guess here wastes the work",
		Files: []string{h.askRewriteDoc()}}
	if rec != "" {
		if len(opts) > 0 {
			p.Recommended = []string{rec}
		} else {
			p.Why += "; recommended: " + rec
		}
	}
	out, err := h.askNode(ctx, h.askNodeLink(), p.Question, p)
	if err != nil {
		return "", err
	}
	q := strings.Join(strings.Fields(c.Blocking), " ")
	for _, n := range h.currentPlan().Nodes {
		if plansvc.CallNode(n) && planfile.Ask(n) == q && n.Status == taskgraph.Blocked {
			return n.ID, nil
		}
	}
	return "", fmt.Errorf("the ask's step is not in the plan (%s)", out)
}

// askRewriteAnswered is the person's answer on the blocking question's
// step (the control plan-answer's line): the brief the next turn runs on.
// False when step is not the rewrite's.
func (h *Harness) askRewriteAnswered(step, line string) bool {
	h.control.rewriteMu.Lock()
	defer h.control.rewriteMu.Unlock()
	st := h.readAskRewrite()
	if st.State != rewriteAsked || st.Step != step {
		return false
	}
	st.State, st.Brief = rewriteAccepted, rewriteBrief(st, line)
	_ = h.saveAskRewrite(st)
	return true
}

// rewriteBrief is the rewrite with the person's answer to its open
// question: line is an answer line (`(asked "…"): you chose "B".`), the
// wake's words, or what they typed.
func rewriteBrief(st askRewrite, line string) string {
	what := strings.TrimSpace(line)
	if _, w, ok := strings.Cut(what, "): "); ok && strings.HasPrefix(what, "(asked ") {
		what = w
	}
	what = strings.TrimSuffix(strings.TrimSpace(what), ".")
	return st.Rewrite + "\n\nOpen question: " + st.Question + "\nThe person's answer: " + what
}

// briefGaps is the completeness check of a parent's brief before its
// child spawns (agent run --brief): the parts it lacks, nil to spawn. A
// brief refused once spawns when sent again unchanged: the parent saw the
// gaps and chose to go on.
func (h *Harness) briefGaps(ctx context.Context, brief string) []string {
	if !h.nudgeOn(nudgeCompleteAsk) {
		return nil
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(brief)))
	key := hex.EncodeToString(sum[:])
	h.control.mu.Lock()
	again := h.control.briefRefused == key
	h.control.mu.Unlock()
	if again {
		return nil
	}
	c, ok := h.checkComplete(ctx, "A parent agent's brief to its sub-agent", brief)
	if !ok || c.Complete {
		return nil
	}
	h.control.mu.Lock()
	h.control.briefRefused = key
	h.control.mu.Unlock()
	return c.Missing
}
