package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
)

// /config and /status are the engine's (an ACP editor gets their text),
// but this TUI keeps its own: the settings it appends, the splash's rows.
// Neither goes to the engine, and the palette lists each once (Carl
// 2026-12-09).
func TestConfigStatusAreEngineButLocalHere(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	rec := &recWC{}
	m := newTUIModel(&dunProc{stdin: rec}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.provider, m.url, m.model = "gw", "http://gw:4000", "qwen3-big"
	m.engineCmds = engineCmdsFromEvent(evMsg{"items": toAny(enginecmd.CommandList(nil, "").Items)})

	for _, name := range []string{"config", "status"} {
		if n := listed(m, name); n != 1 {
			t.Errorf("/%s listed %d times", name, n)
		}
	}

	m.runSlash("/config")
	if got := stripANSI(convoText(m)); !strings.Contains(got, "LLM settings") || !strings.Contains(got, "qwen3-big") {
		t.Errorf("/config wrote:\n%s", got)
	}
	m.runSlash("/status")
	last := m.convo[len(m.convo)-1]
	if !last.splash || !strings.Contains(stripANSI(last.collapsed), "build       "+buildinfo.Version) {
		t.Errorf("/status wrote:\n%s", stripANSI(last.collapsed))
	}
	if rec.Len() != 0 {
		t.Errorf("/config or /status went to the engine: %q", rec.String())
	}

	// The engine's build beside this TUI's, when they differ: the part of
	// /status only this TUI knows.
	m.engineVersion = "v0.0.1-old"
	m.runSlash("/status")
	if got := stripANSI(m.convo[len(m.convo)-1].collapsed); !strings.Contains(got, buildinfo.Version+" (this TUI) · engine v0.0.1-old") {
		t.Errorf("/status with an older engine:\n%s", got)
	}

	// /config's forms the engine takes: a bad one, the usage line.
	m.runSlash("/config frob")
	if got := stripANSI(convoText(m)); !strings.Contains(got, enginecmd.ConfigUsage) {
		t.Errorf("/config frob:\n%s", got)
	}
}

// Before the engine's list comes, or from an older engine that lacks them,
// the palette still has /config and /status, once each, and they work.
func TestConfigStatusWithoutTheEngineList(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	for _, name := range []string{"config", "status"} {
		if n := listed(m, name); n != 1 {
			t.Errorf("/%s listed %d times", name, n)
		}
	}
	m.runSlash("/config")
	if !strings.Contains(stripANSI(convoText(m)), "LLM settings") {
		t.Error("/config wrote nothing")
	}
}

// The roles window's x and e, and /config reset and effort, save through
// the one writer, dunconfig.ApplyProviderOp (the engine's /config's too):
// the same keys leave the same config, and what only the writer checks
// (an effort's value, a role's name) is refused with its words.
func TestRolesResetEffortThroughTheSharedWriter(t *testing.T) {
	m, buf := rolesModel(t, map[string]dunconfig.Facet{dunconfig.FacetVision: {Provider: "work", Model: "vl"}})
	cfg := dunconfig.LoadConfig()
	cfg.SetTier(dunconfig.TierHigh, "fast", "big", "")
	if err := dunconfig.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	// The window: e on high twice (.0, .1), x on vision.
	modelSlash(&m, nil)
	m = pick(m, "down", "e", "e")
	if e := dunconfig.LoadConfig().Tiers[dunconfig.TierHigh].Effort; e != ".1" {
		t.Fatalf("e twice: %q", e)
	}
	m.closeModelPicker()
	modelSlash(&m, nil)
	m = pick(m, "down", "down", "down", "down", "x") // vision
	if _, ok := dunconfig.LoadConfig().Facets[dunconfig.FacetVision]; ok {
		t.Fatal("x did not reset vision")
	}
	m.closeModelPicker()

	// Typed: the same writer, a level word saved as its decimal.
	m.runSlash("/config effort high xhigh")
	if e := dunconfig.LoadConfig().Tiers[dunconfig.TierHigh].Effort; e != ".7" {
		t.Errorf("/config effort high xhigh: %q", e)
	}
	m.runSlash("/config effort high lots")
	m.runSlash("/config reset typo")
	m.runSlash("/config effort low .5") // no model
	m.runSlash("/config reset vision")  // nothing saved now
	got := stripANSI(convoText(m))
	for _, want := range []string{
		"high: big on fast, effort .7",
		"a tier's effort is .0 to .9",
		"no role typo",
		"low has no model: /model use low <provider>/<id> picks one",
		"vision already uses its default",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	m.runSlash("/config reset high")
	if tr := dunconfig.LoadConfig().Tiers[dunconfig.TierHigh]; tr.Model != "" || tr.Effort != "" {
		t.Errorf("/config reset high: %+v", tr)
	}
	if buf.Len() != 0 {
		t.Errorf("went to the engine: %q", buf.String())
	}
}

// listed is how many times the palette lists name.
func listed(m tuiModel, name string) int {
	n := 0
	for _, c := range m.allSlash() {
		if c.Name == name {
			n++
		}
	}
	return n
}
