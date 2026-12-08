package harness

import (
	"fmt"
	"os"
	"regexp"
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
// The guard covers the tools that select processes by PATTERN or NAME
// rather than by pid, and the compositions of them (kill $(pgrep …), kill
// `pgrep …`, pgrep … | xargs kill):
//
//	pkill -f <pattern>, pgrep -f <pattern>   the argv, as one line
//	pkill <pattern>, pgrep <pattern>         the process name (a regex)
//	killall -r|-m <pattern>                  the process name (a regex)
//	killall <name>                           the process name (whole)
//
// The kills by name (no -f) were added 2026-12-07 (Carl;
// i_1m8nb840a2z2kcf4j8r2ez): `killall dun`, or `pkill bash` with a bash
// above dun, ends the session as surely as `pkill -f` on the task text.
//
// The command is read as sh reads it — quotes removed, flags clustered
// (-af), long flags (--full) — because the first version split on
// whitespace and let `pkill -f 'x'` through with its quotes on
// (i_1m8nb840a2z2kcf4j8r2ez, 2026-12-07).
//
// When the pattern matches dun's own process or any of its ANCESTORS — as
// the tool would match it: the cmdline, or the name — the command is
// refused with a short reason that names the matched process and says to
// kill by exact PID. A pattern that matches no ancestor runs normally.
//
// The ancestors come from /proc on Linux and sysctl on macOS
// (selfkillguard_<os>.go). The cost is ~5-15 processes read once per exec
// call that names one of those tools.

// matchOn is what a kill tool compares its pattern against.
type matchOn int

const (
	// onCmdline: pkill/pgrep -f, the argv joined with spaces.
	onCmdline matchOn = iota
	// onName: pkill/pgrep without -f, killall -r/-m — a regex on the name.
	onName
	// onWholeName: killall without -r — the name, whole.
	onWholeName
)

// killSpec is one kill-by-pattern call found in a command: the tool it came
// from and the pattern (for the refusal), and how the tool matches.
type killSpec struct {
	tool    string
	pattern string
	regex   *regexp.Regexp // onCmdline, onName
	on      matchOn
	// argvToo: killall -r also tries the joined argv — a script's name is
	// its interpreter's argv[1], and a refusal here costs one kill by PID.
	argvToo bool
	// icase, exact: killall -I and -e, for onWholeName.
	icase, exact bool
	// negate: pgrep/pkill -v selects every process the pattern does NOT
	// match.
	negate bool
}

// guardProc is one process the guard protects: its name (comm on Linux,
// at most 15 bytes; p_comm on macOS) and its cmdline (NUL-separated argv).
type guardProc struct{ name, cmdline string }

// matches reports whether the tool would select this process. pkill -f
// matches the argv joined with SPACES (procps turns the NULs into spaces),
// so a pattern that spans two argv words does match; it was missed when the
// guard matched the raw NUL-joined text (i_1m8nb840a2z2kcf4j8r2ez,
// 2026-12-07).
func (s killSpec) matches(p guardProc) bool {
	args := strings.Split(strings.TrimRight(p.cmdline, "\x00"), "\x00")
	var m bool
	switch s.on {
	case onCmdline:
		m = p.cmdline != "" && s.regex.MatchString(strings.Join(args, " "))
	case onName:
		for _, n := range procNames(p, args) {
			m = m || s.regex.MatchString(n)
		}
		m = m || s.argvToo && p.cmdline != "" && s.regex.MatchString(strings.Join(args, " "))
	case onWholeName:
		m = s.wholeName(p, args)
	}
	return m != s.negate
}

// procNames are the names a kill by name may see for a process: the
// kernel's name (comm), and the base of argv[0] — macOS pkill matches the
// full name where Linux keeps 15 bytes, and a script started by its #!
// line has the script's name as comm but the interpreter's as argv[0]. A
// login shell's leading '-' (-zsh) is dropped. Trying both refuses a little
// more than one OS would kill; that costs a kill by PID.
func procNames(p guardProc, args []string) []string {
	var out []string
	if p.name != "" {
		out = append(out, p.name)
	}
	a0 := strings.TrimPrefix(args[0], "-")
	if j := strings.LastIndexByte(a0, '/'); j >= 0 {
		a0 = a0[j+1:]
	}
	if a0 != "" && a0 != p.name {
		out = append(out, a0)
	}
	return out
}

// wholeName is killall without -r: the name must equal the pattern. A
// pattern longer than the kernel keeps (15 bytes on Linux, 16 on macOS)
// matches a name that is its prefix at that length, as psmisc killall does
// without -e; a pattern with a '/' is a path and matches argv[0].
func (s killSpec) wholeName(p guardProc, args []string) bool {
	eq := func(a, b string) bool {
		if s.icase {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	for _, n := range procNames(p, args) {
		if eq(n, s.pattern) {
			return true
		}
		if !s.exact && len(n) >= 15 && len(s.pattern) > len(n) && eq(n, s.pattern[:len(n)]) {
			return true
		}
	}
	return strings.ContainsRune(s.pattern, '/') && args[0] == s.pattern
}

// selfKillGuardProcs answers "what are my process and its ancestors" —
// a test seam (fakeAncestors). Production walks the process table.
var selfKillGuardProcs = func() []guardProc { return ancestorProcs(os.Getpid()) }

// selfKillGuard scans command for a kill-by-pattern call and reports the
// first one whose pattern matches an ancestor: the spec, the matched
// cmdline, and the refusal text for it. A command with no such call — or
// none whose pattern matches — is fine and returns ok == true.
func selfKillGuard(command string) (spec killSpec, matchedCmdline string, reason string, ok bool) {
	specs := killSpecs(command)
	if len(specs) == 0 {
		return killSpec{}, "", "", true
	}
	procs := selfKillGuardProcs()
	for _, s := range specs {
		for _, p := range procs {
			if s.matches(p) {
				return s, p.cmdline, selfKillRefusal(s, p), false
			}
		}
	}
	return killSpec{}, "", "", true
}

// selfKillRefusal is the refusal text for a matched pattern: it names the
// matched process, says to kill by exact PID, and how to find that PID:
// $! right after starting a background process, or `dunctl bash ls` for
// dun's own background jobs (leanls.go; its "pid N" is the job's process
// group leader, and `dunctl bash kill N` stops the job). Carl, 2026-12-07.
//
// It does not suggest a narrower pattern: the owner's standing rule is no
// pattern kills at all (i_1m8nb840a2z2kcf4j8r2ez, 2026-12-07) — a narrower
// pattern is the same bet that nothing else's argv happens to contain it.
func selfKillRefusal(s killSpec, p guardProc) string {
	what := shortCmdline(p.cmdline)
	if s.on != onCmdline && p.name != "" {
		what = "the process named " + p.name
		if p.cmdline != "" {
			what += " (" + shortCmdline(p.cmdline) + ")"
		}
	}
	return fmt.Sprintf("refused: %s pattern %q matches %s — that is in this process tree; killing it ends dun. "+
		"Do not kill by pattern or by name. Kill by exact PID: kill <pid>. Find the pid with $! right after "+
		"starting a background process (cmd & pid=$!), or with `dunctl bash ls` for dun's background jobs "+
		"(`dunctl bash kill N` stops one).",
		s.tool, s.pattern, what)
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
//
// A pgrep only lists, so it counts only when the command also runs kill
// somewhere (kill $(pgrep …), pgrep … | xargs kill, pid=$(pgrep …); kill
// $pid): a model checking whether its server is still up (`pgrep -f
// server`) was refused for a command that kills nothing (Carl, 2026-12-07).
func killSpecs(command string) []killSpec {
	var out, lists []killSpec
	kills := false
	for _, words := range shellCommands(command) {
		for i, w := range words {
			base := w
			if j := strings.LastIndexByte(w, '/'); j >= 0 {
				base = w[j+1:]
			}
			switch base {
			case "kill":
				kills = true
			case "pkill":
				if s, ok := procpsSpec(base, words[i+1:]); ok {
					out = append(out, s)
				}
			case "pgrep":
				if s, ok := procpsSpec(base, words[i+1:]); ok {
					lists = append(lists, s)
				}
			case "killall":
				out = append(out, killallSpecs(words[i+1:])...)
			}
		}
	}
	if kills {
		out = append(out, lists...)
	}
	return out
}

// procpsSpec reads pkill/pgrep options the way procps does: clustered
// short flags (-af, -fl), long ones (--full), options that take an
// argument (-u USER), a leading signal (-9, -KILL) and `--`; the first
// operand is the pattern. With -f the pattern matches the cmdline; without
// it, the process name (guarded since 2026-12-07: `pkill bash` with a bash
// above dun ends the session).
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
	if !have {
		return killSpec{}, false
	}
	s := killSpec{tool: tool, pattern: pattern, regex: patternRegex(pattern, exact, icase), on: onName, negate: negate}
	if full {
		s.tool, s.on = tool+" -f", onCmdline
	}
	return s, true
}

// killallSpecs: killall matches process NAMES — the whole name, or with
// -r (psmisc, Linux) or -m (macOS) a regular expression. Every operand is
// a pattern. The whole-name form is guarded since 2026-12-07 (`killall
// dun`).
func killallSpecs(args []string) []killSpec {
	var regex, icase, exact, operands bool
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
			case "exact":
				exact = true
			case "signal", "user", "older-than", "younger-than", "ns", "context":
				if !hasVal {
					i++
				}
			}
		case isSignalFlag(a):
		default:
			for k := 1; k < len(a); k++ {
				switch a[k] {
				case 'r', 'm': // -m: macOS's regex flag
					regex = true
				case 'I':
					icase = true
				case 'e':
					// psmisc: exact, no 15-byte prefix match. (macOS:
					// effective uid; it only loses that prefix rule.)
					exact = true
				case 's', 'u', 'o', 'y', 'n', 'Z', 't', 'c':
					// -t tty, -c procname: macOS.
					if k == len(a)-1 {
						i++
					}
					k = len(a)
				}
			}
		}
	}
	var out []killSpec
	for _, p := range pats {
		if regex {
			out = append(out, killSpec{tool: "killall -r", pattern: p, regex: patternRegex(p, false, icase), on: onName, argvToo: true})
		} else {
			out = append(out, killSpec{tool: "killall", pattern: p, on: onWholeName, icase: icase, exact: exact})
		}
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

// guardProcEntry reads one process for the walk: its parent's pid, its
// name, its cmdline (NUL-separated argv, "" when it cannot be read), and
// false when the process cannot be read at all. procEntry is per OS:
// /proc on Linux (selfkillguard_linux.go), sysctl on macOS
// (selfkillguard_darwin.go), nothing elsewhere. A var so a test can walk a
// made-up table.
var guardProcEntry = procEntry

// ancestorProcs is pid and every ancestor up to init, nearest first: the
// processes a kill run by dun can reach and must not. A process whose
// entry cannot be read ends the walk (it is gone, and so is the chain).
//
// The walk follows ppid wherever it points. It used to stop when the
// parent's pid was not above the child's — which is the usual order — so
// it saw dun and pid 1 and none of the processes between: not the harbor
// wrapper whose kill the guard was written for (i_1m8nb840a2z2kcf4j8r2ez,
// found 2026-12-07). maxGuardDepth bounds it instead.
func ancestorProcs(pid int) []guardProc {
	var out []guardProc
	for depth := 0; pid > 0 && depth < maxGuardDepth; depth++ {
		ppid, name, cmdline, ok := guardProcEntry(pid)
		if !ok {
			break
		}
		if name != "" || cmdline != "" {
			out = append(out, guardProc{name: name, cmdline: cmdline})
		}
		if pid == 1 || ppid == pid {
			break
		}
		pid = ppid
	}
	return out
}

// maxGuardDepth bounds the ancestor walk; a real chain is ~5-15 deep.
const maxGuardDepth = 128
