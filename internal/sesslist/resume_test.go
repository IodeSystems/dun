package sesslist

import (
	"testing"
	"time"
)

// ResumeText: one line per session, this one marked, the columns aligned,
// and how many more there are.
func TestResumeText(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	rows := []Row{
		{ID: "20261209-a", Status: "running", State: "busy", LastActive: now.Add(-time.Minute), Last: "fix the\nbuild"},
		{ID: "20261201-b", Status: "saved", LastActive: now.Add(-50 * time.Hour)},
	}
	got := ResumeText(rows, 5, "20261209-a", now)
	want := "session      status   active    last request\n" +
		"20261209-a•  busy     1m ago    fix the build\n" +
		"20261201-b   saved    2d ago    -\n" +
		"…3 more: `dun sessions -n 0` lists them"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := ResumeText(nil, 0, "x", now); got != "no saved sessions in this workspace yet" {
		t.Errorf("none: %q", got)
	}
}
