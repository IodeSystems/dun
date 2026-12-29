package tui

// ── the activity zone ───────────────────────────────────────────────
//
// The top of the screen is two lines: what you last asked for, and what is
// running because of it.
//
// Background jobs outlive the turn that started them and are silent by
// design. The jobs tool is the MODEL's view of them. This is the human's, and
// without it a job that died in its second second is invisible rather than
// merely idle. A spawned child is a session of its own (6f): /who lists it.
//
// It is a TREE, and the rule is uniform with the rest of the UI: `▸` means
// descendable, → opens and descends, ← ascends. Collapsed it costs one line no
// matter how many jobs exist; descended it is a table you can select in;
// descending again opens a job's output.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/textfmt"
)

// Descent levels within the zone. Focus alone does not expand it — → does,
// which is what makes the affordance mean the same thing here as everywhere
// else on screen.
const (
	actCollapsed = iota
	actList
)

// actMaxRows caps the expanded table and scrolls within it. Jobs accumulate
// for the life of the session, so an unbounded table would eventually be the
// whole screen.
const actMaxRows = 6

// actKey identifies a row across rebuilds: the row slice is rebuilt on every
// event, so a selection stored as an index would walk to a different row
// while you were reading it.
type actKey struct {
	id int
}

// actRow is one thing the session is doing: a job, flattened to one
// shape. Both the collapsed line and the table render from this, so they can
// never disagree about what is happening.
type actRow struct {
	key    actKey
	mark   string
	style  lipgloss.Style
	label  string // "#1 running 2m 6.5kt" — identity and cost
	detail string // what it is doing
	// attn marks a row that will not resolve itself: a job that failed.
	// why says it in words ("job 3 failed
	// (exit 2)"), so the strip never says it by colour alone (actLine).
	attn bool
	why  string
	// recent is the row's last activity: now while it runs, else when it
	// ended. The open table is sorted by
	// it (actRows).
	recent time.Time
	// group is the table's first sort key (actGroup), ahead of recent.
	group int
}

// The open table's groups, in order: what needs the person, what is
// working, what is finished.
const (
	groupAttn    = iota // failed jobs
	groupWorking        // running jobs
	groupDone           // finished jobs
)

// jobRow is one background job as the TUI shows it. Times are UNIX SECONDS
// rather than a pre-computed elapsed: the engine pushes a job on start and on
// finish and not in between, so a duration measured at push time would sit
// frozen on screen for the whole run. The UI ticks its own clock against these.
type jobRow struct {
	id      int
	command string
	log     string
	state   string // running · ok · failed · timeout · error
	bytes   int64
	started int64
	ended   int64
	code    int
	muted   bool
}

func jobRowsFromEvent(ev evMsg) []jobRow {
	raw, _ := ev["jobs"].([]any)
	out := make([]jobRow, 0, len(raw))
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, jobRow{
			id: num(m["id"]), command: str(m["command"]), log: str(m["log"]),
			state: str(m["state"]), bytes: num64(m["bytes"]),
			started: num64(m["started"]), ended: num64(m["ended"]),
			code: num(m["code"]), muted: m["muted"] == true,
		})
	}
	return out
}

// elapsed is how long the job has been going, measured to now while it runs.
func (j jobRow) elapsed(now time.Time) int {
	end := j.ended
	if end == 0 {
		end = now.Unix()
	}
	if j.started == 0 || end < j.started {
		return 0
	}
	return int(end - j.started)
}

// actRows is the jobs as one selectable list.
//
// The open table is most recent activity first (USER 2026-11-04), as of when
// it was opened (actOrder): rows that reorder themselves as states change
// would move under a selection that is already on one. A row that appears
// while it is open goes at the end. The one-line strip, and a table with no
// order taken, is the jobs in id order.
func (m tuiModel) actRows() []actRow {
	rows := m.baseRows()
	if m.actLevel != actList || len(m.actOrder) == 0 {
		return rows
	}
	return orderRows(rows, m.actOrder)
}

// orderRows puts rows in order's sequence, and rows order does not name
// after, as they were.
func orderRows(rows []actRow, order []actKey) []actRow {
	at := make(map[actKey]int, len(order))
	for i, k := range order {
		at[k] = i
	}
	rank := func(r actRow) int {
		if i, ok := at[r.key]; ok {
			return i
		}
		return len(order)
	}
	out := append([]actRow(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// takeActOrder is the open table's order: the rows now, by group (actGroup
// constants) and most recent first within one.
func (m tuiModel) takeActOrder() []actKey {
	tops := m.baseRows()
	sort.SliceStable(tops, func(i, j int) bool {
		if tops[i].group != tops[j].group {
			return tops[i].group < tops[j].group
		}
		return tops[i].recent.After(tops[j].recent)
	})
	order := make([]actKey, len(tops))
	for i, r := range tops {
		order[i] = r.key
	}
	return order
}

// openActList opens the table: its order taken now, the most recent row
// selected.
func (m *tuiModel) openActList() {
	m.actLevel = actList
	m.actOrder = m.takeActOrder()
	if rows := m.actRows(); len(rows) > 0 {
		m.actSel = rows[0].key
		// The row the strip named (actLine), so the keys it gave act on it.
		if lead := leadRow(m.baseRows()); lead != nil && lead.attn {
			m.actSel = lead.key
		}
	}
}

// actHint is the open table's status line. A selected row that needs the
// person says what happened and the keys that act on it.
func (m tuiModel) actHint() string {
	r := m.actSelected()
	if r == nil || !r.attn {
		return StDim.Render("activity  ·  ↑/↓ select · →/enter open · x kill job · c clear done · tab next zone · esc input")
	}
	keys := " · enter log · c clear done"
	return stAsk.Render(r.mark+" "+r.why) + StDim.Render(keys+" · ↑/↓ select · tab next zone · esc input")
}

// baseRows is actRows in id order.
func (m tuiModel) baseRows() []actRow {
	now := time.Now()
	rows := make([]actRow, 0, len(m.jobs))
	for _, j := range m.jobs {
		rows = append(rows, jobActRow(j, now))
	}
	return rows
}

func jobActRow(j jobRow, now time.Time) actRow {
	mark, style, state := "⚙", StTool, j.state
	switch j.state {
	case "running":
	case "ok":
		mark, style = "✓", StDim
	case "failed":
		mark, style, state = "✗", StErr, fmt.Sprintf("failed (exit %d)", j.code)
	case "timeout", "error":
		mark, style = "✗", StErr
	case "killed":
		mark, style = "⏹", StDim
	default:
		mark, style = "·", StDim
	}
	label := fmt.Sprintf("job %d %s", j.id, state)
	if s := j.elapsed(now); s > 0 {
		label += " " + compactDur(s)
	}
	if j.muted {
		label += " muted"
	}
	recent := time.Unix(j.ended, 0)
	if j.ended == 0 {
		recent = now // running, or no end said: treat as active
	}
	group := groupDone
	if j.state == "running" {
		group = groupWorking
	}
	why := ""
	switch j.state {
	case "failed":
		why = fmt.Sprintf("job %d failed (exit %d)", j.id, j.code)
	case "timeout":
		why = fmt.Sprintf("job %d timed out", j.id)
	case "error":
		why = fmt.Sprintf("job %d could not run", j.id)
	}
	if why != "" {
		group = groupAttn
	}
	return actRow{
		key: actKey{id: j.id}, mark: mark, style: style,
		label: label, detail: j.command, recent: recent, group: group,
		attn: why != "", why: why,
	}
}

// activityView is the zone itself: one line collapsed, a scrolling table
// descended. Empty when there is nothing to show, so a session that never
// delegates and never backgrounds a command loses no space to it.
func (m tuiModel) activityView() string {
	rows := m.actRows()
	if len(rows) == 0 || m.w < 20 {
		return ""
	}
	// The table only while the zone has the keys: whatever took the focus
	// away (a question, a click, an edit put back in the composer), the strip
	// is one line again (USER 2026-10-28: it stayed open).
	if m.actLevel == actCollapsed || m.focus != focusActivity {
		return m.actLine(rows)
	}
	return m.actTable(rows)
}

// actLine is the collapsed one-liner: every row's mark and identity, then the
// detail of whichever row most needs reading, clipped to the width.
//
// The `▸` prefix is the affordance, and it means here exactly what it means on
// a docs block in the conversation.
func (m tuiModel) actLine(rows []actRow) string {
	lead := leadRow(rows)
	attn := lead != nil && lead.attn
	glyph, gstyle := "▸ ", StDim
	if attn {
		gstyle = stAsk
	}
	var b strings.Builder
	b.WriteString(gstyle.Render(glyph))
	used := lipgloss.Width(glyph)
	budget := m.w - 1

	shown := rows[:0:0]
	for _, r := range rows {
		if !attn || r.key != lead.key {
			shown = append(shown, r)
		}
	}
	first := true
	if attn {
		// A row that needs the person goes first, in words, with the keys
		// that act on it (USER 2026-11-20: "went red and triangle, but idk
		// why or what I should do?"). A narrow terminal drops the other
		// rows and the command, then the keys after the first ("shift+tab"),
		// then all of them, before it cuts the words.
		to, rest := m.attnKeys(*lead)
		words := lead.mark + " " + lead.why
		var text, keys string
		var cut bool
		for _, k := range []string{" · " + to + rest, " · " + to, ""} {
			keys = k
			if text, cut = fitPlain(words, budget-used-lipgloss.Width(k)); !cut {
				break
			}
		}
		b.WriteString(stAsk.Render(text))
		used += lipgloss.Width(text)
		if keys != "" {
			b.WriteString(StDim.Render(keys))
			used += lipgloss.Width(keys)
		}
		if cut {
			return b.String()
		}
		first = false
	}
	for _, r := range shown {
		seg := r.mark + r.label
		if !first {
			seg = " · " + seg
		}
		first = false
		text, cut := fitPlain(seg, budget-used)
		if text == "" {
			return b.String()
		}
		b.WriteString(r.style.Render(text))
		used += lipgloss.Width(text)
		if cut {
			return b.String()
		}
	}
	if lead != nil && lead.detail != "" {
		text, _ := fitPlain("  ⟩ "+lead.detail, budget-used)
		b.WriteString(StDim.Render(text))
	}
	return b.String()
}

// attnKeys names the keys that reach an attention row from where the focus
// is: to, the key to the jobs table (it opens on that row, openActList);
// then rest, enter, which opens a job's log.
func (m tuiModel) attnKeys(r actRow) (to, rest string) {
	rest = ", enter: log"
	switch m.focus {
	case focusActivity:
		to = "→"
	case focusConvo:
		to = m.keys.label("focus.next")
	default:
		to = m.keys.label("focus.prev")
	}
	if to == "" {
		to = "tab to jobs"
	}
	return to, rest
}

// leadRow is the one row the collapsed line describes in words: attention
// first, then anything running, else nothing.
func leadRow(rows []actRow) *actRow {
	for i := range rows {
		if rows[i].attn {
			return &rows[i]
		}
	}
	for i := range rows {
		if rows[i].mark == "▸" || rows[i].mark == "⚙" {
			return &rows[i]
		}
	}
	return nil
}

// actTable is the descended view: one row per item, a cursor on the selected
// one, scrolled to keep the selection inside actMaxRows.
func (m tuiModel) actTable(rows []actRow) string {
	sel := m.actIndex(rows)
	off := actWindow(sel, len(rows))
	end := off + actMaxRows
	if end > len(rows) {
		end = len(rows)
	}
	out := make([]string, 0, actMaxRows+1)
	head := "▾ " + actCounts(rows)
	if len(rows) > actMaxRows {
		head += fmt.Sprintf("  (%d–%d of %d)", off+1, end, len(rows))
	}
	out = append(out, StDim.Render(head))
	for i := off; i < end; i++ {
		r := rows[i]
		cursor, budget := "  ", m.w-1
		if i == sel {
			cursor = stSel.Render("➤ ")
		}
		lead := r.mark + " "
		body, cut := fitPlain(lead+r.label, budget-2)
		line := cursor + r.style.Render(body)
		if !cut && r.detail != "" {
			d, _ := fitPlain("  "+r.detail, budget-2-lipgloss.Width(body))
			line += StDim.Render(d)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// actWindow keeps the selection inside the visible slice.
func actWindow(sel, n int) int {
	if n <= actMaxRows || sel < 0 {
		return 0
	}
	off := sel - actMaxRows/2
	if off < 0 {
		off = 0
	}
	if off > n-actMaxRows {
		off = n - actMaxRows
	}
	return off
}

func actCounts(rows []actRow) string {
	if len(rows) == 0 {
		return ""
	}
	return textfmt.Plural(len(rows), "job")
}

// actIndex resolves the stored selection key to an index in the current rows,
// falling back to the first row when what was selected has gone.
func (m tuiModel) actIndex(rows []actRow) int {
	for i, r := range rows {
		if r.key == m.actSel {
			return i
		}
	}
	if len(rows) == 0 {
		return -1
	}
	return 0
}

// actMove steps the selection by d rows.
func (m *tuiModel) actMove(d int) {
	rows := m.actRows()
	if len(rows) == 0 {
		return
	}
	i := m.actIndex(rows) + d
	if i < 0 {
		i = 0
	}
	if i >= len(rows) {
		i = len(rows) - 1
	}
	m.actSel = rows[i].key
}

// actSelected is the row the cursor is on, if any.
func (m tuiModel) actSelected() *actRow {
	rows := m.actRows()
	i := m.actIndex(rows)
	if i < 0 {
		return nil
	}
	return &rows[i]
}

// jobByID finds a job row for the detail view.
func (m tuiModel) jobByID(id int) *jobRow {
	for i := range m.jobs {
		if m.jobs[i].id == id {
			return &m.jobs[i]
		}
	}
	return nil
}

// fitPlain truncates a PLAIN (unstyled) string to ONE row of at most n
// columns, adding an ellipsis when it cuts, and reports whether it did.
//
// One row: runs of whitespace, newlines included, become a single space first.
// lipgloss.Width measures a multi-line string by its widest line, so a
// many-line text "fit" untouched and drew every line, pushing the input off
// the screen (USER 2026-11-05).
//
// Styling is applied AFTER, never before: clipping a string that already has
// escape codes in it counts those codes as characters and can leave a colour
// turned on for the rest of the line.
func fitPlain(s string, n int) (string, bool) {
	if n <= 0 {
		return "", true
	}
	if strings.ContainsAny(s, "\n\r\t") {
		s = textfmt.OneLine(s)
	}
	if lipgloss.Width(s) <= n {
		return s, false
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := lipgloss.Width(string(r))
		if used+w > n-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…", true
}

func compactDur(sec int) string { return numfmt.MinSec(sec) }

// num decodes a JSON number, which arrives as float64 through encoding/json.
func num(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

func num64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	}
	return 0
}

// ── focus ───────────────────────────────────────────────────────────

// cycleFocus moves d zones through input → convo → activity → input, in screen
// order from the bottom up. An empty activity zone is skipped rather than
// focused-but-blank, which is what preserves the old two-way tab for every
// session that never delegates.
func (m *tuiModel) cycleFocus(d int) {
	zones := []int{focusInput, focusConvo}
	if len(m.actRows()) > 0 {
		zones = append(zones, focusActivity)
	}
	at := 0
	for i, z := range zones {
		if z == m.focus {
			at = i
		}
	}
	m.setFocus(zones[((at+d)%len(zones)+len(zones))%len(zones)])
}

// setFocus applies the per-zone entry state: the input takes the cursor back,
// the conversation starts on the newest message, and the activity zone opens
// its table with the selection on a row.
//
// Focusing the zone OPENS it (USER 2026-10-23): tab lands on a job
// with the highlight on it, so → or enter goes straight in. It used to land on
// the collapsed one-liner, where nothing visible was selected and the first →
// only unfolded the table. Leaving the zone folds it back to one line.
func (m *tuiModel) setFocus(z int) {
	m.focus = z
	if z != focusActivity {
		m.actLevel = actCollapsed
	}
	switch z {
	case focusInput:
		m.input.Focus()
	case focusConvo:
		m.input.Blur()
		// Always the newest block, not wherever the last visit left off: ←
		// from the input means "what just happened" (USER 2026-10-22).
		m.sel = m.selSkipUp(len(m.convo) - 1)
	case focusActivity:
		m.input.Blur()
		if m.actLevel != actList {
			m.openActList()
		}
	}
}

// actKeys drives the zone: ↑/↓ pick a row, → or enter goes into it. ← is the
// zone's edge: it does nothing — arrows never change the focus zone, tab does (USER
// 2026-10-23). esc still goes home to the input, as it does from the
// conversation. Returns false when the key is not ours.
//
// The `▸`/→/← rule is the whole point: it means the same thing here, on a docs
// block in the conversation, and on a job's output. One affordance, learned
// once.
func (m *tuiModel) actKeys(key string) (tea.Cmd, bool) {
	rows := m.actRows()
	if len(rows) == 0 {
		m.setFocus(focusInput)
		return textinput.Blink, true
	}
	switch key {
	case "up":
		if m.actLevel == actList {
			m.actMove(-1)
		}
		return nil, true
	case "down":
		if m.actLevel == actList {
			m.actMove(1)
		}
		return nil, true
	case "x":
		// Kill the selected job, after a y/n. Only in the table: collapsed,
		// nothing is selected that you can see.
		if m.actLevel == actList {
			m.actKill()
		}
		return nil, true
	case "c":
		// Drop every finished job from the list (the engine does it, for
		// every client). Running jobs stay.
		if m.actLevel == actList {
			if m.engineLacks("jobs", []string{"clear"}) {
				m.append(warnLine(m.engineOldLine("jobs", []string{"clear"})))
			} else {
				m.killJobsCmd("jobs clear")
			}
		}
		return nil, true
	case "right", "enter":
		if m.actLevel == actCollapsed {
			m.openActList()
			return nil, true
		}
		return m.actDescend(), true
	case "left":
		return nil, true
	case "esc":
		m.setFocus(focusInput)
		return textinput.Blink, true
	}
	return nil, false
}

// actDescend opens the selected row: a job shows its command and its log.
func (m *tuiModel) actDescend() tea.Cmd {
	row := m.actSelected()
	if row == nil {
		return nil
	}
	// A job opens in its own view, in the conversation pane's place: the
	// command on top, the log as a tail panel under it (jobview.go).
	return m.openJobView(row.key.id)
}

// jobLogTail bounds how much of a log the job view keeps (jobview.go). A
// build log can be tens of megabytes and the failure is always at the bottom.
const jobLogTail = 256 * 1024
