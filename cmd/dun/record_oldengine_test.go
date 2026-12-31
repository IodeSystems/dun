package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/testfixture"
)

// A session's record beside an engine that predates it (docs/decisions.md
// "dun owns a session's full history: one append-only record (Carl
// 2026-12-28)", increment 1): this tree's dun writes the record; the newest
// pinned release resumes the session with the record present, runs a turn
// and exits, writing the transcript alone and leaving the record as it
// was; this tree's dun resumes it again and the record gets the old
// engine's turn, once, before its own.
func TestRecord_AnOldEngineBesideIt(t *testing.T) {
	if testing.Short() {
		t.Skip("runs three dun processes")
	}
	t.Parallel() // its own processes and env

	oldExe := testfixture.Release(t, crossRelease)
	newExe := testDun(t)

	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()

	home, err := os.MkdirTemp("", "rec") // short: socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	ws := filepath.Join(home, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "XDG_RUNTIME_DIR="+home, "TMPDIR="+home,
		"DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1", "DUN_NO_SELFUPDATE=1", "DUN_MEMORY=0", "DUN_CODE_SEARCH=0",
		"DUN_USER_RULES=0", "DUN_NO_BROWSER=1", "POLY_LSP_NO_DAEMON=1", "DUN_URL="+llm.URL+"/v1", "DUN_MODEL=m",
		"DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=", "INVOCATION_ID=", "XPC_SERVICE_NAME=",
		"DUN_P_DUND=0") // the record is an engine's, old and new, each run on its own: no dund between
	run := func(exe string, args ...string) {
		t.Helper()
		cmd := exec.Command(exe, args...)
		cmd.Dir, cmd.Env = ws, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", filepath.Base(exe), args, err, out)
		}
	}

	run(newExe, "--no-tools", "-p", "first from the new engine")
	matches, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*.jsonl"))
	var transcript string
	for _, m := range matches {
		if !strings.Contains(strings.TrimSuffix(filepath.Base(m), ".jsonl"), ".") {
			transcript = m
		}
	}
	if transcript == "" {
		t.Fatalf("no session transcript in %v", matches)
	}
	id := strings.TrimSuffix(filepath.Base(transcript), ".jsonl")
	record := strings.TrimSuffix(transcript, ".jsonl") + ".record.jsonl"
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if !strings.Contains(read(record), "first from the new engine") {
		t.Fatalf("the new engine wrote no record:\n%s", read(record))
	}
	before := read(record)

	run(oldExe, "--resume", id, "--no-tools", "-p", "second from the old engine")
	if !strings.Contains(read(transcript), "second from the old engine") {
		t.Fatalf("the old engine did not resume the session:\n%s", read(transcript))
	}
	if after := read(record); after != before {
		t.Fatalf("the old engine changed the record:\n%s", after)
	}

	run(newExe, "--resume", id, "--no-tools", "-p", "third from the new engine")
	rec := read(record)
	for _, want := range []string{"first from the new engine", "second from the old engine", "third from the new engine"} {
		if n := countEntryLines(rec, want); n != 1 {
			t.Fatalf("%q is in the record %d times, want once:\n%s", want, n, rec)
		}
	}
	if i, j := strings.Index(rec, "second from the old engine"), strings.Index(rec, "third from the new engine"); i > j {
		t.Fatalf("the old engine's turn is after the new one's:\n%s", rec)
	}
}

// countEntryLines is how many of the record's entry lines (not its marks:
// a received message's words are in its mark too) hold s.
func countEntryLines(rec, s string) int {
	n := 0
	for _, l := range strings.Split(rec, "\n") {
		if !strings.HasPrefix(l, `{"dunRecord":`) && strings.Contains(l, s) {
			n++
		}
	}
	return n
}
