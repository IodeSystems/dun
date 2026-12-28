package harness

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// nudgeedit.go — the one writer of config.json's "nudges": `dun nudges
// set|reset` (cmd/dun nudgescmd.go) and the gateway's /nudges route (the
// desk's settings row "Sub-agents at once"; internal/acpgw nudges.go)
// both call EditNudge (docs/nudges.md "Limits").

// nudgeEditMu makes one process's edits one at a time: each reads
// config.json, changes one key and writes it whole.
var nudgeEditMu sync.Mutex

// EditNudge is dun nudges set|reset: verb "set" or "reset", args as the
// CLI takes them. It sets one knob (or "on") of one registry entry in
// config.json. reset removes the key, and the entry when it is
// left empty. A running session reads the change within a second
// (Config.Live, dunconfig live.go); dund restarts no engine for it.
func EditNudge(verb string, args []string) (string, error) {
	nudgeEditMu.Lock()
	defer nudgeEditMu.Unlock()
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
	d, ok := NudgeByName(name)
	if !ok {
		return "", fmt.Errorf("no nudge %q (dun nudges lists them)", name)
	}
	var unit string
	var kd NudgeKnob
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
		return fmt.Sprintf("removed %s from %s; sessions use the env or the default within a second", args[0], path), nil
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
	return fmt.Sprintf("saved %s = %s in %s; sessions use it within a second (an env var or a flag still wins; /limits sets one session)", args[0], v, path), nil
}
