package ctl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// The commands a model runs through bash: `dun plan …`, `dun agent …`,
// `dun bash …` and `dun ask`. One table: parsing and every --help are made from it.

// Arg is a positional argument.
type Arg struct {
	Name     string // the param it sets
	Show     string // how usage writes it
	Optional bool
}

// Flag is a --flag with a value.
type Flag struct {
	Name  string // --name
	Param string // the param it sets
	Value string // how usage writes the value
	Help  string
	List  bool // a comma list
	Need  bool // required
}

// Verb is one command.
type Verb struct {
	Group  string // "plan", "agent"; "" for a top-level one (ask)
	Name   string
	Method string
	Help   string
	Args   []Arg
	Flags  []Flag
	// Stdin is the param stdin fills when it is not a terminal ("" none).
	Stdin     string
	StdinShow string
}

// Verbs is every command.
var Verbs = []Verb{
	{Group: "plan", Name: "add", Method: "plan.add", Help: "Add a step, as todo. The step's body (context, links, notes) is read from stdin when stdin is a file or a pipe.",
		Args: []Arg{{Name: "title", Show: `"<title>"`}},
		Flags: []Flag{
			{Name: "effort", Param: "effort", Value: "low|medium|high", Help: "how hard the step is: its requests think that much"},
			{Name: "needs", Param: "needs", Value: "1,2", Help: "the steps it waits on", List: true},
			{Name: "done-when", Param: "done_when", Value: `"<check>"`, Help: "the check that says it is done", Need: true},
			{Name: "report", Param: "report", Value: `"<what to report>"`, Help: "what a sub-agent's report on it must contain (default: files changed, how done when was checked, what is left)"},
		}, Stdin: "body", StdinShow: "[< body.md]"},
	{Group: "plan", Name: "start", Method: "plan.start", Help: "Mark a step [>] doing. Every step it needs must be done.",
		Args: []Arg{{Name: "id", Show: "N"}}},
	{Group: "plan", Name: "close", Method: "plan.close", Help: "Mark a step [x] done, with an account of how its done-when check was met.",
		Args: []Arg{{Name: "id", Show: "N"}}, Flags: []Flag{{Name: "account", Param: "account", Value: `"<what was done>"`, Help: "how the check was met", Need: true}}},
	{Group: "plan", Name: "block", Method: "plan.block", Help: "Mark a step [!] blocked, with why. start takes it back.",
		Args: []Arg{{Name: "id", Show: "N"}}, Flags: []Flag{{Name: "reason", Param: "reason", Value: `"<why>"`, Help: "what it waits on", Need: true}}},
	{Group: "plan", Name: "drop", Method: "plan.drop", Help: "Mark a step [-] dropped, with why. Steps are dropped, never deleted.",
		Args: []Arg{{Name: "id", Show: "N"}}, Flags: []Flag{{Name: "reason", Param: "reason", Value: `"<why>"`, Help: "why it is not needed", Need: true}}},
	{Group: "plan", Name: "show", Method: "plan.show", Help: "Print the plan (one line per step, then what is ready), or step N's whole section.",
		Args: []Arg{{Name: "id", Show: "N", Optional: true}}},
	{Group: "agent", Name: "run", Method: "agent.run", Help: "Start a sub-agent on step N: its brief is the step's section (title, done when, body). It works with bash, read and write, at the step's effort. Its report arrives as a notice; you check it and close the step.",
		Flags: []Flag{{Name: "step", Param: "step", Value: "N", Help: "the step it works", Need: true}}},
	{Group: "agent", Name: "tell", Method: "agent.tell", Help: "Send a message to the sub-agent on step N: more work, or the answer to its question.",
		Args: []Arg{{Name: "step", Show: "N"}, {Name: "message", Show: `"<msg>"`}}},
	{Group: "agent", Name: "stop", Method: "agent.stop", Help: "Stop the sub-agent on step N. The step stays as it is.",
		Args: []Arg{{Name: "step", Show: "N"}}},
	{Group: "agent", Name: "ls", Method: "agent.ls", Help: "List the sub-agents: step, child, state (running, waiting-on-ask, done, stopped), effort, runtime, its last report's first line."},
	{Group: "bash", Name: "ls", Method: "bash.ls", Help: "List your background jobs: id, pid, state, runtime, command, output and stdin paths, monitor."},
	{Group: "bash", Name: "kill", Method: "bash.kill", Help: "End background job N and everything it started. Its end arrives as a notice.",
		Args: []Arg{{Name: "id", Show: "N"}}, Flags: []Flag{{Name: "signal", Param: "signal", Value: "TERM|INT|HUP|KILL|…", Help: "the signal (default TERM: then KILL after a grace)"}}},
	{Group: "bash", Name: "monitor", Method: "bash.monitor", Help: "Set when background job N tells you about itself; with no flags, show it. Reports say how much it wrote to stdout/stderr, not what.",
		Args: []Arg{{Name: "id", Show: "N"}},
		Flags: []Flag{
			{Name: "every", Param: "every", Value: "60s", Help: "a report of new output at most this often, at least 60s; 0 off"},
			{Name: "every-bytes", Param: "every_bytes", Value: "N", Help: "a report each N more bytes written; 0 off"},
			{Name: "mute", Param: "mute", Value: "on|off", Help: "on: no reports and no end notice; it keeps running"},
		}},
	{Name: "ask", Method: "ask", Help: "A sub-agent's question to the agent that started it. Then end your turn: the answer is your next message.",
		Args: []Arg{{Name: "question", Show: `"<question>"`}}},
	{Name: "recap", Method: "recap", Help: "Replace this turn's work, since the latest message to you, with a summary: what happened and what is true now, " +
		"standing on its own. Your own context only: a parent's or a sub-agent's. Each removed call stays as a one-line stub with the path " +
		"of its result, to read again. The summary is read from stdin when stdin is a file or a pipe, else from --summary.",
		Flags: []Flag{
			{Name: "summary", Param: "summary", Value: `"<what is true now>"`, Help: "the account that replaces the span (or on stdin)"},
			{Name: "from", Param: "from", Value: `"<phrase>"`, Help: "start later: after the entry in this turn that has this exact phrase"},
			{Name: "keep", Param: "keep", Value: `"<phrase>,…"`, Help: "results to keep word for word, by a phrase from the call", List: true},
			{Name: "drop", Param: "drop", Value: `"<phrase>,…"`, Help: "calls to remove with no stub, named as for keep", List: true},
		}, Stdin: "summary", StdinShow: "[< summary.md]"},
}

// Groups are the verb groups, in order.
var Groups = []string{"plan", "agent", "bash"}

// IsCommand: args[0] is a group of Verbs or a top-level verb.
func IsCommand(name string) bool {
	for _, v := range Verbs {
		if v.Group == name || (v.Group == "" && v.Name == name) {
			return true
		}
	}
	return false
}

func (v Verb) full() string {
	if v.Group == "" {
		return "dun " + v.Name
	}
	return "dun " + v.Group + " " + v.Name
}

// Usage is the verb's one-line form.
func (v Verb) Usage() string {
	parts := []string{v.full()}
	for _, a := range v.Args {
		if a.Optional {
			parts = append(parts, "["+a.Show+"]")
		} else {
			parts = append(parts, a.Show)
		}
	}
	for _, f := range v.Flags {
		s := "--" + f.Name + " " + f.Value
		if !f.Need {
			s = "[" + s + "]"
		}
		parts = append(parts, s)
	}
	if v.StdinShow != "" {
		parts = append(parts, v.StdinShow)
	}
	return strings.Join(parts, " ")
}

// HelpText is the verb's --help.
func (v Verb) HelpText() string {
	var b strings.Builder
	b.WriteString(v.Usage() + "\n  " + v.Help + "\n")
	for _, f := range v.Flags {
		fmt.Fprintf(&b, "  --%s %s  %s\n", f.Name, f.Value, f.Help)
	}
	b.WriteString("  --session <id>  the session (default $DUN_SESSION)\n")
	return b.String()
}

// GroupHelp is a group's --help: each verb's usage and help.
func GroupHelp(group string) string {
	var b strings.Builder
	for _, v := range Verbs {
		if v.Group == group {
			b.WriteString(v.Usage() + "\n  " + v.Help + "\n")
		}
	}
	b.WriteString("Each verb takes --help, and --session <id> (default $DUN_SESSION).\n")
	return b.String()
}

func find(group, name string) (Verb, bool) {
	for _, v := range Verbs {
		if v.Group == group && v.Name == name {
			return v, true
		}
	}
	return Verb{}, false
}

// Parse reads args (after "dun") into the verb and its params, the
// --session flag and whether help was asked. A help request returns the
// text to print in help.
func Parse(args []string) (v Verb, params map[string]any, session, help string, err error) {
	if len(args) == 0 {
		return v, nil, "", "", fmt.Errorf("no command")
	}
	rest := args[1:]
	var ok bool
	if v, ok = find("", args[0]); !ok {
		group := args[0]
		if len(rest) == 0 || isHelp(rest[0]) {
			return v, nil, "", GroupHelp(group), nil
		}
		if v, ok = find(group, rest[0]); !ok {
			return v, nil, "", "", fmt.Errorf("dun %s: no verb %q\n%s", group, rest[0], GroupHelp(group))
		}
		rest = rest[1:]
	}
	params = map[string]any{}
	var pos []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if isHelp(a) {
			return v, nil, "", v.HelpText(), nil
		}
		if !strings.HasPrefix(a, "--") || a == "--" {
			pos = append(pos, a)
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if !hasVal {
			if i+1 >= len(rest) {
				return v, nil, "", "", fmt.Errorf("%s: --%s needs a value\n%s", v.full(), name, v.Usage())
			}
			i++
			val = rest[i]
		}
		if name == "session" {
			session = val
			continue
		}
		f, ok := v.flag(name)
		if !ok {
			return v, nil, "", "", fmt.Errorf("%s: unknown flag --%s\n%s", v.full(), name, v.Usage())
		}
		if f.List {
			var list []string
			for _, x := range strings.Split(val, ",") {
				if x = strings.TrimSpace(x); x != "" {
					list = append(list, x)
				}
			}
			params[f.Param] = list
		} else {
			params[f.Param] = val
		}
	}
	for i, a := range v.Args {
		if i < len(pos) {
			params[a.Name] = pos[i]
		} else if !a.Optional {
			return v, nil, "", "", fmt.Errorf("%s: missing %s\n%s", v.full(), a.Show, v.Usage())
		}
	}
	if len(pos) > len(v.Args) {
		return v, nil, "", "", fmt.Errorf("%s: too many arguments (quote a title or a message)\n%s", v.full(), v.Usage())
	}
	for _, f := range v.Flags {
		if _, ok := params[f.Param]; f.Need && !ok {
			return v, nil, "", "", fmt.Errorf("%s: --%s is required\n%s", v.full(), f.Name, v.Usage())
		}
	}
	return v, params, session, "", nil
}

func (v Verb) flag(name string) (Flag, bool) {
	for _, f := range v.Flags {
		if f.Name == name || f.Param == name {
			return f, true
		}
	}
	return Flag{}, false
}

func isHelp(a string) bool { return a == "--help" || a == "-h" || a == "help" }

// Run is the command line: parse args, call the session's socket, print
// the answer. stdin is read for a verb's Stdin param when stdinData is
// true (stdin is a file or a pipe). The exit code: 0 done, 1 refused or
// failed, 2 a usage error.
func Run(args []string, getenv func(string) string, stdin io.Reader, stdinData bool, stdout, stderr io.Writer) int {
	v, params, session, help, err := Parse(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if help != "" {
		fmt.Fprint(stdout, help)
		return 0
	}
	if v.Stdin != "" && stdinData && stdin != nil {
		if b, err := io.ReadAll(io.LimitReader(stdin, MaxLine/2)); err == nil && strings.TrimSpace(string(b)) != "" {
			params[v.Stdin] = string(b)
		}
	}
	env := FromEnv(session, getenv)
	if env.Sock == "" {
		fmt.Fprintf(stderr, "%s: no control socket: run it from a lean dun session's bash (DUN_CTL, DUN_SESSION)\n", v.full())
		return 1
	}
	raw, _ := json.Marshal(params)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rep, err := Call(ctx, env.Sock, Request{ID: 1, Method: v.Method, Token: env.Token, Session: env.Session, Params: raw})
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", v.full(), err)
		return 1
	}
	if rep.Error != nil {
		fmt.Fprintf(stderr, "%s: %s\n", v.full(), rep.Error.Message)
		return 1
	}
	var t Text
	if json.Unmarshal(rep.Result, &t) == nil && t.Text != "" {
		fmt.Fprint(stdout, strings.TrimRight(t.Text, "\n")+"\n")
	}
	return 0
}
