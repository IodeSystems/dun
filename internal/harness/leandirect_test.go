package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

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
	s = strings.ReplaceAll(s, os.TempDir(), "<tmp>") // bash's jobs dir
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// leanToolsGolden is leanToolsHash of a lean root with no server on, as
// it was before direct mode (commit 80094cc7), with write's plan go
// sentence, bash's heartbeat (2026-12-01), outline's grep clause and bash's
// jobs dir named from the temp dir, not /tmp (2026-12-07: macOS's is
// /var/folders/…/T).
const leanToolsGolden = "12952c6fa0beeba945270036f86390b76c673979300eb27c6e564e25a2d1faec"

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
	if got := strings.Join(listedTools(h), ","); got != "bash,read,write" {
		t.Fatalf("scripted: %s", got)
	}
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(listedTools(h), ","), "bash,read,write,fake__change,fake__echo,fake__fail,fake__image,fake__sum"; got != want {
		t.Fatalf("direct: %s\nwant %s", got, want)
	}
	if got := strings.Join(h.ToolNames(), ","); !strings.Contains(got, "fake__echo") || strings.Contains(got, "hidden") {
		t.Errorf("ToolNames: %s", got)
	}
	// The change's notice is said asynchronously (leanMCPAnnounce); let it
	// land and drain it, so it does not ride the call's result below.
	h.lean.announcing.Wait()
	h.notes()
	if out := leanCall(t, h, "c1", "fake__echo", map[string]any{"x": 2}); out != "x=2 s=<nil>" {
		t.Errorf("fake__echo: %q", out)
	}
	if out := leanCall(t, h, "c2", "fake__hidden", nil); !strings.Contains(out, `no tool "fake__hidden"`) || !strings.Contains(out, "MCP tools in your list") {
		t.Errorf("a tool switched off: %q", out)
	}
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaScripted); err != nil {
		t.Fatal(err)
	}
	if got := leanToolsHash(t, h); got != before {
		t.Errorf("back to scripted: the list differs:\n%s", strings.Join(listedTools(h), ","))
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

// The prompt's MCP section marks a direct server's line, and only that
// one; with none direct it is as before.
func TestLeanDirect_PromptMark(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t)
	if strings.Contains(h.Session.System, leanDirectMark) {
		t.Errorf("a mark with no direct server:\n%s", h.Session.System)
	}
	if !strings.HasSuffix(h.Session.System, "\n- fake (5 tools): Fake tools for mcpx tests") &&
		!strings.Contains(h.Session.System, "\n- fake (5 tools): Fake tools for mcpx tests\n") {
		t.Errorf("section:\n%s", h.Session.System)
	}
	d, _ := mcpxHarness(t, func(c *Config) { c.Servers[0].Via = mcpserver.ViaDirect })
	if !strings.Contains(d.Session.System, "\n- fake (5 tools): Fake tools for mcpx tests"+leanDirectMark) {
		t.Errorf("direct section:\n%s", d.Session.System)
	}
	if got := strings.Join(listedTools(d), ","); !strings.Contains(got, "fake__echo") {
		t.Errorf("direct from the start: %s", got)
	}
}

// A mode change is one notice naming the server, the change and the
// tools; a change that leaves the list as it was says nothing.
func TestLeanDirect_ModeNotice(t *testing.T) {
	h, _ := mcpxHarness(t)
	ctx := context.Background()
	notices := func() []string {
		var out []string
		for _, q := range queuedTexts(h) {
			if strings.Contains(q, "Your tools changed") || strings.Contains(q, "MCP servers changed") {
				out = append(out, q)
			}
		}
		return out
	}
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	joined := "Your tools changed: fake is direct: its tools joined your list: fake__change, fake__echo, fake__fail, fake__image, fake__sum."
	leanWait(t, "the direct notice", func() bool { return len(notices()) == 1 })
	if got := notices()[0]; got != joined {
		t.Errorf("notice:\n%s\nwant:\n%s", got, joined)
	}
	// Direct at project too: the session still decides, nothing changed.
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeProject, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaScripted); err != nil {
		t.Fatal(err)
	}
	left := "Your tools changed: fake is scripted: its tools left your list (`dunctl mcp fake` still reaches them): fake__change, fake__echo, fake__fail, fake__image, fake__sum."
	leanWait(t, "the scripted notice", func() bool { return len(notices()) == 2 })
	if got := notices()[1]; got != left {
		t.Errorf("notice:\n%s\nwant:\n%s", got, left)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(notices()); n != 2 {
		t.Errorf("%d notices, want 2:\n%s", n, strings.Join(notices(), "\n"))
	}
}
