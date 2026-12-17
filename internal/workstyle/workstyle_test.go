package workstyle

import (
	"strings"
	"testing"
)

// The names: the two profiles, default as vanilla (a meta's from before
// 2026-12-17), and nothing else: lean and legacy are gone.
func TestNamed(t *testing.T) {
	for in, want := range map[string]string{"vanilla": Vanilla, " Task-Driver ": TaskDriver, "default": Vanilla} {
		if got, err := Named(in); err != nil || got != want {
			t.Errorf("Named(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "lean", "legacy", "secure", "x"} {
		if _, err := Named(bad); err == nil {
			t.Errorf("Named(%q): want an error", bad)
		}
	}
}

// Vanilla adds nothing; task-driver adds its section, fixed text.
func TestSection(t *testing.T) {
	if Section(Vanilla) != "" || Section("default") != "" || Section("x") != "" {
		t.Error("vanilla adds nothing")
	}
	if s := Section(TaskDriver); s == "" || s != Section("task-driver") {
		t.Errorf("task-driver's section: %q", s)
	}
}

// The section fits the 2048 characters some clients keep of instructions,
// and names the nine principles and the mode verb.
func TestSectionSize(t *testing.T) {
	s := Section(TaskDriver)
	if n := len(s); n > 2048 {
		t.Errorf("task-driver's section is %d characters, over 2048", n)
	}
	for _, w := range []string{"dunctl mode", "probe", "plan that?", "smallest useful slice", "just do it", "Irreversible", "plan's owner", "working assumption", "retarget the watch"} {
		if !strings.Contains(s, w) {
			t.Errorf("the section lacks %q", w)
		}
	}
}

// Modes: task-driver's four, research first; vanilla none.
func TestModes(t *testing.T) {
	if Modes(Vanilla) != nil || DefaultMode(Vanilla) != "" {
		t.Error("vanilla has no modes")
	}
	var ids []string
	for _, m := range Modes(TaskDriver) {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "research,thesis,grilling,execute" || DefaultMode(TaskDriver) != "research" {
		t.Errorf("task-driver's modes: %v", ids)
	}
	if m, err := ModeNamed(TaskDriver, " Execute "); err != nil || m != "execute" {
		t.Errorf("ModeNamed: %q %v", m, err)
	}
	if _, err := ModeNamed(TaskDriver, "code"); err == nil {
		t.Error("an unknown mode is an error")
	}
	if _, err := ModeNamed(Vanilla, "research"); err == nil || !strings.Contains(err.Error(), "no modes") {
		t.Errorf("vanilla: %v", err)
	}
}
