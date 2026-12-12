package harness

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// title_for_user (Carl 2026-12-11; docs/decisions.md "title_for_user"): every
// tool the model is offered gets one optional string property, a line for the
// person watching, as a thinking step's `# <what>` heading is (tui
// thinkTitle). dun strips it from the arguments before anything runs the call
// (withTitleForUser, outermost in the chain), so no tool, built-in or MCP, sees
// it; the call record keeps it: ToolStart.TitleForUser, the tool_call event's
// title_for_user, history's item, the ACP tool_call's title, the TUI's line.
//
// On for a session a person watches: not a sub-agent, not --non-interactive,
// not --worker (as the thinking-heading sentence), and not with
// Config.NoTitleForUser (DUN_TITLE_FOR_USER=0, config title_for_user:false). A
// provider that refuses the schema turns it off for the session: the request
// is sent again without it, the next rebuild leaves it out, one log line and
// one notice say so (showSend).

// showField is the property's name in every tool's schema and in the call's
// arguments, the one place it is spelled for the model (the prompt sentence
// and the refusal check read it). title_for_user, not show_to_user (Carl's
// first name for it, 2026-12-11), which reads as a boolean ("should this
// be shown?"); not title, which real tools' parameters use; not summary,
// which invites sentences. The events' and history's JSON key is
// title_for_user too, fixed: a client reads that, not this.
const showField = "title_for_user"

// showDesc is the property's description (Carl's text, 2026-12-11).
const showDesc = "One short line for the person watching: what this call does and why, in their terms, " +
	"e.g. 'Checking the release workflow's test step'. Not shown to the tool."

// showProp is the property as the schema carries it.
func showProp() map[string]any {
	return map[string]any{"type": "string", "description": showDesc}
}

// showOn says the session offers title_for_user now.
func (h *Harness) showOn() bool {
	return h != nil && !h.cfg.NoTitleForUser && !h.cfg.NonInteractive && !h.cfg.Worker && !h.isChild() && !h.showOff.Load()
}

// injectShow is defs with title_for_user added to each tool's parameters, and
// the names of the tools that declare a title_for_user of their own (left
// alone, and never stripped: it is their argument). A strict tool is skipped:
// OpenAI's strict mode wants every property in required, and a field the
// model must fill on every call is not what an optional line is. A schema
// with additionalProperties:false or a required list takes it as an optional
// property (it is named, so it is not additional). defs is not changed.
func injectShow(defs []llm.ToolDef) (out []llm.ToolDef, native map[string]bool) {
	out = make([]llm.ToolDef, len(defs))
	for i, d := range defs {
		out[i] = d
		if d.Function.Strict != nil && *d.Function.Strict {
			continue
		}
		schema := schemaCopy(d.Function.Parameters)
		if schema == nil {
			continue // a schema dun cannot read is sent as it is
		}
		props, _ := schema["properties"].(map[string]any)
		if props == nil {
			props = map[string]any{}
		}
		if _, ok := props[showField]; ok {
			if native == nil {
				native = map[string]bool{}
			}
			native[d.Function.Name] = true
			continue
		}
		props[showField] = showProp()
		schema["properties"] = props
		if _, ok := schema["type"]; !ok {
			schema["type"] = "object"
		}
		out[i].Function.Parameters = schema
	}
	return out, native
}

// schemaCopy is a deep copy of a tool's parameters as a map: nil
// parameters are an empty object schema; a schema that is not an object
// (or does not decode as one) is nil.
func schemaCopy(p any) map[string]any {
	if p == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m == nil {
		return nil
	}
	if t, ok := m["type"].(string); ok && t != "object" {
		return nil
	}
	return m
}

// stripShowDefs is defs with the title_for_user dun added taken out again (a
// provider refused it mid-turn): native's tools keep theirs.
func stripShowDefs(defs []llm.ToolDef, native map[string]bool) []llm.ToolDef {
	out := make([]llm.ToolDef, len(defs))
	for i, d := range defs {
		out[i] = d
		m, ok := d.Function.Parameters.(map[string]any)
		if !ok || native[d.Function.Name] {
			continue
		}
		props, _ := m["properties"].(map[string]any)
		if _, has := props[showField]; !has {
			continue
		}
		c := schemaCopy(m)
		delete(c["properties"].(map[string]any), showField)
		out[i].Function.Parameters = c
	}
	return out
}

// hasShow says some tool in defs carries a title_for_user dun added.
func hasShow(defs []llm.ToolDef, native map[string]bool) bool {
	for _, d := range defs {
		if native[d.Function.Name] {
			continue
		}
		if m, ok := d.Function.Parameters.(map[string]any); ok {
			if props, _ := m["properties"].(map[string]any); props != nil {
				if _, has := props[showField]; has {
					return true
				}
			}
		}
	}
	return false
}

// splitShow takes title_for_user out of a call's JSON arguments: the
// arguments without it (byte-identical when it is absent) and its value,
// trimmed to one line. A value that is not a string is dropped all the same.
func splitShow(args string) (string, string) {
	if !strings.Contains(args, showField) {
		return args, ""
	}
	// Raw values: the other arguments go on as the model wrote them (no
	// number through a float64, no string re-escaped).
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &m) != nil {
		return args, ""
	}
	v, ok := m[showField]
	if !ok {
		return args, ""
	}
	delete(m, showField)
	b, err := json.Marshal(m)
	if err != nil {
		return args, ""
	}
	var s string
	_ = json.Unmarshal(v, &s)
	return string(b), showLine(s)
}

// showLine is a value as one plain line: its first non-blank line, spaces
// collapsed, a leading heading mark or a bold span's stars taken off (a
// model that copied its thinking heading's form): plain text, no prefix.
func showLine(s string) string {
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.Join(strings.Fields(ln), " ")
		ln = strings.TrimSpace(strings.TrimLeft(ln, "#"))
		ln = strings.Trim(ln, "*_")
		if ln != "" {
			return ln
		}
	}
	return ""
}

type showKey struct{}

// callShow is the title_for_user withTitleForUser took off the call ctx runs.
func callShow(ctx context.Context) string {
	s, _ := ctx.Value(showKey{}).(string)
	return s
}

// withTitleForUser is outermost in the chain: it takes title_for_user out of
// the arguments before any other wrapper reads them (the loop guards, the
// ledger, the tool, an MCP server) and hands it on in the context, where
// withToolEvents puts it on the call's event. A tool that declares the
// field itself (native) gets it as an argument, as it asked.
func withTitleForUser(inner agent.ToolDispatcher, native map[string]bool) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if native[tc.Function.Name] {
			return inner(ctx, tc)
		}
		args, show := splitShow(tc.Function.Arguments)
		tc.Function.Arguments = args
		if show != "" {
			ctx = context.WithValue(ctx, showKey{}, show)
		}
		return inner(ctx, tc)
	}
}

// showState is what the session knows of title_for_user beyond showOn: the
// tools that declare their own, as of the last rebuild.
type showState struct {
	mu     sync.Mutex
	native map[string]bool
}

func (s *showState) setNative(n map[string]bool) {
	s.mu.Lock()
	s.native = n
	s.mu.Unlock()
}

func (s *showState) nativeSet() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.native
}

// schemaRefusal reads a provider's error as a refusal of the tools' schema:
// a 4xx that names title_for_user, or a tool schema's parts (an unknown or
// extra property, additionalProperties, a strict or function-parameters
// complaint). Anything else (a 5xx, a window overflow, a rate limit) is not.
var (
	status4xx    = regexp.MustCompile(`status 4\d\d`)
	schemaWords  = regexp.MustCompile(`(?i)` + regexp.QuoteMeta(showField) + `|additional ?propert|unknown (property|field|parameter)|extra (fields?|inputs?)|invalid[_ ]?(function|tool)[_ ]?(param|schema|definition)|invalid schema|json ?schema|input_schema|tools?\[\d+\]|parameters`)
	refusalWords = regexp.MustCompile(`(?i)input too large|context[_ ]length|exceed_context|context size|rate limit|quota|budget`)
)

func schemaRefusal(msg string) bool {
	if !status4xx.MatchString(msg) || refusalWords.MatchString(msg) && !strings.Contains(msg, showField) {
		return false
	}
	return schemaWords.MatchString(msg)
}

// showSend is one round's request with the title_for_user fallback: once the
// session has turned it off, the tools go without it; a request that has it
// and is refused for its schema goes again without it, and the session
// turns it off (once: a log line and a notice). A refusal is the request's
// error: agentkit's client returns a 4xx before any stream. The stream is
// never read here: a goroutine between the client and the tee would hold
// chunks an interrupt's partial capture must see (reasoning.go;
// TestInterrupt_SavesPartialAndMarker failed with one).
func (h *Harness) showSend(ctx context.Context, r agent.LLMRunner, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	native := h.show.nativeSet()
	if !hasShow(tools, native) {
		return r.ChatStream(ctx, msgs, tools, opts)
	}
	if h.showOff.Load() {
		return r.ChatStream(ctx, msgs, stripShowDefs(tools, native), opts)
	}
	in, err := r.ChatStream(ctx, msgs, tools, opts)
	if err != nil && schemaRefusal(err.Error()) {
		h.noteShowRefused(err.Error())
		return r.ChatStream(ctx, msgs, stripShowDefs(tools, native), opts)
	}
	return in, err
}

// noteShowRefused turns title_for_user off for the session, once: the next
// rebuild leaves it out of the tools (applyTools; a turn holding the lock
// applies it on its way out).
func (h *Harness) noteShowRefused(why string) {
	if h.showOff.Swap(true) {
		return
	}
	if len(why) > 300 {
		why = why[:300] + "…"
	}
	log.Printf("dun: the provider refused the tools' title_for_user field; sent again without it, and off for this session: %s", why)
	if h.cfg.OnNotify != nil {
		h.cfg.OnNotify("title_for_user: " + h.cfg.Endpoint.Model + " refused the tool schema's title_for_user field; it is off for this session")
	}
	h.applyTools()
}
