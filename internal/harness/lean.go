package harness

import (
	"fmt"
	"os"
	"strings"
)

// Lean mode (docs/lean.md, docs/decisions.md "Lean mode"): a per-session
// mode, off by default, fixed at session start so the tool list and the
// system prompt never change mid-session (the prompt cache). The tools are
// bash, read and write; the plan is a Markdown file; plan and sub-agent
// operations are `dun plan …`, `dun agent …` and `dun ask` through bash,
// over the control socket (ctlserver.go). Off, nothing here runs.

// LeanWanted is what the flag and DUN_LEAN ask for: on, and whether it was
// asked at all (set false when neither says).
func LeanWanted(flagSet, flagOn bool, env string) (on, asked bool) {
	if flagSet {
		return flagOn, true
	}
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "":
		return false, false
	case "0", "false", "off", "no":
		return false, true
	}
	return true, true
}

// LeanFor is the session's lean mode: kept in its meta (SessionMeta.Lean).
// A session with history keeps the mode it started with; asking for the
// other one is refused, since the tool list and the system prompt are fixed
// for a session. A new session (no history yet) takes what was asked, and
// the choice is saved.
func LeanFor(root, id, sessionFile string, on, asked bool) (bool, error) {
	meta := LoadSessionMeta(root, id)
	if sessionHasHistory(sessionFile) {
		if asked && on != meta.Lean {
			return meta.Lean, fmt.Errorf("lean mode is %s for session %s and is fixed when a session starts; "+
				"start a new session to change it", onOff(meta.Lean), id)
		}
		return meta.Lean, nil
	}
	if meta.Lean != on {
		meta.Lean = on
		if err := SaveSessionMeta(root, id, meta); err != nil {
			return on, err
		}
	}
	return on, nil
}

// sessionHasHistory: the session file has an entry.
func sessionHasHistory(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Size() > 0
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
