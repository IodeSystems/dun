package tui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

func exitModel(t *testing.T) (tuiModel, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&out}}, "/ws")
	return resized(m, 120, 30), &out
}

// Nothing under way: /exit leaves and quits at once.
func TestExit_IdleLeaves(t *testing.T) {
	m, out := exitModel(t)
	if cmd := m.runSlash("/exit"); cmd == nil || !m.quitting || m.confirm.q != "" {
		t.Fatalf("/exit idle: quitting %v, question %q", m.quitting, m.confirm.q)
	}
	if !strings.Contains(out.String(), `"type":"leave"`) {
		t.Errorf("sent %q, want a leave", out.String())
	}
}

// Work under way: /exit asks; c (and enter) quits without a leave, s
// interrupts, kills the jobs and leaves; esc cancels.
func TestExit_AsksWithWork(t *testing.T) {
	work := func(t *testing.T) (tuiModel, *bytes.Buffer) {
		m, out := exitModel(t)
		m.busy = true
		m = m.feed(evMsg{"type": "jobs", "jobs": []any{map[string]any{"id": 3.0, "command": "go test", "state": "running"}}})
		m = m.feed(evMsg{"type": "plan", "total": 2.0, "done": 1.0, "rows": []any{
			map[string]any{"id": "1", "title": "a", "status": "done"},
			map[string]any{"id": "2", "title": "b", "status": "todo"}}})
		if cmd := m.runSlash("/close"); cmd != nil || m.quitting {
			t.Fatal("/close quit without asking")
		}
		want := "/exit: a turn running, 1 background job running, 1 open plan step" + exitQuestion
		if m.confirm.q != want {
			t.Fatalf("question %q, want %q", m.confirm.q, want)
		}
		out.Reset()
		return m, out
	}
	for _, k := range []string{"c", "enter"} {
		m, out := work(t)
		var km = runesKey([]rune(k))
		if k == "enter" {
			km = kEnter
		}
		nm, cmd := m.updateConfirm(km)
		if !nm.(tuiModel).quitting || cmd == nil {
			t.Errorf("%s: did not quit", k)
		}
		if out.Len() != 0 {
			t.Errorf("%s: sent %q, want nothing (the session runs on)", k, out.String())
		}
	}

	m, out := work(t)
	nm, cmd := m.updateConfirm(runesKey([]rune("s")))
	if !nm.(tuiModel).quitting || cmd == nil {
		t.Error("s: did not quit")
	}
	got := out.String()
	for _, want := range []string{`"type":"interrupt"`, `"action":"jobs kill all"`, `"type":"leave"`} {
		if !strings.Contains(got, want) {
			t.Errorf("s sent %q, lacks %s", got, want)
		}
	}
	if strings.Index(got, `"type":"leave"`) < strings.Index(got, `"jobs kill all"`) {
		t.Errorf("leave before the kill: %q", got)
	}

	m, out = work(t)
	nm, _ = m.updateConfirm(kEsc)
	if nm.(tuiModel).quitting || out.Len() != 0 {
		t.Errorf("esc: quitting %v, sent %q", nm.(tuiModel).quitting, out.String())
	}
}

// A plan with every step closed is not work under way.
func TestExit_ClosedPlanIsIdle(t *testing.T) {
	m, _ := exitModel(t)
	m = m.feed(evMsg{"type": "plan", "total": 1.0, "done": 1.0, "rows": []any{
		map[string]any{"id": "1", "title": "a", "status": "done"},
		map[string]any{"id": "2", "title": "b", "status": "dropped"}}})
	if m.runSlash("/exit"); !m.quitting {
		t.Errorf("asked about %q", m.confirm.q)
	}
}

// The ask node is not an open plan step for /exit (Carl 2026-12-09).
func TestPlanOpenSteps_SkipsAskNode(t *testing.T) {
	ev := evMsg{"rows": []any{
		map[string]any{"status": "doing", "details": "fix it\n\n" + proto.AskTag},
		map[string]any{"status": "todo"},
	}}
	if n := planOpenSteps(ev); n != 1 {
		t.Errorf("planOpenSteps = %d, want 1", n)
	}
}
