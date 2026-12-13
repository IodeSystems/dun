package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/iodesystems/dun/proto"
)

// /sessions lists the live sessions with their clients, state, pending
// prompts and last event, flags SPINNING, counts the others, and refreshes.
func TestSessionsScreen(t *testing.T) {
	ago := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	calls := 0
	list := func() ([]proto.SessionSummary, error) {
		calls++
		return []proto.SessionSummary{
			{ID: "20261201-100000", Workspace: "/ws", Running: true, State: proto.SessionIdle, LastEvent: "turn_state", LastEventAt: ago(time.Minute),
				Clients: []proto.ClientState{{Kind: proto.ClientACP, Name: "IntelliJ IDEA", Pending: 2, PendingSince: ago(90 * time.Second)}}},
			{ID: "20261201-110000", Workspace: "/ws", Running: true, State: proto.SessionBusy, LastEvent: "token", LastEventAt: ago(0),
				Clients: []proto.ClientState{{Kind: proto.ClientTUI}}},
			{ID: "20261130-090000", Workspace: "/ws"}, // stopped: counted, not listed
		}, nil
	}
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	m = nm.(tuiModel)
	m.sessionsList = list
	cmd := sessionsSlash(&m, nil)
	if !strings.Contains(ansi.Strip(m.View().Content), "Asking dund") {
		t.Fatalf("opens before the reading:\n%s", ansi.Strip(m.View().Content))
	}
	nm, tick := m.Update(cmd())
	m = nm.(tuiModel)
	if tick == nil {
		t.Fatal("no refresh scheduled")
	}
	out := ansi.Strip(m.View().Content)
	for _, want := range []string{"/sessions", "2 live sessions", "1 spinning", "1 stopped", "acp IntelliJ IDEA", "2 (1m)", "turn_state 1m", "SPINNING", "busy", "tui"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen lacks %q:\n%s", want, out)
		}
	}
	// The busy row's age is measured at noteSessions' time.Now(), a few
	// microseconds after the fixture stamped it, so whole seconds can read
	// 0s or 1s depending on where a second boundary falls; anything else is
	// a real failure.
	if !strings.Contains(out, "token 0s") && !strings.Contains(out, "token 1s") {
		t.Errorf("screen lacks %q:\n%s", "token 0s|1s", out)
	}
	if strings.Contains(out, "20261130-090000") {
		t.Errorf("stopped session listed:\n%s", out)
	}
	if strings.Count(out, "SPINNING") != 1 {
		t.Errorf("want one SPINNING row:\n%s", out)
	}
	nm, read := m.Update(sessionsTickMsg{gen: m.sessionsGen})
	m = nm.(tuiModel)
	if read == nil {
		t.Fatal("tick did not read again")
	}
	read()
	if calls != 2 {
		t.Errorf("reads: %d", calls)
	}
	// Closed, a tick ends the chain.
	m.paging = false
	if _, c := m.noteSessionsTick(sessionsTickMsg{gen: m.sessionsGen}); c != nil {
		t.Error("tick after close read again")
	}
}

func TestSessionsSlashRegistered(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	if !m.commandNamed("sessions") {
		t.Fatal("/sessions not in the command list")
	}
}
