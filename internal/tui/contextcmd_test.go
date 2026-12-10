package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/enginecmd"
)

// /context is the engine's (an ACP editor gets its text), but this TUI keeps
// its own: bare, the screen; bare config, the picker; config and config
// loops, the controls. The palette lists it once (Carl 2026-12-09).
func TestContextIsEngineButLocalHere(t *testing.T) {
	rec := &recWC{}
	m := newTUIModel(&dunProc{stdin: rec}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.engineCmds = engineCmdsFromEvent(evMsg{"items": toAny(enginecmd.CommandList(nil, "").Items)})

	n := 0
	for _, c := range m.allSlash() {
		if c.Name == "context" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("/context listed %d times", n)
	}
	m.input.SetValue("/conte")
	if got := m.paletteMatches(); len(got) != 1 || got[0].Name != "context" {
		t.Errorf("palette for /conte: %v", got)
	}
	m.input.Reset()

	before := len(m.convo)
	m.runSlash("/context")
	if v := m.statsPaging(); v == nil || v.tab != statsContext {
		t.Fatal("/context: not on the Context tab")
	}
	if len(m.convo) != before || rec.Len() != 0 {
		t.Errorf("/context went to the engine or the conversation: %q", rec.String())
	}
	nm, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = nm.(tuiModel)

	m.runSlash("/context config")
	if got := m.input.Value(); got != "/context config " || rec.Len() != 0 {
		t.Errorf("bare config: composer %q, sent %q", got, rec.String())
	}
	m.input.Reset()
	m.runSlash("/context config --max 128k")
	if s := rec.String(); !strings.Contains(s, `"ctxconfig"`) || !strings.Contains(s, `"action":"--max 128k"`) || strings.Contains(s, `"slash"`) {
		t.Errorf("config: sent %s", s)
	}
	rec.Reset()
	m.runSlash("/context config loops count")
	if s := rec.String(); !strings.Contains(s, `"loops"`) || !strings.Contains(s, `"action":"count"`) || strings.Contains(s, `"slash"`) {
		t.Errorf("config loops: sent %s", s)
	}
}

// Before the engine's list comes, or from an older engine that lacks
// /context, the palette still has it, once, and it opens the screen.
func TestContextWithoutTheEngineList(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	n := 0
	for _, c := range m.allSlash() {
		if c.Name == "context" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("/context listed %d times", n)
	}
	m.runSlash("/context")
	if v := m.statsPaging(); v == nil || v.tab != statsContext {
		t.Fatal("/context: not on the Context tab")
	}
}
