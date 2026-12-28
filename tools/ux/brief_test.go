package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A discussion's brief is in its system prompt (harness discuss.go,
// 2026-12-27): the scripted model reads it there as it read the first
// user message, the kickoff is its brief's turn, and the checks find it
// in the sub-agent's record beside its transcript.
func TestSystemBrief(t *testing.T) {
	req := chatRequest{Messages: []json.RawMessage{
		msg("system", "You are a sub-agent.\n\n# Your brief\n\nDiscuss one item with the person: a file or link your parent wrote, notes.md."),
		msg("user", "[dun] The person opened this chat."),
	}}
	if got := firstUser(req); got != "discuss one item with the person: a file or link your parent wrote, notes.md." {
		t.Errorf("firstUser = %q", got)
	}
	if got := rawFirstUser(req); got != "Discuss one item with the person: a file or link your parent wrote, notes.md." {
		t.Errorf("rawFirstUser = %q", got)
	}
	if !briefTurn("[dun] the person opened this chat.") || briefTurn("make it dark") {
		t.Error("briefTurn")
	}
	old := chatRequest{Messages: []json.RawMessage{msg("system", "You are a sub-agent."), msg("user", "Discuss one item with the person: x.")}}
	if got := firstUser(old); got != "discuss one item with the person: x." {
		t.Errorf("firstUser, the brief as the first message = %q", got)
	}

	dir := t.TempDir()
	tr := filepath.Join(dir, "s.sub1.jsonl")
	if err := os.WriteFile(tr, []byte(`{"Kind":"user","Content":"[dun] The person opened this chat."}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := systemBrief(tr); got != "" {
		t.Errorf("no record: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "s.sub1.agent.json"), []byte(`{"prompt":"Discuss one item with the person: x.html.","system_brief":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := systemBrief(tr); got != "Discuss one item with the person: x.html." {
		t.Errorf("systemBrief = %q", got)
	}
}
