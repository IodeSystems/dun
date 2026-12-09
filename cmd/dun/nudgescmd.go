package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
)

// `dun nudges`: the nudge registry (internal/harness/nudges.go) with each
// value in force and where it came from (docs/nudges.md). It reads
// config.json and the environment, as a session starts; a session's flags
// (--plan-nudge-rounds and the rest) are not seen here.

const nudgesHelp = `dun nudges — every cue and notice dun gives the model, and their settings

  dun nudges [--json] [--lean|--legacy]
  dun nudges set <name>.<knob> <value>     save a knob (or <name>.on true|false) in config.json
  dun nudges reset <name>.<knob>           remove it from config.json (the default, or the env)

Each row: the name, on or off and why (default, file, env, lean; fixed is a
notice that is always on, limit is a limit whose knobs are the setting:
agents.max, jobs.max), and each knob's value and its source. The file is
$DUN_HOME/config.json's "nudges":

  "nudges": {"plan-rounds": {"on": false}, "recap-large": {"chars": 30000}}

Precedence: on — lean preset > flag > env > file > default; a knob — a
session's /limits > flag (or /context config) > env > file > default. A session's flags win over
what this prints.

Flags:

  --json      the rows as a JSON object
  --lean      with the default profile's preset (the only mode; the default)
  -h, --help  this text
`

// nudgesReport is dun nudges --json.
type nudgesReport struct {
	Config  string                `json:"config"`
	Lean    bool                  `json:"lean"`
	Preset  []string              `json:"lean_preset"`
	Nudges  []harness.NudgeStatus `json:"nudges"`
	Unknown []string              `json:"unknown,omitempty"`
}

func nudgesCmd(args []string, getenv func(string) string, out, errw io.Writer) int {
	if len(args) > 0 && (args[0] == "set" || args[0] == "reset") {
		msg, err := nudgesEdit(args[0], args[1:])
		if err != nil {
			fmt.Fprintf(errw, "dun nudges %s: %v\n", args[0], err)
			return 2
		}
		fmt.Fprintln(out, msg)
		return 0
	}
	asJSON := false
	prof, _, perr := harness.ProfileWanted(false, "", false, false, getenv("DUN_PROFILE"), getenv("DUN_LEAN"))
	lean := prof == harness.ProfileDefault // the preset is the default profile's
	if perr != nil {
		fmt.Fprintf(errw, "dun nudges: %v\n", perr)
		return 2
	}
	for _, a := range args {
		switch a {
		case "-h", "--help", "help":
			fmt.Fprint(out, nudgesHelp)
			return 0
		case "--json":
			asJSON = true
		case "--lean":
			lean = true
		case "--legacy":
			fmt.Fprintf(errw, "dun nudges: --legacy: %v\n", harness.ErrLegacyRemoved)
			return 2
		default:
			fmt.Fprintf(errw, "dun nudges: unknown argument %q\n\n%s", a, nudgesHelp)
			return 2
		}
	}
	path := dunconfig.ConfigPath()
	file := dunconfig.LoadConfigFile(path).Nudges
	rows, unknown := harness.NudgeTable(harness.NudgeInput{File: file, Getenv: getenv, Lean: lean})
	rep := nudgesReport{Config: path, Lean: lean, Preset: harness.LeanNudgePreset(), Nudges: rows, Unknown: unknown}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintln(errw, "dun nudges:", err)
			return 1
		}
		return 0
	}
	writeNudges(out, rep)
	return 0
}

// writeNudges is the table.
func writeNudges(out io.Writer, rep nudgesReport) {
	fmt.Fprintf(out, "config: %s\n", rep.Config)
	if rep.Lean {
		fmt.Fprintf(out, "lean preset: %s\n", strings.Join(rep.Preset, " "))
	}
	fmt.Fprintln(out)
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tON\tKNOBS\tWHERE")
	for _, r := range rep.Nudges {
		on := "off"
		if r.On {
			on = "on"
		}
		switch r.OnSource {
		case harness.NudgeSrcFixed:
			on = "fixed"
		case harness.NudgeSrcLimit:
			on = "limit"
		default:
			on += " (" + r.OnSource + ")"
		}
		var knobs []string
		for _, k := range r.Knobs {
			s := fmt.Sprintf("%s=%d %s", k.Name, k.Value, k.Unit)
			if k.Source != harness.NudgeSrcDefault {
				s += " (" + k.Source + ")"
			}
			knobs = append(knobs, s)
		}
		ks := strings.Join(knobs, ", ")
		if ks == "" {
			ks = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Name, on, ks, r.Where)
	}
	tw.Flush()
	var warn []string
	for _, r := range rep.Nudges {
		for _, w := range r.Warnings {
			warn = append(warn, r.Name+": "+w)
		}
	}
	for _, n := range rep.Unknown {
		warn = append(warn, n+": not a nudge dun has")
	}
	if len(warn) > 0 {
		fmt.Fprintf(out, "\nconfig.json's nudges, not used:\n  %s\n", strings.Join(warn, "\n  "))
	}
}

// nudgesEdit is dun nudges set|reset: one knob (or "on") of one registry
// entry in config.json. reset removes the key, and the entry when it is
// left empty. A change takes effect in a new session (as the file's do).
func nudgesEdit(verb string, args []string) (string, error) {
	want := 2
	if verb == "reset" {
		want = 1
	}
	if len(args) != want {
		return "", fmt.Errorf("usage: dun nudges set <name>.<knob> <value> | reset <name>.<knob>")
	}
	name, knob, ok := strings.Cut(args[0], ".")
	if !ok || name == "" || knob == "" {
		return "", fmt.Errorf("%q: want <name>.<knob>, e.g. agents.max", args[0])
	}
	d, ok := harness.NudgeByName(name)
	if !ok {
		return "", fmt.Errorf("no nudge %q (dun nudges lists them)", name)
	}
	var unit string
	var kd harness.NudgeKnob
	if knob == "on" {
		if d.Fixed || d.Limit {
			return "", fmt.Errorf("%s is always in force: it has no on", name)
		}
	} else {
		found := false
		for _, k := range d.Knobs {
			if k.Name == knob {
				found, unit, kd = true, k.Unit, k
			}
		}
		if !found {
			var names []string
			for _, k := range d.Knobs {
				names = append(names, k.Name)
			}
			return "", fmt.Errorf("%s has no knob %q (its knobs: %s)", name, knob, orNone(strings.Join(names, ", ")))
		}
	}
	path := dunconfig.ConfigPath()
	cfg := dunconfig.LoadConfigFile(path)
	set := cfg.Nudges[name]
	if verb == "reset" {
		if knob == "on" {
			set.On = nil
		} else {
			delete(set.Knobs, knob)
		}
		set.Bad = nil
		if set.On == nil && len(set.Knobs) == 0 {
			delete(cfg.Nudges, name)
		} else {
			cfg.Nudges[name] = set
		}
		if err := dunconfig.SaveConfig(cfg); err != nil {
			return "", err
		}
		return fmt.Sprintf("removed %s from %s; a new session uses the env or the default", args[0], path), nil
	}
	v := strings.ToLower(strings.TrimSpace(args[1]))
	if knob == "on" {
		on, ok := map[string]bool{"true": true, "on": true, "1": true, "false": false, "off": false, "0": false}[v]
		if !ok {
			return "", fmt.Errorf("on: want true or false, not %q", args[1])
		}
		set.On = &on
	} else {
		n, err := strconv.Atoi(v)
		if unit == "bool" {
			b, ok := map[string]int{"true": 1, "on": 1, "1": 1, "false": 0, "off": 0, "0": 0}[v]
			n, err = b, nil
			if !ok {
				err = fmt.Errorf("bad")
			}
		}
		if err != nil || n < 0 {
			return "", fmt.Errorf("%s: want a whole number ≥ 0, not %q", args[0], args[1])
		}
		if (kd.Min > 0 && n < kd.Min) || (kd.Max > 0 && n > kd.Max) {
			return "", fmt.Errorf("%s: want %d to %d %s, not %d", args[0], kd.Min, kd.Max, unit, n)
		}
		if set.Knobs == nil {
			set.Knobs = map[string]int{}
		}
		set.Knobs[knob] = n
	}
	set.Bad = nil
	if cfg.Nudges == nil {
		cfg.Nudges = map[string]dunconfig.NudgeSetting{}
	}
	cfg.Nudges[name] = set
	if err := dunconfig.SaveConfig(cfg); err != nil {
		return "", err
	}
	return fmt.Sprintf("saved %s = %s in %s; a new session uses it (an env var or a flag still wins; /limits sets the session)", args[0], v, path), nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
