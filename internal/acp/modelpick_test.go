package acp

import (
	"context"
	"errors"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// pickBeforeList sets the model to value while the engine's model list is
// held, releases the list once the pick waits for it, and answers the
// switch the pick then sends with the new model's settings, as the
// restarted engine does.
func pickBeforeList(t *testing.T, r *rig, sid sdk.SessionId, hold chan struct{}, value, url, model string) {
	t.Helper()
	errs := make(chan error, 1)
	go func() {
		out, err := set(r, sid, optModel, value)
		if err == nil && current(out.ConfigOptions, optModel) != value {
			err = errors.New("answered with model " + current(out.ConfigOptions, optModel))
		}
		errs <- err
	}()
	testwait.Recv(t, "the pick to wait for the model list", 0, r.obs.modelsWait)
	close(hold)
	c := r.d.next()
	if sm, ok := c.Payload.(*proto.SwitchModel); !ok || sm.URL != url || sm.Model != model {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.Settings{Model: model, URL: url, Provider: "b", Effort: "3.5"})
	if err := testwait.Recv(t, "set_config_option's answer", 0, errs); err != nil {
		t.Fatal(err)
	}
}

// A pick sent before the engine's model list waits for it and goes once
// it comes (a cold engine answers "models" late).
func TestPickModelBeforeList(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Effort: "3.5"}, effortCommands("3.5")}
	r.d.models = &proto.Models{Providers: []proto.ModelProvider{
		{Name: "a", URL: "http://a", IDs: []string{"m1"}},
		{Name: "b", URL: "http://b", IDs: []string{"x"}}}}
	hold := make(chan struct{})
	r.d.modelsHold = hold
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	pickBeforeList(t, r, res.SessionId, hold, "b/x", "http://b", "x")
}

// The desk keeps the option list of an earlier connection when the
// gateway reopens the session; a pick from it on the new connection, sent
// before that connection's model list, goes.
func TestPickModelAfterReconnect(t *testing.T) {
	r, res := configRig(t)
	var listed []string
	for _, o := range res.ConfigOptions {
		if o.Select != nil && o.Select.Id == optModel && o.Select.Options.Grouped != nil {
			for _, g := range *o.Select.Options.Grouped {
				for _, v := range g.Options {
					listed = append(listed, string(v.Value))
				}
			}
		}
	}
	if !strings.Contains(" "+strings.Join(listed, " ")+" ", " b/x ") {
		t.Fatalf("first connection's list %v", listed)
	}
	hold := make(chan struct{})
	r.d.mu.Lock()
	r.d.modelsHold = hold
	r.d.mu.Unlock()
	if _, err := r.cc.LoadSession(context.Background(), sdk.LoadSessionRequest{SessionId: res.SessionId, Cwd: r.cwd, McpServers: []sdk.McpServer{}}); err != nil {
		t.Fatal(err)
	}
	pickBeforeList(t, r, res.SessionId, hold, "b/x", "http://b", "x")
}

// A model the list does not offer is refused with the list it has.
func TestPickModelNotOffered(t *testing.T) {
	r, res := configRig(t)
	_, err := set(r, res.SessionId, optModel, "a/nope")
	var re *sdk.RequestError
	want := "model a/nope is not in this session's model list, which now has a/m1, a/org/m2, b/x"
	if !errors.As(err, &re) || re.Code != -32602 || !strings.Contains(string(re.Data), want) {
		t.Fatalf("want %q, got %v", want, err)
	}
}
