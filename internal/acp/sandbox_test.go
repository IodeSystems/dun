package acp

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// A session/new's _meta.dun.sandbox is its engine's --sandbox; the sandbox
// option says the engine's, its stamp in _meta.dun.box; a change is
// dund's switch_sandbox, answered by the new engine's settings.
func TestSandboxFromNewSessionToTheOption(t *testing.T) {
	r := newRig(t)
	sec, _ := sandbox.Lookup("secure")
	box := &proto.SandboxStamp{Name: sec.Name, Revision: sec.Revision, Hash: sec.Hash}
	r.d.state = []any{&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Effort: "3.5", Box: box}, effortCommands("3.5")}
	r.d.models = &proto.Models{Providers: []proto.ModelProvider{{Name: "a", URL: "http://a", IDs: []string{"m1"}}}}
	meta := sdk.Meta{"dun": json.RawMessage(`{"sandbox":"secure"}`)}
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}, Meta: meta})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-r.d.creates:
		if i := slices.Index(c.Args, "--sandbox"); i < 0 || i+1 >= len(c.Args) || c.Args[i+1] != "secure" {
			t.Fatalf("create args %q", c.Args)
		}
	case <-testwait.After(t):
		t.Fatal("no create")
	}
	if current(res.ConfigOptions, optSandbox) != "secure" {
		t.Fatalf("sandbox option %+v", res.ConfigOptions)
	}
	var o *sdk.SessionConfigOptionSelect
	for _, x := range res.ConfigOptions {
		if x.Select != nil && string(x.Select.Id) == optSandbox {
			o = x.Select
		}
	}
	var m struct {
		Box sandbox.Stamp `json:"box"`
	}
	if o == nil || json.Unmarshal(o.Meta["dun"], &m) != nil || m.Box != sec {
		t.Fatalf("the option's _meta.dun.box: %+v", o)
	}

	ch := make(chan string, 1)
	go func() {
		out, err := set(r, res.SessionId, optSandbox, "paranoid")
		if err != nil {
			t.Error(err)
		}
		ch <- current(out.ConfigOptions, optSandbox)
	}()
	c := r.d.next()
	if sp, ok := c.Payload.(*proto.SwitchSandbox); !ok || sp.Sandbox != "paranoid" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	par, _ := sandbox.Lookup("paranoid")
	r.d.emit(&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Effort: "3.5", Box: &proto.SandboxStamp{Name: par.Name, Revision: par.Revision, Hash: par.Hash}})
	select {
	case got := <-ch:
		if got != "paranoid" {
			t.Fatalf("answer %q", got)
		}
	case <-testwait.After(t):
		t.Fatal("set_config_option not answered")
	}
	if _, err := set(r, res.SessionId, optSandbox, "strict"); err == nil {
		t.Fatal("a name that is no profile is refused")
	}
}

// A session/new naming no sandbox adds no flag; one naming no sandbox of
// agentkit's is refused before dund is asked. The old key, "profile"
// naming a sandbox, is read as it.
func TestSandboxMetaRefusesWhatIsNoSandbox(t *testing.T) {
	if a, err := sandboxArgs(nil); err != nil || a != nil {
		t.Fatalf("no _meta: %q %v", a, err)
	}
	if _, err := sandboxArgs(sdk.Meta{"dun": json.RawMessage(`{"sandbox":"strict"}`)}); err == nil {
		t.Fatal("strict is no sandbox")
	}
	if a, err := sandboxArgs(sdk.Meta{"dun": json.RawMessage(`{"profile":"secure"}`)}); err != nil || !slices.Equal(a, []string{"--sandbox", "secure"}) {
		t.Fatalf("the old key: %q %v", a, err)
	}
	if a, err := sandboxArgs(sdk.Meta{"dun": json.RawMessage(`{"profile":"vanilla"}`)}); err != nil || !slices.Equal(a, []string{"--profile", "vanilla"}) {
		t.Fatalf("a work-style profile is no sandbox: %q %v", a, err)
	}
	if a, err := sandboxArgs(sdk.Meta{"dun": json.RawMessage(`{"sandbox":"secure","profile":"Task-Driver"}`)}); err != nil || !slices.Equal(a, []string{"--sandbox", "secure", "--profile", "task-driver"}) {
		t.Fatalf("both: %q %v", a, err)
	}
	if _, err := sandboxArgs(sdk.Meta{"dun": json.RawMessage(`{"profile":"lean"}`)}); err == nil {
		t.Fatal("lean is no profile now")
	}
}

// _meta.dun.outbox is the session's --outbox, beside its profile; none
// adds no flag.
func TestOutboxMetaIsTheFlag(t *testing.T) {
	for raw, want := range map[string][]string{
		`{"outbox":true}`:                         {"--outbox=on"},
		`{"outbox":false}`:                        {"--outbox=off"},
		`{"outbox":"on"}`:                         {"--outbox=on"},
		`{"profile":"vanilla","outbox":true}`:     {"--profile", "vanilla", "--outbox=on"},
		`{"profile":"task-driver"}`:               {"--profile", "task-driver"},
		`{"outbox":null,"profile":"task-driver"}`: {"--profile", "task-driver"},
	} {
		if a, err := sandboxArgs(sdk.Meta{"dun": json.RawMessage(raw)}); err != nil || !slices.Equal(a, want) {
			t.Errorf("%s: %q %v, want %q", raw, a, err, want)
		}
	}
}

// _meta.dun.exec false is the session's --no-exec (the gateway's session
// review); true, or none, adds no flag: exec is on unless turned off.
func TestExecMetaOffIsNoExec(t *testing.T) {
	for raw, want := range map[string][]string{
		`{"exec":false}`:                    {"--no-exec"},
		`{"sandbox":"secure","exec":false}`: {"--sandbox", "secure", "--no-exec"},
		`{"exec":true}`:                     nil,
		`{"exec":null}`:                     nil,
		`{}`:                                nil,
	} {
		if a, err := sandboxArgs(sdk.Meta{"dun": json.RawMessage(raw)}); err != nil || !slices.Equal(a, want) {
			t.Errorf("%s: %q %v, want %q", raw, a, err, want)
		}
	}
}
