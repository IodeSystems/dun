package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/harness"
)

// sessionFile writes session lines to a temporary session file.
func sessionFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "20261217-000000.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// historyEvent is the `history` event a resumed session replays as, from the
// items the harness read out of the session file.
func historyEvent(t *testing.T, items []harness.HistoryItem) evMsg {
	t.Helper()
	b, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	var its []any
	if err := json.Unmarshal(b, &its); err != nil {
		t.Fatal(err)
	}
	return evMsg{"type": "history", "items": its}
}

// A model-only meta note in the session (the turn-end check) shows as a minor
// chip: one dim line saying a meta note occurred, never a transcript row, and
// it opens (enter) to the note's text. A session without one shows no chip.
func TestMetaNoteShowsAsAnExpandableChip(t *testing.T) {
	path := sessionFile(t,
		`{"ID":"u1","Kind":"user","Content":"do the thing","CreatedAt":1}`,
		`{"ID":"n1","Kind":"notification","Tag":"idle_check","Content":"the turn is idle: check the work, then stop or continue.","CreatedAt":2}`,
		`{"ID":"a1","Kind":"assistant","Content":"done","CreatedAt":3}`,
	)
	m := resized(newTUIModel(&dunProc{stdin: discardWC{}}, "/ws"), 100, 40)
	m = m.feed(historyEvent(t, harness.SessionHistory(path)))

	// The chip says a meta note occurred, and which kind; the note's text is
	// not in the transcript, and the chip is no notice row: it takes no
	// message's space.
	plain := stripANSI(convoText(m))
	if !strings.Contains(plain, "meta note") || !strings.Contains(plain, "idle check") {
		t.Fatalf("no chip:\n%s", plain)
	}
	if strings.Contains(plain, "the turn is idle") {
		t.Errorf("the chip shows the note before it is opened:\n%s", plain)
	}
	if strings.Contains(plain, "🔔") {
		t.Errorf("the meta note drew as a notice row:\n%s", plain)
	}
	at := -1
	for i, e := range m.convo {
		if strings.Contains(stripANSI(e.collapsed), "meta note") {
			if n := strings.Count(strings.TrimRight(stripANSI(e.collapsed), "\n"), "\n"); n != 0 {
				t.Errorf("the chip is %d lines, want 1", n+1)
			}
			at = i
			break
		}
	}
	if at < 0 {
		t.Fatal("no chip entry in the conversation")
	}

	// Open it: select the chip in the conversation and press enter.
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab}) // input → convo
	if m.focus != focusConvo {
		t.Fatalf("want the conversation, got %d", m.focus)
	}
	m.sel = at
	m = key(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.convo[at].state != viewExpanded {
		t.Fatalf("enter should open the chip, state %d", m.convo[at].state)
	}
	opened := stripANSI(convoText(m))
	if !strings.Contains(opened, "the turn is idle") || !strings.Contains(opened, "meta note") {
		t.Errorf("opening does not show the note:\n%s", opened)
	}

	// Absence: a session with no model-only note shows no chip.
	path2 := sessionFile(t,
		`{"ID":"u1","Kind":"user","Content":"do the thing","CreatedAt":1}`,
		`{"ID":"a1","Kind":"assistant","Content":"done","CreatedAt":3}`,
	)
	m2 := resized(newTUIModel(&dunProc{stdin: discardWC{}}, "/ws"), 100, 40)
	m2 = m2.feed(historyEvent(t, harness.SessionHistory(path2)))
	if plain := stripANSI(convoText(m2)); strings.Contains(plain, "meta note") {
		t.Errorf("a session with no meta note shows a chip:\n%s", plain)
	}
}
