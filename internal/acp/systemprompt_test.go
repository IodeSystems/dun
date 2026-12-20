package acp

import (
	"context"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// waitRulesText is the Action of the rules-text control command the bridge
// sends when a session was established with a systemPrompt.
func (r *rig) waitRulesText() string {
	r.t.Helper()
	for {
		c := r.d.next()
		if cc, ok := c.Payload.(*proto.ControlCmd); ok && cc.ID == "rules-text" {
			return cc.Action
		}
	}
}

// waitUser is the content of the next prompt the bridge submits.
func (r *rig) waitUser() string {
	r.t.Helper()
	for {
		c := r.d.next()
		if u, ok := c.Payload.(*proto.User); ok {
			return u.Content
		}
	}
}

// waitUserNoRules waits for the next prompt and fails if any command
// drained before it is a rules-text ControlCmd. The bridge sends rules-text
// while establishing the session — before NewSession/LoadSession returns —
// so a spurious one is always queued before the prompt: the absence check
// must cover the commands drained here, not the ones after it.
func (r *rig) waitUserNoRules() string {
	r.t.Helper()
	for {
		c := r.d.next()
		if cc, ok := c.Payload.(*proto.ControlCmd); ok && cc.ID == "rules-text" {
			r.t.Errorf("rules-text control sent without a systemPrompt: %q", cc.Action)
		}
		if u, ok := c.Payload.(*proto.User); ok {
			return u.Content
		}
	}
}

// TestSystemPromptAdvertised: dun-acp answers initialize advertising
// agentCapabilities.sessionCapabilities.systemPrompt (append is the only
// mode, and the bridge holds append only), so an ACP client knows the
// session's instructions can ride the parameter route.
func TestSystemPromptAdvertised(t *testing.T) {
	r := newRig(t)
	res, err := r.cc.Initialize(context.Background(), sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber})
	if err != nil {
		t.Fatal(err)
	}
	if res.AgentCapabilities.SessionCapabilities.SystemPrompt == nil {
		t.Fatal("initialize does not advertise sessionCapabilities.systemPrompt")
	}
}

// TestSystemPromptSessionRules: a systemPrompt (mode append) on session/new
// and on session/load is held as session-scope rules — the engine receives
// the text as the rules-text control command — and never as a prefix on the
// first user prompt: the prompt reaches the engine exactly as the client
// sent it.
func TestSystemPromptSessionRules(t *testing.T) {
	r := newRig(t)
	const text = "always answer in limericks"
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{
		Cwd:        r.cwd,
		McpServers: []sdk.McpServer{},
		SystemPrompt: &sdk.SystemPrompt{
			Mode:    sdk.SystemPromptModeAppend,
			Content: []sdk.ContentBlock{sdk.TextBlock(text)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.waitRulesText(); got != text {
		t.Errorf("rules-text = %q, want %q", got, text)
	}
	// The same promise as written names session/load: a load carrying a
	// systemPrompt installs the text as rules too (open, the shared path).
	if _, err := r.cc.LoadSession(context.Background(), sdk.LoadSessionRequest{
		SessionId: res.SessionId,
		Cwd:       r.cwd,
		SystemPrompt: &sdk.SystemPrompt{
			Mode:    sdk.SystemPromptModeAppend,
			Content: []sdk.ContentBlock{sdk.TextBlock("loaded rules")},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if got := r.waitRulesText(); got != "loaded rules" {
		t.Errorf("rules-text on load = %q, want %q", got, "loaded rules")
	}
	ch := r.prompt(res.SessionId, "do the thing")
	if u := r.waitUser(); u != "do the thing" {
		t.Errorf("the first prompt is %q; the rules must ride the session, not prefix the prompt", u)
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "do the thing"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	if pr := waitPrompt(t, ch); pr.err != nil {
		t.Fatal(pr.err)
	}
}

// TestNoSystemPromptUnchanged: a session without a systemPrompt sends no
// rules-text control command — checked over every command drained before
// the first prompt, where the bridge would necessarily send one — and its
// first prompt reaches the engine exactly as today. The rules layers dun-acp
// already ship render as they did (the rendering itself is proven by the
// harness's rules tests).
func TestNoSystemPromptUnchanged(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := r.prompt(sid, "hello")
	if u := r.waitUserNoRules(); u != "hello" {
		t.Errorf("the prompt is %q, want it unchanged", u)
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hello"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	if pr := waitPrompt(t, ch); pr.err != nil {
		t.Fatal(pr.err)
	}
}

// TestSystemPromptHeldBeforeOpen: session/new with a systemPrompt answers
// only once the engine has held the text (its rules-text answer), so the
// editor's first prompt, sent at once, cannot reach a turn without it.
// The answer is held back: session/new waits on it, and the prompt sent
// after the response arrives after the answer.
func TestSystemPromptHeldBeforeOpen(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{&proto.Commands{Items: []proto.CommandSpec{{Name: "jobs", Description: "jobs"}}}}
	hold := make(chan struct{})
	r.d.rulesHold = hold
	waiting := make(chan struct{}, 1)
	onRulesWait = func() { waiting <- struct{}{} }
	t.Cleanup(func() { onRulesWait = nil })
	type opened struct {
		id  sdk.SessionId
		err error
	}
	done := make(chan opened, 1)
	go func() {
		res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{
			Cwd: r.cwd, McpServers: []sdk.McpServer{},
			SystemPrompt: &sdk.SystemPrompt{Mode: sdk.SystemPromptModeAppend, Content: []sdk.ContentBlock{sdk.TextBlock("be brief")}},
		})
		done <- opened{res.SessionId, err}
	}()
	if got := r.waitRulesText(); got != "be brief" {
		t.Fatalf("rules-text = %q", got)
	}
	testwait.Recv(t, "session/new waiting for the engine to hold the instructions", 5*time.Second, waiting)
	testwait.Never(t, "session/new answering before the engine held the instructions", 300*time.Millisecond,
		func() bool { return len(done) > 0 })
	close(hold)
	o := testwait.Recv(t, "session/new", 5*time.Second, done)
	if o.err != nil {
		t.Fatal(o.err)
	}
	// The reply is the bridge's own: no slash command waits on it, and the
	// prompt goes on as the editor sent it.
	ch := r.prompt(o.id, "/jobs list")
	c := r.d.next()
	if cc, ok := c.Payload.(*proto.ControlCmd); !ok || cc.ID != "slash" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.ControlEvent{ID: "rules-text", Message: "rules: session instructions held"})
	r.d.emit(&proto.ControlEvent{ID: "jobs", Message: "no jobs"})
	if pr := waitPrompt(t, ch); pr.err != nil {
		t.Fatal(pr.err)
	}
	if said := r.ed.waitSaid(t, "no jobs"); strings.Contains(said, "instructions held") {
		t.Errorf("the editor got %q: the rules-text answer is not the command's reply", said)
	}
}

// TestChildSessionOpensWithoutTheWaits: a sub-agent's session
// ("<parent>.<n>") is hosted by its parent's engine, which takes no
// controls: its open waits for neither the instructions nor the config,
// so a running helper's window fills at once (desk-subagents' first
// round: it opened empty while the bounds ran out). Any other waits.
func TestChildSessionOpensWithoutTheWaits(t *testing.T) {
	for id, want := range map[string]bool{"dun-20261219-1": true, "dun-20261219-1.1": false, "dun-20261219-1.12": false, "a.b.1": true} {
		if got := waitsForEngine(id); got != want {
			t.Errorf("waitsForEngine(%q) = %v, want %v", id, got, want)
		}
	}
}
