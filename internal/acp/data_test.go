package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// Zero data retention (data.go): models of a provider that cannot honour it
// are marked; a switch to one is refused unless the person confirmed it,
// and then the new engine runs without it.

func zdrRig(t *testing.T) (*rig, sdk.NewSessionResponse) {
	t.Helper()
	r := newRig(t)
	r.d.state = []any{&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Effort: "3.5", Data: "zdr"}, effortCommands("3.5")}
	r.d.models = &proto.Models{Providers: []proto.ModelProvider{
		{Name: "a", URL: "http://a", IDs: []string{"m1"}, Data: []string{"no_train", "zdr"}},
		{Name: "free", URL: "http://free", IDs: []string{"f"}, NoZDR: true},
		{Name: "gw", URL: "http://gw", IDs: []string{"q", "x"}, NoZDRIDs: []string{"x"}}}}
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	return r, res
}

// A ZDR gateway's model its list marks zdr false is marked and refused as
// a NoZDR provider's are; its other models are not.
func TestZDR_GatewayModelMarked(t *testing.T) {
	r, res := zdrRig(t)
	g := *modelOpt(res.ConfigOptions).Options.Grouped
	if len(g) != 3 || len(g[2].Options) != 2 {
		t.Fatalf("groups %+v", g)
	}
	if g[2].Options[0].Meta != nil {
		t.Errorf("gw/q marked: %s", g[2].Options[0].Meta["dun"])
	}
	var mark noZdrMeta
	if err := json.Unmarshal(g[2].Options[1].Meta["dun"], &mark); err != nil || mark.NoZdr != "no ZDR" {
		t.Errorf("gw/x mark %s", g[2].Options[1].Meta["dun"])
	}
	_, err := set(r, res.SessionId, optModel, "gw/x")
	var re *sdk.RequestError
	if !errors.As(err, &re) || !strings.Contains(string(re.Data), "no ZDR route for x") {
		t.Fatalf("want the refusal, got %v", err)
	}
}

func modelOpt(opts []sdk.SessionConfigOption) *sdk.SessionConfigOptionSelect {
	for _, o := range opts {
		if o.Select != nil && o.Select.Id == optModel {
			return o.Select
		}
	}
	return nil
}

func TestZDR_ModelsMarked(t *testing.T) {
	_, res := zdrRig(t)
	m := modelOpt(res.ConfigOptions)
	if m == nil || m.Options.Grouped == nil {
		t.Fatalf("model option %+v", m)
	}
	if got := string(m.Meta["dun"]); got != `{"data":"zdr"}` {
		t.Errorf("the session's state: %s", got)
	}
	g := *m.Options.Grouped
	if g[0].Options[0].Meta != nil {
		t.Errorf("a/m1 marked: %s", g[0].Options[0].Meta["dun"])
	}
	f := g[1].Options[0]
	var mark noZdrMeta
	if err := json.Unmarshal(f.Meta["dun"], &mark); err != nil || mark.NoZdr != "no ZDR" ||
		mark.Warn != "f can't honour zero data retention: free may keep this session's data" {
		t.Errorf("free/f mark %s", f.Meta["dun"])
	}
	if f.Description == nil || !strings.HasPrefix(*f.Description, "no ZDR: ") {
		t.Errorf("an editor without _meta reads %v", f.Description)
	}
	for _, o := range res.ConfigOptions {
		if o.Select != nil && o.Select.Id == "data" {
			t.Error("a data option: there is no switch for ZDR")
		}
	}
}

func TestZDR_SwitchRefusedWithoutConfirmation(t *testing.T) {
	r, res := zdrRig(t)
	_, err := set(r, res.SessionId, optModel, "free/f")
	var re *sdk.RequestError
	if !errors.As(err, &re) || re.Code != -32602 || !strings.Contains(string(re.Data), "no ZDR route for f") {
		t.Fatalf("want the refusal, got %v (%s)", err, re.Data)
	}
	select {
	case c := <-r.d.cmds:
		t.Errorf("sent %s %+v", c.Type, c.Payload)
	default:
	}
}

func TestZDR_SwitchConfirmedRunsWithout(t *testing.T) {
	r, res := zdrRig(t)
	ch := make(chan sdk.SetSessionConfigOptionResponse, 1)
	go func() {
		out, err := r.cc.SetSessionConfigOption(context.Background(), sdk.SetSessionConfigOptionRequest{ValueId: &sdk.SetSessionConfigOptionValueId{
			SessionId: res.SessionId, ConfigId: optModel, Value: "free/f",
			Meta: sdk.Meta{"dun": json.RawMessage(`{"withoutZdr":true}`)}}})
		if err != nil {
			t.Error(err)
		}
		ch <- out
	}()
	c := r.d.next()
	if sm, ok := c.Payload.(*proto.SwitchModel); !ok || sm.Model != "f" || sm.Data != "off" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.Settings{Model: "f", URL: "http://free", Provider: "free", Effort: "3.5"})
	select {
	case out := <-ch:
		if got := string(modelOpt(out.ConfigOptions).Meta["dun"]); got != `{"data":"off"}` {
			t.Errorf("the session's state after: %s", got)
		}
	case <-testwait.After(t):
		t.Fatal("set_config_option not answered")
	}
}

// A switch to a model that honours ZDR asks for it again.
func TestZDR_SwitchBackAsksForIt(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{&proto.Settings{Model: "f", URL: "http://free", Provider: "free", Effort: "3.5"}, effortCommands("3.5")}
	r.d.models = &proto.Models{Providers: []proto.ModelProvider{
		{Name: "a", URL: "http://a", IDs: []string{"m1"}},
		{Name: "free", URL: "http://free", IDs: []string{"f"}, NoZDR: true}}}
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = set(r, res.SessionId, optModel, "a/m1") }()
	c := r.d.next()
	if sm, ok := c.Payload.(*proto.SwitchModel); !ok || sm.Model != "m1" || sm.Data != "" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Effort: "3.5", Data: "zdr"})
}

// A blessed model (the provider blessed whole, or one model) is still
// marked, "no ZDR · blessed", and a switch to it needs no confirmation: it
// runs without ZDR. A model that honours ZDR on a blessed provider is not
// marked.
func TestZDR_BlessedMarkedAndSwitchedUnasked(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Effort: "3.5", Data: "zdr"}, effortCommands("3.5")}
	r.d.models = &proto.Models{Providers: []proto.ModelProvider{
		{Name: "a", URL: "http://a", IDs: []string{"m1"}},
		{Name: "free", URL: "http://free", IDs: []string{"f", "g"}, NoZDR: true, BlessedIDs: []string{"f"}},
		{Name: "gw", URL: "http://gw", IDs: []string{"q", "x"}, NoZDRIDs: []string{"x"}, Blessed: true}}}
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	g := *modelOpt(res.ConfigOptions).Options.Grouped
	markOf := func(o sdk.SessionConfigSelectOption) noZdrMeta {
		var m noZdrMeta
		if o.Meta != nil {
			_ = json.Unmarshal(o.Meta["dun"], &m)
		}
		return m
	}
	if m := markOf(g[1].Options[0]); m.NoZdr != "no ZDR · blessed" || !m.Blessed || !strings.HasPrefix(*g[1].Options[0].Description, "no ZDR · blessed: ") {
		t.Errorf("free/f (blessed): %+v", m)
	}
	if m := markOf(g[1].Options[1]); m.NoZdr != "no ZDR" || m.Blessed {
		t.Errorf("free/g (not blessed): %+v", m)
	}
	if g[2].Options[0].Meta != nil {
		t.Errorf("gw/q honours ZDR, yet marked: %s", g[2].Options[0].Meta["dun"])
	}
	if m := markOf(g[2].Options[1]); m.NoZdr != "no ZDR · blessed" {
		t.Errorf("gw/x (provider blessed): %+v", m)
	}
	ch := make(chan sdk.SetSessionConfigOptionResponse, 1)
	go func() {
		out, err := set(r, res.SessionId, optModel, "free/f")
		if err != nil {
			t.Error(err)
		}
		ch <- out
	}()
	c := r.d.next()
	if sm, ok := c.Payload.(*proto.SwitchModel); !ok || sm.Model != "f" || sm.Data != "off" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.Settings{Model: "f", URL: "http://free", Provider: "free", Effort: "3.5"})
	select {
	case out := <-ch:
		if got := string(modelOpt(out.ConfigOptions).Meta["dun"]); got != `{"data":"off","blessed":true}` {
			t.Errorf("the session's state after: %s", got)
		}
	case <-testwait.After(t):
		t.Fatal("set_config_option not answered")
	}
	_, err = set(r, res.SessionId, optModel, "free/g")
	var re *sdk.RequestError
	if !errors.As(err, &re) || !strings.Contains(string(re.Data), "no ZDR route for g") {
		t.Fatalf("an unblessed model of it: %v", err)
	}
}
