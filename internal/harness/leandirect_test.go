package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// leanToolsHash is the model's tool list as sent, hashed, with the
// workspace and the temp dirs (they vary per run) taken out.
func leanToolsHash(t *testing.T, h *Harness) string {
	t.Helper()
	b, err := json.Marshal(h.Session.Tools)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), h.cfg.Workspace, "<ws>")
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// leanToolsGolden is leanToolsHash of a lean root with no server on, as
// it was before direct mode (commit 80094cc7).
const leanToolsGolden = "08008a698b07f812b51c06aaafb6910b52250f21bf37c4201532bf49a01f1660"

// With no direct server the tool list is what it was, byte for byte.
func TestLeanDirect_NoDirectUnchanged(t *testing.T) {
	h, _ := leanHarness(t)
	if got := leanToolsHash(t, h); got != leanToolsGolden {
		t.Errorf("tool list hash %s, want %s", got, leanToolsGolden)
	}
}

// A direct server's tools join the list as <id>__<tool>, the ones switched
// off left out, and a call routes to the server; back to scripted, the
// list is what it was and the name is no tool.
func TestLeanDirect_ToolsJoinAndRoute(t *testing.T) {
	h, _ := mcpxHarness(t)
	ctx := context.Background()
	before := leanToolsHash(t, h)
	if got := strings.Join(modelTools(h), ","); got != "bash,read,write" {
		t.Fatalf("scripted: %s", got)
	}
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(modelTools(h), ","), "bash,read,write,fake__change,fake__echo,fake__fail,fake__image,fake__sum"; got != want {
		t.Fatalf("direct: %s\nwant %s", got, want)
	}
	if got := strings.Join(h.ToolNames(), ","); !strings.Contains(got, "fake__echo") || strings.Contains(got, "hidden") {
		t.Errorf("ToolNames: %s", got)
	}
	if out := leanCall(t, h, "c1", "fake__echo", map[string]any{"x": 2}); out != "x=2 s=<nil>" {
		t.Errorf("fake__echo: %q", out)
	}
	if out := leanCall(t, h, "c2", "fake__hidden", nil); !strings.Contains(out, `no tool "fake__hidden"`) || !strings.Contains(out, "MCP tools in your list") {
		t.Errorf("a tool switched off: %q", out)
	}
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaShell); err != nil {
		t.Fatal(err)
	}
	if got := leanToolsHash(t, h); got != before {
		t.Errorf("back to scripted: the list differs:\n%s", strings.Join(modelTools(h), ","))
	}
	if out := leanCall(t, h, "c3", "fake__echo", map[string]any{"x": 2}); out != `ERROR: no tool "fake__echo": the tools are bash, read and write` {
		t.Errorf("scripted fake__echo: %q", out)
	}
}

// A built-in's tools are bare names, and an alias of a lean tool does not
// reroute a direct tool of that name.
func TestLeanDirect_NamesNotRerouted(t *testing.T) {
	if got := modelToolName(mcpmgr.MCPTool{ServerID: mcpserver.ServerCode, Name: "node_query"}); got != "node_query" {
		t.Errorf("built-in: %s", got)
	}
	if got := modelToolName(mcpmgr.MCPTool{ServerID: "vay", Name: strings.Repeat("x", 80)}); len(got) != 64 || !strings.HasPrefix(got, "vay__x") {
		t.Errorf("cut at 64: %s", got)
	}
	hit := ""
	d := withLeanNames(func(_ context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		hit = tc.Function.Name
		return llm.ToolResult{}, nil
	}, &Harness{}, map[string]bool{"view": true})
	tc := llm.ToolCall{ID: "v1"}
	tc.Function.Name, tc.Function.Arguments = "view", `{"path":"x"}`
	_, _ = d(context.Background(), tc)
	if hit != "view" {
		t.Errorf("a direct tool named view ran as %q", hit)
	}
}
