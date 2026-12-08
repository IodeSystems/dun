package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// A configured server whose mode is unset is in scripted mode: reachable
// via mcpx only, its tools out of the model's tool list, and the system
// prompt carries a metadata line naming them (unmarked — the direct mark
// belongs to a direct server and only a direct one).
func TestLeanMCPModeDefaultScripted(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t)

	// Mode unset at every scope resolves scripted, from the default.
	var st *ServerState
	for _, s := range h.Servers() {
		if s.ID == "fake" {
			st = &s
		}
	}
	if st == nil {
		t.Fatal("no fake server state")
	}
	if !st.Lean || st.LeanMode != mcpserver.LeanScripted || st.ViaFrom != mcpserver.ViaFromDefault {
		t.Errorf("an unset mode did not resolve scripted: %+v", *st)
	}

	// Its tools are not in the model's tool list.
	if got := strings.Join(listedTools(h), ","); got != "bash,read,write" {
		t.Errorf("a scripted server's tools are in the model's list: %s", got)
	}

	// The prompt carries a metadata line naming the server's tools, and no
	// direct mark.
	want := "\n- fake (5 tools): Fake tools for mcpx tests"
	if !strings.Contains(h.Session.System, want) {
		t.Errorf("the prompt lacks the server's line:\n%s", h.Session.System)
	}
	if strings.Contains(h.Session.System, want+leanDirectMark) {
		t.Errorf("a scripted server's line is marked direct:\n%s", h.Session.System)
	}

	// Reachable via mcpx only: mcpx lists the server's tools...
	var tr protocol.ToolsResult
	if e := mcpxCtl(t, h, h.lean.token, protocol.MethodTools, protocol.ToolsParams{Server: "fake"}, &tr); e != nil {
		t.Fatalf("mcp.tools: %+v", e)
	}
	var names []string
	for _, tl := range tr.Tools {
		names = append(names, tl.Name)
	}
	if got := strings.Join(names, ","); got != "change,echo,fail,image,sum" {
		t.Errorf("mcpx lists: %s", got)
	}
	// ...while the model has no tool of the server's to call.
	for _, name := range listedTools(h) {
		if strings.HasPrefix(name, "fake__") {
			t.Errorf("a scripted server's tool %q is the model's", name)
		}
	}
}

// An editor or ACP server first configured in a lean session is scripted:
// dun connects it, but its access mode is scripted and its tools stay out
// of the model's tool list until a mode says otherwise.
func TestLeanMCPModeEditorACPDefaultScripted(t *testing.T) {
	parallel(t)
	ts := fakeMCP(t, "tok")
	defer ts.Close()
	h, _ := leanHarness(t)
	ctx := context.Background()

	// First configuration: the editor offers a server, dun maps it.
	o := proto.EditorOffer{Client: "Zed 1", Cwd: h.cfg.Workspace, Servers: []proto.EditorServer{
		{Name: "Web Tools", Transport: "http", URL: ts.URL, Headers: []proto.NamedVal{{Name: "Authorization", Value: "Bearer tok"}}},
	}}
	if _, err := h.ApplyEditorOffer(ctx, o); err != nil {
		t.Fatal(err)
	}

	var st *ServerState
	for _, s := range h.Servers() {
		if s.ID == "web-tools" {
			st = &s
		}
	}
	if st == nil || !st.Running {
		t.Fatalf("the editor's server did not connect: %+v\n%s", st, h.EditorView())
	}
	if !st.Lean || st.LeanMode != mcpserver.LeanScripted {
		t.Errorf("an editor server's first configuration is not scripted: %+v", *st)
	}

	// Scripted means its tools are not the model's.
	for _, name := range listedTools(h) {
		if name == "search" || strings.HasPrefix(name, "web-tools__") {
			t.Errorf("the editor's server's tool %q is the model's", name)
		}
	}
}