package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const reviseBrief = "Discuss one item with the person: your parent's proposal, step 3 of its plan (id pa3).\n\n" +
	"The item, as your parent's plan has it:\n\n## 3 [!] Proposal: the post for #team\npropose: text team-post.md\n" +
	"use: the post for #team\nwhy: the team asked\ntldr: A post.\nrisks: none\n\n```text\nthe import is 3x faster (Ben)\n```\n"

func commandOf(t *testing.T, req chatRequest) string {
	t.Helper()
	_, call, args := playCall(req)
	var a struct{ Command string }
	if call != "bash" || json.Unmarshal([]byte(args), &a) != nil {
		t.Fatalf("no bash call: %q %s", call, args)
	}
	return a.Command
}

// A discussion revises its item with the real verb, the text changed as
// asked; "drop this" withdraws it by its step; the parent runs the
// revision a discussion's notice names.
func TestPlayDiscussion_ReviseWithdraw(t *testing.T) {
	// The brief alone names the verbs ("Asked to drop it, withdraw it"):
	// the discussion's first turn corrects nothing.
	brief := reviseBrief + "- Asked to drop it, withdraw it: dunctl withdraw 3 --reason \"<one line>\".\n"
	if _, _, _, ok := playCorrection(chatRequest{Tools: bashTools(), Messages: []json.RawMessage{msg("user", brief)}}); ok {
		t.Error("the brief was taken for a correction")
	}
	req := chatRequest{Tools: bashTools(), Messages: []json.RawMessage{msg("user", reviseBrief),
		msg("user", "change '3x faster' to 'three times faster' in the proposal")}}
	cmd := commandOf(t, req)
	w := shellWords(cmd)
	if !strings.HasPrefix(cmd, "dunctl revise 3 ") || !strings.Contains(cmd, shq("the import is three times faster (Ben)")) ||
		!strings.Contains(cmd, "--name 'team-post.md'") || !strings.Contains(cmd, "--use 'the post for #team'") || len(w) < 10 {
		t.Errorf("revise: %s", cmd)
	}
	req.Messages[1] = msg("user", "drop this, the team does not need the post")
	if cmd := commandOf(t, req); cmd != "dunctl withdraw 3 --reason 'drop this, the team does not need the post'" {
		t.Errorf("withdraw: %s", cmd)
	}
	parent := chatRequest{Tools: bashTools(), Messages: []json.RawMessage{msg("user", "hello"),
		msg("user", "[dun] agent #2: the person and I revised your proposal, step 3. If you agree, propose the revision as a new item: dunctl propose --artifacts '[]' --use 'x'\nYour step 3 stays.")}}
	if cmd := commandOf(t, parent); cmd != "dunctl propose --artifacts '[]' --use 'x'" {
		t.Errorf("parent: %s", cmd)
	}
}

// The main agent corrects its own pending proposal with the real verbs,
// by its step: revise <step> with the text changed, withdraw <step>; and
// dun's notice of a withdrawal is information, never a request.
func TestPlayMain_ReviseWithdraw(t *testing.T) {
	prop := "dunctl propose --name team-post.md --text " + shq(perfPost) + " --use " + shq(perfUse) + " --why 'w' --tldr 't' --risks 'r'"
	base := []json.RawMessage{msg("user", perfRequest), assistantCall(prop),
		msg("tool", "{\"id\":\"pa1\",\"status\":\"pending\",\"step\":\"3\"}\nAdded as step 3 of your plan: your proposal")}
	req := chatRequest{Tools: bashTools(), Messages: append(append([]json.RawMessage{}, base...), msg("user", "change '3x faster' to 'three times faster' in the proposal"))}
	cmd := commandOf(t, req)
	if !strings.HasPrefix(cmd, "dunctl revise 3 --name 'team-post.md' --text ") || !strings.Contains(cmd, "three times faster") || strings.Contains(cmd, "3x faster") {
		t.Errorf("revise: %s", cmd)
	}
	req.Messages = append(append([]json.RawMessage{}, base...), msg("user", "drop this, the team does not need the post"))
	if cmd := commandOf(t, req); cmd != "dunctl withdraw 3 --reason 'drop this, the team does not need the post'" {
		t.Errorf("withdraw: %s", cmd)
	}
	for _, n := range []string{
		"[notification] agent #2 withdrew your proposal, step 3, with the person: drop this, the team does not need the post",
		"[background] agent #2 withdrew your proposal, step 3, with the person: drop this, the team does not need the post",
		"[dun] agent #2 withdrew your proposal, step 3, with the person: drop this, the team does not need the post",
		"[dun] step 3 (\"Approve post?\") withdrawn. The person withdrew the proposal: drop this, the team does not need the post.",
	} {
		req.Messages = append(append([]json.RawMessage{}, base...), msg("user", n))
		reply, call, _, ok := playCorrection(req)
		if !ok || call != "" || reply != "Noted: step 3 is withdrawn, so I will not use it." {
			t.Errorf("the notice %q: %q %q %v", n, reply, call, ok)
		}
	}
}
