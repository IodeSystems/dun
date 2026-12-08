package harness

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"runtime"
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
	fakeAncestors(t,
		guardProc{name: "python", cmdline: "/usr/bin/python\x00examples/harbor/dun_agent.py\x00convert_masks.py --run"},
		guardProc{name: "dun", cmdline: "/usr/local/bin/dun\x00-p\x00convert the masks"},
	)

	be := &recordingExec{result: ExecResult{Output: "ran\n", Code: 0}}
	tool := withExec(nil, be, nil, nil, nil, nil, nil, 0)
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
	// ... and how to find that PID: $! after starting a background
	// process, or dun's own job list (Carl, 2026-12-07).
	if !strings.Contains(got, "$!") || !strings.Contains(got, "dunctl bash ls") {
		t.Errorf("refusal does not say how to find the PID: %q", got)
	}

	// 2. The same guard covers killall -r, and pgrep -f when its pids
	//    reach kill: the kill $(pgrep -f …) composition.
	for _, command := range []string{
		"pid=$(pgrep -f convert_masks); kill $pid",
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
	fakeAncestors(t,
		guardProc{name: "python", cmdline: "/usr/bin/python\x00examples/harbor/dun_agent.py\x00convert_masks.py --run\x00"},
		guardProc{name: "dun", cmdline: "/usr/local/bin/dun\x00-p\x00convert the masks\x00"},
	)

	for _, command := range []string{
		`pkill -f 'convert_masks'`,
		`pkill -f "convert_masks.py --run"`,
		`pkill -f "dun_agent.py convert_masks"`, // spans two argv words
		`pkill -f 'zzz|convert_masks'`,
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
		// A pgrep that only lists kills nothing (Carl, 2026-12-07).
		`pgrep -af convert_masks`,
		`pgrep -f convert_masks >/dev/null && echo up`,
		`kill 12345`,
	} {
		if _, _, reason, ok := selfKillGuard(command); !ok {
			t.Errorf("%s: refused: %q", command, reason)
		}
	}
}

// fakeAncestors stands in for the process table: the guard sees these as
// dun's process and its ancestors, nearest first. No real process is read
// and no kill ever runs.
func fakeAncestors(t *testing.T, procs ...guardProc) {
	t.Helper()
	saved := selfKillGuardProcs
	selfKillGuardProcs = func() []guardProc { return procs }
	t.Cleanup(func() { selfKillGuardProcs = saved })
}

// TestSelfKillGuardWalk: the ancestor walk follows ppid to init. It used
// to stop when a parent's pid was below its child's — the usual order — so
// in production it saw dun and pid 1 and never the wrapper between them
// (found 2026-12-07, i_1m8nb840a2z2kcf4j8r2ez). The table is made up: the
// walk reads guardProcEntry, not the system.
func TestSelfKillGuardWalk(t *testing.T) {
	type ent struct {
		ppid          int
		name, cmdline string
	}
	table := map[int]ent{
		900:  {ppid: 400, name: "dun", cmdline: "dun\x00-p\x00x\x00"},
		400:  {ppid: 7000, name: "python", cmdline: "python\x00wrapper.py\x00"}, // a parent with a HIGHER pid (pid reuse)
		7000: {ppid: 12, name: "bash", cmdline: "bash\x00"},
		12:   {ppid: 1, name: "sshd", cmdline: ""}, // argv unreadable (another user's)
		1:    {ppid: 0, name: "systemd", cmdline: "/sbin/init\x00"},
	}
	saved := guardProcEntry
	guardProcEntry = func(pid int) (int, string, string, bool) {
		e, ok := table[pid]
		return e.ppid, e.name, e.cmdline, ok
	}
	t.Cleanup(func() { guardProcEntry = saved })

	var names []string
	for _, p := range ancestorProcs(900) {
		names = append(names, p.name)
	}
	if got, want := strings.Join(names, " "), "dun python bash sshd systemd"; got != want {
		t.Errorf("walk = %q, want %q", got, want)
	}

	// A loop in a (corrupt or racing) table ends at the depth bound.
	table[12] = ent{ppid: 7000, name: "sshd"}
	if n := len(ancestorProcs(900)); n != maxGuardDepth {
		t.Errorf("looping walk read %d entries, want the bound %d", n, maxGuardDepth)
	}
}

// TestSelfKillGuardWalkReal reads the real process table, read-only: the
// test binary's parent (go test, or the shell) must be among the
// ancestors, with its name.
func TestSelfKillGuardWalkReal(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the guard reads the process table on Linux and macOS")
	}
	_, pname, _, ok := procEntry(os.Getppid())
	if !ok || pname == "" {
		t.Fatalf("cannot read the parent %d", os.Getppid())
	}
	procs := ancestorProcs(os.Getpid())
	if len(procs) < 3 { // this binary, its parent, init at least
		t.Fatalf("walk saw %d processes: %+v", len(procs), procs)
	}
	if procs[1].name != pname {
		t.Errorf("second entry %q, want the parent %q", procs[1].name, pname)
	}
}

// TestSelfKillGuardByName: a kill by NAME (pkill/pgrep without -f,
// killall) matches the process name, not the cmdline, and was not guarded
// at all (Carl, 2026-12-07; i_1m8nb840a2z2kcf4j8r2ez). `killall dun`, or a
// `pkill bash` with a bash above dun, ends the session as surely as a
// pattern on the cmdline does.
func TestSelfKillGuardByName(t *testing.T) {
	fakeAncestors(t,
		guardProc{name: "dun", cmdline: "/usr/local/bin/dun\x00-p\x00fix the build\x00"},
		// A name over 15 characters: Linux keeps the first 15 as comm.
		guardProc{name: "harbor-wrapper-", cmdline: "/opt/bin/harbor-wrapper-agent\x00--task\x00t1\x00"},
		guardProc{name: "bash", cmdline: "/bin/bash\x00--login\x00"},
		// A login shell: argv[0] is "-zsh", the name is zsh.
		guardProc{name: "zsh", cmdline: "-zsh\x00"},
		guardProc{name: "systemd", cmdline: "/sbin/init\x00splash\x00"},
	)
	for _, command := range []string{
		`killall dun`,
		`killall -9 dun`,
		`killall -I DUN`,
		`killall harbor-wrapper-agent`, // matched as its 15-char comm
		`killall -r '^ba'`,
		`killall -m 'z.h'`, // macOS: -m is a regex
		`pkill dun`,
		`pkill bash`,
		`pkill -9 bash`,
		`pkill -x zsh`,
		`pkill '^du'`,
		`pkill sh`, // a regex: matches bash and zsh
		`pkill -i BASH`,
		`pkill -v -x dun`, // -v: every process but dun, bash among them
		`pgrep dun | xargs kill`,
		`kill $(pgrep -x bash)`,
		`pkill harbor-wrapper`,
		`/usr/bin/pkill -- dun`,
	} {
		_, _, reason, ok := selfKillGuard(command)
		if ok {
			t.Errorf("%s: not refused", command)
			continue
		}
		if !strings.Contains(reason, "exact PID") || !strings.Contains(reason, "dunctl bash ls") {
			t.Errorf("%s: refusal lacks the PID advice: %q", command, reason)
		}
	}
	for _, command := range []string{
		`pkill python`,    // no python above us
		`killall python3`, // ditto
		`pkill -x bas`,    // -x: the whole name must match
		`pkill -x dunx`,
		`killall du`, // killall without -r matches the whole name
		`killall -r '^python'`,
		`pgrep -u bash zzz`,     // bash is -u's argument, not the pattern
		`pgrep -x dun`,          // lists only: nothing reaches kill
		`killall -u dun python`, // ditto
		`killall -l`,
	} {
		if _, _, reason, ok := selfKillGuard(command); !ok {
			t.Errorf("%s: refused: %q", command, reason)
		}
	}
}
