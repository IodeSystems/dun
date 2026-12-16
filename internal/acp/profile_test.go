package acp

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/isoprofile"
	"github.com/iodesystems/dun/proto"
)

// A session/new's _meta.dun.profile is its engine's --profile; the profile
// option says the engine's, its stamp in _meta.dun.box; a change is
// dund's switch_profile, answered by the new engine's settings.
func TestProfileFromNewSessionToTheOption(t *testing.T) {
	r := newRig(t)
	sec, _ := isoprofile.Lookup("secure")
	box := &proto.BoxProfile{Name: sec.Name, Revision: sec.Revision, Hash: sec.Hash}
	r.d.state = []any{&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Effort: "3.5", Box: box}, effortCommands("3.5")}
	r.d.models = &proto.Models{Providers: []proto.ModelProvider{{Name: "a", URL: "http://a", IDs: []string{"m1"}}}}
	meta := sdk.Meta{"dun": json.RawMessage(`{"profile":"secure"}`)}
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}, Meta: meta})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-r.d.creates:
		if i := slices.Index(c.Args, "--profile"); i < 0 || i+1 >= len(c.Args) || c.Args[i+1] != "secure" {
			t.Fatalf("create args %q", c.Args)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no create")
	}
	if current(res.ConfigOptions, optProfile) != "secure" {
		t.Fatalf("profile option %+v", res.ConfigOptions)
	}
	var o *sdk.SessionConfigOptionSelect
	for _, x := range res.ConfigOptions {
		if x.Select != nil && string(x.Select.Id) == optProfile {
			o = x.Select
		}
	}
	var m struct {
		Box isoprofile.Stamp `json:"box"`
	}
	if o == nil || json.Unmarshal(o.Meta["dun"], &m) != nil || m.Box != sec {
		t.Fatalf("the option's _meta.dun.box: %+v", o)
	}

	ch := make(chan string, 1)
	go func() {
		out, err := set(r, res.SessionId, optProfile, "paranoid")
		if err != nil {
			t.Error(err)
		}
		ch <- current(out.ConfigOptions, optProfile)
	}()
	c := r.d.next()
	if sp, ok := c.Payload.(*proto.SwitchProfile); !ok || sp.Profile != "paranoid" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	par, _ := isoprofile.Lookup("paranoid")
	r.d.emit(&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Effort: "3.5", Box: &proto.BoxProfile{Name: par.Name, Revision: par.Revision, Hash: par.Hash}})
	select {
	case got := <-ch:
		if got != "paranoid" {
			t.Fatalf("answer %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("set_config_option not answered")
	}
	if _, err := set(r, res.SessionId, optProfile, "strict"); err == nil {
		t.Fatal("a name that is no profile is refused")
	}
}

// A session/new naming no profile adds no flag; one naming no profile of
// agentkit's is refused before dund is asked.
func TestProfileMetaRefusesWhatIsNoProfile(t *testing.T) {
	if a, err := profileArgs(nil); err != nil || a != nil {
		t.Fatalf("no _meta: %q %v", a, err)
	}
	if _, err := profileArgs(sdk.Meta{"dun": json.RawMessage(`{"profile":"strict"}`)}); err == nil {
		t.Fatal("strict is no profile")
	}
}
