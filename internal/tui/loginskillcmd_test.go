package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/enginecmd"
)

// /login, /provider, /logout and /skill are the engine's (an ACP editor
// gets them), but this TUI keeps its own: the login form with its masked
// key, the providers' list, the logout, the skill list. None goes to the
// engine as a slash line, and the palette lists each once, in the place it
// had (Carl 2026-12-09).
func TestLoginProviderSkillAreEngineButLocalHere(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	for _, withList := range []bool{true, false} {
		rec := &recWC{}
		m := newTUIModel(&dunProc{stdin: rec}, "/ws")
		nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		m = nm.(tuiModel)
		if withList {
			m.engineCmds = engineCmdsFromEvent(evMsg{"items": toAny(enginecmd.CommandList(nil, "").Items)})
		}
		for _, name := range []string{"login", "provider", "logout", "skill"} {
			if n := listed(m, name); n != 1 {
				t.Errorf("list %v: /%s listed %d times", withList, name, n)
			}
		}
		var names []string
		for _, c := range m.allSlash() {
			names = append(names, c.Name)
		}
		if i, j, k := slices.Index(names, "login"), slices.Index(names, "provider"), slices.Index(names, "model"); i != 0 || j != 1 || k != 2 {
			t.Errorf("list %v: a new user's first steps: %q", withList, names[:min(4, len(names))])
		}
		if withList {
			// /skill after the rest of tools, as the TUI's was.
			if s, f := slices.Index(names, "skill"), slices.Index(names, "file"); s < f {
				t.Errorf("/skill before /file: %q", names)
			}
		}

		m.runSlash("/provider")
		if got := stripANSI(convoText(m)); !strings.Contains(got, "no provider: /provider login to connect one") {
			t.Errorf("/provider wrote:\n%s", got)
		}
		m.runSlash("/logout")
		if got := stripANSI(convoText(m)); !strings.Contains(got, "usage: /logout <provider>") {
			t.Errorf("/logout wrote:\n%s", got)
		}
		m.runSlash("/logout gw")
		if got := stripANSI(convoText(m)); !strings.Contains(got, "not logged in to gw") {
			t.Errorf("/logout gw wrote:\n%s", got)
		}
		m.runSlash("/skill")
		if got := stripANSI(convoText(m)); !strings.Contains(got, "no skills — add <name>/SKILL.md") {
			t.Errorf("/skill wrote:\n%s", got)
		}
		m.runSlash("/login")
		if !m.loginPicking && !m.providerForm {
			t.Error("/login opened no picker or form")
		}
		if rec.Len() != 0 {
			t.Errorf("list %v: went to the engine: %q", withList, rec.String())
		}
	}
}
