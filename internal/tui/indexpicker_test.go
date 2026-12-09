package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Bare /rag attach opens every index, searchable; ctrl+g attaches the
// row under the filter for every project (USER 2026-10-27).
func TestIndexPicker_RaglitAttach(t *testing.T) {
	v := newVtui(140, 30)
	v.event(map[string]any{"type": "session", "id": "s1", "resumed": float64(0)})
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	rec := &recWC{}
	v.m.proc = &dunProc{stdin: rec}
	v.m = typeStr(v.m, "/rag attach")
	v.m = key(v.m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(rec.String(), `"indexes"`) || v.m.switchesWant != "indexes" {
		t.Fatalf("not asked: %s", rec.String())
	}
	v.event(map[string]any{"type": "switches", "kind": "indexes", "slash": "rag", "items": []any{
		map[string]any{"name": "aw4:aw4-main", "description": "/src/aw4", "source": "2304 docs"},
		map[string]any{"name": ":code", "source": "0 docs · global", "on": true, "from": "session", "session": "on"},
	}, "status": []any{"this workspace is not indexed"}})
	got := v.view()
	for _, want := range []string{"/rag · 1 of 2 on", "this workspace is not indexed", "2 indexes", "○ aw4:aw4-main", "● :code"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "tok") {
		t.Errorf("a token cost on indexes:\n%s", got)
	}
	v.m = typeStr(v.m, "aw4")
	rec.Reset()
	v.m = key(v.m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if !strings.Contains(rec.String(), "indexes on aw4:aw4-main --global") {
		t.Errorf("sent %s", rec.String())
	}
}

// Bare /file is the paths table (USER 2026-10-28): each path, its scopes,
// and read or write and indexed in its row.
func TestFilePicker_BareFileOpensTheTable(t *testing.T) {
	v := newVtui(140, 30)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	rec := &recWC{}
	v.m.proc = &dunProc{stdin: rec}
	v.m = typeStr(v.m, "/file")
	v.m = key(v.m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(rec.String(), `"paths"`) || v.m.switchesWant != "paths" {
		t.Fatalf("not asked: %s", rec.String())
	}
	v.event(map[string]any{"type": "switches", "kind": "paths", "slash": "file", "items": []any{
		map[string]any{"name": "/home/me/notes", "source": "read · indexed (p:file-notes-a1b2c3)", "on": true, "from": "global", "global": "on"},
	}})
	got := v.view()
	for _, want := range []string{"/file · 1 of 1 on", "1 paths", "● /home/me/notes", "read · indexed"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
}

// openFileTable opens /file with two paths and returns the view, the list
// and what the TUI sends.
func openFileTable(t *testing.T) (*vtui, *switchListView, *recWC) {
	t.Helper()
	v := newVtui(160, 30)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	rec := &recWC{}
	v.m.proc = &dunProc{stdin: rec}
	v.m = typeStr(v.m, "/file")
	v.m = key(v.m, tea.KeyPressMsg{Code: tea.KeyEnter})
	v.event(map[string]any{"type": "switches", "kind": "paths", "slash": "file", "items": []any{
		map[string]any{"name": "/home/me/notes", "source": "read · indexed", "on": true, "from": "global", "global": "on"},
		map[string]any{"name": "/srv/jobs", "source": "read and write", "on": true, "from": "project", "project": "on"},
	}})
	sw := v.m.switchesPaging()
	if sw == nil {
		t.Fatal("no /file table")
	}
	return v, sw, rec
}

// In /file, typing filters as in the other lists (Carl 2026-12-09,
// reversing USER 2026-11-06): every letter is the filter's, j k q too.
func TestFilePicker_TypingFilters(t *testing.T) {
	v, sw, rec := openFileTable(t)
	if got := v.view(); !strings.Contains(got, "type to filter") || !strings.Contains(got, "ctrl+r read only") {
		t.Errorf("hint:\n%s", got)
	}
	rec.Reset()
	v.m = typeStr(v.m, "jobs")
	if sw.query != "jobs" || rec.Len() != 0 || !v.m.paging {
		t.Fatalf("query %q, sent %s, paging %v", sw.query, rec.String(), v.m.paging)
	}
	got := v.view()
	if !strings.Contains(got, "/srv/jobs") || strings.Contains(got, "/home/me/notes") {
		t.Errorf("filter jobs:\n%s", got)
	}
	v.m = typeStr(v.m, "q")
	if sw.query != "jobsq" || !v.m.paging {
		t.Errorf("q closed or was not typed: %q", sw.query)
	}
	v.m = key(v.m, kEsc)
	if sw.query != "" || !v.m.paging {
		t.Errorf("esc: query %q, paging %v", sw.query, v.m.paging)
	}
	// A typed path filters too; ~ is the home, whatever it is.
	v.m = typeStr(v.m, "~/notes")
	if got := v.view(); !strings.Contains(got, "/home/me/notes") || strings.Contains(got, "/srv/jobs") {
		t.Errorf("filter ~/notes:\n%s", got)
	}
}

// ctrl+g/p/s cycle the row's scopes; ctrl+r and ctrl+w set it read only or
// read and write where it is decided.
func TestFilePicker_CtrlToggles(t *testing.T) {
	v, sw, rec := openFileTable(t)
	for _, c := range []struct {
		key  rune
		want string
	}{
		{'g', "off /home/me/notes --global"},
		{'p', "on /home/me/notes --project"},
		{'s', "on /home/me/notes --session"},
		{'w', "mode /home/me/notes write --global"},
		{'r', "mode /home/me/notes read --global"},
	} {
		rec.Reset()
		v.m = key(v.m, tea.KeyPressMsg{Code: c.key, Mod: tea.ModCtrl})
		if s := rec.String(); !strings.Contains(s, c.want) {
			t.Errorf("ctrl+%c sent %s, want %q", c.key, s, c.want)
		}
		if sw.query != "" {
			t.Errorf("ctrl+%c typed %q", c.key, sw.query)
		}
	}
	// On the filtered row.
	v.m = typeStr(v.m, "jobs")
	rec.Reset()
	v.m = key(v.m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if s := rec.String(); !strings.Contains(s, "mode /srv/jobs read --project") {
		t.Errorf("ctrl+r filtered sent %s", s)
	}
}

// Enter on a row opens its picker: scope × mode, and on/off. It opens on
// what decides the row; enter sends only the change, at the scope picked;
// esc sends nothing.
func TestFilePicker_EnterOpensPicker(t *testing.T) {
	v, sw, rec := openFileTable(t)
	rec.Reset()
	v.m = key(v.m, kEnter)
	if sw.pick == nil || sw.pick.name != "/home/me/notes" || rec.Len() != 0 {
		t.Fatalf("pick %+v, sent %s", sw.pick, rec.String())
	}
	got := v.view()
	for _, want := range []string{"[global]", "[read only]", "[on]", "esc cancel", "enter apply", "←/→ value"} {
		if !strings.Contains(got, want) {
			t.Errorf("picker lacks %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "esc cancel") > strings.Index(got, "enter apply") {
		t.Errorf("apply is not on the right:\n%s", got)
	}
	// Letters do not filter while it is open; esc drops it, sending nothing.
	v.m = typeStr(v.m, "x")
	v.m = key(v.m, kRight)
	v.m = key(v.m, kEsc)
	if sw.pick != nil || sw.query != "" || rec.Len() != 0 || !v.m.paging {
		t.Fatalf("esc: pick %+v, query %q, sent %s", sw.pick, sw.query, rec.String())
	}
	// global → session (right wraps), read and write, off: both at the session.
	v.m = key(v.m, kEnter)
	v.m = key(v.m, kRight)
	v.m = key(v.m, kDown)
	v.m = key(v.m, kRight)
	v.m = key(v.m, kDown)
	v.m = key(v.m, tea.KeyPressMsg{Code: ' ', Text: " "})
	if got := v.view(); !strings.Contains(got, "[session]") || !strings.Contains(got, "[read and write]") || !strings.Contains(got, "[off]") {
		t.Errorf("picked:\n%s", got)
	}
	v.m = key(v.m, kEnter)
	s := rec.String()
	for _, want := range []string{"paths off /home/me/notes --session", "mode /home/me/notes write --session"} {
		if !strings.Contains(s, want) {
			t.Errorf("apply sent %s, want %q", s, want)
		}
	}
	if sw.pick != nil {
		t.Error("the picker stayed open")
	}
	// Only the mode changed, at its own scope: the switch is not sent.
	rec.Reset()
	v.m = key(v.m, kEnter)
	v.m = key(v.m, kDown)
	v.m = key(v.m, kLeft)
	v.m = key(v.m, kEnter)
	if s := rec.String(); !strings.Contains(s, "mode /home/me/notes write --global") || strings.Contains(s, " on /home") {
		t.Errorf("mode only sent %s", s)
	}
}

// A filter that starts with / or ~ is a path: space is part of it, and
// enter adds it for the session.
func TestFilePicker_AddTypedPath(t *testing.T) {
	v, sw, rec := openFileTable(t)
	rec.Reset()
	v.m = typeStr(v.m, "~/src/gprsw")
	if sw.query != "~/src/gprsw" || rec.Len() != 0 {
		t.Fatalf("typed a path: query %q, sent %s", sw.query, rec.String())
	}
	if got := v.view(); !strings.Contains(got, "enter adds it") {
		t.Errorf("hint:\n%s", got)
	}
	v.m = key(v.m, kEnter)
	if s := rec.String(); !strings.Contains(s, "add ~/src/gprsw --session") || sw.pick != nil || sw.query != "" {
		t.Errorf("enter sent %s, pick %+v, query %q", s, sw.pick, sw.query)
	}
	rec.Reset()
	v.m = typeStr(v.m, "/tmp/a b")
	v.m = key(v.m, kEnter)
	if s := rec.String(); !strings.Contains(s, "add /tmp/a b --session") {
		t.Errorf("a path with a space: sent %s", s)
	}
	// Space outside a path is the session's switch, as in the other lists.
	rec.Reset()
	v.m = key(v.m, tea.KeyPressMsg{Code: ' ', Text: " "})
	if s := rec.String(); !strings.Contains(s, "off /home/me/notes --session") || sw.query != "" {
		t.Errorf("space sent %s, query %q", s, sw.query)
	}
}

// Bare /lsp is the languages table (USER 2026-10-28): each language's
// server on or off; ctrl+g switches the row under the filter for every
// project (on → off → unset).
func TestLSPPicker_BareLSPOpensTheTable(t *testing.T) {
	v := newVtui(140, 30)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	rec := &recWC{}
	v.m.proc = &dunProc{stdin: rec}
	v.m = typeStr(v.m, "/lsp")
	v.m = key(v.m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(rec.String(), `"lsp"`) || v.m.switchesWant != "lsp" {
		t.Fatalf("not asked: %s", rec.String())
	}
	v.event(map[string]any{"type": "switches", "kind": "lsp", "slash": "lsp", "items": []any{
		map[string]any{"name": "go", "description": "gopls · found · .go", "source": "builtin", "on": true},
		map[string]any{"name": "java", "description": "jdtls · found · .java", "source": "user · off by default"},
	}})
	got := v.view()
	for _, want := range []string{"/lsp · 1 of 2 on", "2 languages", "● go", "○ java", "gopls · found"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	v.m = typeStr(v.m, "go")
	rec.Reset()
	v.m = key(v.m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if !strings.Contains(rec.String(), "lsp on go --global") {
		t.Errorf("sent %s", rec.String())
	}
}

// /rules is a tree: an import sits under the file that imports it, one
// indent a level; a file with imports shows its cost with them; the pane
// under the list says where the rules are looked for (USER 2026-11-06).
func TestRulesPicker_TreeAndSearchPane(t *testing.T) {
	v := newVtui(160, 40)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	rec := &recWC{}
	v.m.proc = &dunProc{stdin: rec}
	v.m = typeStr(v.m, "/rules")
	v.m = key(v.m, tea.KeyPressMsg{Code: tea.KeyEnter})
	v.event(map[string]any{"type": "switches", "kind": "rules", "slash": "rules", "mode": "full", "order": []any{"full", "summary", "index"},
		"items": []any{
			map[string]any{"name": "AGENTS.md", "source": "root", "tokens": 1000.0, "on": true},
			map[string]any{"name": "docs/a.md", "source": "import", "parent": "AGENTS.md", "tokens": 2000.0, "on": true},
			map[string]any{"name": "docs/b.md", "source": "import", "parent": "docs/a.md", "tokens": 500.0, "on": true},
			map[string]any{"name": "docs/off.md", "source": "import", "parent": "AGENTS.md", "tokens": 9000.0, "on": false},
		},
		"search": []any{"looked for in /ws:", "  ✓ AGENTS.md", "  ✗ CLAUDE.md (not there)"},
	})
	got := v.view()
	for _, want := range []string{
		"● AGENTS.md  ~1.0k tok (~3.5k with imports)",
		"▸   ● docs/a.md  ~2.0k tok (~2.5k with imports)",
		"▸     ● docs/b.md  ~500 tok  g",
		"✗ CLAUDE.md (not there)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "✗ CLAUDE.md") < strings.Index(got, "docs/b.md") {
		t.Errorf("the search pane is not under the list:\n%s", got)
	}
}
