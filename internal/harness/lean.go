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

// The lean system prompt (docs/lean.md "System prompt"): it replaces the
// default prompt whole, in lean mode only. Fixed text but for the exec
// start dir, so it keeps the provider's cache across sessions.
//
// The finish line's hygiene (USER 2026-12-05: "prefer available tools unless
// significantly required, and ensure that results are clean and clear of
// intermediary artifacts"). Measured on TB2.0, Qwen4-35B-A3B medium, with the
// old default prompt's "a missing tool or package is yours to install": dun
// pip-installed a library into a check script the grader then ran without it
// (openssl-selfsigned-cert, 0/2; 60% across harnesses), and "running it where
// it can run" had it build the polyglot's binary beside the one file asked for
// (polyglot-c-py, 0/3; 98% across harnesses). A required interpreter is still
// installed, not given up on.
const (
	leanSystemHead = "You are dun, a coding agent. Be terse in thinking and in messages: no restating, no filler.\n"
	// The workflow line: research, plan, execute; interactive sessions add
	// a rule to ask only before external effects or a real fork.
	leanFlowAlone = "Work in order: research (read only what you need), plan (write every step into $DUN_PLAN before changing anything), execute (step by step). "
	leanFlowAsk   = "Work in order: research (read only what you need), plan (every step into $DUN_PLAN), execute (step by step). " +
		"Ask the user only before actions with external effects (pushing, publishing, sending, deleting or overwriting what you did not create, spending money) or when no option is clearly better; otherwise start. When you do ask, recommend one option; if none is clearly better, give each option's pros, cons, risks and your confidence. " +
		"Ask with `dunctl ask \"<question>\" --option A --option B --recommend A` (--multi: several picks) as the whole bash command; it prints the answer. "
	leanSystemTail = "Each step has done when, effort, and the risks you see. " +
		"Done when = a command in backticks that fails until the step is done (done when: `go test ./x` passes); test behaviour, not that a file exists. " +
		"Edit $DUN_PLAN (format in its header) to add, change, start [>] or block [!] steps; `dunctl plan close|drop|reopen N` finishes, drops or reopens one. " +
		"`dunctl plan go` gives the ready steps that have an effort to sub-agents, up to agents.max (`dunctl plan set-agent-max <n>`); write needs: and files: so it knows which steps may run together, else it starts one at a time (one step: `dunctl agent run --step N`); effort is 1.0-3.9 (integer the child's tier, decimal its thinking level; low 1.5, medium 2.5, high 3.5). " +
		"Writing effort or owner starts nothing; owner is dun's, never write it. Do small steps yourself. " +
		"Think hard only on high-effort steps. " +
		"Skills: `dunctl skill ls`, `dunctl skill show <name>`. " +
		"Output is capped per reply: write a large file as a skeleton first, then fill it with {old, new} writes.\n" +
		"Finish the whole task: prefer the tools and libraries already available unless a new one is significantly required; install a required one that is missing. " +
		"Back up given data before changing it. Before finishing, " +
		"run the task's checks against each requirement; keep working until they pass, or say which one cannot be met and why. " +
		"Leave the result clean and clear of intermediary artifacts: build and test outside the directories the result goes in, " +
		"and remove builds, probes and scratch files you made that the task did not ask for."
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
	sys += h.leanSearchLine() // leansearch.go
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
