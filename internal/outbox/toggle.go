package outbox

import (
	"encoding/json"
	"os"
	"strings"
	"unicode"
)

// The toggle (Carl 2026-12-17; docs/modes-plan.md "What the harness
// enforces"): the outbox is a rules append a person turns on or off, "some
// people don't care". On, a session's prompt has the outbox section and
// the publish gate refuses a publishing call with no approved item; off,
// neither: the calls pass (the item's id, if one is sent, still taken
// out). It is fixed when a session starts, as its profile is, so the
// prompt keeps its cache, and it combines with any work-style profile.

// Parse reads an on/off value: on, true, yes, 1 and off, false, no, 0
// (case and space ignored); ok false for anything else.
func Parse(v string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "true", "yes", "1":
		return true, true
	case "off", "false", "no", "0":
		return false, true
	}
	return false, false
}

// Word is on's word: "on" or "off".
func Word(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// Default is the outbox's setting when a session names none: configured
// (the person's config key) when set; else on when the store at path
// already holds the person's outbox use (an approval or a revision: they
// used it before the toggle existed, so it stays on for them); else off,
// a new install's default.
func Default(configured *bool, path string) bool {
	if configured != nil {
		return *configured
	}
	return Used(path)
}

// Used: the store file at path holds an approval or a revision.
func Used(path string) bool {
	if path == "" {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var f storeFile
	if json.Unmarshal(b, &f) != nil {
		return false
	}
	return len(f.Approvals) > 0 || len(f.Revisions) > 0
}

// Strip is args without the item's id (Arg): what a call sends on when
// the gate does not apply (the outbox off, or a tool it does not gate).
func Strip(args map[string]any) map[string]any {
	if _, ok := args[Arg]; !ok {
		return args
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		if k != Arg {
			out[k] = v
		}
	}
	return out
}

// publishVerbs are the words of a tool's name that read as publishing.
var publishVerbs = map[string]bool{"send": true, "post": true, "publish": true, "reply": true, "forward": true,
	"broadcast": true, "announce": true, "tweet": true, "toot": true, "comment": true, "submit": true, "share": true}

// readVerbs start a name that only reads: "list_comments", "get_post".
var readVerbs = map[string]bool{"get": true, "list": true, "read": true, "search": true, "fetch": true, "find": true,
	"describe": true, "show": true, "query": true, "count": true, "view": true, "lookup": true, "check": true}

// LooksPublishing: tool's name reads as one that publishes (a word of it
// is send, post, publish, comment, reply, …) and does not start with a
// reading verb. The rules decide what is gated; this only picks the
// ungated tools worth a nudge.
func LooksPublishing(tool string) bool {
	ws := nameWords(tool)
	if len(ws) == 0 || readVerbs[ws[0]] {
		return false
	}
	for _, w := range ws {
		if publishVerbs[w] || publishVerbs[strings.TrimSuffix(w, "s")] {
			return true
		}
	}
	return false
}

// nameWords splits a tool's name into lower-case words: at _ - . / space
// and at a camelCase step.
func nameWords(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case r == '_' || r == '-' || r == '.' || r == '/' || unicode.IsSpace(r):
			flush()
		case unicode.IsUpper(r) && i > 0 && unicode.IsLower(rs[i-1]):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return out
}

// Nudge is the one line for a call the rules do not gate whose tool reads
// as publishing (LooksPublishing): never a refusal, the call goes on. ""
// for any other call, and for one the rules gate.
func (g *Gate) Nudge(server, tool string, args map[string]any, marks Marked) string {
	if _, gated := g.Rules.Find(server, tool, args, marks); gated || !LooksPublishing(tool) {
		return ""
	}
	for _, m := range marks {
		if m == "!"+tool {
			return "" // the person marked it as not publishing
		}
	}
	return "outbox: " + tool + " on " + server + " may publish as the person, and no outbox rule names it, so it was not gated. " +
		"If it did publish, it should have been an outbox item first; the person can mark the server's mcp entry \"outbox\": [\"" + tool + "\"] (or \"!" + tool + "\" if it does not publish)."
}
