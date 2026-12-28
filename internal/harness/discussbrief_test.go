package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// startDiscussHost starts a hosted root session on runner (its
// discussions run on the session's own client) in a workspace with
// home.html at v1.
func startDiscussHost(t *testing.T, runner *scriptRunner, opts ...func(*Config)) (*Harness, *fakeHost) {
	t.Helper()
	testHome(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "home.html"), []byte("<p>v1</p>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	host := &fakeHost{}
	cfg := Config{
		Workspace: ws, Servers: []mcpserver.Server{}, Client: runner, Exec: &HostShell{Dir: ws},
		SessionFile: testSessionFile(t, t.TempDir()), Host: host, NonInteractive: true,
	}
	for _, o := range opts {
		o(&cfg)
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h, host
}

// sentAt is the messages of runner's request i.
func sentAt(r *scriptRunner, i int) []llm.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.sent) {
		return nil
	}
	return r.sent[i]
}

// Carl 2026-12-27: "chatting has a large message that should be loaded as
// a part of its system prompt (and we should be able to see it, but
// collapsed)". A discussion's brief is its system prompt's, the same on
// every request; its conversation opens with the kickoff line; its session
// says the brief once, live, and its history leads with it as a "brief"
// item, from the harness and from the file.
func TestDiscuss_BriefInSystemPromptNotHistory(t *testing.T) {
	runner := &scriptRunner{rounds: []roundFn{textRound("It is the home page mockup."), textRound("Blue.")}}
	h, host := startDiscussHost(t, runner)
	r, err := h.DiscussItem("item:home.html", `{"kind":"refers"}`, true, "")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	waitIdle(t, sa)
	brief := sa.prompt
	if !strings.HasPrefix(brief, "Discuss one item with the person") {
		t.Fatalf("the brief: %q", brief)
	}
	child := sa.harness()
	if child.cfg.Brief != brief || !strings.Contains(child.Session.System, brief) {
		t.Fatalf("the brief is not in the system prompt:\n%s", child.Session.System)
	}
	first := sentAt(runner, 0)
	var users []string
	for _, m := range first {
		if m.Role == "user" {
			users = append(users, m.Content)
		}
	}
	if len(users) != 1 || !strings.HasPrefix(users[0], discussKickoff) || strings.Contains(users[0], "Discuss one item") {
		t.Fatalf("the first request's messages: %q", users)
	}
	for _, e := range child.store.History() {
		if strings.Contains(e.Content, "Discuss one item") {
			t.Fatalf("the brief is in the conversation: %+v", e)
		}
	}
	// The prompt's prefix stays: a second run sends the same system prompt.
	sa.tell("What colour is the header?")
	waitIdle(t, sa)
	testwait.Until(t, "the second request", 0, func() bool { return sentAt(runner, 1) != nil })
	sys := func(ms []llm.Message) string {
		for _, m := range ms {
			if m.Role == "system" {
				return m.Content
			}
		}
		return child.Session.System // a runner given the system apart
	}
	if a, b := sys(sentAt(runner, 0)), sys(sentAt(runner, 1)); a != b || !strings.Contains(a, brief) {
		t.Fatalf("the system prompt changed between runs, or lacks the brief")
	}
	// The desk's view: said once live, then the history's first item.
	if got := host.briefsSaid(); len(got) != 1 || got[0] != sa.hostedID()+" "+brief {
		t.Fatalf("the host was told: %q", got)
	}
	if hi := child.History(); len(hi) == 0 || hi[0].Kind != proto.NoticeBrief || hi[0].Content != brief {
		t.Fatalf("History: %+v", hi)
	}
	if rec := loadAgentState(sa.transcript()); !rec.SystemBrief || rec.Prompt != brief {
		t.Fatalf("the record: %+v", rec)
	}
	if hi := SessionHistory(sa.transcript()); len(hi) == 0 || hi[0].Kind != proto.NoticeBrief || hi[0].Content != brief {
		t.Fatalf("SessionHistory: %+v", hi)
	}
	// A root session's history has no brief item.
	if hi := SessionHistory(h.cfg.SessionFile); len(hi) > 0 && hi[0].Kind == proto.NoticeBrief {
		t.Fatalf("the parent's history: %+v", hi[0])
	}
}

// Carl 2026-12-27: "the subagent doesn't think they can edit the file".
// Asked in the file's own chat, the discussion writes the file itself, a
// new version, even one its parent only named; its parent is told.
func TestDiscussItem_ChatEditsItsFile(t *testing.T) {
	runner := &scriptRunner{}
	h, _ := startDiscussHost(t, runner)
	path := filepath.Join(h.Workspace(), "home.html")
	runner.rounds = []roundFn{
		textRound("The home page mockup."),
		callRound("r1", "read", `{"path":"home.html"}`),
		callRound("w1", "write", `{"path":"home.html","content":"<p>v2 dark</p>\n"}`),
		textRound("Made it dark."),
	}
	r, err := h.DiscussItem("item:home.html", `{"kind":"refers"}`, true, "")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	waitIdle(t, sa)
	if !strings.Contains(sa.prompt, "change it yourself, in place") || strings.Contains(sa.prompt, "you never edit it") {
		t.Fatalf("the brief:\n%s", sa.prompt)
	}
	sa.tell("Make it dark")
	testwait.Until(t, "the parent told of the new version", 0, func() bool {
		for _, a := range append(asides(h), notices(h)...) {
			if strings.Contains(a, "home.html revised") && strings.Contains(a, "Changed by agent #") {
				return true
			}
		}
		return false
	})
	if b, _ := os.ReadFile(path); string(b) != "<p>v2 dark</p>\n" {
		t.Fatalf("the file: %q", b)
	}
}

// A change beyond the file stays a proposal to the parent; a proposal of
// the file itself is refused, naming write.
func TestDiscussItem_OtherFileStillProposed(t *testing.T) {
	runner := &scriptRunner{rounds: []roundFn{textRound("The home page mockup.")}}
	h, _ := startDiscussHost(t, runner)
	r, err := h.DiscussItem("item:home.html", `{"kind":"refers"}`, true, "")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	waitIdle(t, sa)
	child := sa.harness()
	if _, msg := proposeCall(t, child, child.control.token, map[string]any{"name": "home.html", "text": "<p>v2</p>",
		"use": "the mockup", "why": "asked", "tldr": "darker", "risks": "none"}); !strings.Contains(msg, "change it yourself with write") {
		t.Fatalf("a proposal of its own file: %q", msg)
	}
	out, msg := proposeCall(t, child, child.control.token, map[string]any{"name": "docs/design.md", "text": "new words",
		"use": "the design doc", "why": "the person asked", "tldr": "a sentence on dark mode", "risks": "none"})
	if msg != "" || !strings.Contains(out, "Sent to your parent") {
		t.Fatalf("propose: %q %q", out, msg)
	}
	if n := notices(h); len(n) != 1 || !strings.Contains(n[0], "a change beyond that file") || !strings.Contains(n[0], "docs/design.md") {
		t.Fatalf("the parent's notice: %q", n)
	}
	if _, err := os.Stat(filepath.Join(h.Workspace(), "docs", "design.md")); err == nil {
		t.Fatal("the other file was written")
	}
}

// The file changed since the chat read it (its parent's edit landed
// meanwhile): the chat's write is refused, the parent's version stays;
// read again, the write goes through.
func TestDiscussItem_WriteOverAnUnreadVersionRefused(t *testing.T) {
	runner := &scriptRunner{rounds: []roundFn{textRound("The home page mockup.")}}
	h, _ := startDiscussHost(t, runner)
	path := filepath.Join(h.Workspace(), "home.html")
	r, err := h.DiscussItem("item:home.html", `{"kind":"wrote"}`, true, "")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	waitIdle(t, sa)
	child := sa.harness()
	write := func(content string) string {
		return callTool(t, child, "write", map[string]any{"path": "home.html", "content": content})
	}
	if out := write("<p>unread</p>\n"); !strings.Contains(out, "write refused") || !strings.Contains(out, "not read it") {
		t.Fatalf("a write before any read: %q", out)
	}
	callTool(t, child, "read", map[string]any{"path": "home.html"})
	if err := os.WriteFile(path, []byte("<p>v2 by the parent</p>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := write("<p>v2 by the chat</p>\n"); !strings.Contains(out, "write refused") || !strings.Contains(out, "changed since you last read it") {
		t.Fatalf("a write over the parent's version: %q", out)
	}
	if b, _ := os.ReadFile(path); string(b) != "<p>v2 by the parent</p>\n" {
		t.Fatalf("the parent's version was written over: %q", b)
	}
	callTool(t, child, "read", map[string]any{"path": "home.html"})
	if out := write("<p>v3 by the chat</p>\n"); strings.Contains(out, "ERROR") {
		t.Fatalf("a write after the read: %q", out)
	}
	// Its own write is the version it knows: a second write goes through.
	if out := write("<p>v4 by the chat</p>\n"); strings.Contains(out, "ERROR") {
		t.Fatalf("a write after its own write: %q", out)
	}
	if b, _ := os.ReadFile(path); string(b) != "<p>v4 by the chat</p>\n" {
		t.Fatalf("the file: %q", b)
	}
	// The guard is the item's alone: another file's write is not checked.
	if out := callTool(t, child, "write", map[string]any{"path": "notes.md", "content": "x\n"}); strings.Contains(out, "refused") {
		t.Fatalf("another file's write: %q", out)
	}
}

// Carl 2026-12-28, the kickoff turn's delay: a discussion started with the
// person's first message (say) runs it as its first message, no kickoff
// line, and says so (Said); its brief stays in the system prompt. Started
// without, the kickoff line is its first message, as before. An existing
// discussion is not told say: Said is false, the caller sends it.
func TestDiscuss_SayIsTheFirstMessageNoKickoff(t *testing.T) {
	runner := &scriptRunner{rounds: []roundFn{textRound("It names Redis for the cache."), textRound("The header.")}}
	h, _ := startDiscussHost(t, runner)
	r, err := h.DiscussItem("item:home.html", `{"kind":"refers"}`, true, "why Redis?")
	if err != nil || !r.Started || !r.Said {
		t.Fatalf("started %+v %v", r, err)
	}
	sa := h.agentByID(r.Agent)
	waitIdle(t, sa)
	var users []string
	for _, m := range sentAt(runner, 0) {
		if m.Role == "user" {
			users = append(users, m.Content)
		}
	}
	if len(users) != 1 || !strings.HasPrefix(users[0], "why Redis?") || strings.Contains(users[0], discussKickoff) {
		t.Fatalf("the first request's messages: %q", users)
	}
	if !strings.Contains(sa.harness().Session.System, sa.prompt) {
		t.Fatal("the brief is not in the system prompt")
	}
	for _, e := range sa.harness().store.History() {
		if strings.Contains(e.Content, discussKickoff) {
			t.Fatalf("a kickoff in the conversation: %+v", e)
		}
	}
	again, err := h.DiscussItem("item:home.html", `{"kind":"refers"}`, true, "and the header?")
	if err != nil || again.Agent != r.Agent || again.Started || again.Said {
		t.Fatalf("the existing one: %+v %v", again, err)
	}
	if sentAt(runner, 1) != nil {
		t.Fatal("say reached an existing discussion")
	}
}
