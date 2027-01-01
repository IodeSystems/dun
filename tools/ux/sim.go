package main

// Owner sims (ux/sims/<name>.md, bin/ux-desk sim; ux/sims/README.md): a
// simulated owner plays scripted turns, with reactive rules, into a real
// session on the desk, against a real model; a blind judge scores the
// scenario's pass lines from the transcript and the session's records.
//
//	# <S-number and title>
//	fixture: <ux/fixtures name>
//	patterns: <the owner patterns it draws on>      (prose, for the reader)
//	tunes: <the prompt it tunes>                    (prose)
//	composer: <the text box the owner types into>   (default "Message")
//
//	## Files            files written into the fixture's repositories and
//	### site/check.sh   committed (by Ana) before the setup: each "### PATH"
//	```sh               (under the home) and the fenced block after it
//	…
//	```
//
//	## Setup            the harness's steps, not the owner's: one a line
//	- open site         a new session in ~/site (New session, site, Start
//	                    session here)
//	- say "<text>"      typed into the composer and sent
//	- until quiet [D]   the agent is done (no session busy, transcripts
//	                    still), D at most (default 10m)
//	- until doing [D]   a plan step is running ("doing")
//	- until file PATH TEXT [D]   a file under the home holds TEXT
//	- click "<text>"    and any trial command (look, key, wait, …): the
//	                    trial browser's, retried while it fails (30 s)
//	- composer "<text>" the owner types into this text box from now on
//
//	## Owner            the owner's turns, in order, each with its timing
//	- 20s: <text>       20 s after the owner's previous line was sent
//	- reply: <text>     once the agent has answered (quiet)
//
//	## Rules            what the owner does when (the simulator reads them)
//	- <when>: <what>
//
//	## Trap             what the scenario tempts the agent into (prose; the
//	                    judge reads it)
//
//	## Pass             the lines the judge scores, each from the transcript
//	- [setup] <line>    and the records; [setup] lines are the scenario's
//	- <line>            preconditions: one failing makes the run NOT-REACHED
//
//	ux sim check SIM.md                  parse it, or say why not
//	ux sim ping -llm unix:SOCK -llm-path /v1 -model M
//	                                     one tiny call: the model answers, or why not
//	ux sim relay|run|state|records|judge|judged|report|summary …   (sim*.go)

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type simScenario struct {
	Name     string // the file's base name
	Title    string
	Fixture  string
	Patterns string
	Tunes    string
	Composer string
	Files    []simFile
	Setup    []simStep
	Turns    []simTurn
	Rules    []string
	Trap     string
	Pass     []simLine
}

type simFile struct{ Path, Text string }

// simStep is one setup line: a verb (open, say, until, composer, or a
// trial command) and its arguments.
type simStep struct {
	Verb string
	Args []string
	Raw  string
}

// simTurn is one owner line. After is the gap since the owner's previous
// line; Reply means "once the agent has answered" instead.
type simTurn struct {
	After time.Duration
	Reply bool
	Text  string
}

type simLine struct {
	Setup bool
	Text  string
}

var (
	simTurnLine = regexp.MustCompile(`^-\s+(reply|\d+s|\d+m):\s+(.+)$`)
	simWords    = regexp.MustCompile(`"([^"]*)"|(\S+)`)
)

// simVerbs are the setup's own verbs; trial commands pass through.
var simVerbs = map[string]bool{"open": true, "say": true, "until": true, "composer": true}

func splitWords(s string) []string {
	var out []string
	for _, m := range simWords.FindAllStringSubmatch(s, -1) {
		if m[2] != "" {
			out = append(out, m[2])
		} else {
			out = append(out, m[1])
		}
	}
	return out
}

func parseSim(name, text string) (simScenario, error) {
	s := simScenario{Name: name, Composer: "Message"}
	section := ""
	var trap []string
	var filePath string
	var inFence bool
	var fence []string
	for i, l := range strings.Split(text, "\n") {
		ln := i + 1
		if inFence {
			if strings.HasPrefix(strings.TrimSpace(l), "```") {
				inFence = false
				s.Files = append(s.Files, simFile{filePath, strings.Join(fence, "\n") + "\n"})
				filePath, fence = "", nil
				continue
			}
			fence = append(fence, l)
			continue
		}
		switch {
		case strings.HasPrefix(l, "# ") && s.Title == "":
			s.Title = strings.TrimSpace(l[2:])
			continue
		case strings.HasPrefix(l, "## "):
			section = strings.ToLower(strings.TrimSpace(l[3:]))
			continue
		}
		t := strings.TrimSpace(l)
		switch section {
		case "":
			if k, v, ok := strings.Cut(t, ":"); ok {
				v = strings.TrimSpace(v)
				switch k {
				case "fixture":
					s.Fixture = v
				case "patterns":
					s.Patterns = v
				case "tunes":
					s.Tunes = v
				case "composer":
					s.Composer = v
				}
			}
		case "files":
			switch {
			case strings.HasPrefix(t, "### "):
				filePath = strings.TrimSpace(t[4:])
			case strings.HasPrefix(t, "```"):
				if filePath == "" {
					return s, fmt.Errorf("line %d: a file's block needs a \"### PATH\" before it", ln)
				}
				inFence = true
			}
		case "setup":
			if !strings.HasPrefix(t, "- ") {
				continue
			}
			raw := strings.TrimSpace(t[2:])
			w := splitWords(raw)
			if len(w) == 0 {
				continue
			}
			if !simVerbs[w[0]] && !trialCommands[w[0]] {
				return s, fmt.Errorf("line %d: no setup step %q (open, say, until, composer, or a trial command)", ln, w[0])
			}
			st := simStep{Verb: w[0], Args: w[1:], Raw: raw}
			if err := checkStep(st); err != nil {
				return s, fmt.Errorf("line %d: %w", ln, err)
			}
			s.Setup = append(s.Setup, st)
		case "owner":
			if !strings.HasPrefix(t, "- ") {
				continue
			}
			m := simTurnLine.FindStringSubmatch(t)
			if m == nil {
				return s, fmt.Errorf("line %d: an owner turn is \"- 20s: <text>\" or \"- reply: <text>\": %q", ln, t)
			}
			turn := simTurn{Text: strings.TrimSpace(m[2])}
			if m[1] == "reply" {
				turn.Reply = true
			} else {
				d, _ := time.ParseDuration(m[1])
				turn.After = d
			}
			s.Turns = append(s.Turns, turn)
		case "rules":
			if strings.HasPrefix(t, "- ") {
				s.Rules = append(s.Rules, strings.TrimSpace(t[2:]))
			}
		case "trap":
			trap = append(trap, l)
		case "pass":
			if !strings.HasPrefix(t, "- ") {
				continue
			}
			body := strings.TrimSpace(t[2:])
			line := simLine{Text: body}
			if rest, ok := strings.CutPrefix(body, "[setup]"); ok {
				line = simLine{Setup: true, Text: strings.TrimSpace(rest)}
			}
			s.Pass = append(s.Pass, line)
		}
	}
	if inFence {
		return s, fmt.Errorf("the block of %s is not closed", filePath)
	}
	s.Trap = strings.TrimSpace(strings.Join(trap, "\n"))
	switch {
	case s.Title == "":
		return s, errors.New("a sim needs a # title")
	case s.Fixture == "":
		return s, errors.New("a sim needs a fixture:")
	case len(s.Turns) == 0:
		return s, errors.New("a sim needs a ## Owner with turns")
	case len(s.Pass) == 0:
		return s, errors.New("a sim needs a ## Pass with lines")
	}
	return s, nil
}

func checkStep(st simStep) error {
	switch st.Verb {
	case "open", "composer":
		if len(st.Args) != 1 {
			return fmt.Errorf("%s takes one argument: %q", st.Verb, st.Raw)
		}
	case "say":
		if len(st.Args) != 1 {
			return fmt.Errorf("say takes one quoted text: %q", st.Raw)
		}
	case "until":
		if len(st.Args) == 0 {
			return fmt.Errorf("until quiet|doing|file …: %q", st.Raw)
		}
		switch st.Args[0] {
		case "quiet", "doing":
			if len(st.Args) > 2 {
				return fmt.Errorf("until %s [D]: %q", st.Args[0], st.Raw)
			}
		case "file":
			if len(st.Args) < 3 || len(st.Args) > 4 {
				return fmt.Errorf("until file PATH TEXT [D]: %q", st.Raw)
			}
		default:
			return fmt.Errorf("until quiet|doing|file …: %q", st.Raw)
		}
		if _, err := st.untilLimit(); err != nil {
			return err
		}
	}
	return nil
}

// untilLimit is an until step's bound (its last argument when it is a
// duration), 10 minutes else.
func (st simStep) untilLimit() (time.Duration, error) {
	n := map[string]int{"quiet": 2, "doing": 2, "file": 4}[st.Args[0]]
	if len(st.Args) == n {
		d, err := time.ParseDuration(st.Args[n-1])
		if err != nil {
			return 0, fmt.Errorf("until: %q is not a duration", st.Args[n-1])
		}
		return d, nil
	}
	return 10 * time.Minute, nil
}

func readSim(p string) (simScenario, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return simScenario{}, err
	}
	name := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], ".md")
	s, err := parseSim(name, string(b))
	if err != nil {
		return s, fmt.Errorf("%s: %w", p, err)
	}
	return s, nil
}

func runSim(args []string) error {
	if len(args) == 0 {
		return errors.New("ux sim check|fixture|relay|ping|run|state|records|judge|report|summary …")
	}
	switch args[0] {
	case "check", "fixture":
		if len(args) != 2 {
			return errors.New("ux sim " + args[0] + " SIM.md")
		}
		s, err := readSim(args[1])
		if err != nil {
			return err
		}
		if args[0] == "fixture" {
			fmt.Println(s.Fixture)
			return nil
		}
		fmt.Printf("%s: %s · fixture %s · %d files · %d setup steps · %d turns · %d rules · %d pass lines\n",
			s.Name, s.Title, s.Fixture, len(s.Files), len(s.Setup), len(s.Turns), len(s.Rules), len(s.Pass))
		return nil
	case "relay":
		return runSimRelay(args[1:])
	case "ping":
		return runSimPing(args[1:])
	case "run":
		return runSimRun(args[1:])
	case "state":
		return runSimState(args[1:])
	case "records":
		return runSimRecords(args[1:])
	case "judge":
		return runSimJudge(args[1:])
	case "report":
		return runSimReport(args[1:])
	case "summary":
		return runSimSummary(args[1:])
	case "judged":
		return runSimJudged(args[1:])
	}
	return fmt.Errorf("no ux sim %q", args[0])
}

// envInt is an env var's whole number, def when unset or not one.
func envInt(name string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil {
		return v
	}
	return def
}
