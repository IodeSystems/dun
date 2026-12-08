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
//
// TB2.0 official, 2026-12-06 (same model, 4x time): "install a required one
// that is missing" still let dun's graded script import what it had installed
// (openssl-selfsigned-cert 0/3, pi 2/2), and "before changing it" did not
// cover a probe that destroys the input (db-wal-recovery: sqlite3 opened on the
// database dropped its damaged WAL, in dun and in pi). With "the result must
// run without it" and "before running anything on it": 2/2 on both, and no
// change on the 10-task set (16/20 against 16/20).
const (
	leanSystemHead = "You are dun, a coding agent. Be terse in thinking and in messages: no restating, no filler.\n"
	// The request line (USER 2026-12-05): the model judges each request
	// itself — a question, a clarification of the work in progress, or a task
	// it does whole or splits into steps — instead of a standing research,
	// plan, execute order that had every task planned and "Do small steps
	// yourself" undoing it for the small ones. The plan's format and commands
	// are in the plan file's header (leanplan.Header), read when planning.
	// Interactive sessions add the rule to ask only before external effects
	// or a real fork.
	leanRequests = "Judge each request before acting on it. " +
		"A question: answer it, investigating only as far as the answer needs. " +
		"A clarification or change of direction: change the work in progress to match; edit the affected steps in $DUN_PLAN, and the agents working on them are told. " +
		"A task: research only what you need, then decide. If it is one piece, do it. " +
		"If it splits into parts that can each be checked on their own, write them as steps in $DUN_PLAN (format in its header) before changing anything.\n" +
		"A step with an effort goes to an agent when you run `dunctl plan go`: give one to a step that does not depend on the others, or that needs much trial and error. " +
		"A step with no effort is yours. Think hard only where the work is hard.\n"
	leanFlowAlone = leanRequests
	leanFlowAsk   = leanRequests +
		"Ask the user only before actions with external effects (pushing, publishing, sending, deleting or overwriting what you did not create, spending money) or when no option is clearly better; otherwise start. When you do ask, recommend one option; if none is clearly better, give each option's pros, cons, risks and your confidence. " +
		"Ask with `dunctl ask \"<question>\" --option A --option B --recommend A` (--multi: several picks) as the whole bash command; it prints the answer.\n"
	leanSystemTail = "Finish the whole task: prefer the tools and libraries already available. " +
		"What you install helps you work, but the result must run without it unless the task asks for the install. " +
		"Back up given data before running anything on it. Before finishing, " +
		"run the task's checks against each requirement; keep working until they pass, or say which one cannot be met and why. " +
		"Leave the result clean and clear of intermediary artifacts: " +
		"remove builds, probes and scratch files you made that the task did not ask for.\n" +
		"Skills: `dunctl skill ls`, `dunctl skill show <name>`."
	// leanSystemConduct is the root's line under conduct (leanconduct.go).
	leanSystemConduct = "\nConductor mode: dun gives every ready step to a sub-agent; you do not work steps. Each report arrives with " +
		"dun's join of it (the check of done when, the files changed, deviations): close the step (`dunctl plan close N --account \"…\"`) " +
		"or send it back (`dunctl plan reopen N --reason \"…\"`). While sub-agents work, end your turn: their reports wake you. " +
		"When every step is closed, verify the goal."
	leanSystemChild = "You are a dun sub-agent: you work one step of another agent's plan. Be terse in thinking and in " +
		"messages: no restating, no filler. Do only that step. End your turn with your report against its done when: " +
		"what you did and how you checked it. To ask your parent, run `dunctl ask \"<question>\"` and end your turn."
	// The recap clause (i_1m99g3s3m9qw91121yv5f0, improvement 1, approved
	// 2026-12-07): a session that never got a [session] note did not know
	// `dunctl recap` existed, and one that did got it only after the window
	// had filled. Named here, with when (old output no longer needed) and the
	// socket's 8000-char cap (leanrecap.go recapSummaryMax), so the summary
	// is written short the first time instead of being refused.
	leanSystemClip = "\n\nA result over 20000 characters reaches you clipped to its start and end; the gap names the file " +
		"it was saved to, and read reads the rest. Do not claim to have seen the clipped part. " +
		"When output you no longer need verbatim fills your context, run `dunctl recap` with a short summary on stdin " +
		"(the conclusions and what is true now, under 8000 characters): this turn's calls are replaced by it, each left as a one-line stub."
)

// leanSystem is a lean session's system prompt.
func (h *Harness) leanSystem() string {
	var sys string
	switch {
	case h.isChild():
		sys = h.leanCore(leanSystemChild, true)
	case h.cfg.NonInteractive:
		sys = h.leanCore(leanSystemHead+leanFlowAlone+leanSystemTail, false)
	default:
		sys = h.leanCore(leanSystemHead+leanFlowAsk+leanSystemTail, false)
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
