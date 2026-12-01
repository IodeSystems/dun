package tui

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcptable"
)

func tableStates() []harness.ServerState {
	return []harness.ServerState{
		{ID: "playwright", Proto: "stdio", Auto: true, Via: mcpserver.ViaShell, ViaFrom: mcpserver.ScopeGlobal, ViaGlobal: mcpserver.ViaShell,
			Global: "on", From: mcpserver.ScopeGlobal, Instance: mcpserver.InstanceShared, InstanceFrom: mcpserver.ScopeGlobal, InstanceGlobal: mcpserver.InstanceShared},
		{ID: "figma", Proto: "http", Auto: true, Running: true, Tools: 3, Via: mcpserver.ViaDirect, ViaFrom: mcpserver.ScopeSession,
			ViaSession: mcpserver.ViaDirect, Global: "off", Project: "on", From: mcpserver.ScopeProject,
			Instance: mcpserver.InstanceAgent, InstanceSession: mcpserver.InstanceAgent, InstanceFrom: mcpserver.ScopeSession},
		{ID: mcpserver.ServerShell, Proto: "stdio", Global: "on", Session: "off", From: mcpserver.ScopeSession, Instance: mcpserver.InstanceSession},
		// Mode set at global and overridden by the project; instance set at global.
		{ID: "acme", Proto: "http", Auto: true, Via: mcpserver.ViaDirect, ViaFrom: mcpserver.ScopeProject, ViaGlobal: mcpserver.ViaShell, ViaProject: mcpserver.ViaDirect,
			Global: "on", From: mcpserver.ScopeGlobal, Instance: mcpserver.InstanceSession, InstanceGlobal: mcpserver.InstanceSession, InstanceFrom: mcpserver.ScopeGlobal},
		// Nothing sets a mode: the scripted global default decides.
		{ID: "dflt", Proto: "http", Auto: true, Via: mcpserver.ViaShell, ViaFrom: mcpserver.ViaFromDefault,
			Global: "on", From: mcpserver.ScopeGlobal, Instance: mcpserver.InstanceShared, InstanceFrom: mcpserver.ScopeGlobal},
		// The default is scripted, but its instance is agent: standalone, and why.
		{ID: "dagent", Proto: "http", Auto: true, Via: mcpserver.ViaDirect, ViaFrom: mcpserver.ViaFromDefaultAgent,
			Global: "on", From: mcpserver.ScopeGlobal, Instance: mcpserver.InstanceAgent, InstanceGlobal: mcpserver.InstanceAgent, InstanceFrom: mcpserver.ScopeGlobal},
	}
}

// The text listing every client gets: the columns, a mark per switch, the
// mode and the state each with the scope that decided it.
func TestServerTable_Plain(t *testing.T) {
	out := mcptable.ServerTable(tableStates()[:3], mcptable.PlainKey)
	lines := strings.Split(out, "\n")
	if want := "  server      proto  global   project  session  mode                   instance            → state"; lines[0] != want {
		t.Errorf("header:\n%q\n%q", lines[0], want)
	}
	for i, want := range []string{
		"playwright  stdio     ●        –        –     scripted (global)      shared (global)     on (global)",
		"figma       http      ○        ●        –     standalone (session)   agent (session)     on (project)",
		"shell       stdio     ●        –        ○     standalone (built-in)  session (built-in)  off (session)",
	} {
		if !strings.HasPrefix(lines[i+1], "  "+want) {
			t.Errorf("row %d:\n%q\nwant prefix\n%q", i, lines[i+1], "  "+want)
		}
	}
}

// A hotkey letter is bold and underlined inside its word, and the styling
// changes no text. (Without a terminal the renderer drops the styling.)
func TestServerHeader_HotKeys(t *testing.T) {
	cw := mcptable.TableWidths(tableStates())
	got := mcptable.ServerHeader(cw, hotKey)
	if stripANSI(got) != mcptable.ServerHeader(cw, mcptable.PlainKey) {
		t.Errorf("styling changed the text: %q", stripANSI(got))
	}
	for _, k := range []string{"g", "p", "s", "m", "i"} {
		if !strings.Contains(got, stHotKey.Render(k)) {
			t.Errorf("%s not marked: %q", k, got)
		}
	}
}

// Bare /mcp opens the table; g/p/s cycle that column of the selected row
// and m the mode at the mode scope, which M then g/p/s picks.
func TestMCPServersView_Keys(t *testing.T) {
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	m = nm.(tuiModel)
	m.openMCPServers()
	list := []any{}
	for _, st := range tableStates() {
		b, _ := json.Marshal(enginecmd.ServersProto([]harness.ServerState{st})[0])
		var o map[string]any
		_ = json.Unmarshal(b, &o)
		list = append(list, o)
	}
	m = m.feed(evMsg{"type": "server", "id": enginecmd.AllServers, "message": "mcp servers …", "servers": list})
	if m.serversPaging() == nil {
		t.Fatal("bare /mcp must open the table")
	}
	if strings.Contains(convoText(m), "mcp servers …") {
		t.Error("the table opened; the listing must not also land in the scrollback")
	}
	if h := stripANSI(m.serversPaging().hint(m.pg.cur)); !strings.Contains(h, "mode at global · instance at global") {
		t.Errorf("hint names the mode scope: %q", h)
	}
	if v := stripANSI(m.pg.view(140, 10)); !strings.Contains(v, "playwright  stdio     ●        –        –     scripted (global)") {
		t.Errorf("the rows keep their columns:\n%s", v)
	}
	sent := func(k string) string {
		t.Helper()
		buf.Reset()
		var cur tea.Model = m
		cur, _ = cur.Update(runesKey([]rune(k)))
		m = cur.(tuiModel)
		if buf.Len() == 0 {
			return ""
		}
		var got map[string]string
		_ = json.Unmarshal(buf.Bytes(), &got)
		return got["action"]
	}
	for _, c := range []struct{ key, want string }{
		{"g", "mcp off playwright --global"},
		{"p", "mcp on playwright --project"},
		{"s", "mcp on playwright --session"},
		{"m", "mcp mode playwright standalone --global"},
		{"i", "mcp instance playwright session --global"},
		{"j", ""},
		{"i", "mcp instance figma unset --session"},
		{"p", "mcp off figma --project"},
		{"m", "mcp mode figma unset --session"},
		{"M", ""},
		{"g", ""},
		{"m", "mcp mode figma scripted --global"},
		{"i", "mcp instance figma session --global"},
		{"j", ""},
		{"i", ""}, // the shell: built in, fixed
	} {
		if got := sent(c.key); got != c.want {
			t.Errorf("%s: sent %q, want %q", c.key, got, c.want)
		}
	}
	if h := stripANSI(m.serversPaging().hint(m.pg.cur)); !strings.Contains(h, "instance at global") {
		t.Errorf("after M g: %q", h)
	}
}

// openedTable is the /mcp table on tableStates, and a sender of one key that
// returns the command it wrote.
func openedTable(t *testing.T) (*tuiModel, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	m = nm.(tuiModel)
	m.openMCPServers()
	list := []any{}
	for _, st := range tableStates() {
		b, _ := json.Marshal(enginecmd.ServersProto([]harness.ServerState{st})[0])
		var o map[string]any
		_ = json.Unmarshal(b, &o)
		list = append(list, o)
	}
	m = m.feed(evMsg{"type": "server", "id": enginecmd.AllServers, "message": "mcp servers …", "servers": list})
	if m.serversPaging() == nil {
		t.Fatal("bare /mcp must open the table")
	}
	return &m, &buf
}

// pressKey sends a key to the table and returns the command it wrote.
func pressKey(m *tuiModel, buf *bytes.Buffer, k string) string {
	buf.Reset()
	var cur tea.Model = *m
	cur, _ = cur.Update(runesKey([]rune(k)))
	*m = cur.(tuiModel)
	var got map[string]string
	_ = json.Unmarshal(buf.Bytes(), &got)
	return got["action"]
}

// m and i write where the row's value is decided (global when nothing sets
// it), the hint says so per row, and a narrower value that still decides is
// named when a write at a broader scope cannot change what the row does.
func TestMCPServersView_AutoScope(t *testing.T) {
	m, buf := openedTable(t)
	at := func(cur int) string { return stripANSI(m.serversPaging().hint(cur)) }
	for cur, want := range map[int]string{0: "mode at global · instance at global", 1: "mode at session · instance at session",
		3: "mode at project · instance at global", 4: "mode at global · instance at global"} {
		if h := at(cur); !strings.Contains(h, want) {
			t.Errorf("row %d hint %q lacks %q", cur, h, want)
		}
	}
	for _, c := range []struct {
		row        int
		key, want  string
		flashWords string
	}{
		{3, "m", "mcp mode acme unset --project", ""},      // the project decides: standalone there cycles to unset
		{3, "i", "mcp instance acme agent --global", ""},   // set at global
		{4, "m", "mcp mode dflt standalone --global", ""},  // the scripted default reads as global scripted: next is standalone, stored explicitly
		{4, "i", "mcp instance dflt session --global", ""}, // nothing set: global
	} {
		m.pg.cur = c.row
		if got := pressKey(m, buf, c.key); got != c.want {
			t.Errorf("row %d %s: sent %q, want %q", c.row, c.key, got, c.want)
		}
		if c.flashWords != "" && !strings.Contains(m.flashText, c.flashWords) {
			t.Errorf("row %d %s: flash %q lacks %q", c.row, c.key, m.flashText, c.flashWords)
		}
	}

	// The default-agent row: m is not sent, and says why; i still is.
	m.pg.cur = 5
	if h := at(5); !strings.Contains(h, "mode at global · instance at global") {
		t.Errorf("default-agent hint: %q", h)
	}
	if got := pressKey(m, buf, "m"); got != "" || !strings.Contains(m.flashText, "press i to change the instance first") {
		t.Errorf("default-agent m: sent %q, flash %q", got, m.flashText)
	}
	if got := pressKey(m, buf, "i"); got != "mcp instance dagent unset --global" && got != "mcp instance dagent shared --global" {
		t.Errorf("default-agent i: %q", got)
	}
	// Global unset follows the default: standalone at global cycles to unset.
	m.pg.cur = 0
	pressKey(m, buf, "M")
	pressKey(m, buf, "g")
	if got := pressKey(m, buf, "m"); got != "mcp mode playwright standalone --global" {
		t.Errorf("global scripted: %q", got)
	}
	pressKey(m, buf, "M") // back to the row's own scope for the checks below
	pressKey(m, buf, "s")

	// An explicit pick is sticky across rows, and a session override that
	// still decides is named.
	m.pg.cur = 1 // figma: session decides its mode and its instance
	pressKey(m, buf, "M")
	pressKey(m, buf, "p")
	m.pg.cur = 3
	if got := pressKey(m, buf, "m"); got != "mcp mode acme unset --project" {
		t.Errorf("sticky project: %q", got)
	}
	m.pg.cur = 1
	if got := pressKey(m, buf, "m"); got != "mcp mode figma scripted --project" {
		t.Errorf("sticky project on figma: %q", got)
	}
	if !strings.Contains(m.flashText, "the session's mode (direct) still decides") || !strings.Contains(m.flashText, "M s then m") {
		t.Errorf("override flash: %q", m.flashText)
	}
	pressKey(m, buf, "M")
	pressKey(m, buf, "g")
	if got := pressKey(m, buf, "i"); got != "mcp instance figma session --global" {
		t.Errorf("sticky global: %q", got)
	}
	if !strings.Contains(m.flashText, "the session's instance (agent) still decides") {
		t.Errorf("instance override flash: %q", m.flashText)
	}
	// At the deciding scope there is nothing to say.
	pressKey(m, buf, "M")
	pressKey(m, buf, "s")
	if pressKey(m, buf, "m"); strings.Contains(m.flashText, "still decides") {
		t.Errorf("session write flashed an override: %q", m.flashText)
	}
	// A project value decides over global: acme at global is overridden.
	m.pg.cur = 3
	pressKey(m, buf, "M")
	pressKey(m, buf, "g")
	if pressKey(m, buf, "m"); !strings.Contains(m.flashText, "the project's mode (direct) still decides") {
		t.Errorf("project override flash: %q", m.flashText)
	}
}

// The palette completes each new form position by position.
func TestPalette_MCPScopeCompletion(t *testing.T) {
	m, _ := skillModel(t, 0)
	m.engineCmds = engineCmdsFromEvent(evMsg{"items": []any{map[string]any{"name": "mcp",
		"choices": []any{map[string]any{"value": "on"}, map[string]any{"value": "mode"}}}}})
	m.noteServers(evMsg{"servers": []any{map[string]any{"id": "github"}}})
	for in, want := range map[string]string{
		"/mcp on github --p":         "on github --project",
		"/mcp mode github scr":       "mode github scripted",
		"/mcp mode github scripted ": "mode github scripted --global",
		"/mcp unset github ":         "unset github --project",
		"/mcp instance github ag":    "instance github agent",
		"/mcp add play":              "add playwright",
	} {
		mm := typeStr(m, in)
		_, l, ok := mm.paletteArgs()
		if !ok || len(l.choices) == 0 || l.choices[0].value != want {
			t.Errorf("%q: %+v, want %q", in, l, want)
		}
	}
}

// A server's detail says what it is and what it says about itself, whether
// it is on and which switch decided, in words, and how to list its tools.
func TestServerBody_InWords(t *testing.T) {
	st := harness.ServerState{ID: "poly-lsp", Auto: false, Global: "off", From: mcpserver.ScopeGlobal,
		Description: "semantic code navigation and edits (poly-lsp-mcp)"}
	b := serverBody(st, "stopped")
	for _, want := range []string{"semantic code navigation and edits (poly-lsp-mcp)",
		"off: switched off for every project, nothing set for this project or session — g every project · p this project · s this session", "stopped"} {
		if !strings.Contains(b, want) {
			t.Errorf("lacks %q:\n%s", want, b)
		}
	}
	st = harness.ServerState{ID: "vay", Auto: true, Running: true, Global: "off", Session: "on", From: mcpserver.ScopeSession,
		Via: mcpserver.ViaShell, ViaFrom: mcpserver.ScopeProject, Tools: 112, Standalone: 38000,
		Title: "Vay Platform", Version: "2.3.1", Instructions: "Use vay to query orders.\nPrefer batch calls."}
	b = serverBody(st, "")
	for _, want := range []string{"Vay Platform", "version 2.3.1", "it says: Use vay to query orders.\n  Prefer batch calls.",
		"on: switched on for this session", "mode: scripted: its tools are called inside the shell's eval as vay.<tool>(…)",
		"(set for this project) — m changes it", "112 tools inside the shell's eval, 0 tokens in every request (~38.0k standalone) — t lists them, type to filter"} {
		if !strings.Contains(b, want) {
			t.Errorf("lacks %q:\n%s", want, b)
		}
	}
}

// m at global never lands on unset: with a standalone default that step
// changes nothing and the row looks refused.
func TestNextViaGlobalSkipsUnset(t *testing.T) {
	for _, c := range []struct{ cur, scope, want string }{
		{mcpserver.ViaDirect, mcpserver.ScopeGlobal, mcpserver.ViaShell},
		{mcpserver.ViaShell, mcpserver.ScopeGlobal, mcpserver.ViaDirect},
		{"", mcpserver.ScopeGlobal, mcpserver.ViaShell},
		{mcpserver.ViaDirect, mcpserver.ScopeProject, "unset"},
		{mcpserver.ViaDirect, mcpserver.ScopeSession, "unset"},
	} {
		if got := nextVia(c.cur, c.scope); got != c.want {
			t.Errorf("nextVia(%q,%q)=%q want %q", c.cur, c.scope, got, c.want)
		}
	}
}

// A mode or instance no scope sets reads "default", not "global": the
// global switch may be off while nothing is stored at global.
func TestCells_DefaultIsNotGlobal(t *testing.T) {
	st := harness.ServerState{ID: "vay", Via: mcpserver.ViaDirect, ViaFrom: mcpserver.ScopeGlobal,
		Instance: mcpserver.InstanceShared, InstanceFrom: mcpserver.ScopeGlobal}
	if got := mcptable.ViaCell(st); got != "standalone (default)" {
		t.Errorf("mode %q", got)
	}
	if got := mcptable.InstanceCell(st); got != "shared (default)" {
		t.Errorf("instance %q", got)
	}
	st.ViaGlobal, st.InstanceGlobal = mcpserver.ViaDirect, mcpserver.InstanceShared
	if got := mcptable.ViaCell(st); got != "standalone (global)" {
		t.Errorf("mode %q", got)
	}
	if got := mcptable.InstanceCell(st); got != "shared (global)" {
		t.Errorf("instance %q", got)
	}
}

// The engine's reply to a command the panel sent shows in the flash (the
// transcript line is behind the panel); a reply nobody there asked for does not.
func TestMCPServersView_ReplyFlash(t *testing.T) {
	m, buf := openedTable(t)
	m.pg.cur = 0
	pressKey(m, buf, "m")
	*m = m.feed(evMsg{"type": "control", "id": "slash", "message": "playwright: mode unchanged (standalone, default)\nmore"})
	if !strings.HasPrefix(m.flashText, "playwright: mode unchanged (standalone, default)") || !strings.Contains(m.flashText, "more in the transcript") {
		t.Errorf("flash %q", m.flashText)
	}
	m.flashText = ""
	*m = m.feed(evMsg{"type": "control", "id": "slash", "message": "mcp mode: some error"})
	if m.flashText != "" {
		t.Errorf("an unasked reply flashed: %q", m.flashText)
	}
	pressKey(m, buf, "m")
	*m = m.feed(evMsg{"type": "control", "id": "slash", "message": "mcp mode: playwright has instance agent"})
	if m.flashText != "mcp mode: playwright has instance agent" {
		t.Errorf("error flash %q", m.flashText)
	}
}

// In a lean session the mode column reads scripted (mcpx) or direct
// (+mcpx); legacy is unchanged.
func TestMCPServersView_LeanCell(t *testing.T) {
	st := harness.ServerState{ID: "vay", Proto: "https", ViaFrom: mcpserver.ScopeGlobal, Lean: true, LeanMode: mcpserver.LeanScripted}
	if got := mcptable.ViaCell(st); got != "scripted (mcpx)" {
		t.Errorf("lean cell %q", got)
	}
	st.LeanMode = mcpserver.LeanDirect
	if got := mcptable.ViaCell(st); got != "direct (+mcpx)" {
		t.Errorf("lean direct cell %q", got)
	}
	legacy := st
	legacy.Lean, legacy.LeanMode, legacy.Via, legacy.ViaGlobal = false, "", mcpserver.ViaShell, mcpserver.ViaShell
	if got := mcptable.ViaCell(legacy); got != "scripted (global)" {
		t.Errorf("legacy cell %q", got)
	}
}

// leanTable is the /mcp table on lean rows.
func leanTable(t *testing.T, states []harness.ServerState) (*tuiModel, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	m = nm.(tuiModel)
	m.openMCPServers()
	list := []any{}
	for _, st := range states {
		b, _ := json.Marshal(enginecmd.ServersProto([]harness.ServerState{st})[0])
		var o map[string]any
		_ = json.Unmarshal(b, &o)
		list = append(list, o)
	}
	m = m.feed(evMsg{"type": "server", "id": enginecmd.AllServers, "message": "mcp servers …", "servers": list})
	return &m, &buf
}

// In lean, m cycles scripted ↔ direct where the mode is decided and the
// flash says what that does; i cycles only the instances valid for the
// scope that switched the server on (D3); the detail says what m does.
func TestMCPServersView_LeanKeys(t *testing.T) {
	scripted := harness.ServerState{ID: "vay", Proto: "https", Auto: true, Lean: true, LeanMode: mcpserver.LeanScripted,
		ViaFrom: mcpserver.ViaFromDefault, From: mcpserver.ScopeGlobal, Global: "on", Instance: mcpserver.InstanceShared, InstanceFrom: mcpserver.ScopeGlobal}
	direct := scripted
	direct.ID, direct.LeanMode, direct.ViaFrom, direct.ViaSession = "wex", mcpserver.LeanDirect, mcpserver.ScopeSession, mcpserver.ViaDirect
	direct.From, direct.Session, direct.Global = mcpserver.ScopeProject, "", "off"
	direct.Project, direct.Instance, direct.InstanceFrom = "on", mcpserver.InstanceSession, mcpserver.ViaFromDefault
	m, buf := leanTable(t, []harness.ServerState{scripted, direct})
	m.pg.cur = 0
	if got := pressKey(m, buf, "m"); got != "mcp mode vay direct --global" {
		t.Errorf("m on scripted: %q", got)
	}
	if !strings.Contains(m.flashText, "join the model's list next turn; prompt cache resets") {
		t.Errorf("flash %q", m.flashText)
	}
	if got := pressKey(m, buf, "i"); got != "mcp instance vay session --global" {
		t.Errorf("i on at global: %q", got)
	}
	m.pg.cur = 1
	if got := pressKey(m, buf, "m"); got != "mcp mode wex scripted --session" {
		t.Errorf("m on direct: %q", got)
	}
	if !strings.Contains(m.flashText, "leave the model's list next turn; prompt cache resets") {
		t.Errorf("flash %q", m.flashText)
	}
	// On at project: session, agent; never shared.
	for cur, want := range map[string]string{"": mcpserver.InstanceSession, mcpserver.InstanceSession: mcpserver.InstanceAgent,
		mcpserver.InstanceAgent: mcpserver.InstanceSession, mcpserver.InstanceShared: mcpserver.InstanceSession} {
		if got := nextLeanInstance(cur, mcpserver.ScopeGlobal, mcpserver.ScopeProject); got != want {
			t.Errorf("on at project, %q at global: %q, want %q", cur, got, want)
		}
	}
	if got := nextLeanInstance(mcpserver.InstanceAgent, mcpserver.ScopeSession, mcpserver.ScopeSession); got != "unset" {
		t.Errorf("agent at session: %q", got)
	}
	if got := nextLeanInstance(mcpserver.InstanceAgent, mcpserver.ScopeGlobal, mcpserver.ScopeGlobal); got != mcpserver.InstanceShared {
		t.Errorf("agent on at global: %q", got)
	}
	if b := serverBody(direct, ""); !strings.Contains(b, "mode: direct: its tools are in the model's tool list") || !strings.Contains(b, "prompt cache resets") {
		t.Errorf("detail:\n%s", b)
	}
}
