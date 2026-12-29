package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func nudgesHome(t *testing.T, cfg string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	if cfg != "" {
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func runNudges(t *testing.T, env map[string]string, args ...string) string {
	t.Helper()
	var out, errw bytes.Buffer
	if code := nudgesCmd(args, func(k string) string { return env[k] }, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	return out.String()
}

// runNudgesArgs is runNudges for a run that may fail: stderr and the exit code.
func runNudgesArgs(t *testing.T, env map[string]string, args ...string) (string, int) {
	t.Helper()
	var out, errw bytes.Buffer
	code := nudgesCmd(args, func(k string) string { return env[k] }, &out, &errw)
	return errw.String(), code
}

func runNudgesCode(t *testing.T, env map[string]string) (string, int) {
	return runNudgesArgs(t, env)
}

// row is the table's line for nudge name, spaces collapsed.
func row(t *testing.T, table, name string) string {
	t.Helper()
	for _, l := range strings.Split(table, "\n") {
		if strings.HasPrefix(l, name+" ") {
			return regexp.MustCompile(`\s{2,}`).ReplaceAllString(strings.TrimSpace(l), " | ")
		}
	}
	t.Fatalf("no row %s in:\n%s", name, table)
	return ""
}

func TestNudgesCmd_Table(t *testing.T) {
	nudgesHome(t, `{"nudges":{"recap-large":{"chars":30000},"loop-guard":{"repeats":5},"bogus":{}}}`)
	out := runNudges(t, map[string]string{"DUN_LOOP_REPEATS": "4"})
	for name, want := range map[string]string{
		"recap-large":    "recap-large | on (default) | chars=30000 chars (file) | recap.go",
		"loop-guard":     "loop-guard | on (env) | repeats=4 calls (env), ask_after=2 calls | loopguard.go",
		"overflow-hint":  "overflow-hint | fixed | - | overflow.go",
		"memory-trigger": "memory-trigger | off (default) | - | memtrigger.go",
	} {
		if got := row(t, out, name); got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
	if !strings.Contains(out, "bogus: not a nudge dun has") {
		t.Errorf("unknown name not reported:\n%s", out)
	}
}

func TestNudgesCmd_AndJSON(t *testing.T) {
	nudgesHome(t, "")
	out := runNudges(t, nil, "--json")
	var rep nudgesReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if !rep.DefaultPreset || len(rep.Nudges) == 0 {
		t.Fatalf("%+v", rep)
	}
	for _, n := range rep.Nudges {
		switch n.Name {
		case "plan-advance":
			if !n.On || n.OnSource != "profile" {
				t.Errorf("%s: on=%v from %s, want on from profile", n.Name, n.On, n.OnSource)
			}
		case "plan-line", "recap-large":
			if !n.On || n.OnSource != "default" {
				t.Errorf("%s: the profile changes only its preset: %+v", n.Name, n)
			}
		}
	}
	// An unknown profile is refused: legacy and lean are gone (2026-12-17).
	for _, env := range []map[string]string{{"DUN_PROFILE": "legacy"}, {"DUN_PROFILE": "lean"}} {
		out, code := runNudgesCode(t, env)
		if code != 2 || !strings.Contains(out, "unknown profile") {
			t.Errorf("%v: code %d out %q", env, code, out)
		}
	}
	if out, code := runNudgesArgs(t, nil, "--lean"); code != 2 || !strings.Contains(out, "unknown argument") {
		t.Errorf("--lean: code %d out %q", code, out)
	}
	for _, env := range []map[string]string{nil, {"DUN_PROFILE": "task-driver"}} {
		if !strings.Contains(runNudges(t, env), "default preset: plan-advance=on") {
			t.Errorf("%v: every profile shows the preset", env)
		}
	}
}

// A config.json that names the knobs 6g deleted (agents.notice_chars,
// agents.heartbeat) loads: the rest of its agents entry is read, and the
// two are listed as unknown knobs, not refused.
func TestNudgesCmd_DeletedKnobLoads(t *testing.T) {
	nudgesHome(t, `{"nudges":{"agents":{"max":3,"notice_chars":6000,"heartbeat":10}}}`)
	var out, errw bytes.Buffer
	if code := nudgesCmd(nil, func(string) string { return "" }, &out, &errw); code != 0 {
		t.Fatalf("code %d: %s", code, errw.String())
	}
	if got := row(t, out.String(), "agents"); !strings.HasPrefix(got, "agents | limit | max=3 agents (file), discussions=4 chats, budget=0 tokens") {
		t.Errorf("agents row: %s", got)
	}
	all := out.String() + errw.String()
	for _, k := range []string{"unknown knob: notice_chars", "unknown knob: heartbeat"} {
		if !strings.Contains(all, k) {
			t.Errorf("no %q in:\n%s", k, all)
		}
	}
}

// dun nudges set|reset: one knob in config.json; the rest of the file kept;
// a limit's row reads "limit".
func TestNudgesCmd_SetReset(t *testing.T) {
	nudgesHome(t, `{"nudges":{"recap-large":{"chars":30000}}}`)
	if out := runNudges(t, nil, "set", "agents.max", "4"); !strings.Contains(out, "saved agents.max = 4") {
		t.Errorf("set: %s", out)
	}
	out := runNudges(t, nil)
	if got := row(t, out, "agents"); !strings.HasPrefix(got, "agents | limit | max=4 agents (file), discussions=4 chats, budget=0 tokens") {
		t.Errorf("agents row: %s", got)
	}
	if got := row(t, out, "recap-large"); !strings.Contains(got, "chars=30000 chars (file)") {
		t.Errorf("other nudge lost: %s", got)
	}
	if out := runNudges(t, nil, "set", "jobs.heartbeat", "10"); !strings.Contains(out, "saved jobs.heartbeat = 10") {
		t.Errorf("set heartbeat: %s", out)
	}
	runNudges(t, nil, "reset", "agents.max")
	b, _ := os.ReadFile(filepath.Join(os.Getenv("DUN_HOME"), "config.json"))
	if strings.Contains(string(b), `"agents"`) || !strings.Contains(string(b), "30000") {
		t.Errorf("after reset:\n%s", b)
	}
	for _, bad := range [][]string{{"set", "agents.bogus", "1"}, {"set", "agents.on", "false"}, {"set", "nope.max", "1"}, {"set", "jobs.max", "x"}, {"reset"},
		{"set", "jobs.heartbeat", "0"}, {"set", "jobs.heartbeat", "61"}} {
		var o, e bytes.Buffer
		if code := nudgesCmd(bad, func(string) string { return "" }, &o, &e); code == 0 {
			t.Errorf("%v taken: %s", bad, o.String())
		}
	}
}
