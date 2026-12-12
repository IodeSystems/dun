package acp

import (
	"context"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// waitRulesText is the Action of the rules-text control command the bridge
// sends when a session was established with a systemPrompt.
func (r *rig) waitRulesText() string {
	r.t.Helper()
	for {
		c := r.d.next()
		cc, ok := c.Payload.(*proto.ControlCmd)
		if ok && cc.ID == "rules-text" {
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
// is held as session-scope rules — the engine receives the text as the
// rules-text control command — and never as a prefix on the first user
// prompt: the prompt reaches the engine exactly as the client sent it.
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
// rules-text control command, and its first prompt reaches the engine
// exactly as today — the rules layers dun-acp already ship render as they
// did (the rendering itself is proven by the harness's rules tests).
func TestNoSystemPromptUnchanged(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := r.prompt(sid, "hello")
	if u := r.waitUser(); u != "hello" {
		t.Errorf("the prompt is %q, want it unchanged", u)
	}
	select {
	case c := <-r.d.cmds:
		if cc, ok := c.Payload.(*proto.ControlCmd); ok && cc.ID == "rules-text" {
			t.Errorf("rules-text control sent without a systemPrompt: %q", cc.Action)
		}
	case <-time.After(100 * time.Millisecond):
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hello"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	if pr := waitPrompt(t, ch); pr.err != nil {
		t.Fatal(pr.err)
	}
}
