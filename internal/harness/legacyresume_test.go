package harness

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// legacyFixtureID is the legacy session in testdata/legacy-session: calls
// to plan_add, agent, file_edit, eval, ask_user, memory and plan_update; a
// plan whose step 1 sub-agent 1 works (agent:1), step 2 doing, step 3
// archived, step 4 done with no account; child 1 idle.
const legacyFixtureID = "20261101-120000"

// legacyFixture copies the fixture where workspace ws's sessions live and
// returns ws and the session file.
func legacyFixture(t *testing.T) (string, string) {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	sess := SessionFile(ws, legacyFixtureID)
	if err := os.MkdirAll(filepath.Dir(sess), 0o700); err != nil {
		t.Fatal(err)
	}
	src, _ := filepath.Glob(filepath.Join("testdata", "legacy-session", "*"))
	for _, f := range src {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(sess), filepath.Base(f)), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return ws, sess
}

// Switch off (today's behaviour): the legacy session keeps legacy, the
// default asked for is refused, and the meta is not written.
func TestLegacyResume_SwitchOff(t *testing.T) {
	t.Setenv(ResumeDefaultEnv, "")
	ws, sess := legacyFixture(t)
	if lean, err := LeanFor(ws, legacyFixtureID, sess, true, false); lean || err != nil {
		t.Fatalf("not asked: lean %v err %v, want legacy", lean, err)
	}
	if _, err := LeanFor(ws, legacyFixtureID, sess, true, true); err == nil {
		t.Fatal("default asked on a legacy session: no error")
	}
	if _, err := os.Stat(MetaFile(ws, legacyFixtureID)); !os.IsNotExist(err) {
		t.Fatalf("meta written: %v", err)
	}
}

// Switch on: the default profile, the meta rewritten and marked; legacy
// asked for keeps legacy.
func TestLegacyResume_SwitchOnMeta(t *testing.T) {
	t.Setenv(ResumeDefaultEnv, "1")
	ws, sess := legacyFixture(t)
	if lean, err := LeanFor(ws, legacyFixtureID, sess, false, true); lean || err != nil {
		t.Fatalf("legacy asked: lean %v err %v", lean, err)
	}
	if m := LoadSessionMeta(ws, legacyFixtureID); m.Lean || m.FromLegacy {
		t.Fatalf("legacy asked: meta %+v", m)
	}
	if lean, err := LeanFor(ws, legacyFixtureID, sess, true, false); !lean || err != nil {
		t.Fatalf("lean %v err %v, want default", lean, err)
	}
	if m := LoadSessionMeta(ws, legacyFixtureID); !m.Lean || !m.FromLegacy {
		t.Fatalf("meta %+v, want lean and from_legacy", m)
	}
	if lean, err := LeanFor(ws, legacyFixtureID, sess, true, false); !lean || err != nil {
		t.Fatalf("second resume: lean %v err %v", lean, err)
	}
}

// bodiesServer answers every chat request "hello" and keeps the bodies of
// the main role's (X-Trace-Id), not the side calls'.
func bodiesServer(t *testing.T) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		if p, ok := ParseTraceID(r.Header.Get("X-Trace-Id")); ok && p.Role == "main" {
			mu.Lock()
			bodies = append(bodies, body)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, okReply)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), bodies...)
	}
}

// startLegacy starts the fixture session in the default profile on c.
func startLegacy(t *testing.T, ws, sess string, c *llm.Client) *Harness {
	t.Helper()
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: sess, Client: c,
		Exec: &HostShell{Dir: ws}, NonInteractive: true, Lean: true, Persist: true})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// Switch on, end to end: the plan imported (archived step out, the
// sub-agent's step open and unowned), the history unchanged, the child
// stopped, one aside and one UI line; one turn on a fake provider sends
// the old calls by their names beside the default tools, and the note
// once; a second start says nothing more.
func TestLegacyResume_StartAndTurn(t *testing.T) {
	t.Setenv(ResumeDefaultEnv, "1")
	ws, sess := legacyFixture(t)
	if lean, err := LeanFor(ws, legacyFixtureID, sess, true, false); !lean || err != nil {
		t.Fatalf("lean %v err %v", lean, err)
	}
	srv, sent := bodiesServer(t)
	c := llm.NewClient(srv.URL+"/v1", "", "m")
	c.RetryBudget = time.Millisecond
	h := startLegacy(t, ws, sess, c)

	note := h.ResumeNote()
	if !strings.Contains(note, "default profile") || !strings.Contains(note, "plan file") || strings.Contains(note, "\n") {
		t.Errorf("UI line %q", note)
	}
	if m := LoadSessionMeta(ws, legacyFixtureID); !m.Lean || m.FromLegacy {
		t.Errorf("meta after start %+v, want lean, mark cleared", m)
	}
	plan, err := os.ReadFile(h.leanPlanPath())
	if err != nil {
		t.Fatal(err)
	}
	p := string(plan)
	for _, want := range []string{"## 1 [ ] Find the parser bug", "## 2 [>] Fix the parser bug", "Look in a.go.",
		"## 4 [x] Read the old notes", "account: closed in the legacy session"} {
		if !strings.Contains(p, want) {
			t.Errorf("plan file lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "agent:1") || strings.Contains(p, "Old setup step") {
		t.Errorf("plan file keeps a legacy owner or an archived step:\n%s", p)
	}
	if sa := h.agentByID(1); sa == nil || sa.harness() != nil {
		t.Errorf("legacy child 1: %v, want registered and stopped", sa)
	}
	var tools []string
	for _, it := range h.History() {
		if it.Kind == "tool_call" {
			tools = append(tools, it.Tool)
		}
	}
	if got := strings.Join(tools, ","); got != "plan_add,plan_add,agent,file_edit,eval,ask_user,memory,plan_update" {
		t.Errorf("history calls %s", got)
	}

	if _, err := h.Ask(context.Background(), "continue"); err != nil {
		t.Fatal(err)
	}
	bodies := sent()
	if len(bodies) == 0 {
		t.Fatal("no request")
	}
	b := bodies[0] // the turn's first round (an open plan may add rounds)
	if got := wireToolNames(b, func(tl map[string]any) string { return wireStr(tl["function"], "name") }); got != "bash,read,write" {
		t.Errorf("tools %s", got)
	}
	var called []string
	notes := 0
	msgs, _ := b["messages"].([]any)
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		calls, _ := mm["tool_calls"].([]any)
		for _, c := range calls {
			called = append(called, wireStr(c.(map[string]any)["function"], "name"))
		}
		if s, _ := mm["content"].(string); strings.Contains(s, "continued under the default profile") {
			notes++
			for _, w := range []string{"file_edit", "eval", "ask_user", "memory", "plan_add", "$DUN_PLAN", "sub-agents (#1) are stopped"} {
				if !strings.Contains(s, w) {
					t.Errorf("model note lacks %s: %q", w, s)
				}
			}
		}
	}
	if got := strings.Join(called, ","); got != "plan_add,plan_add,agent,file_edit,eval,ask_user,memory,plan_update" {
		t.Errorf("calls sent %s", got)
	}
	if notes != 1 {
		t.Errorf("model notes %d, want 1", notes)
	}
	if raw, _ := json.Marshal(msgs); strings.Contains(string(raw), "agent({id:N") {
		t.Error("the legacy children note (agent tool wording) was sent")
	}
	h.Close()

	h2 := startLegacy(t, ws, sess, c)
	defer h2.Close()
	if n := h2.ResumeNote(); n != "" {
		t.Errorf("second start: UI line %q", n)
	}
	if _, err := h2.Ask(context.Background(), "more"); err != nil {
		t.Fatal(err)
	}
	all := sent()
	raw, _ := json.Marshal(all[len(all)-1]["messages"])
	if n := strings.Count(string(raw), "continued under the default profile"); n != 1 {
		t.Errorf("second start: the note %d times in the request, want 1", n)
	}
}

// Switch off, a legacy session started in legacy: no import, no note.
func TestLegacyResume_OffStartsLegacy(t *testing.T) {
	t.Setenv(ResumeDefaultEnv, "")
	ws, sess := legacyFixture(t)
	lean, err := LeanFor(ws, legacyFixtureID, sess, true, false)
	if err != nil || lean {
		t.Fatalf("lean %v err %v", lean, err)
	}
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: sess, Client: &scriptRunner{},
		Exec: &HostShell{Dir: ws}, NonInteractive: true, Lean: lean})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if n := h.ResumeNote(); n != "" {
		t.Errorf("UI line %q", n)
	}
	b, _ := os.ReadFile(PlanFile(sess))
	if !strings.Contains(string(b), `"owner": "agent:1"`) {
		t.Errorf("legacy plan changed:\n%s", b)
	}
}
