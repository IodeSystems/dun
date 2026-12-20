package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/iodesystems/dun/internal/harness"
)

// The /mcp table lists dun's only built-in group, dun:core, beside the
// servers; g on it sends its switch (the engine refuses: always on).
func TestMCPTable_ShowsBuiltinGroups(t *testing.T) {
	rec := &recWC{}
	m := newTUIModel(&dunProc{stdin: rec}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m = nm.(tuiModel)
	m.mcpServersWant = true
	ev := evMsg{"type": "server", "id": "*", "servers": []any{map[string]any{"id": "sh", "running": true, "global": "on"}},
		"builtins": []any{map[string]any{"id": "dun:core", "running": true, "auto": true, "global": "on", "tools": float64(4), "proto": "dun"}}}
	m = m.feed(ev)
	plain := ansi.Strip(m.drawView())
	if !strings.Contains(plain, "dun:core") || !strings.Contains(plain, "sh") {
		t.Fatalf("table:\n%s", plain)
	}
	for _, legacy := range []string{"dun:files", "dun:agents", "dun:peers", "dun:loops", "dun:recap", "dun:memory", "dun:plan", "dun:skills", "dun:mount"} {
		if strings.Contains(plain, legacy) {
			t.Errorf("legacy group %s in table:\n%s", legacy, plain)
		}
	}
	if slices.ContainsFunc(m.servers, func(s harness.ServerState) bool { return s.ID == "dun:core" }) {
		t.Error("a built-in group reached the server list the splash reads")
	}
	nm, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = nm.(tuiModel)
	rec.Reset()
	nm, _ = m.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
	m = nm.(tuiModel)
	if !strings.Contains(rec.String(), "mcp off dun:core --global") {
		t.Errorf("g sent %s", rec.String())
	}
}
