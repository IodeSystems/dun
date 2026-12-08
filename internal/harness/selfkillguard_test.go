package harness

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// recordingExec is an ExecBackend that records the command it was asked to
// run and returns a fixed result, so a test can tell "the command ran" from
// "it was refused before it ran".
type recordingExec struct {
	ran    string
	result ExecResult
}

func (r *recordingExec) Run(ctx context.Context, command string, w io.Writer) ExecResult {
	r.ran = command
	return r.result
}

// TestSelfKillGuardRefusesAncestorPattern is the composition test for the
// self-kill guard (selfkillguard.go, wired into the exec tool in exec.go):
// an exec command whose kill-by-pattern matches the cmdline of dun's own
// process or any of its ancestors is refused before it runs, with a short
// reason that names the matched process and suggests a safe alternative; a
// command whose pattern matches no ancestor runs normally.
func TestSelfKillGuardRefusesAncestorPattern(t *testing.T) {
	// The process tree the command would run in: an ancestor (a harbor-style
	// wrapper) whose cmdline carries the task text, and dun itself.
	saved := selfKillGuardCmdline
	selfKillGuardCmdline = func() []string {
		return []string{
			"/usr/bin/python\x00examples/harbor/dun_agent.py\x00convert_masks.py --run",
			"/usr/local/bin/dun\x00-p\x00convert the masks",
		}
	}
	t.Cleanup(func() { selfKillGuardCmdline = saved })

	be := &recordingExec{result: ExecResult{Output: "ran\n", Code: 0}}
	tool := withExec(nil, be, nil, nil, nil, nil, nil)
	run := func(command string) string {
		args, _ := json.Marshal(map[string]string{"command": command})
		out, _ := tool(context.Background(), *nudgeCall("c", "exec", string(args)))
		return out.Text
	}

	// 1. A pattern that matches an ancestor's cmdline is refused, before the
	//    command runs — the measured failure (pkill -f convert_masks killing
	//    the wrapper).
	got := run("pkill -f convert_masks 2>/dev/null; sleep 1")
	if be.ran != "" {
		t.Errorf("refused command ran: %q", be.ran)
	}
	if !strings.Contains(got, "refused") {
		t.Errorf("want a refusal, got %q", got)
	}
	// The reason names the matched process ...
	if !strings.Contains(got, "dun_agent.py") && !strings.Contains(got, "convert_masks") {
		t.Errorf("refusal does not name the matched process: %q", got)
	}
	// ... and says to kill by exact PID — not a narrower pattern: the
	// owner's rule is no pattern kills (i_1m8nb840a2z2kcf4j8r2ez, 2026-12-07).
	if !strings.Contains(got, "kill <pid>") || !strings.Contains(got, "exact PID") || strings.Contains(got, "narrower pattern") {
		t.Errorf("refusal does not suggest a safe alternative: %q", got)
	}

	// 2. The same guard covers pgrep -f, killall -r, and the
	//    kill $(pgrep -f …) composition.
	for _, command := range []string{
		"pgrep -f convert_masks",
		"killall -r convert_masks",
		"kill $(pgrep -f convert_masks)",
	} {
		be.ran = ""
		got := run(command)
		if be.ran != "" {
			t.Errorf("%q: refused command ran", command)
		}
		if !strings.Contains(got, "refused") {
			t.Errorf("%q: want a refusal, got %q", command, got)
		}
	}

	// 3. A pattern that matches no ancestor runs normally.
	be.ran = ""
	got = run("pkill -f zzz-not-in-the-tree")
	if be.ran == "" {
		t.Errorf("non-matching pkill was not run")
	}
	if strings.Contains(got, "refused") {
		t.Errorf("non-matching pattern was refused: %q", got)
	}

	// 4. A command with no kill-by-pattern tool at all runs normally — the
	// stub's fixed result is what comes back, unrefused.
	be.ran = ""
	got = run("echo ok")
	if be.ran == "" {
		t.Errorf("plain command was not run")
	}
	if got != "ran\n" {
		t.Errorf("plain command output %q", got)
	}
}

// TestSelfKillGuardShellForms: the pattern kills that got through the first
// guard (i_1m8nb840a2z2kcf4j8r2ez, 2026-12-07). It split the command on
// whitespace, so a quoted pattern kept its quotes and never matched; it
// looked for the token "-f" only, so -af, -fl and --full went by; it split
// on '|' inside quotes; and it matched the NUL-joined cmdline, where pkill
// -f matches with the NULs as spaces, so a pattern spanning two argv words
// never matched. Each of these, run for real, kills the wrapper.
func TestSelfKillGuardShellForms(t *testing.T) {
	saved := selfKillGuardCmdline
	selfKillGuardCmdline = func() []string {
		return []string{
			"/usr/bin/python\x00examples/harbor/dun_agent.py\x00convert_masks.py --run\x00",
			"/usr/local/bin/dun\x00-p\x00convert the masks\x00",
		}
	}
	t.Cleanup(func() { selfKillGuardCmdline = saved })

	for _, command := range []string{
		`pkill -f 'convert_masks'`,
		`pkill -f "convert_masks.py --run"`,
		`pkill -f "dun_agent.py convert_masks"`, // spans two argv words
		`pkill -f 'zzz|convert_masks'`,
		`pgrep -af convert_masks`,
		`pgrep -fl convert_masks | xargs kill`,
		`pkill -9 -ef convert_masks`,
		`pkill --full convert_masks`,
		`pkill -f -- convert_masks`,
		`pkill -fi CONVERT_MASKS`,
		`kill -9 $(pgrep -af convert_masks)`,
		"kill `pgrep -f convert_masks`",
		`pkill -f "python.*dun_agent"`,
		`killall --regexp 'dun$'`,
		`sleep 1 && pkill -f convert_masks`,
	} {
		_, _, reason, ok := selfKillGuard(command)
		if ok {
			t.Errorf("%s: not refused", command)
			continue
		}
		// The owner's rule: never a pattern kill; kill by exact PID.
		if !strings.Contains(reason, "exact PID") {
			t.Errorf("%s: refusal does not say to kill by exact PID: %q", command, reason)
		}
	}

	// Still allowed: patterns that match nothing in the tree, -x (the
	// pattern must match the WHOLE cmdline), an option's argument that is
	// not the pattern, and the words quoted where they are not a command.
	for _, command := range []string{
		`pkill -f 'zzz-not-in-the-tree'`,
		`pkill -x -f "convert_masks.py --run"`,
		`pgrep -u convert_masks -f zzz`,
		`echo "pkill -f convert_masks"`,
		`kill 12345`,
	} {
		if _, _, reason, ok := selfKillGuard(command); !ok {
			t.Errorf("%s: refused: %q", command, reason)
		}
	}
}
