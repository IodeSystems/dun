package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// `dunctl ask` (docs/sessions.md "Asking the user"): the model's question
// to the user, the same question ask_user asked (Config.Ask), so every
// client shows its own panel: the TUI's, the web AskPanel, MCP dun_answer,
// ACP's request_permission or form.
//
// Two paths. A bash call that is only `dunctl ask …` (no pipe, no
// redirect, no expansion: askWords) is answered in this process
// (withAsk): no subprocess, no bash timeout, and the call is
// replayable (replay.go): a stop of the engine while the question is open
// suspends it, and the next engine asks it again with the same ask id, the
// answer being that bash call's result. Any other form reaches the socket
// (the "ask" method): the same question, but a stop while it is open ends
// it, and dunctl prints that the ask was lost and to ask again; the bash
// timeout also applies to it.
//
// A sub-agent's `dunctl ask` is a question to its parent, as ask_parent
// was in the default set: a notice at the parent, the child ends its turn,
// and `dunctl agent tell` is the answer.

// askParams are `dunctl ask`'s params (ctl.Verbs "ask").
type askParams struct {
	Question    string   `json:"question"`
	Options     []string `json:"options"`
	Details     []string `json:"details"` // line up with Options (ctl Follows)
	Recommended []string `json:"recommended"`
	Multi       bool     `json:"multi"`
	Closed      bool     `json:"closed"` // no free text: the options are the only answers
	Timeout     string   `json:"timeout"`
	// The briefing (docs/asks.md): pros, cons and risks line up with
	// Options as Details do.
	TLDR  string   `json:"tldr"`
	Pros  []string `json:"pros"`
	Cons  []string `json:"cons"`
	Risks []string `json:"risks"`
	Why   string   `json:"why"`
	Links []string `json:"links"`
	Files []string `json:"files"`
}

// brief is p's briefing, its options lined up with p's.
func (p askParams) brief() proto.Brief {
	at := func(xs []string, i int) string {
		if i < len(xs) {
			return xs[i]
		}
		return ""
	}
	b := proto.Brief{TLDR: p.TLDR, Why: p.Why, Links: p.Links, Files: p.Files}
	if len(p.Recommended) > 0 {
		b.Recommend = p.Recommended[0]
	}
	for i, o := range p.Options {
		bo := proto.BriefOption{Label: o, Pros: at(p.Pros, i), Cons: at(p.Cons, i), Risks: at(p.Risks, i)}
		detailBrief(at(p.Details, i), &bo)
		b.Options = append(b.Options, bo)
	}
	return b
}

// detailBrief fills what bo lacks from a --detail written as "pros: …;
// cons: …; risks: …" (the form the ask rule asked for before the
// briefing's own flags): each labelled part, risk or risks.
func detailBrief(detail string, bo *proto.BriefOption) {
	for _, part := range strings.Split(detail, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), ":")
		v = strings.TrimSpace(v)
		if !ok || v == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "pro", "pros":
			if bo.Pros == "" {
				bo.Pros = v
			}
		case "con", "cons":
			if bo.Cons == "" {
				bo.Cons = v
			}
		case "risk", "risks":
			if bo.Risks == "" {
				bo.Risks = v
			}
		}
	}
}

// details is p's details, each one line, as long as its options at most.
func (p askParams) details() []string {
	if len(p.Details) == 0 {
		return nil
	}
	out := make([]string, len(p.Details))
	for i, d := range p.Details {
		out[i] = strings.Join(strings.Fields(d), " ")
	}
	return out
}

// errAskLost is the socket path's answer when the engine stops while the
// question is open.
var errAskLost = errors.New("the ask was lost: dun stopped while it waited (a restart or an upgrade). " +
	"Ask again: run dunctl ask alone as the bash command and a restart asks it again")

// askWording turns checkAsk's ask_user words into dunctl ask's.
var askWording = strings.NewReplacer("ask_user", "dunctl ask", "`recommended`", "--recommend", "`details`", "--detail",
	"`tldr`", "--tldr", "`pros`", "--pros", "`cons`", "--cons", "`risks`", "--risks", "`why`", "--why", "`link`", "--link", "`file`", "--file", "`files`", "--file",
	"(the user can still type their own answer)", "(--option, once per option; the user can still type their own answer)")

// askAutoRefused is dunctl ask's answer in a round dun added (autoRound).
const askAutoRefused = "not available in this round: dun started it, not the user, so no one may be there to answer. " +
	"Do not wait for an answer: ask it on the step it is about ([!] with blocked by: you and ask: <question> on the step in $DUN_PLAN: the step waits on the user, your turn goes on, and the answer arrives as a message) " +
	"and go on with what needs no answer."

// askUser asks the user (root): the answer as dunctl prints it. The main
// agent's ask, with dund to keep it, makes its node and returns at once
// (askNode); an ask step's owner, and a session with no dund, ask in the
// turn.
func (h *Harness) askUser(ctx context.Context, p askParams) (string, error) {
	ask := h.askFunc()
	if ask == nil {
		return "", errors.New("no one to ask: this session runs without a user (non-interactive). " +
			"Decide yourself, and say what you decided and why in your report")
	}
	q := strings.TrimSpace(p.Question)
	if msg := checkAsk(q, p.Options, p.Details, p.Multi, p.Recommended); msg != "" {
		return "", errors.New(askWording.Replace(msg))
	}
	if msg := plansvc.CheckBrief(p.Options, p.Multi, p.brief()); msg != "" {
		return "", errors.New(askWording.Replace(msg))
	}
	if link := h.askNodeLink(); link != nil {
		return h.askNode(ctx, link, q, p)
	}
	if h.autoRound() {
		return "", errors.New(askAutoRefused)
	}
	if p.Timeout != "" {
		d, err := ctl.ParseWait(p.Timeout)
		if err != nil {
			return "", fmt.Errorf("--timeout: %v", err)
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
		ctx = context.WithValue(ctx, askDeadlineKey{}, time.Now().Add(d))
	}
	owner := h.askOwnerOf()
	brief := plansvc.CleanBrief(p.brief())
	if owner != nil { // kept beside the plan: the ask outlives this process (docs/asks.md "Stale asks")
		if err := plansvc.WriteBrief(h.root().sessionDir(), proto.AskBrief{Question: q, Options: p.Options, Brief: brief, Owner: owner,
			At: time.Now().UTC().Format(time.RFC3339)}); err != nil {
			fmt.Fprintf(os.Stderr, "dun: the briefing was not kept: %v\n", err)
		}
	}
	ctx = WithAskExtra(ctx, AskExtra{Details: p.details(), Skip: true, Brief: brief, Owner: owner})
	line := h.tdAsk() // task-driver: the person said to skip the questions (taskdriver.go)
	out, err := h.askUserRun(ctx, ask, q, p)
	if err == nil && owner != nil {
		h.recordAnswer(owner.Step, q, out)
	}
	if err == nil && line != "" {
		out = strings.TrimRight(out, "\n") + "\n" + line
	}
	return out, err
}

// askNodeLink is dund's side of a main agent's ask that makes its node
// (docs/asks.md "The main chat never blocks itself"), nil when this ask
// is asked in the turn: a sub-agent's (it goes to its parent), an ask
// step's owner's (it asks the person itself, its turn waiting), or a
// session with no dund to keep a node for the person.
func (h *Harness) askNodeLink() PlanAskLink {
	if h.isChild() {
		return nil
	}
	r := h.root()
	if r.askOwner() != nil {
		return nil
	}
	link, _ := r.cfg.Peers.(PlanAskLink)
	return link
}

// errNodeMulti is a main agent's --multi ask: a node takes one answer.
var errNodeMulti = errors.New("--multi: the question becomes a step of your plan, which takes one answer. " +
	"Ask one choice (list the combinations as its options), or one question per item")

// askNode is the main agent's ask made into its node: a [!] step,
// blocked by you, written from the call's fields into the session's plan
// (a plan of plansvc.AsksGoal when it has none) and kept by dund for the
// person. It returns at once with the step's id: nothing waits on the
// person, and no agent runs for it until they open it (Discuss). Their
// answer resolves it (plansvc.AnswerCommands closes it), and the agent is
// told by the message that follows.
func (h *Harness) askNode(ctx context.Context, link PlanAskLink, q string, p askParams) (string, error) {
	if p.Multi {
		return "", errNodeMulti
	}
	r := h.root()
	brief := plansvc.CleanBrief(p.brief())
	rec := ""
	if len(p.Recommended) > 0 {
		rec = p.Recommended[0]
	}
	var step string
	edit := plansvc.AskNodeStep(plansvc.AskNodeOpts{Question: q, Options: p.Options, Details: p.details(), Recommend: rec, Brief: brief}, &step)
	if err := r.planEdit(func(g *taskgraph.Graph) error {
		if g.Goal == "" {
			g.Goal = plansvc.AsksGoal
		}
		return edit(g)
	}); err != nil {
		return "", err
	}
	r.settlePlan()
	cur := r.currentPlan()
	n := cur.Get(step)
	if n == nil {
		return "", fmt.Errorf("step %s went before it was kept", step)
	}
	ask, err := plansvc.StepAsk(n, r.cfg.Workspace, r.planAskRoots())
	if err == nil {
		ask.Goal = cur.Goal
		if brief != nil { // the call's own briefing, each option's pros, cons and risks with it
			ask.Brief = brief
		}
		for i, d := range p.details() {
			if i < len(ask.Options) && ask.Options[i].Detail == "" {
				ask.Options[i].Detail = d
			}
		}
		_, err = link.AskPerson(ctx, ask)
	}
	if err != nil {
		_ = r.planEdit(func(g *taskgraph.Graph) error {
			return planfile.SetStatus(g, step, taskgraph.Dropped, "the question was not kept")
		})
		r.settlePlan()
		return "", fmt.Errorf("the question was not kept (step %s dropped): %w", step, err)
	}
	return plansvc.NodeAdded(step, "question"), nil
}

// askOwnerOf is who owns the ask this session asks now (an ask step's
// owner: its session, plan file, root and parent), nil when it owns none.
// The parent's step is the host's to find (the gateway's listing).
func (h *Harness) askOwnerOf() *proto.AskOwner {
	r := h.root()
	st := r.askOwner()
	if st == nil {
		return nil
	}
	step := plansvc.OwnedRoot(st.Root, r.currentPlan())
	parent := st.By
	if parent == proto.PlanOwnerOf {
		parent = ""
	}
	return &proto.AskOwner{Session: r.SessionID(), Plan: r.planPath(), Step: step, Parent: parent}
}

// recordAnswer writes the person's answer to an ask owner's question into
// its root step's body, as dun's paragraph (planfile.AnswerPrefix): the
// root rule's proof that the person decided (plansvc.RootRule), which no
// file edit can make. A skip is not an answer.
func (h *Harness) recordAnswer(step, q, out string) {
	if step == "" {
		return
	}
	shown := strings.TrimSpace(askAnswerShown(out))
	if shown == "" || shown == "(skipped)" {
		return
	}
	r := h.root()
	unblocked := false
	line := fmt.Sprintf("(asked %q): %s.", q, strings.Join(strings.Fields(shown), " "))
	if err := r.planEdit(plansvc.AnswerStep(step, line, &unblocked)); err != nil {
		fmt.Fprintf(os.Stderr, "dun: the answer was not recorded on step %s: %v\n", step, err)
		return
	}
	r.settlePlan()
}

// askUserRun asks q and reads the answer as dunctl prints it.
func (h *Harness) askUserRun(ctx context.Context, ask AskFunc, q string, p askParams) (string, error) {
	ans, err := ask(ctx, q, p.Options, p.Multi, p.Closed, p.Recommended)
	switch {
	case err == nil:
	case errors.Is(err, ErrSuspended):
		return "", err
	case errors.Is(err, ErrAskSkipped):
		return askSkippedTold, nil
	case interrupted(ctx):
		return "", errors.New("the user interrupted the question instead of answering. " +
			"Do not ask it again unless their next message wants it")
	case errors.Is(ctx.Err(), context.DeadlineExceeded) && p.Timeout != "":
		return "no answer in " + p.Timeout + ": " + askSkippedTold, nil
	default:
		return "", fmt.Errorf("no answer: %v", err)
	}
	if strings.TrimSpace(ans) == "" { // an empty answer gives nothing: a skip
		return askSkippedTold, nil
	}
	if strings.HasPrefix(ans, AskReplied) { // a message in the chat: their words, whole
		return ans, nil
	}
	if !p.Multi {
		return markOwnWords(ans, p.Options), nil
	}
	picks := splitPicks(ans, p.Options)
	for i, pk := range picks {
		picks[i] = markOwnWords(pk, p.Options)
	}
	return strings.Join(picks, "\n"), nil
}

// askAnswerShown is a dunctl ask result as the person's row in history:
// their own words unmarked, a skip or a timeout "(skipped)".
func askAnswerShown(result string) string {
	result = strings.Replace(result, "\n"+tdAskLine, "", 1) // the model's line, not the person's (taskdriver.go)
	r := strings.TrimRight(result, "\n")
	if r == askSkippedTold || strings.HasPrefix(r, "no answer in ") && strings.HasSuffix(r, ": "+askSkippedTold) {
		return "(skipped)\n"
	}
	lines := strings.Split(result, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(strings.TrimPrefix(l, askOwnWords), AskReplied)
	}
	return strings.Join(lines, "\n")
}

// markOwnWords is an answer as the model is told it: a pick as written,
// anything else marked as the person's own words.
func markOwnWords(ans string, options []string) string {
	if slices.Contains(options, ans) {
		return ans
	}
	return askOwnWords + ans
}

// askDeadlineKey carries a question's own deadline (--timeout) to the
// engine's ask, which puts it on the ask event (proto.Ask.Deadline).
type askDeadlineKey struct{}

// AskDeadlineFrom is when the question asked under ctx times out by its
// own --timeout; false when it has none (a deadline ctx has for another
// reason is not the question's).
func AskDeadlineFrom(ctx context.Context) (time.Time, bool) {
	t, ok := ctx.Value(askDeadlineKey{}).(time.Time)
	return t, ok
}

// splitPicks is a multi answer's picks: the clients join them with ", "
// (and an option may hold a comma), so the options are matched from the
// start, longest first; what matches none is one line of the user's own
// words.
func splitPicks(ans string, options []string) []string {
	byLen := slices.Clone(options)
	slices.SortFunc(byLen, func(a, b string) int { return len(b) - len(a) })
	var out []string
	rest := strings.TrimSpace(ans)
	for rest != "" {
		found := false
		for _, o := range byLen {
			if o == "" || !strings.HasPrefix(rest, o) {
				continue
			}
			after := rest[len(o):]
			if after != "" && !strings.HasPrefix(after, ",") {
				continue
			}
			out = append(out, o)
			rest = strings.TrimSpace(strings.TrimPrefix(after, ","))
			found = true
			break
		}
		if !found {
			out = append(out, rest)
			break
		}
	}
	return out
}

// askHandler is the socket's "ask" method: the root asks the user, a
// child its parent.
func (h *Harness) askHandler(srv *ctl.Server) {
	srv.Handle("ask", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		var p askParams
		_ = json.Unmarshal(raw, &p)
		switch {
		case ch == nil:
			return nil, errors.New("no session for this token")
		case c.Role == ctl.RoleParent:
			out, err := ch.askUser(ctx, p)
			if errors.Is(err, ErrSuspended) {
				return nil, errAskLost
			}
			if err != nil {
				return nil, err
			}
			return text(out), nil
		case c.Role != ctl.RoleChild || ch.self == nil:
			return nil, errors.New("dunctl ask is the model's question, from a session's bash")
		}
		q := strings.TrimSpace(p.Question)
		if q == "" {
			return nil, errors.New(`a question: dunctl ask "<question>"`)
		}
		if len(p.Options) > 0 {
			opts := slices.Clone(p.Options)
			for i, d := range p.details() {
				if i < len(opts) && d != "" {
					opts[i] += " (" + d + ")"
				}
			}
			q += "\nOptions: " + strings.Join(opts, " | ")
			if len(p.Recommended) > 0 {
				q += "\nRecommended: " + strings.Join(p.Recommended, ", ")
			}
		}
		ch.self.asked()
		if ch.cfg.Step == "" {
			// A child on no step (a discussion, a brief): addressed by its
			// number (Carl 2026-12-21: "children can ask parents for more
			// context"; docs/asks.md).
			what := "child"
			if key, _ := ch.self.discussState(); key != "" {
				what = "the discussion of " + key + ", child"
			}
			ch.self.notify(fmt.Sprintf("%s %d asks: %s\nAnswer it: dunctl agent tell --child %d \"…\"", what, ch.self.num, q, ch.self.num))
		} else {
			ch.self.notify(fmt.Sprintf("step %s: child %d asks: %s\nAnswer it: dunctl agent tell %s \"…\"", ch.cfg.Step, ch.self.num, q, ch.cfg.Step))
		}
		return text(askedParent + ": the answer arrives as your next message."), nil
	})
}

// withAsk answers a root bash call that is only `dunctl ask …` here,
// with the call's ctx (CallFrom), so the question is replayable.
func withAsk(inner agent.ToolDispatcher, h *Harness, onCall func(string, map[string]any, string)) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if tc.Function.Name != "exec" || h.isChild() {
			return inner(ctx, tc)
		}
		words, ok := askCall(tc.Function.Arguments)
		if !ok {
			return inner(ctx, tc)
		}
		res := h.askRun(ctx, words)
		out := res.Render()
		if onCall != nil {
			var args struct {
				Command string `json:"command"`
			}
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
			onCall("exec", map[string]any{"command": args.Command}, out)
		}
		return llm.TextResult(out), nil
	}
}

// askRun runs `dunctl ask` words (after "dunctl") as the command would:
// its output and exit code.
func (h *Harness) askRun(ctx context.Context, words []string) ExecResult {
	_, params, _, help, err := ctl.Parse(words)
	if err != nil {
		return ExecResult{Output: err.Error() + "\n", Code: 2}
	}
	if help != "" {
		return ExecResult{Output: help}
	}
	raw, _ := json.Marshal(params)
	var p askParams
	_ = json.Unmarshal(raw, &p)
	out, err := h.askUser(ctx, p)
	if errors.Is(err, ErrSuspended) {
		// Replayable (a session file): withCallInfo ends the turn with no
		// result, and the next engine asks again. Else it is lost.
		err = errAskLost
	}
	if err != nil {
		return ExecResult{Output: ctl.Cmd + " ask: " + err.Error() + "\n", Code: 1}
	}
	return ExecResult{Output: strings.TrimRight(out, "\n") + "\n"}
}

// askCall is an exec call's command as words after "dunctl", when the
// command is only `dunctl ask …`.
func askCall(args string) ([]string, bool) {
	var a struct {
		Command string `json:"command"`
		Stdin   bool   `json:"stdin"`
	}
	if json.Unmarshal([]byte(args), &a) != nil || a.Stdin {
		return nil, false
	}
	w, ok := askWords(a.Command)
	if !ok || len(w) < 2 || w[0] != ctl.Cmd || w[1] != "ask" {
		return nil, false
	}
	return w[1:], true
}

// askClient is how the clients see a root bash call that is only a
// `dunctl ask` the person will be shown: an ask_user call with the
// question as its args, so the ask panel and the question row are all they
// draw (no bash row beside them), and old clients, which know ask_user,
// need no change. ok false (the call stays bash) for a call that is not
// plain `dunctl ask`, that asks nothing (help, a parse error, a question
// checkAsk refuses, no one to ask), or a child's.
//
// A main agent's ask that makes its node (askNodeLink) asks no one in the
// chat, and one whose briefing is short (CheckBrief) is refused: those
// stay bash too, as history tells them (askRefused), so no ask_user row
// shows for a question no one was asked in the chat.
func (h *Harness) askClient(tool, rawArgs string) (map[string]any, bool) {
	if h.isChild() || h.askFunc() == nil || h.autoRound() {
		return nil, false
	}
	args, ok := askArgs(tool, rawArgs)
	if !ok || h.askNodeLink() != nil { // the main agent's ask makes a node: no one is asked in the chat
		return nil, false
	}
	words, _ := askCall(rawArgs)
	_, params, _, _, _ := ctl.Parse(words)
	raw, _ := json.Marshal(params)
	var p askParams
	_ = json.Unmarshal(raw, &p)
	if plansvc.CheckBrief(p.Options, p.Multi, p.brief()) != "" {
		return nil, false
	}
	return args, true
}

// askArgs is askClient's reading of the call alone, for a history read
// with no harness (SessionHistory: dund's snapshot) or after the fact: a
// plain `dunctl ask` fit to show, as ask_user's args. Who could be asked
// then is told by the call's result (askRefused).
func askArgs(tool, rawArgs string) (map[string]any, bool) {
	if clientToolName(tool, nil, "") != "exec" {
		return nil, false
	}
	words, ok := askCall(rawArgs)
	if !ok {
		return nil, false
	}
	_, params, _, help, err := ctl.Parse(words)
	if err != nil || help != "" {
		return nil, false
	}
	raw, _ := json.Marshal(params)
	var p askParams
	_ = json.Unmarshal(raw, &p)
	if checkAsk(strings.TrimSpace(p.Question), p.Options, p.Details, p.Multi, p.Recommended) != "" {
		return nil, false
	}
	args := map[string]any{"question": strings.TrimSpace(p.Question)}
	if len(p.Options) > 0 {
		args["options"] = p.Options
	}
	if len(p.Recommended) > 0 {
		args["recommended"] = p.Recommended
	}
	if d := p.details(); len(d) > 0 {
		args["details"] = d
	}
	if p.Multi {
		args["multi"] = true
	}
	if p.Closed {
		args["closed"] = true
	}
	return args, true
}

// askRefused reports whether a lone `dunctl ask` call's result says it
// asked no one in the chat: askRun's refusal (no one to ask, a round dun
// added), a sub-agent's question sent to its parent, or the main agent's
// question made its node (plansvc.NodeAdded). Such a call stays bash in
// history, as it was live.
func askRefused(result string) bool {
	r := strings.TrimSpace(result)
	return strings.HasPrefix(r, ctl.Cmd+" ask: ") || strings.HasPrefix(r, askedParent) || strings.HasPrefix(r, "Added as step ")
}

// askedParent starts a sub-agent's `dunctl ask` result.
const askedParent = "Asked. End your turn now"

// askWords splits a command into words as sh would, for a plain
// command only: single and double quotes and backslash escapes. Anything
// the shell would do more with (a pipe, a list, a redirect, an expansion,
// a glob, a comment, a second line) is not plain: ok false, and bash runs
// it.
func askWords(cmd string) (words []string, ok bool) {
	var cur strings.Builder
	inWord := false
	rs := []rune(strings.TrimSpace(cmd))
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == ' ' || r == '\t':
			if inWord {
				words, inWord = append(words, cur.String()), false
				cur.Reset()
			}
			continue
		case r == '\'':
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				j++
			}
			if j == len(rs) {
				return nil, false
			}
			cur.WriteString(string(rs[i+1 : j]))
			i = j
		case r == '"':
			j := i + 1
			for ; j < len(rs) && rs[j] != '"'; j++ {
				switch rs[j] {
				case '$', '`':
					return nil, false
				case '\\':
					if j+1 < len(rs) && strings.ContainsRune("$`\"\\", rs[j+1]) {
						j++
					}
				}
				cur.WriteRune(rs[j])
			}
			if j == len(rs) {
				return nil, false
			}
			i = j
		case r == '\\':
			if i+1 == len(rs) || rs[i+1] == '\n' {
				return nil, false
			}
			i++
			cur.WriteRune(rs[i])
		case strings.ContainsRune(";&|<>()$`*?[]{}~#\n\r", r):
			return nil, false
		default:
			cur.WriteRune(r)
		}
		inWord = true
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, len(words) > 0
}
