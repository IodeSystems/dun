package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// nextOffer is the next offer the bridge sent its engine.
func (f *fakeDund) nextOffer() proto.EditorOffer {
	f.t.Helper()
	select {
	case c := <-f.editor:
		verb, arg, _ := strings.Cut(c.Action, " ")
		if verb != "offer" {
			f.t.Fatalf("editor %q", c.Action)
		}
		var o proto.EditorOffer
		if err := json.Unmarshal([]byte(arg), &o); err != nil {
			f.t.Fatal(err)
		}
		return o
	case <-time.After(5 * time.Second):
		f.t.Fatal("no editor offer")
	}
	return proto.EditorOffer{}
}

// The editor's capabilities and servers reach the engine as one offer,
// at the session's open and again at a new engine's start.
func TestEditorOffer(t *testing.T) {
	r := newRigCaps(t, sdk.ClientCapabilities{Fs: sdk.FileSystemCapabilities{ReadTextFile: true}, Terminal: true,
		Plan: &sdk.PlanCapabilities{}})
	servers := []sdk.McpServer{
		{Stdio: &sdk.McpServerStdio{Name: "idea", Command: "/opt/idea/mcp", Args: []string{"--stdio"},
			Env: []sdk.EnvVariable{{Name: "TOKEN", Value: "s3cret"}}}},
		{Http: &sdk.McpServerHttpInline{Type: "http", Name: "web", Url: "http://127.0.0.1:64342/mcp",
			Headers: []sdk.HttpHeader{{Name: "Authorization", Value: "Bearer x"}}}},
	}
	if _, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: servers}); err != nil {
		t.Fatal(err)
	}
	o := r.d.nextOffer()
	if !o.ReadText || o.WriteText || !o.Terminal || o.Cwd != r.cwd || len(o.Other) != 1 || o.Other[0] != "plan" {
		t.Errorf("offer %+v", o)
	}
	if len(o.Servers) != 2 {
		t.Fatalf("servers %+v", o.Servers)
	}
	if s := o.Servers[0]; s.Name != "idea" || s.Transport != "stdio" || s.Command != "/opt/idea/mcp" || len(s.Env) != 1 || s.Env[0].Value != "s3cret" {
		t.Errorf("stdio %+v", s)
	}
	if s := o.Servers[1]; s.Transport != "http" || s.URL != "http://127.0.0.1:64342/mcp" || len(s.Headers) != 1 {
		t.Errorf("http %+v", s)
	}
	r.d.emit(&proto.EngineState{State: "started"})
	if again := r.d.nextOffer(); len(again.Servers) != 2 {
		t.Errorf("resent %+v", again)
	}
}
