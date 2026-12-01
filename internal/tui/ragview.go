package tui

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/ragtable"
	"github.com/iodesystems/dun/proto"
)

// /rag projects: dund's project sets as a table, with the few settings that
// can change (docs/rag.md, "/rag projects"). The engine does the work
// (cmd/dun/ragprojects.go, control "ragprojects"); this is the screen, a
// status pane over the table over a pane that says what each key does to the
// selected row (LEN-9: the effect is on the control, not behind it).
//
//	↑/↓      select a project
//	enter    index it now
//	p        pin it (indexed at dund's start and on a schedule), or unpin it
//	d / D    how long closed sessions' history is kept: every project / this one
//	1-4      switch code / docs / sessions / memory for this project; ! @ # $ for every project
//	x        drop the indexes of this project's sources that are off
//	r        read dund again
//	esc      back
//
// The caps (max_open …) and the boost are shown, not edited: the caps are set
// in the user config file, the boost is not a config key yet.

// ragKeepSteps are the days d and D cycle through.
var ragKeepSteps = []int{7, 14, 30, 60, 90}

type ragView struct {
	rep   proto.RagProjects
	width int
}

func (v *ragView) setWidth(w int) { v.width = w }

// row is the selected project, or nil.
func (v *ragView) row(cur int) *proto.RagProjectRow {
	if cur < 0 || cur >= len(v.rep.Rows) {
		return nil
	}
	return &v.rep.Rows[cur]
}

func (v *ragView) page() pageDoc {
	doc := pageDoc{title: numfmt.Commaf("%d projects", len(v.rep.Rows))}
	if len(v.rep.Rows) == 0 {
		doc.nodes = []pageNode{{body: "no project indexed yet — enter on a project indexes it"}}
		return doc
	}
	w := ragtable.Widths(v.rep.Rows)
	narrow := v.width > 0 && v.width < narrowW
	if !narrow {
		doc.header = StDim.Render(ragtable.Line(ragtable.Head, w))
	}
	for _, r := range v.rep.Rows {
		cells := ragtable.Cells(r)
		state := cells[2]
		switch r.State {
		case "open":
			cells[2] = StTool.Render(ragtable.Pad(state, w[2], false))
		case "closed":
			cells[2] = StDim.Render(ragtable.Pad(state, w[2], false))
		}
		n := pageNode{pre: true}
		if narrow { // the name and state above; below, the numbers
			n.head = cells[0] + "  " + cells[2]
			n.sub = strings.Join([]string{cells[1], cells[3] + " files", cells[4], cells[5]}, " · ")
		} else {
			n.head = ragLine(cells, w, r.State)
		}
		if off := ragtable.OffNote(r); off != "" {
			n.head += stNote.Render("  " + off)
		}
		if r.Project == v.rep.Current {
			n.head += StDim.Render("  ← this session")
		}
		doc.nodes = append(doc.nodes, n)
	}
	return doc
}

// ragLine is ragtable.Line for cells whose state is already styled (its
// width is the padded text's, not the escape codes').
func ragLine(cells []string, w []int, state string) string {
	parts := make([]string, len(cells))
	for i, c := range cells {
		switch {
		case i == 2 && (state == "open" || state == "closed"):
			parts[i] = c // padded before it was styled
		case i == len(cells)-1:
			parts[i] = c
		default:
			parts[i] = ragtable.Pad(c, w[i], ragtable.Right[i])
		}
	}
	return strings.Join(parts, "  ")
}

// lines is the status pane: dund, the caps, what is not configurable yet.
func (v *ragView) lines(_ *tuiModel, w int) []string {
	r := &v.rep
	out := wrapToRows(stHeader.Render("/rag projects")+StDim.Render(" · ")+ragtable.Summary(r), w)
	if r.Note != "" {
		out = append(out, wrapToRows(stNote.Render("⚠ "+r.Note), w)...)
	}
	out = append(out, wrapToRows(StDim.Render("caps, read-only — set in "+ragFile(r.CapsFile)+" under \"rag\": "+ragtable.CapsLine(r)), w)...)
	out = append(out, wrapToRows(ragtable.KeepLine(r), w)...)
	if len(r.Stages) > 0 {
		out = append(out, wrapToRows(StDim.Render("model stages, explicit: ")+ragtable.StageLine(r.Stages), w)...)
		if w >= narrowW {
			for _, h := range ragtable.StageHints(r.Stages, ragFile(r.StagesFile)) {
				out = append(out, wrapToRows(StDim.Render("  "+h), w)...)
			}
		}
	}
	if w >= narrowW {
		out = append(out, wrapToRows(StDim.Render("search boost: "+strings.Join(r.Boosts, " · ")+" — not configurable yet"), w)...)
	}
	return out
}

// ragFile is a config path as a person says it: its name under their home.
func ragFile(p string) string {
	if p == "" {
		return "the user config file"
	}
	return p
}

// effects is the pane under the table: what each key does to row r.
func (v *ragView) effects(r *proto.RagProjectRow, w int) []string {
	rep := &v.rep
	var out []string
	add := func(key, text string) {
		out = append(out, wrapToRows(stHotKey.Render(key)+"  "+text, w)...)
	}
	if r == nil {
		add("esc", "back")
		return out
	}
	noDir := r.Root == ""
	if noDir {
		add("enter p", StDim.Render(r.Project+": no directory is known for it, so it cannot be indexed or pinned from here (start dun in it once)"))
	} else {
		add("enter", "index "+r.Project+" now: scans its files and queues the changed ones; search sees them as the jobs finish")
		if r.Pinned {
			add("p", "unpin: dund stops indexing it on a schedule; its index stays on disk and sessions in it still index it")
		} else {
			add("p", numfmt.Commaf("pin: dund indexes it at its start and every %d min, for every session; saved in %s", rep.EveryMin, ragFile(rep.CapsFile)))
		}
	}
	base := rep.KeepGlobal
	if base == 0 {
		base = 30
	}
	add("d", numfmt.Commaf("closed sessions' history: %d → %d days for every project; pruned at the next dun start; saved in %s", base, ragNextKeep(base), ragFile(rep.CapsFile)))
	if !noDir {
		add("D", numfmt.Commaf("the same for %s only: %d → %d days; saved in its dun.local.json", r.Project, rep.Keep, ragNextKeep(rep.Keep)))
	}
	if len(r.Sources) > 0 {
		add("1-4", ragSourcesEffect(r, rep))
		add("! @ # $", "the same for every project, in "+ragFile(rep.CapsFile)+": "+ragGlobalSources(rep))
		if n := ragDroppable(r); n != "" {
			add("x", "drop "+n+": deletes those indexes from disk; switching a source on again indexes it from scratch")
		}
	}
	add("r", "read dund again")
	return out
}

// ragSourcesEffect states what keys 1-4 do for project r.
func ragSourcesEffect(r *proto.RagProjectRow, rep *proto.RagProjects) string {
	if r.Root == "" {
		return StDim.Render("sources of " + r.Project + ": no directory is known for it, so its own setting cannot be saved here")
	}
	s := "switch code · docs · sessions · memory for " + r.Project + " (" + ragtable.SourceLine(*r) + "): off = dund stops ingesting it, search and recall skip it, the index stays on disk; saved in its dun.local.json"
	return s + ". memory off acts as DUN_MEMORY=0 for this project (no memory tool or recall), the rest of dund unchanged"
}

// ragGlobalSources is the user file's setting for each source.
func ragGlobalSources(rep *proto.RagProjects) string {
	parts := make([]string, 0, 4)
	for _, n := range []string{"code", "docs", "sessions", "memory"} {
		st := "on"
		if on, ok := rep.SourcesGlobal[n]; ok && !on {
			st = "off"
		}
		parts = append(parts, n+" "+st)
	}
	return strings.Join(parts, " · ")
}

// ragDroppable names the sources of r that are off and keep an index, with
// sizes; "" when there are none.
func ragDroppable(r *proto.RagProjectRow) string {
	var parts []string
	for _, s := range r.Sources {
		if !s.On && s.Bytes > 0 {
			parts = append(parts, s.Name+" ("+numfmt.HumanBytes(s.Bytes)+")")
		}
	}
	return strings.Join(parts, ", ")
}

// ragNextKeep is the step after days, wrapping.
func ragNextKeep(days int) int {
	for _, s := range ragKeepSteps {
		if s > days {
			return s
		}
	}
	return ragKeepSteps[0]
}

func (v *ragView) hint() string {
	if v.width > 0 && v.width < narrowW {
		return "⏎ index · p pin · d D keep · 1-4 src · x drop · esc"
	}
	return "↑/↓ select · enter index now · p pin/unpin · d/D history days · 1-4 sources (! @ # $ every project) · x drop · r read dund · esc back"
}

// ── the model ──

// openRagProjects asks the engine for the table; it opens when it arrives.
func (m *tuiModel) openRagProjects() {
	m.ragWant = true
	if !m.proc.controlCmd("ragprojects", "view") {
		m.ragWant = false
		m.append(StErr.Render("no engine right now — /reconnect first"))
	}
}

// ragPaging is the /rag projects view the pager shows, if it shows one.
func (m *tuiModel) ragPaging() *ragView {
	if !m.paging {
		return nil
	}
	v, _ := m.pg.id.(*ragView)
	return v
}

// noteRagProjects takes the rag_projects event: fresh rows for the open
// screen (the selection stays on its project), the screen this TUI asked
// for, or, with nothing open, the outcome as a line.
func (m tuiModel) noteRagProjects(ev evMsg) tuiModel {
	var rep proto.RagProjects
	b, _ := json.Marshal(map[string]any(ev))
	_ = json.Unmarshal(b, &rep)
	if rep.Rows == nil {
		rep.Rows = []proto.RagProjectRow{}
	}
	if v := m.ragPaging(); v != nil {
		sel := ""
		if r := v.row(m.pg.cur); r != nil {
			sel = r.Project
		}
		v.rep = rep
		if i := slices.IndexFunc(rep.Rows, func(r proto.RagProjectRow) bool { return r.Project == sel }); i >= 0 {
			m.pg.cur = i
		}
		m.pg.cur = min(m.pg.cur, max(0, len(rep.Rows)-1))
		if rep.Message != "" {
			m.flashText, m.flashUntil = rep.Message, time.Now().Add(flashFor)
		}
		m.syncPager()
		return m
	}
	if !m.ragWant {
		if rep.Message != "" {
			m.append(replyLine(rep.Message))
		}
		return m
	}
	m.ragWant = false
	v := &ragView{rep: rep, width: m.vp.Width}
	m.pg = newPager(-1, v)
	if i := slices.IndexFunc(rep.Rows, func(r proto.RagProjectRow) bool { return r.Project == rep.Current }); i >= 0 {
		m.pg.cur = i
	}
	m.paging = true
	m.scr = ragScreen()
	m.syncPager()
	return m
}

// ragSend runs op on the engine and takes the table it answers with.
func (m *tuiModel) ragSend(op string) {
	if !m.proc.controlCmd("ragprojects", strings.TrimSpace("view "+op)) {
		m.flashText, m.flashUntil = "no engine right now — /reconnect first", time.Now().Add(flashFor)
	}
}

// ragKey handles a key of the screen; false: the pager's.
func (m *tuiModel) ragKey(v *ragView, k string) bool {
	r := v.row(m.pg.cur)
	switch k {
	case "r":
		m.ragSend("")
	case "enter":
		if r != nil {
			m.ragSend("index " + r.Project)
		}
	case "p":
		if r != nil {
			op := "pin "
			if r.Pinned {
				op = "unpin "
			}
			m.ragSend(op + r.Project)
		}
	case "d":
		base := v.rep.KeepGlobal
		if base == 0 {
			base = 30
		}
		m.ragSend("keep " + strconv.Itoa(ragNextKeep(base)) + " --global")
	case "D":
		if r != nil {
			m.ragSend("keep " + strconv.Itoa(ragNextKeep(v.rep.Keep)) + " --project " + r.Project)
		}
	case "1", "2", "3", "4", "!", "@", "#", "$":
		if r != nil {
			if op := ragSourceOp(v, r, k); op != "" {
				m.ragSend(op)
			}
		}
	case "x":
		if r != nil && ragDroppable(r) != "" {
			m.ragSend("drop " + r.Project)
		}
	case "space", "right", "l", "left", "h":
		// no rows to open
	default:
		return m.pg.key(k)
	}
	return true
}

// ragSourceOp is the engine operation for source key k on row r: keys 1-4
// flip the source for the project (unset when that equals what every project
// has), ! @ # $ flip it for every project. "" when it cannot be done.
func ragSourceOp(v *ragView, r *proto.RagProjectRow, k string) string {
	i := strings.Index("1234", k)
	global := i < 0
	if global {
		i = strings.Index("!@#$", k)
	}
	if i < 0 || i >= len(r.Sources) {
		return ""
	}
	name := r.Sources[i].Name
	if global {
		on := true
		if g, ok := v.rep.SourcesGlobal[name]; ok {
			on = g
		}
		if on {
			return "source " + name + " off --global"
		}
		return "source " + name + " unset --global"
	}
	if r.Root == "" {
		return ""
	}
	g := true
	if gv, ok := v.rep.SourcesGlobal[name]; ok {
		g = gv
	}
	next := !r.Sources[i].On
	val := map[bool]string{true: "on", false: "off"}[next]
	if next == g {
		val = "unset"
	}
	return "source " + name + " " + val + " --project " + r.Project
}

// ── the screen ──

func ragScreen() *paneScreen {
	return &paneScreen{
		panes: []screenPane{
			{body: viewStatusPane{}, fixed: true},
			{name: "projects", body: ragListPane{}, weight: 1, min: 3},
			{name: "keys", body: ragEffectPane{}, fixed: true},
		},
		focus: 1,
		valid: func(m *tuiModel) bool { return m.ragPaging() != nil },
	}
}

type ragListPane struct{}

func (ragListPane) view(m *tuiModel, w, h int) string { return m.pg.view(w, h) }

func (ragListPane) key(m *tuiModel, msg tea.KeyPressMsg) bool {
	if v := m.ragPaging(); v != nil {
		return m.ragKey(v, msg.String())
	}
	return m.pg.key(msg.String())
}

func (ragListPane) hint(m *tuiModel) string {
	if v := m.ragPaging(); v != nil {
		return StDim.Render(v.hint())
	}
	return ""
}

// ragEffectPane is what each key does to the selected project.
type ragEffectPane struct{}

func (ragEffectPane) lines(m *tuiModel, w int) []string {
	if v := m.ragPaging(); v != nil {
		return v.effects(v.row(m.pg.cur), w)
	}
	return nil
}

func (p ragEffectPane) view(m *tuiModel, w, h int) string {
	rows := p.lines(m, w)
	if len(rows) > h {
		rows = rows[:h]
	}
	return strings.Join(rows, "\n")
}

func (ragEffectPane) key(*tuiModel, tea.KeyPressMsg) bool { return false }
func (ragEffectPane) hint(*tuiModel) string               { return "" }
