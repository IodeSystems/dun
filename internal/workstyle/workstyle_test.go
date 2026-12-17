package workstyle

import "testing"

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
