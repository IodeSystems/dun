package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/harness"
)

// writeEmptySession writes what an engine leaves for a session that
// nothing was asked in (the stub engines write none).
func writeEmptySession(t *testing.T, ws, id string) []string {
	t.Helper()
	file := harness.SessionFile(ws, id)
	var out []string
	for p, body := range map[string]string{
		file:                          "",
		harness.MetaFile(ws, id):      `{"profile":"default","lean":true}`,
		harness.HarnessInfoFile(file): `{}`,
		harness.TimingsPath(file):     "{}\n",
		strings.TrimSuffix(file, ".jsonl") + ".plan/plan.md": "<!-- -->\n",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// _dun/session/delete against a real dund: an empty session is deleted
// (its files, dund's record, the bridge's session); one a prompt was sent
// to is kept with everything; initialize says the method.
func TestDeleteEmptyAgainstRealDund(t *testing.T) {
	t.Setenv("DUN_HOME", shortDir(t))
	base := shortDir(t)
	sock := filepath.Join(base, "d.sock")
	d := startRealDund(t, filepath.Join(base, "dund"), sock, "test", &stubSpawner{})
	r := realRig(t, sock)
	ctx := context.Background()

	init, err := r.cc.Initialize(ctx, sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := init.AgentCapabilities.Meta["dun/deleteEmpty"]; !ok {
		t.Fatalf("initialize does not offer _dun/session/delete: %v", init.AgentCapabilities.Meta)
	}

	empty, err := r.cc.NewSession(ctx, sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	files := writeEmptySession(t, r.cwd, string(empty.SessionId))
	raw, err := r.cc.CallExtension(ctx, methodDeleteEmpty, map[string]any{"sessionId": empty.SessionId, "ifEmpty": true})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Deleted bool     `json:"deleted"`
		Removed []string `json:"removed"`
	}
	_ = json.Unmarshal(raw, &res)
	if !res.Deleted || len(res.Removed) != 5 {
		t.Fatalf("answer %s", raw)
	}
	for _, p := range files {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
	for _, s := range d.svc.List("alice") {
		if s.ID == string(empty.SessionId) {
			t.Fatalf("dund still lists it: %+v", s)
		}
	}
	if _, err := r.cc.Prompt(ctx, sdk.PromptRequest{SessionId: empty.SessionId, Prompt: []sdk.ContentBlock{sdk.TextBlock("hi")}}); err == nil {
		t.Fatal("the bridge still takes prompts for it")
	}

	used, err := r.cc.NewSession(ctx, sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	files = writeEmptySession(t, r.cwd, string(used.SessionId))
	if _, err := r.cc.Prompt(ctx, sdk.PromptRequest{SessionId: used.SessionId, Prompt: []sdk.ContentBlock{sdk.TextBlock("hello")}}); err != nil {
		t.Fatal(err)
	}
	if raw, err := r.cc.CallExtension(ctx, methodDeleteEmpty, map[string]any{"sessionId": used.SessionId, "ifEmpty": true}); err == nil {
		t.Fatalf("a used session was deleted: %s", raw)
	} else if !strings.Contains(err.Error(), "kept") {
		t.Fatalf("refusal %v", err)
	}
	for _, p := range files {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("a used session lost %s", p)
		}
	}
	if _, err := r.cc.Prompt(ctx, sdk.PromptRequest{SessionId: used.SessionId, Prompt: []sdk.ContentBlock{sdk.TextBlock("again")}}); err != nil {
		t.Fatalf("the kept session no longer takes prompts: %v", err)
	}
}
