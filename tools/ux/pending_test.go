package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// A revised proposal keeps its edits, the face before in each: the pending
// check reads the face now, so the first version's words are not pending.
func TestPendingOf_SkipsEdits(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".dun", "dund")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	j := `{"asks":[{"id":"pa1","step":"3","artifacts":[{"text":"three times faster"}],"edits":[{"kind":"revised","before":{"artifacts":[{"text":"3x faster"}]}}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "plan-asks.json"), []byte(j), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := pendingOf(home, "3x faster"); err != nil || len(got) != 0 {
		t.Fatalf("the face before is pending: %v %v", got, err)
	}
	if got, _ := pendingOf(home, "three times faster"); len(got) != 1 {
		t.Fatalf("the face now: %v", got)
	}
}

// The said check reads the assistant's messages, a main chat's only with
// -main: a discussion's are left out.
func TestCheckSaid_MainOnly(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".dun", "sessions", "work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, first, said string) {
		b := `{"Kind":"user","Content":` + strconv.Quote(first) + "}\n" + `{"Kind":"assistant","Content":` + strconv.Quote(said) + "}\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("d1.jsonl", "Discuss one item with the person: step 3", "I withdrew it. dun said: done")
	if _, err := checkSaid(home, "dun said", true, 0, 0); err != nil {
		t.Fatalf("a discussion's reply counted as the main chat's: %v", err)
	}
	write("m1.jsonl", "[dun] agent #2 withdrew your proposal", "I withdrew it. dun said: the plan has no step pa1")
	if _, err := checkSaid(home, "dun said", true, 0, 0); err == nil {
		t.Fatal("the main chat's error was not seen")
	}
}

