package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A line wrapped while the pane was narrow is wrapped again when it widens,
// also to a width it still does not fit.
func TestNotice_RewrapsWhenThePaneWidens(t *testing.T) {
	v := newVtui(48, 20)
	v.event(map[string]any{"type": "ready", "tools": []any{"eval"}})
	words := strings.TrimSpace(strings.Repeat("notice ", 30)) // 209 columns
	v.m.append(words)
	widest := func() int {
		n := 0
		for _, l := range strings.Split(v.view(), "\n") {
			if strings.Contains(l, "notice") {
				n = max(n, len(strings.TrimSpace(l)))
			}
		}
		return n
	}
	if w := widest(); w > 48 {
		t.Fatalf("setup: %d columns at 48", w)
	}
	nm, _ := v.m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	v.m = nm.(tuiModel)
	if w := widest(); w <= 48 {
		t.Errorf("widened to 120, the notice is still %d columns wide", w)
	}
}

// The open table is grouped by state (working, finished), recent first
// within a group, as of when it opened: what runs, then what ended last; it
// does not reorder while open, and a row that arrives meanwhile goes at the
// end. The strip stays in id order.
func TestActivity_RecentFirst(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	m.w = 120
	now := time.Now()
	m.jobs = []jobRow{
		{id: 1, state: "ok", started: now.Add(-2 * time.Hour).Unix(), ended: now.Add(-30 * time.Minute).Unix()},
		{id: 2, state: "ok", started: now.Add(-2 * time.Hour).Unix(), ended: now.Add(-time.Minute).Unix()},
		{id: 3, state: "running", started: now.Add(-time.Minute).Unix()},
	}
	keys := func() []actKey {
		var ks []actKey
		for _, r := range m.actRows() {
			ks = append(ks, r.key)
		}
		return ks
	}
	if got := keys(); got[0] != (actKey{id: 1}) {
		t.Errorf("collapsed: %v, want id order", got)
	}
	m.setFocus(focusActivity)
	want := []actKey{{id: 3}, {id: 2}, {id: 1}}
	if got := keys(); !slices.Equal(got, want) {
		t.Fatalf("open: %v, want %v", got, want)
	}
	if m.actSel != want[0] {
		t.Errorf("selected %v, want the most recent", m.actSel)
	}
	m.jobs = append(m.jobs, jobRow{id: 4, state: "running", started: now.Unix()})
	want = append(want, actKey{id: 4})
	if got := keys(); !slices.Equal(got, want) {
		t.Errorf("while open: %v, want %v", got, want)
	}
	m.setFocus(focusInput)
	m.setFocus(focusActivity)
	if got := keys(); got[len(got)-1] != (actKey{id: 1}) {
		t.Errorf("reopened: %v, want the oldest ended job last", got)
	}
}

// Every activity row is one screen row, whatever its detail holds: a
// many-line detail drew every line and pushed the input off the screen.
func TestActivity_MultiLineDetailIsOneRow(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	m.w, m.h = 100, 30
	task := strings.Repeat("a line of the task\n", 40)
	m.jobs = []jobRow{{id: 1, state: "running", command: task}, {id: 2, state: "ok", command: "make\ntest\n"}}
	if h := lipgloss.Height(m.activityView()); h != 1 {
		t.Errorf("the strip is %d rows", h)
	}
	m.setFocus(focusActivity)
	rows := m.actRows()
	if h := lipgloss.Height(m.activityView()); h != min(len(rows), actMaxRows)+1 {
		t.Errorf("open table is %d rows for %d items:\n%s", h, len(rows), m.activityView())
	}
	if !strings.Contains(ansi.Strip(m.activityView()), "a line of the task a line") {
		t.Errorf("the task's lines are not joined:\n%s", m.activityView())
	}
}

// The open table groups by state: what needs the person (a failed job),
// working, finished; recent first within a group.
func TestActivityTableGroupsByState(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	m.jobs = []jobRow{
		{id: 1, state: "ok", ended: ago(time.Minute).Unix()},
		{id: 2, state: "running"},
		{id: 3, state: "failed", ended: ago(5 * time.Second).Unix()},
		{id: 4, state: "ok", ended: ago(time.Second).Unix()},
	}
	order := m.takeActOrder()
	want := []actKey{{id: 3}, {id: 2}, {id: 4}, {id: 1}}
	if !slices.Equal(order, want) {
		t.Fatalf("order %+v, want %+v", order, want)
	}
}

// A failed job's strip says what happened in words and the keys that reach
// its log; a narrow strip cuts the command, never the state or the keys.
func TestActivityStripFailedJobSaysWhy(t *testing.T) {
	m := newTUIModel(&dunProc{stdin: &recWC{}}, "/ws")
	m.w = 100
	now := time.Now().Unix()
	m.jobs = []jobRow{
		{id: 2, state: "ok", command: "echo hi", started: now - 9, ended: now - 8},
		{id: 3, state: "failed", code: 2, command: "make test-pkg P=./internal/tui/...", started: now - 4, ended: now},
	}
	got := ansi.Strip(m.activityView())
	want := "▸ ✗ job 3 failed (exit 2) · shift+tab, enter: log · "
	if !strings.HasPrefix(got, want) {
		t.Fatalf("strip %q, want it to start %q", got, want)
	}
	if !strings.Contains(got, "⟩ make test") {
		t.Errorf("the command is the detail: %q", got)
	}
	m.focus = focusConvo
	if got := ansi.Strip(m.activityView()); !strings.Contains(got, "· tab, enter: log") {
		t.Errorf("from the conversation the key is tab: %q", got)
	}
	m.focus = focusInput
	m.w = 40
	got = ansi.Strip(m.activityView())
	if !strings.HasPrefix(got, "▸ ✗ job 3 failed (exit 2) · shift+tab") || lipgloss.Width(got) > m.w-1 {
		t.Errorf("narrow strip %q (%d cols): the state and keys must stay, within %d", got, lipgloss.Width(got), m.w-1)
	}
}

// Focusing the strip opens the table on the failed job, and the status line
// says what happened and the keys that act on it.
func TestActivityHintFailedJobKeys(t *testing.T) {
	v := newVtui(120, 24)
	v.event(map[string]any{"type": "ready", "tools": []any{"exec"}})
	now := float64(time.Now().Unix())
	v.event(map[string]any{"type": "jobs", "jobs": []any{
		map[string]any{"id": 3.0, "command": "go test ./...", "state": "running", "started": now - 120},
		map[string]any{"id": 4.0, "command": "make lint", "state": "failed", "code": 1.0, "started": now - 5, "ended": now - 4},
	}})
	v.m.setFocus(focusActivity)
	if r := v.m.actSelected(); r == nil || r.key != (actKey{id: 4}) {
		t.Fatalf("the table should open on the failed job, selected %+v", r)
	}
	if !strings.Contains(v.view(), "✗ job 4 failed (exit 1) · enter log · c clear done") {
		t.Errorf("the hint should name the failure and its keys:\n%s", v.view())
	}
	v.m.actMove(1) // the running job: the general keys again
	if !strings.Contains(v.view(), "x kill job") {
		t.Errorf("a running job's hint names x:\n%s", v.view())
	}
}
