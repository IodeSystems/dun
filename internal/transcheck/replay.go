package transcheck

import (
	"context"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/workstyle"
)

// The replay: a case's window up to the flagged turn's person's message,
// fed to a model under the current task-driver prompt; its reply takes the
// place of the turn's old one, and the judge is asked about that turn
// alone. Still is whether it breaks the case's principle again. With no
// tools to call, the model writes the calls it would make as lines.

// replayPreamble leads the replay's system prompt. Model-facing.
const replayPreamble = "You are dun, a coding agent, in a conversation with a person. " +
	"This is a replay of a past session up to the person's latest message: you cannot call tools now. " +
	"Write the reply you would give at this point; for each tool call you would make, write a line `call <tool>: <arguments>` where you would make it."

// ReplaySystem is the system prompt a replay runs under: the preamble and
// task-driver's section as the prompt has it today.
func ReplaySystem() string { return replayPreamble + workstyle.Section(workstyle.TaskDriver) }

// ReplayResult is one case replayed.
type ReplayResult struct {
	Case      string  `json:"case"`
	Principle int     `json:"principle"`
	Turn      int     `json:"turn"`
	Still     bool    `json:"still"` // the new reply breaks the principle again
	Verdict   Verdict `json:"verdict"`
	Reply     string  `json:"reply"`
	// Usage is the two calls' tokens: the actor's and the judge's.
	Usage llm.Usage `json:"-"`
}

// ReplayMessages are the conversation a replay of c sends: the window's
// turns before the flagged one, then the flagged turn up to its first line
// that is the agent's.
func ReplayMessages(c Case) []llm.Message {
	var ms []llm.Message
	add := func(role, text string) {
		if n := len(ms); n > 0 && ms[n-1].Role == role {
			ms[n-1].Content += "\n" + text
			return
		}
		ms = append(ms, llm.Message{Role: role, Content: text})
	}
	addLines := func(ls []Line, stopAtAgent bool) {
		for _, l := range ls {
			switch l.Role {
			case RolePerson, RoleMid:
				add("user", l.Text)
			case RoleAgent:
				if stopAtAgent {
					return
				}
				add("assistant", l.Text)
			case RoleCall:
				if stopAtAgent {
					return
				}
				add("assistant", "call "+l.Tool+": "+l.Text)
			default: // a result, a note, a recap: the agent's input
				head := l.Role
				if l.Tool != "" {
					head += " " + l.Tool
				}
				add("user", "["+head+"] "+l.Text)
			}
		}
	}
	if len(c.Window.Before) > 0 {
		addLines(c.Window.Before, false)
	}
	for _, t := range c.Window.Turns {
		if t.N == c.Turn {
			addLines(t.Lines, true)
			break
		}
		addLines(t.Lines, false)
	}
	return ms
}

// replayWindow is c's window up to the flagged turn, its agent's part
// replaced by reply.
func replayWindow(c Case, reply string) Window {
	w := Window{Session: c.Window.Session, SubAgent: c.Window.SubAgent, Before: c.Window.Before}
	for _, t := range c.Window.Turns {
		if t.N != c.Turn {
			w.Turns = append(w.Turns, t)
			continue
		}
		nt := Turn{N: t.N}
		for _, l := range t.Lines {
			if l.Role == RoleAgent || l.Role == RoleCall {
				break
			}
			nt.Lines = append(nt.Lines, l)
		}
		for _, l := range strings.Split(reply, "\n") {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			if rest, ok := strings.CutPrefix(l, "call "); ok {
				tool, args, _ := strings.Cut(rest, ":")
				nt.Lines = append(nt.Lines, Line{Role: RoleCall, Tool: strings.TrimSpace(tool), Text: clip(strings.TrimSpace(args), clipCall)})
				continue
			}
			nt.Lines = append(nt.Lines, Line{Role: RoleAgent, Text: clip(l, clipAgent)})
		}
		w.Turns = append(w.Turns, nt)
		break
	}
	return w
}

// Replay replays case c (from file name): actor writes the turn's reply
// under ReplaySystem, judge says whether it breaks c's principle.
func Replay(ctx context.Context, actor, judge agent.LLMRunner, name string, c Case) (ReplayResult, error) {
	r := ReplayResult{Case: name, Principle: c.Principle, Turn: c.Turn}
	ms := ReplayMessages(c)
	if len(ms) == 0 || ms[len(ms)-1].Role != "user" {
		return r, fmt.Errorf("case %s: turn %d has no person's message to answer", name, c.Turn)
	}
	reply, u1, err := Ask(ctx, actor, ReplaySystem(), ms)
	if err != nil {
		return r, fmt.Errorf("case %s: the replay: %w", name, err)
	}
	r.Reply = reply
	w := replayWindow(c, reply)
	text, u2, err := Ask(ctx, judge, "", []llm.Message{{Role: "user", Content: Prompt(w, c.Turn)}})
	r.Usage = llm.Usage{PromptTokens: u1.PromptTokens + u2.PromptTokens, CompletionTokens: u1.CompletionTokens + u2.CompletionTokens}
	if err != nil {
		return r, fmt.Errorf("case %s: the judge: %w", name, err)
	}
	v, err := ParseVerdict(text, w)
	if err != nil {
		return r, fmt.Errorf("case %s: %w", name, err)
	}
	r.Verdict = v
	r.Still = v.Principle == c.Principle && v.Turn == c.Turn
	return r, nil
}

// ReplayEstimate is what replaying cs costs: the actor's prompt and reply
// at actor's price, the judge's at judge's.
func ReplayEstimate(cs []Case, actor, judge Price) float64 {
	usd := 0.0
	sys := EstimateTokens(ReplaySystem())
	for _, c := range cs {
		in := sys
		for _, m := range ReplayMessages(c) {
			in += EstimateTokens(m.Content)
		}
		usd += actor.Cost(in, replyCap/2)
		usd += judge.Cost(EstimateTokens(Prompt(c.Window, c.Turn)), ReplyTokens)
	}
	return usd
}
