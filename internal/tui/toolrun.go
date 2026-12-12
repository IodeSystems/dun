package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/cellbuf"

	"github.com/iodesystems/dun/internal/textfmt"
)

// Tool runs: the tool calls of a turn, and the thinking between them, are ONE
// bounded box (box.go) that only ever grows.
//
//	⚙ 5 steps — exec ×4, notes · project notes · 1 failed · thought 12s    ↑ 40 more
//	│ ✻ the overlay is read first  (2s, 40 words)
//	│ ✓ $ go test ./...  → ✓ 12 lines · ok
//	│ ✻ checking the build  (1s…, 12 words)
//
// Every new thought or call is APPENDED inside the box; nothing above it is
// removed or shrunk while the run is on screen (the no-screen-jump rule —
// tested as a property over mixed event streams, see noshrink_test.go). A
// thought is one line (thoughtLine), live and finished, unless the person
// unfolded thinking (ctrl+x t, thinking.go): then it is open as the sketch
// shows. The header carries the summary and changes in place.
//
// A run is OPEN while it is the last block and the round's reply has not
// begun: thoughts and calls go into it. A reply, a user message, a
// notification — anything appended after it — ends it, and the next call
// starts a new run. The first call of a run takes over the thinking box just
// above it, if there is one: the thought becomes the run's first item, in
// the same place, so the box only grows.
//
// Enter opens the run in the pager as a tree, a node per thought and per
// call; "i" on a call node opens it in the inspector.

// runItem is one thing in a run: a call, or a round's thinking.
type runItem struct {
	tool   string
	args   map[string]any
	result string
	done   bool   // the result arrived
	failed bool   // it was a failure (toolFailed)
	warned bool   // it succeeded with a caveat (toolWarned), e.g. an incomplete node_edit
	head   string // the call and its one-line preview, styled
	// preview is the result's one-line preview alone ("  → …"), for a
	// narrow pane, where it takes rows of its own (callPreviewRows).
	preview string
	output  string // the renderer's styled output, for the pager
	think   *thinkBlock
	wrap    boxState // a thought's wrapped rows (box.go's line-at-a-time cache)
	callID  string   // the call's id: its tool_result names it (dun/toolevents.go)
	// show is the call's title_for_user, the model's line for the person
	// watching (dun/titleforuser.go): the call's line in the box when set, as
	// a thought shows its title; the call itself is in the pager. "" for
	// none.
	show string
	// diff is the diff of the files the call changed, from the result's
	// edits (editsDiff); "" for none, or for a result that is a diff itself.
	diff string
}

type toolRun struct {
	items []*runItem
	open  bool // still taking calls and thoughts
	// interrupted: the user stopped the turn while this run was open.
	interrupted bool
	ver         int // bumped on every change, the key of the rows cache

	rows    []string // the box body as of rowsVer at rowsW
	rowsVer int
	rowsW   int
}

// toolWarned reads whether a successful result carries a caveat the call mark
// should show (OK, but): a node_edit that landed incomplete or unvalidated.
func toolWarned(tool, result string) bool {
	if tool == "node_edit" {
		return nodeEditWarned(result)
	}
	return false
}

// toolFailed reads whether a result is a failure: exec's own exit marker, or
// the ERROR the dispatcher returns for a call that never ran.
func toolFailed(tool, result string) bool {
	if tool == "exec" {
		if _, failed := execExitMarker(result); failed {
			return true
		}
	}
	r := strings.TrimSpace(result)
	return strings.HasPrefix(r, "ERROR") || strings.HasPrefix(r, "error:")
}

// summary is the run's header: count, tools by name with counts (most used
// first), failures, and how long it spent thinking.
func (r *toolRun) summary() string {
	counts := map[string]int{}
	failed := 0
	var thought time.Duration
	for _, it := range r.items {
		if it.think != nil {
			switch {
			case it.think.live:
				thought += time.Since(it.think.start)
			case !it.think.end.IsZero():
				thought += it.think.end.Sub(it.think.start)
			}
			continue
		}
		counts[it.tool]++
		if it.failed {
			failed++
		}
	}
	names := make([]string, 0, len(counts))
	for n := range counts {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = toolLabel(n)
		if counts[n] > 1 {
			parts[i] += fmt.Sprintf(" ×%d", counts[n])
		}
	}
	// Neutral: the green is for ✓ alone, so a run's rows do not outrank the
	// answer under them (run 4).
	s := fmt.Sprintf("⚙ %s — %s", textfmt.Plural(len(r.items), "step"), strings.Join(parts, ", "))
	if thought > 0 {
		s += StDim.Render(" · thought " + thinkDur(thought))
	}
	if failed > 0 {
		s += StErr.Render(fmt.Sprintf(" · %d failed", failed))
	}
	if r.interrupted {
		s += StDim.Render(" · ⏹ interrupted")
	}
	return s
}

// line is an item as a single line, for the tree's heads and the plain text.
func (it *runItem) line(width int) string {
	if it.think != nil {
		return thinkHeader(it.think)
	}
	mark := "✓ "
	switch {
	case !it.done:
		mark = "… "
	case it.failed:
		mark = "✗ "
	}
	if it.show != "" {
		return mark + it.show + " — " + callText(it.tool, it.args, width)
	}
	return mark + callText(it.tool, it.args, width)
}

// callHead is a call's line before its outcome: its title_for_user when it
// has one, else its short form (callText).
func (it *runItem) callHead() string {
	if it.show != "" {
		return it.show
	}
	return callText(it.tool, it.args, previewClip)
}

// boxRows is the run's box body at width w, a step per line:
//
//	✻ the overlay is read before the project file  (2s, 60 words)
//	✗ $ go test ./internal/...  → ✗ 2 failed
//	    config_test.go:41: want 3 layers, got 2
//	✓ read ×4: a.go, b.go, c.go, d.go
//	▾ ✻ thinking… 1s · 12 words
//	  the live thought's text, all of it; the box shows its tail
//
// Finished calls are one line (a failure keeps up to two lines of its
// error). A thought is its headline (thoughtLine), or open as drawn above
// when unfolded. The box windows the tail of this.
func (r *toolRun) boxRows(w int) []string {
	if r.rows != nil && r.rowsVer == r.ver && r.rowsW == w && !r.live() {
		return r.rows
	}
	rows := r.rows[:0]
	lw := max(1, w-2)
	for k := 0; k < len(r.items); k++ {
		it := r.items[k]
		switch {
		case it.think != nil && it.think.full:
			rows = append(rows, "  "+StDim.Render("▾ "+thinkHeader(it.think)))
			it.wrap.wrapBody(thinkBody(it.think, max(1, w-4)), w, "    ")
			rows = append(rows, it.wrap.rows...)
		case it.think != nil:
			rows = append(rows, "  "+thoughtLine(it.think, lw))
		default:
			if n := groupLen(r.items[k:]); n > 1 {
				rows = append(rows, "  "+groupLine(r.items[k:k+n], lw))
				k += n - 1
				continue
			}
			rows = append(rows, "  "+fitRow(callLine(it), lw))
			if it.done && it.failed {
				for _, ln := range failLines(it) {
					rows = append(rows, "      "+fitRow(StErr.Render(ln), max(1, w-6)))
				}
			}
		}
	}
	r.rows, r.rowsVer, r.rowsW = rows, r.ver, w
	return rows
}

// live says the run's last step is a thought still streaming.
func (r *toolRun) live() bool {
	n := len(r.items)
	return n > 0 && r.items[n-1].think != nil && r.items[n-1].think.live
}

// callMark is a call's status glyph, in its colour: … running, ✓, ✗ failed,
// ⚠ done with a caveat (OK, but).
func callMark(it *runItem) string {
	switch {
	case it.done && it.failed:
		return StErr.Render("✗ ")
	case it.done && it.warned:
		return stNote.Render("⚠ ")
	case it.done:
		return StTool.Render("✓ ")
	}
	return StDim.Render("… ")
}

// callLine is a call: its mark, short form and outcome preview.
func callLine(it *runItem) string {
	mark := callMark(it)
	if it.head != "" {
		return mark + it.head
	}
	return mark + it.callHead()
}

// narrowCall is the widest pane on which a one-call run puts its result's
// preview on rows of its own, under the call: on a phone the call and the
// preview on one row left the preview three words ("→ Notes: keep the…").
const narrowCall = 60

// callPreviewRows is the preview on up to two rows of its own, from column
// 2, wrapped at a word; the second ends in an ellipsis when there is more.
func callPreviewRows(preview string, w int) []string {
	plain := ansi.Strip(preview)
	at := strings.Index(plain, "→ ")
	if at < 0 || strings.TrimSpace(plain[:at]) != "" {
		return nil
	}
	start := ansi.StringWidth(plain[:at]) + 2
	body := ansi.Cut(preview, start, ansi.StringWidth(preview))
	if strings.TrimSpace(ansi.Strip(body)) == "" {
		return nil
	}
	lines := strings.Split(cellbuf.Wrap(body, max(1, w-4), ""), "\n")
	if len(lines) > 2 {
		lines[1] = fitText(lines[1]+" "+lines[2], max(1, w-4))
		lines = lines[:2]
	}
	rows := []string{StDim.Render("  → ") + lines[0]}
	for _, l := range lines[1:] {
		rows = append(rows, "    "+l)
	}
	return rows
}

// failLines are up to two lines of a failed call's error.
func failLines(it *runItem) []string {
	if it.tool == "eval" {
		return evalFailLines(it.result)
	}
	lines := meaningfulLines(it.result)
	if n := len(lines); n > 0 && strings.HasPrefix(lines[n-1], "[exit:") {
		lines = lines[:n-1]
	}
	if len(lines) > 2 {
		lines = lines[len(lines)-2:]
	}
	return lines
}

// callTarget is what a call was about, short: exec's command, or a tool's
// only argument. "" when it is not short enough to group.
func callTarget(it *runItem) string {
	var v string
	switch {
	case it.tool == "exec":
		v, _ = it.args["command"].(string)
	case len(it.args) == 1:
		for _, a := range it.args {
			v = argInline(a)
		}
	default:
		return ""
	}
	v = textfmt.OneLine(v)
	if v == "" || len(v) > 30 {
		return ""
	}
	return v
}

// groupLen is how many calls at the head of items group into one line:
// consecutive finished, successful calls of one tool with short targets.
func groupLen(items []*runItem) int {
	n := 0
	for _, it := range items {
		if it.think != nil || !it.done || it.failed || it.tool != items[0].tool || callTarget(it) == "" {
			break
		}
		n++
	}
	return n
}

// groupLine is a group of calls as one line: `✓ read ×4: a.go, b.go, …`.
// A group whose calls carry title_for_user shows the latest one, as a
// thought shows its latest title, the tool and count after it:
// `✓ Checking the tests' fixtures · read ×4`.
func groupLine(items []*runItem, w int) string {
	if show := latestShow(items); show != "" {
		tail := " · " + groupLabel(items[0].tool) + fmt.Sprintf(" ×%d", len(items))
		s, _ := fitPlain(show, max(1, w-2-len([]rune(tail))))
		return StTool.Render("✓ ") + s + stSecondary.Render(tail)
	}
	label := groupLabel(items[0].tool) + fmt.Sprintf(" ×%d: ", len(items))
	ts := make([]string, len(items))
	for i, it := range items {
		ts[i] = callTarget(it)
	}
	list, _ := fitPlain(strings.Join(ts, ", "), max(1, w-2-len([]rune(label))))
	return StTool.Render("✓ ") + label + stSecondary.Render(list)
}

// groupLabel is a group's tool as its line names it: $ for exec, a file
// tool's bare name (read ×4: a.go, …), else its label.
func groupLabel(tool string) string {
	switch {
	case tool == "exec":
		return "$"
	case isFileTool(tool):
		return strings.TrimPrefix(tool, filePrefix)
	}
	return toolLabel(tool)
}

// latestShow is the last title_for_user among items, "" when none has one.
func latestShow(items []*runItem) string {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].show != "" {
			return items[i].show
		}
	}
	return ""
}

// fitRow fits a styled row to w columns by the one rule (fitText): it ends
// at a word with an ellipsis, never mid-word at the edge — a tool call's
// result cut at 48 columns read "→ Notes: keep the greet".
func fitRow(s string, w int) string { return fitText(s, max(1, w)) }

// single is the run's one call when that is all it has: it is drawn as that
// call's line alone, with no summary over it (one call said once). A second
// step turns the line into the summary, the call one row below it.
func (r *toolRun) single() *runItem {
	if len(r.items) == 1 && r.items[0].think == nil {
		return r.items[0]
	}
	return nil
}

// singleHead and singleRows are a one-call run as a box: the call's line as
// the head, and a failure's lines under it.
func (r *toolRun) singleHead(it *runItem) string {
	s := callLine(it)
	if r.interrupted {
		s += StDim.Render(" · ⏹ interrupted")
	}
	return s
}

func singleRows(it *runItem, w int) []string {
	if !it.done || !it.failed {
		return nil
	}
	var rows []string
	for _, ln := range failLines(it) {
		rows = append(rows, "    "+fitRow(StErr.Render(ln), max(1, w-4)))
	}
	return rows
}

// plain is the run as text, for search and the screen dump.
func (r *toolRun) plain() string {
	if it := r.single(); it != nil {
		return it.line(80)
	}
	lines := []string{stripANSI(r.summary())}
	for _, it := range r.items {
		lines = append(lines, it.line(80))
		if it.think != nil {
			lines = append(lines, strings.TrimSpace(it.think.text))
		}
	}
	return strings.Join(lines, "\n")
}

// runPage is the run as a tree for the pager.
func (r *toolRun) page() pageDoc {
	doc := pageDoc{title: stripANSI(r.summary())}
	for _, it := range r.items {
		n := pageNode{head: it.line(200), err: it.failed}
		if it.think != nil {
			n.body = strings.TrimSpace(it.think.text)
			n.style = &stSecondary
		} else {
			// The status in the glyph's colour alone; the call in the
			// default foreground (USER 2026-11-19: it was all green).
			n.glyph, n.head = callMark(it), callText(it.tool, it.args, 200)
			n.style = &stPlain
			if it.tool == "exec" {
				args, output := it.args, it.output
				if cmd, _ := args["command"].(string); cmd != "" {
					if _, rest := execCdPrefix(cmd); rest != cmd {
						n.head = callText("exec", map[string]any{"command": rest}, 200)
					}
				}
				n.rows = func(w int) []string { return execStepRows(args, output, w) }
			} else {
				// The call in its own form and the result as its renderer
				// draws it (stepbody.go); a failure's result in red.
				tool, args, result, diff, output, failed := it.tool, it.args, it.result, it.diff, it.output, it.failed
				n.rows = func(w int) []string { return stepRows(tool, args, result, diff, output, failed, w) }
			}
			n.body = stepText(it.tool, it.args, it.result, it.diff, it.output, it.failed)
			n.insp = &inspSource{name: it.tool, input: argFull(it.args), output: it.result}
		}
		doc.nodes = append(doc.nodes, n)
	}
	return doc
}

// ── the model's side ───────────────────────────────────────────────

// openRun is the index of the run still taking items, or -1: the last block,
// if it is a run that has not been ended.
func (m *tuiModel) openRun() int {
	if n := len(m.convo); n > 0 && m.convo[n-1].run != nil && m.convo[n-1].run.open {
		return n - 1
	}
	return -1
}

// touchRun marks run entry i changed.
func (m *tuiModel) touchRun(i int) {
	e := &m.convo[i]
	e.run.ver++
	e.collapsed = e.run.plain()
	e.invalidateWrap()
}

// runEntry makes a run block.
func runEntry(items ...*runItem) convoEntry {
	e := convoEntry{run: &toolRun{items: items, open: true}, box: &boxState{follow: true}}
	e.collapsed = e.run.plain()
	return e
}

// runAddCall appends a call to the open run, or starts one — taking over the
// finished thinking box just above, if there is one, in place. It returns the
// run's index.
func (m *tuiModel) runAddCall(tool string, args map[string]any, callID, show string) int {
	it := &runItem{tool: tool, args: args, callID: callID, show: show}
	if i := m.openRun(); i >= 0 {
		m.convo[i].run.items = append(m.convo[i].run.items, it)
		m.touchRun(i)
		return i
	}
	if n := len(m.convo); n > 0 && m.convo[n-1].think != nil && !m.convo[n-1].think.live {
		e := &m.convo[n-1]
		t := e.think
		th := &runItem{think: t}
		r := &toolRun{items: []*runItem{th, it}, open: true}
		if m.paging && m.pg.id == any(t) {
			m.pg.id = r // the pager follows the block it was reading
		}
		e.think, e.run = nil, r
		m.touchRun(n - 1)
		return n - 1
	}
	m.convo = append(m.convo, runEntry(it))
	return len(m.convo) - 1
}

// findCall is the block holding call id — a run (and the call's item in it)
// or a carried message's box (item nil) — or -1. Paired by the id the engine
// gives both events; nothing is guessed.
//
// An id of "" is an event log from before call ids (a trace of an older
// engine): the FALLBACK pairs it with the newest pending call of the same
// tool, as the TUI used to. Only that case.
func (m *tuiModel) findCall(id, tool string) (int, *runItem) {
	for i := len(m.convo) - 1; i >= 0; i-- {
		e := &m.convo[i]
		if e.msg != nil && !e.msg.done && (e.callID == id || id == "" && e.callID == "") {
			return i, nil
		}
		if e.run == nil {
			continue
		}
		for k := len(e.run.items) - 1; k >= 0; k-- {
			it := e.run.items[k]
			if it.think != nil || it.done {
				continue
			}
			if it.callID == id && (id != "" || it.tool == tool) {
				return i, it
			}
		}
	}
	return -1, nil
}

// callResult gives call id its result, in its run or its message's box; a
// result with no call seen is shown on its own. failed is the engine's
// is_error; nil (an event log from before it) reads the result.
func (m *tuiModel) callResult(id, tool, result string, failed *bool, edits []any) {
	i, it := m.findCall(id, tool)
	if i >= 0 && it == nil {
		m.convo[i].msg.setResult(result)
		m.touchMsg(i)
		return
	}
	if it == nil {
		i = m.runAddCall(tool, nil, id, "")
		items := m.convo[i].run.items
		it = items[len(items)-1]
	}
	preview, body := renderToolResult(renderCtx{tool: it.tool, args: it.args, result: result, width: m.vp.Width})
	it.result, it.done, it.output = result, true, body
	if failed != nil {
		it.failed = *failed
	} else {
		it.failed = toolFailed(it.tool, result)
	}
	// The edits the engine recorded are the call's diff when the result is
	// not one: a write of a section, a node or the plan file answers
	// in words.
	if d := editsDiff(edits); d != "" && !it.failed && !isDiff(result) {
		it.diff, it.output = d, colorizeDiff(d)
		preview = StDim.Render("  → ") + stSecondary.Render(diffStat(d))
	}
	it.warned = !it.failed && toolWarned(it.tool, result)
	it.preview = strings.ReplaceAll(preview, "\n", " ")
	it.head = it.callHead() + it.preview
	m.touchRun(i)
}

// addCall shows a call as it starts: a message to another agent in its own
// box (agentmsg.go), anything else in the run's (toolrun.go).
func (m *tuiModel) addCall(tool, id string, args map[string]any, show string) {
	if a := carriedMsg(tool, args); a != nil {
		i := m.addMsg(a)
		m.convo[i].callID = id
		return
	}
	m.runAddCall(tool, args, id, show)
}

// endRun ends the open run, if any: the round's reply began, or the turn did.
func (m *tuiModel) endRun() {
	if i := m.openRun(); i >= 0 {
		m.convo[i].run.open = false
		m.touchRun(i)
	}
}
