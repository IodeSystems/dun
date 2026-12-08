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
// and the compositions of them (kill $(pgrep -f …), kill `pgrep -f …`,
// pgrep -f … | xargs kill):
//
//	pkill -f <pattern>
//	pgrep -f <pattern>
//	killall -r <pattern>
//
// The command is read as sh reads it — quotes removed, flags clustered
// (-af), long flags (--full) — because the first version split on
// whitespace and let `pkill -f 'x'` through with its quotes on
// (i_1m8nb840a2z2kcf4j8r2ez, 2026-12-07).
//
// When the pattern (a regular expression — that is how those tools match)
// matches the cmdline of dun's own process or any of its ANCESTORS, the
// command is refused with a short reason that names the matched process and
// says to kill by exact PID. A pattern that matches no ancestor runs
// normally.
//
// The cost is the /proc/<pid>/cmdline of ~5 processes, read once per exec
// call that names one of those tools.

// killSpec is one kill-by-pattern call found in a command: the tool it came
// from and the pattern (for the refusal), and how the tool matches.
type killSpec struct {
	tool    string
	pattern string
	regex   *regexp.Regexp
	// byName: killall -r matches the process NAME, not the cmdline.
	byName bool
	// negate: pgrep/pkill -v selects every process the pattern does NOT
	// match.
	negate bool
}

// matches reports whether the tool would select the process with this
// cmdline (/proc/<pid>/cmdline, NUL-separated). pkill -f matches the argv
// joined with SPACES (procps turns the NULs into spaces), so a pattern that
// spans two argv words does match; it was missed when the guard matched the
// raw NUL-joined text (i_1m8nb840a2z2kcf4j8r2ez, 2026-12-07).
func (s killSpec) matches(cmdline string) bool {
	args := strings.Split(strings.TrimRight(cmdline, "\x00"), "\x00")
	var m bool
	if s.byName {
		name := args[0]
		if j := strings.LastIndexByte(name, '/'); j >= 0 {
			name = name[j+1:]
		}
		// The joined argv too: a script's name is its interpreter's argv[1],
		// and a refusal here costs one kill by PID.
		m = s.regex.MatchString(name) || s.regex.MatchString(strings.Join(args, " "))
	} else {
		m = s.regex.MatchString(strings.Join(args, " "))
	}
	return m != s.negate
}

// selfKillGuardCmdline, when non-nil, answers "what are the cmdlines of my
// process and its ancestors" — a test seam. Production reads /proc.
var selfKillGuardCmdline = func() []string { return ancestorCmdlines(os.Getpid()) }

// selfKillGuard scans command for a kill-by-pattern call and reports the
// first one whose pattern matches an ancestor's cmdline: the spec, the
// matched cmdline, and the refusal text for it. A command with no such
// call — or none whose pattern matches — is fine and returns ok == true.
func selfKillGuard(command string) (spec killSpec, matchedCmdline string, reason string, ok bool) {
	specs := killSpecs(command)
	if len(specs) == 0 {
		return killSpec{}, "", "", true
	}
	cmdlines := selfKillGuardCmdline()
	for _, s := range specs {
		for _, cl := range cmdlines {
			if cl != "" && s.matches(cl) {
				return s, cl, selfKillRefusal(s, cl), false
			}
		}
	}
	return killSpec{}, "", "", true
}

// selfKillRefusal is the refusal text for a matched pattern: it names the
// matched process and says to kill by exact PID. It does not suggest a
// narrower pattern: the owner's standing rule is no pattern kills at all
// (i_1m8nb840a2z2kcf4j8r2ez, 2026-12-07) — a narrower pattern is the same
// bet that nothing else's argv happens to contain it.
func selfKillRefusal(s killSpec, cmdline string) string {
	return fmt.Sprintf("refused: %s pattern %q matches %s — that is in this process tree; killing it ends dun. "+
		"Do not kill by pattern. Kill by exact PID: kill <pid>, with the pid from $! when you started it, "+
		"or from ps -eo pid,args.",
		s.tool, s.pattern, shortCmdline(cmdline))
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
// carry several (`pgrep -f x; pkill -f y`); each is reported. A pattern
// that reaches kill through a substitution — kill $(pgrep -f x), kill
// `pgrep -f x`, pgrep -f x | xargs kill — is found as its pgrep, since a
// substitution is a simple command of its own.
func killSpecs(command string) []killSpec {
	var out []killSpec
	for _, words := range shellCommands(command) {
		for i, w := range words {
			base := w
			if j := strings.LastIndexByte(w, '/'); j >= 0 {
				base = w[j+1:]
			}
			switch base {
			case "pkill", "pgrep":
				if s, ok := procpsSpec(base, words[i+1:]); ok {
					out = append(out, s)
				}
			case "killall":
				out = append(out, killallSpecs(words[i+1:])...)
			}
		}
	}
	return out
}

// procpsSpec reads pkill/pgrep options the way procps does: clustered
// short flags (-af, -fl), long ones (--full), options that take an
// argument (-u USER), a leading signal (-9, -KILL) and `--`; the first
// operand is the pattern. Only a -f (full cmdline) match is guarded: without
// it the pattern matches the 15-character process name.
func procpsSpec(tool string, args []string) (killSpec, bool) {
	var full, exact, icase, negate bool
	pattern, have := "", false
	for i := 0; i < len(args) && !have; i++ {
		a := args[i]
		switch {
		case a == "--":
			if i+1 < len(args) {
				pattern, have = args[i+1], true
			}
		case strings.HasPrefix(a, "--"):
			name, _, hasVal := strings.Cut(a[2:], "=")
			switch name {
			case "full":
				full = true
			case "exact":
				exact = true
			case "ignore-case":
				icase = true
			case "inverse":
				negate = true
			case "signal", "delimiter", "group", "pgroup", "session", "terminal",
				"euid", "uid", "parent", "pidfile", "ns", "nslist", "cgroup",
				"env", "runstates", "older":
				if !hasVal {
					i++
				}
			}
		case len(a) > 1 && a[0] == '-':
			if isSignalFlag(a) {
				continue
			}
			for k := 1; k < len(a); k++ {
				switch c := a[k]; c {
				case 'f':
					full = true
				case 'x':
					exact = true
				case 'i':
					icase = true
				case 'v':
					negate = true
				case 'd', 'g', 'G', 'P', 's', 't', 'u', 'U', 'F', 'r', 'O':
					// Takes an argument: the rest of the cluster, else the
					// next word.
					if k == len(a)-1 {
						i++
					}
					k = len(a)
				}
			}
		default:
			pattern, have = a, true
		}
	}
	if !full || !have {
		return killSpec{}, false
	}
	return killSpec{tool: tool + " -f", pattern: pattern, regex: patternRegex(pattern, exact, icase), negate: negate}, true
}

// killallSpecs: killall matches process NAMES; only -r/--regexp takes a
// regular expression, so only that form is guarded. Every operand is a
// pattern.
func killallSpecs(args []string) []killSpec {
	var regex, icase, operands bool
	var pats []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case operands || a == "" || a[0] != '-' || a == "-":
			pats = append(pats, a)
		case a == "--":
			operands = true
		case strings.HasPrefix(a, "--"):
			name, _, hasVal := strings.Cut(a[2:], "=")
			switch name {
			case "regexp":
				regex = true
			case "ignore-case":
				icase = true
			case "signal", "user", "older-than", "younger-than", "ns", "context":
				if !hasVal {
					i++
				}
			}
		case isSignalFlag(a):
		default:
			for k := 1; k < len(a); k++ {
				switch a[k] {
				case 'r':
					regex = true
				case 'I':
					icase = true
				case 's', 'u', 'o', 'y', 'n', 'Z':
					if k == len(a)-1 {
						i++
					}
					k = len(a)
				}
			}
		}
	}
	if !regex {
		return nil
	}
	var out []killSpec
	for _, p := range pats {
		out = append(out, killSpec{tool: "killall -r", pattern: p, regex: patternRegex(p, false, icase), byName: true})
	}
	return out
}

// isSignalFlag: -9, -KILL, -SIGTERM — a signal, not an option cluster. A
// single upper-case letter (-U, -G) is an option.
func isSignalFlag(a string) bool {
	s := a[1:]
	if s == "" {
		return false
	}
	digits, upper := true, len(s) >= 2
	for _, c := range s {
		digits = digits && c >= '0' && c <= '9'
		upper = upper && c >= 'A' && c <= 'Z'
	}
	return digits || upper
}

// patternRegex compiles a tool's pattern (POSIX ERE; RE2 reads the common
// subset). One RE2 cannot read (a backreference) is matched as a literal,
// so the guard still sees it rather than letting it through.
func patternRegex(p string, exact, icase bool) *regexp.Regexp {
	expr := p
	if exact {
		expr = "^(?:" + expr + ")$"
	}
	if icase {
		expr = "(?i)" + expr
	}
	if re, err := regexp.Compile(expr); err == nil {
		return re
	}
	return regexp.MustCompile(regexp.QuoteMeta(p))
}

// shellCommands splits a command into its simple commands, each a list of
// words with the quoting removed — enough of sh to find a kill and its
// pattern. The first guard split on whitespace, so `pkill -f 'x'` kept its
// quotes and never matched, and it split on '|' inside a quoted
// alternation (i_1m8nb840a2z2kcf4j8r2ez, 2026-12-07). A command
// substitution ($(…) or `…`, inside double quotes or not) is a command of
// its own. Expansions ($VAR) are left as written: the guard cannot know
// their value.
func shellCommands(command string) [][]string {
	var (
		cmds  [][]string
		words []string
		word  strings.Builder
		inW   bool // a word is open (it may be empty: '')
		skip  bool // the next word is a redirection target
		// The double-quote state to return to when a substitution opened
		// inside double quotes closes.
		stack []bool
		dq    bool
	)
	endWord := func() {
		if inW {
			if skip {
				skip = false
			} else {
				words = append(words, word.String())
			}
		}
		word.Reset()
		inW = false
	}
	endCmd := func() {
		endWord()
		skip = false
		if len(words) > 0 {
			cmds = append(cmds, words)
		}
		words = nil
	}
	openSub := func() {
		endCmd()
		stack = append(stack, dq)
		dq = false
	}
	closeSub := func() bool {
		if len(stack) == 0 {
			return false
		}
		endCmd()
		dq = stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		return true
	}
	// Backticks do not nest without escapes; track whether one is open.
	var tick []int
	rs := []rune(command)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		next := rune(0)
		if i+1 < len(rs) {
			next = rs[i+1]
		}
		if dq {
			switch {
			case c == '"':
				dq = false
			case c == '\\' && strings.ContainsRune("$`\"\\\n", next):
				word.WriteRune(next)
				i++
			case c == '$' && next == '(':
				openSub()
				i++
			case c == '`':
				openSub()
				tick = append(tick, len(stack))
			default:
				word.WriteRune(c)
			}
			continue
		}
		switch {
		case c == '\'':
			inW = true
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				word.WriteRune(rs[j])
				j++
			}
			i = j
		case c == '"':
			inW, dq = true, true
		case c == '\\':
			if next != 0 && next != '\n' {
				word.WriteRune(next)
				inW = true
			}
			i++
		case c == '#' && !inW:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			endCmd()
		case c == '$' && next == '(':
			openSub()
			i++
		case c == '`':
			if len(tick) > 0 && tick[len(tick)-1] == len(stack) {
				tick = tick[:len(tick)-1]
				closeSub()
			} else {
				openSub()
				tick = append(tick, len(stack))
			}
		case c == ')':
			if !closeSub() {
				endCmd()
			}
		case c == '>' || c == '<':
			// A redirection: drop an fd number before it (2>) and the
			// target after it.
			if inW && isDigits(word.String()) {
				word.Reset()
				inW = false
			}
			endWord()
			for i+1 < len(rs) && (rs[i+1] == '>' || rs[i+1] == '&') {
				i++
			}
			skip = true
		case c == ';' || c == '&' || c == '|' || c == '(' || c == '\n':
			endCmd()
		case c == ' ' || c == '\t':
			endWord()
		default:
			word.WriteRune(c)
			inW = true
		}
	}
	endCmd()
	return cmds
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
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
