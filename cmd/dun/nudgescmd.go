package main

import (
	"encoding/json"
	"fmt"
	"io"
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

  dun nudges [--json]
  dun nudges set <name>.<knob> <value>     save a knob (or <name>.on true|false) in config.json
  dun nudges reset <name>.<knob>           remove it from config.json (the default, or the env)

Each row: the name, on or off and why (default, file, env, profile; fixed is a
notice that is always on, limit is a limit whose knobs are the setting:
agents.max, jobs.max), and each knob's value and its source. The file is
$DUN_HOME/config.json's "nudges":

  "nudges": {"plan-rounds": {"on": false}, "recap-large": {"chars": 30000}}

Precedence: on — default preset > flag > env > file > default; a knob — a
session's /limits > flag (or /context config) > env > file > default. A session's flags win over
what this prints.

Flags:

  --json      the rows as a JSON object
  -h, --help  this text
`

// nudgesReport is dun nudges --json.
type nudgesReport struct {
	Config        string                `json:"config"`
	DefaultPreset bool                  `json:"preset"` // the profile's preset applies ("lean" before 2026-12-17)
	Preset        []string              `json:"default_preset"`
	Nudges        []harness.NudgeStatus `json:"nudges"`
	Unknown       []string              `json:"unknown,omitempty"`
}

func nudgesCmd(args []string, getenv func(string) string, out, errw io.Writer) int {
	if len(args) > 0 && (args[0] == "set" || args[0] == "reset") {
		msg, err := harness.EditNudge(args[0], args[1:])
		if err != nil {
			fmt.Fprintf(errw, "dun nudges %s: %v\n", args[0], err)
			return 2
		}
		fmt.Fprintln(out, msg)
		return 0
	}
	asJSON := false
	// The preset is every profile's (vanilla and task-driver share it until
	// task-driver's nudges are its own); a bad DUN_PROFILE is said.
	_, _, perr := harness.ProfileWanted(false, "", getenv("DUN_PROFILE"), dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Profile)
	preset := true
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
		default:
			fmt.Fprintf(errw, "dun nudges: unknown argument %q\n\n%s", a, nudgesHelp)
			return 2
		}
	}
	path := dunconfig.ConfigPath()
	file := dunconfig.LoadConfigFile(path).Nudges
	rows, unknown := harness.NudgeTable(harness.NudgeInput{File: file, Getenv: getenv, DefaultPreset: preset})
	rep := nudgesReport{Config: path, DefaultPreset: preset, Preset: harness.NudgePreset(), Nudges: rows, Unknown: unknown}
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
	if rep.DefaultPreset {
		fmt.Fprintf(out, "default preset: %s\n", strings.Join(rep.Preset, " "))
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
