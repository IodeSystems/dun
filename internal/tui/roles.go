package tui

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
)

// The roles window (/model): every role with its model and where it came
// from: main, the three tiers high to low, then the retrieval roles
// (roleOrder). It is the model picker's first screen; enter opens the
// picker for the highlighted role (pickFacet). A tier row is
// tiers.<tier> in config.json: its provider and model (enter), its default
// effort (e). There is no child row (USER 2026-12-01): a child runs on its
// tier; facets.child, kept, is the model of a tier with none.

// isTierRow says whether name is a tier by its new name: the old names
// (fast, work) are not taken here, where a provider may have one.
func isTierRow(name string) bool { return slices.Contains(dunconfig.TierNames, name) }

// roleOrder is the window's rows.
var roleOrder = []string{dunconfig.FacetMain, dunconfig.TierHigh, dunconfig.TierMedium, dunconfig.TierLow,
	dunconfig.FacetVision, dunconfig.FacetEmbed, dunconfig.FacetSegment, dunconfig.FacetIdentity}

// rolePurpose is what a role does and what it does when it has no model.
var rolePurpose = map[string]string{
	dunconfig.FacetMain:     "answers you in the conversation",
	dunconfig.FacetChild:    "the sub-agents main starts; with no model, main's",
	dunconfig.TierHigh:      "sub-agents on high (3.x) steps: " + dunconfig.DefaultTierUse[dunconfig.TierHigh] + "; with no model, the child default",
	dunconfig.TierMedium:    "sub-agents on medium (2.x) steps and those that name no tier: " + dunconfig.DefaultTierUse[dunconfig.TierMedium] + "; with no model, the child default",
	dunconfig.TierLow:       "sub-agents on low (1.x) steps and most side calls: " + dunconfig.DefaultTierUse[dunconfig.TierLow] + "; with no model, the child default",
	dunconfig.FacetVision:   "reads images and does OCR; off: basic OCR (tesseract) if installed",
	dunconfig.FacetEmbed:    "turns text into vectors for search; off: search by text only",
	dunconfig.FacetSegment:  "splits documents into parts; off: the vision model, else rules",
	dunconfig.FacetIdentity: "captions and tags what is indexed; off: no captions or tags",
}

// tierEfforts are the default efforts e cycles a tier row through: the
// thinking decimal within the tier (USER 2026-12-01); "" is none set (the
// tier's built-in default); .0 is off, .1 the lowest thinking (Carl
// 2026-12-09).
var tierEfforts = []string{"", ".0", ".1", ".3", ".5", ".7", ".9"}

// tierPick is tier name as config.json and the environment give it (the
// engine's flags and the repo's dun.json are not this window's).
func (m tuiModel) tierPick(cfg dunconfig.DunConfig, name string) dunconfig.TierPick {
	t, _ := cfg.ResolveTiers(dunconfig.TierFlags{}, os.Getenv, dunconfig.RepoTiers{}).Get(name)
	return t
}

// tierWhat is a tier in words: "big on fast, effort .7 (xhigh)", the
// decimal's level on the model as its stored record knows it.
func (m tuiModel) tierWhat(cfg dunconfig.DunConfig, t dunconfig.TierPick) string {
	if !t.On() {
		return "no model: the child default"
	}
	frac, dec := dunconfig.TierEffortFrac(t.Effort)
	eff := t.Effort
	t.Effort = ""
	what := t.What()
	if dec {
		url, dialect := m.url, ""
		if p, ok := cfg.Named(t.Provider); ok {
			url, dialect = p.URL, p.Reasoning
		}
		what += ", effort " + eff + " (" + harness.StoredScaleLevel(url, t.Model, dialect, frac) + ")"
	} else if eff != "" {
		what += ", effort " + eff
	}
	return what
}

// tierLine is a tier row, aligned with dunconfig.Resolved.Line.
func (m tuiModel) tierLine(cfg dunconfig.DunConfig, t dunconfig.TierPick) string {
	return fmt.Sprintf("%-9s %s · %s", t.Name, m.tierWhat(cfg, t), dunconfig.FirstNonEmpty(t.Source, dunconfig.SourceDefault))
}

// roleLines are the window's rows, in roleOrder.
func (m tuiModel) roleLines(cfg dunconfig.DunConfig) []string {
	facets := map[string]dunconfig.Resolved{}
	for _, r := range m.resolvedRoles(cfg) {
		facets[r.Facet] = r
	}
	out := make([]string, 0, len(roleOrder))
	for _, n := range roleOrder {
		if isTierRow(n) {
			out = append(out, m.tierLine(cfg, m.tierPick(cfg, n)))
			continue
		}
		out = append(out, facets[n].Line())
	}
	return out
}

// cycleTierEffort is e on a tier row: its default effort, the next of
// tierEfforts. A tier with no model takes none (it would be ignored).
func (m *tuiModel) cycleTierEffort(name string) {
	f := dunconfig.LoadConfig().Tiers[dunconfig.CanonTier(name)]
	i := slices.Index(tierEfforts, f.Effort)
	m.setTierEffort(name, tierEfforts[(i+1)%len(tierEfforts)])
}

// setTierEffort saves tier name's default effort (e, /config effort)
// through the one writer, dunconfig.ApplyProviderOp, the engine's /config
// effort's too (Carl 2026-12-09), and says so.
func (m *tuiModel) setTierEffort(name, effort string) {
	_, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "effort", Facet: name, Effort: effort})
	switch {
	case errors.Is(err, dunconfig.ErrTierNoModel):
		next := "/model use " + name + " <provider>/<id> picks one, then /config effort " + name + " <value>"
		if m.rolesPicking {
			next = "enter picks one, then e sets its effort"
		}
		m.roleSaid(name+" has no model: "+next, false)
		return
	case err != nil:
		m.append(StErr.Render("config: " + err.Error()))
		return
	}
	cfg := dunconfig.LoadConfig()
	t := m.tierPick(cfg, dunconfig.CanonTier(name))
	m.roleSaid(t.Name+": "+m.tierWhat(cfg, t)+" · saved (new sessions)", true)
}

// openRoles opens the roles window with the cursor on row sel.
func (m *tuiModel) openRoles(sel int) {
	m.rolesPicking, m.modelPicking, m.loginPicking, m.providerForm = true, true, false, false
	m.pickFacet = ""
	m.rolesSel = max(0, sel)
	m.input.Blur()
	m.refresh()
}

// resolvedRoles is every role as it is served: the config's resolution with
// this client's flags (dunconfig.Resolve), main as the engine runs it when
// a session-only pick or a restart moved it. Keys are never in it.
func (m tuiModel) resolvedRoles(cfg dunconfig.DunConfig) []dunconfig.Resolved {
	out := cfg.ResolveAll(m.opts.Flags, os.Getenv)
	for i, r := range out {
		if r.Facet == dunconfig.FacetMain && m.model != "" &&
			(r.Model != m.model || r.URL != strings.TrimRight(m.url, "/")) {
			r = dunconfig.Resolved{Facet: r.Facet, Provider: m.provider, URL: m.url, Model: m.model, Effort: r.Effort, Source: dunconfig.SourceSession}
			if r.Provider == "" {
				r.Provider = dunconfig.HostName(m.url)
			}
			out[i] = r
		}
	}
	return out
}

// tierNote is the roles window's note on the model tiers sub-agents and side
// calls run on, as the engine resolved them at its start (the settings
// event's tiers): what each resolves to, or one row when none has a model.
// One note, so it is shown whole or not at all; none from an engine older
// than tiers. dun doctor lists the side calls' tiers.
func (m tuiModel) tierNote() []string {
	if len(m.engineTiers) == 0 {
		return nil
	}
	any := false
	for _, t := range m.engineTiers {
		any = any || t.On()
	}
	if !any {
		return wholeRows("engine tiers low, medium, high: no model set; sub-agents run on the child default", m.w, listIndent, StDim)
	}
	out := wholeRows("engine tiers (default "+m.engineDefaultTier+"; from the engine's start; dun doctor: the side calls'):", m.w, listIndent, StDim)
	for _, t := range m.engineTiers {
		l := fmt.Sprintf("%-6s %s", t.Name, t.What())
		if t.Source != "" {
			l += " · " + t.Source
		}
		out = append(out, wholeRows(l, m.w, listIndent+"  ", StDim)...)
	}
	return out
}

// tiersFromEvent reads the settings event's tiers: the rows that are not
// the role table's.
func tiersFromEvent(ev evMsg) []dunconfig.TierPick {
	raw, _ := ev["tiers"].([]any)
	var out []dunconfig.TierPick
	for _, r := range raw {
		t, ok := r.(map[string]any)
		if !ok || str(t["role"]) != "" {
			continue
		}
		out = append(out, dunconfig.TierPick{Name: str(t["name"]), Provider: str(t["provider"]), Model: str(t["model"]),
			Effort: str(t["effort"]), Source: str(t["source"]), Off: str(t["off"])})
	}
	return out
}

// roleRow is one row of the engine's role table (the settings event's tiers
// with role set; harness/roles.go), as sent.
type roleRow struct {
	role, provider, model, source, wanted, effective, reason, effortSource string
}

// rolesFromEvent reads the settings event's role table.
func rolesFromEvent(ev evMsg) []roleRow {
	raw, _ := ev["tiers"].([]any)
	var out []roleRow
	for _, r := range raw {
		t, ok := r.(map[string]any)
		if !ok || str(t["role"]) == "" {
			continue
		}
		out = append(out, roleRow{role: str(t["role"]), provider: str(t["provider"]), model: str(t["model"]), source: str(t["source"]),
			wanted: str(t["wanted"]), effective: str(t["effective"]), reason: str(t["reason"]), effortSource: str(t["effortSource"])})
	}
	return out
}

// roleTable is the roles window's note of the engine's role table: per role
// the model, the effort wanted and sent, why they differ, and the sources.
// The session's model stands for a row with none. None from an engine older
// than roles.
func (m tuiModel) roleTable() []string {
	if len(m.engineRoles) == 0 {
		return nil
	}
	row := func(role, model, wanted, sent, rest string) string {
		return fmt.Sprintf("%-12s %-22s %-8s %-8s %s", role, model, wanted, sent, rest)
	}
	out := wholeRows("what each request runs on now (the engine's; dun doctor shows the same):", m.w, listIndent, StDim)
	out = append(out, listIndent+"  "+StDim.Render(row("role", "model", "wanted", "sent", "reason · model / effort from")))
	for _, r := range m.engineRoles {
		model := r.model
		if model == "" {
			model = m.model
		}
		if r.provider != "" {
			model += " on " + r.provider
		}
		wanted := r.wanted
		if wanted == "" {
			wanted = "unset"
		}
		why := r.reason
		if why == "" {
			why = "-"
		}
		src := r.effortSource
		if src == "" {
			src = "-"
		}
		out = append(out, wholeRows(row(r.role, model, wanted, r.effective, why+" · "+r.source+" / "+src), m.w, listIndent+"  ", StDim)...)
	}
	return out
}

// mainRole is the role table's main row; false before the engine sent one.
func (m tuiModel) mainRole() (roleRow, bool) {
	for _, r := range m.engineRoles {
		if r.role == "main" {
			return r, true
		}
	}
	return roleRow{}, false
}

// updateRoles owns the keys while the roles window is open.
func (m tuiModel) updateRoles(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	facet := roleOrder[min(m.rolesSel, len(roleOrder)-1)]
	switch msg.String() {
	case "esc", "ctrl+c":
		m.closeModelPicker()
	case "up", "ctrl+p":
		m.rolesSaid = ""
		m.rolesSel = max(0, m.rolesSel-1)
		m.refresh()
	case "down", "ctrl+n":
		m.rolesSaid = ""
		m.rolesSel = min(len(roleOrder)-1, m.rolesSel+1)
		m.refresh()
	case "enter":
		return m, m.openRolePicker(facet)
	case "x":
		m.resetRole(facet)
	case "e":
		if isTierRow(facet) {
			m.cycleTierEffort(facet)
		}
	case "p":
		if isTierRow(facet) {
			m.roleSaid("p tests main and the retrieval roles; a tier's model: /model probe after /model use main <it>", false)
			return m, nil
		}
		// The probe says its answer in the conversation: the window closes.
		m.closeModelPicker()
		return m, engineSlash("model")(&m, []string{"probe", facet})
	}
	return m, nil
}

// openRolePicker opens the model picker for one role.
func (m *tuiModel) openRolePicker(facet string) tea.Cmd {
	m.pickFacet = facet
	return m.openModelPicker("")
}

// resetRole removes facets.<facet>, or a tier's provider, model and
// effort: the role is what it falls back to. x and /config reset, through
// the one writer, dunconfig.ApplyProviderOp, the engine's /config reset's
// too (Carl 2026-12-09).
func (m *tuiModel) resetRole(facet string) {
	facet = dunconfig.CanonTier(facet) // a role's name, lower case; a tier's old name as its new one
	_, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "reset", Facet: facet})
	if err != nil && !errors.Is(err, dunconfig.ErrAlreadyDefault) {
		m.append(StErr.Render("config: " + err.Error()))
		return
	}
	what := "the child default"
	if !isTierRow(facet) {
		what = roleWhat(dunconfig.LoadConfig().Resolve(facet, m.opts.Flags, os.Getenv))
	}
	if err != nil {
		m.roleSaid(facet+" already uses its default ("+what+")", false)
		return
	}
	m.roleSaid(facet+" reset to its default: "+what, true)
}

// roleNote is a result of the roles window, kept for the conversation until
// the window closes. ok: a ✓ notice (appendNotice); else a dim line.
type roleNote struct {
	text string
	ok   bool
}

// roleSaid says what a role change did. With the roles window (or a
// role's picker) open it goes on the window's hint row and waits: added to
// the conversation then, the pinned view followed it and the rows above the
// window moved up (ux models run, steps 06-07). The close puts the waiting
// lines in the conversation (flushRoleNotes), into the rows the window gave
// back, so nothing moves then either. With no window open (/model use) it
// is said in the conversation at once.
func (m *tuiModel) roleSaid(text string, ok bool) {
	if !m.modelPicking || (!m.rolesPicking && m.pickFacet == "") {
		m.sayRoleNote(roleNote{text, ok})
		return
	}
	m.rolesSaid = text
	if ok {
		m.rolesSaid = "✓ " + text
	}
	m.rolesQueued = append(m.rolesQueued, roleNote{text, ok})
	m.refresh()
}

func (m *tuiModel) sayRoleNote(n roleNote) {
	if n.ok {
		m.appendNotice(convoEntry{collapsed: okNotice(n.text)})
		return
	}
	m.append(StDim.Render(n.text))
}

// flushRoleNotes puts the window's waiting results in the conversation.
func (m *tuiModel) flushRoleNotes() {
	q := m.rolesQueued
	m.rolesQueued, m.rolesSaid = nil, ""
	for _, n := range q {
		m.sayRoleNote(n)
	}
}

// rolesStatus is the window's status row: the last result, then the keys
// that fit after it. A result too long for any key is cut before esc
// close; the next move gives the keys back.
func (m tuiModel) rolesStatus() string {
	if m.rolesSaid == "" {
		return StDim.Render(rolesHint(m.w))
	}
	said := StDim.Render(m.rolesSaid)
	if strings.HasPrefix(m.rolesSaid, "✓ ") {
		said = stOK.Render(m.rolesSaid)
	}
	w := m.w
	if w <= 0 {
		w = 1 << 30
	}
	if keys, ok := rolesKeys(w - ansi.StringWidth(m.rolesSaid)); ok {
		return said + StDim.Render("  ·  "+keys)
	}
	const out = "  ·  esc close" // the way out stays; the result is cut
	return fitText(said, max(1, m.w-len(out))) + StDim.Render(out)
}

// restartNote is said once, in the window, and says what dund is: the save
// message says only what was saved.
const restartNote = "chat images: new sessions · search and page OCR: after the background service (dund) restarts"

// roleShort is a role in a few words, for the completion list.
var roleShort = map[string]string{
	dunconfig.FacetMain:     "the conversation",
	dunconfig.FacetChild:    "sub-agents",
	dunconfig.TierHigh:      "sub-agents: hard steps",
	dunconfig.TierMedium:    "sub-agents: the default",
	dunconfig.TierLow:       "sub-agents: mechanical",
	dunconfig.FacetVision:   "images and OCR",
	dunconfig.FacetEmbed:    "search vectors",
	dunconfig.FacetSegment:  "splits documents",
	dunconfig.FacetIdentity: "captions and tags",
}

// roleWhat is what a role is served by, in words: "vision-standard on local",
// "off", "same as main". No role name, no source.
func roleWhat(r dunconfig.Resolved) string {
	l := strings.TrimSpace(strings.TrimPrefix(r.Line(), r.Facet))
	if i := strings.LastIndex(l, " · "); i >= 0 {
		l = l[:i]
	}
	return l
}

// rolesPanel renders the roles window in the lower pane, in at most half the
// terminal's rows. The highlighted row has the gutter bar and the accent; no
// row is dimmed. When the rows do not fit the window scrolls to keep the
// highlighted one in view; the notes go first, then the rows scroll.
func (m tuiModel) rolesPanel() string {
	cfg := dunconfig.LoadConfig()
	roles := m.roleLines(cfg)
	budget := 1 << 30
	if m.h > 0 {
		budget = max(5, m.h/2)
	}
	rows := []string{stHeader.Render("models by role")}
	avail := max(1, budget-1)
	start := 0
	if len(roles) > avail {
		start = min(max(0, m.rolesSel-avail+1), len(roles)-avail)
	}
	for i := start; i < len(roles) && i < start+avail; i++ {
		rows = append(rows, listRow("", roles[i], "", i == m.rolesSel))
	}
	var notes [][]string
	if i := m.rolesSel; i >= 0 && i < len(roleOrder) {
		f := roleOrder[i]
		notes = append(notes, wholeRows(f+": "+rolePurpose[f], m.w, listIndent, StDim))
	}
	if c, ok := cfg.Facets[dunconfig.FacetChild]; ok && c.Model != "" {
		notes = append(notes, wholeRows("the child default (facets.child, legacy): "+c.Model+"; a tier with no model runs there", m.w, listIndent, StDim))
	}
	notes = append(notes, wholeRows(restartNote, m.w, listIndent, StDim))
	notes = append(notes, wholeRows("the raglit server has its own roles: /rag setup", m.w, listIndent, StDim))
	if n := m.tierNote(); len(n) > 0 {
		notes = append(notes, n)
	}
	if n := m.roleTable(); len(n) > 0 {
		notes = append(notes, n)
	}
	for _, n := range cfg.UnknownFacets() {
		notes = append(notes, []string{listIndent + StDim.Render("facets."+n+": not a role; ignored")})
	}
	// A blank row, then each note that fits whole, in order of use, then a
	// blank row before the hints (the last row of the budget).
	if len(rows)+1 < budget {
		rows = append(rows, "")
		noted := false
		for _, n := range notes {
			if len(rows)+len(n) < budget {
				rows = append(rows, n...)
				noted = true
			}
		}
		if !noted {
			rows = rows[:len(rows)-1]
		}
	}
	if len(rows) < budget {
		rows = append(rows, "")
	}
	return strings.Join(rows, "\n")
}

// rolesHint is the roles window's status line. At a narrow width the keys
// that fit are the most needed first: enter, esc, x, p, then move.
func rolesHint(w int) string {
	const head = "roles"
	if keys, ok := rolesKeys(w - len(head)); ok {
		return head + "  ·  " + keys
	}
	return head
}

func rolesKeys(w int) (string, bool) {
	keys := []struct {
		order int
		text  string
	}{
		{0, "↑/↓ move"}, {1, "enter pick a model"}, {2, "e effort"}, {3, "p test it"}, {4, "x reset"}, {5, "esc close"},
	}
	priority := []int{1, 5, 4, 2, 3, 0}
	for n := len(priority); n >= 1; n-- {
		keep := map[int]bool{}
		for _, o := range priority[:n] {
			keep[o] = true
		}
		var parts []string
		for _, k := range keys {
			if keep[k.order] {
				parts = append(parts, k.text)
			}
		}
		line := strings.Join(parts, " · ")
		if ansi.StringWidth(line)+5 <= w {
			return line, true
		}
	}
	return "", false
}
