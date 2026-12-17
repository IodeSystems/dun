// Package outbox is the publish gate's rules and record (docs/dun-acp.md
// "Outbox"; aw4 i_1ma15bffm9jz6fsjxxpsjq). Carl, 2026-12-17: "Outbox is
// for anything that will be public as me": what goes out as the person
// is an outbox item in a plan (planfile's outbox fields), approved by the
// person in the desk, and a tool call that publishes is refused unless it
// carries an approved item's id and matches it: a text item's call holds
// the approved text, a draft item's names the approved draft at the
// approved version.
//
// The rules (which tools publish, and how a call is matched to an item)
// are data (rules.json), with what a server's MCP entry marks "outbox"
// beside them. The record (Store) is the gateway's: the approvals it made
// when the person approved, and the person's revisions of a text item. The
// gate itself (Gate) is called by the gateway on each MCP call it proxies,
// before the call goes on, with the item's id taken out of the arguments.
package outbox

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// Arg is the argument a publishing call carries the approved item's id
// in (tasksvc.OutboxArg): taken out before the call goes on.
const Arg = "_outbox"

//go:embed rules.json
var rulesJSON []byte

// Rule is one tool that publishes as the person, and how a call of it is
// matched to an approved item.
type Rule struct {
	// Tool is the tool's name, exactly.
	Tool string `json:"tool"`
	// Server: substrings one of which the server's id must hold ("" any
	// server), for a name common to many servers ("reply").
	Server []string `json:"server,omitempty"`
	// When: the call is gated only when each argument has that value;
	// Unless: not when each has it (a call that makes a draft).
	When   map[string]any `json:"when,omitempty"`
	Unless map[string]any `json:"unless,omitempty"`
	// Text is the argument the text goes in (a text item's check); ""
	// any string argument must equal the approved text.
	Text string `json:"text,omitempty"`
	// Link is the draft as the call names it, "{arg}" filled in from the
	// arguments: the approved link must contain it ("" not checked).
	Link string `json:"link,omitempty"`
	// VersionArg is an argument holding the draft's version: equal to the
	// approved one, or set to it when the call leaves it out (the system
	// then refuses a draft that moved on).
	VersionArg string `json:"versionArg,omitempty"`
	// Read reads the draft's version now: tried in order, the first that
	// answers decides.
	Read []Read `json:"read,omitempty"`
}

// Read is a tool call that reads a draft's version: its arguments ("{arg}"
// filled in from the publishing call's), the value's path in the result
// (dotted, into its structured content or its first text as JSON), and
// whether the version is that value's sha256 (a mail draft's text).
type Read struct {
	Tool string            `json:"tool"`
	Args map[string]string `json:"args,omitempty"`
	Path string            `json:"path"`
	Hash bool              `json:"hash,omitempty"`
}

// Rules are every rule, the defaults first.
type Rules []Rule

// Defaults are rules.json's rules.
func Defaults() Rules {
	var f struct {
		Rules Rules `json:"rules"`
	}
	if err := json.Unmarshal(rulesJSON, &f); err != nil {
		panic("outbox: rules.json: " + err.Error())
	}
	return f.Rules
}

// Marked are a server's MCP entry's outbox marks: tool names it gates
// beside the rules ("*" every tool), and "!tool" one it does not.
type Marked []string

// Find is the rule that gates a call of tool on server with args (marks
// are the server entry's), and whether it is gated at all.
func (rs Rules) Find(server, tool string, args map[string]any, marks Marked) (Rule, bool) {
	for _, m := range marks {
		if m == "!"+tool {
			return Rule{}, false
		}
	}
	for _, r := range rs {
		if r.Tool != tool || !serverMatch(r.Server, server) {
			continue
		}
		if len(r.When) > 0 && !argsHave(args, r.When) {
			return Rule{}, false
		}
		if len(r.Unless) > 0 && argsHave(args, r.Unless) {
			return Rule{}, false
		}
		return r, true
	}
	for _, m := range marks {
		if m == tool || m == "*" {
			return Rule{Tool: tool}, true
		}
	}
	return Rule{}, false
}

func serverMatch(subs []string, server string) bool {
	if len(subs) == 0 {
		return true
	}
	s := strings.ToLower(server)
	for _, x := range subs {
		if strings.Contains(s, strings.ToLower(x)) {
			return true
		}
	}
	return false
}

// argsHave: each of want is in args with that value (a number as JSON
// gives it, a bool, a string).
func argsHave(args map[string]any, want map[string]any) bool {
	for k, v := range want {
		got, ok := args[k]
		if !ok || !sameValue(got, v) {
			return false
		}
	}
	return true
}

func sameValue(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

// fill is t with each "{arg}" replaced by args' value; ok false when one
// is missing.
func fill(t string, args map[string]any) (string, bool) {
	var b strings.Builder
	for {
		i := strings.IndexByte(t, '{')
		if i < 0 {
			b.WriteString(t)
			return b.String(), true
		}
		j := strings.IndexByte(t[i:], '}')
		if j < 0 {
			b.WriteString(t)
			return b.String(), true
		}
		b.WriteString(t[:i])
		v, ok := args[t[i+1:i+j]]
		if !ok || v == nil || fmt.Sprint(v) == "" {
			return "", false
		}
		b.WriteString(fmt.Sprint(v))
		t = t[i+j+1:]
	}
}
