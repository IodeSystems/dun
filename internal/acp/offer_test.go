package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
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
	case <-testwait.After(f.t):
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

// nextFsReply is the next fs answer the bridge sent its engine.
func (f *fakeDund) nextFsReply() proto.EditorFsReply {
	f.t.Helper()
	for {
		select {
		case c := <-f.editor:
			verb, arg, _ := strings.Cut(c.Action, " ")
			if verb != "fs" {
				continue // an offer
			}
			var r proto.EditorFsReply
			if err := json.Unmarshal([]byte(arg), &r); err != nil {
				f.t.Fatal(err)
			}
			return r
		case <-testwait.After(f.t):
			f.t.Fatal("no fs reply")
		}
	}
}

// The engine's editor_fs requests run on the editor; a capability the
// editor did not offer is an error; an old request is not run.
func TestEditorFs(t *testing.T) {
	r := newRigCaps(t, sdk.ClientCapabilities{Fs: sdk.FileSystemCapabilities{ReadTextFile: true, WriteTextFile: true}})
	var wrote []sdk.WriteTextFileRequest
	var mu sync.Mutex
	r.ed.readFile = func(q sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error) {
		if q.Path != "/w/a.go" {
			return sdk.ReadTextFileResponse{}, errors.New("no such buffer")
		}
		return sdk.ReadTextFileResponse{Content: "unsaved\n"}, nil
	}
	r.ed.writeFile = func(q sdk.WriteTextFileRequest) error {
		mu.Lock()
		defer mu.Unlock()
		wrote = append(wrote, q)
		return nil
	}
	sid := r.newSession()
	r.d.nextOffer()
	r.d.emit(&proto.EditorFs{ID: "fs1", Op: "read", Path: "/w/a.go"})
	if got := r.d.nextFsReply(); got.ID != "fs1" || got.Content != "unsaved\n" || got.Error != "" {
		t.Errorf("read: %+v", got)
	}
	r.d.emit(&proto.EditorFs{ID: "fs2", Op: "read", Path: "/w/b.go"})
	if got := r.d.nextFsReply(); got.ID != "fs2" || !strings.Contains(got.Error, "no such buffer") {
		t.Errorf("read error: %+v", got)
	}
	r.d.emit(&proto.EditorFs{ID: "fs3", Op: "write", Path: "/w/a.go", Content: "new\n"})
	if got := r.d.nextFsReply(); got.ID != "fs3" || got.Error != "" {
		t.Errorf("write: %+v", got)
	}
	mu.Lock()
	if len(wrote) != 1 || wrote[0].Content != "new\n" || wrote[0].SessionId != sid {
		t.Errorf("wrote %+v", wrote)
	}
	mu.Unlock()
	r.d.emit(&proto.EditorFs{ID: "fs4", Op: "delete", Path: "/w/a.go"})
	if got := r.d.nextFsReply(); got.ID != "fs4" || got.Error == "" {
		t.Errorf("unknown op: %+v", got)
	}
}

// A replayed (redacted) request is not run: no reply, no write.
func TestEditorFsRedactedNotRun(t *testing.T) {
	r := newRigCaps(t, sdk.ClientCapabilities{Fs: sdk.FileSystemCapabilities{WriteTextFile: true}})
	wrote := make(chan struct{}, 1)
	r.ed.writeFile = func(sdk.WriteTextFileRequest) error { wrote <- struct{}{}; return nil }
	r.newSession()
	r.d.nextOffer()
	r.d.emit(&proto.EditorFs{ID: "fs1", Op: "write", Path: "/w/a.go", Redacted: true, Size: 3})
	r.d.emit(&proto.EditorFs{ID: "fs2", Op: "write", Path: "/w/a.go", Content: "x"})
	if got := r.d.nextFsReply(); got.ID != "fs2" { // fs1 answered nothing
		t.Errorf("reply %+v", got)
	}
	<-wrote
	select {
	case <-wrote:
		t.Error("the redacted write ran")
	default:
	}
}

func TestEditorFsNotOffered(t *testing.T) {
	r := newRig(t)
	r.newSession()
	r.d.nextOffer()
	r.d.emit(&proto.EditorFs{ID: "fs1", Op: "read", Path: "/w/a.go"})
	if got := r.d.nextFsReply(); !strings.Contains(got.Error, "did not offer fs read") {
		t.Errorf("reply %+v", got)
	}
}
