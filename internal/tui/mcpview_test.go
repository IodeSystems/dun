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
	d, sc := mcpserver.LeanDirect, mcpserver.LeanScripted
	return []harness.ServerState{
		{ID: "playwright", Proto: "stdio", Auto: true, Via: mcpserver.ViaDirect, LeanMode: sc, ViaFrom: mcpserver.ScopeGlobal, ViaGlobal: mcpserver.ViaScripted,
			Global: "on", From: mcpserver.ScopeGlobal, Instance: mcpserver.InstanceShared, InstanceFrom: mcpserver.ScopeGlobal, InstanceGlobal: mcpserver.InstanceShared},
		{ID: "figma", Proto: "http", Auto: true, Running: true, Tools: 3, Via: mcpserver.ViaDirect, LeanMode: d, ViaFrom: mcpserver.ScopeSession,
			ViaSession: mcpserver.ViaDirect, Global: "off", Project: "on", From: mcpserver.ScopeProject,
			Instance: mcpserver.InstanceAgent, InstanceSession: mcpserver.InstanceAgent, InstanceFrom: mcpserver.ScopeSession},
		{ID: mcpserver.ServerDocs, Proto: "stdio", Global: "on", Session: "off", From: mcpserver.ScopeSession, Instance: mcpserver.InstanceShared},
		// Mode set at global and overridden by the project; instance set at global.
		{ID: "acme", Proto: "http", Auto: true, Via: mcpserver.ViaDirect, LeanMode: d, ViaFrom: mcpserver.ScopeProject, ViaGlobal: mcpserver.ViaScripted, ViaProject: mcpserver.ViaDirect,
			Global: "on", From: mcpserver.ScopeGlobal, Instance: mcpserver.InstanceSession, InstanceGlobal: mcpserver.InstanceSession, InstanceFrom: mcpserver.ScopeGlobal},
		// Nothing sets a mode: scripted.
		{ID: "dflt", Proto: "http", Auto: true, Via: mcpserver.ViaDirect, LeanMode: sc, ViaFrom: mcpserver.ViaFromDefault,
			Global: "on", From: mcpserver.ScopeGlobal, Instance: mcpserver.InstanceShared, InstanceFrom: mcpserver.ScopeGlobal},
	}
}

// The text listing every client gets: the columns, a mark per switch, the
// mode and the state each with the scope that decided it.
func TestServerTable_Plain(t *testing.T) {
	out := mcptable.ServerTable(tableStates()[:3], mcptable.PlainKey)
	lines := strings.Split(out, "\n")
	if want := "  server      proto  global   project  session  mode             instance           → state"; lines[0] != want {
		t.Errorf("header:\n%q\n%q", lines[0], want)
	}
	for i, want := range []string{
		"playwright  stdio     ●        –        –     scripted (mcpx)  shared (global)    on (global)",
		"figma       http      ○        ●        –     direct (+mcpx)   agent (session)    on (project)",
		"raglit      stdio     ●        –        ○     scripted (mcpx)  shared (built-in)  off (session)",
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
	if v := stripANSI(m.pg.view(140, 10)); !strings.Contains(v, "playwright  stdio     ●        –        –     scripted (mcpx)") {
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
		{"m", "mcp mode playwright direct --global"},
		{"i", "mcp instance playwright session --global"},
		{"j", ""},
		{"i", "mcp instance figma unset --session"},
		{"p", "mcp off figma --project"},
		{"m", "mcp mode figma scripted --session"},
		{"M", ""},
		{"g", ""},
		{"m", "mcp mode figma scripted --global"},
		{"i", "mcp instance figma session --global"},
		{"j", ""},
		{"i", ""}, // raglit: built in, fixed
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
		{3, "m", "mcp mode acme scripted --project", ""},   // the project decides: direct there toggles to scripted
		{3, "i", "mcp instance acme agent --global", ""},   // set at global
		{4, "m", "mcp mode dflt direct --global", ""},      // unset reads as global scripted: next is direct, stored explicitly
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

	// Global scripted cycles to direct.
	m.pg.cur = 0
	pressKey(m, buf, "M")
	pressKey(m, buf, "g")
	if got := pressKey(m, buf, "m"); got != "mcp mode playwright direct --global" {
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
	if got := pressKey(m, buf, "m"); got != "mcp mode acme scripted --project" {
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
		Via: mcpserver.ViaDirect, LeanMode: mcpserver.LeanScripted, ViaFrom: mcpserver.ScopeProject, Tools: 112,
		Title: "Vay Platform", Version: "2.3.1", Instructions: "Use vay to query orders.\nPrefer batch calls."}
	b = serverBody(st, "")
	for _, want := range []string{"Vay Platform", "version 2.3.1", "it says: Use vay to query orders.\n  Prefer batch calls.",
		"on: switched on for this session", "mode: scripted: bash reaches its tools through mcpx (dunctl mcp vay)",
		"112 tools — t lists them, type to filter"} {
		if !strings.Contains(b, want) {
			t.Errorf("lacks %q:\n%s", want, b)
		}
	}
	// With a cost known, the detail says what is really sent, by mode.
	st.Tools, st.Cost, st.DirectCost = 15, 25, 6800
	if b = serverBody(st, ""); !strings.Contains(b, "15 tools · scripted: ~25 tokens per request (direct would add ~6.8k) — t lists them, type to filter") {
		t.Errorf("scripted detail:\n%s", b)
	}
	st.LeanMode, st.Cost = mcpserver.LeanDirect, 6800
	if b = serverBody(st, ""); !strings.Contains(b, "15 tools · direct: ~6.8k tokens in every request — t lists them, type to filter") ||
		strings.Contains(b, "scripted: ~") {
		t.Errorf("direct detail:\n%s", b)
	}
}

// m at global never lands on unset: with a standalone default that step
// An instance no scope sets reads "default", not "global": the global
// switch may be off while nothing is stored at global.
func TestCells_DefaultIsNotGlobal(t *testing.T) {
	st := harness.ServerState{ID: "vay", Via: mcpserver.ViaDirect, ViaFrom: mcpserver.ScopeGlobal,
		Instance: mcpserver.InstanceShared, InstanceFrom: mcpserver.ScopeGlobal}
	if got := mcptable.InstanceCell(st); got != "shared (default)" {
		t.Errorf("instance %q", got)
	}
	st.InstanceGlobal = mcpserver.InstanceShared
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
	if !strings.HasPrefix(m.flashText, "mcp mode: playwright has instance agent") {
		t.Errorf("error flash %q", m.flashText)
	}
}

// The mode column reads scripted (mcpx) or direct (+mcpx).
func TestMCPServersView_LeanCell(t *testing.T) {
	st := harness.ServerState{ID: "vay", Proto: "https", ViaFrom: mcpserver.ScopeGlobal, Lean: true, LeanMode: mcpserver.LeanScripted}
	if got := mcptable.ViaCell(st); got != "scripted (mcpx)" {
		t.Errorf("lean cell %q", got)
	}
	st.LeanMode = mcpserver.LeanDirect
	if got := mcptable.ViaCell(st); got != "direct (+mcpx)" {
		t.Errorf("lean direct cell %q", got)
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

// The mode control states its cost: in a lean session, both the detail line
// under the row and the m key's flash say that changing mode changes the
// model's tool list AND resets the prompt cache — each half asserted on its
// own, in both directions. A built-in server has no mode control, so neither
// sentence is shown for it at all.
func TestLeanTUIModeControlStatesCost(t *testing.T) {
	// The detail line: both halves, in both directions.
	for _, st := range []harness.ServerState{
		{ID: "vay", Proto: "https", Lean: true, Auto: true, Running: true, LeanMode: mcpserver.LeanScripted},
		{ID: "vay", Proto: "https", Lean: true, Auto: true, Running: true, LeanMode: mcpserver.LeanDirect},
	} {
		b := serverBody(st, "")
		if !strings.Contains(b, "mode: ") {
			t.Errorf("%s: detail has no mode line:\n%s", st.LeanMode, b)
			continue
		}
		have, change := "the model's tool list has none of them", "join the list next turn"
		if st.LeanMode == mcpserver.LeanDirect {
			have, change = "its tools are in the model's tool list", "leave the list next turn"
		}
		for _, w := range []string{have, change, "prompt cache resets"} {
			if !strings.Contains(b, w) {
				t.Errorf("%s detail lacks %q:\n%s", st.LeanMode, w, b)
			}
		}
	}

	// The flash when m is pressed: both halves for the direction it switches
	// to, and the command matches that direction.
	scripted := harness.ServerState{ID: "vay", Proto: "https", Auto: true, Lean: true, LeanMode: mcpserver.LeanScripted,
		ViaFrom: mcpserver.ViaFromDefault, From: mcpserver.ScopeGlobal, Global: "on"}
	direct := scripted
	direct.ID, direct.LeanMode = "wex", mcpserver.LeanDirect
	builtin := harness.ServerState{ID: harness.BuiltinPrefix + "poly-lsp", Auto: true, Running: true, From: mcpserver.ScopeGlobal}
	m, buf := leanTable(t, []harness.ServerState{scripted, direct, builtin})

	m.pg.cur = 0
	if got := pressKey(m, buf, "m"); got != "mcp mode vay direct --global" {
		t.Errorf("scripted row sent %q", got)
	}
	for _, w := range []string{"join the model's list next turn", "prompt cache resets"} {
		if !strings.Contains(m.flashText, w) {
			t.Errorf("scripted→direct flash lacks %q: %q", w, m.flashText)
		}
	}
	m.pg.cur = 1
	if got := pressKey(m, buf, "m"); got != "mcp mode wex scripted --global" {
		t.Errorf("direct row sent %q", got)
	}
	for _, w := range []string{"leave the model's list next turn", "prompt cache resets"} {
		if !strings.Contains(m.flashText, w) {
			t.Errorf("direct→scripted flash lacks %q: %q", w, m.flashText)
		}
	}

	// Absence: a built-in has no mode control — m flashes that it has no
	// mode and writes no command, and the detail states no cost.
	m.pg.cur = 2
	if got := pressKey(m, buf, "m"); got != "" {
		t.Errorf("built-in row sent a command: %q", got)
	}
	if !strings.Contains(m.flashText, "they have no mode") {
		t.Errorf("built-in flash: %q", m.flashText)
	}
	if b := serverBody(builtin, ""); strings.Contains(b, "mode:") || strings.Contains(b, "prompt cache") {
		t.Errorf("built-in detail states a mode cost:\n%s", b)
	}
}
