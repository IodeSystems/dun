package harness

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// The session's name, as a side call (the ACP bridge's _dun/session/name;
// the gateway asks once a new session's first turn ended, docs/decisions.md
// "Sessions name themselves"). It used to be the gateway's rename nudge, a
// prompt and so a turn: it marked the chat Working, moved it in the Asks
// list, and an approval made meanwhile waited behind it. A side call is
// none of those: no turn, no turn state, the turn queue untouched. Its
// spend is the session's, as every side call's (kind "name").

// nameInstruction asks for the name. The conversation is quoted, not
// replayed, so the call is short and nothing in it reads as a request to
// act.
const nameInstruction = "Name this conversation for the task at hand: 3 words or fewer, shorter is better. Reply with the name only: no quotes, no punctuation, nothing else."

// nameQuote caps each part of the conversation the call quotes, in runes.
const nameQuote = 1500

// nameMax caps the name, in runes (the gateway's titleMax).
const nameMax = 40

// errNothingToName: no message from the person yet.
var errNothingToName = errors.New("nothing to name yet: the person has said nothing")

// NameSession is the session's name for the task at hand: one side call
// over the person's first message and the latest answer.
func (h *Harness) NameSession(ctx context.Context) (string, error) {
	if h.Session == nil || h.Session.Runner == nil || h.Session.Store == nil {
		return "", errors.New("no model to ask")
	}
	entries, err := h.Session.Store.Context(ctx, h.Session.SessionID)
	if err != nil {
		return "", err
	}
	first, answer := "", ""
	for _, e := range entries {
		switch {
		case e.Kind == agent.KindUser && first == "" && PersonText(e.Content):
			first = e.Content
		case e.Kind == agent.KindAssistant && strings.TrimSpace(e.Content) != "":
			answer = e.Content
		}
	}
	if first == "" {
		return "", errNothingToName
	}
	q := nameInstruction + "\n\nThe person asked:\n" + clipRunes(first, nameQuote)
	if answer != "" {
		q += "\n\nThe assistant answered:\n" + clipRunes(answer, nameQuote)
	}
	start := time.Now()
	ch, err := h.sideRunner("name", untee(h.Session.Runner)).ChatStream(ctx, []llm.Message{{Role: "user", Content: q}}, nil, nil)
	if err != nil {
		h.noteSideCall("name", start, nil)
		return "", err
	}
	var out strings.Builder
	var usage *llm.Usage
	for c := range ch { // to the close: the usage may follow the finish
		if c.Error != "" {
			h.noteSideCall("name", start, c.Usage)
			for range ch {
			}
			return "", errors.New(c.Error)
		}
		out.WriteString(c.Content)
		if c.Usage != nil {
			usage = c.Usage
		}
	}
	h.noteSideCall("name", start, usage)
	name := nameOf(out.String())
	if name == "" {
		return "", errors.New("the model gave no name")
	}
	return name, nil
}

// nameOf is a reply as a name: its first line with words, quotes and
// end punctuation off, spaces collapsed, at most nameMax runes.
func nameOf(reply string) string {
	line := ""
	for _, l := range strings.Split(reply, "\n") {
		if strings.TrimSpace(l) != "" {
			line = l
			break
		}
	}
	line = strings.TrimSpace(line)
	if len(line) >= 5 && strings.EqualFold(line[:5], "name:") {
		line = line[5:]
	}
	line = strings.Trim(line, "\"'`*_.:;!?“”‘’ ")
	line = strings.Join(strings.Fields(line), " ")
	if utf8.RuneCountInString(line) > nameMax {
		line = strings.TrimSpace(string([]rune(line)[:nameMax]))
	}
	return line
}

// clipRunes is s cut to n runes, marked when cut.
func clipRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + " …"
}
