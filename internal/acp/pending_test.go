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

// said is the agent text in the updates so far (taken).
func said(e *fakeEditor) string {
	var out string
	for _, u := range e.take() {
		if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
			out += u.AgentMessageChunk.Content.Text.Text
		}
	}
	return out
}

func pendingStatus(waits ...proto.UpgradeWait) *proto.UpgradeStatus {
	return &proto.UpgradeStatus{State: "pending", Version: "v2", Waiting: waits,
		Deadline: time.Now().Add(10 * time.Minute).Unix()}
}

// A prompt that comes while dund's upgrade is pending says so at once,
// before dun answers anything: the build, what dund waits for, that the
// prompt runs, and /upgrade now. The same status again (dund repeats it on
// each new link) is not said again in that prompt; a change of what it
// waits for is.
func TestPendingUpgradeSaidAtPrompt(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	job := proto.UpgradeWait{Session: "s2", What: "job", ID: 3, Detail: "go test ./..."}
	r.d.broadcast(pendingStatus(job))
	r.barrier() // the status is handled
	ch := r.prompt(sid, "hello")
	got := r.ed.waitSaid(t, "/upgrade now")
	for _, w := range []string{"dund is restarting into build v2", "job #3 go test ./... in session s2", "not held", "at the latest at"} {
		if !strings.Contains(got, w) {
			t.Errorf("notice %q lacks %q", got, w)
		}
	}
	r.d.next() // the user message went to dun: not held

	r.d.broadcast(pendingStatus(job))
	r.barrier() // anything it said is with the editor
	if s := said(r.ed); strings.Contains(s, "restarting") {
		t.Errorf("the same status said again: %q", s)
	}
	turn := proto.UpgradeWait{Session: "s1", What: "turn"}
	r.d.broadcast(pendingStatus(job, turn))
	if s := r.ed.waitSaid(t, "the turn in this session"); !strings.Contains(s, "job #3") {
		t.Errorf("changed waits: %q", s)
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hello"}, &proto.Turn{Kind: "user"}, &proto.Token{Text: "hi"}, &proto.Done{})
	endedTurn(t, ch)
}

// No upgrade pending: a prompt says nothing of one.
func TestNoUpgradeSaysNothing(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := r.prompt(sid, "hello")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hello"}, &proto.Turn{Kind: "user"}, &proto.Token{Text: "hi"}, &proto.Done{})
	endedTurn(t, ch)
	if s := said(r.ed); strings.Contains(s, "[dun]") {
		t.Errorf("said %q", s)
	}
}

// A session opened while an upgrade is pending knows it from dund's hello:
// its first prompt says it.
func TestPendingUpgradeFromHello(t *testing.T) {
	r := newRig(t)
	r.d.upgrade = pendingStatus()
	sid := r.newSession()
	ch := r.prompt(sid, "hello")
	r.ed.waitSaid(t, "in a moment")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hello"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	endedTurn(t, ch)
}

// A prompt running through the upgrade: the pending status and the
// restart are said in it, the link drops, the bridge redials a dund with
// none pending ("dund is back"), and the turn's end on the new dund (an
// adopted engine) answers the prompt end_turn.
func TestPendingUpgradeRestartAnswersPrompt(t *testing.T) {
	r, _, ch := restartRig(t)
	r.d.broadcast(pendingStatus(proto.UpgradeWait{Session: "s1", What: "turn"}))
	r.ed.waitSaid(t, "the turn in this session")
	r.d.broadcast(&proto.UpgradeStatus{State: "restarting", Version: "v2"})
	r.ed.waitSaid(t, "restarting into build v2 now")
	r.d.restart("e2", nil, &proto.EngineState{State: "started", Reason: "adopted"})
	resubscribed(t, r)
	r.ed.waitSaid(t, "dund is back")
	pending(t, ch, "the adopted engine's turn goes on")
	r.d.emit(&proto.Token{Text: " done"}, &proto.Done{}, &proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}})
	endedTurn(t, ch)
}

// A prompt that comes while dund is down between its stop and its
// restart waits for the redial instead of failing "not connected", says
// why at once, and runs on the new dund.
func TestPromptWaitsForRestart(t *testing.T) {
	r := newRig(t)
	r.d.subscribes = make(chan proto.Subscribe, 8)
	sid := r.newSession()
	<-r.d.subscribes
	r.d.set(func(f *fakeDund) { f.down = true })
	r.d.restart("e2", nil)
	testwait.Recv(t, "a refused redial: the link is lost", 0, r.d.refused)
	ch := r.prompt(sid, "hello")
	r.ed.waitSaid(t, "sent once the bridge has reconnected")
	pending(t, ch, "dund down")
	r.d.set(func(f *fakeDund) { f.down = false })
	resubscribed(t, r)
	c := r.d.next()
	if u, ok := c.Payload.(*proto.User); !ok || u.Content != "hello" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hello"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	endedTurn(t, ch)
}

// A failed upgrade that was said is said to be off.
func TestFailedUpgradeSaid(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	r.d.broadcast(pendingStatus(proto.UpgradeWait{Session: "s1", What: "turn"}))
	r.barrier() // the status is handled
	ch := r.prompt(sid, "hello")
	r.ed.waitSaid(t, "restarting into build v2")
	r.d.next()
	r.d.broadcast(&proto.UpgradeStatus{State: "failed", Version: "v2", Error: "disk full"})
	r.ed.waitSaid(t, "did not happen (disk full)")
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hello"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	endedTurn(t, ch)
}

// session/new offers the model option before the engine says its
// settings: the model dun's config names, on its saved provider. A model
// value on a saved provider is taken before the model list came (an
// editor re-applying the model it saved), and switches the session.
func TestProvisionalModelOption(t *testing.T) {
	old := provisionalConfig
	provisionalConfig = func() (*proto.Settings, []proto.ModelProvider) {
		return &proto.Settings{Model: "m1", Provider: "openrouter", URL: "https://or/v1"},
			[]proto.ModelProvider{{Name: "openrouter", URL: "https://or/v1"}}
	}
	t.Cleanup(func() { provisionalConfig = old })
	r := newRig(t)
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	var model *sdk.SessionConfigOptionSelect
	for _, o := range res.ConfigOptions {
		if o.Select != nil && o.Select.Id == optModel {
			model = o.Select
		}
	}
	if model == nil || model.CurrentValue != "openrouter/m1" {
		t.Fatalf("model option: %+v", model)
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.cc.SetSessionConfigOption(context.Background(), sdk.SetSessionConfigOptionRequest{ValueId: &sdk.SetSessionConfigOptionValueId{
			SessionId: res.SessionId, ConfigId: optModel, Value: "openrouter/anthropic/claude-x"}})
		done <- err
	}()
	c := r.d.next()
	sw, ok := c.Payload.(*proto.SwitchModel)
	if !ok || sw.URL != "https://or/v1" || sw.Model != "anthropic/claude-x" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.Settings{Model: "anthropic/claude-x", Provider: "openrouter", URL: "https://or/v1"})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("set_config_option not answered")
	}
}
