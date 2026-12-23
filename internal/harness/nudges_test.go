package harness

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
)

func noEnv(string) string { return "" }

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func mustDef(t *testing.T, name string) NudgeDef {
	t.Helper()
	d, ok := nudgeDef(name)
	if !ok {
		t.Fatalf("no nudge %s", name)
	}
	return d
}

// The registry's names are unique, and each knob of a cue is named once.
func TestNudges_RegistryWellFormed(t *testing.T) {
	parallel(t)
	seen := map[string]bool{}
	for _, d := range Nudges {
		if d.Name == "" || seen[d.Name] {
			t.Fatalf("name %q empty or repeated", d.Name)
		}
		seen[d.Name] = true
		if d.Desc == "" || d.Trigger == "" || d.Where == "" {
			t.Fatalf("%s: desc, trigger and where are required", d.Name)
		}
		if d.Fixed && len(d.Knobs) > 0 {
			t.Fatalf("%s: a fixed notice has no knobs", d.Name)
		}
		knobs := map[string]bool{}
		for _, k := range d.Knobs {
			if knobs[k.Name] || k.Unit == "" {
				t.Fatalf("%s: knob %q repeated or without a unit", d.Name, k.Name)
			}
			knobs[k.Name] = true
		}
	}
	for n := range nudges {
		if d, ok := nudgeDef(n); !ok || d.Fixed {
			t.Fatalf("default preset names %s: not a cue in the registry", n)
		}
	}
}

// With nothing set, every value is the default, as before the registry.
func TestNudges_Defaults(t *testing.T) {
	parallel(t)
	rows, unknown := NudgeTable(NudgeInput{Getenv: noEnv, Cfg: &Config{}})
	if len(unknown) != 0 {
		t.Fatal(unknown)
	}
	for _, r := range rows {
		want := r.Name != NudgeMemoryTrig && r.Name != nudgePlanAdvance && r.Name != nudgeConduct && r.Name != nudgeSettle // off by default
		if r.On != want || (r.OnSource != NudgeSrcDefault && r.OnSource != NudgeSrcFixed && r.OnSource != NudgeSrcLimit) {
			t.Fatalf("%s: on=%v from %s", r.Name, r.On, r.OnSource)
		}
		for _, k := range r.Knobs {
			if k.Value != k.Default || k.Source != NudgeSrcDefault {
				t.Fatalf("%s.%s = %d from %s", r.Name, k.Name, k.Value, k.Source)
			}
		}
	}
}

// flag > env > file > default, for a knob and for on.
func TestNudges_Precedence(t *testing.T) {
	parallel(t)
	d := mustDef(t, nudgeSettle)
	file := map[string]dunconfig.NudgeSetting{nudgeSettle: {Knobs: map[string]int{"delay_ms": 40000}}}
	env := envOf(map[string]string{"DUN_SETTLE_DELAY": "50s"})
	def := int(defaultSettleDelay / time.Millisecond)

	cases := []struct {
		name string
		in   NudgeInput
		on   bool
		src  string
		val  int
	}{
		{"default (off, Carl 2026-12-18)", NudgeInput{Getenv: noEnv}, false, NudgeSrcDefault, def},
		{"file: a delay alone does not turn it on", NudgeInput{Getenv: noEnv, File: file}, false, NudgeSrcDefault, 40000},
		{"env over file", NudgeInput{Getenv: env, File: file}, true, NudgeSrcEnv, 50000},
		{"flag over env", NudgeInput{Getenv: env, File: file, Cfg: &Config{SettleDelay: time.Minute}}, true, NudgeSrcFlag, 60000},
		{"flag negative is off", NudgeInput{Getenv: env, File: file, Cfg: &Config{SettleDelay: -1}}, false, NudgeSrcFlag, 0},
		{"env 0 is off", NudgeInput{Getenv: envOf(map[string]string{"DUN_SETTLE_DELAY": "0"})}, false, NudgeSrcEnv, 0},
		{"bad env ignored", NudgeInput{Getenv: envOf(map[string]string{"DUN_SETTLE_DELAY": "x"}), File: file}, false, NudgeSrcDefault, 40000},
		{"file on", NudgeInput{Getenv: noEnv, File: map[string]dunconfig.NudgeSetting{nudgeSettle: {On: boolp(true)}}}, true, NudgeSrcFile, def},
		{"file 0 is off", NudgeInput{Getenv: noEnv, File: map[string]dunconfig.NudgeSetting{nudgeSettle: {Knobs: map[string]int{"delay_ms": 0}}}}, false, NudgeSrcFile, 0},
		{"file off", NudgeInput{Getenv: noEnv, File: map[string]dunconfig.NudgeSetting{nudgeSettle: {On: boolp(false)}}}, false, NudgeSrcFile, def},
		{"env on over file off", NudgeInput{Getenv: env, File: map[string]dunconfig.NudgeSetting{nudgeSettle: {On: boolp(false)}}}, true, NudgeSrcEnv, 50000},
	}
	for _, c := range cases {
		st := ResolveNudge(d, c.in)
		if st.On != c.on || st.OnSource != c.src || st.Knob("delay_ms") != c.val {
			t.Errorf("%s: on=%v from %s, delay_ms %d; want %v from %s, %d", c.name, st.On, st.OnSource, st.Knob("delay_ms"), c.on, c.src, c.val)
		}
	}
}

// An "on" env var (DUN_MEMORY_TRIGGERS=1) wins over the file both ways.
func TestNudges_OnEnv(t *testing.T) {
	parallel(t)
	d := mustDef(t, NudgeMemoryTrig)
	on := map[string]dunconfig.NudgeSetting{NudgeMemoryTrig: {On: boolp(true)}}
	if st := ResolveNudge(d, NudgeInput{Getenv: noEnv}); st.On {
		t.Fatal("memory triggers are off by default")
	}
	if st := ResolveNudge(d, NudgeInput{Getenv: noEnv, File: on}); !st.On || st.OnSource != NudgeSrcFile {
		t.Fatalf("file on: %+v", st)
	}
	if st := ResolveNudge(d, NudgeInput{Getenv: envOf(map[string]string{"DUN_MEMORY_TRIGGERS": "0"}), File: on}); st.On || st.OnSource != NudgeSrcEnv {
		t.Fatalf("env off over file on: %+v", st)
	}
	if st := ResolveNudge(d, NudgeInput{Getenv: envOf(map[string]string{"DUN_MEMORY_TRIGGERS": "1"})}); !st.On {
		t.Fatalf("env on: %+v", st)
	}
}

// plan-advance: on in the default preset only; DUN_PLAN_ADVANCE=0 turns it
// off over the preset.
func TestNudges_PlanAdvance(t *testing.T) {
	d := mustDef(t, nudgePlanAdvance)
	if st := ResolveNudge(d, NudgeInput{Getenv: noEnv}); st.On {
		t.Fatalf("off in the legacy profile: %+v", st)
	}
	if st := ResolveNudge(d, NudgeInput{Getenv: noEnv, DefaultPreset: true}); !st.On || st.OnSource != NudgeSrcProfile {
		t.Fatalf("on: %+v", st)
	}
	off := envOf(map[string]string{"DUN_PLAN_ADVANCE": "0"})
	if st := ResolveNudge(d, NudgeInput{Getenv: off, DefaultPreset: true}); st.On || st.OnSource != NudgeSrcEnv {
		t.Fatalf("DUN_PLAN_ADVANCE=0: %+v", st)
	}
	if st := ResolveNudge(d, NudgeInput{Getenv: envOf(map[string]string{"DUN_PLAN_ADVANCE": "1"}), DefaultPreset: true}); !st.On {
		t.Fatalf("DUN_PLAN_ADVANCE=1: %+v", st)
	}
}

// What the file says and dun does not use is named, not dropped silently.
func TestNudges_Warnings(t *testing.T) {
	parallel(t)
	file := map[string]dunconfig.NudgeSetting{
		"overflow-hint": {On: boolp(false)},
		nudgeRecapLarge: {Knobs: map[string]int{"char": 1}, Bad: []string{"chars"}},
		"no-such-nudge": {},
	}
	rows, unknown := NudgeTable(NudgeInput{Getenv: noEnv, File: file})
	if !slices.Equal(unknown, []string{"no-such-nudge"}) {
		t.Fatal(unknown)
	}
	for _, r := range rows {
		switch r.Name {
		case "overflow-hint":
			if !r.On || len(r.Warnings) != 1 {
				t.Fatalf("a fixed notice stays on and warns: %+v", r)
			}
		case nudgeRecapLarge:
			if !slices.Equal(r.Warnings, []string{"not read: chars", "unknown knob: char"}) || r.Knob("chars") != largeResultChars {
				t.Fatalf("%+v", r)
			}
		}
	}
}

// docs/nudges.md's table names every nudge in the registry.
func TestNudges_DocListsEvery(t *testing.T) {
	parallel(t)
	b, err := os.ReadFile("../../docs/nudges.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range Nudges {
		if !strings.Contains(string(b), "| `"+d.Name+"` |") {
			t.Errorf("docs/nudges.md has no row for %s", d.Name)
		}
	}
}
