package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// toolsHash is the model's tool list as sent, hashed, with the
// workspace and the temp dirs (they vary per run) taken out.
func toolsHash(t *testing.T, h *Harness) string {
	t.Helper()
	b, err := json.Marshal(h.Session.Tools)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), h.cfg.Workspace, "<ws>")
	s = strings.ReplaceAll(s, ctl.TmpRoot(), "<tmproot>") // bash's jobs dir
	s = strings.ReplaceAll(s, os.TempDir(), "<tmp>")
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// toolsGolden is toolsHash of a root with no server on, as
// it was before direct mode (commit 80094cc7), with write's plan go
// sentence, bash's heartbeat (2026-12-01), outline's grep clause and bash's
// jobs dir named from the temp dir, not /tmp (2026-12-07: macOS's is
// /var/folders/…/T), and the built-in interactivity tool signal_state
// (signal.go) in the list, and the jobs dir in the private temp root
// (<temp>/dun-<uid>/jobs, 2026-12-29).
const toolsGolden = "2a133bf913ceb59f245ea27a5cfce5c2b623d23b70b4fd4726f28423364c65b3"

// With no direct server the tool list is what it was, byte for byte.
func TestDirect_NoDirectUnchanged(t *testing.T) {
	h, _ := harness(t)
	if got := toolsHash(t, h); got != toolsGolden {
		t.Errorf("tool list hash %s, want %s", got, toolsGolden)
	}
}

// A direct server's tools join the list as <id>__<tool>, the ones switched
// off left out, and a call routes to the server; back to scripted, the
// list is what it was and the name is no tool.
func TestDirect_ToolsJoinAndRoute(t *testing.T) {
	h, _ := mcpxHarness(t)
	ctx := context.Background()
	before := toolsHash(t, h)
	if got := strings.Join(listedTools(h), ","); got != "bash,read,write,signal_state" {
		t.Fatalf("scripted: %s", got)
	}
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(listedTools(h), ","), "bash,read,write,signal_state,fake__change,fake__echo,fake__fail,fake__image,fake__sum"; got != want {
		t.Fatalf("direct: %s\nwant %s", got, want)
	}
	if got := strings.Join(h.ToolNames(), ","); !strings.Contains(got, "fake__echo") || strings.Contains(got, "hidden") {
		t.Errorf("ToolNames: %s", got)
	}
	// The change's notice is said asynchronously (mCPAnnounce); let it
	// land and drain it, so it does not ride the call's result below.
	h.control.announcing.Wait()
	h.notes()
	if out := dispatchCall(t, h, "c1", "fake__echo", map[string]any{"x": 2}); out != "x=2 s=<nil>" {
		t.Errorf("fake__echo: %q", out)
	}
	if out := dispatchCall(t, h, "c2", "fake__hidden", nil); !strings.Contains(out, `no tool "fake__hidden"`) || !strings.Contains(out, "MCP tools in your list") {
		t.Errorf("a tool switched off: %q", out)
	}
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaScripted); err != nil {
		t.Fatal(err)
	}
	if got := toolsHash(t, h); got != before {
		t.Errorf("back to scripted: the list differs:\n%s", strings.Join(listedTools(h), ","))
	}
	if out := dispatchCall(t, h, "c3", "fake__echo", map[string]any{"x": 2}); out != `ERROR: no tool "fake__echo": the tools are bash, read and write` {
		t.Errorf("scripted fake__echo: %q", out)
	}
}

// TestDirectModeAddsToolsToModelList is the spec's composition: a
// configured server set to direct mode joins the model's tool list under
// <id>__<tool> names (switched-off tools stay out), the server remains
// reachable via mcpx, and scripted mode is exactly their absence.
func TestDirectModeAddsToolsToModelList(t *testing.T) {
	parallel(t)
	dun := withDun(t)
	h, _ := mcpxHarness(t, dun)
	ctx := context.Background()

	// Scripted (the default): the server's tools are absent.
	if got, want := strings.Join(listedTools(h), ","), "bash,read,write,signal_state"; got != want {
		t.Fatalf("scripted: %s, want %s", got, want)
	}

	// Direct: they join, "hidden" (switched off) left out.
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	h.control.announcing.Wait()
	h.notes()
	if got, want := strings.Join(listedTools(h), ","), "bash,read,write,signal_state,fake__change,fake__echo,fake__fail,fake__image,fake__sum"; got != want {
		t.Fatalf("direct: %s, want %s", got, want)
	}

	// The server remains reachable via mcpx while direct.
	if out := fileCall(t, h, "bash", map[string]any{"command": `dunctl mcp fake echo --x 7`, "timeout": 60}); !strings.Contains(out, "x=7") {
		t.Errorf("mcpx while direct: %q", out)
	}

	// Scripted again: the tools leave the list; mcpx still reaches them.
	if _, err := h.SetServerVia(ctx, "fake", mcpserver.ScopeSession, mcpserver.ViaScripted); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(listedTools(h), ","); got != "bash,read,write,signal_state" {
		t.Fatalf("back to scripted: %s", got)
	}
	if out := fileCall(t, h, "bash", map[string]any{"command": `dunctl mcp fake echo --x 7`, "timeout": 60}); !strings.Contains(out, "x=7") {
		t.Errorf("mcpx while scripted: %q", out)
	}
}

// TestDirectModeBuiltInBareNames is the spec's composition for a
// built-in: with raglit direct, its tools join the model's tool list under
// their bare names — no <id>__ prefix, and raglit's search keeps its
// documented docs_search name — while scripted, none of them are listed.
func TestDirectModeBuiltInBareNames(t *testing.T) {
	parallel(t)
	testHome(t)
	testUserHome(t)
	ws := t.TempDir()
	sess := uniqueSessionFile(t.TempDir()) // a test may hold two harnesses
	hits := filepath.Join(t.TempDir(), "hits.json")
	cmd, _ := fakeBin(t, "raglit", "raglit", fakeHitsEnv+"="+hits)
	cfg := Config{Workspace: ws, SessionFile: sess, Client: &scriptRunner{},
		Exec: &HostShell{Dir: ws}, NonInteractive: true,
		Servers: []mcpserver.Server{{ID: mcpserver.ServerDocs, Command: cmd, Timeout: 20, Autostart: true,
			Args: []string{"serve", "--project", mcpserver.RaglitProject(ws), "--index", mcpserver.RaglitIndex(ws)}}}}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	ctx := context.Background()

	// Scripted: the built-in's tools are absent from the model's list.
	if got, want := strings.Join(listedTools(h), ","), "bash,read,write,signal_state"; got != want {
		t.Fatalf("scripted: %s, want %s", got, want)
	}

	// Direct: bare names join the list.
	if _, err := h.SetServerVia(ctx, mcpserver.ServerDocs, mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	h.control.announcing.Wait()
	h.notes()
	got := strings.Join(listedTools(h), ",")
	for _, want := range []string{"docs_search", "get_document", "ingest", "manage_index"} {
		if !strings.Contains(got, want) {
			t.Errorf("direct built-in list lacks %s: %s", want, got)
		}
	}
	if strings.Contains(got, "raglit__") {
		t.Errorf("a built-in's tools took a prefix: %s", got)
	}
	// search keeps its documented docs_search name, not a bare "search".
	for _, tok := range strings.Split(got, ",") {
		if tok == "search" {
			t.Errorf("search joined bare, want docs_search: %s", got)
		}
	}
}

// A built-in's tools are bare names, and an alias of a tool does not
// reroute a direct tool of that name.
func TestDirect_NamesNotRerouted(t *testing.T) {
	parallel(t)
	if got := modelToolName(mcpmgr.MCPTool{ServerID: mcpserver.ServerStructure, Name: "doc_outline"}); got != "doc_outline" {
		t.Errorf("built-in: %s", got)
	}
	if got := modelToolName(mcpmgr.MCPTool{ServerID: "vay", Name: strings.Repeat("x", 80)}); len(got) != 64 || !strings.HasPrefix(got, "vay__x") {
		t.Errorf("cut at 64: %s", got)
	}
	hit := ""
	d := withNames(func(_ context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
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
func TestDirect_PromptMark(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t)
	if strings.Contains(h.Session.System, directMark) {
		t.Errorf("a mark with no direct server:\n%s", h.Session.System)
	}
	if !strings.HasSuffix(h.Session.System, "\n- fake (5 tools): Fake tools for mcpx tests") &&
		!strings.Contains(h.Session.System, "\n- fake (5 tools): Fake tools for mcpx tests\n") {
		t.Errorf("section:\n%s", h.Session.System)
	}
	d, _ := mcpxHarness(t, func(c *Config) { c.Servers[0].Via = mcpserver.ViaDirect })
	if !strings.Contains(d.Session.System, "\n- fake (5 tools): Fake tools for mcpx tests"+directMark) {
		t.Errorf("direct section:\n%s", d.Session.System)
	}
	if got := strings.Join(listedTools(d), ","); !strings.Contains(got, "fake__echo") {
		t.Errorf("direct from the start: %s", got)
	}
}

// A mode change is one notice naming the server, the change and the
// tools; a change that leaves the list as it was says nothing.
func TestDirect_ModeNotice(t *testing.T) {
	parallel(t)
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
	wait(t, "the direct notice", func() bool { return len(notices()) == 1 })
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
	wait(t, "the scripted notice", func() bool { return len(notices()) == 2 })
	if got := notices()[1]; got != left {
		t.Errorf("notice:\n%s\nwant:\n%s", got, left)
	}
	// Every announce is in (each SetServerVia announced before it
	// returned): one the project change made would be here now.
	h.control.announcing.Wait()
	if n := len(notices()); n != 2 {
		t.Errorf("%d notices, want 2:\n%s", n, strings.Join(notices(), "\n"))
	}
}
