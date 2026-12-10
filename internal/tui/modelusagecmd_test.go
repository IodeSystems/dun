package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/enginecmd"
)

// /model and /usage are the engine's (an ACP editor gets their text), but
// this TUI keeps its own: the roles window, the stats screen's tabs. caps
// and the spend controls go to the engine. The palette lists each once
// (Carl 2026-12-09).
func TestModelUsageAreEngineButLocalHere(t *testing.T) {
	rec := &recWC{}
	m := newTUIModel(&dunProc{stdin: rec}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.engineCmds = engineCmdsFromEvent(evMsg{"items": toAny(enginecmd.CommandList(nil, "").Items)})

	for _, name := range []string{"model", "usage"} {
		n := 0
		for _, c := range m.allSlash() {
			if c.Name == name {
				n++
			}
		}
		if n != 1 {
			t.Errorf("/%s listed %d times", name, n)
		}
	}

	before := len(m.convo)
	m.runSlash("/model")
	if !m.rolesPicking {
		t.Fatal("/model: the roles window is not open")
	}
	if len(m.convo) != before || rec.Len() != 0 {
		t.Errorf("/model went to the engine or the conversation: %q", rec.String())
	}
	m.closeModelPicker()

	m.runSlash("/model caps")
	if s := rec.String(); !strings.Contains(s, `"slash"`) || !strings.Contains(s, `"action":"model caps"`) {
		t.Errorf("/model caps: sent %s", s)
	}
	rec.Reset()

	m.runSlash("/usage")
	if v := m.statsPaging(); v == nil || v.tab != statsUsage {
		t.Fatal("/usage: not on the Usage tab")
	}
	if rec.Len() != 0 {
		t.Errorf("/usage went to the engine: %q", rec.String())
	}
	m.runSlash("/usage repairs")
	if v := m.statsPaging(); v == nil || v.tab != statsRepairs {
		t.Fatal("/usage repairs: not on the Repairs tab")
	}
	rec.Reset()
	m.runSlash("/usage spend budget 50")
	if v := m.statsPaging(); v == nil || v.tab != statsSpend {
		t.Fatal("/usage spend: not on the Spend tab")
	}
	if s := rec.String(); !strings.Contains(s, `"spend"`) || !strings.Contains(s, `"action":"budget 50"`) || strings.Contains(s, `"slash"`) {
		t.Errorf("spend budget: sent %s", s)
	}
}

// Before the engine's list comes, or from an older engine that lacks them,
// the palette still has /model and /usage, once each, and they open their
// screens.
func TestModelUsageWithoutTheEngineList(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	for _, name := range []string{"model", "usage"} {
		n := 0
		for _, c := range m.allSlash() {
			if c.Name == name {
				n++
			}
		}
		if n != 1 {
			t.Errorf("/%s listed %d times", name, n)
		}
	}
	m.runSlash("/model")
	if !m.rolesPicking {
		t.Fatal("/model: the roles window is not open")
	}
	m.closeModelPicker()
	m.runSlash("/usage")
	if v := m.statsPaging(); v == nil || v.tab != statsUsage {
		t.Fatal("/usage: not on the Usage tab")
	}
}
