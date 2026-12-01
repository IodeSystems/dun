package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

func fakeOffer() proto.EditorOffer {
	return proto.EditorOffer{Client: "IntelliJ IDEA 2026.3", Cwd: "/work/app", ReadText: true, WriteText: true, Terminal: true,
		Other: []string{"elicitation.form", "air:planFile"},
		Servers: []proto.EditorServer{
			{Name: "idea", Transport: "stdio", Command: "/opt/idea/bin/mcp", Args: []string{"--stdio"},
				Env: []proto.NamedVal{{Name: "IJ_TOKEN", Value: "s3cret-env"}}},
			{Name: "web", Transport: "http", URL: "http://127.0.0.1:64342/mcp",
				Headers: []proto.NamedVal{{Name: "Authorization", Value: "Bearer s3cret-hdr"}}},
		}}
}

// /acp names each offer, and the env and header names, never a value.
func TestEditorView(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	h := &Harness{cfg: Config{Workspace: t.TempDir()}}
	if v := h.EditorView(); !strings.Contains(v, "no editor offer") {
		t.Errorf("no offer: %q", v)
	}
	line := h.SetEditorOffer(fakeOffer())
	v := h.EditorView()
	for _, want := range []string{"IntelliJ IDEA 2026.3", "/work/app", "fs read", "terminal", "air:planFile",
		"idea · stdio: /opt/idea/bin/mcp --stdio · env IJ_TOKEN", "web · http: http://127.0.0.1:64342/mcp · headers Authorization"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	for _, s := range []string{v, line} {
		if strings.Contains(s, "s3cret") {
			t.Errorf("a secret value is shown:\n%s", s)
		}
	}
}

// An editor's server is connected at session scope by default, kept out of
// every file, unmapped and mapped again with /mcp map; a choice at project
// scope reaches the next session; an sse server is not connected.
func TestEditorServersMapped(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ts := fakeMCP(t, "tok")
	defer ts.Close()
	h := newNoteHarness(t)
	h.mgr, h.lastErr, h.lastStart = mcpmgr.NewManager(), map[string]string{}, map[string]time.Duration{}
	defer h.mgr.Close()
	h.Session = &agent.Session{}
	h.cfg.Servers = []mcpserver.Server{}
	h.cfg.Workspace = pruneRepo(t)
	h.cfg.SessionFile = filepath.Join(t.TempDir(), "s1.jsonl")
	ctx := context.Background()
	o := proto.EditorOffer{Client: "Zed 1", Cwd: h.cfg.Workspace, Servers: []proto.EditorServer{
		{Name: "Web Tools", Transport: "http", URL: ts.URL, Headers: []proto.NamedVal{{Name: "Authorization", Value: "Bearer tok"}}},
		{Name: "old", Transport: "sse", URL: ts.URL},
	}}
	if _, err := h.ApplyEditorOffer(ctx, o); err != nil {
		t.Fatal(err)
	}
	if !h.mgr.ServerStarted("web-tools") {
		t.Fatalf("the editor's server did not start: %s", h.EditorView())
	}
	v := h.EditorView()
	for _, want := range []string{"auto (default) → dun server web-tools · running", "/mcp unmap web-tools", "not connected: dun connects stdio and Streamable HTTP servers, not sse"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	// No file holds the definition or the token.
	for _, dir := range []string{os.Getenv("DUN_HOME"), filepath.Dir(h.cfg.SessionFile)} {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if b, _ := os.ReadFile(p); err == nil && !d.IsDir() && strings.Contains(string(b), "Bearer tok") {
				t.Errorf("%s holds the editor's header value", p)
			}
			return nil
		})
	}

	msg := h.EditorMapCmd(ctx, "unmap", []string{"web-tools"})
	if h.mgr.ServerStarted("web-tools") || !strings.Contains(msg, "off (session) · /mcp map web-tools connects it") {
		t.Fatalf("unmap: %s", msg)
	}
	msg = h.EditorMapCmd(ctx, "map", []string{"Web Tools", "as", "tools"})
	if !h.mgr.ServerStarted("tools") || !strings.Contains(msg, "map (session) → dun server tools") {
		t.Fatalf("map as: %s", msg)
	}
	// A project choice: off for every session in this project, unless the
	// session's own says otherwise.
	h.EditorMapCmd(ctx, "map", []string{"Web Tools", "unset"})
	msg = h.EditorMapCmd(ctx, "map", []string{"auto", "off", "--project"})
	if h.mgr.ServerStarted("tools") || h.mgr.ServerStarted("web-tools") || !strings.Contains(msg, "off (project)") {
		t.Fatalf("auto off: %s", msg)
	}
	h2 := &Harness{cfg: h.cfg}
	h2.cfg.SessionFile = filepath.Join(t.TempDir(), "s2.jsonl")
	h2.SetEditorOffer(o)
	if specs := h2.editorSpecs(); len(specs) != 0 {
		t.Errorf("another session of the project maps %v", specs)
	}
	if got := h.EditorMapCmd(ctx, "map", []string{"auto", "maybe"}); !strings.HasPrefix(got, "usage:") {
		t.Errorf("bad value: %s", got)
	}
}

// An editor server named as a built-in is connected under another id.
func TestEditorIDBuiltin(t *testing.T) {
	h := &Harness{cfg: Config{Workspace: t.TempDir()}}
	if id := h.editorID("Raglit"); id != "editor-raglit" {
		t.Errorf("raglit: %q", id)
	}
	if id := h.editorID("JetBrains IDE (MCP)"); id != "jetbrains-ide--mcp" {
		t.Errorf("spaces: %q", id)
	}
}
