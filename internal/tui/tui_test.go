package tui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/cellbuf"
)

// discardWC is a stand-in engine stdin: answers/sends go nowhere.
type discardWC struct{}

func (discardWC) Write(p []byte) (int, error) { return len(p), nil }
func (discardWC) Close() error                { return nil }

// resized puts the model through a real WindowSizeMsg. Setting m.w/m.h by hand
// leaves the conversation pane at width 0, which wraps every block to a single
// column — a state the app never reaches (test helper).
func resized(m tuiModel, w, h int) tuiModel {
	nm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return nm.(tuiModel)
}

// convoText joins the visible text of every block (test helper).
func convoText(m tuiModel) string {
	parts := make([]string, len(m.convo))
	for i, e := range m.convo {
		parts[i] = e.view()
	}
	return strings.Join(parts, "\n")
}

// fullText returns all conversation blocks plus the streaming cursor text
// (markdown-rendered), joined by newlines (test helper).
func fullText(m tuiModel) string {
	blocks := make([]string, 0, len(m.convo)+1)
	for _, e := range m.convo {
		blocks = append(blocks, e.view())
	}
	if m.cur != "" {
		blocks = append(blocks, m.curAnswer(max(1, m.vp.Width-1)))
	}
	return strings.Join(blocks, "\n")
}

// bufCloser wraps an io.Writer as an io.WriteCloser (Close is a no-op).
type bufCloser struct{ io.Writer }

func (bufCloser) Close() error { return nil }

func key(m tuiModel, k tea.Msg) tuiModel {
	busy := m.busy
	nm, _ := m.Update(k)
	m = nm.(tuiModel)
	if m.proc != nil {
		if e, ok := m.proc.stdin.(*echoWC); ok {
			m = e.echo(m, busy)
		}
	}
	return m
}

// echoWC is a fake engine's stdin: it records the commands the TUI writes,
// and key() answers each with the events the engine sends back — the `user`
// echo (queued when a turn was running) and `answered`.
type echoWC struct{ buf bytes.Buffer }

func (e *echoWC) Write(p []byte) (int, error) { return e.buf.Write(p) }
func (e *echoWC) Close() error                { return nil }

func (e *echoWC) echo(m tuiModel, busy bool) tuiModel {
	sc := bufio.NewScanner(&e.buf)
	for sc.Scan() {
		var c map[string]any
		if json.Unmarshal(sc.Bytes(), &c) != nil {
			continue
		}
		switch c["type"] {
		case "user":
			if busy {
				m = m.feed(evMsg{"type": "user", "content": c["content"], "queued": true})
			} else {
				m = m.feed(evMsg{"type": "user", "content": c["content"]})
			}
		case "answer":
			m = m.feed(evMsg{"type": "answered", "value": c["value"]})
		}
	}
	e.buf.Reset()
	return m
}

var (
	kTab   = tea.KeyPressMsg{Code: tea.KeyTab}
	kUp    = tea.KeyPressMsg{Code: tea.KeyUp}
	kDown  = tea.KeyPressMsg{Code: tea.KeyDown}
	kEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	kN     = runesKey([]rune("n"))
	kCtrlD = tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	kSlash = runesKey([]rune("/"))
	kEsc   = tea.KeyPressMsg{Code: tea.KeyEscape}
	kRight = tea.KeyPressMsg{Code: tea.KeyRight}
	kLeft  = tea.KeyPressMsg{Code: tea.KeyLeft}
)

func typeStr(m tuiModel, s string) tuiModel {
	for _, r := range s {
		m = key(m, runesKey([]rune{r}))
	}
	return m
}

// vtui is a virtual TUI for testing rendering without a real terminal.
// It lets you set dimensions (e.g. phone size 40x15), feed events and keys,
// and read back the rendered output as plain text (ANSI stripped).
type vtui struct {
	m    tuiModel
	w, h int
}

// newVtui creates a virtual TUI at the given dimensions.
// Pass w=0, h=0 for defaults (80x24).
func newVtui(w, h int) *vtui {
	if w == 0 {
		w = 80
	}
	if h == 0 {
		h = 24
	}
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	v := &vtui{m: m, w: w, h: h}
	v.resize(w, h)
	return v
}

// resize sets the terminal dimensions and triggers a layout refresh.
func (v *vtui) resize(w, h int) {
	v.w, v.h = w, h
	nm, _ := v.m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	v.m = nm.(tuiModel)
}

// event feeds a JSON event (as map) into the model through Update — the same
// door the engine's events come in by. Calling handleEvent directly skips the
// per-message layout sync that Update does, which is how a frame that overdrew
// the terminal by one row stayed invisible to these tests.
func (v *vtui) event(ev map[string]any) {
	syncSim(v.m)
	nm, _ := v.m.Update(evMsg(ev))
	v.m = nm.(tuiModel)
	if ts := simAfter(v.m.proc, evMsg(ev)); ts != nil { // the engine's turn_state after it
		nm, _ = v.m.Update(ts)
		v.m = nm.(tuiModel)
	}
}

// send simulates the user typing a message and pressing enter.
func (v *vtui) send(msg string) {
	v.m = typeStr(v.m, msg)
	v.m = key(v.m, kEnter)
	v.event(map[string]any{"type": "user", "content": msg}) // the engine's echo
}

// view returns the full rendered output with ANSI codes stripped.
func (v *vtui) view() string {
	return stripANSI(v.m.View().Content)
}

// convo returns the conversation text (block views joined by newlines, ANSI stripped).
func (v *vtui) convo() string {
	return stripANSI(convoText(v.m))
}

// model returns the underlying tuiModel for direct inspection.
func (v *vtui) model() tuiModel {
	return v.m
}

// setScrollPin directly controls the scroll pin state (test helper).
func (v *vtui) setScrollPin(pinned bool) {
	v.m.scrollPinned = pinned
}

// setYOffset directly sets the viewport scroll offset (test helper).
func (v *vtui) setYOffset(y int) {
	v.m.vp.SetYOffset(y)
}

// TestTUI_EventHandling drives the model's event logic directly (no terminal):
// the ready→token→tool_call→done sequence must build the conversation and clear
// the busy/starting flags correctly.
func TestTUI_EventHandling(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	if !m.starting {
		t.Fatal("model should start in the 'starting' state")
	}

	m = m.feed(evMsg{"type": "ready", "tools": []any{"node_query", "eval", "search"}})
	if m.starting {
		t.Fatal("ready should clear starting")
	}
	if len(m.tools) != 3 {
		t.Fatalf("tools not captured: %v", m.tools)
	}

	// A turn: streamed tokens accumulate; a tool call flushes the streamed text.
	m.busy = true
	m = m.feed(evMsg{"type": "token", "text": "look"})
	m = m.feed(evMsg{"type": "token", "text": "ing…"})
	if m.cur != "looking…" {
		t.Fatalf("tokens should accumulate into cur, got %q", m.cur)
	}
	m = m.feed(evMsg{"type": "tool_call", "tool": "node_query", "args": map[string]any{"selector": "x"}})
	if m.cur != "" {
		t.Fatal("tool_call should flush the streamed text")
	}
	// Without colour: glamour styles each word apart, so escapes split the
	// words in any style but notty (render.go mdStyle, a process global).
	joined := stripANSI(convoText(m))
	if !strings.Contains(joined, "looking…") || !strings.Contains(joined, "node query") {
		t.Fatalf("conversation missing streamed text or tool line: %q", joined)
	}

	m = m.feed(evMsg{"type": "token", "text": "done reading"})
	m = m.feed(evMsg{"type": "done"})
	if m.busy {
		t.Fatal("done should clear busy")
	}
	if m.cur != "" {
		t.Fatal("done should flush cur")
	}
	if !strings.Contains(stripANSI(convoText(m)), "done reading") {
		t.Fatal("final streamed text not finalized")
	}
}

// Tab toggles pane focus; in convo focus ↑/↓ move the message selection.
func TestTUI_FocusToggleAndSelection(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m.convo = []convoEntry{{collapsed: "m1"}, {collapsed: "m2"}, {collapsed: "m3"}}

	m = key(m, kTab)
	if m.focus != focusConvo {
		t.Fatal("tab should focus the conversation")
	}
	if m.sel != 2 {
		t.Fatalf("focusing convo should select the last message, got %d", m.sel)
	}
	m = key(m, kUp)
	m = key(m, kUp)
	if m.sel != 0 {
		t.Fatalf("↑ should move selection up, got %d", m.sel)
	}
	m = key(m, kUp) // clamps at 0
	if m.sel != 0 {
		t.Fatalf("selection should clamp at 0, got %d", m.sel)
	}
	m = key(m, kDown)
	if m.sel != 1 {
		t.Fatalf("↓ should move selection down, got %d", m.sel)
	}
	m = key(m, kTab)
	if m.focus != focusInput {
		t.Fatal("tab should return focus to the input")
	}
}

// Typing on the text row answers straight away — the row is a text field, and
// having to press enter to wake it up is the bug this covers. Note `n`, which
// starts a detail on an option row, has to type an "n" here instead.
func TestTUI_AskCustomRowTypesWithoutEnter(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &echoWC{}}, "/ws")
	m = m.feed(evMsg{"type": "ask", "question": "Which?", "options": []any{"A", "B"}})
	m = key(m, kDown)
	m = key(m, kDown) // past B, onto the text row
	if m.askSel != m.askTextRow() || !m.onAskText() {
		t.Fatalf("expected the text row highlighted, got sel=%d of %d options", m.askSel, len(m.askOptions))
	}
	// The row says what it is for, in the list itself.
	if !strings.Contains(stripANSI(m.askPanel()), "type an answer…") {
		t.Errorf("the text row should be in the list:\n%s", m.askPanel())
	}

	m = key(m, kN) // a plain letter: every printable key types
	if m.noting {
		t.Fatal("`n` on the text row types an n; it must not start a detail")
	}
	if m.askField.Value() != "n" {
		t.Fatalf("the keystroke must type into the row, got %q", m.askField.Value())
	}
	m = typeStr(m, "ope")
	if m.askField.Value() != "nope" {
		t.Fatalf("typing should continue into the row, got %q", m.askField.Value())
	}
	// In the list, not in a field below it: the row holds the words.
	if p := strings.Split(stripANSI(m.askPanel()), "\n"); len(p) != 3 || !strings.Contains(p[2], "› nope") {
		t.Errorf("the words should be on the text row, the panel three rows:\n%s", m.askPanel())
	}
	m = key(m, kEnter)
	if m.asking {
		t.Fatal("enter should send the custom answer")
	}
	if !strings.Contains(convoText(m), "nope") {
		t.Fatalf("custom answer not echoed: %v", m.convo)
	}
}

// Arrow keys still navigate: the text row takes TEXT, not the UI keys, so
// a user can arrow onto it and back off without getting stuck in a field.
func TestTUI_AskCustomRowStillNavigable(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = m.feed(evMsg{"type": "ask", "question": "Which?", "options": []any{"A", "B"}})
	m = key(m, kDown)
	m = key(m, kDown)
	m = typeStr(m, "half")
	if !m.onAskText() {
		t.Fatalf("setup: sel=%d", m.askSel)
	}
	m = key(m, kUp)
	if m.askSel != 1 || m.onAskText() || m.askField.Value() != "half" {
		t.Fatalf("↑ off the text row should just move and keep the words: sel=%d text=%q", m.askSel, m.askField.Value())
	}
}

// The ask picker: ↑/↓ choose an option, ctrl+d attaches a detail, enter sends
// "<option> — <detail>".
func TestTUI_AskPickerOptionWithNote(t *testing.T) {
	proc := &dunProc{stdin: &echoWC{}}
	m := newTUIModel(proc, "/ws")
	m = m.feed(evMsg{"type": "ask", "question": "Which?", "options": []any{"A", "B"}})
	if !m.asking || len(m.askOptions) != 2 || m.askSel != 0 {
		t.Fatalf("ask not set up: asking=%v opts=%v sel=%d", m.asking, m.askOptions, m.askSel)
	}
	m = key(m, kDown) // select "B"
	if m.askSel != 1 {
		t.Fatalf("↓ should select option 1, got %d", m.askSel)
	}
	m = key(m, kCtrlD) // start a detail
	if !m.noting {
		t.Fatal("ctrl+d should start a detail")
	}
	m.input.SetValue("fast")
	m = key(m, kEnter) // confirm the detail
	if m.noting || m.askNote != "fast" {
		t.Fatalf("detail not captured: noting=%v note=%q", m.noting, m.askNote)
	}
	m = key(m, kEnter) // send the option
	if m.asking {
		t.Fatal("selecting an option should end asking")
	}
	if !strings.Contains(convoText(m), "B — fast") {
		t.Fatalf("answer not echoed with detail: %v", m.convo)
	}
}

// A no-options ask (free-text question) drops STRAIGHT into text entry: the
// user can type immediately without first pressing enter on a "custom" row.
// Regression for a session where the model asked with no options and typing an
// answer was inert.
func TestTUI_AskNoOptionsFreeText(t *testing.T) {
	proc := &dunProc{stdin: &echoWC{}}
	m := newTUIModel(proc, "/ws")
	m = m.feed(evMsg{"type": "ask", "question": "What is your favorite color?", "options": nil})
	if !m.asking || len(m.askOptions) != 0 {
		t.Fatalf("expected a no-options ask, got opts=%v", m.askOptions)
	}
	if !m.onAskText() {
		t.Fatal("no-options ask should give the text row the keys immediately")
	}
	// Type without pressing enter first — this was the bug (inert typing).
	m = typeStr(m, "blue")
	if m.askField.Value() != "blue" {
		t.Fatalf("typing should reach the text row, got %q", m.askField.Value())
	}
	m = key(m, kEnter)
	if m.asking {
		t.Fatal("enter should send the free-text answer")
	}
	if !strings.Contains(convoText(m), "blue") {
		t.Fatalf("answer not echoed: %v", m.convo)
	}
}

// multi:true → enter toggles the highlighted option (space is a typed char, not
// a toggle), and a trailing "✓ done" row submits the joined set.
func TestTUI_AskMultiSelect(t *testing.T) {
	proc := &dunProc{stdin: &echoWC{}}
	m := newTUIModel(proc, "/ws")
	m = m.feed(evMsg{"type": "ask", "question": "Which?", "options": []any{"A", "B", "C"}, "multi": true})
	if !m.askMulti || len(m.askChecked) != 3 {
		t.Fatalf("multi ask not set up: multi=%v checked=%v", m.askMulti, m.askChecked)
	}
	m = key(m, kEnter) // toggle A (row 0)
	if !m.askChecked[0] {
		t.Fatal("enter should toggle the highlighted option in multi mode")
	}
	m = key(m, kDown)
	m = key(m, kDown)
	m = key(m, kEnter) // toggle C (row 2)
	if !m.askChecked[2] || m.askChecked[1] {
		t.Fatalf("expected A+C checked, got %v", m.askChecked)
	}
	// Navigate past the custom row to the "✓ done" row (custom+1 = 4).
	m = key(m, kDown) // custom row (3)
	m = key(m, kDown) // done row (4)
	if m.askSel != 4 {
		t.Fatalf("should be on the done row, sel=%d", m.askSel)
	}
	m = key(m, kEnter) // submit
	if m.asking {
		t.Fatal("enter on the done row should submit")
	}
	if !strings.Contains(convoText(m), "A, C") {
		t.Fatalf("joined answer missing: %v", m.convo)
	}
}

// Enter on an empty text row sends nothing; the words typed there are sent.
func TestTUI_AskPickerCustomAnswer(t *testing.T) {
	proc := &dunProc{stdin: &echoWC{}}
	m := newTUIModel(proc, "/ws")
	m = m.feed(evMsg{"type": "ask", "question": "Which?", "options": []any{"A", "B"}})
	m = key(m, kDown)
	m = key(m, kDown) // move onto the text row (index == len(options))
	if m.askSel != 2 {
		t.Fatalf("expected text row selected, got %d", m.askSel)
	}
	m = key(m, kEnter)
	if !m.asking {
		t.Fatal("enter on an empty text row sent an answer")
	}
	m = typeStr(m, "let's chat about X")
	m = key(m, kEnter)
	if m.asking {
		t.Fatal("sending a custom answer should end asking")
	}
	if !strings.Contains(convoText(m), "let's chat about X") {
		t.Fatalf("custom answer not echoed: %v", m.convo)
	}
}

// A tool call folds its result into one collapsible block; focusing it and
// pressing enter toggles the full output.
func TestTUI_ToolCallExpandCollapse(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m = resized(m, 100, 30)
	m = m.feed(evMsg{"type": "tool_call", "tool": "node_read", "call_id": "c1", "args": map[string]any{"sel": "F"}})
	full := "line one\nline two\nline three that is quite long and would be clipped in the preview form"
	m = m.feed(evMsg{"type": "tool_result", "tool": "node_read", "call_id": "c1", "result": full})

	if len(m.convo) != 1 || m.convo[0].run == nil {
		t.Fatalf("call+result should be one run block, got %d", len(m.convo))
	}
	// The call line shows the INPUT value, not just the arg key.
	if !strings.Contains(stripANSI(m.View().Content), "sel=F") {
		t.Fatalf("the call line should show the arg value:\n%s", stripANSI(m.View().Content))
	}
	// Focus it: enter opens the tree, "i" on the call opens the inspector.
	m = key(m, kTab)
	if m.sel != 0 {
		t.Fatalf("focus should land on the block, sel=%d", m.sel)
	}
	m = key(m, kEnter)
	if !m.paging || !m.pg.tree() {
		t.Fatal("enter on a run should open its tree")
	}
	m = key(m, runesKey([]rune("i")))
	if !m.inspecting {
		t.Fatal("i on a call should open the inspector")
	}
	if !strings.Contains(m.insp.panes[inspOutput].src, "line three") {
		t.Fatalf("inspector output should hold the full result, got %q", m.insp.panes[inspOutput].src)
	}
	m = key(m, kEsc)
	if m.inspecting || !m.paging {
		t.Fatal("esc should close the inspector back to the tree")
	}
}

// A `history` event (a resumed session) replays the loaded conversation as
// scrollback: user echo, assistant markdown, a FOLDED tool call+result block,
// and a notification — plus a trailing "resumed N entries" marker.
func TestTUI_HistoryReplay(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m = m.feed(evMsg{"type": "history", "items": []any{
		map[string]any{"kind": "user", "content": "fix the bug"},
		map[string]any{"kind": "assistant", "content": "on it"},
		map[string]any{"kind": "tool_call", "tool": "node_read", "call_id": "c1", "args": map[string]any{"sel": "F"}},
		map[string]any{"kind": "tool_result", "tool": "node_read", "call_id": "c1", "content": "func F() {}\nreturn"},
		map[string]any{"kind": "notification", "content": "background job #1 finished"},
	}})

	// user, reply, the run (call+result), notification, the resumed marker.
	if len(m.convo) != 5 {
		t.Fatalf("expected 5 blocks, got %d", len(m.convo))
	}
	// Without colour: glamour styles each word apart (the style is a
	// process global other tests change), so escapes split "on it".
	txt := stripANSI(convoText(m))
	for _, want := range []string{"fix the bug", "on it", "node read", "sel=F", "background job #1", "resumed 4 entries"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("replayed scrollback missing %q in:\n%s", want, txt)
		}
	}
	// The tool call+result is one run, holding the full result for the tree.
	tb := m.convo[2]
	if tb.run == nil || len(tb.run.items) != 1 || !strings.Contains(tb.run.items[0].result, "func F()") {
		t.Fatalf("replayed run should hold the full result: %+v", tb.run)
	}
	// A stray tool_result with no matching call renders standalone (no panic, no args).
	m2 := newTUIModel(&dunProc{}, "/ws")
	m2 = m2.feed(evMsg{"type": "history", "items": []any{
		map[string]any{"kind": "tool_result", "tool": "eval", "call_id": "x", "content": "42"},
	}})
	if len(m2.convo) != 2 { // the block + marker
		t.Fatalf("unmatched tool_result should still render one block + marker, got %d", len(m2.convo))
	}
}

// Typing "/" opens the command palette: it lists/filters commands, tab
// completes the highlighted one, and /help enumerates them.
func TestTUI_CommandPalette(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)

	m = typeStr(m, "/")
	if !m.paletteActive() {
		t.Fatal("typing / should open the command palette")
	}
	if want := len(SlashCommands) + len(tuiRuns) - len(debugCommands); len(m.paletteMatches()) != want {
		t.Fatalf("bare / should list all %d commands but the debug ones, got %d", want, len(m.paletteMatches()))
	}
	// Filter down to /config.
	m = typeStr(m, "conf")
	if ms := m.paletteMatches(); len(ms) != 1 || ms[0].Name != "config" {
		t.Fatalf("/conf should match only config, got %v", ms)
	}
	// Tab completes to the highlighted command.
	m = key(m, kTab)
	if m.input.Value() != "/config " {
		t.Fatalf("tab should complete to %q, got %q", "/config ", m.input.Value())
	}
	// esc dismisses the palette without quitting.
	m = key(m, kEsc)
	if m.paletteActive() || m.input.Value() != "" {
		t.Fatalf("esc should clear the palette, value=%q", m.input.Value())
	}

	// /help enumerates the commands into the conversation.
	m = typeStr(m, "/help")
	m = key(m, kEnter)
	txt := convoText(m)
	if !strings.Contains(txt, "commands") || !strings.Contains(txt, "/config") || !strings.Contains(txt, "/exit") {
		t.Fatalf("/help should list the commands, got: %s", txt)
	}
}

// --suggest: a suggestions event shows the idle picker; a digit sends that
// suggestion; a new turn (token) clears it.
func TestTUI_Suggestions(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m.suggestMode = "auto"
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m = m.feed(evMsg{"type": "user", "content": "hi"})
	m = m.feed(evMsg{"type": "suggestions", "items": []any{
		map[string]any{"text": "run the tests", "prob": 0.7},
		map[string]any{"text": "commit it", "prob": 0.2},
	}})
	if len(m.suggestions) != 2 {
		t.Fatalf("suggestions not stored: %+v", m.suggestions)
	}
	if !m.suggestActive() {
		t.Fatal("picker should be active when idle + empty input")
	}
	// digit "1" fills the input with the first suggestion (does not send).
	m = key(m, runesKey([]rune("1")))
	if m.input.Value() != "run the tests" {
		t.Fatalf("digit 1 should fill input with first suggestion, got: %q", m.input.Value())
	}
	if len(m.suggestions) != 0 {
		t.Fatal("picking a suggestion should clear the list")
	}

	// A new turn's token clears any showing suggestions.
	m = m.feed(evMsg{"type": "suggestions", "items": []any{map[string]any{"text": "x", "prob": 0.5}}})
	m = m.feed(evMsg{"type": "token", "text": "thinking"})
	if len(m.suggestions) != 0 {
		t.Fatal("a new turn should clear suggestions")
	}
}

// Before anything is asked there is nothing to predict: a fresh session shows
// no rows and no ghost text, even if suggestions arrive. /clear (the reset
// event) drops the ones showing, and none come back until the next message.
func TestTUI_NoSuggestionsBeforeTheFirstMessage(t *testing.T) {
	sugs := evMsg{"type": "suggestions", "items": []any{map[string]any{"text": "run the tests", "prob": 0.7}}}
	shown := func(m tuiModel) bool {
		return m.suggestActive() || strings.Contains(stripANSI(m.View().Content), "run the tests")
	}
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 80, 24)
	m.suggestMode = "auto"
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m = m.feed(sugs)
	if len(m.suggestions) != 0 || shown(m) {
		t.Fatal("a fresh session shows suggestions")
	}

	m = m.feed(evMsg{"type": "user", "content": "hi"})
	m = m.feed(evMsg{"type": "done"})
	m = m.feed(sugs)
	if !shown(m) {
		t.Fatal("after the first exchange suggestions show as before")
	}

	m = m.feed(evMsg{"type": "reset"})
	if len(m.suggestions) != 0 || shown(m) {
		t.Fatal("/clear left the old suggestions showing")
	}
	m = m.feed(sugs)
	if shown(m) {
		t.Fatal("a cleared session shows suggestions before a message")
	}
	m.lastKeyAt = time.Now().Add(-2 * idleSuggestDelay)
	if m.idleSuggestPossible() || m.idleSuggestReady() {
		t.Fatal("a cleared session would ask the engine for suggestions")
	}
}

// Suggestions are predictions, not conversation: their text is dimmed, the
// highlighted one a step brighter, on dark and light terminals alike; the
// composer's ghost text stays dim behind the caret.
func TestTUI_SuggestionsAreDimmed(t *testing.T) {
	for _, style := range []string{"dark", "light"} {
		old := mdStyle
		mdStyle = style
		m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
		m = resized(m, 80, 24)
		m.suggestMode = "auto"
		m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
		m = m.feed(evMsg{"type": "user", "content": "hi"})
		m = m.feed(evMsg{"type": "suggestions", "items": []any{
			map[string]any{"text": "run the tests", "prob": 0.7},
			map[string]any{"text": "commit it", "prob": 0.2},
		}})
		var sel, other string
		for _, ln := range m.vp.lines {
			switch {
			case strings.Contains(ln, "run the tests"):
				sel = ln
			case strings.Contains(ln, "commit it"):
				other = ln
			}
		}
		if !strings.Contains(other, StDim.Render("commit it")) {
			t.Errorf("%s: an unselected suggestion is not dim: %q", style, other)
		}
		want := suggestStyle(true).Render("run the tests")
		if !strings.Contains(sel, want) || want == StDim.Render("run the tests") || want == "run the tests" {
			t.Errorf("%s: the selected suggestion should be dim but brighter: %q", style, sel)
		}
		if g := m.input.ghostView("run the tests"); !strings.Contains(g, StDim.Render("un the tests")) {
			t.Errorf("%s: the ghost text behind the caret is not dim: %q", style, g)
		}
		if !strings.Contains(stripANSI(m.View().Content), "enter/right accept") {
			t.Errorf("%s: the accept hint is gone", style)
		}
		mdStyle = old
	}
}

// Horizontal arrow axis: left at input-front → convo; right from a plain convo
// message → input; right from an empty input → suggestion selector (left closes).
func TestTUI_ArrowNav(t *testing.T) {
	kLeft := tea.KeyPressMsg{Code: tea.KeyLeft}
	kRight := tea.KeyPressMsg{Code: tea.KeyRight}
	m := newTUIModel(&dunProc{stdin: &echoWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m.suggestMode = "auto"
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m.appendUser("hi")  // suggestions need something asked
	m.append("a reply") // a plain convo message to land on

	// Arrows never change the focus zone (USER 2026-10-23): ← at the front
	// of an (empty) input is an edge and stays in the input…
	m = key(m, kLeft)
	if m.focus != focusInput {
		t.Fatal("← at the input's front must not leave the input")
	}
	// …and → from a plain message (nothing to descend) stays in the convo.
	m = key(m, kTab)
	if m.focus != focusConvo {
		t.Fatal("tab from the input should focus the conversation")
	}
	m = key(m, kRight)
	if m.focus != focusConvo {
		t.Fatal("→ on a plain convo message must not leave the conversation")
	}
	m = key(m, kTab)
	if m.focus != focusInput {
		t.Fatal("tab from the conversation (no activity) should be the input")
	}
	// right from an empty input accepts the ghost-text suggestion (fills the buffer).
	m = m.feed(evMsg{"type": "suggestions", "items": []any{
		map[string]any{"text": "alpha", "prob": 0.6},
		map[string]any{"text": "bravo", "prob": 0.4},
	}})
	// up/down cycle through suggestions (ghost text changes).
	m = key(m, kDown)
	if m.suggestSel != 1 {
		t.Fatalf("↓ should move the selection, got %d", m.suggestSel)
	}
	// right accepts the ghost text (fills the input buffer).
	m = key(m, kRight)
	if m.input.Value() != "bravo" {
		t.Fatalf("right should accept ghost text, got %q", m.input.Value())
	}
	// enter sends the highlighted suggestion (when input is empty).
	m = m.feed(evMsg{"type": "suggestions", "items": []any{
		map[string]any{"text": "alpha", "prob": 0.6},
		map[string]any{"text": "bravo", "prob": 0.4},
	}})
	m = key(m, kDown) // select "bravo"
	m = key(m, kEnter)
	if !strings.Contains(convoText(m), "bravo") {
		t.Fatalf("enter should send the selected suggestion, convo: %s", convoText(m))
	}
}

// --disable-exit: ctrl+c and esc don't quit, but /quit still does.
func TestTUI_DisableExit(t *testing.T) {
	kCtrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m.disableExit = true
	if _, cmd := m.Update(kCtrlC); cmd != nil {
		t.Fatal("ctrl+c should be ignored when disableExit")
	}
	if nm, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape}); nm.(tuiModel).quitting || nm.(tuiModel).flashText != "to exit: /exit" {
		t.Fatalf("esc should not quit, and should say /exit: %q", nm.(tuiModel).flashText)
	}
	// /exit is a deliberate exit — still works.
	q := typeStr(m, "/exit")
	if _, cmd := q.Update(kEnter); cmd == nil {
		t.Fatal("/exit should exit even with disableExit")
	}
	// Bare "exit" (no slash) also exits silently.
	e := typeStr(m, "exit")
	if _, cmd := e.Update(kEnter); cmd == nil {
		t.Fatal("bare exit should exit even with disableExit")
	}
	// Control: exit enabled → ctrl+c quits.
	m2 := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	if _, cmd := m2.Update(kCtrlC); cmd == nil {
		t.Fatal("ctrl+c should quit when exit is enabled")
	}
}

// An unknown slash command is reported, not sent to the engine.
// A command the TUI does not know goes to the engine, which answers for an
// unknown one — the same answer every client gets.
func TestTUI_UnknownSlash(t *testing.T) {
	var buf strings.Builder
	m := newTUIModel(&dunProc{stdin: &bufCloser{Writer: &buf}}, "/ws")
	m = typeStr(m, "/bogus")
	m = key(m, kEnter)
	if !strings.Contains(buf.String(), `"action":"bogus"`) {
		t.Fatalf("not handed to the engine: %s", buf.String())
	}
	m = m.feed(evMsg{"type": "control", "id": "slash", "action": "bogus", "message": "no command /bogus"})
	if !strings.Contains(convoText(m), "no command /bogus") {
		t.Fatalf("expected the engine's answer, got: %s", convoText(m))
	}
}

// /clear clears the scrollback and sends a reset to the engine.
func TestTUI_Clear(t *testing.T) {
	var buf strings.Builder
	m := newTUIModel(&dunProc{stdin: &bufCloser{Writer: &buf}}, "/ws")
	// Seed some conversation content.
	m.convo = append(m.convo, convoEntry{collapsed: "some tool call"})
	m.cur = "partial assistant reply"
	m.busy = true
	m.activeTool = "exec"

	m = typeStr(m, "/clear")
	m = key(m, kEnter)
	// The engine is asked, as every client asks it…
	if !strings.Contains(buf.String(), `"id":"slash"`) || !strings.Contains(buf.String(), `"action":"clear"`) {
		t.Fatalf("expected a slash clear to the engine, got: %s", buf.String())
	}
	// …and its reset event is what clears the screen (any client's /clear).
	m = m.feed(evMsg{"type": "reset"})
	if len(m.convo) > 1 { // only the "session cleared" note remains
		t.Fatalf("convo not cleared: %d entries", len(m.convo))
	}
	if m.cur != "" || m.activeTool != "" {
		t.Fatalf("not reset: cur=%q activeTool=%q", m.cur, m.activeTool)
	}
	if !strings.Contains(convoText(m), "session cleared") {
		t.Fatalf("expected clear confirmation, got: %s", convoText(m))
	}
}

// SIGUSR1 → dumpMsg writes the rendered screen + state header to $DUN_DUMP_FILE.
func TestTUI_ScreenDump(t *testing.T) {
	path := t.TempDir() + "/dump.txt"
	t.Setenv("DUN_DUMP_FILE", path)

	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m.busy = true

	nm, _ = m.Update(dumpMsg{}) // what SIGUSR1 delivers
	m = nm.(tuiModel)

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("dump file not written: %v", err)
	}
	dump := string(b)
	if !strings.Contains(dump, "busy=true") || !strings.Contains(dump, "w=80 h=24") {
		t.Fatalf("state header missing/incomplete:\n%s", dump)
	}
	if !strings.Contains(dump, "dun · ") {
		t.Fatalf("rendered screen not captured:\n%s", dump)
	}
	// A second dump appends (history of snapshots).
	m.Update(dumpMsg{})
	b2, _ := os.ReadFile(path)
	if strings.Count(string(b2), "dun screen @") < 2 {
		t.Fatal("second dump should append, not overwrite")
	}
}

// The inspector overlay: enter opens it, tab switches the focused frame, "/"
// search finds and n cycles matches, esc closes.
func TestTUI_Inspector(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m.busy = true
	m = m.feed(evMsg{"type": "tool_call", "tool": "eval", "args": map[string]any{"code": "print(x)"}})
	m = m.feed(evMsg{"type": "tool_result", "tool": "eval", "result": "alpha\nbravo\ncharlie\nbravo again"})

	m = key(m, kTab)                  // focus the block
	m = key(m, kEnter)                // the run's tree
	m = key(m, runesKey([]rune("i"))) // the call in the inspector
	if !m.inspecting {
		t.Fatal("inspector should be open")
	}
	if m.insp.focus != inspOutput {
		t.Fatalf("output frame should start focused, got %d", m.insp.focus)
	}
	// The overlay renders both frames without panic.
	if v := stripANSI(m.View().Content); !strings.Contains(v, "eval") || !strings.Contains(v, "output") || !strings.Contains(v, "charlie") {
		t.Fatalf("inspector view missing tool/frame/content: %q", v)
	}
	// tab switches to the input frame; its source is the call's args.
	m = key(m, kTab)
	if m.insp.focus != inspInput {
		t.Fatalf("tab should focus the input frame, got %d", m.insp.focus)
	}
	if !strings.Contains(m.insp.panes[inspInput].src, "print(x)") {
		t.Fatalf("input frame should show the args, got %q", m.insp.panes[inspInput].src)
	}
	m = key(m, kTab) // back to output

	// "/bravo" → two matches in the output frame.
	m = key(m, kSlash)
	m = typeStr(m, "bravo")
	m = key(m, kEnter)
	if len(m.insp.matches) != 2 {
		t.Fatalf("expected 2 matches for 'bravo', got %d", len(m.insp.matches))
	}
	if m.insp.at != 0 {
		t.Fatalf("first match should be selected, at=%d", m.insp.at)
	}
	m = key(m, kN) // next match
	if m.insp.at != 1 {
		t.Fatalf("n should advance to the second match, at=%d", m.insp.at)
	}
	m = key(m, kEsc)
	if m.inspecting {
		t.Fatal("esc should close the inspector")
	}
}

// vim-style "/" search: type a query, matches drive the selection, ↑/↓ step
// between them, esc exits match mode.
func TestTUI_SlashSearch(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m.convo = []convoEntry{
		{collapsed: "apple pie"},
		{collapsed: "banana split"},
		{collapsed: "apple tart"},
		{collapsed: "cherry"},
	}
	m = key(m, kTab) // convo focus
	m = key(m, kSlash)
	if !m.searching {
		t.Fatal("/ should start search")
	}
	m = typeStr(m, "apple")
	if len(m.matches) != 2 || m.matches[0] != 0 || m.matches[1] != 2 {
		t.Fatalf("apple should match blocks 0 and 2, got %v", m.matches)
	}
	if m.sel != 0 {
		t.Fatalf("live search should preview the first match, sel=%d", m.sel)
	}
	m = key(m, kEnter) // commit → navigate mode
	if m.searching || !m.searchActive {
		t.Fatalf("enter should commit to match-scroll: searching=%v active=%v", m.searching, m.searchActive)
	}
	m = key(m, kDown) // next match
	if m.matchPos != 1 || m.sel != 2 {
		t.Fatalf("↓ should step to match 2 (block 2), pos=%d sel=%d", m.matchPos, m.sel)
	}
	m = key(m, kDown) // clamp at last match
	if m.matchPos != 1 {
		t.Fatalf("should clamp at last match, pos=%d", m.matchPos)
	}
	m = key(m, kUp)
	if m.matchPos != 0 || m.sel != 0 {
		t.Fatalf("↑ should step back to match 0, pos=%d sel=%d", m.matchPos, m.sel)
	}
	m = key(m, kEsc) // exit match mode
	if m.searchActive || m.matches != nil {
		t.Fatal("esc should exit match-scroll mode")
	}
	if m.focus != focusConvo {
		t.Fatal("esc from search should stay in convo focus, not quit")
	}
}

// A relevant-docs notification renders as a collapsible summary; →/↑/↓ navigate
// the nested doc list.
func TestTUI_DocsNotificationNav(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m = m.feed(evMsg{
		"type": "notification", "kind": "docs", "found": float64(5), "surfaced": float64(2),
		"docs": []any{
			map[string]any{"title": "README", "line": "intro", "score": float64(1.2)},
			map[string]any{"title": "ARCH", "line": "layout", "score": float64(0.8)},
		},
	})
	if len(m.convo) != 1 || m.convo[0].docs == nil {
		t.Fatalf("docs notification should be one docsBlock entry")
	}
	d := m.convo[0].docs
	if d.found != 5 || d.surfaced != 2 || len(d.docs) != 2 {
		t.Fatalf("docs block counts wrong: found=%d surfaced=%d n=%d", d.found, d.surfaced, len(d.docs))
	}
	if strings.Contains(m.convo[0].view(), "README") {
		t.Fatal("collapsed docs summary should not list docs")
	}

	m = key(m, kTab) // focus the summary
	kRight := tea.KeyPressMsg{Code: tea.KeyRight}
	kLeft := tea.KeyPressMsg{Code: tea.KeyLeft}

	// → is one level per press, all the way down: open the summary, descend into
	// the list, open a document. It used to take enter to get past the first two.
	m = key(m, kRight) // open the summary
	if m.convo[0].state <= viewMinimized || !strings.Contains(m.convo[0].view(), "README") {
		t.Fatal("→ should open the summary and list docs")
	}
	if m.convo[0].docs.descended {
		t.Fatal("→ opens the summary first; descending is the NEXT press")
	}
	m = key(m, kRight) // descend
	if !m.convo[0].docs.descended || m.convo[0].docs.cur != 0 {
		t.Fatalf("→ should descend to doc 0, descended=%v cur=%d", m.convo[0].docs.descended, m.convo[0].docs.cur)
	}
	m = key(m, kDown) // next doc
	if m.convo[0].docs.cur != 1 {
		t.Fatalf("↓ should move to doc 1, got %d", m.convo[0].docs.cur)
	}
	m = key(m, kRight) // open doc 1's snippet
	if !m.convo[0].docs.docs[1].open || !strings.Contains(m.convo[0].view(), "layout") {
		t.Fatal("→ should open the current doc's snippet")
	}
	m = key(m, kRight) // nothing deeper — and the focus must NOT leak to the input
	if m.focus != focusConvo || !m.convo[0].docs.descended {
		t.Fatalf("→ inside the doc list must stay there, focus=%d descended=%v", m.focus, m.convo[0].docs.descended)
	}
	// ← is → run backwards, one level per press.
	m = key(m, kLeft)
	if m.convo[0].docs.docs[1].open {
		t.Fatal("← should close the open document before leaving the list")
	}
	m = key(m, kLeft)
	if m.convo[0].docs.descended {
		t.Fatal("← should ascend out of the doc list")
	}
	m = key(m, kLeft)
	if m.convo[0].state != viewMinimized {
		t.Fatalf("← should close the summary itself, got state %d", m.convo[0].state)
	}
	if m.focus != focusConvo {
		t.Fatalf("closing a block must not also change zone, focus=%d", m.focus)
	}
	// Enter still cycles, unchanged: the two ways in do not have to agree.
	m = key(m, kEnter)
	if m.convo[0].state == viewMinimized {
		t.Fatal("enter should still expand the summary")
	}
}

// A surfaced document shows where it came from (one dim line under its
// title) and why it won; the collapsed row names it by kind and marks a
// lone candidate.
func TestTUI_DocsSourceAndWhy(t *testing.T) {
	d := docsFromEvent(evMsg{
		"type": "notification", "kind": "docs", "found": float64(1), "surfaced": float64(1),
		"docs": []any{map[string]any{
			"title": "skill docs", "line": "editable docs", "score": float64(1.2e-5),
			"kind": "skill", "candidates": float64(1),
			"source": "skill · ~/.claude/skills/synced/b1/docs/SKILL.md · index skills · claude.ai sync (synced/b1)",
			"why":    "only candidate · score 1.2e-05",
		}},
	})
	open := d.render(true)
	for _, want := range []string{"skill docs", "(only candidate · score 1.2e-05)",
		"~/.claude/skills/synced/b1/docs/SKILL.md · index skills · claude.ai sync (synced/b1)"} {
		if !strings.Contains(open, want) {
			t.Errorf("expanded block lacks %q:\n%s", want, open)
		}
	}
	if strings.Contains(open, "0.00") {
		t.Errorf("a 1e-5 score must not print as 0.00:\n%s", open)
	}
	if c := d.render(false); !strings.Contains(c, "· skill docs (only candidate)") {
		t.Errorf("collapsed row should name the doc and mark it weak: %s", c)
	}
	// Titles too long for the row: the kinds alone.
	d.docs = append(d.docs, docNode{title: "What do I need to do before rolling back the tidewater service?", kind: "memory",
		why: "2.0× the runner-up (of 3) · score 4e-05"})
	if c := d.render(false); !strings.Contains(c, "· skill, memory · 1 only candidate") {
		t.Errorf("collapsed row should fall back to kinds: %s", c)
	}
}

// The why of the similarity rule shows as sent, and a lone candidate is
// still marked on the collapsed row.
func TestTUI_DocsSimilarityWhy(t *testing.T) {
	d := docsFromEvent(evMsg{
		"type": "notification", "kind": "docs", "found": float64(4), "surfaced": float64(2),
		"docs": []any{
			map[string]any{"title": "loopguard.go", "score": 0.03, "kind": "doc", "candidates": float64(4),
				"similarity": 0.746, "matched_terms": float64(8), "query_terms": float64(8), "runner_up_sim": 0.696,
				"source": "doc · loopguard.go · index dun-main", "why": "sim 0.75 · 8/8 terms · +0.05 over runner-up (of 4)"},
			map[string]any{"title": "skill pdf", "score": 0.03, "kind": "skill", "candidates": float64(1),
				"source": "skill · ~/.claude/skills/pdf/SKILL.md · index skills", "why": "only candidate · sim 0.75 · 4/4 terms"},
		},
	})
	open := d.render(true)
	for _, want := range []string{"(sim 0.75 · 8/8 terms · +0.05 over runner-up (of 4))", "(only candidate · sim 0.75 · 4/4 terms)",
		"loopguard.go · index dun-main"} {
		if !strings.Contains(open, want) {
			t.Errorf("expanded block lacks %q:\n%s", want, open)
		}
	}
	if c := d.render(false); !strings.Contains(c, "skill pdf (only candidate)") {
		t.Errorf("collapsed row should mark the lone candidate: %s", c)
	}
}

// An older engine sends no source, why or kind: the block still renders,
// with the raw score readable and no empty source line.
func TestTUI_DocsOlderEvent(t *testing.T) {
	d := docsFromEvent(evMsg{
		"type": "notification", "kind": "docs", "found": float64(1), "surfaced": float64(1),
		"docs": []any{map[string]any{"title": "README", "line": "intro", "score": float64(3.4e-5)}},
	})
	open := stripANSI(d.render(true))
	if !strings.Contains(open, "README  (score 3.4e-05)") {
		t.Errorf("older event: %s", open)
	}
	if n := strings.Count(open, "\n"); n != 1 {
		t.Errorf("older event: want the head and one doc row, got %d lines:\n%s", n+1, open)
	}
	if c := d.render(false); strings.Contains(c, "README") {
		t.Errorf("older event: collapsed row stays as it was: %s", c)
	}
}

// The arrow rule for an ordinary folded block: → walks minimized → expanded →
// raw and stops, ← walks it back, and at either end the arrow stops — it does
// not hand the keys to another zone (USER 2026-10-23). Before the descend
// rule, → left the conversation immediately and the ▸ on every tool line
// could only be opened with enter.
func TestTUI_RightDescendsAFoldedBlock(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.convo = []convoEntry{
		{collapsed: "▸ call", full: "the styled body"},
		{collapsed: "just a message"},
	}
	kRight := tea.KeyPressMsg{Code: tea.KeyRight}
	kLeft := tea.KeyPressMsg{Code: tea.KeyLeft}

	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab}) // input → convo
	m.sel = 0
	if m.focus != focusConvo {
		t.Fatalf("want the conversation, got %d", m.focus)
	}
	for _, want := range []viewState{viewExpanded} {
		m = key(m, kRight)
		if m.convo[0].state != want {
			t.Fatalf("→ should reach state %d, got %d", want, m.convo[0].state)
		}
	}
	// Nothing deeper: → stops, WITHOUT wrapping the block shut.
	m = key(m, kRight)
	if m.focus != focusConvo || m.convo[0].state != viewExpanded {
		t.Fatalf("→ past the deepest level should stop and leave the block open, focus=%d state=%d",
			m.focus, m.convo[0].state)
	}
	for _, want := range []viewState{viewMinimized} {
		m = key(m, kLeft)
		if m.convo[0].state != want {
			t.Fatalf("← should reach state %d, got %d", want, m.convo[0].state)
		}
	}
	if m.focus != focusConvo {
		t.Fatalf("← should still be closing the block, not leaving, focus=%d", m.focus)
	}
	m = key(m, kLeft) // shut: ← is at the edge and stops
	if m.focus != focusConvo || m.sel != 0 {
		t.Fatalf("← on a shut block must stay put, focus=%d sel=%d", m.focus, m.sel)
	}

	// A block with nothing inside it: → stops too.
	m.sel = 1
	m = key(m, kRight)
	if m.focus != focusConvo || m.sel != 1 {
		t.Fatalf("→ on a block with nothing to open must stay put, focus=%d sel=%d", m.focus, m.sel)
	}
}

// A block whose deepest level is `full` must stop there. viewState.Next() wraps
// to raw, and view() falls back to the COLLAPSED line when raw is empty — so a
// naive → showed the one-liner again as if it had closed the block.
func TestTUI_RightStopsWhereTheBlockEnds(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.convo = []convoEntry{{collapsed: "▸ recap: 9 entries", full: "▾ recap: 9 entries\nreplaced with: …"}}

	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab}) // into the conversation
	m.sel = 0
	m = key(m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = key(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.convo[0].state != viewExpanded {
		t.Fatalf("a block with no raw view must stay expanded, got state %d", m.convo[0].state)
	}
	if !strings.Contains(m.convo[0].view(), "replaced with") {
		t.Fatalf("the expanded body must still be showing: %q", m.convo[0].view())
	}
}

// Recap no longer asks before it applies, so the event is the only place a
// human learns it happened: one dim line that OPENS onto the replacement text.
func TestTUI_RecapEventIsExpandable(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m = m.feed(evMsg{"type": "recap", "entries": 9.0, "chars": 258256.0,
		"note": "recap: 9 entries (~258256 chars) → s.recap1.jsonl",
		"detail": "Removed 9 entries (~258256 characters) from the model's context.\n\n" +
			"Replaced with:\n  │ the answer is a stack"})
	if len(m.convo) != 1 {
		t.Fatalf("a recap should be one block, got %d", len(m.convo))
	}
	e := m.convo[0]
	if !e.expandable() {
		t.Fatal("the recap line must open onto what replaced the span")
	}
	if !strings.Contains(e.view(), "9 entries") || strings.Contains(e.view(), "the answer is a stack") {
		t.Fatalf("collapsed should be the citation only: %q", e.view())
	}
	e.state = viewExpanded
	if !strings.Contains(e.view(), "the answer is a stack") {
		t.Fatalf("expanded should show the replacement: %q", e.view())
	}
	if m.ctxStats.recaps != 1 || m.ctxStats.entriesRecapped != 9 {
		t.Errorf("/context should still count it: %+v", m.ctxStats)
	}
}

func TestTUI_ErrorEventClearsBusy(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m.busy = true
	m = m.feed(evMsg{"type": "error", "error": "boom"})
	if m.busy {
		t.Fatal("error should clear busy")
	}
	if !strings.Contains(convoText(m), "boom") {
		t.Fatal("error text not shown")
	}
}

// The retry UX. The user's report was "a connection error and dun dies, no retry,
// no info": the retries WERE happening, inside the LLM client, reported only to a
// log the TUI writes to a temp file. These assert the wait is on screen.
func TestTUI_RetryBanner(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 100, 30)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m.busy = true

	// A rich 429 from a fair-share proxy: the queue numbers are the difference
	// between "429" and "4/4 busy, 2 ahead, come back in 10s".
	m = m.feed(evMsg{"type": "retry", "scope": "request", "kind": "429",
		"attempt": 3.0, "status": 429.0, "delay_ms": 10000.0, "elapsed_ms": 13000.0,
		"capacity": 4.0, "in_flight": 4.0, "waiting": 2.0, "queue": "queue-timeout",
		"server_asked": true,
		"reason":       "provider at capacity — 4/4 slots busy, 2 waiting ahead, queue-timeout (attempt 3)",
		"text":         "provider at capacity — 4/4 slots busy, 2 waiting ahead, queue-timeout (attempt 3) — the provider asked for 10s"})

	if m.retry == "" {
		t.Fatal("no retry banner; the wait is invisible again")
	}
	for _, want := range []string{"4/4 busy", "2 ahead", "queue-timeout"} {
		if !strings.Contains(m.retry, want) {
			t.Errorf("banner = %q; want it to mention %q", m.retry, want)
		}
	}
	if m.retryDue.IsZero() {
		t.Error("no countdown deadline; the banner cannot tick down")
	}
	view := m.View().Content
	if !strings.Contains(stripANSI(view), "next try in") {
		t.Errorf("status line has no countdown:\n%s", stripANSI(view))
	}
	// The first wait also lands in scrollback, so the record survives the banner.
	if !strings.Contains(stripANSI(convoText(m)), "provider at capacity") {
		t.Errorf("first retry not recorded in scrollback:\n%s", stripANSI(convoText(m)))
	}
	// Subsequent waits update the banner but must NOT spam the conversation.
	before := len(m.convo)
	m = m.feed(evMsg{"type": "retry", "scope": "request", "kind": "429",
		"attempt": 4.0, "delay_ms": 10000.0, "reason": "provider at capacity (attempt 4)", "text": "again"})
	if len(m.convo) != before {
		t.Errorf("scrollback grew by %d on a repeat wait", len(m.convo)-before)
	}

	// Recovery takes the banner down and says so.
	m = m.feed(evMsg{"type": "retry", "kind": "recovered", "attempt": 5.0,
		"text": "provider recovered on attempt 5"})
	if m.retry != "" || !m.retryDue.IsZero() {
		t.Error("recovery left the banner up")
	}
	if !strings.Contains(stripANSI(convoText(m)), "recovered on attempt 5") {
		t.Error("recovery not recorded")
	}
}

// A turn-scope retry means the generation died mid-stream and will be redone, so
// the half-streamed text must go — otherwise the regenerated reply appends to a
// broken sentence.
func TestTUI_TurnRetryDiscardsPartialReply(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 100, 30)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m = m.feed(evMsg{"type": "turn", "kind": "user"})
	m = m.feed(evMsg{"type": "token", "text": "I'll start by rea"})
	if m.cur == "" {
		t.Fatal("precondition: partial text should be buffered")
	}
	m = m.feed(evMsg{"type": "retry", "scope": "turn", "kind": "interrupted",
		"attempt": 1.0, "delay_ms": 1000.0, "reason": "the turn was interrupted", "text": "interrupted"})
	if m.cur != "" {
		t.Errorf("partial reply kept: %q", m.cur)
	}
	if !m.busy {
		t.Error("a retry in progress is still a turn in flight")
	}
	if strings.Contains(stripANSI(convoText(m)), "I'll start by rea") {
		t.Error("the discarded partial reply was finalized into the conversation")
	}
}

// Giving up is not the end of the session: the conversation is on disk, so the
// user is told that another message resumes from here.
func TestTUI_GiveUpKeepsSessionUsable(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &echoWC{}}, "/ws")
	m = resized(m, 100, 30)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m.busy = true
	m = m.feed(evMsg{"type": "retry", "kind": "giveup", "attempt": 5.0, "text": "gave up after 5m"})
	if m.busy {
		t.Error("giveup should clear busy so the input is usable")
	}
	m = m.feed(evMsg{"type": "error", "error": "agent: chat: stream error"})
	if !strings.Contains(stripANSI(convoText(m)), "send a message to retry from here") {
		t.Errorf("no recovery hint after a failure:\n%s", stripANSI(convoText(m)))
	}
	// And the input accepts one.
	m = typeStr(m, "keep going")
	m = key(m, kEnter)
	if !strings.Contains(stripANSI(convoText(m)), "keep going") {
		t.Error("a message sent after a failure was dropped")
	}
}

// Typing while the agent works is allowed: the engine buffers the message and
// lifts it into the next tool result, so it lands in the RUNNING turn.
// The TUI shows queued messages as provisional entries in the conversation
// (dimmed, with "(queued)" suffix) and clears the marker when the turn ends.
func TestTUI_SendWhileBusyQueues(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 100, 30)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m.busy = true

	m = typeStr(m, "also update the README")
	m = key(m, kEnter)
	if strings.TrimSpace(m.input.Value()) != "" {
		t.Errorf("input not cleared; the message was refused while busy: %q", m.input.Value())
	}
	// Nothing is rendered until the engine echoes it.
	if strings.Contains(stripANSI(convoText(m)), "also update the README") {
		t.Error("mid-turn message rendered before the engine took it")
	}

	// The engine's echo (queued) shows it provisional, dimmed, in place.
	m = m.feed(evMsg{"type": "user", "id": "m1", "content": "also update the README", "queued": true})
	m = m.feed(evMsg{"type": "queued", "text": "also update the README", "count": 1.0})
	if m.queuedMsgs != 1 {
		t.Errorf("queuedMsgs = %d; want 1", m.queuedMsgs)
	}
	// The message should still be in the convo, now as provisional.
	found := false
	for _, e := range m.convo {
		if e.provisional && e.provisionalText == "also update the README" {
			found = true
			break
		}
	}
	if !found {
		t.Error("message should be provisional in convo after queued event")
	}
	// The view should show it with "(queued)" suffix.
	view := stripANSI(m.View().Content)
	if !strings.Contains(view, "also update the README") {
		t.Errorf("convo does not show queued message:\n%s", view)
	}
	if !strings.Contains(view, "1 message queued") {
		t.Errorf("status line does not report the queued message:\n%s", view)
	}

	// A second one batches with it.
	m = m.feed(evMsg{"type": "user", "id": "m2", "content": "and the changelog", "queued": true})
	m = m.feed(evMsg{"type": "queued", "text": "and the changelog", "count": 2.0})
	found2 := false
	for _, e := range m.convo {
		if e.provisional && e.provisionalText == "and the changelog" {
			found2 = true
			break
		}
	}
	if !found2 {
		t.Error("second message should be provisional in convo")
	}
	if !strings.Contains(stripANSI(m.View().Content), "2 messages queued") {
		t.Errorf("second queued message not counted:\n%s", stripANSI(m.View().Content))
	}

	// The turn ending alone settles nothing: the engine says when they
	// reached the model.
	m = m.feed(evMsg{"type": "done"})
	if m.queuedRow("m1") < 0 {
		t.Fatal("done settled a message the engine did not say was delivered")
	}
	m = m.feed(evMsg{"type": "delivered", "ids": []any{"m1", "m2"}})
	m = m.feed(evMsg{"type": "queued", "count": 0.0})
	if m.queuedMsgs != 0 {
		t.Errorf("queuedMsgs = %d after delivered; want 0", m.queuedMsgs)
	}
	// No provisional entries should remain.
	for i, e := range m.convo {
		if e.provisional {
			t.Fatalf("convo[%d] should not be provisional after delivered", i)
		}
	}
	// Both messages should now be in the convo as normal user entries.
	convo := stripANSI(convoText(m))
	if !strings.Contains(convo, "also update the README") {
		t.Error("first queued message not in convo after done")
	}
	if !strings.Contains(convo, "and the changelog") {
		t.Error("second queued message not in convo after done")
	}
}

// A queued message with no id (an event log from before ids) settles when
// the turn errors: the fallback, since no delivered event can name it.
func TestTUI_QueuedMessagesOnError(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 100, 30)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m.busy = true

	m = typeStr(m, "fix this bug")
	m = key(m, kEnter)
	m = m.feed(evMsg{"type": "user", "content": "fix this bug", "queued": true})
	m = m.feed(evMsg{"type": "queued", "text": "fix this bug", "count": 1.0})
	// The message should be provisional in the convo.
	found := false
	for _, e := range m.convo {
		if e.provisional && e.provisionalText == "fix this bug" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("message should be provisional in convo after queued event")
	}

	// Error event should clear provisional markers.
	m = m.feed(evMsg{"type": "error", "error": "provider timeout", "fatal": false})
	if m.busy {
		t.Fatal("error should clear busy")
	}
	for i, e := range m.convo {
		if e.provisional {
			t.Fatalf("convo[%d] should not be provisional after error", i)
		}
	}
	convo := stripANSI(convoText(m))
	if !strings.Contains(convo, "fix this bug") {
		t.Error("queued message not in convo after error")
	}
	if !strings.Contains(convo, "provider timeout") {
		t.Error("error text not in convo")
	}
}

// /rag and /poly-lsp are forwarded to the engine (which owns the harness), and the
// `server` event it sends back is rendered into the conversation. The TUI must
// not try to interpret the action itself.
func TestTUI_ServerSlashCommands(t *testing.T) {
	var sent bytes.Buffer
	m := newTUIModel(&dunProc{stdin: nopWC{&sent}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)

	m = typeStr(m, "/rag auto")
	m = key(m, kEnter)
	var got map[string]string
	if err := json.Unmarshal(sent.Bytes(), &got); err != nil {
		t.Fatalf("did not send a command: %q (%v)", sent.String(), err)
	}
	// The line goes to the engine's router, as from every client.
	if got["type"] != "control" || got["id"] != "slash" || got["action"] != "rag auto" {
		t.Fatalf("wrong event: %v", got)
	}

	// The engine's reply is what the user sees, verbatim.
	m = m.feed(evMsg{"type": "server", "id": "raglit", "action": "auto",
		"message": "raglit: autostart on (saved to /ws/.dun/dun.local.json)",
		"tools":   []any{"eval", "search"}})
	if !strings.Contains(convoText(m), "autostart on") {
		t.Fatalf("server reply not shown: %s", convoText(m))
	}
	// A start/stop changes the tool set; the TUI's copy must follow.
	if len(m.tools) != 2 {
		t.Errorf("tool list not refreshed from the server event: %v", m.tools)
	}
}

// A startup hint is the only signal that a tool family is off — the alternative
// symptom is an agent that silently never navigates code.
func TestTUI_ReadyHint(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"},
		"hint": "docs off — /rag on to start it, /rag auto to start it every session"})
	if !strings.Contains(convoText(m), "/rag auto") {
		t.Fatalf("ready hint not shown: %s", convoText(m))
	}
}

// nopWC captures what the TUI writes to the engine.
type nopWC struct{ w io.Writer }

func (n nopWC) Write(p []byte) (int, error) { return n.w.Write(p) }
func (n nopWC) Close() error                { return nil }

// A turn that died is not a session that died. The engine says which, and the
// UI must not offer advice that cannot work — "send a message to retry" to a
// session that can no longer run a turn is how a 30-minute deadline came to
// look like a crash.
func TestTUI_ErrorHintTracksFatality(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)

	m = m.feed(evMsg{"type": "error", "error": "context deadline exceeded", "fatal": false})
	if !strings.Contains(convoText(m), "session is intact") {
		t.Errorf("a recoverable turn failure should say so: %s", convoText(m))
	}

	m = m.feed(evMsg{"type": "error", "error": "context canceled", "fatal": true})
	txt := convoText(m)
	if !strings.Contains(txt, "dun --continue") {
		t.Errorf("a dead session should point at --continue: %s", txt)
	}
	if strings.Count(txt, "session is intact") != 1 {
		t.Errorf("the fatal error must not repeat the retry advice: %s", txt)
	}
}

// The engine announces why it is leaving, so the TUI does not have to report a
// bare "engine exited" and leave the user guessing.
func TestTUI_ExitEventExplainsItself(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "exit", "reason": "interrupted"})
	nm, _ = m.Update(eofMsg{})
	m = nm.(tuiModel)
	if !strings.Contains(convoText(m), "interrupted") {
		t.Errorf("exit reason lost: %s", convoText(m))
	}
}

// The TUI outlives its engine. A crash (stdout closes with no exit event) must
// put a new engine in its place attached to the same session, not leave a dead
// UI behind — the conversation is on disk and the user is still sitting there.
func TestTUI_RespawnsACrashedEngine(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "session", "id": "20260730-101010"})
	if m.sessionID == "" {
		t.Fatal("session id not captured — a respawn could not reattach")
	}

	nm, cmd := m.Update(eofMsg{})
	m = nm.(tuiModel)
	if cmd == nil {
		t.Fatal("a crashed engine should be restarted")
	}
	if m.fatalErr != "" {
		t.Errorf("a restartable death is not fatal: %q", m.fatalErr)
	}
	if !strings.Contains(convoText(m), "reconnecting") {
		t.Errorf("the reconnect should be visible: %s", convoText(m))
	}
	if !m.skipHistory {
		t.Error("a snapshot or history on reattach must be skipped (it is already on screen)")
	}
}

// dund restarts a crashed engine and says so; the TUI shows it, skips the
// history the new engine replays, and clears the error once it is back.
func TestTUI_ShowsTheServiceRestartingTheEngine(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 80, 24)
	m.busy = true
	m = m.feed(evMsg{"type": "engine", "state": "restarting", "reason": "engine exited: signal: killed", "restarts": 1.0})
	m = m.feed(evMsg{"type": "turn_state", "phase": "idle", "queued": []any{}}) // dund's, after the death
	if m.busy || m.restarts != 1 || !strings.Contains(convoText(m), "restarting it") {
		t.Fatalf("restarting: busy=%v restarts=%d\n%s", m.busy, m.restarts, convoText(m))
	}
	// dund says the history is the restart's: what is on screen stays.
	m = m.feed(evMsg{"type": "history", "reason": "restart", "items": []any{map[string]any{"kind": "user", "content": "old"}}})
	if strings.Contains(convoText(m), "old") || !strings.Contains(convoText(m), "restarting it") {
		t.Errorf("the respawned engine's history was rendered again, or replaced the screen:\n%s", convoText(m))
	}
	// Fallback, a dund before history reasons: the history after its
	// "restarting" is skipped as before.
	m = m.feed(evMsg{"type": "engine", "state": "restarting", "reason": "engine exited", "restarts": 2.0})
	m = m.feed(evMsg{"type": "history", "items": []any{map[string]any{"kind": "user", "content": "older"}}})
	if strings.Contains(convoText(m), "older") {
		t.Error("an old dund's restart history was rendered again")
	}
	m = m.feed(evMsg{"type": "engine", "state": "gave_up", "reason": "engine exited"})
	if !strings.Contains(m.fatalErr, "gave up") {
		t.Fatalf("gave_up: %q", m.fatalErr)
	}
	m = m.feed(evMsg{"type": "engine", "state": "started"})
	if m.fatalErr != "" {
		t.Fatalf("started should clear the error: %q", m.fatalErr)
	}
}

// A snapshot on a fresh attach renders the conversation and applies the
// state events it carries.
func TestTUI_SnapshotRendersConversationAndState(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 80, 24)
	m = m.feed(evMsg{"type": "snapshot", "after": 40.0,
		"items": []any{map[string]any{"kind": "user", "content": "earlier question"}},
		"state": []any{map[string]any{"type": "session", "id": "s9"}, map[string]any{"type": "workspace", "branch": "wt-9"}}})
	if !strings.Contains(convoText(m), "earlier question") || m.sessionID != "s9" || m.branch != "wt-9" {
		t.Fatalf("snapshot: session=%q branch=%q\n%s", m.sessionID, m.branch, convoText(m))
	}
}

// The connection is to dund, not to the engine. dund restarting into a new
// build stops its engines first — each says exit — and then the connection
// ends: that is a lost service, and the TUI reconnects (measured: it used to
// take the exit as "it left on purpose" and sit dead until restarted).
func TestTUI_ExitThenLostServiceReconnects(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "session", "id": "20261022-111912"})
	m = m.feed(evMsg{"type": "exit", "reason": "stopped"})
	m = m.feed(evMsg{"type": "engine", "state": "stopped"})
	nm, cmd := m.Update(eofMsg{})
	m = nm.(tuiModel)
	if cmd == nil {
		t.Fatal("the TUI did not reconnect after dund went away")
	}
	if m.fatalErr != "" || !strings.Contains(convoText(m), "reconnecting") {
		t.Errorf("reconnect not shown: err=%q\n%s", m.fatalErr, convoText(m))
	}
	// Leaving is still leaving.
	m.quitting = true
	if _, cmd := m.Update(eofMsg{}); cmd != nil {
		t.Error("a quitting TUI must not reconnect")
	}
}

// dund not back yet: the reconnect is retried with backoff and the attempt
// shown, past the three tries that used to give up inside dund's restart
// window; after reconnectFor it gives up and says how to retry.
func TestTUI_ReconnectRetriesWhileDundComesBack(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 80, 24)
	m = m.feed(evMsg{"type": "session", "id": "20261022-111912"})
	nm, _ := m.Update(eofMsg{})
	m = nm.(tuiModel)
	down := errors.New("dial unix dund.sock: connect: no such file or directory")
	for i := 1; i <= 6; i++ {
		nm, cmd := m.Update(engineUpMsg{err: down, reattach: true})
		m = nm.(tuiModel)
		if cmd == nil {
			t.Fatalf("attempt %d: no retry", i)
		}
		if want := fmt.Sprintf("reconnecting… (attempt %d)", i+1); !strings.Contains(m.fatalErr, want) {
			t.Fatalf("attempt %d: status %q, want %q", i, m.fatalErr, want)
		}
	}
	if d := reconnectDelay(6); d != 8*time.Second {
		t.Errorf("backoff cap: %s", d)
	}
	m.reconnSince = time.Now().Add(-reconnectFor)
	nm, cmd := m.Update(engineUpMsg{err: down, reattach: true})
	m = nm.(tuiModel)
	if cmd != nil || !strings.Contains(m.fatalErr, "cannot reach") || !strings.Contains(convoText(m), "/reconnect") {
		t.Fatalf("give up: cmd=%v err=%q", cmd != nil, m.fatalErr)
	}
}

// A reattach can replay from the middle of a session whose engine has long
// been up — no ready is coming — and must not leave the TUI "starting" with
// input blocked. A new engine says "started", and that waits for ready.
func TestTUI_ReattachDoesNotWaitForAReadyThatIsNotComing(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m = resized(m, 80, 24)
	m = m.feed(evMsg{"type": "session", "id": "20261022-111912"})
	m = m.feed(evMsg{"type": "ready"})
	nm, _ := m.Update(eofMsg{})
	m = nm.(tuiModel)
	nm, _ = m.Update(engineUpMsg{proc: &dunProc{stdin: discardWC{}, ch: make(chan tea.Msg)}, reattach: true})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "user", "content": "from the phone"})
	m = m.feed(evMsg{"type": "done"})
	if m.starting {
		t.Fatal("a reattach with no new engine is stuck starting")
	}
	m = m.feed(evMsg{"type": "engine", "state": "started"})
	if !m.starting {
		t.Fatal("a new engine should hold input until ready")
	}
	m = m.feed(evMsg{"type": "ready"})
	if m.starting {
		t.Fatal("ready should end starting")
	}
}

// A crash LOOP is not survivable by restarting — after the cap the failure is
// reported instead of hidden behind a flickering UI.
func TestTUI_RestartCapGivesUp(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	for i := 0; i < engineRestartMax; i++ {
		nm, cmd := m.Update(eofMsg{})
		m = nm.(tuiModel)
		if cmd == nil {
			t.Fatalf("restart %d should have been attempted", i+1)
		}
	}
	nm, cmd := m.Update(eofMsg{})
	m = nm.(tuiModel)
	if cmd != nil {
		t.Error("past the cap the TUI should stop restarting")
	}
	if !strings.Contains(m.fatalErr, "gave up") {
		t.Errorf("giving up should be reported: %q", m.fatalErr)
	}
	if !strings.Contains(convoText(m), "dun --continue") {
		t.Errorf("the user should be told the conversation survived: %s", convoText(m))
	}
}

// A respawned engine keeps the session's server switches itself, so the TUI
// sends none: a "/rag on" from here would pin a session switch the user never
// set.
func TestTUI_RestartSendsNoServerSwitches(t *testing.T) {
	var sent bytes.Buffer
	m := newTUIModel(&dunProc{stdin: nopWC{&sent}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"search"},
		"servers": []any{map[string]any{"id": "raglit", "running": true}}})
	nm, _ = m.Update(eofMsg{})
	m = nm.(tuiModel)
	sent.Reset()
	m.feed(evMsg{"type": "ready", "tools": []any{"eval"},
		"servers": []any{map[string]any{"id": "raglit", "running": false}}})
	if strings.Contains(sent.String(), `"type":"server"`) {
		t.Errorf("a restart sent a server switch: %q", sent.String())
	}
}

// After the restart cap the TUI is still a working UI, and /reconnect is the
// way back — the alternative is quitting and losing the terminal state for a
// session that is fine on disk.
func TestTUI_ReconnectAfterGivingUp(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m.restarts, m.restartStart = engineRestartMax, time.Now()
	m.fatalErr = "dun engine exited — gave up restarting it"

	cmd := m.runSlash("/reconnect")
	if cmd == nil {
		t.Fatal("/reconnect should spawn an engine")
	}
	if m.restarts != 0 {
		t.Errorf("the retry budget should be refilled, got %d", m.restarts)
	}
	if m.fatalErr != "" {
		t.Errorf("reconnecting clears the dead-engine banner, got %q", m.fatalErr)
	}
	if !strings.Contains(convoText(m), "reconnecting") {
		t.Errorf("the attempt should be visible: %s", convoText(m))
	}
}

// Between an engine dying and its replacement there is no engine. Typing then
// must not panic, and must not swallow the message silently either.
func TestTUI_NoEngineIsSurvivable(t *testing.T) {
	m := newTUIModel(nil, "/ws") // never started
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	if cmd := m.Init(); cmd == nil {
		t.Fatal("Init with no engine should still schedule work (a retry)")
	}
	m = m.sendUser("are you there")
	if m.busy {
		t.Error("nothing was sent, so no turn is running")
	}
	if !strings.Contains(convoText(m), "not sent") {
		t.Errorf("a dropped message must be reported: %s", convoText(m))
	}
	// And the slash commands that talk to the engine say so rather than panic.
	m.runSlash("/rag on")
	if !strings.Contains(convoText(m), "no engine") {
		t.Errorf("server command should report the missing engine: %s", convoText(m))
	}
}

// TestTUI_StreamingMatchesFinalized verifies that the streaming cursor
// (m.cur) is rendered through the same markdown pipeline as finalized text.
// This prevents the visual "jump" where streaming text looks different from
// the finalized block.
func TestTUI_StreamingMatchesFinalized(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m.mdWidth = 80

	// Simulate streaming tokens that form markdown.
	m.cur = "**bold** and `code`"

	// Capture what fullText() renders for the streaming cursor.
	streaming := fullText(m)

	// Now finalize the same text and capture what convoText() produces.
	m.flushCur()
	finalized := convoText(m)

	// Both should be identical — same renderer, same input.
	if streaming != finalized {
		t.Errorf("streaming != finalized:\n  streaming:  %q\n  finalized: %q", streaming, finalized)
	}
}

// TestTUI_ScrollPin verifies that scrolling up unpins the viewport so new
// messages don't jump the user's position, and scrolling back to the bottom
// re-pins it.
func TestTUI_ScrollPin(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")

	// scrollPinned should default to true (follow bottom).
	if !m.scrollPinned {
		t.Fatal("scrollPinned should be true by default")
	}

	// Initialize the viewport with a window size.
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)

	// Add enough content to make the viewport scrollable.
	for i := 0; i < 50; i++ {
		m.convo = append(m.convo, convoEntry{collapsed: fmt.Sprintf("message line %d", i)})
	}
	m.vp.SetLines(strings.Split(fullText(m), "\n"))

	// After setup, pin should still be true.
	if !m.scrollPinned {
		t.Fatal("scrollPinned should still be true after setup")
	}

	// Simulate scrolling up via pgup.
	m = key(m, tea.KeyPressMsg{Code: tea.KeyPgUp})

	// Should be unpinned now.
	if m.scrollPinned {
		t.Fatal("scrollPinned should be false after scrolling up")
	}

	// Simulate scrolling back down to the bottom with multiple pgdowns.
	for i := 0; i < 10; i++ {
		m = key(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	}

	// Should be re-pinned at the bottom.
	if !m.scrollPinned {
		t.Fatal("scrollPinned should be true after scrolling back to bottom")
	}
}

// ── multiline input tests ──

// The composer GROWS. An empty box that reserves four rows costs four rows of
// conversation for nothing, which is what it did.
func TestMultilineInput_Basic(t *testing.T) {
	in := newMultilineInput()
	in.width = 80

	for _, r := range "hello world" {
		in = in.HandleKey(runesKey([]rune{r}))
	}
	if in.Value() != "hello world" {
		t.Fatalf("expected 'hello world', got %q", in.Value())
	}
	if n := len(strings.Split(in.View(), "\n")); n != 1 {
		t.Fatalf("one line of text is one row, got %d", n)
	}

	in.Reset()
	if in.Value() != "" || strings.TrimSpace(in.Value()) != "" {
		t.Fatalf("Reset should clear, got %q", in.Value())
	}
	in.SetValue("preloaded text")
	if in.Value() != "preloaded text" {
		t.Fatalf("SetValue failed: got %q", in.Value())
	}
}

// Regression: with the cursor at the end of a row, View wrote the row, then the
// cursor, then the row AGAIN — every keystroke looked like it had been typed
// twice. `after` was initialised to the whole line and never cleared.
func TestMultilineInput_RendersTextOnce(t *testing.T) {
	in := newMultilineInput()
	in.width = 80
	in.SetValue("hello world")
	in.CursorEnd()

	if n := strings.Count(in.View(), "hello world"); n != 1 {
		t.Fatalf("the text must be rendered exactly once, got %d copies: %q", n, in.View())
	}
}

// Regression: wrapping broke at a space by taking chunk[:space] and then
// advancing past the WHOLE window, so everything between the break and the
// window edge silently vanished from the display — and, because the cursor
// mapping was derived from those strings, took the cursor with it.
func TestWrapLine_KeepsEveryCharacter(t *testing.T) {
	const text = "one two three four five sixseven eight"
	buf := []rune(text)
	segs := wrapLine(buf, 0, len(buf), 10)

	var rebuilt strings.Builder
	for _, s := range segs {
		if s.end-s.start > 10 {
			t.Errorf("row wider than the box: %q", string(buf[s.start:s.end]))
		}
		rebuilt.WriteString(string(buf[s.start:s.end]))
		rebuilt.WriteString(string(buf[s.end:s.next])) // the separator wrapping consumed
	}
	if rebuilt.String() != text {
		t.Fatalf("wrapping lost text:\n want %q\n got  %q", text, rebuilt.String())
	}
}

// The cursor mapping has to be exact in both directions, or editing lands in
// the wrong place. Every offset in a wrapped buffer must survive the round trip.
func TestMultilineInput_CursorRoundTrip(t *testing.T) {
	in := newMultilineInput()
	in.width = 10
	in.SetValue("one two three\nfour five sixseven eight")

	for off := 0; off <= len(in.buf); off++ {
		in.cursor = off
		row, col := in.cursorDisplayPos()
		if got := in.displayToOffset(row, col); got != off {
			t.Fatalf("offset %d → (%d,%d) → %d", off, row, col, got)
		}
	}
}

// Arrows MOVE. The first version inserted a newline into the buffer when → or ↓
// landed on a wrap point, so navigating your own text rewrote it.
func TestMultilineInput_ArrowsDoNotEditTheBuffer(t *testing.T) {
	in := newMultilineInput()
	in.width = 10
	in.SetValue("1234567890abcdefghij")

	for _, k := range []tea.KeyPressMsg{{Code: tea.KeyRight}, {Code: tea.KeyDown}, {Code: tea.KeyUp}, {Code: tea.KeyLeft}} {
		in.cursor = 10 // the wrap point
		in = in.HandleKey(k)
		if in.Value() != "1234567890abcdefghij" {
			t.Fatalf("%v edited the buffer: %q", k, in.Value())
		}
	}
}

// Enter submits, so a newline needs a key of its own.
func TestMultilineInput_AltEnterInsertsNewline(t *testing.T) {
	in := newMultilineInput()
	in.width = 80
	in.SetValue("first")
	in.CursorEnd()

	in = in.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})
	in = in.HandleKey(runesKey([]rune("second")))
	if in.Value() != "first\nsecond" {
		t.Fatalf("alt+enter should insert a newline, got %q", in.Value())
	}
	if n := len(strings.Split(in.View(), "\n")); n != 2 {
		t.Fatalf("two logical lines is two rows, got %d", n)
	}
}

// A text box a shell user cannot drive is not finished.
func TestMultilineInput_ReadlineEditing(t *testing.T) {
	mk := func(v string, cur int) multilineInput {
		in := newMultilineInput()
		in.width = 80
		in.SetValue(v)
		in.cursor = cur
		return in
	}
	cases := []struct {
		name string
		in   multilineInput
		key  tea.KeyPressMsg
		want string
	}{
		{"ctrl+w kills the word behind", mk("hello world", 11), tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}, "hello "},
		{"ctrl+k kills to end of line", mk("hello world", 5), tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}, "hello"},
		{"ctrl+u kills to start of line", mk("hello", 3), tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, "lo"},
		{"ctrl+d deletes forward", mk("hello", 0), tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}, "ello"},
		// On an empty line there is nothing to kill: the key takes the newline.
		{"ctrl+u on an empty line goes to the end of the line above", mk("ab\n\ncd", 3), tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, "ab\ncd"},
		{"ctrl+k on an empty line goes to the start of the line below", mk("ab\n\ncd", 3), tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}, "ab\ncd"},
		{"ctrl+u at a line's start joins it to the line above", mk("ab\ncd", 3), tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, "abcd"},
		{"ctrl+k at a line's end joins the line below", mk("ab\ncd", 2), tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}, "abcd"},
		{"ctrl+u at the buffer's start does nothing", mk("ab", 0), tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, "ab"},
		{"ctrl+k at the buffer's end does nothing", mk("ab", 2), tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}, "ab"},
	}
	for _, c := range cases {
		got := c.in.HandleKey(c.key)
		if got.Value() != c.want {
			t.Errorf("%s: want %q, got %q", c.name, c.want, got.Value())
		}
	}
	for _, c := range []struct {
		key  rune
		want int
	}{{'u', 2}, {'k', 3}} {
		in := mk("ab\n\ncd", 3)
		in = in.HandleKey(tea.KeyPressMsg{Code: c.key, Mod: tea.ModCtrl})
		if in.cursor != c.want {
			t.Errorf("ctrl+%c on the empty line: cursor %d, want %d", c.key, in.cursor, c.want)
		}
	}

	// Motions land on the logical line's bounds, not the buffer's.
	in := mk("first line\nsecond line", 14)
	in = in.HandleKey(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	if in.cursor != 11 {
		t.Errorf("ctrl+a should go to the start of the LINE, got %d", in.cursor)
	}
	in = in.HandleKey(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if in.cursor != len(in.buf) {
		t.Errorf("ctrl+e should go to the end of the line, got %d", in.cursor)
	}
}

// Regression: bindings are matched on Key.String(), and a bracketed paste
// arrived as KeyRunes — so pasting the word "home" was read as the Home key.
func TestMultilineInput_PastedKeyNameIsText(t *testing.T) {
	in := newMultilineInput()
	in.width = 80
	in.SetValue("go ")
	in.CursorEnd()

	in = in.HandlePaste("home")
	if in.Value() != "go home" {
		t.Fatalf("a pasted key name must be typed as text, got %q", in.Value())
	}
}

// ↑ on an EMPTY composer recalls history, the shell's ↑ (USER 2026-10-23),
// and ↓ walks back to an empty composer. On text the person typed, ↑ moves
// within the composer and from the top row scrolls the CONVERSATION (on
// Termux a finger-scroll arrives as a run of plain ↑/↓ keys).
func TestMultilineInput_UpAtFirstRowScrollsConvo(t *testing.T) {
	proc := &dunProc{stdin: discardWC{}}
	m := newTUIModel(proc, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})

	m = typeStr(m, "first message")
	m = key(m, kEnter)

	m = key(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if m.input.Value() != "first message" {
		t.Fatalf("up on an empty composer must recall history, got %q", m.input.Value())
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.input.Value() != "" {
		t.Fatalf("down past the newest must empty the composer, got %q", m.input.Value())
	}
	m = typeStr(m, "my draft")
	m = key(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if m.input.Value() != "my draft" {
		t.Fatalf("up on the person's own text must NOT recall history, got %q", m.input.Value())
	}

	// With the cursor on a LOWER row, up moves the cursor and leaves the text.
	m.input.SetValue("aaa\nbbb")
	m.input.CursorEnd()
	m = key(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if m.input.Value() != "aaa\nbbb" {
		t.Fatalf("up inside the buffer must not recall history, got %q", m.input.Value())
	}
	if row, _ := m.input.cursorDisplayPos(); row != 0 {
		t.Fatalf("up should have moved to the first row, got %d", row)
	}
}

// ↑/↓ from the composer's edge rows scroll the conversation — the keys Termux
// synthesises for a finger-scroll on the alt screen when mouse tracking is off.
func TestVtui_ArrowsScrollConvoFromComposer(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	for i := 0; i < 8; i++ {
		v.send(fmt.Sprintf("msg %d", i))
		v.event(map[string]any{"type": "token", "text": fmt.Sprintf("Reply %d:\n  a\n  b\n  c\n", i)})
		v.event(map[string]any{"type": "done"})
	}
	bottom := v.m.vp.YOffset
	if bottom == 0 {
		t.Fatal("test needs a conversation taller than the viewport")
	}
	v.m = typeStr(v.m, "draft") // the person's own text: ↑ is not history

	nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	v.m = nm.(tuiModel)
	if v.m.vp.YOffset != bottom-1 {
		t.Fatalf("↑ from the composer should scroll up one row: %d -> %d", bottom, v.m.vp.YOffset)
	}
	if v.m.scrollPinned {
		t.Fatal("↑ scrolling off the bottom must unpin, like the wheel does")
	}
	if v.m.input.Value() != "draft" {
		t.Fatalf("↑ must not recall history over a draft, got %q", v.m.input.Value())
	}

	nm, _ = v.m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	v.m = nm.(tuiModel)
	if v.m.vp.YOffset != bottom {
		t.Fatalf("↓ should scroll back down one row: %d -> %d", bottom-1, v.m.vp.YOffset)
	}
	if !v.m.scrollPinned {
		t.Fatal("↓ back to the bottom should re-pin")
	}
}

// With the suggestion picker up, ↑/↓ walk the options FIRST and only scroll the
// conversation once the selection is at the end — the same rule the composer's
// caret follows. Reading the options is exactly when you want to scroll back.
func TestVtui_ArrowsCyclePickerThenScroll(t *testing.T) {
	v := newVtui(80, 15)
	v.m.suggestMode = "auto"
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	for i := 0; i < 8; i++ {
		v.send(fmt.Sprintf("msg %d", i))
		v.event(map[string]any{"type": "token", "text": fmt.Sprintf("Reply %d:\n  a\n  b\n  c\n", i)})
		v.event(map[string]any{"type": "done"})
	}
	v.event(map[string]any{"type": "suggestions", "items": []any{
		map[string]any{"text": "alpha", "prob": 0.6},
		map[string]any{"text": "bravo", "prob": 0.4},
	}})
	if !v.m.suggestActive() {
		t.Fatal("test needs the picker showing")
	}
	bottom := v.m.vp.YOffset

	up := func() { nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyUp}); v.m = nm.(tuiModel) }
	down := func() { nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyDown}); v.m = nm.(tuiModel) }

	// Already at the top of the list: ↑ falls straight through to scrolling
	// (with no history to recall: the empty composer's ↑ is history first).
	v.m.history, v.m.histIdx = nil, 0
	up()
	if v.m.suggestSel != 0 {
		t.Fatalf("↑ at the top of the list must not move the selection, got %d", v.m.suggestSel)
	}
	if v.m.vp.YOffset != bottom-1 {
		t.Fatalf("↑ at the top of the list should scroll: %d -> %d", bottom, v.m.vp.YOffset)
	}
	// ↓ walks the list first…
	down()
	if v.m.suggestSel != 1 {
		t.Fatalf("↓ should move to the next suggestion, got %d", v.m.suggestSel)
	}
	if v.m.vp.YOffset != bottom-1 {
		t.Fatalf("↓ inside the list must not scroll (yoff %d)", v.m.vp.YOffset)
	}
	// …and scrolls once it runs out of options.
	down()
	if v.m.suggestSel != 1 {
		t.Fatalf("↓ past the end must leave the selection, got %d", v.m.suggestSel)
	}
	if v.m.vp.YOffset != bottom {
		t.Fatalf("↓ past the end should scroll back down: %d -> %d", bottom-1, v.m.vp.YOffset)
	}
}

// tallConvo builds a conversation taller than the viewport, parked at the
// bottom, for the scroll-edge tests below.
func tallConvo(t *testing.T) *vtui {
	t.Helper()
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	for i := 0; i < 8; i++ {
		v.send(fmt.Sprintf("msg %d", i))
		v.event(map[string]any{"type": "token", "text": fmt.Sprintf("Reply %d:\n  a\n  b\n  c\n", i)})
		v.event(map[string]any{"type": "done"})
	}
	if v.m.vp.YOffset == 0 {
		t.Fatal("test needs a conversation taller than the viewport")
	}
	return v
}

// A question you cannot read the backlog behind is a question you cannot
// answer: ↑/↓ walk the options and then scroll at the edges, same as everywhere.
func TestVtui_AskArrowsWalkOptionsThenScroll(t *testing.T) {
	v := tallConvo(t)
	v.event(map[string]any{"type": "ask", "question": "Which?", "options": []any{"A", "B"}})
	if !v.m.asking {
		t.Fatal("test needs the ask overlay up")
	}
	bottom := v.m.vp.YOffset
	up := func() { nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyUp}); v.m = nm.(tuiModel) }
	down := func() { nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyDown}); v.m = nm.(tuiModel) }

	up() // already on the first option
	if v.m.askSel != 0 {
		t.Fatalf("↑ on the first option must not move the selection, got %d", v.m.askSel)
	}
	if v.m.vp.YOffset != bottom-1 {
		t.Fatalf("↑ on the first option should scroll: %d -> %d", bottom, v.m.vp.YOffset)
	}

	// Walk to the last row, checking the selection moves and nothing scrolls.
	yoff := v.m.vp.YOffset
	for prev := -1; v.m.askSel != prev; {
		prev = v.m.askSel
		down()
		if v.m.askSel == prev { // fell through: the list was already at its end
			break
		}
		if v.m.vp.YOffset != yoff {
			t.Fatalf("↓ inside the option list must not scroll (yoff %d)", v.m.vp.YOffset)
		}
	}
	if v.m.vp.YOffset != yoff+1 {
		t.Fatalf("↓ past the last option should scroll: %d -> %d", yoff, v.m.vp.YOffset)
	}
}

// ctrl+end ends a scroll-back; ctrl+home goes to the top of the last thing the
// user said.
func TestVtui_ScrollJumpShortcuts(t *testing.T) {
	v := tallConvo(t)
	// Plenty of output under the last user message, so that message is well
	// above the bottom — otherwise the jump clamps and proves nothing.
	v.send("the last thing I said")
	for i := 0; i < 20; i++ {
		v.event(map[string]any{"type": "token", "text": fmt.Sprintf("reply %d\n", i)})
		v.event(map[string]any{"type": "done"})
	}
	bottom := v.m.vp.YOffset
	v.m = typeStr(v.m, "draft") // the person's own text: ↑ scrolls, not history

	for i := 0; i < 4; i++ {
		nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
		v.m = nm.(tuiModel)
	}
	if v.m.vp.YOffset == bottom || v.m.scrollPinned {
		t.Fatalf("setup: expected to be scrolled back and unpinned (yoff=%d pinned=%v)", v.m.vp.YOffset, v.m.scrollPinned)
	}

	nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	v.m = nm.(tuiModel)
	if v.m.vp.YOffset != bottom || !v.m.scrollPinned {
		t.Fatalf("ctrl+end should return to the newest output and re-pin (yoff=%d want %d, pinned=%v)",
			v.m.vp.YOffset, bottom, v.m.scrollPinned)
	}

	// ctrl+home parks the top of the last user message at the top of the
	// viewport. Asserted against the same SetYOffset the model would do, so the
	// test pins the ROW it targets (the last user block, not the first and not
	// the bottom) without depending on how tall the blocks happen to render.
	want := -1
	for i := range v.m.convo {
		if v.m.convo[i].userText != "" && i < len(v.m.frame.rowOffset) {
			want = v.m.frame.rowOffset[i]
		}
	}
	if want <= 0 {
		t.Fatalf("setup: last user message should not be the first row (got %d)", want)
	}
	ref := v.m
	ref.vp.SetYOffset(want)

	nm, _ = v.m.Update(tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
	v.m = nm.(tuiModel)
	if v.m.vp.YOffset != ref.vp.YOffset {
		t.Fatalf("ctrl+home should jump to the last user message (row %d → yoff %d), got %d",
			want, ref.vp.YOffset, v.m.vp.YOffset)
	}
	if v.m.vp.YOffset == bottom {
		t.Fatal("ctrl+home from the bottom should have moved the viewport")
	}
	if v.m.scrollPinned {
		t.Fatal("ctrl+home parks the view; it must not stay pinned to the stream")
	}
}

// Pressed again, ctrl+home steps back one user message at a time, and stops at
// the first; moving the view starts over from the last.
func TestVtui_CtrlHomeStepsBackThroughUserMessages(t *testing.T) {
	v := tallConvo(t)
	var users []int
	for i := range v.m.convo {
		if v.m.convo[i].userText != "" {
			users = append(users, i)
		}
	}
	home := func() string {
		nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
		v.m = nm.(tuiModel)
		return v.m.convo[v.m.userJump].userText
	}
	for k := len(users) - 1; k >= 0; k-- {
		if got, want := home(), v.m.convo[users[k]].userText; got != want {
			t.Fatalf("press %d: on %q, want %q", len(users)-k, got, want)
		}
	}
	yoff := v.m.vp.YOffset
	if got := home(); got != "msg 0" || v.m.vp.YOffset != yoff {
		t.Fatalf("past the first: on %q at %d, want msg 0 at %d", got, v.m.vp.YOffset, yoff)
	}
	nm, _ := v.m.Update(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	v.m = nm.(tuiModel)
	if got := home(); got != "msg 7" {
		t.Fatalf("after ctrl+end: on %q, want msg 7", got)
	}
}

func TestMultilineInput_HistoryViaCtrl(t *testing.T) {
	proc := &dunProc{stdin: discardWC{}}
	m := newTUIModel(proc, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})

	m = typeStr(m, "first message")
	m = key(m, kEnter)
	m = typeStr(m, "second message")
	m = key(m, kEnter)
	if len(m.history) != 2 {
		t.Fatalf("history should have 2 entries, got %d", len(m.history))
	}

	ctrlUp := tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModCtrl}
	m = key(m, ctrlUp)
	if m.input.Value() != "second message" {
		t.Fatalf("ctrl+up should recall the last entry, got %q", m.input.Value())
	}
	m = key(m, ctrlUp)
	if m.input.Value() != "first message" {
		t.Fatalf("ctrl+up should step back, got %q", m.input.Value())
	}
	ctrlDown := tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModCtrl}
	m = key(m, ctrlDown)
	if m.input.Value() != "second message" {
		t.Fatalf("ctrl+down should step forward, got %q", m.input.Value())
	}
	m = key(m, ctrlDown)
	if m.input.Value() != "" {
		t.Fatalf("ctrl+down past the end should clear, got %q", m.input.Value())
	}
}

// A slash line goes into the same history as prompts, in order; a repeat of
// the last entry is not added twice.
func TestMultilineInput_HistoryHoldsSlashCommands(t *testing.T) {
	proc := &dunProc{stdin: discardWC{}}
	m := newTUIModel(proc, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})

	m = typeStr(m, "a prompt")
	m = key(m, kEnter)
	m = typeStr(m, "/rules on ./PARA.md --session")
	m = key(m, kEnter)
	m = typeStr(m, "/rules on ./PARA.md --session")
	m = key(m, kEnter)
	want := []string{"a prompt", "/rules on ./PARA.md --session"}
	if len(m.history) != len(want) || m.history[0] != want[0] || m.history[1] != want[1] {
		t.Fatalf("history = %q, want %q", m.history, want)
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModCtrl})
	if m.input.Value() != want[1] {
		t.Fatalf("ctrl+up should recall the slash line, got %q", m.input.Value())
	}
}

// The placeholder shows whether or not the box has focus — a hint that
// disappears the moment you focus the field is the wrong way round.
func TestMultilineInput_EmptyInput(t *testing.T) {
	proc := &dunProc{stdin: discardWC{}}
	m := newTUIModel(proc, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})

	before := len(m.convo)
	m = key(m, kEnter)
	if len(m.convo) > before {
		t.Fatalf("empty enter should not submit, got %d new entries", len(m.convo)-before)
	}
	if !strings.Contains(stripANSI(m.input.View()), "ask dun") {
		t.Fatalf("a focused empty input should show the placeholder: %q", m.input.View())
	}
	m.input.Blur()
	if !strings.Contains(m.input.View(), "ask dun") {
		t.Fatalf("a blurred empty input should show the placeholder: %q", m.input.View())
	}
}

// ← at the front of the input is an edge: it stops there. It used to hop to
// the conversation (USER 2026-10-23: arrows never change the focus zone).
func TestMultilineInput_LeftAtFrontStaysInInput(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	m.convo = []convoEntry{{collapsed: "a message"}}

	m = key(m, kLeft)
	if m.focus != focusInput {
		t.Fatal("← at the input front must stay in the input")
	}
}

// ── activity zone ──

func withActivity(t *testing.T) tuiModel {
	t.Helper()
	m := newTUIModel(&dunProc{stdin: &echoWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m = nm.(tuiModel)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m = m.feed(evMsg{"type": "agents", "agents": []any{
		map[string]any{"id": 1.0, "state": "running", "prompt": "read the build log", "tokens": 6500.0, "seconds": 122.0},
		map[string]any{"id": 2.0, "state": "idle", "prompt": "count matches", "tokens": 900.0, "seconds": 41.0},
	}})
	m = m.feed(evMsg{"type": "jobs", "jobs": []any{
		map[string]any{"id": 3.0, "command": "go test -race ./...", "state": "running",
			"started": float64(time.Now().Add(-time.Minute).Unix()), "log": "/tmp/job-3.log"},
	}})
	return m
}

// A session that never delegates and never backgrounds a command must lose no
// space to the zone, and tab must keep behaving exactly as it always did.
func TestActivity_EmptyZoneIsSkippedEntirely(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)

	if v := m.activityView(); v != "" {
		t.Fatalf("an empty zone must render nothing, got %q", v)
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.focus != focusConvo {
		t.Fatalf("tab should reach the conversation, got focus %d", m.focus)
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.focus != focusInput {
		t.Fatalf("tab should return to the input, skipping an empty zone, got %d", m.focus)
	}
}

// Collapsed it costs ONE line no matter how many children exist — that is what
// makes it affordable to always show.
func TestActivity_CollapsedIsOneLineWithTheAffordance(t *testing.T) {
	m := withActivity(t)
	v := m.activityView()
	if n := len(strings.Split(v, "\n")); n != 1 {
		t.Fatalf("collapsed must be one line, got %d:\n%s", n, v)
	}
	if !strings.Contains(v, "▸") {
		t.Errorf("the collapsed line must carry the descend affordance: %q", v)
	}
	if !strings.Contains(v, "#1") || !strings.Contains(v, "job 3") {
		t.Errorf("every row should appear in the summary: %q", v)
	}
}

// tab reaches the zone with the table open and the highlight on a row, so →
// goes straight in (USER 2026-10-23). ← is the zone's edge; esc goes home and
// the strip folds back to one line.
func TestActivity_TabOpensTheTableWithAHighlight(t *testing.T) {
	m := withActivity(t)
	m = key(m, kTab) // convo
	m = key(m, kTab) // activity
	if m.focus != focusActivity {
		t.Fatalf("tab should reach the activity zone when it has rows, got %d", m.focus)
	}
	if m.actLevel != actList {
		t.Fatal("focusing the zone should open its table")
	}
	if v := m.activityView(); !strings.Contains(v, "➤") || len(strings.Split(v, "\n")) < 3 {
		t.Errorf("the table should show a row per item with the cursor on one:\n%s", v)
	}

	// Most recent first: the two running rows, then idle agent #2.
	m = key(m, kDown)
	if sel := m.actSelected(); sel == nil || sel.key != (actKey{id: 3}) {
		t.Errorf("down should move to the running job, got %+v", sel)
	}
	m = key(m, kLeft)
	if m.focus != focusActivity || m.actLevel != actList {
		t.Fatalf("← must not leave the zone or fold it, focus=%d level=%d", m.focus, m.actLevel)
	}
	m = key(m, kEsc)
	if m.focus != focusInput || m.actLevel != actCollapsed {
		t.Fatalf("esc should go home and fold the strip, focus=%d level=%d", m.focus, m.actLevel)
	}
	// tab away folds it too.
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.focus != focusActivity {
		t.Fatalf("shift+tab from the input should reach the activity zone, got %d", m.focus)
	}
	m = key(m, kTab)
	if m.focus != focusInput || m.actLevel != actCollapsed {
		t.Fatalf("tab out of the zone should fold it, focus=%d level=%d", m.focus, m.actLevel)
	}
}

func TestActivity_SelectionSurvivesANewRow(t *testing.T) {
	m := withActivity(t)
	m.focus, m.actLevel = focusActivity, actList
	m.actSel = actKey{id: 3} // the job

	m = m.feed(evMsg{"type": "agents", "agents": []any{
		map[string]any{"id": 1.0, "state": "running", "prompt": "a"},
		map[string]any{"id": 2.0, "state": "idle", "prompt": "b"},
		map[string]any{"id": 9.0, "state": "running", "prompt": "brand new"},
	}})
	sel := m.actSelected()
	if sel == nil || sel.key != (actKey{id: 3}) {
		t.Fatalf("the selection must still be on job 3, got %+v", sel)
	}
}

// Descending into an agent is a scope switch: the conversation and the task
// line become that child's, and the strip becomes the way back.
func TestActivity_AgentScopeSwapsTheConversation(t *testing.T) {
	m := withActivity(t)
	m = typeStr(m, "the root task")
	m = key(m, kEnter)
	rootLen := len(m.convo)

	m.focus, m.actLevel = focusActivity, actList
	m.actSel = actKey{agent: true, id: 1}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyRight})

	if m.scopeAgent != 1 {
		t.Fatalf("right on an agent row should enter its scope, got %d", m.scopeAgent)
	}
	if len(m.convo) != 0 {
		t.Errorf("the child's conversation starts empty until its history arrives, got %d", len(m.convo))
	}
	if m.task != "read the build log" {
		t.Errorf("the task line should become the child's prompt, got %q", m.task)
	}
	if v := m.activityView(); !strings.Contains(v, "esc back") {
		t.Errorf("agent scope must offer the way back: %q", v)
	}

	// The child's scrollback arrives, and only for the scope on screen.
	m = m.feed(evMsg{"type": "agent_history", "agent": 7.0, "items": []any{
		map[string]any{"kind": "user", "content": "someone else's conversation"},
	}})
	if len(m.convo) != 0 {
		t.Error("history for another agent must not paste into this scope")
	}
	m = m.feed(evMsg{"type": "agent_history", "agent": 1.0, "items": []any{
		map[string]any{"kind": "user", "content": "read the build log"},
		map[string]any{"kind": "assistant", "content": "137 failures"},
	}})
	// Assert on one word: glamour styles each word separately, so escape codes
	// sit between them in the rendered text.
	if !strings.Contains(convoText(m), "137") {
		t.Errorf("the child's conversation should be on screen: %s", convoText(m))
	}

	// Leaving restores the root conversation exactly.
	m.focus, m.actLevel = focusActivity, actList
	m.actSel = parentKey
	m = key(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.scopeAgent != 0 {
		t.Fatal("descending into the parent row should leave agent scope")
	}
	if len(m.convo) != rootLen || m.task != "the root task" {
		t.Errorf("the root conversation and task must come back: %d entries, task %q", len(m.convo), m.task)
	}
}

// m.task is the last thing the human ASKED for. It no longer has a line of its
// own — it read as a second, broken scroll indicator sitting under the real one
// — but it is still tracked, both for the agent-scoping swap above and for
// whatever displays it next.
func TestActivity_TaskTracksTheLastUserMessage(t *testing.T) {
	m := withActivity(t)
	if m.task != "" {
		t.Errorf("nothing asked yet, so no task: %q", m.task)
	}
	m = typeStr(m, "formalize the jobs table")
	m = key(m, kEnter)
	if m.task != "formalize the jobs table" {
		t.Errorf("task should be the last message, got %q", m.task)
	}

	m2 := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m2.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m2 = nm.(tuiModel)
	m2 = m2.feed(evMsg{"type": "history", "items": []any{
		map[string]any{"kind": "user", "content": "the resumed task"},
	}})
	if m2.task != "the resumed task" {
		t.Errorf("a resumed session should carry its task, got %q", m2.task)
	}

	// And it draws nothing: the top row is the header or the scroll overlay,
	// never a second copy of the newest message.
	v := newVtui(80, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	v.send("formalize the jobs table")
	for _, row := range screen(v)[:1] {
		if strings.Contains(row, "formalize the jobs table") {
			t.Errorf("the task still has a line of its own: %q", strings.TrimRight(row, " "))
		}
	}
}

// Arrows never change the focus zone (USER 2026-10-23): at every edge of every
// zone they stop. Only tab and shift+tab move between zones.
func TestFocus_ArrowsStopAtEveryEdge(t *testing.T) {
	m := withActivity(t)
	m.convo = []convoEntry{{collapsed: "first"}, {collapsed: "second"}}
	m.refresh()
	stay := func(z int, what string, k tea.KeyPressMsg) {
		t.Helper()
		m = key(m, k)
		if m.focus != z {
			t.Fatalf("%s moved focus %d → %d", what, z, m.focus)
		}
	}
	// The input: empty, so the cursor is at both its front and its back.
	for _, k := range []tea.KeyPressMsg{kLeft, kRight, kUp, kDown} {
		stay(focusInput, "input "+k.String(), k)
	}
	m = typeStr(m, "abc")
	stay(focusInput, "→ at the input's end", kRight)
	m.input.cursor = 0
	stay(focusInput, "← at the input's front", kLeft)
	m.input.Reset()

	// The conversation: top, bottom, and a block with nothing to open.
	m = key(m, kTab)
	if m.focus != focusConvo {
		t.Fatalf("tab should reach the conversation, got %d", m.focus)
	}
	m.sel = 0
	stay(focusConvo, "↑ at the top", kUp)
	stay(focusConvo, "← with nothing to ascend", kLeft)
	stay(focusConvo, "→ with nothing to descend", kRight)
	m.sel = len(m.convo) - 1
	stay(focusConvo, "↓ at the bottom", kDown)
	stay(focusConvo, "→ at the bottom", kRight)

	// The activity zone: first row, last row, ←.
	m = key(m, kTab)
	if m.focus != focusActivity {
		t.Fatalf("tab should reach the activity zone, got %d", m.focus)
	}
	stay(focusActivity, "↑ on the first row", kUp)
	stay(focusActivity, "← in the zone", kLeft)
	for range 5 {
		stay(focusActivity, "↓ to the last row", kDown)
	}
	if sel := m.actSelected(); sel == nil || sel.key != (actKey{agent: true, id: 2}) {
		t.Fatalf("↓ should stop on the last row (idle agent #2), got %+v", sel)
	}
	m = key(m, kTab)
	if m.focus != focusInput {
		t.Fatalf("tab from the activity zone should wrap to the input, got %d", m.focus)
	}
}

// A job that has finished is still listed, so the zone is still reachable:
// a dead job is the one most worth reading.
func TestActivity_OnlyDeadJobsIsStillReachable(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = nm.(tuiModel)
	now := float64(time.Now().Unix())
	m = m.feed(evMsg{"type": "jobs", "jobs": []any{
		map[string]any{"id": 7.0, "command": "make", "state": "killed", "started": now - 9, "ended": now - 3},
		map[string]any{"id": 8.0, "command": "true", "state": "ok", "started": now - 2, "ended": now - 1},
	}})
	m = key(m, kTab)
	m = key(m, kTab)
	if m.focus != focusActivity {
		t.Fatalf("finished jobs should keep the zone reachable, got focus %d", m.focus)
	}
	if sel := m.actSelected(); sel == nil || sel.key != (actKey{id: 8}) {
		t.Fatalf("the job that ended last should be highlighted, got %+v", sel)
	}
}

// An engine command leaves the TUI as the line typed (the engine's router,
// commands.go, parses it — its tests pin the routing); /mcp add stays here,
// as the form.
func TestTUI_EngineSlashWireForm(t *testing.T) {
	for line, want := range map[string]string{
		"/mcp":              "mcp",
		"/mcp RESTART LSP":  "mcp RESTART LSP",
		"/rephrase on":      "rephrase on",
		"/remember a  note": "remember a note",
		"/not-a-command x":  "not-a-command x",
	} {
		var buf bytes.Buffer
		m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
		m.runSlash(line)
		var got map[string]string
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatalf("%s wrote %q, which is not one JSON event: %v", line, buf.String(), err)
		}
		if got["type"] != "control" || got["id"] != "slash" || got["action"] != want {
			t.Errorf("%s: %v, want slash %q", line, got, want)
		}
	}
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	m.runSlash("/mcp add")
	if buf.Len() != 0 || !m.mcpForm {
		t.Errorf("/mcp add should open the form and send nothing; sent %q", buf.String())
	}
}

// ── idle-gated suggestions ─────────────────────────────────────────
//
// The engine used to volunteer a suggestion call at the end of every turn,
// including autonomous ones. It now asks only when the UI says the human is
// idle, and these pin the four conditions that gate the request.

// suggestReq drives the model to the point where a suggestion could fire and
// reports what went to the engine.
func suggestReq(t *testing.T, setup func(*tuiModel)) (tuiModel, string) {
	t.Helper()
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.starting = false                                              // a live session: servers are up
	m.suggestMode = "auto"                                          // opt in: the default is off
	m.convo = []convoEntry{{userText: "q"}, {collapsed: "a reply"}} // something to predict from
	// The turn ends: the idle clock starts here.
	m = m.feed(evMsg{"type": "done"})
	// setup runs AFTER `done` because it describes the state at the moment the
	// tick LANDS. Running it before proved nothing for the busy case — `done`
	// clears busy, so that subtest passed while testing the opposite.
	if setup != nil {
		setup(&m)
	}
	m.lastKeyAt = time.Now().Add(-2 * idleSuggestDelay) // pretend the wait elapsed
	out, _ := m.update(idleSuggestMsg{})
	return out.(tuiModel), buf.String()
}

func TestSuggest_FiresOnceWhenIdle(t *testing.T) {
	m, sent := suggestReq(t, nil)
	if !strings.Contains(sent, `"id":"suggest"`) {
		t.Fatalf("an idle, empty input should ask for suggestions; engine got %q", sent)
	}
	if !m.suggestedThisIdle {
		t.Error("the idle must be marked spent")
	}
	// A second tick in the same idle must NOT ask again.
	var buf2 bytes.Buffer
	m.proc = &dunProc{stdin: bufCloser{&buf2}}
	m.lastKeyAt = time.Now().Add(-2 * idleSuggestDelay)
	if _, _ = m.update(idleSuggestMsg{}); strings.Contains(buf2.String(), "suggest") {
		t.Errorf("a second tick in one idle must not ask again; engine got %q", buf2.String())
	}
}

func TestSuggest_HeldBackWhileTheHumanIsBusy(t *testing.T) {
	for name, setup := range map[string]func(*tuiModel){
		"text in the input": func(m *tuiModel) { m.input.SetValue("half a thought") },
		"a turn is running": func(m *tuiModel) { m.busy = true },
		"answering an ask":  func(m *tuiModel) { m.asking = true },
		"suggestions off":   func(m *tuiModel) { m.suggestMode = "off" },
		"picker already up": func(m *tuiModel) { m.suggestions = []suggestion{{text: "x"}} },
		"inspector is open": func(m *tuiModel) { m.inspecting = true },
	} {
		t.Run(name, func(t *testing.T) {
			if _, sent := suggestReq(t, setup); strings.Contains(sent, "suggest") {
				t.Errorf("must not ask while %s; engine got %q", name, sent)
			}
		})
	}
}

// The wait is a DEBOUNCE, not a poll: a keystroke inside the window pushes the
// deadline out instead of letting the tick through.
func TestSuggest_KeystrokeRestartsTheWait(t *testing.T) {
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.suggestMode = "auto"
	m.convo = []convoEntry{{userText: "q"}, {collapsed: "a reply"}}
	m = m.feed(evMsg{"type": "done"})

	// A key arrives now, so the deadline is 3s from now, not from `done`.
	nm2, cmd := m.Update(runesKey([]rune{'h'}))
	m = nm2.(tuiModel)
	if cmd == nil {
		t.Fatal("a keystroke in a suggestible session should keep the debounce armed")
	}
	out, again := m.update(idleSuggestMsg{})
	m = out.(tuiModel)
	if strings.Contains(buf.String(), "suggest") {
		t.Errorf("the tick fired early after a keystroke; engine got %q", buf.String())
	}
	if again == nil {
		t.Error("an early tick must re-arm for the remainder, not give up")
	}
	if !m.idleTickPending {
		t.Error("the re-armed tick must be tracked")
	}
}

// Nothing to predict from, or suggestions off: no timer at all. A keypress the
// UI ignores must stay ignored.
func TestSuggest_NoTimerWhenItCouldNeverFire(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m.suggestMode = "auto" // test the empty-convo gate, not the off gate
	if _, cmd := m.Update(runesKey([]rune{'x'})); cmd != nil {
		t.Error("an empty conversation has nothing to suggest from — no timer")
	}
	m.convo = []convoEntry{{userText: "q"}, {collapsed: "a reply"}}
	m.suggestMode = "off"
	if _, cmd := m.Update(runesKey([]rune{'x'})); cmd != nil {
		t.Error("suggestions off — no timer")
	}
}

// F13: an idle TUI session with default settings (no /suggest on) starts no
// model call on its own. A turn finishes, the idle debounce elapses, and the
// engine receives nothing.
func TestSuggest_DefaultIsOff_NoIdleModelCall(t *testing.T) {
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.starting = false
	m.convo = []convoEntry{{userText: "q"}, {collapsed: "a reply"}}
	m = m.feed(evMsg{"type": "done"})
	m.lastKeyAt = time.Now().Add(-2 * idleSuggestDelay)
	_, _ = m.update(idleSuggestMsg{})
	if strings.Contains(buf.String(), "suggest") {
		t.Errorf("an idle session with the default (off) must not ask the engine for suggestions: %q", buf.String())
	}
}

// /suggest reaches the engine as a slash line (the engine's router owns it),
// and the engine's settings answer turns the idle call on.
func TestSuggest_SlashOnThenIdleAsks(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.starting = false
	m.runSlash("/suggest auto")
	if !strings.Contains(buf.String(), `"slash"`) || !strings.Contains(buf.String(), "suggest auto") {
		t.Fatalf("/suggest auto not forwarded: %q", buf.String())
	}
	m = m.feed(evMsg{"type": "settings", "suggest": "auto"})
	m.convo = []convoEntry{{userText: "q"}, {collapsed: "a reply"}}
	m = m.feed(evMsg{"type": "done"})
	buf.Reset()
	m.lastKeyAt = time.Now().Add(-2 * idleSuggestDelay)
	_, _ = m.update(idleSuggestMsg{})
	if !strings.Contains(buf.String(), `"suggest"`) {
		t.Errorf("an idle session in auto must ask the engine for suggestions: %q", buf.String())
	}
}

// Pending messages: a mid-turn message is queued, then lifted into the next
// tool result. The tool result alone settles nothing; the engine's delivered
// event, after it, makes the row a normal user entry after the result.
func TestTUI_PendingClearedOnToolResult(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m.busy = true

	// Simulate a queued mid-turn message (the "queued" event).
	m = m.feed(evMsg{"type": "tool_call", "tool": "eval", "call_id": "c1", "args": map[string]any{}})
	m = m.feed(evMsg{"type": "user", "id": "m1", "content": "fix the bug", "queued": true})
	m = m.feed(evMsg{"type": "queued", "text": "fix the bug", "count": 1.0})
	// The message should be provisional in the convo.
	found := false
	for _, e := range m.convo {
		if e.provisional && e.provisionalText == "fix the bug" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("message should be provisional in convo after queued event")
	}
	if m.queuedMsgs != 1 {
		t.Fatalf("queued event should set queuedMsgs, got %d", m.queuedMsgs)
	}

	// A tool result arrives: still queued until the engine says delivered.
	m = m.feed(evMsg{"type": "tool_result", "tool": "eval", "call_id": "c1", "result": "ok"})
	if m.queuedRow("m1") < 0 {
		t.Fatal("the tool result settled the message by itself")
	}
	m = m.feed(evMsg{"type": "delivered", "ids": []any{"m1"}, "call_id": "c1"})
	m = m.feed(evMsg{"type": "queued", "count": 0.0})
	for i, e := range m.convo {
		if e.provisional {
			t.Fatalf("convo[%d] should not be provisional after delivered", i)
		}
	}
	if last := m.convo[len(m.convo)-1]; last.userText != "fix the bug" || last.msgID != "m1" {
		t.Fatalf("the delivered message is not last: %+v", last)
	}
	if m.queuedMsgs != 0 {
		t.Fatalf("queued count 0 should clear queuedMsgs, got %d", m.queuedMsgs)
	}

	// The queued message should be in the convo as a user entry.
	text := convoText(m)
	if !strings.Contains(text, "fix the bug") {
		t.Fatalf("convo should contain the lifted message: %q", text)
	}
}

// When a turn has no tool calls (the LLM replies without calling tools),
// the queued messages are flushed by flushQueued and rendered on the done event.
// ── virtual TUI rendering tests ──────────────────────────────────────

func TestVtui_UserMessageFullWidth(t *testing.T) {
	v := newVtui(40, 15) // phone-size terminal
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	v.send("hello world")

	// The user message should appear in the conversation.
	if !strings.Contains(v.convo(), "hello world") {
		t.Fatalf("convo missing user message:\n%s", v.convo())
	}
	// The user message entry should have userText set for full-width rendering.
	m := v.model()
	var foundUser bool
	for _, e := range m.convo {
		if e.userText == "hello world" {
			foundUser = true
			break
		}
	}
	if !foundUser {
		t.Fatal("user message should have userText set for full-width background rendering")
	}
}

func TestVtui_PhoneSizeWrapping(t *testing.T) {
	v := newVtui(20, 10) // very narrow terminal
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	v.send("short")
	v.event(map[string]any{"type": "token", "text": "this is a long response that should wrap across multiple lines in a narrow terminal"})
	v.event(map[string]any{"type": "done"})

	out := v.view()
	lines := strings.Split(out, "\n")
	// Check conversation content lines only (skip header, divider, input, status).
	for i, ln := range lines {
		plain := stripANSI(ln)
		// Skip non-convo lines.
		if strings.HasPrefix(plain, "dun") || strings.HasPrefix(plain, "─") {
			continue
		}
		if strings.Contains(plain, "ready") || strings.Contains(plain, "scroll") || strings.Contains(plain, "ask dun") {
			continue
		}
		// Convo content should wrap to terminal width.
		if len(plain) > 0 && len(plain) > 25 {
			t.Errorf("convo line %d too long for 20-col terminal (%d chars): %q", i, len(plain), plain)
		}
	}
}

func TestVtui_SendShowsMessage(t *testing.T) {
	v := newVtui(80, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	v.send("test message")

	// The message should appear in the rendered view.
	out := v.view()
	if !strings.Contains(out, "test message") {
		t.Fatalf("sent message not visible in view:\n%s", out)
	}
	// Busy once the engine's turn starts.
	v.event(map[string]any{"type": "turn", "kind": "user"})
	if !v.model().busy {
		t.Fatal("model should be busy after send")
	}
}

func TestVtui_Resize(t *testing.T) {
	v := newVtui(80, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	v.send("hello")

	wide := v.view()
	v.resize(40, 15)
	narrow := v.view()

	// Narrow view should have shorter lines.
	wideLines := strings.Split(wide, "\n")
	narrowLines := strings.Split(narrow, "\n")

	maxWide := 0
	for _, ln := range wideLines {
		n := len(stripANSI(ln))
		if n > maxWide {
			maxWide = n
		}
	}
	maxNarrow := 0
	for _, ln := range narrowLines {
		n := len(stripANSI(ln))
		if n > maxNarrow {
			maxNarrow = n
		}
	}
	if maxNarrow >= maxWide {
		t.Errorf("narrow view max line (%d) should be < wide view max line (%d)", maxNarrow, maxWide)
	}
}

func TestVtui_ScrollOverlay(t *testing.T) {
	// Build a conversation tall enough to scroll in a small terminal.
	v := newVtui(60, 12)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	// Fill with enough content to overflow the viewport.
	for i := 0; i < 10; i++ {
		v.send(fmt.Sprintf("message %d", i))
		v.event(map[string]any{"type": "token", "text": fmt.Sprintf("response %d to your message\n", i)})
		v.event(map[string]any{"type": "done"})
	}

	// At bottom with YOffset=0, no overlay (nothing off-screen above).
	m := v.model()
	var overlay string
	if m.vp.YOffset != 0 {
		// Viewport may be at bottom with YOffset > 0 if content is tall.
		// In that case overlay should show the last off-screen message.
		overlay = m.scrollOverlay()
		if overlay == "" {
			t.Log("at bottom with YOffset>0: no overlay (content may fit)")
		}
	} else {
		overlay = m.scrollOverlay()
		if overlay != "" {
			t.Errorf("at YOffset=0: overlay should be empty, got %q", stripANSI(overlay))
		}
	}

	// Scroll up by directly setting YOffset (simulating user scroll).
	v.setYOffset(3)
	v.setScrollPin(false)
	_ = v.view() // refresh with new offset

	m = v.model()
	if m.scrollPinned {
		t.Fatal("should be unpinned after scrolling up")
	}

	overlay = m.scrollOverlay()
	if overlay == "" {
		t.Fatalf("scrolled up: overlay should show off-screen user message (yOff=%d, convoLen=%d)", m.vp.YOffset, len(m.convo))
	}
	plain := stripANSI(overlay)
	if !strings.HasPrefix(plain, "› ") {
		t.Errorf("overlay should start with '› ', got %q", plain)
	}

	// Scroll back to bottom.
	v.setScrollPin(true)
	_ = v.view()
	m = v.model()
	if !m.scrollPinned {
		t.Fatal("should be pinned again at bottom")
	}
	// At bottom, GotoBottom sets YOffset to the end — overlay may or may not
	// show depending on whether content extends above the viewport.
	overlay = m.scrollOverlay()
	if m.vp.YOffset == 0 && overlay != "" {
		t.Errorf("at YOffset=0: overlay should be empty, got %q", stripANSI(overlay))
	}
}

// TestVtui_ScrollOverlayChanges verifies that the overlay text updates as
// the user scrolls further up — the first off-screen user message should
// change to reflect which message is now hidden.
func TestVtui_ScrollOverlayChanges(t *testing.T) {
	v := newVtui(60, 12)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	// Build a tall conversation with distinct user messages.
	for i := 0; i < 10; i++ {
		v.send(fmt.Sprintf("msg %d", i))
		v.event(map[string]any{"type": "token", "text": fmt.Sprintf("reply %d\n", i)})
		v.event(map[string]any{"type": "done"})
	}

	v.setScrollPin(false)

	// Scroll progressively further up and verify the overlay changes.
	var seen []string
	for yOff := 3; yOff <= 30; yOff += 5 {
		v.setYOffset(yOff)
		_ = v.view()
		overlay := v.model().scrollOverlay()
		if overlay == "" {
			continue // might not have off-screen user messages at this offset
		}
		plain := stripANSI(overlay)
		seen = append(seen, plain)
	}

	if len(seen) < 2 {
		t.Fatalf("expected overlay to show different messages at different scroll positions, got %v", seen)
	}

	// Verify the overlay actually changed between positions.
	if seen[0] == seen[len(seen)-1] {
		t.Errorf("overlay did not change across scroll positions: always %q", seen[0])
	}

	// Each overlay should reference a user message.
	for _, s := range seen {
		if !strings.HasPrefix(s, "› msg ") {
			t.Errorf("overlay should reference a user message, got %q", s)
		}
	}
}

func TestTUI_PendingFlushedOnDone(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m.busy = true

	m = m.feed(evMsg{"type": "user", "content": "also check tests", "queued": true})
	m = m.feed(evMsg{"type": "queued", "text": "also check tests", "count": 1.0})

	// No tool_call/tool_result — just tokens and done.
	m = m.feed(evMsg{"type": "token", "text": "ok"})
	m = m.feed(evMsg{"type": "done"})

	// The provisional marker should be cleared by the done handler.
	for i, e := range m.convo {
		if e.provisional {
			t.Fatalf("convo[%d] should not be provisional after done", i)
		}
	}
	text := convoText(m)
	if !strings.Contains(text, "also check tests") {
		t.Fatalf("convo should contain the flushed message: %q", text)
	}
}

// Multiple queued messages should all be rendered after the tool result that
// lifted them, in the order they were queued.
func TestTUI_MultiplePendingMessages(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m.busy = true

	m = m.feed(evMsg{"type": "user", "id": "a", "content": "first", "queued": true})
	m = m.feed(evMsg{"type": "queued", "text": "first", "count": 1.0})
	m = m.feed(evMsg{"type": "user", "id": "b", "content": "second", "queued": true})
	m = m.feed(evMsg{"type": "queued", "text": "second", "count": 2.0})

	// Both should be provisional.
	provCount := 0
	for _, e := range m.convo {
		if e.provisional {
			provCount++
		}
	}
	if provCount != 2 {
		t.Fatalf("should have 2 provisional, got %d", provCount)
	}

	m = m.feed(evMsg{"type": "tool_result", "tool": "eval", "result": "ok"})
	m = m.feed(evMsg{"type": "delivered", "ids": []any{"a", "b"}})
	for i, e := range m.convo {
		if e.provisional {
			t.Fatalf("convo[%d] should not be provisional after delivered", i)
		}
	}

	text := convoText(m)
	if i, j := strings.Index(text, "first"), strings.Index(text, "second"); i < 0 || j < i {
		t.Fatalf("convo should contain both messages: %q", text)
	}
}

// Pending messages on error should also be rendered into the convo.
func TestTUI_PendingClearedOnError(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m.busy = true

	m = m.feed(evMsg{"type": "user", "content": "before crash", "queued": true})
	m = m.feed(evMsg{"type": "queued", "text": "before crash", "count": 1.0})
	m = m.feed(evMsg{"type": "error", "error": "provider down"})

	// The message should no longer be provisional — it was flushed on error.
	for i, e := range m.convo {
		if e.provisional {
			t.Fatalf("convo[%d] should not be provisional after error", i)
		}
	}
	text := convoText(m)
	if !strings.Contains(text, "before crash") {
		t.Fatalf("convo should contain the message flushed on error: %q", text)
	}
}

// TestVtui_ScrollOverlayInHeader verifies that the scroll overlay replaces
// the title bar (not a separate line) and that the header shows the normal
// dun title when at the bottom.
func TestVtui_ScrollOverlayInHeader(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	// Build a conversation tall enough to scroll (60+ lines of output).
	for i := 0; i < 15; i++ {
		v.send(fmt.Sprintf("user message %d", i))
		// Each response is 4 lines to ensure we get well over 60 total.
		resp := fmt.Sprintf("Response %d:\n", i)
		for j := 0; j < 3; j++ {
			resp += fmt.Sprintf("  line %d.%d of the assistant reply\n", i, j)
		}
		v.event(map[string]any{"type": "token", "text": resp})
		v.event(map[string]any{"type": "done"})
	}

	// At bottom: header should show the dun title bar, not an overlay.
	out := v.view()
	lines := strings.Split(out, "\n")
	if len(lines) == 0 {
		t.Fatal("view produced no output")
	}
	firstLine := lines[0]
	if strings.Contains(firstLine, "› user message") {
		t.Errorf("at bottom: header should show dun title, not overlay; got %q", firstLine)
	}
	if !strings.Contains(firstLine, "dun") {
		t.Errorf("at bottom: header should contain 'dun'; got %q", firstLine)
	}

	// Scroll up: header should now show the off-screen user message.
	v.setYOffset(5)
	v.setScrollPin(false)
	out = v.view()
	lines = strings.Split(out, "\n")
	firstLine = lines[0]
	if !strings.Contains(firstLine, "›") {
		t.Errorf("scrolled up: header should show overlay with '›'; got %q", firstLine)
	}
	if strings.Contains(firstLine, "dun") && !strings.Contains(firstLine, "user message") {
		t.Errorf("scrolled up: header should show user message, not dun title; got %q", firstLine)
	}

	// Verify no extra blank line between header and viewport (the overlay
	// replaced the header, it didn't add a line).
	// Count the total lines — should equal terminal height + status line.
	if len(lines) < v.h {
		t.Errorf("view too short: got %d lines, expected at least %d", len(lines), v.h)
	}

	// Scroll further up: overlay should update to show a different message.
	v.setYOffset(20)
	out = v.view()
	lines = strings.Split(out, "\n")
	firstLine = lines[0]
	if !strings.Contains(firstLine, "›") {
		t.Errorf("scrolled further: header should still show overlay; got %q", firstLine)
	}

	// Scroll back to bottom: header should revert to dun title.
	v.setScrollPin(true)
	v.m.refresh() // triggers GotoBottom()
	out = v.view()
	lines = strings.Split(out, "\n")
	firstLine = lines[0]
	if strings.Contains(firstLine, "› user message") && !strings.Contains(firstLine, "dun") {
		t.Errorf("back at bottom: header should show dun title; got %q", firstLine)
	}
}

// TestVtui_ScrollOverlayAfterReplay verifies the overlay works after a
// replay (the /reload path: fresh model → history event → replay → scroll).
func TestVtui_ScrollOverlayAfterReplay(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	// Simulate a history event (what the engine sends on resume/reload).
	items := make([]any, 0)
	for i := 0; i < 10; i++ {
		items = append(items, map[string]any{"kind": "user", "content": fmt.Sprintf("user message %d", i)})
		resp := fmt.Sprintf("Response %d:\n", i)
		for j := 0; j < 3; j++ {
			resp += fmt.Sprintf("  line %d.%d of the assistant reply\n", i, j)
		}
		items = append(items, map[string]any{"kind": "assistant", "content": resp})
	}
	v.event(map[string]any{"type": "history", "items": items})

	m := v.model()
	if len(m.convo) == 0 {
		t.Fatal("replay produced no convo entries")
	}

	// Verify userText is set on user entries.
	userCount := 0
	for _, e := range m.convo {
		if e.userText != "" {
			userCount++
		}
	}
	if userCount != 10 {
		t.Fatalf("expected 10 user entries with userText, got %d", userCount)
	}

	// At bottom: no overlay.
	overlay := m.scrollOverlay()
	if overlay != "" {
		t.Errorf("at bottom: overlay should be empty, got %q", stripANSI(overlay))
	}

	// Scroll up: overlay should show the last off-screen user message.
	v.setYOffset(5)
	v.setScrollPin(false)
	m = v.model()
	overlay = m.scrollOverlay()
	if overlay == "" {
		t.Fatalf("scrolled up (yOff=%d): overlay should show off-screen user message; convoLen=%d blockHLen=%d",
			m.vp.YOffset, len(m.convo), len(m.frame.blockH))
	}
	plain := stripANSI(overlay)
	if !strings.HasPrefix(plain, "› ") {
		t.Errorf("overlay should start with '› ', got %q", plain)
	}

	// Verify the header in View() shows the overlay.
	out := v.view()
	lines := strings.Split(out, "\n")
	firstLine := lines[0]
	if !strings.Contains(firstLine, "›") {
		t.Errorf("header should show overlay; got %q", firstLine)
	}
}

// TestVtui_ScrollOverlayAfterRefresh verifies that the overlay survives a
// refresh() call while scrolled up — the common case where blinkTickMsg
// fires refresh() between a scroll and the next View(). This caught the
// bug where AtBottom() used stale m.vp.Height.
func TestVtui_ScrollOverlayAfterRefresh(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	// Build a tall conversation.
	for i := 0; i < 10; i++ {
		v.send(fmt.Sprintf("msg %d", i))
		resp := fmt.Sprintf("Reply %d:\n", i)
		for j := 0; j < 3; j++ {
			resp += fmt.Sprintf("  line %d.%d\n", i, j)
		}
		v.event(map[string]any{"type": "token", "text": resp})
		v.event(map[string]any{"type": "done"})
	}

	// Scroll up by setting YOffset and unpinning (simulates mouse wheel).
	v.setYOffset(10)
	v.setScrollPin(false)

	// A blinkTick fires refresh() — this is what happens in the real TUI
	// between a scroll event and the next View().
	v.m.refresh()

	// refresh() should NOT have re-pinned or reset YOffset since scrollPinned
	// is false.
	m := v.model()
	if m.scrollPinned {
		t.Fatal("refresh() should not re-pin when scrollPinned is false")
	}
	if m.vp.YOffset == 0 {
		t.Fatal("refresh() should not reset YOffset when scrollPinned is false")
	}

	// The overlay should still show.
	out := v.view()
	lines := strings.Split(out, "\n")
	firstLine := lines[0]
	if !strings.Contains(firstLine, "›") {
		t.Errorf("after refresh while scrolled: header should show overlay; got %q", firstLine)
	}

	// Now pin and refresh — should scroll to bottom and hide overlay.
	v.setScrollPin(true)
	v.m.refresh()
	out = v.view()
	lines = strings.Split(out, "\n")
	firstLine = lines[0]
	if strings.Contains(firstLine, "› msg") && !strings.Contains(firstLine, "dun") {
		t.Errorf("after pin+refresh: header should show dun title; got %q", firstLine)
	}
}

// TestVtui_ScrollOverlayViaMouseWheel verifies the overlay works through the
// actual mouse wheel path (not direct YOffset manipulation).
func TestVtui_ScrollOverlayViaMouseWheel(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	for i := 0; i < 10; i++ {
		v.send(fmt.Sprintf("msg %d", i))
		resp := fmt.Sprintf("Reply %d:\n", i)
		for j := 0; j < 3; j++ {
			resp += fmt.Sprintf("  line %d.%d\n", i, j)
		}
		v.event(map[string]any{"type": "token", "text": resp})
		v.event(map[string]any{"type": "done"})
	}

	// At bottom: header shows dun title.
	out := v.view()
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[0], "dun") {
		t.Errorf("at bottom: header should show dun; got %q", lines[0])
	}

	// Scroll up via mouse wheel (one click = 3 lines by default).
	msg := mouseMsg(mousePress, tea.MouseWheelUp, 0, 0)
	nm, _ := v.m.Update(msg)
	v.m = nm.(tuiModel)

	// Should be unpinned now.
	if v.m.scrollPinned {
		t.Fatalf("mouse wheel should unpin scroll (yOff=%d, atBottom=%v)",
			v.m.vp.YOffset, v.m.vp.AtBottom())
	}

	// Header should show overlay.
	out = v.view()
	lines = strings.Split(out, "\n")
	firstLine := lines[0]
	if !strings.Contains(firstLine, "›") {
		t.Errorf("after mouse wheel: header should show overlay; yOff=%d; got %q",
			v.m.vp.YOffset, firstLine)
	}
}

// TestVtui_ScrollOverlayContentGrowsWhileScrolled verifies the overlay stays
// visible when new content arrives (token event) while the user is scrolled up.
func TestVtui_ScrollOverlayContentGrowsWhileScrolled(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	// Build enough content to scroll.
	for i := 0; i < 8; i++ {
		v.send(fmt.Sprintf("msg %d", i))
		resp := fmt.Sprintf("Reply %d:\n", i)
		for j := 0; j < 3; j++ {
			resp += fmt.Sprintf("  line %d.%d\n", i, j)
		}
		v.event(map[string]any{"type": "token", "text": resp})
		v.event(map[string]any{"type": "done"})
	}

	// Scroll up.
	v.setYOffset(10)
	v.setScrollPin(false)

	// Verify overlay is showing.
	out := v.view()
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[0], "›") {
		t.Fatalf("scrolled up: header should show overlay; got %q", lines[0])
	}

	// New content arrives while scrolled — a token event triggers refresh()
	// but does NOT re-pin (only done/error do that).
	v.event(map[string]any{"type": "token", "text": "new content line 1\nnew content line 2\n"})

	// The overlay should still show — refresh() should not have re-pinned.
	m := v.model()
	if m.scrollPinned {
		t.Fatal("token event should not re-pin when scrollPinned is false")
	}

	out = v.view()
	lines = strings.Split(out, "\n")
	firstLine := lines[0]
	if !strings.Contains(firstLine, "›") {
		t.Errorf("after content grows: header should still show overlay; got %q", firstLine)
	}
}

// TestVtui_ScrollOverlaySwitchesMessages verifies that when two user messages
// are separated by lots of content, scrolling past each one updates the overlay
// to show the correct off-screen message. This caught a bug where the overlay
// stuck on the first off-screen message and never switched to the next one.
func TestVtui_ScrollOverlaySwitchesMessages(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	// Build a conversation with two user messages separated by lots of content.
	// Use wide lines so each wraps to exactly one row — we need predictable
	// row offsets for the scrollOverlay math.
	wideLine := func(n int) string {
		return strings.Repeat("x", 70) + fmt.Sprintf(" line %d\n", n)
	}

	v.send("first")
	resp1 := ""
	for i := 0; i < 30; i++ {
		resp1 += wideLine(i)
	}
	v.event(map[string]any{"type": "token", "text": resp1})
	v.event(map[string]any{"type": "done"})

	v.send("second")
	resp2 := ""
	for i := 0; i < 30; i++ {
		resp2 += wideLine(i)
	}
	v.event(map[string]any{"type": "token", "text": resp2})
	v.event(map[string]any{"type": "done"})

	// Scroll up progressively and verify the overlay switches.
	var overlays []string
	for yOff := 5; yOff <= 110; yOff += 5 {
		v.setYOffset(yOff)
		v.setScrollPin(false)
		overlay := v.model().scrollOverlay()
		if overlay != "" {
			overlays = append(overlays, stripANSI(overlay))
		}
	}

	if len(overlays) == 0 {
		t.Fatal("expected at least one overlay, got none")
	}

	// Find which messages appeared in the overlay.
	hasFirst := false
	hasSecond := false
	for _, o := range overlays {
		if strings.Contains(o, "first") {
			hasFirst = true
		}
		if strings.Contains(o, "second") {
			hasSecond = true
		}
	}

	if !hasSecond {
		t.Errorf("overlay never showed 'second'; got: %v", overlays)
	}
	if !hasFirst {
		t.Errorf("overlay never showed 'first'; got: %v", overlays)
	}

	// As yOff increases (scrolling further up), the overlay should show 'first'
	// (the earlier message, already off-screen) then switch to 'second' once
	// it too scrolls off the top of the viewport.
	firstMsg := ""
	secondMsg := ""
	for _, o := range overlays {
		if strings.Contains(o, "first") && firstMsg == "" {
			firstMsg = "first"
		}
		if strings.Contains(o, "second") && firstMsg != "" && secondMsg == "" {
			secondMsg = "second"
		}
	}
	if firstMsg != "first" || secondMsg != "second" {
		t.Errorf("overlay should show 'first' then 'second' as scroll increases, got order: %v", overlays)
	}
}

// TestVtui_ScrollOverlaySwitchesAfterResume verifies the overlay switches
// between two user messages after a resume (history replay) + scroll cycle.
// This caught a bug where the overlay stuck on one message after resume
// and never updated when scrolling past the other.
func TestVtui_ScrollOverlaySwitchesAfterResume(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	wideLine := func(n int) string {
		return strings.Repeat("x", 70) + fmt.Sprintf(" line %d\n", n)
	}

	// Simulate a history replay with two user messages separated by content.
	items := make([]any, 0)
	items = append(items, map[string]any{"kind": "user", "content": "first"})
	resp1 := ""
	for i := 0; i < 30; i++ {
		resp1 += wideLine(i)
	}
	items = append(items, map[string]any{"kind": "assistant", "content": resp1})
	items = append(items, map[string]any{"kind": "user", "content": "second"})
	resp2 := ""
	for i := 0; i < 30; i++ {
		resp2 += wideLine(i)
	}
	items = append(items, map[string]any{"kind": "assistant", "content": resp2})
	v.event(map[string]any{"type": "history", "items": items})

	// Scroll up, then resume (pin + refresh), then scroll up again.
	// The overlay should still switch between messages on the second scroll.

	// First scroll — verify overlay works.
	v.setYOffset(63)
	v.setScrollPin(false)
	overlay := stripANSI(v.model().scrollOverlay())
	if !strings.Contains(overlay, "second") {
		t.Logf("first scroll overlay: %q", overlay)
	}

	// Resume: pin and refresh (simulates new content arriving or user scrolling to bottom).
	v.setScrollPin(true)
	v.m.refresh()

	// Second scroll — overlay should still switch.
	v.setYOffset(5)
	v.setScrollPin(false)
	overlay = stripANSI(v.model().scrollOverlay())
	if !strings.Contains(overlay, "first") {
		t.Errorf("after resume, low scroll: overlay should show 'first', got %q", overlay)
	}

	v.setYOffset(63)
	v.setScrollPin(false)
	overlay = stripANSI(v.model().scrollOverlay())
	if !strings.Contains(overlay, "second") {
		t.Errorf("after resume, high scroll: overlay should show 'second', got %q", overlay)
	}
}

// TestVtui_ScrollOverlaySwitchesViaMouseWheelAfterReplay verifies the overlay
// switches between two user messages when scrolling via mouse wheel after a
// history replay (the /reload path). This caught a bug where the overlay stuck
// on one message and never updated as the user scrolled further up.
func TestVtui_ScrollOverlaySwitchesViaMouseWheelAfterReplay(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	wideLine := func(n int) string {
		return strings.Repeat("x", 70) + fmt.Sprintf(" line %d\n", n)
	}

	// Simulate a history replay with two user messages separated by content.
	items := make([]any, 0)
	items = append(items, map[string]any{"kind": "user", "content": "first"})
	resp1 := ""
	for i := 0; i < 30; i++ {
		resp1 += wideLine(i)
	}
	items = append(items, map[string]any{"kind": "assistant", "content": resp1})
	items = append(items, map[string]any{"kind": "user", "content": "second"})
	resp2 := ""
	for i := 0; i < 30; i++ {
		resp2 += wideLine(i)
	}
	items = append(items, map[string]any{"kind": "assistant", "content": resp2})
	v.event(map[string]any{"type": "history", "items": items})

	// Scroll up via mouse wheel, collecting overlays at each step.
	// One wheel click = 3 lines. Scroll enough to pass both messages.
	var seen []string
	for i := 0; i < 30; i++ {
		msg := mouseMsg(mousePress, tea.MouseWheelUp, 0, 0)
		nm, _ := v.m.Update(msg)
		v.m = nm.(tuiModel)

		overlay := v.m.scrollOverlay()
		if overlay != "" {
			plain := stripANSI(overlay)
			if len(seen) == 0 || seen[len(seen)-1] != plain {
				seen = append(seen, plain)
			}
		}
	}

	if len(seen) < 2 {
		t.Fatalf("expected overlay to show at least two different messages while scrolling, got %v", seen)
	}

	// Verify both messages appeared.
	hasFirst, hasSecond := false, false
	for _, s := range seen {
		if strings.Contains(s, "first") {
			hasFirst = true
		}
		if strings.Contains(s, "second") {
			hasSecond = true
		}
	}
	if !hasFirst {
		t.Errorf("overlay never showed 'first'; saw: %v", seen)
	}
	if !hasSecond {
		t.Errorf("overlay never showed 'second'; saw: %v", seen)
	}
}

// TestVtui_ViewFitsTerminal pins the frame's row budget. Bubble Tea's renderer
// keeps the LAST h lines of whatever View returns, so one row of overdraw costs
// the header — the row the scroll overlay is drawn in. That is invisible in any
// test that calls scrollOverlay() directly, which is what every other overlay
// test here does.
func TestVtui_ViewFitsTerminal(t *testing.T) {
	const w, h = 80, 20
	for _, tc := range []struct {
		name string
		prep func(v *vtui)
	}{
		{"bare", func(*vtui) {}},
		{"after a send", func(v *vtui) { v.send("do the thing") }},
		// The activity strip is what still takes a row off the top, now that the
		// task line — the original overdraw — is gone.
		{"activity strip", func(v *vtui) {
			v.event(map[string]any{"type": "agents", "agents": []any{
				map[string]any{"n": 1.0, "state": "running", "prompt": "dig"},
			}})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newVtui(w, h)
			v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
			tc.prep(v)
			if got := lipgloss.Height(v.view()); got != h {
				t.Errorf("View() drew %d rows into a %d-row terminal", got, h)
			}
			if v.m.vp.Height != v.m.convoHeight() {
				t.Errorf("viewport height %d != drawn height %d — AtBottom/GotoBottom "+
					"clamp against the wrong window", v.m.vp.Height, v.m.convoHeight())
			}
		})
	}
}

// TestVtui_ScrollOverlayReachesTheScreen scrolls with the wheel and reads the
// overlay off the TOP ROW OF THE RENDERED FRAME, not from scrollOverlay(). With
// a task line present the frame used to overdraw by one row, so the renderer
// dropped the overlay entirely and the top row the user saw was the task line —
// which never changes while scrolling, and read as "the indicator is stuck".
func TestVtui_ScrollOverlayReachesTheScreen(t *testing.T) {
	v := newVtui(80, 15)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})

	wideLine := func(n int) string {
		return strings.Repeat("x", 70) + fmt.Sprintf(" line %d\n", n)
	}
	body := func() string {
		var b strings.Builder
		for i := 0; i < 30; i++ {
			b.WriteString(wideLine(i))
		}
		return b.String()
	}
	// Resume: history replay sets the task line, the way /reload does.
	v.event(map[string]any{"type": "history", "items": []any{
		map[string]any{"kind": "user", "content": "FIRSTMSG"},
		map[string]any{"kind": "assistant", "content": body()},
		map[string]any{"kind": "user", "content": "SECONDMSG"},
		map[string]any{"kind": "assistant", "content": body()},
	}})

	// What the terminal actually shows: Bubble Tea's renderer keeps the last h
	// lines of the frame (standard_renderer.go), so an overdrawn frame loses its
	// top row before anyone sees it — see screen().
	var tops []string
	for i := 0; i < 25; i++ {
		nm, _ := v.m.Update(mouseMsg(mousePress, tea.MouseWheelUp, 0, 0))
		v.m = nm.(tuiModel)
		if top := topRow(v); len(tops) == 0 || tops[len(tops)-1] != top {
			tops = append(tops, top)
		}
	}

	joined := strings.Join(tops, " | ")
	if !strings.Contains(joined, "SECONDMSG") {
		t.Errorf("top row never showed SECONDMSG while scrolling: %s", joined)
	}
	if !strings.Contains(joined, "FIRSTMSG") {
		t.Errorf("top row never showed FIRSTMSG while scrolling: %s", joined)
	}
	if len(tops) < 2 {
		t.Errorf("top row never changed while scrolling past both messages: %s", joined)
	}
}

// bigConvo is a resume-sized conversation: two user messages with a lot of
// content between and after them.
func bigConvo(w, h int) *vtui {
	v := newVtui(w, h)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	var b strings.Builder
	for i := 0; i < 60; i++ {
		b.WriteString(strings.Repeat("x", w-10) + fmt.Sprintf(" line %d\n", i))
	}
	v.event(map[string]any{"type": "history", "items": []any{
		map[string]any{"kind": "user", "content": "FIRSTMSG"},
		map[string]any{"kind": "assistant", "content": b.String()},
		map[string]any{"kind": "user", "content": "SECONDMSG"},
		map[string]any{"kind": "assistant", "content": b.String()},
	}})
	return v
}

// TestVtui_ResizeKeepsScrollPosition — a resize must not move the reader.
//
// The viewport used to be rebuilt from scratch on every WindowSizeMsg, and a
// fresh one starts at YOffset 0, so each resize threw you to the top of the
// conversation. On a phone the soft keyboard opening and closing IS a resize and
// it fires constantly, which made a scrolled-up session unreadable.
//
// WHICH EDGE IS HELD CHANGED. This asserted YOffset equality — holding the TOP
// row — which was a proxy for "not thrown to row 0". Holding the top means the
// BOTTOM moves by the height delta, and the keyboard covers the bottom of the
// screen: a reader parked on the last few done messages watched them slide out
// from under the fold every time it appeared. The bottom row is now the anchor,
// so YOffset necessarily moves; what must not move is the content being read.
func TestVtui_ResizeKeepsScrollPosition(t *testing.T) {
	v := bigConvo(80, 40)
	v.m.vp.SetYOffset(40)
	v.m.scrollPinned = false
	wantBottom := bottomRow(v.m)
	before := v.m.vp.YOffset

	v.resize(80, 20) // keyboard opens
	if got := bottomRow(v.m); got != wantBottom {
		t.Errorf("keyboard open moved the bottom row: %q → %q", wantBottom, got)
	}
	if v.m.vp.YOffset == 0 && before != 0 {
		t.Error("keyboard open threw the reader to the top")
	}

	v.resize(80, 40) // keyboard closes
	if got := bottomRow(v.m); got != wantBottom {
		t.Errorf("keyboard close moved the bottom row: %q → %q", wantBottom, got)
	}
	if got := v.m.vp.YOffset; got != before {
		t.Errorf("a round trip should land back where it started: %d → %d", before, got)
	}
}

// TestVtui_PinnedStaysAtBottom — pinned means pinned, including across the
// resize that changes how many rows the conversation gets.
func TestVtui_PinnedStaysAtBottom(t *testing.T) {
	v := bigConvo(80, 40)
	// The history event added the task line, which costs the conversation a
	// row. refresh() had already scrolled using the previous frame's height, so
	// the viewport sat one row short of the bottom and hid the newest line.
	if !v.m.vp.AtBottom() {
		t.Errorf("pinned but not at the bottom after a resume: YOffset=%d height=%d",
			v.m.vp.YOffset, v.m.vp.Height)
	}
	for _, h := range []int{20, 40, 12, 40} {
		v.resize(80, h)
		if !v.m.vp.AtBottom() {
			t.Errorf("pinned but not at the bottom after resizing to h=%d: YOffset=%d height=%d",
				h, v.m.vp.YOffset, v.m.vp.Height)
		}
	}
}

// topRow is what the terminal shows on its first line — see screen() for why
// that is not simply the first line View returned.
func topRow(v *vtui) string { return strings.TrimRight(screen(v)[0], " ") }

// TestVtui_WrapFitsWithoutCuttingText — refresh() skips wrapping a block whose
// widest line already fits the pane. If that check is ever wrong the damage is
// silent: the viewport truncates over-width lines (MaxWidth in its View), so
// the text is not pushed off the edge, it is simply gone.
//
// The oracle is independent of the caching: whatever refresh decided, each
// block's recorded height must equal the height of that block correctly
// wrapped to the pane.
func TestVtui_WrapFitsWithoutCuttingText(t *testing.T) {
	v := newVtui(80, 12)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString(strings.Repeat("word ", 14) + fmt.Sprintf("line %d\n", i))
	}
	b.WriteString(strings.Repeat("Z", 120) + "\n") // a token no width can break on
	v.event(map[string]any{"type": "history", "items": []any{
		map[string]any{"kind": "user", "content": "FIRSTMSG"},
		map[string]any{"kind": "assistant", "content": b.String()},
	}})

	// Narrow, widen, and come back: the cache has to be right in every
	// direction, not just on the way down.
	for _, w := range []int{80, 79, 60, 40, 24, 100, 40, 80} {
		v.resize(w, 12)
		for i := range v.m.convo {
			e := &v.m.convo[i]
			if e.userText != "" || e.docs != nil {
				continue // rendered with a full-width background instead
			}
			want := lipgloss.Height(cellbuf.Wrap(e.view(), max(1, v.m.vp.Width), ""))
			if got := v.m.frame.blockH[i]; got != want {
				t.Errorf("w=%d entry %d: recorded height %d, correctly-wrapped height %d — text is being cut off",
					w, i, got, want)
			}
		}
	}
}

// TestVtui_MarkdownReflowsOnResize — a finalized assistant message is rendered
// through glamour exactly once, and that render bakes in the word-wrap width
// that was current when it happened. A pre-wrapped line has no break
// opportunity left for cellbuf to find on a narrower pane, so without
// re-rendering from mdSource a resize down leaves over-width lines that the
// viewport silently truncates (MaxWidth): the text is not pushed off the edge,
// it is simply gone. This test resizes in both directions and asserts no
// rendered line ever exceeds the window.
func TestVtui_MarkdownReflowsOnResize(t *testing.T) {
	v := newVtui(100, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	md := strings.Repeat(
		"this is a reasonably long markdown line that should wrap when the window gets narrower than it is wide\n\n", 3)
	for _, chunk := range []string{md[:100], md[100:]} {
		v.event(map[string]any{"type": "token", "text": chunk})
	}
	v.event(map[string]any{"type": "done"})
	// Narrow, widen, narrow again: the re-render has to be right in every
	// direction, not just on the way down.
	for _, w := range []int{100, 60, 30, 80} {
		v.resize(w, 24)
		for i, l := range v.m.vp.lines {
			if cw := lipgloss.Width(l); cw > w {
				t.Errorf("w=%d row %d: rendered line is %d cells wide — text is being cut off", w, i, cw)
			}
		}
	}
}

// TestVtui_MarkdownTokenDoesNotReRender — F1: the re-render branch must fire on
// a WIDTH change only. A streamed token between two resizes triggers a refresh
// (via the render tick) at the same width, and it must not pay for a glamour
// re-render of any finalized block — that is the per-token invariant the wrap
// cache exists for. The oracle is the rendered string itself: if refresh
// re-rendered from mdSource, e.collapsed would be rebuilt (same input, but we
// pin it by identity across the token).
func TestVtui_MarkdownTokenDoesNotReRender(t *testing.T) {
	v := newVtui(100, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	md := strings.Repeat(
		"this is a reasonably long markdown line that should wrap when the window gets narrower than it is wide\n\n", 3)
	for _, chunk := range []string{md[:100], md[100:]} {
		v.event(map[string]any{"type": "token", "text": chunk})
	}
	v.event(map[string]any{"type": "done"})
	// A done appends the blank turn-gap row, so the finalized block is the
	// entry just before it.
	e := &v.m.convo[len(v.m.convo)-2]
	if e.mdSource == "" {
		t.Fatal("the finalized block has no mdSource — the test is not exercising the fix")
	}
	// Move to a width where the branch has already run once, so wrapW is set.
	// The finalized block is convo[len-2] — the blank turn-gap is still last.
	v.resize(60, 24)
	if v.m.convo[len(v.m.convo)-2].wrapW == 0 {
		t.Fatalf("wrapW was not set after a resize — the cache is not being filled (mdSource=%q)",
			v.m.convo[len(v.m.convo)-2].mdSource)
	}
	e = &v.m.convo[len(v.m.convo)-2]
	before := e.collapsed
	// Stream another token at the SAME width: refresh runs (render tick), but
	// no mdSource block may be re-rendered. m.cur grows, so vp.lines change —
	// the finalized block's own render must not.
	v.event(map[string]any{"type": "token", "text": "more"})
	nm, _ := v.m.Update(renderTickMsg{})
	v.m = nm.(tuiModel)
	e = &v.m.convo[len(v.m.convo)-2]
	if e.collapsed != before {
		t.Error("a token at unchanged width re-rendered the finalized markdown — the branch must fire on width change only")
	}
}

// TestVtui_MarkdownReflowFromZeroWrap — F1: the `e.wrapW == 0` clause of the
// re-render branch. A block appended while the pane is at width W gets
// measured at W on its first refresh (wrapW := W), so the zero clause is
// reached only when a refresh happens at a DIFFERENT width than the one that
// last measured it — which is exactly what a resize does, and what this test
// drives: every resize must leave no line wider than the window, in both
// directions.
func TestVtui_MarkdownReflowFromZeroWrap(t *testing.T) {
	v := newVtui(100, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	md := strings.Repeat(
		"this is a reasonably long markdown line that should wrap when the window gets narrower than it is wide\n\n", 3)
	for _, chunk := range []string{md[:100], md[100:]} {
		v.event(map[string]any{"type": "token", "text": chunk})
	}
	v.event(map[string]any{"type": "done"})
	// A done appends the blank turn-gap row, so the finalized block is the
	// entry just before it.
	e := &v.m.convo[len(v.m.convo)-2]
	if e.mdSource == "" {
		t.Fatal("the finalized block has no mdSource — the test is not exercising the fix")
	}
	// The entry was measured at 100 on the done-refresh; a resize to any other
	// width must re-render it, and the result must fit.
	for _, w := range []int{60, 30, 100, 45} {
		v.resize(w, 24)
		for i, l := range v.m.vp.lines {
			if cw := lipgloss.Width(l); cw > w {
				t.Errorf("w=%d row %d: rendered line is %d cells wide — text is being cut off", w, i, cw)
			}
		}
	}
}

// TestVtui_MarkdownReflowsOnResizeFocused — F2: in conversation focus the pane
// reserves one column for the gutter, so the effective wrap width is vp.Width-1
// while m.md still wraps at the terminal width. The two differ by a few cells,
// and this file has been burned by off-by-a-few-cells before — pin that no
// rendered line exceeds the WINDOW in either focus state, across resizes.
func TestVtui_MarkdownReflowsOnResizeFocused(t *testing.T) {
	v := newVtui(100, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	md := strings.Repeat(
		"this is a reasonably long markdown line that should wrap when the window gets narrower than it is wide\n\n", 3)
	for _, chunk := range []string{md[:100], md[100:]} {
		v.event(map[string]any{"type": "token", "text": chunk})
	}
	v.event(map[string]any{"type": "done"})
	for _, focus := range []int{focusInput, focusConvo} {
		v.m.focus = focus
		if focus == focusConvo {
			v.m.sel = len(v.m.convo) - 1 // a selection makes selMode real
		}
		for _, w := range []int{100, 60, 30, 80} {
			v.resize(w, 24)
			for i, l := range v.m.vp.lines {
				if cw := lipgloss.Width(l); cw > w {
					t.Errorf("focus=%d w=%d row %d: rendered line is %d cells wide — text is being cut off", focus, w, i, cw)
				}
			}
		}
	}
}

// enterAgentScopeByKeys descends into a child using only the keys a person
// presses — the existing scope test sets focus and actSel by hand, which
// proves leaveAgentScope works but not that anyone can reach it.
func enterAgentScopeByKeys(t *testing.T) tuiModel {
	t.Helper()
	m := withActivity(t)
	m = typeStr(m, "the root task")
	m = key(m, kEnter)
	m = key(m, kTab) // input → convo
	m = key(m, kTab) // convo → activity
	if m.focus != focusActivity {
		t.Fatalf("tab twice should reach the activity zone, focus=%d", m.focus)
	}
	m = key(m, kRight) // focus opened the table: descend into the selected agent
	if m.scopeAgent == 0 {
		t.Fatal("could not enter agent scope with keys")
	}
	return m
}

// You must be able to get back out of a child, by the keys the screen names.
// Descending left the user in a conversation with no exit: ← only cycled focus
// round and round, and esc — the other thing anyone tries — QUIT dun.
func TestActivity_LeavingAgentScope(t *testing.T) {
	for _, tc := range []struct {
		name string
		k    tea.KeyPressMsg
	}{
		{"left", tea.KeyPressMsg{Code: tea.KeyLeft}},
		{"esc", kEsc},
	} {
		t.Run("from the input, "+tc.name, func(t *testing.T) {
			m := enterAgentScopeByKeys(t)
			m = key(m, tc.k)
			if m.scopeAgent != 0 {
				t.Errorf("%s did not leave agent scope", tc.name)
			}
			if m.quitting {
				t.Errorf("%s quit dun instead of leaving the child", tc.name)
			}
			if m.task != "the root task" {
				t.Errorf("the root conversation did not come back: task %q", m.task)
			}
		})
	}

	// From the conversation, ← still closes open blocks first; it only leaves
	// the scope once there is nothing left to ascend inside it.
	t.Run("from the conversation, left", func(t *testing.T) {
		m := enterAgentScopeByKeys(t)
		m = key(m, kTab) // input → convo
		if m.focus != focusConvo {
			t.Fatalf("focus=%d, want the conversation", m.focus)
		}
		m = key(m, tea.KeyPressMsg{Code: tea.KeyLeft})
		if m.scopeAgent != 0 {
			t.Error("← from the child's conversation did not go back to the session")
		}
	})

	// And the strip's own way back still works, and says how to do it.
	t.Run("via the activity strip", func(t *testing.T) {
		m := enterAgentScopeByKeys(t)
		m = key(m, kTab)
		m = key(m, kTab)
		m = key(m, kRight) // descend into "parent" (focus opened the strip)
		if m.scopeAgent != 0 {
			t.Error("the strip's parent row did not leave agent scope")
		}
	})

	// ← in the strip, inside a scope, is the same level out as from the
	// conversation: it leaves the child, and is not a zone move.
	t.Run("via the activity strip, left", func(t *testing.T) {
		m := enterAgentScopeByKeys(t)
		m = key(m, kTab)
		m = key(m, kTab)
		if m.focus != focusActivity {
			t.Fatalf("focus=%d, want the strip", m.focus)
		}
		m = key(m, tea.KeyPressMsg{Code: tea.KeyLeft})
		if m.scopeAgent != 0 {
			t.Error("← in the strip did not leave agent scope")
		}
	})
}

// esc outside agent scope has no level left to leave: it says how to exit
// rather than exiting.
func TestTUI_EscOutsideAgentScopeSaysHowToExit(t *testing.T) {
	m := withActivity(t)
	m = key(m, kEsc)
	if m.quitting || !strings.Contains(m.flashText, "to exit: /exit (ctrl+c quits, the session runs on)") {
		t.Errorf("esc quit (%v) or did not say how to exit: %q", m.quitting, m.flashText)
	}
}

// The pre-conversation cost must be readable BEFORE the first turn. It used to
// arrive only on the usage event, which fires after a turn completes — so a
// session that had run nothing but tool calls showed "not reported" for a number
// the harness computed at startup, which is exactly when somebody asks.
func TestTUI_ContextCostArrivesWithoutACompletedTurn(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m = m.feed(evMsg{
		"type": "context_cost", "system_tokens": float64(638), "system_exact": true,
		"system_prompt": float64(11), "system_shared": float64(497),
		"system_parts": []any{
			map[string]any{"name": "built-in tools", "tokens": float64(44)},
			map[string]any{"name": "mcp: raglit", "tokens": float64(43)},
			map[string]any{"name": "mcp: chrome", "tokens": float64(43)},
		},
	})

	s := m.ctxStats
	if s.systemTokens != 638 || !s.systemExact || s.systemPrompt != 11 || s.systemShared != 497 {
		t.Fatalf("context_cost not applied: %+v", s)
	}
	if len(s.systemParts) != 3 {
		t.Fatalf("want 3 rows, got %v", s.systemParts)
	}
	sum := s.systemPrompt + s.systemShared
	for _, p := range s.systemParts {
		sum += p.Tokens
	}
	if sum != s.systemTokens {
		t.Errorf("rows sum to %d but total says %d", sum, s.systemTokens)
	}
}

// The estimate lands first and the exact count replaces it. Both carry the same
// fields, so a later event must overwrite rather than merge — a stale estimated
// row surviving beside exact ones is the mixed table the design refuses.
func TestTUI_ExactCostReplacesTheEstimate(t *testing.T) {
	m := newTUIModel(&dunProc{}, "/ws")
	m = m.feed(evMsg{
		"type": "context_cost", "system_tokens": float64(900), "system_exact": false,
		"system_prompt": float64(20),
		"system_parts":  []any{map[string]any{"name": "built-in tools", "tokens": float64(880)}},
	})
	m = m.feed(evMsg{
		"type": "context_cost", "system_tokens": float64(638), "system_exact": true,
		"system_prompt": float64(11), "system_shared": float64(497),
		"system_parts": []any{map[string]any{"name": "built-in tools", "tokens": float64(130)}},
	})
	if !m.ctxStats.systemExact || m.ctxStats.systemTokens != 638 {
		t.Fatalf("exact count did not replace the estimate: %+v", m.ctxStats)
	}
	if len(m.ctxStats.systemParts) != 1 || m.ctxStats.systemParts[0].Tokens != 130 {
		t.Errorf("stale estimated rows survived: %v", m.ctxStats.systemParts)
	}
}

// readSideCalls replaces the TUI's copy on every usage event — the engine
// sends the session total, not a delta. A second event must not double the
// first, and an event without the field (an older engine) must not clear a
// newer engine's numbers... or wait, it must: the map is the whole truth, and
// an engine that stopped sending it is an engine that has no side calls.
func TestSideCalls_ReadReplacesAndToleratesMissing(t *testing.T) {
	var s contextStats
	s.readSideCalls(map[string]any{"side_calls": map[string]any{
		"suggest": map[string]any{"calls": 2.0, "latency_ms": 600.0, "last_ms": 300.0,
			"processed": 80.0, "cached": 120.0, "generated": 80.0, "avg_ms": 300.0, "tok_per_s": 133.0},
	}})
	if got := s.sideCalls["suggest"].calls; got != 2 {
		t.Fatalf("first read: calls = %d, want 2", got)
	}
	// Same kind reported again with a bigger total: replace, don't sum.
	s.readSideCalls(map[string]any{"side_calls": map[string]any{
		"suggest": map[string]any{"calls": 3.0, "latency_ms": 900.0, "last_ms": 300.0,
			"processed": 120.0, "cached": 180.0, "generated": 120.0, "avg_ms": 300.0, "tok_per_s": 133.0},
	}})
	if got := s.sideCalls["suggest"].calls; got != 3 {
		t.Fatalf("second read must replace, not accumulate: calls = %d", got)
	}
	// A malformed row is dropped, not fatal.
	s.readSideCalls(map[string]any{"side_calls": map[string]any{"commit": "bogus"}})
	if len(s.sideCalls) != 0 {
		t.Fatalf("bogus row must not survive: %v", s.sideCalls)
	}
	// No field at all: an older engine (or a turn from before the first side
	// call). The read leaves the previous snapshot in place — the last real
	// numbers are still the best knowledge, and a section that blinks away on
	// every turn is worse than one that lags.
	s.readSideCalls(map[string]any{"side_calls": map[string]any{
		"suggest": map[string]any{"calls": 3.0},
	}})
	s.readSideCalls(map[string]any{"total": 10})
	if got := s.sideCalls["suggest"].calls; got != 3 {
		t.Fatalf("missing field must not erase the last real snapshot: calls = %d", got)
	}
}

// sideCallBlock renders one row per kind, in a stable (sorted) order, with the
// kind's plain-English meaning — a reader of /context should not have to know
// which helper "rescue" names.
func TestSideCallBlock_Renders(t *testing.T) {
	var s contextStats
	s.readSideCalls(map[string]any{"side_calls": map[string]any{
		"commit": map[string]any{"calls": 1.0, "latency_ms": 1200.0, "last_ms": 1200.0,
			"processed": 500.0, "cached": 400.0, "generated": 60.0, "avg_ms": 1200.0, "tok_per_s": 50.0},
		"suggest": map[string]any{"calls": 2.0, "latency_ms": 600.0, "last_ms": 300.0,
			"processed": 80.0, "cached": 120.0, "generated": 80.0, "avg_ms": 300.0, "tok_per_s": 133.0},
	}})
	out := sideCallBlock(&s)
	if out == "" {
		t.Fatal("side calls present but the block is empty")
	}
	for _, want := range []string{"side calls", "commit", "suggest",
		"commit messages (/worktree commit)", "next-message predictions (/suggest)",
		"1 call", "2 calls", "avg 1,200 ms", "last 1,200 ms", "last 300 ms",
		"500 proc / 400 cached / 60 gen", "50 tok/s", "133 tok/s"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in block:\n%s", want, out)
		}
	}
	// Stable order: commit before suggest, every time.
	if strings.Index(out, "commit") > strings.Index(out, "suggest") {
		t.Errorf("rows must be sorted: %s", out)
	}

	var empty contextStats
	if got := sideCallBlock(&empty); got != "" {
		t.Errorf("no side calls means no section: %q", got)
	}
}

// /context shows the side-call section: the usage event is what carries it in.
func TestContext_ShowsSideCalls(t *testing.T) {
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	m.ctxStats.readSideCalls(map[string]any{"side_calls": map[string]any{
		"rephrase": map[string]any{"calls": 1.0, "latency_ms": 400.0, "last_ms": 400.0,
			"processed": 200.0, "cached": 100.0, "generated": 40.0, "avg_ms": 400.0, "tok_per_s": 100.0},
	}})
	last := m.usageText()
	for _, want := range []string{"side calls", "rephrase", "prompt rewrites (/rephrase)", "1 call"} {
		if !strings.Contains(last, want) {
			t.Errorf("/context missing %q:\n%s", want, last)
		}
	}
}

// An exec call line IS its command. `exec(command=go test ./...)` makes a
// reader parse a wrapper to reach the one thing on the line that matters.
func TestCallText_ExecReadsAsAShellCommand(t *testing.T) {
	got := callText("exec", map[string]any{"command": "go test ./..."}, 80)
	if got != "$ go test ./..." {
		t.Errorf("want a prompt line, got %q", got)
	}
	// Other args still show — they are not derivable from the command.
	got = callText("exec", map[string]any{"command": "sleep 60", "timeout": 120}, 80)
	if !strings.HasPrefix(got, "$ sleep 60") || !strings.Contains(got, "timeout=120") {
		t.Errorf("timeout must survive: %q", got)
	}
	// A multi-line script collapses; expanded, it stays verbatim.
	args := map[string]any{"command": "set -e\ngo build ./...\ngo test ./..."}
	if got := callText("exec", args, 80); strings.Contains(got, "\n") {
		t.Errorf("collapsed line must be one line: %q", got)
	}
	if full := stripANSI(callFull("exec", args)); !strings.Contains(full, "go build ./...\ngo test ./...") {
		t.Errorf("expanded must keep the script intact: %q", full)
	}
	// Every other tool keeps the generic form.
	if got := callText("node_read", map[string]any{"path": "a.go"}, 80); got != "node read  path=a.go" {
		t.Errorf("non-exec unchanged: %q", got)
	}
	// No command (a malformed call) falls back rather than showing a bare "$".
	if got := callText("exec", map[string]any{"timeout": 5}, 80); got != "exec  timeout=5" {
		t.Errorf("want the generic form: %q", got)
	}
}

// The surfacing section shows what proactive RAG appended AND what it has been
// re-sent as; absent until the engine reports a pass.
func TestSurfacingBlock_Renders(t *testing.T) {
	var s contextStats
	if got := surfacingBlock(&s); got != "" {
		t.Errorf("no surfacing yet means no section: %q", got)
	}
	s.readSurfacing(map[string]any{"surfacing": map[string]any{
		"passes": 4.0, "avg_ms": 120.0, "last_ms": 90.0, "found": 7.0, "surfaced": 3.0,
		"entries": 2.0, "bytes": 640.0, "tokens": 160.0,
		"in_history_entries": 1.0, "in_history": 80.0, "carried": 1200.0, "rounds": 11.0,
	}})
	out := surfacingBlock(&s)
	for _, want := range []string{"surfacing", "avg 120 ms", "last 90 ms", "3 of 7 found",
		"2 entries · 640 bytes · ~160 tok", "1 entry · ~80 tok", "re-sent every round",
		"~1,200 tok", "11 rounds"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in block:\n%s", want, out)
		}
	}
	// A usage event without the field keeps the last snapshot.
	s.readSurfacing(map[string]any{"total": 10})
	if surfacingBlock(&s) != out {
		t.Error("an event without surfacing must not clear the section")
	}
}

// The docs line in the conversation carries the entry's size when the engine
// sends it.
func TestDocsBlock_ShowsTokens(t *testing.T) {
	d := docsFromEvent(evMsg{"found": 3.0, "surfaced": 2.0, "tokens": 57.0})
	if got := d.render(false); !strings.Contains(got, "~57 tok") {
		t.Errorf("docs line should show the size: %q", got)
	}
	old := docsFromEvent(evMsg{"found": 3.0, "surfaced": 2.0})
	if got := old.render(false); strings.Contains(got, "tok") {
		t.Errorf("no size from an older engine means none shown: %q", got)
	}
}

// The cache section splits rounds by the build before them and names rewrite
// causes; absent until the engine reports a build.
func TestCacheBlock_Renders(t *testing.T) {
	var s contextStats
	if cacheBlock(&s) != "" {
		t.Error("no build yet means no section")
	}
	s.readCache(map[string]any{"cache": map[string]any{
		"rounds": 4.0, "hit_pct": 50.0, "cached": 300.0, "processed": 300.0,
		"classes": map[string]any{
			"first":        map[string]any{"rounds": 1.0, "hit_pct": 0.0, "processed": 100.0},
			"back_to_back": map[string]any{"rounds": 2.0, "hit_pct": 90.5, "processed": 20.0},
			"rewrite":      map[string]any{"rounds": 1.0, "hit_pct": 4.0, "processed": 180.0},
		},
		"builds": 5.0, "append_only": 3.0, "rewrites_fold": 1.0, "rewrites_tools": 1.0,
		"rewrites_other": 0.0, "resent_chars": 9000.0, "last_kept_chars": 120.0, "last_chars": 4000.0,
	}})
	out := cacheBlock(&s)
	for _, want := range []string{"cache", "4 · 50% hit", "300 cached / 300 processed",
		"first", "append <1s", "2 · 90% hit", "rewrite", "1 · 4% hit",
		"5 · 3 append-only", "fold 1 · rehead 0 · recap 0 · tools 1 · other 0", "9,000 chars re-sent", "kept 120 of 4,000 chars"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "append, gap") {
		t.Error("a class with no rounds gets no row")
	}
}

// The sent history and an unsent draft are this user's, kept by dund: a send
// saves them, a ui_state from another of the user's clients fills them in —
// but never over what is being typed.
func TestTUI_UIStateRoundTrip(t *testing.T) {
	rec := &echoWC{}
	m := newTUIModel(&dunProc{stdin: rec}, "/ws")
	m = resized(m, 80, 24)
	m = m.feed(evMsg{"type": "ready", "tools": []any{"eval"}})
	m = m.feed(evMsg{"type": "ui_state", "state": map[string]any{
		"history": []any{"first", "second"}, "draft": "half typed"}})
	if len(m.history) != 2 || m.history[1] != "second" || m.input.Value() != "half typed" {
		t.Fatalf("applied: history=%v draft=%q", m.history, m.input.Value())
	}
	m.input.SetValue("my own words")
	m = m.feed(evMsg{"type": "ui_state", "state": map[string]any{"draft": "theirs"}})
	if m.input.Value() != "my own words" {
		t.Fatalf("a pushed draft overwrote typing: %q", m.input.Value())
	}
	rec.buf.Reset()
	m.input.Reset()
	m = typeStr(m, "third")
	nm, _ := m.Update(kEnter)
	m = nm.(tuiModel)
	if !strings.Contains(rec.buf.String(), `"type":"ui_put"`) || !strings.Contains(rec.buf.String(), `"third"`) {
		t.Fatalf("send did not save the history: %s", rec.buf.String())
	}
}

// The model's recommendation is marked and preselected, so enter takes it.
func TestTUI_AskPreselectsTheRecommendation(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &echoWC{}}, "/ws")
	m = resized(m, 80, 24)
	m = m.feed(evMsg{"type": "ask", "question": "Which?", "options": []any{"A", "B", "C"}, "recommended": "B"})
	if m.askSel != 1 {
		t.Fatalf("askSel = %d, want the recommended row", m.askSel)
	}
	if !strings.Contains(m.askPanel(), "(recommended)") {
		t.Errorf("not marked:\n%s", m.askPanel())
	}
	m = key(m, kEnter)
	if !strings.Contains(convoText(m), "B") || m.asking {
		t.Errorf("enter should answer with the recommendation: %s", convoText(m))
	}
}

// A paste of styled text keeps its text and loses what would draw on the
// terminal instead: escapes, carriage returns, control characters.
func TestCleanInput(t *testing.T) {
	cases := map[string]string{
		"\x1b[1;31mred\x1b[0m text":               "red text",
		"line1\r\nline2\rline3":                   "line1\nline2\nline3",
		"\x1b]8;;http://x\x07link\x1b]8;;\x07 ok": "link ok",
		"tab\tkept\x00\x07\x7fgone":               "tab\tkeptgone",
		"\ufeffbom\u200bzw":                       "bomzw",
		"日本語 😀":                                   "日本語 😀",
	}
	for in, want := range cases {
		if got := string(cleanInput([]rune(in))); got != want {
			t.Errorf("cleanInput(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPasteIsCleaned(t *testing.T) {
	v := newVtui(80, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"exec"}})
	v.m = key(v.m, tea.PasteMsg{Content: string([]rune("\x1b[32mgo\x1b[0m test\r\n./..."))})
	if got := v.m.input.Value(); got != "go test\n./..." {
		t.Errorf("input %q", got)
	}
}

// Opening or resuming a session and pressing keys does not ask for
// suggestions: only a turn that finished while this TUI watched does.
func TestSuggest_NotOnAResumedSessionBeforeATurn(t *testing.T) {
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.starting = false
	m.suggestMode = "auto"
	m.convo = []convoEntry{{userText: "q"}, {collapsed: "a reply"}} // resumed
	m = key(m, kUp)
	m.lastKeyAt = time.Now().Add(-2 * idleSuggestDelay)
	if _, _ = m.update(idleSuggestMsg{}); strings.Contains(buf.String(), "suggest") {
		t.Errorf("a resumed session asked for suggestions before any turn: %q", buf.String())
	}
}

// A server that came up in the background is not news in the conversation,
// splash or not (a resumed session has none); a failure still is.
func TestServerUpInTheBackgroundIsQuiet(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	n := len(m.convo)
	m = m.feed(evMsg{"type": "server", "background": true, "message": "raglit: running · 4 tools"})
	if len(m.convo) != n {
		t.Errorf("a background start was printed: %q", convoText(m))
	}
	m = m.feed(evMsg{"type": "server", "background": true, "message": "raglit did not start: exit 1"})
	if !strings.Contains(stripANSI(convoText(m)), "did not start") {
		t.Errorf("a background failure was not said: %q", convoText(m))
	}
}

// Open in the jobs table, a question takes the keys and is answered: the
// strip is one line again. It stayed a table, rows of the screen and all,
// because answering set the focus without folding it (USER 2026-10-28).
func TestActivity_FoldsWhenAQuestionTakesTheFocus(t *testing.T) {
	m := withActivity(t)
	m = key(m, kTab)
	m = key(m, kTab)
	if m.focus != focusActivity || len(strings.Split(m.activityView(), "\n")) < 3 {
		t.Fatalf("precondition: the table is open, focus=%d", m.focus)
	}
	m = m.feed(evMsg{"type": "ask", "question": "Which one?", "options": []any{"A", "B"}, "recommended": "A"})
	m = key(m, kEnter)
	if m.asking {
		t.Fatal("precondition: the question was answered")
	}
	if n := len(strings.Split(m.activityView(), "\n")); n != 1 || m.actLevel != actCollapsed {
		t.Fatalf("after the question the strip should be one line, got %d lines (level %d):\n%s", n, m.actLevel, m.activityView())
	}
}

// While a turn runs and its question is scrolled off, the top row is the
// question AND the request metrics, still one row the terminal's width
// (USER 2026-10-28: the question was "leaving the dun status header out of
// view").
func TestHeadView_QuestionKeepsTheMetrics(t *testing.T) {
	v := newVtui(110, 20)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	v.m = v.m.feed(reqEv(t, newReqFold(), reqDone))
	long := ""
	for i := 0; i < 60; i++ {
		long += fmt.Sprintf("line %d of the answer\n\n", i)
	}
	v.event(map[string]any{"type": "history", "items": []any{
		map[string]any{"kind": "user", "content": "why is the build slow on arm64"},
		map[string]any{"kind": "assistant", "content": long}}})
	v.m.busy = true
	v.setScrollPin(true)
	v.setYOffset(1 << 20) // following the bottom, the question long gone
	if v.m.overlayQuestion() == "" {
		t.Fatalf("no question to show; yOffset %d", v.m.vp.YOffset)
	}
	head := stripANSI(v.m.headView())
	if !strings.Contains(head, "› why is the build") || !strings.Contains(head, "ctx") {
		t.Errorf("top row: %q", head)
	}
	if w := lipgloss.Width(v.m.headView()); w > 110 || strings.Contains(v.m.headView(), "\n") {
		t.Errorf("top row is %d cells / wraps: %q", w, head)
	}
}
