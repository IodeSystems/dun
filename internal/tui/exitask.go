package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// /exit and /close (Carl 2026-12-09, refining USER 2026-10-27): with work
// under way — a turn, a busy sub-agent, a running job, open steps in the
// session's plan — it asks first, on the status line as the other one-key
// questions (jobkill.go): s stops the work and closes (the turn is
// interrupted, the jobs killed, then leave); c closes and leaves it running
// (no leave: as ctrl+c's quit). c, the primary, is on the right; enter
// takes it too. Nothing under way: leave, then quit, as before. leave stops
// the engine unless the session persists or another client is attached.

// exitQuestion is the question's text after "/exit: <what is under way>".
const exitQuestion = " — s stop the work and close · c close, leave it running · esc cancel"

// exit is /exit and /close.
func (m *tuiModel) exit() tea.Cmd {
	w := m.activeWork()
	if w == "" {
		return m.leaveAndQuit()
	}
	keep := func(m *tuiModel) { m.quitting = true }
	m.askChoice("/exit: "+w+exitQuestion,
		map[string]func(*tuiModel){"s": (*tuiModel).stopWorkAndQuit, "c": keep, "enter": keep})
	return nil
}

// leaveAndQuit tells dund this client is leaving, then quits.
func (m *tuiModel) leaveAndQuit() tea.Cmd {
	m.proc.leave()
	m.quitting = true
	return tea.Quit
}

// stopWorkAndQuit interrupts the turn and kills the jobs, then leaves; the
// caller quits (updateConfirm, on quitting).
func (m *tuiModel) stopWorkAndQuit() {
	if m.turnRunning() {
		m.proc.interrupt()
	}
	if m.runningJobs() > 0 {
		m.proc.controlCmd("slash", "jobs kill all")
	}
	m.proc.leave()
	m.quitting = true
}

// activeWork says what is under way, "" for nothing.
func (m tuiModel) activeWork() string {
	var parts []string
	if m.turnRunning() {
		parts = append(parts, "a turn running")
	}
	agents := 0
	for _, a := range m.agents {
		if proto.AgentBusy(a.state) {
			agents++
		}
	}
	if agents > 0 {
		parts = append(parts, textfmt.Plural(agents, "sub-agent")+" working")
	}
	if n := m.runningJobs(); n > 0 {
		parts = append(parts, textfmt.Plural(n, "background job")+" running")
	}
	if m.planOpen > 0 {
		parts = append(parts, textfmt.Plural(m.planOpen, "open plan step"))
	}
	return strings.Join(parts, ", ")
}

// runningJobs counts the jobs still running.
func (m tuiModel) runningJobs() int {
	n := 0
	for _, j := range m.jobs {
		if j.state == "running" {
			n++
		}
	}
	return n
}

// planOpenSteps counts a plan event's open rows: todo, doing, blocked.
func planOpenSteps(ev evMsg) int {
	rows, _ := ev["rows"].([]any)
	n := 0
	for _, x := range rows {
		o, _ := x.(map[string]any)
		if proto.IsAskNode(str(o["details"])) {
			continue // the current ask: bookkeeping, not a step
		}
		switch str(o["status"]) {
		case "todo", "doing", "blocked":
			n++
		}
	}
	return n
}
