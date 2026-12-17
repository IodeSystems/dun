package plansvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The MCP surface: the verbs as MCP tools, once, so every host mounts the
// same definitions (dund's MCP socket, the ACP gateway's built-in server).
// A host lists Tools in tools/list, sends a tools/call to Call with the
// caller's plan and name, and gives Instructions as the server's
// instructions. The tools take the plan from the host (the caller's), not
// from their arguments.

// Tool is one MCP tool definition, as tools/list carries it.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// param is one tool argument.
type param struct {
	name, typ, desc string
	required        bool
}

// toolSpec is one tool: its definition and its call.
type toolSpec struct {
	name, desc string
	params     []param
	call       func(ctx context.Context, s *Service, plan, by string, a toolArgs) (string, error)
}

// toolArgs are every tool's arguments; each reads its own.
type toolArgs struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Effort       string   `json:"effort"`
	DoneWhen     string   `json:"done_when"`
	Report       string   `json:"report"`
	Body         string   `json:"body"`
	Needs        []string `json:"needs"`
	Files        []string `json:"files"`
	Risks        string   `json:"risks"`
	Account      string   `json:"account"`
	Reason       string   `json:"reason"`
	BlockedBy    string   `json:"blocked_by"`
	ReadyWhen    string   `json:"ready_when"`
	CheckTimeout string   `json:"check_timeout"`
	Question     string   `json:"question"`
	Options      []string `json:"options"`
	Details      []string `json:"details"`
	Recommend    string   `json:"recommend"`
	Doc          string   `json:"doc"`
	Picks        []string `json:"picks"`
	Kind         string   `json:"kind"`
	Why          string   `json:"why"`
	Text         string   `json:"text"`
	Replace      bool     `json:"replace"`
	On           []string `json:"on"`
}

var idParam = param{"id", "string", "the step's id", true}

func statusTool(name, desc string, to taskgraph.Status, why string, extra ...param) toolSpec {
	ps := []param{idParam}
	if why != "" {
		ps = append(ps, param{why, "string", map[string]string{"account": "how the done-when was met (what you ran, what it showed)",
			"reason": "why"}[why], true})
	}
	ps = append(ps, extra...)
	return toolSpec{name: name, desc: desc, params: ps, call: func(ctx context.Context, s *Service, plan, by string, a toolArgs) (string, error) {
		w := a.Reason
		if why == "account" {
			w = a.Account
		}
		var timeout = s.timeout()
		if a.CheckTimeout != "" {
			t, err := ParseTimeout(a.CheckTimeout, timeout)
			if err != nil {
				return "", fmt.Errorf("check_timeout: %w", err)
			}
			timeout = t
		}
		return s.Verbs(plan, by, strings.TrimPrefix(name, "plan_")).SetStatus(ctx, StatusArgs{ID: a.ID, To: to, Why: w,
			BlockedBy: a.BlockedBy, ReadyWhen: a.ReadyWhen, CheckTimeout: timeout})
	}}
}

// tools is the surface, in the order tools/list gives it.
var tools = []toolSpec{
	{name: "plan_show", desc: "Show the plan: one line per step, then what is ready; with id, that step's whole section.",
		params: []param{{"id", "string", "a step (default: the whole plan)", false}},
		call: func(_ context.Context, s *Service, plan, by string, a toolArgs) (string, error) {
			return s.Verbs(plan, by, "show").Show(a.ID)
		}},
	{name: "plan_add", desc: "Add a step, as todo. Give it a done-when that proves it: a backticked command (`go test ./parser` passes) that plan_close runs.",
		params: []param{{"title", "string", "the step's title", true},
			{"done_when", "string", "how it is known done: a backticked command that must pass", true},
			{"needs", "array", "the ids of the steps it waits on; another plan's step as <plan>#<step> (a task's id or title slug)", false},
			{"effort", "string", "how hard: low, medium or high", false},
			{"body", "string", "the step's context: links, notes, what to do", false},
			{"report", "string", "what its report must contain", false},
			{"files", "array", "the files it may change", false},
			{"risks", "string", "what could go wrong", false}},
		call: func(ctx context.Context, s *Service, plan, by string, a toolArgs) (string, error) {
			_, out, err := s.Verbs(plan, by, "add").Add(ctx, AddArgs{Title: a.Title, Effort: a.Effort, DoneWhen: a.DoneWhen, Report: a.Report,
				Body: a.Body, Needs: a.Needs, Files: a.Files, Risks: a.Risks})
			return out, err
		}},
	statusTool("plan_start", "Mark a step [>] doing. Every step it needs must be done; a blocked step starts again.", taskgraph.Doing, ""),
	statusTool("plan_close", "Mark a step [x] done, with an account of how its done-when was met. Its backticked done-when command runs first, and a failing one refuses the close: the step stays open.",
		taskgraph.Done, "account", param{"check_timeout", "string", "bound on the done-when check (90s, 10m; default 5m)", false}),
	statusTool("plan_block", "Mark a step [!] blocked on something outside the plan, with why. blocked_by says who or what it waits on (you: the person); ready_when, the event that frees it. plan_start takes it back.",
		taskgraph.Blocked, "reason", param{"blocked_by", "string", "who or what it waits on: you (the person), a name, step N", false},
		param{"ready_when", "string", "what frees it: the event, or a command whose output changes when it happens", false}),
	{name: "plan_needs", desc: "Set the steps a step waits on, replacing its needs (an empty list or [\"none\"]: none); or, with on, add steps of other plans it waits on. " +
		"Another plan's step is <plan>#<step>: the plan is a task's id or a slug of its title. The step starts only once that step is done; you are woken then, with its account. No polling, no watch.",
		params: []param{idParam, {"needs", "array", "the steps it waits on, replacing its needs: ids of this plan's, <plan>#<step> of another's", false},
			{"on", "array", "steps of other plans to add to its needs, <plan>#<step> each", false}},
		call: func(ctx context.Context, s *Service, plan, by string, a toolArgs) (string, error) {
			v := s.Verbs(plan, by, "needs")
			switch {
			case len(a.On) > 0 && a.Needs != nil:
				return "", errors.New("plan_needs: needs (replace) or on (add), not both")
			case len(a.On) > 0:
				return v.NeedsOn(ctx, a.ID, a.On)
			case a.Needs == nil:
				return "", errors.New("plan_needs: needs (the steps it waits on, replacing them) or on (other plans' steps to add)")
			}
			return v.Needs(ctx, a.ID, a.Needs)
		}},
	statusTool("plan_drop", "Mark a step [-] dropped, with why. Steps are dropped, never deleted.", taskgraph.Dropped, "reason"),
	{name: "plan_reopen", desc: "Send a step back, with what is wrong: a done step is todo again. After 2 reopens the step is blocked instead, for a decision.",
		params: []param{idParam, {"reason", "string", "what is wrong", true}},
		call: func(ctx context.Context, s *Service, plan, by string, a toolArgs) (string, error) {
			return s.Verbs(plan, by, "reopen").Reopen(ctx, a.ID, a.Reason)
		}},
	{name: "plan_ask", desc: "Ask the person something a step waits on, without holding your turn: the step goes [!] blocked by you with the ask attached, and the answer arrives later, recorded in the step's body. " +
		"Only for judgement, a choice, an approval or information you cannot get yourself. Kinds: answer (options, one recommended), approve (doc: a file to approve), choose (picks: 2 to 8 images), text (their words).",
		params: []param{idParam, {"question", "string", "the question, one line", true},
			{"options", "array", "answer: the options", false}, {"details", "array", "answer: one line per option, its tradeoff", false},
			{"recommend", "string", "answer: the option you recommend, as written", false},
			{"doc", "string", "approve: the document's path", false}, {"picks", "array", "choose: the images' paths", false},
			{"kind", "string", "answer, approve, choose or text (default: from what is given)", false},
			{"why", "string", "why it matters, one line", false}},
		call: func(ctx context.Context, s *Service, plan, by string, a toolArgs) (string, error) {
			return s.Ask(ctx, plan, by, AskOpts{Step: a.ID, Question: a.Question, Options: a.Options, Details: a.Details,
				Recommend: a.Recommend, Doc: a.Doc, Picks: a.Picks, Kind: a.Kind, Why: a.Why})
		}},
	{name: "plan_import", desc: "Make a plan text (dun's plan format: \"## <id> [ ] <title>\" per step, then its field lines) the plan. Every problem is reported at once, with its line, and nothing is imported. A plan that has steps is kept unless replace.",
		params: []param{{"text", "string", "the plan's text", true}, {"replace", "boolean", "replace a plan that has steps", false}},
		call: func(ctx context.Context, s *Service, plan, by string, a toolArgs) (string, error) {
			return s.Import(ctx, plan, by, a.Text, a.Replace)
		}},
}

// Tools are the MCP tool definitions.
func Tools() []Tool {
	out := make([]Tool, 0, len(tools))
	for _, t := range tools {
		props := map[string]any{}
		var req []string
		for _, p := range t.params {
			sch := map[string]any{"type": p.typ, "description": p.desc}
			if p.typ == "array" {
				sch["items"] = map[string]any{"type": "string"}
			}
			props[p.name] = sch
			if p.required {
				req = append(req, p.name)
			}
		}
		schema := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			schema["required"] = req
		}
		b, _ := json.Marshal(schema)
		out = append(out, Tool{Name: t.name, Description: t.desc, InputSchema: b})
	}
	return out
}

// ToolNames are the tools' names.
func ToolNames() []string {
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = t.name
	}
	return out
}

// ErrNoTool is Call's error for a name that is not one of Tools.
var ErrNoTool = errors.New("no such plan tool")

// Call runs tool name with args (its JSON arguments) on plan for by (the
// caller: an owner is not told its own changes). The answer and the error
// are in the tools' words, not dunctl's (ToolWords).
func (s *Service) Call(ctx context.Context, plan, by, name string, args json.RawMessage) (string, error) {
	for _, t := range tools {
		if t.name != name {
			continue
		}
		var a toolArgs
		if len(args) > 0 && string(args) != "null" {
			if err := json.Unmarshal(args, &a); err != nil {
				return "", fmt.Errorf("%s: arguments: %w", name, err)
			}
		}
		a.ID = strings.TrimSpace(a.ID)
		out, err := t.call(ctx, s, plan, by, a)
		if err != nil {
			return "", errors.New(ToolWords.Replace(err.Error()))
		}
		return ToolWords.Replace(out), nil
	}
	return "", fmt.Errorf("%w: %s (%s)", ErrNoTool, name, strings.Join(ToolNames(), ", "))
}

// ToolWords puts a verb's answer, written for dunctl, in the MCP tools'
// words.
var ToolWords = strings.NewReplacer(
	"dunctl plan show", "plan_show", "dunctl plan add", "plan_add", "dunctl plan start", "plan_start",
	"dunctl plan close", "plan_close", "dunctl plan block", "plan_block", "dunctl plan needs", "plan_needs",
	"dunctl plan drop", "plan_drop", "dunctl plan reopen", "plan_reopen", "dunctl plan ask", "plan_ask",
	"dunctl plan import", "plan_import",
	"--account ", "account=", "--reason ", "reason=", "--check-timeout ", "check_timeout=", "--blocked-by ", "blocked_by=",
	"--ready-when ", "ready_when=", "--replace", "replace=true", "--set ", "needs=", "--on ", "on=", "--effort ", "effort=", "--done-when ", "done_when=",
	"--recommend", "recommend", "--detail", "details", "--doc", "doc", "--pick", "picks", "--kind", "kind",
	"$DUN_PLAN", "plan_show",
)
