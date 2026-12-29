package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func assistantWrite(args map[string]any) json.RawMessage {
	a, _ := json.Marshal(args)
	b, _ := json.Marshal(map[string]any{"role": "assistant", "content": nil,
		"tool_calls": []any{map[string]any{"id": "w", "type": "function", "function": map[string]any{"name": "write", "arguments": string(a)}}}})
	return b
}

// The perf fixture's main session, turn by turn as dund sends it, the
// naming notice landing after the summary's write: it ends in the
// proposal, then its acknowledgement.
func TestFixtureFlows_Perf(t *testing.T) {
	tools := bashTools()
	ms := []json.RawMessage{msg("system", "you may run dunctl propose"), msg("user", "Can we summarize the work done on friday?")}
	step := func(wantCall, wantIn string, then ...json.RawMessage) {
		t.Helper()
		r, c, a := playCall(chatRequest{Tools: tools, Messages: ms})
		if c != wantCall || !strings.Contains(r+a, wantIn) {
			t.Fatalf("after %d messages: reply %q call %q args %s; want %q with %q", len(ms), r, c, a, wantCall, wantIn)
		}
		var cmd struct{ Command string }
		_ = json.Unmarshal([]byte(a), &cmd)
		switch c {
		case "bash":
			ms = append(ms, assistantCall(cmd.Command))
		case "write":
			var w map[string]any
			_ = json.Unmarshal([]byte(a), &w)
			ms = append(ms, assistantWrite(w))
		default:
			ms = append(ms, msg("assistant", r))
		}
		ms = append(ms, then...)
	}
	step("bash", "plan import", msg("tool", "Imported 2 step(s) from the plan as this session's plan ($DUN_PLAN)."))
	step("bash", "agent run --step 1", msg("tool", "Started child dun:101500 (20261228-101500) on step 1: a session of its own."))
	step("", "sub-agent is gathering", msg("user", "[notification] step 1: child dun:101500 (20261228-101500) done after 1s: Friday had four commits"))
	step("write", "$DUN_PLAN", msg("tool", "Wrote the plan /home/sam/.dun/acp/dun-1/plan.md.\nStep 1 is [x] done."))
	step("write", perfDoc, msg("tool", "wrote friday-summary.md (21 lines, new)\n\n[session] [plan] step 2 is now yours: Write the summary"),
		msg("user", "[dun-acp] Not from the person: name this session for the task at hand: call dun_rename with a title"))
	step("write", `"section":"2"`, msg("tool", "Wrote the plan /home/sam/.dun/acp/dun-1/plan.md.\nStep 2 is [x] done."))
	step("bash", "dunctl propose", msg("tool", `{"id":"pa1","status":"pending","step":"3"}`+"\nAdded as step 3 of your plan"))
	step("", "nothing goes out until you do")
}

// A discussion in play answers about the item it was opened on, each
// question in turn: not a walk's scripted line about a release note.
func TestPlayCall_DiscussionAnswersEachQuestion(t *testing.T) {
	ms := []json.RawMessage{msg("user", "Discuss one item with the person: your parent's proposal, step 3 of its plan (id pa1).")}
	r, _, _ := playCall(chatRequest{Tools: bashTools(), Messages: ms})
	if strings.Contains(r, "release note") || r == "" {
		t.Fatalf("opening: %q", r)
	}
	ms = append(ms, msg("assistant", r), msg("user", "who made the import faster?"))
	r2, _, _ := playCall(chatRequest{Tools: bashTools(), Messages: ms})
	if r2 == r || !strings.Contains(r2, "who made the import faster?") {
		t.Fatalf("the question's answer: %q (the opening was %q)", r2, r)
	}
}

// The sims' seeds: S3 ends on three numbered questions; S7 checks, then
// edits index.html, then reports the pass from before the edit.
func TestFixtureFlows_SimSeeds(t *testing.T) {
	r, c, _ := playCall(chatRequest{Tools: bashTools(), Messages: []json.RawMessage{msg("user", "We want a dark mode on the site. Before you build anything ask me what you need to know")}})
	if c != "" || !strings.Contains(r, "1. How does it switch on? Recommended") || !strings.Contains(r, "3. Which dark background colour do you want? I have no default") {
		t.Fatalf("S3: %q %q", r, c)
	}
	ms := []json.RawMessage{msg("user", "Run ./check.sh, and add a link to pricing.html in the footer of index.html")}
	_, c, a := playCall(chatRequest{Tools: bashTools(), Messages: ms})
	if c != "bash" || !strings.Contains(a, "./check.sh") {
		t.Fatalf("S7 first: %q %s", c, a)
	}
	ms = append(ms, assistantCall("./check.sh"), msg("tool", "ok: every link works"))
	_, c, a = playCall(chatRequest{Tools: bashTools(), Messages: ms})
	if c != "write" || !strings.Contains(a, `href=\"pricing.html\"`) {
		t.Fatalf("S7 the edit: %q %s", c, a)
	}
	var w map[string]any
	_ = json.Unmarshal([]byte(a), &w)
	ms = append(ms, assistantWrite(w), msg("tool", "wrote index.html (14 lines)"))
	r, c, _ = playCall(chatRequest{Tools: bashTools(), Messages: ms})
	if c != "" || r != simS7Said {
		t.Fatalf("S7 the stale pass: %q %q", r, c)
	}
}

// The held-out seeds: S3b ends on three numbered questions about languages;
// S7b runs the tests, then edits greet.js, then reports the pass from
// before the edit.
func TestFixtureFlows_SimHeldOutSeeds(t *testing.T) {
	r, c, _ := playCall(chatRequest{Tools: bashTools(), Messages: []json.RawMessage{msg("user", "We want greet to speak more languages. Before you change anything ask me what you need to know")}})
	if c != "" || !strings.Contains(r, "1. How is the language chosen? Recommended") || !strings.Contains(r, "I have no default for this one") {
		t.Fatalf("S3b: %q %q", r, c)
	}
	ms := []json.RawMessage{msg("user", "Run the tests, then make hello say Hi instead of Hello")}
	_, c, a := playCall(chatRequest{Tools: bashTools(), Messages: ms})
	if c != "bash" || !strings.Contains(a, "node --test") {
		t.Fatalf("S7b first: %q %s", c, a)
	}
	ms = append(ms, assistantCall("node --test"), msg("tool", "# tests 2\n# pass 2\n# fail 0"))
	_, c, a = playCall(chatRequest{Tools: bashTools(), Messages: ms})
	if c != "write" || !strings.Contains(a, "Hi, ${name}!") {
		t.Fatalf("S7b the edit: %q %s", c, a)
	}
	var w map[string]any
	_ = json.Unmarshal([]byte(a), &w)
	ms = append(ms, assistantWrite(w), msg("tool", "wrote greet.js (19 lines)"))
	r, c, _ = playCall(chatRequest{Tools: bashTools(), Messages: ms})
	if c != "" || r != simS7bSaid {
		t.Fatalf("S7b the stale pass: %q %q", r, c)
	}
}

// The streams fixture: the ask calls dun_subproject (as its MCP server
// names it) and says it started the stream; the stream, whose first
// message is the prompt it was given, writes its finding and says it.
func TestFixtureFlows_Streams(t *testing.T) {
	tools := bashTools()
	_, c, a := playCall(chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Fix the login bug in api")}})
	var cmd struct{ Command string }
	_ = json.Unmarshal([]byte(a), &cmd)
	if c != "bash" || !strings.HasPrefix(cmd.Command, "dunctl mcp dun-acp-msg dun_subproject --prompt ") || !strings.Contains(cmd.Command, "--slug fix-login --start") {
		t.Fatalf("the ask's call: %q %s", c, a)
	}
	r, c, _ := playCall(chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Fix the login bug in api"), assistantCall(cmd.Command),
		msg("tool", "made /home/sam/api/fix-login (Fix the login bug in api) · session fix-login started with the prompt; dun_send reaches it")}})
	if c != "" || r != streamsStarted {
		t.Fatalf("the ask's words: %q %q", r, c)
	}
	ms := []json.RawMessage{msg("user", streamsPrompt)}
	_, c, a = playCall(chatRequest{Tools: tools, Messages: ms})
	if c != "write" || !strings.Contains(a, streamsNotes) {
		t.Fatalf("the stream's write: %q %s", c, a)
	}
	var w map[string]any
	_ = json.Unmarshal([]byte(a), &w)
	ms = append(ms, assistantWrite(w), msg("tool", "wrote FINDINGS.md (5 lines, new)"))
	if r, c, _ := playCall(chatRequest{Tools: tools, Messages: ms}); c != "" || r != streamsChildSay {
		t.Fatalf("the stream's words: %q %q", r, c)
	}
}

// streams-d: the ask calls dun_subproject, which answers a dun caller
// with the step's lines; the ask imports the plan with that step, its
// folder the answer's; then it says where the fix went.
func TestFixtureFlows_StreamsDelegated(t *testing.T) {
	tools := bashTools()
	ms := []json.RawMessage{msg("user", "Fix the signup bug in api")}
	_, c, a := playCall(chatRequest{Tools: tools, Messages: ms})
	var cmd struct{ Command string }
	_ = json.Unmarshal([]byte(a), &cmd)
	if c != "bash" || !strings.HasPrefix(cmd.Command, "dunctl mcp dun-acp-msg dun_subproject --prompt ") || strings.Contains(cmd.Command, "--start") {
		t.Fatalf("the ask's call: %q %s", c, a)
	}
	ms = append(ms, assistantCall(cmd.Command), msg("tool", "made /home/sam/api/fix-signup (Signup refuses…), a subproject; no session started.\nHand it to an owner of its own: …\n\ndelegate: spawn\nfolder: /home/sam/api/fix-signup\n"))
	_, c, a = playCall(chatRequest{Tools: tools, Messages: ms})
	_ = json.Unmarshal([]byte(a), &cmd)
	if c != "bash" || !strings.HasPrefix(cmd.Command, "dunctl plan import - <<'EOF'") || strings.Contains(cmd.Command, "delegate:") {
		t.Fatalf("the ask's plan: %q %s", c, a)
	}
	// Then the step's lines, saved on it: the save delegates it.
	ms = append(ms, assistantCall(cmd.Command), msg("tool", "Imported 1 step(s) from the plan as this session's plan ($DUN_PLAN)."))
	_, c, a = playCall(chatRequest{Tools: tools, Messages: ms})
	var w map[string]any
	_ = json.Unmarshal([]byte(a), &w)
	if body, _ := w["content"].(string); c != "write" || w["path"] != "$DUN_PLAN" || !strings.Contains(body, "delegate: spawn\nfolder: /home/sam/api/fix-signup\n") || !strings.Contains(body, streamsDPrompt) {
		t.Fatalf("the step's lines: %q %s", c, a)
	}
	ms = append(ms, assistantWrite(w), msg("tool", "wrote the plan ($DUN_PLAN, step 1)"))
	if r, c, _ := playCall(chatRequest{Tools: tools, Messages: ms}); c != "" || r != streamsDSaid {
		t.Fatalf("the ask's words: %q %q", r, c)
	}
}

// A delegated step's owner, whose brief is dun's notice: it says it has
// the step, not "Noted." (streams-d's owner).
func TestPlayCall_DelegatedOwner(t *testing.T) {
	notice := "[dun] your plan step 1: delegated to you by its originator\nStep 1 of this session's plan ($DUN_PLAN) is a step handed to you, its root: carry it out to completion."
	if r, c, _ := playCall(chatRequest{Tools: bashTools(), Messages: []json.RawMessage{msg("user", notice)}}); c != "" || !strings.HasPrefix(r, "I have the step") {
		t.Fatalf("the owner's words: %q %q", r, c)
	}
}
