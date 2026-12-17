package harness

import (
	"fmt"
	"os"
	"strings"
)

// The default profile (docs/sessions.md, docs/decisions.md "Lean mode",
// its name until 2026-12-10): fixed at session start so the tool list and the system
// prompt never change mid-session (the prompt cache). The tools are bash,
// read and write; the plan is a Markdown file; plan and sub-agent operations
// are `dunctl plan …`, `dunctl agent …` and `dunctl ask` through bash, over
// the control socket (ctlserver.go).

// Profiles (docs/sessions.md "Profiles"): a session runs under one, by name,
// fixed when it starts (SessionMeta.Profile). default is the
// only one; a candidate for an A/B arm is a new name in profiles, whose
// behaviour reads the name ProfileFor returns. The legacy profile was
// removed (docs/decisions.md "Legacy profile removed", "The legacy profile
// is removed"): asking for it is an error; a session whose meta says legacy
// resumes under default (ProfileFor, legacyresume.go).
const (
	ProfileDefault = "default" // "lean", its name until 2026-12-10, is an alias
	profileLegacy  = "legacy"  // removed; named only to refuse it
)

// profiles maps every accepted name, aliases included, to its profile.
var profiles = map[string]string{ProfileDefault: ProfileDefault, "lean": ProfileDefault}

// ErrLegacyRemoved is the refusal of every spelling of the legacy profile.
var ErrLegacyRemoved = fmt.Errorf("the legacy profile was removed (2026-11-30); dun has one mode: drop the flag")

// ProfileNamed is the profile name n means: an alias resolved, case and
// space ignored. legacy is ErrLegacyRemoved; an unknown name is an error.
func ProfileNamed(n string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(n))
	if p, ok := profiles[k]; ok {
		return p, nil
	}
	if k == profileLegacy {
		return "", ErrLegacyRemoved
	}
	return "", fmt.Errorf("unknown profile %q: %s", n, ProfileDefault)
}

// ProfileWanted resolves the session's profile. Order: --profile, --lean
// (--lean=false is refused), DUN_PROFILE, DUN_LEAN (0, false, off, no:
// refused; anything else set: default), then the default profile. Every
// spelling of legacy returns ErrLegacyRemoved. asked is false for the
// default alone. The flags are passed as set-and-value pairs (flag.Visit).
func ProfileWanted(profSet bool, prof string, set, on bool, envProfile, env string) (name string, asked bool, err error) {
	switch {
	case profSet:
		name, err = ProfileNamed(prof)
		return name, true, err
	case set:
		if !on {
			return "", true, ErrLegacyRemoved
		}
		return ProfileDefault, true, nil
	case strings.TrimSpace(envProfile) != "":
		name, err = ProfileNamed(envProfile)
		return name, true, err
	}
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "":
		return ProfileDefault, false, nil
	case "0", "false", "off", "no":
		return "", true, ErrLegacyRemoved
	}
	return ProfileDefault, true, nil
}

// ProfileFor is the session's profile, kept in its meta. A new session (no
// history yet) takes want. A session with history keeps the one it started
// under; note says so when asked named another. One that started under
// legacy (meta NotLegacy false, no Profile) moves to default: the meta is
// rewritten and FromLegacy marked for the next Start (legacyresume.go). One
// whose profile has since gone moves to default, and note says so.
func ProfileFor(root, id, sessionFile, want string, asked bool) (name, note string, err error) {
	meta := LoadSessionMeta(root, id)
	save := func() error { return SaveSessionMeta(root, id, meta) }
	if !sessionHasHistory(sessionFile) {
		if meta.Profile != want || !meta.NotLegacy {
			meta.Profile, meta.NotLegacy = want, true
			return want, "", save()
		}
		return want, "", nil
	}
	switch {
	case !meta.NotLegacy && meta.Profile == "":
		meta.Profile, meta.NotLegacy, meta.FromLegacy = ProfileDefault, true, true
		return ProfileDefault, "", save()
	case meta.Profile == "":
		// NotLegacy, from before the meta kept a name (2026-11-28 to 2026-12-09).
		meta.Profile = ProfileDefault
		if err := save(); err != nil {
			return ProfileDefault, "", err
		}
	case profiles[meta.Profile] != meta.Profile:
		gone := meta.Profile
		meta.Profile, meta.NotLegacy = ProfileDefault, true
		return ProfileDefault, fmt.Sprintf("profile %s was removed; this session continues under %s", gone, ProfileDefault), save()
	}
	if asked && want != meta.Profile {
		note = fmt.Sprintf("this session runs under profile %s, fixed when it started; %s is not applied", meta.Profile, want)
	}
	return meta.Profile, note, nil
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

// The system prompt (docs/sessions.md "System prompt"): it replaces the
// default prompt whole only. Fixed text but for the exec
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
	// v8 (built in 2026-12-08, Carl: "we like the latest prompt"): the held
	// set (14 tasks x 3, Qwen4-35B-A3B) scored 24-26/42 against the earlier
	// text's 20/42 on the same tree, and 31/42 with reasoning replay on. It
	// shortens the request line, adds "your messages are your memory", and
	// asks for a script refined and rerun over steps repeated by hand. The
	// interactive ask rule is unchanged. History of the older wording above.
	systemHead = "You are dun, a coding agent. Be terse in thinking and in messages: no restating, no filler. " +
		"Your messages are your memory between steps: when thinking settles something, state it in one line.\n"
	requests = "Judge each request: answer a question; adjust the work in progress for a change of direction; do a task. " +
		"Do small steps yourself. Only when a task splits into parts that can each be checked alone, write them as steps in $DUN_PLAN (format in its header); " +
		"`dunctl plan go` hands steps with an effort to agents.\n"
	flowAlone = requests
	flowAsk   = requests +
		"Ask the user only before actions with external effects (pushing, publishing, sending, deleting or overwriting what you did not create, spending money) or when no option is clearly better; otherwise start. When you do ask, recommend one option and give each option its tradeoff (pros, cons, risks) in a --detail. " +
		"Ask with `dunctl ask \"<question>\" --option A --detail \"<tradeoff>\" --option B --detail \"<tradeoff>\" --recommend A` (--multi: several picks), one question per call, as the whole bash command; it prints the answer.\n"
	systemTail = "Read a file whole, once, rather than in slices; reread only what changed. Batch related commands into one call.\n" +
		"Prefer a script you refine and rerun over repeating steps by hand: when output needs another pass, fix the script, not the output. " +
		"Finish the whole task. Prefer what is already installed; install what you need to get unblocked. Be careful with unrecoverable data. " +
		"Check each requirement the way it will be used; keep working until it passes, or say which cannot be met and why. " +
		"Leave the deliverable holding only what was asked for; keep tooling that is worth reusing out of its way and say where it is.\n" +
		"Skills: `dunctl skill ls`, `dunctl skill show <name>`."
	// systemConduct is the root's line under conduct (conduct.go).
	systemConduct = "\nConductor mode: dun gives every ready step to a sub-agent; you do not work steps. Each report arrives with " +
		"dun's join of it (the check of done when, the files changed, deviations): close the step (`dunctl plan close N --account \"…\"`) " +
		"or send it back (`dunctl plan reopen N --reason \"…\"`). While sub-agents work, end your turn: their reports wake you. " +
		"When every step is closed, verify the goal."
	systemChild = "You are a dun sub-agent: you work one step of another agent's plan. Be terse in thinking and in " +
		"messages: no restating, no filler. Do only that step. End your turn with your report against its done when: " +
		"what you did and how you checked it. To ask your parent, run `dunctl ask \"<question>\"` and end your turn."
	// The recap clause (i_1m99g3s3m9qw91121yv5f0, improvement 1, approved
	// 2026-12-07): a session that never got a [session] note did not know
	// `dunctl recap` existed, and one that did got it only after the window
	// had filled. Named here, with when (old output no longer needed) and the
	// socket's 8000-char cap (recapctl.go recapSummaryMax), so the summary
	// is written short the first time instead of being refused.
	systemClip = "\n\nA result over 20000 characters reaches you clipped to its start and end; the gap names the file " +
		"it was saved to, and read reads the rest. Do not claim to have seen the clipped part. " +
		"When output you no longer need verbatim fills your context, run `dunctl recap` with a short summary on stdin " +
		"(the conclusions and what is true now, under 8000 characters): this turn's calls are replaced by it, each left as a one-line stub."
)

// The lines for the person watching (Carl 2026-12-11: "we don't want to
// prefix it, it can just be '# I should check the logs'"): a thinking step
// opens with a plain Markdown heading, which the TUI folds the thought to
// (tui thinkTitle), and each tool call carries title_for_user, the call's line
// (titleforuser.go). Only where a person watches: not a sub-agent (its words go
// to its parent), not --non-interactive, not --worker (its replies go to
// another model). The title_for_user sentence only while the field is offered.
const (
	systemThinkHeads = "\n\nWhile you think, open each step with a heading line for the person watching, " +
		"`# <what you are doing, in a few words>`; it belongs in your thinking, not your reply."
	systemTitleForUser = " Fill each tool call's " + showField + " the same way: one plain line, no # or prefix."
)

// watchLines are systemThinkHeads and, while title_for_user is offered,
// systemTitleForUser; "" for a session no person watches.
func (h *Harness) watchLines() string {
	if h.isChild() || h.cfg.NonInteractive || h.cfg.Worker {
		return ""
	}
	s := systemThinkHeads
	if h.showOn() {
		s += systemTitleForUser
	}
	return s
}

// system is a session's system prompt.
func (h *Harness) system() string {
	var sys string
	switch {
	case h.isChild():
		sys = h.core(systemChild, true)
	case h.cfg.NonInteractive:
		sys = h.core(systemHead+flowAlone+systemTail, false)
	default:
		sys = h.core(systemHead+flowAsk+systemTail, false)
	}
	sys += h.watchLines()
	// A plan or task owner's purpose and strategies: fixed from the spawn
	// on, so the prefix stays cache-stable and a compaction cannot drop it
	// (planspawn.go ownerSection).
	sys += h.ownerSection()
	if h.conductOn() {
		sys += systemConduct
	}
	if h.cfg.Exec != nil {
		sys += execDirRule("bash", h.cfg.Exec)
	}
	sys += systemClip
	sys += h.memoryLine() // memoryctl.go
	sys += h.searchLine() // search.go
	sys += h.systemDeadline()
	sys += h.mCPSection() // the MCP servers, as they are now (mcpctl.go)
	if h.cfg.NonInteractive && !h.isChild() {
		sys += systemAlone
	}
	sys += h.cfg.SystemNote
	if r, _, _ := h.rulesBlock(false); r != "" {
		sys += r
	}
	sys += h.standing()  // the important notes, as the default set's (memories.go)
	sys += h.wornBlock() // the skills the session wears (skillwear.go)
	return sys
}
