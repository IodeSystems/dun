package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// One server edit as typed: `dun mcp add|remove|enable|disable …` from a
// shell and `/mcp add|remove|enable|disable …` in a session read the same
// words (parseMCPEdit), so the two cannot drift.
//
//	add <id> [flags] <url | command [args…]>
//	remove|enable|disable <id> [--global|--project|--session]
//
// add's flags come before the url or command; everything after the
// command is its arguments (-- may end the flags): --env K=V, --header
// "K: V" (or K=V), --bearer <token or $NAME>, --timeout <seconds>, --mode
// standalone|scripted, --instance shared|session|agent. A bearer or env
// value written as $NAME is read when the server starts, so the token
// itself is in no file and no history.

// mcpEditVerbs are the edits.
var mcpEditVerbs = map[string]bool{"add": true, "remove": true, "enable": true, "disable": true}

// mcpEdit is one parsed edit.
type mcpEdit struct {
	Verb  string
	ID    string
	Scope string // mcpserver.Scope*, "" when none was typed
	// Session is --session=<id>: a session other than the caller's (dun
	// mcp only).
	Session string
	Spec    mcpserver.Spec // add
}

const mcpAddUsage = "add <id> [--global|--project|--session] [--env K=V] [--header 'K: V'] [--bearer T] [--timeout S] [--mode M] [--instance I] <url | command [args…]>"

// parseMCPEdit reads verb's words after the verb.
func parseMCPEdit(verb string, args []string) (mcpEdit, error) {
	e := mcpEdit{Verb: verb}
	if !mcpEditVerbs[verb] {
		return e, fmt.Errorf("no edit %q: add, remove, enable or disable", verb)
	}
	usage := verb + " <id> [--global|--project|--session]"
	if verb == "add" {
		usage = mcpAddUsage
	}
	scope := func(a string) (bool, error) {
		name, val, hasVal := strings.Cut(a, "=")
		s, ok := mcpserver.ParseScope(name)
		if !ok || !strings.HasPrefix(a, "-") {
			return false, nil
		}
		if hasVal && s != mcpserver.ScopeSession {
			return true, fmt.Errorf("%s takes no value", name)
		}
		if e.Scope != "" && e.Scope != s {
			return true, errors.New("one scope at a time")
		}
		e.Scope = s
		if hasVal {
			e.Session = val
		}
		return true, nil
	}
	var rest []string
	if verb != "add" {
		for i := 0; i < len(args); i++ {
			a := args[i]
			ok, err := scope(a)
			if err != nil {
				return e, err
			}
			if ok {
				// remove|enable|disable <id> --session <sid>: the id is known,
				// so a bare word after --session is the session.
				if e.Scope == mcpserver.ScopeSession && e.Session == "" && !strings.Contains(a, "=") &&
					i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") && len(rest) == 1 {
					e.Session = args[i+1]
					i++
				}
				continue
			}
			if strings.HasPrefix(a, "-") {
				return e, fmt.Errorf("unknown flag %s — usage: %s", a, usage)
			}
			rest = append(rest, a)
		}
		if len(rest) != 1 {
			return e, fmt.Errorf("usage: %s", usage)
		}
		e.ID = rest[0]
		return e, nil
	}
	// add: <id>, then flags, then the url or the command and its args.
	spec := mcpserver.Spec{}
	i := 0
	value := func(name string) (string, error) {
		if i+1 >= len(args) {
			return "", fmt.Errorf("%s needs a value", name)
		}
		i++
		return args[i], nil
	}
	for ; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if ok, err := scope(a); err != nil {
			return e, err
		} else if ok {
			continue
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			if e.ID == "" {
				e.ID = a
				continue
			}
			break // the url or the command
		}
		name, val, hasVal := strings.Cut(a, "=")
		get := func() (string, error) {
			if hasVal {
				return val, nil
			}
			return value(name)
		}
		v, err := get()
		if err != nil {
			return e, err
		}
		switch name {
		case "--env":
			if !strings.Contains(v, "=") {
				return e, fmt.Errorf("--env %q: want KEY=value", v)
			}
			spec.Env = append(spec.Env, v)
		case "--header":
			k, hv, ok := strings.Cut(v, ":")
			if !ok {
				k, hv, ok = strings.Cut(v, "=")
			}
			if !ok || strings.TrimSpace(k) == "" {
				return e, fmt.Errorf("--header %q: want 'Name: value'", v)
			}
			if spec.Headers == nil {
				spec.Headers = map[string]string{}
			}
			spec.Headers[strings.TrimSpace(k)] = strings.TrimSpace(hv)
		case "--bearer":
			spec.Bearer = v
		case "--timeout":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return e, fmt.Errorf("--timeout %q: want seconds", v)
			}
			spec.Timeout = n
		case "--mode", "--via":
			spec.Via = v
		case "--instance":
			spec.Instance = v
		default:
			return e, fmt.Errorf("unknown flag %s — usage: %s", name, usage)
		}
	}
	if e.ID == "" && i < len(args) { // `add -- <id> …` is not a form: the id comes first
		e.ID, i = args[i], i+1
	}
	if e.ID == "" || i >= len(args) {
		return e, fmt.Errorf("usage: %s", usage)
	}
	target, more := args[i], args[i+1:]
	if len(more) == 0 {
		more = nil
	}
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		if len(more) > 0 {
			return e, fmt.Errorf("a url takes no arguments (got %s)", strings.Join(more, " "))
		}
		spec.URL = target
	} else {
		spec.Command, spec.Args = target, more
		if spec.Bearer != "" || len(spec.Headers) > 0 {
			return e, errors.New("--bearer and --header are for a url")
		}
	}
	spec.ID = e.ID
	e.Spec = spec
	return e, nil
}

// onOf is enable's and disable's switch.
func onOf(verb string) *bool {
	on := verb == "enable"
	return &on
}
