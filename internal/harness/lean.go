package harness

import (
	"fmt"
	"os"
	"strings"
)

// Lean mode (docs/lean.md, docs/decisions.md "Lean mode"): a per-session
// mode, on by default for non-interactive runs and off for interactive ones, fixed at session start so the tool list and the
// system prompt never change mid-session (the prompt cache). The tools are
// bash, read and write; the plan is a Markdown file; plan and sub-agent
// operations are `dunctl plan …`, `dunctl agent …` and `dunctl ask` through bash,
// over the control socket (ctlserver.go). Off, nothing here runs.

// Profiles: dun has one mode, the default profile (lean mode; "lean" is an
// alias). The legacy profile was removed 2026-11-30 (docs/decisions.md
// "Legacy profile removed"): asking for it is an error. A session whose meta
// says legacy resumes in lean (LeanFor, legacyresume.go).
const (
	ProfileDefault = "default" // lean mode; "lean" is an alias
	ProfileLegacy  = "legacy"  // removed; only named to refuse it
)

// ErrLegacyRemoved is the refusal of every spelling of the legacy profile.
var ErrLegacyRemoved = fmt.Errorf("the legacy profile was removed (2026-11-30); dun has one mode: drop the flag")

// ProfileWanted resolves the session's profile. Order: --profile, --lean
// (--lean=false is refused), DUN_PROFILE, DUN_LEAN (0, false, off, no:
// refused; anything else set: default), then the default profile. Every
// spelling of legacy returns ErrLegacyRemoved. asked is false for the
// default alone. The flags are passed as set-and-value pairs (flag.Visit).
func ProfileWanted(profSet bool, prof string, leanSet, leanOn bool, envProfile, envLean string) (lean, asked bool, err error) {
	byName := func(n string) (bool, error) {
		switch strings.ToLower(strings.TrimSpace(n)) {
		case ProfileDefault, "lean":
			return true, nil
		case ProfileLegacy:
			return false, ErrLegacyRemoved
		}
		return false, fmt.Errorf("unknown profile %q: %s (or lean)", n, ProfileDefault)
	}
	switch {
	case profSet:
		lean, err = byName(prof)
		return lean, true, err
	case leanSet:
		if !leanOn {
			return false, true, ErrLegacyRemoved
		}
		return true, true, nil
	case strings.TrimSpace(envProfile) != "":
		lean, err = byName(envProfile)
		return lean, true, err
	}
	switch strings.ToLower(strings.TrimSpace(envLean)) {
	case "":
		return true, false, nil
	case "0", "false", "off", "no":
		return false, true, ErrLegacyRemoved
	}
	return true, true, nil
}

// ProfileName is the profile's name for a lean flag.
func ProfileName(lean bool) string {
	if lean {
		return ProfileDefault
	}
	return ProfileLegacy
}

// LeanFor is the session's lean mode: kept in its meta (SessionMeta.Lean).
// A session with history that started under legacy (meta Lean false) always
// moves to lean: its meta is rewritten (Lean, and FromLegacy for the next
// Start; legacyresume.go). A lean session stays lean. A new session (no
// history yet) takes on, and the choice is saved.
func LeanFor(root, id, sessionFile string, on, asked bool) (bool, error) {
	meta := LoadSessionMeta(root, id)
	if sessionHasHistory(sessionFile) {
		if !meta.Lean {
			meta.Lean, meta.FromLegacy = true, true
			if err := SaveSessionMeta(root, id, meta); err != nil {
				return false, err
			}
		}
		return true, nil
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

// leanConfig is lean mode's fixed settings, applied at Start: no asks
// ledger (a tool lean does not have). The nudges lean turns off (the asks
// line, the plan nudges) are its preset over the registry, leanNudges in
// nudges.go, applied wherever cfg.Lean is set. Off, nothing changes.
func leanConfig(cfg *Config) {
	if !cfg.Lean {
		return
	}
	cfg.NoAsks = true
}

// The lean system prompt (docs/lean.md "System prompt"): it replaces the
// default prompt whole, in lean mode only. Fixed text but for the exec
// start dir, so it keeps the provider's cache across sessions.
const (
	leanSystemHead = "You are dun, a coding agent. Be terse in thinking and in messages: no restating, no filler.\n"
	// The workflow line: research, plan, execute; interactive sessions add
	// a rule to ask only before external effects or a real fork.
	leanFlowAlone = "Work in order: research (read only what you need), plan (write every step with `dunctl plan add` before changing anything), execute (step by step). "
	leanFlowAsk   = "Work in order: research (read only what you need), plan (`dunctl plan add` for every step), execute (step by step). " +
		"Ask the user only before actions with external effects (pushing, publishing, sending, deleting or overwriting what you did not create, spending money) or when no option is clearly better; otherwise start. When you do ask, recommend one option; if none is clearly better, give each option's pros, cons, risks and your confidence. " +
		"Ask with `dunctl ask \"<question>\" --option A --option B --recommend A` (--multi: several picks) as the whole bash command; it prints the answer. "
	leanSystemTail = "Each step has done when, effort, and the risks you see. " +
		"Done when = a command in backticks (single-quote it in bash) that fails until the step is done; test behaviour, not that a file exists. " +
		"See `dunctl plan --help`, e.g. `dunctl plan add \"Fix X\" --effort medium --done-when '\x60go test ./x\x60 passes'`; the plan is the file $DUN_PLAN, which you may also edit. " +
		"Give well-defined steps to sub-agents (`dunctl agent run --step N`); do small steps yourself. " +
		"Think hard only on high-effort steps. " +
		"Skills: `dunctl skill ls`, `dunctl skill show <name>`. " +
		"Output is capped per reply: write a large file as a skeleton first, then fill it with {old, new} writes.\n" +
		"Finish the whole task; install what is missing. Back up given data before changing it. Before finishing, " +
		"run the task's checks against each requirement; keep working until they pass, or say which one cannot be met and why."
	// leanSystemConduct is the root's line under conduct (leanconduct.go).
	leanSystemConduct = "\nConductor mode: dun gives every ready step to a sub-agent; you do not work steps. Each report arrives with " +
		"dun's join of it (the check of done when, the files changed, deviations): close the step (`dunctl plan close N --account \"…\"`) " +
		"or send it back (`dunctl plan reopen N --reason \"…\"`). While sub-agents work, end your turn: their reports wake you. " +
		"When every step is closed, verify the goal."
	leanSystemChild = "You are a dun sub-agent: you work one step of another agent's plan. Be terse in thinking and in " +
		"messages: no restating, no filler. Do only that step. End your turn with your report against its done when: " +
		"what you did and how you checked it. To ask your parent, run `dunctl ask \"<question>\"` and end your turn."
	leanSystemClip = "\n\nA result over 20000 characters reaches you clipped to its start and end; the gap names the file " +
		"it was saved to, and read reads the rest. Do not claim to have seen the clipped part."
)

// leanSystem is a lean session's system prompt.
func (h *Harness) leanSystem() string {
	var sys string
	switch {
	case h.isChild():
		sys = leanSystemChild
	case h.cfg.NonInteractive:
		sys = leanSystemHead + leanFlowAlone + leanSystemTail
	default:
		sys = leanSystemHead + leanFlowAsk + leanSystemTail
	}
	if h.leanConductOn() {
		sys += leanSystemConduct
	}
	if h.cfg.Exec != nil {
		sys += execDirRule("bash", h.cfg.Exec)
	}
	sys += leanSystemClip
	sys += h.leanMemoryLine() // leanmemory.go
	sys += h.systemDeadline()
	sys += h.leanMCPSection() // the MCP servers, as they are now (leanmcp.go)
	if h.cfg.NonInteractive && !h.isChild() {
		sys += systemAlone
	}
	sys += h.cfg.SystemNote
	if r, _, _ := h.rulesBlock(false); r != "" {
		sys += r
	}
	sys += h.leanStanding() // the important notes, as the default set's (memories.go)
	return sys
}
