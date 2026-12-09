package harness

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/memory"
	"github.com/iodesystems/dun/proto"
)

// leanMemHarness is a lean root with a RagLink: dund down, so notes are
// searched on disk.
func leanMemHarness(t *testing.T) (*Harness, *fakeRag, string) {
	t.Helper()
	rag := &fakeRag{down: true}
	h, ws := leanHarness(t, func(c *Config) { c.Rag = rag })
	return h, rag, ws
}

// Lean keeps the tools bash, read and write, and with a RagLink opens the
// stores, arms recall and names the commands in the prompt; with none,
// nothing of it.
func TestLeanMemory_OnWithARagLinkOnly(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	if got := strings.Join(h.ToolNames(), ","); got != "bash,read,write" {
		t.Fatalf("tools: %s", got)
	}
	if !h.Remembering() || h.strategyStore() == nil || h.docsPrep == nil {
		t.Fatalf("remembering %v, strategies %v, recall %v", h.Remembering(), h.strategyStore() != nil, h.docsPrep != nil)
	}
	if !strings.Contains(h.Session.System, leanSystemMemory) {
		t.Errorf("no memory line:\n%s", h.Session.System)
	}
	off, _ := leanHarness(t)
	if off.Remembering() || off.docsPrep != nil || strings.Contains(off.Session.System, "dunctl memory") {
		t.Error("memory with no RagLink")
	}
	if _, msg := ctlCall(t, off, off.lean.token, "memory.search", map[string]any{"query": "x"}); !strings.Contains(msg, "memory is off") {
		t.Errorf("off: %q", msg)
	}
}

// add, search, read by id, rm; a child may search and not curate.
func TestLeanMemory_AddSearchReadRm(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	tok := h.lean.token
	out, msg := ctlCall(t, h, tok, "memory.add", map[string]any{"content": "Deploys go through make site-push.",
		"question": "how do I deploy the site?", "tags": []string{"deploy"}})
	if msg != "" || !strings.HasPrefix(out, "saved ") || !strings.Contains(out, "(memory:") {
		t.Fatalf("add: %q %q", out, msg)
	}
	id := out[strings.Index(out, "(memory:")+1 : strings.Index(out, ")")]

	out, msg = ctlCall(t, h, tok, "memory.search", map[string]any{"query": "deploy site"})
	if msg != "" || !strings.Contains(out, id+" — how do I deploy the site?") {
		t.Fatalf("search: %q %q", out, msg)
	}
	if out, _ = ctlCall(t, h, tok, "memory.search", map[string]any{"query": "zebra"}); out != "No notes match." {
		t.Errorf("no match: %q", out)
	}
	if got := callTool(t, h, "read", map[string]any{"path": id}); !strings.Contains(got, "make site-push") {
		t.Errorf("read %s: %q", id, got)
	}

	child := ctl.NewToken()
	h.lean.srv.Allow(child, ctl.Caller{Session: "c1", Role: ctl.RoleChild, Ref: h})
	if out, msg = ctlCall(t, h, child, "memory.search", map[string]any{"query": "deploy"}); msg != "" || !strings.Contains(out, id) {
		t.Errorf("child search: %q %q", out, msg)
	}
	if _, msg = ctlCall(t, h, child, "memory.rm", map[string]any{"id": id, "why": "x", "source": "code"}); !strings.Contains(msg, "sub-agent cannot remove") {
		t.Errorf("child rm: %q", msg)
	}

	if _, msg = ctlCall(t, h, tok, "memory.rm", map[string]any{"id": id}); !strings.Contains(msg, "why is required") {
		t.Errorf("rm without why: %q", msg)
	}
	out, msg = ctlCall(t, h, tok, "memory.rm", map[string]any{"id": id, "why": "the user said so", "source": "user"})
	if msg != "" || !strings.HasPrefix(out, "voided ") {
		t.Fatalf("rm: %q %q", out, msg)
	}
	if out, _ = ctlCall(t, h, tok, "memory.search", map[string]any{"query": "deploy site"}); out != "No notes match." {
		t.Errorf("voided note still found: %q", out)
	}
	if _, msg = ctlCall(t, h, tok, "memory.rm", map[string]any{"id": "deploy", "why": "x", "source": "user"}); !strings.Contains(msg, "not a note id") {
		t.Errorf("bad id: %q", msg)
	}
}

// An important note is in the standing list, worded for read; /memories
// and its listing work in lean.
func TestLeanMemory_StandingList(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	out, err := h.MemoriesCommand("add constraint no-force-push Never force-push main.")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.MemoriesCommand("important constraint:no-force-push"); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	h.turnMu.Lock()
	h.rebuildTools()
	h.turnMu.Unlock()
	sys := h.Session.System
	if !strings.Contains(sys, "## Standing constraints") || !strings.Contains(sys, "- constraint:no-force-push") ||
		!strings.Contains(sys, "with read on its path") || strings.Contains(sys, "file_read") {
		t.Errorf("standing list:\n%s", sys)
	}
	if len(h.Memories()) != 1 {
		t.Errorf("memories: %+v", h.Memories())
	}
}

// A recalled note names lean's commands, not the memory tool or file_read.
func TestLeanMemory_RecallWording(t *testing.T) {
	h, rag, ws := leanMemHarness(t)
	rag.setDown(false)
	p := filepath.Join(h.memoryStore().Dir(), "zebra.md")
	writeRule(t, p, "---\nquestion: how do zebra deploys work?\n---\nZebra deploys in this repo need --frostbite.")
	rag.mu.Lock()
	rag.hits = map[string][]proto.RagHit{memory.KeyFor(ws): {{Path: "file://" + p, Title: "zebra", Text: "x", Score: 1, Matched: 2, Terms: 2}}}
	rag.mu.Unlock()
	aside := surfaceOnce(t, h, "zebra deploys")
	if !strings.Contains(aside, "--frostbite") || !strings.Contains(aside, "dunctl memory rm") || strings.Contains(aside, "memory action=") {
		t.Errorf("recall:\n%s", aside)
	}
}

// leanForkRunner answers the memory fork with two bash calls: one is
// dunctl memory add, the other must not run.
type leanForkRunner struct {
	tools [][]llm.ToolDef
	opts  []*llm.ChatOpts
	msgs  [][]llm.Message
}

func (r *leanForkRunner) ChatStream(_ context.Context, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.tools, r.opts, r.msgs = append(r.tools, tools), append(r.opts, opts), append(r.msgs, msgs)
	ch := make(chan llm.StreamChunk, 3)
	call := func(id, cmd string) *llm.ToolCall {
		tc := &llm.ToolCall{ID: id}
		tc.Function.Name, tc.Function.Arguments = "bash", `{"command":`+jsonString(cmd)+`}`
		return tc
	}
	ch <- llm.StreamChunk{ToolCall: call("a", "touch /tmp/dun-lean-fork-must-not-run")}
	ch <- llm.StreamChunk{ToolCall: call("b", `dunctl memory add "The user wants fragments, not prose." --question "how terse should answers be?"`)}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

// /remember in lean forces bash (the turn's own tool set, for the cache)
// and runs only the dunctl memory add.
func TestLeanMemory_RememberForksOnBash(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	r := &leanForkRunner{}
	h.Session.Runner = r
	_ = h.store.Append(context.Background(), h.Session.SessionID, agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "short answers please"})
	out, err := h.Remember(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "not run") || !strings.Contains(out, "saved ") {
		t.Errorf("results: %q", out)
	}
	if len(r.opts) != 1 || !strings.Contains(r.opts[0].ToolChoice, `"name":"bash"`) || len(r.tools[0]) != len(h.Session.Tools) {
		t.Fatalf("fork: %d calls, choice %+v", len(r.opts), r.opts)
	}
	if got := h.Memories(); len(got) != 1 || got[0].Question != "how terse should answers be?" {
		t.Errorf("memories: %+v", got)
	}
}

// A child adds notes (project and global), reads them, and its notes carry
// who wrote them; rm is refused; its prompt has the add line and no
// standing list.
func TestLeanMemory_ChildAddsWithProvenance(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	h.cfg.LeanStep = "3"
	child := ctl.NewToken()
	h.lean.srv.Allow(child, ctl.Caller{Session: "kid1", Role: ctl.RoleChild, Ref: h})
	out, msg := ctlCall(t, h, child, "memory.add", map[string]any{"content": "The linter runs in make check.",
		"question": "how do I lint?", "name": "lint-cmd"})
	if msg != "" || !strings.Contains(out, "(memory:lint-cmd)") {
		t.Fatalf("child add: %q %q", out, msg)
	}
	if out, msg = ctlCall(t, h, child, "memory.add", map[string]any{"content": "Always UTC.", "question": "which timezone?", "global": true}); msg != "" || !strings.Contains(out, "(global)") {
		t.Errorf("child global add: %q %q", out, msg)
	}
	if out, _ = ctlCall(t, h, child, "memory.search", map[string]any{"query": "lint"}); !strings.Contains(out, "memory:lint-cmd") {
		t.Errorf("child search: %q", out)
	}
	if got := callTool(t, h, "read", map[string]any{"path": "memory:lint-cmd"}); !strings.Contains(got, "by: child kid1 step 3") || !strings.Contains(got, "from-child") {
		t.Errorf("provenance: %q", got)
	}
	// the root's note has none
	if _, msg = ctlCall(t, h, h.lean.token, "memory.add", map[string]any{"content": "Root note.", "question": "root?", "name": "root-note"}); msg != "" {
		t.Fatal(msg)
	}
	if got := callTool(t, h, "read", map[string]any{"path": "memory:root-note"}); strings.Contains(got, "by:") || strings.Contains(got, "from-child") {
		t.Errorf("root note tagged: %q", got)
	}
	if _, msg = ctlCall(t, h, child, "memory.rm", map[string]any{"id": "memory:lint-cmd", "why": "x", "source": "code"}); !strings.Contains(msg, "cannot remove") {
		t.Errorf("child rm: %q", msg)
	}
}

// --scope session puts the note beside the session's log; the session and
// its children find it (a child's directory is its root's), /memories
// lists it as session.
func TestLeanMemory_SessionScope(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	out, msg := ctlCall(t, h, h.lean.token, "memory.add", map[string]any{"content": "This run deploys to the zebra cluster.",
		"question": "which cluster this run?", "name": "run-cluster", "scope": "session"})
	if msg != "" || !strings.Contains(out, "(session)") {
		t.Fatalf("session add: %q %q", out, msg)
	}
	dir := strings.TrimSuffix(h.cfg.SessionFile, ".jsonl") + ".memory"
	if ps, _ := filepath.Glob(filepath.Join(dir, "*.md")); len(ps) != 1 {
		t.Fatalf("notes in %s: %v", dir, ps)
	}
	if out, _ = ctlCall(t, h, h.lean.token, "memory.search", map[string]any{"query": "zebra cluster"}); !strings.Contains(out, "memory:run-cluster") {
		t.Errorf("search: %q", out)
	}
	if got := h.Memories(); len(got) != 1 || got[0].Scope != memory.ScopeSession {
		t.Errorf("memories: %+v", got)
	}
	kid := &Harness{parent: h}
	if got := kid.sessionStoreDir(".memory"); got != dir {
		t.Errorf("child's session directory %q, want the root's %q", got, dir)
	}
	if _, msg = ctlCall(t, h, h.lean.token, "memory.add", map[string]any{"content": "x", "scope": "team"}); !strings.Contains(msg, "scope") {
		t.Errorf("unknown scope: %q", msg)
	}
}

// A child may add memory notes and strategies, not constraints: the user
// sets constraints, and a child never hears the user.
func TestLeanMemory_ChildNoConstraint(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	child := ctl.NewToken()
	h.lean.srv.Allow(child, ctl.Caller{Session: "kid2", Role: ctl.RoleChild, Ref: h})
	if _, msg := ctlCall(t, h, child, "memory.add", map[string]any{"kind": "constraint", "name": "no-force", "content": "Never force-push.", "question": "may I force-push?"}); !strings.Contains(msg, "cannot add constraints") || !strings.Contains(msg, "tell your parent") {
		t.Errorf("child constraint: %q", msg)
	}
	if got := callTool(t, h, "read", map[string]any{"path": "constraint:no-force"}); strings.Contains(got, "Never force-push") {
		t.Errorf("refused constraint was saved: %q", got)
	}
	if out, msg := ctlCall(t, h, child, "memory.add", map[string]any{"content": "Child note.", "question": "child?", "name": "kid-note"}); msg != "" || !strings.Contains(out, "memory:kid-note") {
		t.Errorf("child note: %q %q", out, msg)
	}
	if out, msg := ctlCall(t, h, child, "memory.add", map[string]any{"kind": "strategy", "content": "Run the targeted tests first.", "question": "how to test?", "name": "kid-strategy"}); msg != "" || !strings.Contains(out, "strategy:kid-strategy") {
		t.Errorf("child strategy: %q %q", out, msg)
	}
	if out, msg := ctlCall(t, h, h.lean.token, "memory.add", map[string]any{"kind": "constraint", "name": "root-rule", "content": "Ask before pushing.", "question": "push?"}); msg != "" || !strings.Contains(out, "constraint:root-rule") {
		t.Errorf("root constraint: %q %q", out, msg)
	}
}

// A child's prompt has a short add/search line and no standing list.
func TestLeanMemory_ChildPrompt(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	if _, err := h.MemoriesCommand("add constraint no-force-push Never force-push main."); err != nil {
		t.Fatal(err)
	}
	if _, err := h.MemoriesCommand("important constraint:no-force-push"); err != nil {
		t.Fatal(err)
	}
	kid := &Harness{parent: h}
	kid.memory.Store(h.memoryStore())
	kid.strategies.Store(h.strategyStore())
	if got := h.leanStanding(); !strings.Contains(got, "no-force-push") {
		t.Fatalf("root standing list: %q", got)
	}
	if got := kid.leanMemoryLine(); got != leanSystemMemoryChild || strings.Contains(got, "memory rm") {
		t.Errorf("child line: %q", got)
	}
	if got := kid.leanStanding(); got != "" {
		t.Errorf("child standing list: %q", got)
	}
	if n := len(leanSystemMemoryChild) / 4; n > 90 {
		t.Errorf("child memory line ~%d tokens", n)
	}
}

// Two children adding the same name at once: both saved, the second under a
// suffixed name; none overwritten.
func TestLeanMemory_ConcurrentSameName(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	var toks [2]string
	for i := range toks {
		toks[i] = ctl.NewToken()
		h.lean.srv.Allow(toks[i], ctl.Caller{Session: fmt.Sprintf("k%d", i), Role: ctl.RoleChild, Ref: h})
	}
	var wg sync.WaitGroup
	outs := make([]string, 2)
	for i := range toks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outs[i], _ = ctlCall(t, h, toks[i], "memory.add", map[string]any{"name": "dup", "content": fmt.Sprintf("Fact number %d.", i), "question": fmt.Sprintf("q%d?", i)})
		}()
	}
	wg.Wait()
	files, _ := filepath.Glob(filepath.Join(h.memoryStore().Dir(), "*.md"))
	if len(files) != 2 {
		t.Fatalf("notes %v; outs %q", files, outs)
	}
	plain, suffixed := 0, 0
	for _, o := range outs {
		switch {
		case strings.Contains(o, "(memory:dup)"):
			plain++
		case strings.Contains(o, "(memory:dup-"):
			suffixed++
		}
	}
	if plain != 1 || suffixed != 1 {
		t.Errorf("one plain, one suffixed: %q", outs)
	}
}
