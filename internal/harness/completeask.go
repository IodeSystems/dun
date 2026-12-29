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
//     runs no turn: the rewrite and their words go to ask-rewrite.md in
//     the plan dir, and the main agent's own ask node (askNode) asks
//     "Start work on this brief?" (accept, edit, use my words). The answer
//     (PlanAnswered → askRewriteAnswered) picks the brief, and the turn
//     the answer's wake starts runs on it (CompleteAsk).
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

Keep the intent and every constraint exactly as stated. Never add a requirement the request does not imply: write a guess as "assumption: …". Keep the requester's voice. Name files only when the request does.
`

// completeHeadings are the rewrite's headings, in order.
var completeHeadings = []string{"Goal", "Flow", "Constraints", "Done when", "Out of scope", "Ruled out", "Open questions"}

// completeness is the check's verdict: Complete, or the parts Missing and
// the Rewrite (its headed lines).
type completeness struct {
	Complete bool
	Missing  []string
	Rewrite  string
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
	return completeness{Missing: miss, Rewrite: strings.TrimSpace(rest)}, true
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
	rewriteAsked    = "asked"    // the ask waits on the person
	rewriteAccepted = "accepted" // answered: the next turn runs on Brief
	rewriteStarted  = "started"  // work started; the check never runs again here
)

// askRewrite is the record of the session's one completeness check of the
// person's ask (<plan dir>/ask-rewrite.json): dun's, not settings.
type askRewrite struct {
	State   string   `json:"state"`
	Step    string   `json:"step,omitempty"`
	Words   string   `json:"words,omitempty"`
	Rewrite string   `json:"rewrite,omitempty"`
	Missing []string `json:"missing,omitempty"`
	Brief   string   `json:"brief,omitempty"`
}

func (h *Harness) askRewritePath() string { return filepath.Join(h.planDir(), "ask-rewrite.json") }

// askRewriteDoc is the file the ask shows: the rewrite beside their words.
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

// The ask's options.
const (
	rewriteAccept = "accept"
	rewriteEdit   = "edit"
	rewriteMine   = "use my words"
)

// completeAskOn: this session checks the person's first ask. A root
// session (dund's row has no spawner), interactive, with dund to keep the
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

// CompleteAsk is the engine's hook before a person's message runs (cmd/dun
// turn): the text the turn runs on, or held, no turn now (the ask waits on
// the person). Best-effort: any failure runs the turn on text.
func (h *Harness) CompleteAsk(ctx context.Context, text string) (string, bool) {
	// The record's read and write are one step against askRewriteAnswered:
	// dund's plan-answer runs off the input reader, so its wake can reach
	// the turn before the control's record does, or after.
	h.control.rewriteMu.Lock()
	st := h.readAskRewrite()
	switch st.State {
	case rewriteStarted:
		h.control.rewriteMu.Unlock()
		return text, false
	case rewriteAccepted, rewriteAsked:
		wake := rewriteWake(text, st.Step)
		if st.State == rewriteAsked && wake {
			st.Brief = rewriteBrief(st, wakeAnswer(text, st.Step)) // the wake came first: its words are the answer
		}
		if st.State == rewriteAccepted || wake {
			st.State = rewriteStarted
			_ = h.saveAskRewrite(st)
			h.control.rewriteMu.Unlock()
			brief := "The person's ask, as they accepted it before work started (their words and dun's rewrite: " + h.askRewriteDoc() + "):\n\n" + st.Brief
			if !wake {
				brief += "\n\nThey also wrote:\n\n" + text
			}
			return brief, false
		}
		// They wrote again instead of answering: the wait ends, and work
		// starts on their words.
		st.State = rewriteStarted
		_ = h.saveAskRewrite(st)
		h.control.rewriteMu.Unlock()
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			if n := g.Get(st.Step); n != nil && n.Status == taskgraph.Blocked {
				return planfile.SetStatus(g, st.Step, taskgraph.Dropped, "the person wrote again instead of answering")
			}
			return nil
		})
		h.settlePlan()
		return st.Words + "\n\n" + text, false
	}
	h.control.rewriteMu.Unlock()
	if !h.completeAskOn(ctx, text) {
		return text, false
	}
	c, ok := h.checkComplete(ctx, "The person's request", text)
	if !ok || c.Complete {
		_ = h.saveAskRewrite(askRewrite{State: rewriteStarted})
		return text, false
	}
	step, err := h.askRewriteNode(ctx, text, c)
	if err != nil {
		h.AsideWith("[ask] the rewrite of your ask was not shown ("+err.Error()+"): work starts on your words", AsideOpts{Key: "ask-rewrite", Tag: "plan"})
		_ = h.saveAskRewrite(askRewrite{State: rewriteStarted})
		return text, false
	}
	if err := h.saveAskRewrite(askRewrite{State: rewriteAsked, Step: step, Words: text, Rewrite: c.Rewrite, Missing: c.Missing}); err != nil {
		return text, false
	}
	return "", true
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

// askRewriteNode writes the rewrite beside the person's words and asks
// them, as the main agent's own ask node: the step's id.
func (h *Harness) askRewriteNode(ctx context.Context, words string, c completeness) (string, error) {
	var b strings.Builder
	b.WriteString("# Your ask, rewritten for completeness\n\nMissing: " + strings.Join(c.Missing, ", ") + "\n\n")
	b.WriteString("## Rewrite\n\n" + c.Rewrite + "\n\n## Your words\n\n" + words + "\n")
	doc := h.askRewriteDoc()
	if err := writePlanFile(doc, b.String()); err != nil {
		return "", err
	}
	goal := ""
	for _, l := range strings.Split(c.Rewrite, "\n") {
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
	p := askParams{Question: "Start work on this brief?",
		Options:     []string{rewriteAccept, rewriteEdit, rewriteMine},
		Details:     []string{"start on the rewrite", "write the brief as you want it: your text is the brief", "start on what you wrote, as written"},
		Recommended: []string{rewriteAccept},
		TLDR:        oneLineCut(c.Rewrite, 200),
		Why:         "missing: " + strings.Join(c.Missing, ", "),
		Files:       []string{doc}}
	out, err := h.askNode(ctx, h.askNodeLink(), p.Question, p)
	if err != nil {
		return "", err
	}
	for _, n := range h.currentPlan().Nodes {
		if plansvc.CallNode(n) && planfile.Ask(n) == p.Question && n.Status == taskgraph.Blocked {
			return n.ID, nil
		}
	}
	return "", fmt.Errorf("the ask's step is not in the plan (%s)", out)
}

// oneLineCut is s on one line, cut to max runes.
func oneLineCut(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// askRewriteAnswered is the person's answer on the rewrite's step (the
// control plan-answer's line): the brief the next turn runs on. False
// when step is not the rewrite's.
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

// rewriteBrief is the brief an answer line picks: `(asked "…"): you chose
// "accept".`, `…: you chose "edit", and wrote: <text>.`, `…: you answered
// in your own words (none of your options): <text>.`, or a reject.
func rewriteBrief(st askRewrite, line string) string {
	_, what, ok := strings.Cut(line, "): ")
	if !ok {
		what = line
	}
	what = strings.TrimSuffix(strings.TrimSpace(what), ".")
	choice, note := "", ""
	switch {
	case strings.HasPrefix(what, `you chose "`):
		rest := strings.TrimPrefix(what, `you chose "`)
		choice, rest, _ = strings.Cut(rest, `"`)
		note = strings.TrimSpace(strings.TrimPrefix(rest, ", and wrote:"))
	case strings.HasPrefix(what, "you answered in your own words"):
		_, note, _ = strings.Cut(what, "): ")
		choice = rewriteEdit
	case strings.HasPrefix(what, plansvc.RejectedWords):
		choice = rewriteMine
		if _, r, ok := strings.Cut(what, ": "); ok {
			note = r
		}
	}
	added := ""
	if note != "" {
		added = "\n\nThey added: " + note
	}
	switch choice {
	case rewriteEdit:
		if note == "" {
			return st.Rewrite + "\n\nThey chose to edit this brief and wrote no change: ask them what to change before you start."
		}
		return note
	case rewriteMine:
		return st.Words + added
	}
	return st.Rewrite + added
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
