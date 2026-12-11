package harness

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/memory"
)

// whereAsker answers the where question with ans and records each ask.
type whereAsker struct {
	mu   sync.Mutex
	ans  string
	asks []string
	opts [][]string
	rec  [][]string
}

func (w *whereAsker) ask(_ context.Context, q string, opts []string, _, _ bool, rec []string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asks, w.opts, w.rec = append(w.asks, q), append(w.opts, opts), append(w.rec, rec)
	return w.ans, nil
}

func (w *whereAsker) n() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.asks)
}

// whereHarness is a root with a RagLink (dund down) and a person to
// ask, whose last message is said.
func whereHarness(t *testing.T, ans, said string) (*Harness, *whereAsker) {
	t.Helper()
	w := &whereAsker{ans: ans}
	h, _ := harness(t, func(c *Config) { c.Rag = &fakeRag{down: true}; c.Ask = w.ask })
	if said != "" {
		_ = h.store.Append(context.Background(), h.Session.SessionID, agent.Entry{ID: "u1", Kind: agent.KindUser, Content: said})
	}
	return h, w
}

// The person said "remember …": the model's add asks where, project
// recommended, and the answer sets the scope over the call's own.
func TestMemWhere_PersonsRememberAsks(t *testing.T) {
	h, w := whereHarness(t, memory.WhereSession, "Remember that this run deploys to zebra.")
	out, msg := ctlCall(t, h, h.control.token, "memory.add", map[string]any{"content": "This run deploys to zebra.",
		"question": "where does this run deploy?", "global": true})
	if msg != "" || !strings.Contains(out, "(session)") || !strings.Contains(out, "the user chose session") {
		t.Fatalf("add: %q %q", out, msg)
	}
	if w.n() != 1 || !strings.Contains(w.asks[0], "deploys to zebra") || len(w.opts[0]) != 3 ||
		len(w.rec[0]) != 1 || w.rec[0][0] != memory.WhereProject {
		t.Fatalf("asks %q opts %q rec %q", w.asks, w.opts, w.rec)
	}
	if got := h.Memories(); len(got) != 1 || got[0].Scope != memory.ScopeSession {
		t.Errorf("memories %+v", got)
	}
}

// Everywhere: a global note, marked important, so the standing list of
// every session names it.
func TestMemWhere_EverywhereIsGlobalAndImportant(t *testing.T) {
	h, _ := whereHarness(t, memory.WhereGlobal, "Remember I want terse answers.")
	out, msg := ctlCall(t, h, h.control.token, "memory.add", map[string]any{"content": "The user wants terse answers.",
		"question": "how terse should answers be?", "name": "terse-answers"})
	if msg != "" || !strings.Contains(out, "(global)") || !strings.Contains(out, "important") {
		t.Fatalf("add: %q %q", out, msg)
	}
	got := h.Memories()
	if len(got) != 1 || !got[0].Global || !got[0].Important {
		t.Fatalf("memories %+v", got)
	}
	if block, _ := h.memStores().Standing(); !strings.Contains(block, "memory:terse-answers (every project)") {
		t.Errorf("standing list: %q", block)
	}
	if strings.Contains(out, "AGENTS.md") {
		t.Errorf("the reply still sends the user to edit a file: %q", out)
	}
}

// Their own words: nothing is saved, and the model reads them.
func TestMemWhere_OwnWordsSaveNothing(t *testing.T) {
	h, _ := whereHarness(t, "never mind, don't keep it", "Remember the build is slow.")
	_, msg := ctlCall(t, h, h.control.token, "memory.add", map[string]any{"content": "The build is slow."})
	if !strings.Contains(msg, "not saved") || !strings.Contains(msg, "never mind") {
		t.Fatalf("msg %q", msg)
	}
	if got := h.Memories(); len(got) != 0 {
		t.Errorf("saved: %+v", got)
	}
}

// The model's own note (the person did not ask), a child's, and a session
// with nobody to ask: no question, the call's scope stands.
func TestMemWhere_NoAskWhenNotThePersonsOrNobodyToAsk(t *testing.T) {
	h, w := whereHarness(t, memory.WhereSession, "Fix the flaky test.")
	if out, msg := ctlCall(t, h, h.control.token, "memory.add", map[string]any{"content": "The flaky test needs a fixed seed.", "global": true}); msg != "" || !strings.Contains(out, "(global)") {
		t.Fatalf("model's own add: %q %q", out, msg)
	}
	h2, w2 := whereHarness(t, memory.WhereSession, "Remember the cache lives in /var/cache/x.")
	child := ctl.NewToken()
	h2.control.srv.Allow(child, ctl.Caller{Session: "kid", Role: ctl.RoleChild, Ref: h2})
	if out, msg := ctlCall(t, h2, child, "memory.add", map[string]any{"content": "The cache lives in /var/cache/x."}); msg != "" || strings.Contains(out, "(session)") {
		t.Fatalf("child add: %q %q", out, msg)
	}
	if w.n() != 0 || w2.n() != 0 {
		t.Errorf("asked: %q %q", w.asks, w2.asks)
	}
	h3, _, _ := memHarness(t) // no Ask: non-interactive
	_ = h3.store.Append(context.Background(), h3.Session.SessionID, agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "Remember the port is 8080."})
	if out, msg := ctlCall(t, h3, h3.control.token, "memory.add", map[string]any{"content": "The port is 8080."}); msg != "" || strings.Contains(out, "(session)") {
		t.Fatalf("non-interactive add: %q %q", out, msg)
	}
	if got := h3.Memories(); len(got) != 1 || got[0].Scope != memory.ScopeProject {
		t.Errorf("non-interactive: %+v", got)
	}
}

// /remember asks once, before the fork, and its adds take the answer.
func TestMemWhere_RememberAsksBeforeTheFork(t *testing.T) {
	h, w := whereHarness(t, memory.WhereSession, "")
	h.Session.Runner = &memoryForkRunner{}
	out, err := h.Remember(context.Background(), "terse answers")
	if err != nil || !strings.Contains(out, "(session)") {
		t.Fatalf("remember: %q %v", out, err)
	}
	if w.n() != 1 || !strings.Contains(w.asks[0], "terse answers") {
		t.Errorf("asks %q", w.asks)
	}
	if ps, _ := filepath.Glob(filepath.Join(h.memoryStore().SessionDir(), "*.md")); len(ps) != 1 {
		t.Errorf("session notes %v", ps)
	}
}
