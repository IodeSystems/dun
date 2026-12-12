package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// thinkfold_test.go: a thought is one line (thinking.go), and ctrl+t shows all
// of it.

// ctrlT is the thinking toggle as the terminal sends it: the chord ctrl+x t
// (ctrl+t is the shell's transpose since USER 2026-11-04).
func ctrlT(m tuiModel) tuiModel {
	m = key(m, tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	return key(m, tea.KeyPressMsg{Code: 't', Text: "t"})
}

func (v *vtui) tick() {
	nm, _ := v.m.Update(renderTickMsg{})
	v.m = nm.(tuiModel)
}

func reason(v *vtui, text string) {
	v.event(map[string]any{"type": "reasoning", "text": text})
	v.tick()
}

// A live thought is one row, its heading swapped in place; finished, the
// summary, on the same row. ctrl+t shows the text and brings the line back.
func TestThinkFold_LiveFinishedAndToggle(t *testing.T) {
	for _, w := range []int{80, 30} {
		t.Run(fmt.Sprintf("w%d", w), func(t *testing.T) {
			v := newVtui(w, 24)
			v.event(map[string]any{"type": "ready", "tools": []any{"exec"}})
			v.send("go")
			reason(v, "# Thinking: read config\nthe body of step one\n")
			i := thinkIdx(v.m)
			if i < 0 {
				t.Fatalf("no thought block:\n%s", v.view())
			}
			scr := v.view()
			if !strings.Contains(scr, "✻ read config") || !strings.Contains(scr, "…") || strings.Contains(scr, "body of step one") {
				t.Fatalf("live, folded:\n%s", scr)
			}
			h := v.m.frame.blockH[i]
			if h != 1 {
				t.Errorf("a folded thought is %d rows, want 1", h)
			}
			reason(v, "# Thinking: find the bug\nstep two body\n")
			scr = v.view()
			if strings.Contains(scr, "read config") || !strings.Contains(scr, "✻ find the") {
				t.Errorf("the heading should swap in place:\n%s", scr)
			}
			if v.m.frame.blockH[i] != 1 {
				t.Errorf("height changed while streaming: %d", v.m.frame.blockH[i])
			}
			reason(v, "# Summary: found it\n")
			v.event(map[string]any{"type": "token", "text": "reply"})
			v.tick()
			scr = v.view()
			if !strings.Contains(scr, "✻ found it") || strings.Contains(scr, "find the bug") || strings.Contains(scr, "…)") {
				t.Errorf("finished, folded:\n%s", scr)
			}
			if v.m.frame.blockH[i] != 1 {
				t.Errorf("the end of the thought changed its height: %d", v.m.frame.blockH[i])
			}
			// The full text stays what search and the dump read.
			if c := stripANSI(v.m.convo[i].collapsed); !strings.Contains(c, "step two body") || !strings.Contains(c, "# Summary: found it") {
				t.Errorf("folded, the plain form lost the text: %q", c)
			}
			for _, row := range strings.Split(scr, "\n") {
				if n := len([]rune(stripANSI(row))); n > w {
					t.Errorf("row of %d columns on a %d-column screen: %q", n, w, row)
				}
			}

			v.m = ctrlT(v.m)
			scr = v.view()
			if !strings.Contains(scr, "step two body") || !strings.Contains(scr, "✻ found it · ") {
				t.Errorf("ctrl+t should show the thought whole:\n%s", scr)
			}
			v.m = ctrlT(v.m)
			scr = v.view()
			if strings.Contains(scr, "step two body") || !strings.Contains(scr, "✻ found it") {
				t.Errorf("ctrl+t again should fold it:\n%s", scr)
			}
		})
	}
}

// Thoughts on screen and in a tool run both follow the toggle, and the row
// the view had at its top stays there.
func TestThinkFold_ToggleCoversRunsAndKeepsTheView(t *testing.T) {
	v := newVtui(30, 12)
	v.event(map[string]any{"type": "ready", "tools": []any{"exec"}})
	for q := 0; q < 3; q++ {
		v.send(fmt.Sprintf("question %d", q))
		reason(v, fmt.Sprintf("# Thinking: step %d\nbody line a of %d\nbody line b of %d\n# Summary: sum %d\n", q, q, q, q))
		call(v, "echo hi", "hi\n")
		v.event(map[string]any{"type": "token", "text": "answer"})
		v.event(map[string]any{"type": "done"})
	}
	v.tick()
	for i, e := range v.m.convo {
		if e.run != nil {
			for _, it := range e.run.items {
				if it.think != nil && it.think.full {
					t.Fatalf("run %d: a thought starts unfolded", i)
				}
			}
		}
	}
	// Scroll up a little, read the top row, flip.
	v.setScrollPin(false)
	for i, l := range v.m.vp.lines { // a message's row: the same before and after
		if strings.Contains(stripANSI(l), "question 1") {
			v.setYOffset(i)
			break
		}
	}
	top := strings.TrimRight(stripANSI(v.m.vp.lines[v.m.vp.YOffset]), " ")
	v.m = ctrlT(v.m)
	if !v.m.thinkFull {
		t.Fatal("ctrl+t did not unfold")
	}
	full := 0
	for _, e := range v.m.convo {
		if e.run != nil {
			for _, it := range e.run.items {
				if it.think != nil && it.think.full {
					full++
				}
			}
		}
		if e.think != nil && e.think.full {
			full++
		}
	}
	if full != 3 {
		t.Errorf("%d thoughts unfolded, want 3", full)
	}
	if got := strings.TrimRight(stripANSI(v.m.vp.lines[v.m.vp.YOffset]), " "); got != top {
		t.Errorf("the view's top row changed: %q → %q", top, got)
	}
	v.m = ctrlT(v.m)
	if v.m.thinkFull {
		t.Error("ctrl+t again did not fold")
	}
	// A thought that arrives while unfolded is born unfolded.
	v.m = ctrlT(v.m)
	v.send("again")
	reason(v, "# Thinking: new\nnew body\n")
	if i := thinkIdx(v.m); i < 0 || !v.m.convo[i].think.full {
		t.Error("a new thought should follow the toggle")
	}
}

// Enter on a selected thought opens the pager, folded or not, with the text.
func TestThinkFold_EnterOpensThePager(t *testing.T) {
	for _, full := range []bool{false, true} {
		v := newVtui(30, 24)
		v.m.thinkFull = full
		v.event(map[string]any{"type": "ready", "tools": []any{"exec"}})
		v.send("go")
		reason(v, "# Thinking: a\nthe whole body\n# Summary: b\n")
		v.event(map[string]any{"type": "token", "text": "reply"})
		i := thinkIdx(v.m)
		v.m.sel, v.m.focus = i, focusConvo
		v.m = key(v.m, kEnter)
		if !v.m.paging || !strings.Contains(v.view(), "the whole body") {
			t.Errorf("full=%v: enter should open the pager on the thought:\n%s", full, v.view())
		}
	}
}

// History comes back folded, a thought with no text still reads sensibly, and
// so does a thought that never used a heading.
func TestThinkFold_ReplayAndPlainText(t *testing.T) {
	v := newVtui(30, 24)
	v.event(map[string]any{"type": "history", "items": []any{
		map[string]any{"kind": "user", "content": "hi"},
		map[string]any{"kind": "reasoning", "content": "# Thinking: a\nbody text\n# Summary: the old answer\n"},
		map[string]any{"kind": "assistant", "content": "hello"},
		map[string]any{"kind": "user", "content": "again"},
		map[string]any{"kind": "reasoning", "content": "Plain musing about the thing.\nSecond line."},
		map[string]any{"kind": "assistant", "content": "ok"},
	}})
	scr := v.view()
	if !strings.Contains(scr, "✻ the old answer") || !strings.Contains(scr, "✻ Plain musing") || strings.Contains(scr, "body text") || strings.Contains(scr, "Second line") {
		t.Errorf("history should come back folded:\n%s", scr)
	}

	w := newVtui(30, 24)
	w.send("go")
	w.event(map[string]any{"type": "reasoning", "text": ""})
	w.tick()
	if scr := w.view(); !strings.Contains(scr, "✻ thinking") || strings.Contains(scr, "0 words") {
		t.Errorf("an empty live thought:\n%s", scr)
	}
	w.event(map[string]any{"type": "token", "text": "reply"})
	w.tick()
	if scr := w.view(); !strings.Contains(scr, "✻ thought") || strings.Contains(scr, "0 words") {
		t.Errorf("an empty finished thought:\n%s", scr)
	}
	w.m = ctrlT(w.m)
	_ = w.view() // unfolded, empty: draws without panicking
}

// A title takes the place of "thinking…" / "thought for" in the unfolded
// box's header; with none, the header says what it is as before.
func TestThinkHeader_Title(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name string
		t    thinkBlock
		want string
	}{
		{"live", thinkBlock{text: "**Checking the exec path**\nbody", live: true, start: now}, "✻ Checking the exec path · <1s… · 5 words"},
		{"done", thinkBlock{text: "**Checking the exec path**\nbody", start: now.Add(-12 * time.Second), end: now}, "✻ Checking the exec path · 12s · 5 words"},
		{"cut", thinkBlock{text: "**Checking**", cut: true, start: now.Add(-3 * time.Second), end: now}, "✻ Checking · ⏹ 3s · 1 words"},
		{"from history", thinkBlock{text: "**Checking**"}, "✻ Checking · 1 words"},
		{"no title, live", thinkBlock{text: "just text", live: true, start: now}, "✻ thinking… <1s · 2 words"},
		{"no title, done", thinkBlock{text: "just text", start: now.Add(-2 * time.Second), end: now}, "✻ thought for 2s · 2 words"},
	} {
		if got := thinkHeader(&c.t); got != c.want {
			t.Errorf("%s: thinkHeader = %q, want %q", c.name, got, c.want)
		}
	}
}

// The folded line is the title, live and finished, in place of the generic
// "thinking"; a reply's bold line is plain bold, with no title handling.
func TestThoughtLine_BoldTitle(t *testing.T) {
	now := time.Now()
	live := &thinkBlock{text: "**Read the config**\n\nbody\n\n**Find the bug**\nmore", live: true, start: now}
	if got := stripANSI(thoughtLine(live, 80)); !strings.HasPrefix(got, "✻ Find the bug  (") || !strings.Contains(got, "…,") {
		t.Errorf("live: %q", got)
	}
	live.live, live.end = false, now
	if got := stripANSI(thoughtLine(live, 80)); !strings.HasPrefix(got, "✻ Find the bug  (") || strings.Contains(got, "…") {
		t.Errorf("finished: %q", got)
	}
	if got := stripANSI(renderMarkdown(newMarkdown(60), "**Plan**\nthe reply")); strings.Contains(got, "*") || !strings.Contains(got, "Plan the reply") {
		t.Errorf("a reply's bold line should be plain bold: %q", got)
	}
}

// The unfolded body is Markdown: titles and emphasis lose their marks, code
// spans their backticks, a title is a paragraph of its own, and the prose is
// in the thought's colour, not the reply's.
func TestThinkBody_Markdown(t *testing.T) {
	initMarkdownStyle()
	for _, live := range []bool{true, false} {
		tb := &thinkBlock{text: "**Checking the exec path**\nthe `cd` comes *first*\n\n- one\n- two", live: live}
		out := thinkBody(tb, 60)
		plain := stripANSI(out)
		for _, gone := range []string{"**", "`", "*first*", "- one"} {
			if strings.Contains(plain, gone) {
				t.Errorf("live=%v: the body kept %q:\n%s", live, gone, plain)
			}
		}
		rows := strings.Split(plain, "\n")
		if strings.TrimSpace(rows[0]) != "Checking the exec path" || strings.TrimSpace(rows[1]) != "" {
			t.Errorf("live=%v: the title should be a row of its own, first:\n%s", live, plain)
		}
		if !strings.Contains(plain, "• one") || !strings.Contains(plain, "first") {
			t.Errorf("live=%v: body:\n%s", live, plain)
		}
		if fg := *thinkStyle().Document.Color; mdStyle != "notty" && !strings.Contains(out, ";5;"+fg+"m") {
			t.Errorf("live=%v: the prose is not in the thought's colour: %q", live, out)
		}
		for _, r := range rows {
			if n := len([]rune(r)); n > 60 {
				t.Errorf("row of %d columns at 60: %q", n, r)
			}
		}
		if again := thinkBody(tb, 60); again != out {
			t.Error("an unchanged thought rendered differently")
		}
	}
}
