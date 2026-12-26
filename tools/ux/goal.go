package main

// A trial's goal (ux/goals/<name>.md, bin/ux-desk trial):
//
//	# <the goal, one line>
//	fixture: <the fixture it is written for>
//	target: <a phase>          optional: a target, failing until that phase
//	                           lands (ux/goals/budgets.md); nothing gates on it
//
//	## Task
//	<what the driver is told: the only text it gets>
//
//	## Checks
//	- <what is checked>: `ux check …` (run in the machine), `screen "<text>"`
//	  (the screen at the end shows it) or `screen -not "<text>"` (it does not)
//
//	## Script: old             the commands a person would type, one a line,
//	look                       for the desk ("old"; the Asks view's "asks"
//	click "New session"        scripts went with it, docs/notes/desk-asks.md
//	                           phase g): the harness's own test (bin/ux-desk
//	                           trial --script); a line that starts with no
//	                           command is prose
//
//	ux goal task|fixture|target GOAL.md
//	ux goal checks GOAL.md            "<what>\t<command>" a line
//	ux goal script GOAL.md VIEW       the view's commands, a line each
//	ux goal report -goal G -view V -run DIR [-driver D] [-why F]
//	                                  report.json and report.md from DIR's
//	                                  commands.jsonl and checks.tsv

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// trialCommands are the trial browser's (tools/uxdesk/browse.mjs).
// wait is a script's (the machine's next change), not in a driver's brief.
var trialCommands = map[string]bool{"look": true, "click": true, "type": true, "key": true, "back": true, "scroll": true, "done": true, "wait": true}

type goalFile struct {
	Title   string
	Fixture string
	Target  string
	Task    string
	Checks  []goalCheck
	Scripts map[string][]string
}

type goalCheck struct{ What, Command string }

var checkLine = regexp.MustCompile("^- (.+?):\\s+`([^`]+)`\\s*$")

func parseGoal(text string) (goalFile, error) {
	g := goalFile{Scripts: map[string][]string{}}
	section := ""
	var task []string
	for _, l := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(l, "# ") && g.Title == "":
			g.Title = strings.TrimSpace(l[2:])
			continue
		case strings.HasPrefix(l, "## "):
			section = strings.ToLower(strings.TrimSpace(l[3:]))
			continue
		}
		switch {
		case section == "" && strings.HasPrefix(l, "fixture:"):
			g.Fixture = strings.TrimSpace(strings.TrimPrefix(l, "fixture:"))
		case section == "" && strings.HasPrefix(l, "target:"):
			g.Target = strings.TrimSpace(strings.TrimPrefix(l, "target:"))
		case section == "task":
			task = append(task, l)
		case section == "checks" && strings.HasPrefix(l, "- "):
			m := checkLine.FindStringSubmatch(l)
			if m == nil {
				return g, fmt.Errorf("a check is \"- <what>: `<command>`\": %q", l)
			}
			g.Checks = append(g.Checks, goalCheck{m[1], m[2]})
		case strings.HasPrefix(section, "script:"):
			v := strings.TrimSpace(strings.TrimPrefix(section, "script:"))
			// A command is a line that starts with one; the rest is prose
			// (why the script goes the way it does).
			if f := strings.Fields(l); len(f) > 0 && trialCommands[f[0]] {
				g.Scripts[v] = append(g.Scripts[v], strings.TrimSpace(l))
			}
		}
	}
	g.Task = strings.TrimSpace(strings.Join(task, "\n"))
	if g.Title == "" || g.Task == "" || len(g.Checks) == 0 {
		return g, errors.New("a goal needs a # title, a ## Task and a ## Checks")
	}
	return g, nil
}

func readGoal(p string) (goalFile, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return goalFile{}, err
	}
	g, err := parseGoal(string(b))
	if err != nil {
		return g, fmt.Errorf("%s: %w", p, err)
	}
	return g, nil
}

func runGoal(args []string) error {
	if len(args) < 1 {
		return errors.New("ux goal task|fixture|checks|script|report …")
	}
	switch args[0] {
	case "task", "fixture", "target", "checks", "script", "title":
		if len(args) < 2 {
			return errors.New("ux goal " + args[0] + " GOAL.md")
		}
		g, err := readGoal(args[1])
		if err != nil {
			return err
		}
		switch args[0] {
		case "task":
			fmt.Println(g.Task)
		case "title":
			fmt.Println(g.Title)
		case "fixture":
			fmt.Println(g.Fixture)
		case "target":
			fmt.Println(g.Target)
		case "checks":
			for _, c := range g.Checks {
				fmt.Printf("%s\t%s\n", c.What, c.Command)
			}
		case "script":
			if len(args) != 3 {
				return errors.New("ux goal script GOAL.md VIEW")
			}
			s, ok := g.Scripts[args[2]]
			if !ok {
				return fmt.Errorf("%s has no ## Script: %s", args[1], args[2])
			}
			for _, l := range s {
				fmt.Println(l)
			}
		}
		return nil
	case "report":
		return goalReport(args[1:])
	}
	return fmt.Errorf("no ux goal %q", args[0])
}

type trialCommand struct {
	N    int    `json:"n"`
	Cmd  string `json:"cmd"`
	Arg  string `json:"arg"`
	OK   bool   `json:"ok"`
	Out  string `json:"out"`
	PNG  string `json:"png"`
	Ms   int    `json:"ms"`
	Done bool   `json:"done"`
}

type trialCheck struct {
	What    string `json:"what"`
	Command string `json:"command"`
	Pass    bool   `json:"pass"`
	Said    string `json:"said"`
}

type trialReport struct {
	Goal     string         `json:"goal"`
	Title    string         `json:"title"`
	View     string         `json:"view"`
	Fixture  string         `json:"fixture"`
	Driver   string         `json:"driver"`
	Steps    int            `json:"steps"`
	Failed   int            `json:"failed_commands"`
	Pass     bool           `json:"pass"`
	Checks   []trialCheck   `json:"checks"`
	Commands []trialCommand `json:"commands"`
}

func goalReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	goal := fs.String("goal", "", "the goal file")
	view := fs.String("view", "", "the view the desk started in")
	fixture := fs.String("fixture", "", "the fixture loaded")
	run := fs.String("run", "", "the run directory (commands.jsonl, checks.tsv)")
	driver := fs.String("driver", "agent", "who drove it: agent, script")
	why := fs.String("why", "", "a file with why it failed, put in the report")
	_ = fs.Parse(args)
	g, err := readGoal(*goal)
	if err != nil {
		return err
	}
	r := trialReport{Goal: filepath.Base(*goal), Title: g.Title, View: *view, Fixture: *fixture, Driver: *driver, Commands: []trialCommand{}, Checks: []trialCheck{}}
	if f, err := os.Open(filepath.Join(*run, "commands.jsonl")); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			var c trialCommand
			if json.Unmarshal(sc.Bytes(), &c) == nil {
				r.Commands = append(r.Commands, c)
				if !c.Done {
					r.Steps++
				}
				if !c.OK {
					r.Failed++
				}
			}
		}
		f.Close()
	}
	b, err := os.ReadFile(filepath.Join(*run, "checks.tsv"))
	if err != nil {
		return err
	}
	r.Pass = true
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		p := strings.SplitN(l, "\t", 4)
		if len(p) != 4 {
			continue
		}
		c := trialCheck{What: p[0], Command: p[1], Pass: p[2] == "PASS", Said: p[3]}
		r.Pass = r.Pass && c.Pass
		r.Checks = append(r.Checks, c)
	}
	if len(r.Checks) == 0 {
		r.Pass = false
	}
	j, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile(filepath.Join(*run, "report.json"), append(j, '\n'), 0o644); err != nil {
		return err
	}
	var md strings.Builder
	verdict := map[bool]string{true: "PASS", false: "FAIL"}
	fmt.Fprintf(&md, "# Trial: %s — %s\n\n", g.Title, verdict[r.Pass])
	fmt.Fprintf(&md, "- goal: %s · fixture: %s · view: %s · driven by: %s\n", r.Goal, r.Fixture, r.View, r.Driver)
	if g.Target != "" {
		fmt.Fprintf(&md, "- a target of %s: it fails until that lands, and nothing gates on it\n", g.Target)
	}
	fmt.Fprintf(&md, "- steps: %d (%d refused or failed)\n\n## Task\n\n%s\n\n## Checks\n\n", r.Steps, r.Failed, g.Task)
	for _, c := range r.Checks {
		fmt.Fprintf(&md, "- %s %s — `%s`: %s\n", verdict[c.Pass], c.What, c.Command, c.Said)
	}
	md.WriteString("\n## Commands\n\n")
	for _, c := range r.Commands {
		arg := ""
		if c.Arg != "" {
			arg = " " + c.Arg
		}
		first := strings.SplitN(c.Out, "\n", 2)[0]
		if c.Cmd == "look" {
			first = "(the screen: " + strings.TrimSuffix(c.PNG, ".png") + ".txt)"
		}
		fmt.Fprintf(&md, "%d. `%s%s` %s — %s (%s)\n", c.N, c.Cmd, arg, map[bool]string{true: "ok", false: "REFUSED"}[c.OK], first, c.PNG)
	}
	if *why != "" {
		if w, err := os.ReadFile(*why); err == nil {
			md.WriteString("\n## Why\n\n")
			md.Write(w)
		}
	}
	return os.WriteFile(filepath.Join(*run, "report.md"), []byte(md.String()), 0o644)
}
