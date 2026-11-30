package harness

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// The self-kill guard (2026-11-30): a backstop, in dun, before a model's
// exec command can kill the process tree it is running in.
//
// Measured on fc-v013-swift sam-cell-seg (2026-11-29 20:16 PST): the model
// ran `pkill -f convert_masks …` and the trial died NonZeroAgentExitCodeError
// — the harbor wrapper's argv carries the whole task text, the task text
// names convert_masks.py, and `pkill -f` matched the wrapper. Any parent
// whose argv carries the prompt (a `dun -p "…"`, a wrapper script, an IDE
// launcher) can be killed the same way; so can dun itself.
//
// The guard covers the three tools that take a PATTERN rather than a pid,
// and one composition of them:
//
//	pkill -f <pattern>
//	pgrep -f <pattern>
//	killall -r <pattern>
//	kill $(pgrep -f <pattern>)
//
// When the pattern (a regular expression — that is how those tools match)
// matches the cmdline of dun's own process or any of its ANCESTORS, the
// command is refused with a short reason that names the matched process and
// suggests `kill <pid>`, `pkill -x`, or a narrower pattern. A pattern that
// matches no ancestor runs normally.
//
// The cost is the /proc/<pid>/cmdline of ~5 processes, read once per exec
// call that names one of those tools.

// killSpec is one kill-by-pattern tool call found in a command: the pattern
// and the tool it came from (for the refusal).
type killSpec struct {
	tool     string
	pattern  string
	regex    *regexp.Regexp
}

// selfKillGuardCmdline, when non-nil, answers "what are the cmdlines of my
// process and its ancestors" — a test seam. Production reads /proc.
var selfKillGuardCmdline = func() []string { return ancestorCmdlines(os.Getpid()) }

// selfKillGuard scans command for a kill-by-pattern call and reports the
// first one whose pattern matches an ancestor's cmdline: the spec, the
// matched cmdline, and the refusal text for it. A command with no such
// call — or none whose pattern matches — is fine and returns ok == true.
func selfKillGuard(command string) (spec killSpec, matchedCmdline string, reason string, ok bool) {
	for _, s := range killSpecs(command) {
		cmdlines := selfKillGuardCmdline()
		for _, cl := range cmdlines {
			if cl != "" && s.regex.MatchString(cl) {
				return s, cl, selfKillRefusal(s, cl), false
			}
		}
	}
	return killSpec{}, "", "", true
}

// selfKillRefusal is the refusal text for a matched pattern: it names the
// matched process and suggests what to do instead.
func selfKillRefusal(s killSpec, cmdline string) string {
	return fmt.Sprintf("refused: %s pattern %q matches %s — that is in this process tree; killing it ends dun. "+
		"Use kill <pid> on a specific child, %s -x on the exact binary name, or a narrower pattern.",
		s.tool, s.pattern, shortCmdline(cmdline), s.tool)
}

// shortCmdline is a cmdline for a message: NULs to spaces, trimmed, at
// most 120 characters.
func shortCmdline(cl string) string {
	s := strings.TrimSpace(strings.ReplaceAll(cl, "\x00", " "))
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return s
}

// killSpecs finds the kill-by-pattern calls in a command. A command may
// carry several (`pgrep -f x; pkill -f y`); each is reported.
func killSpecs(command string) []killSpec {
	var out []killSpec
	for _, line := range strings.Split(command, "\n") {
		out = append(out, killSpecsInLine(line)...)
	}
	return out
}

// killSpecsInLine finds the calls in one line, separated by ;, && or ||.
// Each part is tokenized; only the forms the guard knows are reported.
func killSpecsInLine(line string) []killSpec {
	var out []killSpec
	for _, part := range strings.FieldsFunc(line, func(r rune) bool {
		return r == ';' || r == '&' || r == '|'
	}) {
		if s, ok := killSpecInPart(part); ok {
			out = append(out, s)
		}
	}
	return out
}

// killSpecInPart reports the kill-by-pattern call in one command part,
// recognizing `pkill -f`, `pgrep -f`, `killall -r`, and the composition
// `kill $(pgrep -f …)`.
func killSpecInPart(part string) (killSpec, bool) {
	fields := strings.Fields(part)
	for i, f := range fields {
		base := f
		if j := strings.LastIndexByte(f, '/'); j >= 0 {
			base = f[j+1:]
		}
		switch base {
		case "pkill", "pgrep":
			if p, ok := flagPattern(fields[i+1:], "-f"); ok {
				if re, err := regexp.Compile(p); err == nil {
					return killSpec{tool: base, pattern: p, regex: re}, true
				}
			}
		case "killall":
			// killall matches process NAMES by default; only -r takes a
			// regular expression, so only that form is guarded.
			if p, ok := flagPattern(fields[i+1:], "-r"); ok {
				if re, err := regexp.Compile(p); err == nil {
					return killSpec{tool: "killall", pattern: p, regex: re}, true
				}
			}
		case "kill":
			// The composition: kill $(pgrep -f PATTERN) — a pattern that
			// reaches kill through pgrep is the same kill. The `$(…)` splits
			// pgrep from its flags across fields, so look at the joined
			// remainder.
			if i+1 < len(fields) {
				rest := strings.Join(fields[i+1:], " ")
				if m := pgrepPatRE.FindStringSubmatch(rest); m != nil {
					if re, err := regexp.Compile(m[1]); err == nil {
						return killSpec{tool: "kill $(pgrep -f)", pattern: m[1], regex: re}, true
					}
				}
			}
		}
	}
	return killSpec{}, false
}

// pgrepPatRE pulls the pattern out of a `pgrep -f PATTERN` that may be
// wrapped in a command substitution: the closing `)` is shell syntax, not
// part of the pattern.
var pgrepPatRE = regexp.MustCompile(`pgrep[^\n]*?\s-f\s+([^\s)]+)`)

// flagPattern reports the pattern for a tool whose flags follow: the
// argument after flag (pkill -f PATTERN). Flags that take their own
// argument (-u USER, -t TTY) are skipped with it.
func flagPattern(args []string, flag string) (string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == flag {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				return args[i+1], true
			}
			return "", false
		}
		// Flags that consume the next token, so it is not mistaken for the
		// pattern.
		if strings.HasPrefix(a, "-") && len(a) == 2 && (a[1] == 'u' || a[1] == 't') {
			i++
		}
	}
	return "", false
}

// ancestorCmdlines reads the cmdlines of pid and every ancestor up to
// init: the processes a `pkill -f` run by dun can reach. A cmdline that
// cannot be read is skipped (the process may be gone); the chain ends at
// pid 1.
func ancestorCmdlines(pid int) []string {
	var out []string
	for ; pid > 1; {
		if cl := readCmdline(pid); cl != "" {
			out = append(out, cl)
		}
		ppid := parentPID(pid)
		if ppid <= pid {
			break
		}
		pid = ppid
	}
	if cl := readCmdline(1); cl != "" {
		out = append(out, cl)
	}
	return out
}

// readCmdline is /proc/<pid>/cmdline: NUL-separated argv, as the kill
// tools see it. "" when the process is gone.
func readCmdline(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return ""
	}
	return string(b)
}

// parentPID is field 4 of /proc/<pid>/stat. 0 when it cannot be read.
func parentPID(pid int) int {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	// The comm (field 2) is in parens and may itself hold spaces and a
	// closing paren: the ppid is after the LAST ')'.
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	fields := strings.Fields(s[i+1:])
	// After ')': field 3 (state), then field 4 (ppid).
	if len(fields) < 2 {
		return 0
	}
	n, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0
	}
	return n
}
