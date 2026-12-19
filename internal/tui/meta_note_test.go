package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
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

// metaChipAt finds the meta-note chip in the conversation and checks what a
// chip must be, wherever it came from: one line saying a meta note occurred
// and which kind, the note's text (hidden) not in the transcript until it is
// opened, and no notice row — it takes no message's space. It returns the
// chip's place in the conversation.
func metaChipAt(t *testing.T, m tuiModel, hidden string) int {
	t.Helper()
	plain := stripANSI(convoText(m))
	if !strings.Contains(plain, "meta note") || !strings.Contains(plain, "idle check") {
		t.Fatalf("no chip:\n%s", plain)
	}
	if strings.Contains(plain, hidden) {
		t.Errorf("the chip shows the note before it is opened:\n%s", plain)
	}
	if strings.Contains(plain, "🔔") {
		t.Errorf("the meta note drew as a notice row:\n%s", plain)
	}
	for i, e := range m.convo {
		if strings.Contains(stripANSI(e.collapsed), "meta note") {
			if n := strings.Count(strings.TrimRight(stripANSI(e.collapsed), "\n"), "\n"); n != 0 {
				t.Errorf("the chip is %d lines, want 1", n+1)
			}
			return i
		}
	}
	t.Fatal("no chip entry in the conversation")
	return -1
}

// openMetaChip selects the chip and presses enter, and checks it opened to
// the note's text.
func openMetaChip(t *testing.T, m tuiModel, at int, want string) tuiModel {
	t.Helper()
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab}) // input → convo
	if m.focus != focusConvo {
		t.Fatalf("want the conversation, got %d", m.focus)
	}
	m.sel = at
	m = key(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.convo[at].state != viewExpanded {
		t.Fatalf("enter should open the chip, state %d", m.convo[at].state)
	}
	if opened := stripANSI(convoText(m)); !strings.Contains(opened, want) || !strings.Contains(opened, "meta note") {
		t.Errorf("opening does not show the note:\n%s", opened)
	}
	return m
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

	at := metaChipAt(t, m, "the turn is idle")
	openMetaChip(t, m, at, "the turn is idle")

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

// metaNoteEvent is the live event cmd/dun emits for a model-only note: a
// proto.Notification carrying the tag, marshalled as the engine marshals it
// to the wire.
func metaNoteEvent(t *testing.T, tag, text string) evMsg {
	t.Helper()
	b, err := json.Marshal(proto.NewEvent(&proto.Notification{Kind: "meta", Tag: tag, Text: text}))
	if err != nil {
		t.Fatal(err)
	}
	var ev map[string]any
	if err := json.Unmarshal(b, &ev); err != nil {
		t.Fatal(err)
	}
	return evMsg(ev)
}

// A model-only meta note, live: the harness reports it while the session is
// open (its cfg hook, as the proto.Notification cmd/dun emits), and the TUI
// draws it as the chip the replay draws — one dim line, opened by enter to
// the note's text — not as a notice or a transcript row. A plain
// notification is not a meta note.
func TestMetaNoteShowsLiveAsANoteChip(t *testing.T) {
	m := resized(newTUIModel(&dunProc{stdin: discardWC{}}, "/ws"), 100, 40)
	m = m.feed(metaNoteEvent(t, "idle_check", "the turn is idle: check the work, then stop or continue."))

	// What the replay test does not: this note arrived as a live event, and
	// it draws the same chip, opened the same way.
	at := metaChipAt(t, m, "the turn is idle")
	openMetaChip(t, m, at, "the turn is idle")

	// Absence: a plain notification is a notice, never a meta chip.
	m2 := resized(newTUIModel(&dunProc{stdin: discardWC{}}, "/ws"), 100, 40)
	m2 = m2.feed(evMsg{"type": "notification", "text": "the job finished"})
	if plain := stripANSI(convoText(m2)); strings.Contains(plain, "meta note") {
		t.Errorf("a plain notification drew a meta chip:\n%s", plain)
	}
}
