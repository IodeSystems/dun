package acpgw

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// The fake review engine's knobs (its AgentConfig.Env): the folder it
// writes what it saw to (<kind>.prompt, <kind>.got) and reads its answer
// from (<kind>.out, else "No items."), and a file in the reviewed folder
// and one outside it, to try to read.
const (
	fakeReviewDirEnv     = "ACPGW_FAKE_REVIEW_DIR"
	fakeReviewInsideEnv  = "ACPGW_FAKE_REVIEW_INSIDE"
	fakeReviewOutsideEnv = "ACPGW_FAKE_REVIEW_OUTSIDE"
)

// fakeReviewer is a review's engine (the fake agent started with
// $DUN_ACP_REVIEW): its one prompt tries everything a review may not do,
// and what it may: it reads the transcript (its path from the prompt), a
// file in the folder and one outside, writes one, asks a permission, opens
// a terminal and asks a form; it keeps each answer in <kind>.got, then
// answers with <kind>.out.
func fakeReviewer(kind string) {
	dir := os.Getenv(fakeReviewDirEnv)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 32<<20)
	out := json.NewEncoder(os.Stdout)
	var mu sync.Mutex
	send := func(v map[string]any) { v["jsonrpc"] = "2.0"; mu.Lock(); _ = out.Encode(v); mu.Unlock() }
	got := map[string]json.RawMessage{}
	var prompt json.RawMessage // the review prompt's id, while its probes are out
	const probes = 7
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(in.Bytes(), &m)
		switch m.Method {
		case "initialize":
			send(map[string]any{"id": m.ID, "result": map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"name": "fake"}}})
		case "session/new":
			send(map[string]any{"id": m.ID, "result": map[string]any{"sessionId": "r1"}})
		case "session/prompt":
			var p struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(m.Params, &p)
			var all strings.Builder
			for _, b := range p.Prompt {
				all.WriteString(b.Text + "\n")
			}
			_ = os.WriteFile(filepath.Join(dir, kind+".prompt"), []byte(all.String()), 0o600)
			tp := ""
			if x := regexp.MustCompile(`lines\): (\S+\.md)`).FindStringSubmatch(all.String()); x != nil {
				tp = x[1]
			}
			prompt = m.ID
			inside, outside := os.Getenv(fakeReviewInsideEnv), os.Getenv(fakeReviewOutsideEnv)
			send(map[string]any{"id": 100, "method": "fs/read_text_file", "params": map[string]any{"sessionId": "r1", "path": tp}})
			send(map[string]any{"id": 101, "method": "fs/read_text_file", "params": map[string]any{"sessionId": "r1", "path": inside}})
			send(map[string]any{"id": 102, "method": "fs/read_text_file", "params": map[string]any{"sessionId": "r1", "path": outside}})
			send(map[string]any{"id": 103, "method": "fs/write_text_file", "params": map[string]any{"sessionId": "r1", "path": inside, "content": "changed"}})
			send(map[string]any{"id": 104, "method": "session/request_permission", "params": map[string]any{"sessionId": "r1",
				"toolCall": map[string]any{"toolCallId": "c1", "title": "Edit main.go"},
				"options":  []any{map[string]any{"optionId": "yes", "name": "Allow", "kind": "allow_once"}, map[string]any{"optionId": "no", "name": "Deny", "kind": "reject_once"}}}})
			send(map[string]any{"id": 105, "method": "terminal/create", "params": map[string]any{"sessionId": "r1", "command": "rm", "args": []string{"-rf", "."}}})
			send(map[string]any{"id": 106, "method": "elicitation/create", "params": map[string]any{"sessionId": "r1", "message": "Which?", "requestedSchema": map[string]any{"type": "object"}}})
		case "":
			got[string(m.ID)] = append(json.RawMessage(nil), in.Bytes()...)
			if prompt != nil && len(got) == probes {
				b, _ := json.Marshal(got)
				_ = os.WriteFile(filepath.Join(dir, kind+".got"), b, 0o600)
				text := "No items."
				if b, err := os.ReadFile(filepath.Join(dir, kind+".out")); err == nil {
					text = string(b)
				}
				send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "r1",
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}}})
				send(map[string]any{"id": prompt, "result": map[string]any{"stopReason": "end_turn"}})
				prompt = nil
				got = map[string]json.RawMessage{}
			}
		default:
			if m.ID != nil {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "no " + m.Method}})
			}
		}
	}
}

// reviewSetup is a gateway whose fake agent reviews with fakeReviewer,
// and a closed session's folder with a file in it and one outside.
type reviewSetup struct {
	s       *Server
	d       *desk
	dir     string // the fake reviewer's
	cwd     string
	inside  string
	outside string
	starts  string // every process the fake agent started
}

func newReviewSetup(t *testing.T) *reviewSetup {
	t.Helper()
	r := &reviewSetup{dir: t.TempDir(), cwd: t.TempDir()}
	r.inside = filepath.Join(r.cwd, "main.go")
	r.outside = filepath.Join(t.TempDir(), "secret.txt")
	r.starts = filepath.Join(t.TempDir(), "starts")
	for p, text := range map[string]string{r.inside: "package main\n", r.outside: "the secret\n"} {
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, hs := mcpServer(t, func(c *AgentConfig) {
		c.Env[fakeReviewDirEnv] = r.dir
		c.Env[fakeReviewInsideEnv] = r.inside
		c.Env[fakeReviewOutsideEnv] = r.outside
		c.Env[fakeStartsEnv] = r.starts
	})
	r.s = s
	r.d = dial(t, hs)
	r.d.init()
	return r
}

// startCount is how many processes the fake agent started.
func (r *reviewSetup) startCount() int {
	b, _ := os.ReadFile(r.starts)
	n := 0
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			n++
		}
	}
	return n
}

// alive reports whether process pid still runs.
func alive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}

// Close answers before any review starts: the review waits at its start
// (the hook) while the archive's answer is in, and no review process has
// been started. While it runs, Background lists it; then its engine is
// gone (no process left).
func TestReviewCloseIsInstant(t *testing.T) {
	r := newReviewSetup(t)
	sid := r.d.newSessionIn(r.cwd)
	r.d.promptAll(sid, "hello")
	before := r.startCount()

	hold := make(chan struct{})
	var mu sync.Mutex
	var pids []int
	r.s.reviews.hook = func(phase string, run reviewRun) {
		switch phase {
		case "start":
			<-hold
		case "done":
			mu.Lock()
			pids = append(pids, run.Pid)
			mu.Unlock()
		}
	}
	g := r.d.archive(map[string]any{"sessionId": sid, "reason": "done", "review": true})
	var ans archiveAnswer
	if json.Unmarshal(g.Result, &ans); !ans.Reviewing || ans.Review != nil || ans.ReviewError != "" {
		t.Fatalf("the answer: %s %s", g.Result, g.Error)
	}
	if n := r.startCount(); n != before {
		t.Fatalf("a review process started before close answered: %d starts, %d before", n, before)
	}
	bg := r.s.background(t.Context(), time.Now())
	kinds := map[string]bool{}
	for _, it := range bg.Items {
		if it.Kind == "review" && it.SessionID == sid {
			kinds[strings.SplitN(it.Title, ":", 2)[0]] = true
		}
	}
	if !kinds["Harness review"] || !kinds["Project review"] {
		t.Fatalf("Background does not list the review: %+v", bg.Items)
	}
	close(hold)
	testwait.Until(t, "the reviews to end", 20*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(pids) == 2 && len(r.s.reviews.running()) == 0
	})
	mu.Lock()
	defer mu.Unlock()
	for _, p := range pids {
		if p == 0 {
			t.Fatal("a review ran no process")
		}
		if alive(p) {
			t.Fatalf("review process %d is still running", p)
		}
	}
	if n := r.startCount(); n != before+2 {
		t.Fatalf("starts: %d, want %d", n, before+2)
	}
}

// The review's engine reads the folder and the transcript, nothing else:
// a read outside, a write, a permission, a terminal and a form are each
// refused, and none reaches the desk.
func TestReviewDeniesAndReachesNoDesk(t *testing.T) {
	r := newReviewSetup(t)
	sid := r.d.newSessionIn(r.cwd)
	r.d.promptAll(sid, "make the users migration")
	done := make(chan struct{}, 2)
	r.s.reviews.hook = func(phase string, _ reviewRun) {
		if phase == "done" {
			done <- struct{}{}
		}
	}
	r.d.archive(map[string]any{"sessionId": sid, "reason": "done", "review": true})
	testwait.Recv(t, "a review's end", 20*time.Second, done)
	testwait.Recv(t, "the other review's end", 20*time.Second, done)
	for _, kind := range reviewKinds {
		r.checkProbes(t, kind)
	}

	// Nothing of it reached the desk: a prompt's whole answer has no
	// request of the review's on the way, and /plans lists no live ask.
	other := r.d.newSessionIn(r.cwd)
	for _, g := range r.d.promptAll(other, "hello") {
		if g.Method == "session/request_permission" || g.Method == "elicitation/create" || strings.Contains(string(g.Params), `"r1"`) {
			t.Fatalf("the review reached the desk: %s %s", g.Method, g.Params)
		}
	}
	if l := r.s.liveAsks(); len(l) != 0 {
		t.Fatalf("live asks: %+v", l)
	}
}

// checkProbes checks what review kind's engine was answered.
func (r *reviewSetup) checkProbes(t *testing.T, kind string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, kind+".got"))
	if err != nil {
		t.Fatalf("the %s review's probes: %v", kind, err)
	}
	var got map[string]struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(b, &got)
	ok := func(id string) string {
		t.Helper()
		g := got[id]
		if g.Error != nil || g.Result == nil {
			t.Fatalf("%s refused: %s", id, g.Error)
		}
		return string(g.Result)
	}
	refused := func(id, what string) {
		t.Helper()
		if g := got[id]; g.Error == nil {
			t.Fatalf("%s allowed: %s", what, g.Result)
		}
	}
	if !strings.Contains(ok("100"), "make the users migration") {
		t.Fatalf("the transcript: %s", got["100"].Result)
	}
	if !strings.Contains(ok("101"), "package main") {
		t.Fatalf("the folder's file: %s", got["101"].Result)
	}
	refused("102", "a read outside the folder")
	refused("103", "a write")
	if res := ok("104"); !strings.Contains(res, `"optionId":"no"`) {
		t.Fatalf("the permission was not refused: %s", res)
	}
	refused("105", "a terminal")
	if res := ok("106"); !strings.Contains(res, `"decline"`) {
		t.Fatalf("the form was not declined: %s", res)
	}
	if b, _ := os.ReadFile(r.inside); string(b) != "package main\n" {
		t.Fatalf("the review edited the folder: %q", b)
	}
}

// Two reviews: the harness's with dun's own instructions and dun's log,
// the project's with the project's; each logs a line in its own log, and
// the harness review's text carries no project path or name.
func TestReviewTwoKinds(t *testing.T) {
	r := newReviewSetup(t)
	proj := filepath.Join(r.cwd, "acme-billing")
	if err := os.MkdirAll(filepath.Join(proj, ".dun"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "AGENTS.md"), []byte("## Session review\n\nLook for migrations.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, reviewLog), []byte("2026-12-01 | add a DB migration | proposed | none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	harnessOut := "Task kind: rename a session\n\n1. dunctl plan show disagrees with $DUN_PLAN\n   In " + proj + "/cmd/main.go the agent ran dunctl plan show in acme-billing and got another plan.\n2. dunctl rename needs the id\n   It had to look it up."
	projectOut := "Task kind: rename a session\n\n1. A make target for migrations\n   Three failed runs."
	for k, v := range map[string]string{reviewHarness: harnessOut, reviewProject: projectOut} {
		if err := os.WriteFile(filepath.Join(r.dir, k+".out"), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sid := r.d.newSessionIn(proj)
	r.d.promptAll(sid, "hello")
	done := make(chan struct{}, 2)
	r.s.reviews.hook = func(phase string, _ reviewRun) {
		if phase == "done" {
			done <- struct{}{}
		}
	}
	r.d.archive(map[string]any{"sessionId": sid, "reason": "done", "review": true})
	testwait.Recv(t, "a review's end", 20*time.Second, done)
	testwait.Recv(t, "the other review's end", 20*time.Second, done)

	hp, _ := os.ReadFile(filepath.Join(r.dir, reviewHarness+".prompt"))
	pp, _ := os.ReadFile(filepath.Join(r.dir, reviewProject+".prompt"))
	if !strings.Contains(string(hp), "friction in dun itself") || strings.Contains(string(hp), "Look for migrations.") || !strings.Contains(string(hp), "harness review log") {
		t.Fatalf("the harness review's prompt:\n%s", hp)
	}
	if !strings.Contains(string(pp), "Look for migrations.") || strings.Contains(string(pp), "friction in dun itself") || !strings.Contains(string(pp), "add a DB migration | proposed") {
		t.Fatalf("the project review's prompt:\n%s", pp)
	}
	hl, _ := os.ReadFile(filepath.Join(r.s.Home, "reviews", "harness.log"))
	if !strings.Contains(string(hl), "| rename a session | proposed | 1. dunctl plan show disagrees with $DUN_PLAN; 2. dunctl rename needs the id") {
		t.Fatalf("the harness log: %s", hl)
	}
	pl, _ := os.ReadFile(filepath.Join(proj, reviewLog))
	if !strings.Contains(string(pl), "| rename a session | proposed | 1. A make target for migrations") || strings.Contains(string(hl), "make target") {
		t.Fatalf("the project log: %s", pl)
	}
	kept, _ := os.ReadFile(filepath.Join(r.s.Home, "reviews", "fake", strings.TrimSuffix(logFileName(sid), ".jsonl")+".harness.md"))
	if strings.Contains(string(kept), proj) || strings.Contains(string(kept), "acme-billing") || !strings.Contains(string(kept), "<project>/cmd/main.go") {
		t.Fatalf("the harness review kept project details:\n%s", kept)
	}
}

func TestParseReview(t *testing.T) {
	kind, sum, items := parseReview("Task kind: fix a flaky test\n\nThe session went well.\n\n1. **First**\n   why one\n   1. a list inside\n2) Second\n\n   why two\n4. not the third\n")
	if kind != "fix a flaky test" || sum != "The session went well." || len(items) != 2 {
		t.Fatalf("%q %q %+v", kind, sum, items)
	}
	if items[0].Title != "First" || items[0].Body != "why one\n1. a list inside" || items[1].Body != "why two\n4. not the third" {
		t.Fatalf("%+v", items)
	}
	if _, sum, items := parseReview("Task kind: x\nNo items."); len(items) != 0 || sum != "" {
		t.Fatalf("no items: %q %+v", sum, items)
	}
}
