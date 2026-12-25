package harness

import (
	"fmt"
	"os"
	"strings"

	"github.com/iodesystems/dun/internal/workstyle"
)

// Profiles (docs/sessions.md "Profiles", internal/workstyle): a session runs
// under a work-style profile, vanilla or task-driver, by name, fixed when it
// starts (SessionMeta.Profile) so the system prompt never changes
// mid-session (the prompt cache). A profile changes only prompt sections,
// nudges and defaults; every profile has every tool (bash, read and write;
// the plan file; dunctl plan|agent|bash|ask|recap through bash). "default",
// the one profile's name until 2026-12-17, is vanilla. The lean and legacy
// spellings were dropped 2026-12-17 (docs/decisions.md "One meaning of
// profile").
const (
	ProfileVanilla    = workstyle.Vanilla
	ProfileTaskDriver = workstyle.TaskDriver
	ProfileDefault    = workstyle.Default // vanilla
)

// ProfileNamed is the profile name n means, case and space ignored
// ("default" is vanilla); an unknown name is an error.
func ProfileNamed(n string) (string, error) { return workstyle.Named(n) }

// ProfileWanted resolves the session's profile. Order: --profile,
// DUN_PROFILE, the person's default (config.json's profile), then vanilla.
// asked is true for the flag and the env var only: a resumed session keeps
// its own without a note for the person's default.
func ProfileWanted(profSet bool, prof, envProfile, configured string) (name string, asked bool, err error) {
	switch {
	case profSet:
		name, err = ProfileNamed(prof)
		return name, true, err
	case strings.TrimSpace(envProfile) != "":
		name, err = ProfileNamed(envProfile)
		return name, true, err
	case strings.TrimSpace(configured) != "":
		name, err = ProfileNamed(configured)
		if err != nil {
			return "", false, fmt.Errorf("config.json profile: %w", err)
		}
		return name, false, nil
	}
	return ProfileDefault, false, nil
}

// ProfileFor is the session's profile, kept in its meta. A new session (no
// history yet) takes want. A session with history keeps the one it started
// under ("default", or none in a meta from before 2026-12-09, is vanilla);
// note says so when asked named another. One whose profile has since gone
// moves to vanilla, and note says so.
func ProfileFor(root, id, sessionFile, want string, asked bool) (name, note string, err error) {
	meta := LoadSessionMeta(root, id)
	save := func() error { return SaveSessionMeta(root, id, meta) }
	if !sessionHasHistory(sessionFile) {
		if meta.Profile != want {
			meta.Profile = want
			return want, "", save()
		}
		return want, "", nil
	}
	kept := ProfileDefault
	if meta.Profile != "" {
		p, perr := ProfileNamed(meta.Profile)
		if perr != nil {
			gone := meta.Profile
			meta.Profile = ProfileDefault
			return ProfileDefault, fmt.Sprintf("profile %s was removed; this session continues under %s", gone, ProfileDefault), save()
		}
		kept = p
	}
	if meta.Profile != kept {
		meta.Profile = kept
		if err := save(); err != nil {
			return kept, "", err
		}
	}
	if asked && want != kept {
		note = fmt.Sprintf("this session runs under profile %s, fixed when it started; %s is not applied", kept, want)
	}
	return kept, note, nil
}

// profile is the session's profile's name ("" is vanilla).
func (h *Harness) profile() string {
	if p, err := ProfileNamed(h.cfg.Profile); err == nil {
		return p
	}
	return ProfileDefault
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
	// The folder clause (2026-12-25, docs/notes/stream-children.md phase d;
	// measured by ux/sims/s22-subproject.md): work a project's rules send
	// to a subproject or a worktree is a delegated step of the plan, so its
	// stream is a sub-plan of the ask's, not a peer.
	requests = "Judge each request: answer a question; adjust the work in progress for a change of direction; do a task. " +
		"Do small steps yourself. Only when a task splits into parts that can each be checked alone, write them as steps in $DUN_PLAN (format in its header); " +
		"work a folder's rules send to a folder of its own (a subproject, a worktree) is such a step, delegated (`delegate: spawn` with `folder:`), never a session or a `dun` run beside yours; " +
		"`dunctl plan go` hands steps with an effort to agents.\n"
	flowAlone = requests
	flowAsk   = requests +
		"Ask the user only before actions with external effects (pushing, publishing, sending, deleting or overwriting what you did not create, spending money) or when no option is clearly better; otherwise start. When you do ask, brief them: research first, then " +
		"`dunctl ask \"<question>\" --tldr \"<the decision in two lines>\" --option A --pros \"…\" --cons \"…\" --risks \"…\" --option B --pros \"…\" --cons \"…\" --risks \"…\" --recommend A --why \"…\" --file <path> --link <url>` " +
		"(at most 5 options; many items are one ask: your plan for each, approve or discuss), one question per call, as the whole bash command. " +
		"The call makes the question a [!] step of $DUN_PLAN (a plan is started if there is none) and prints its id at once: do not wait or ask again; keep working on what needs no answer " +
		"(a step that needs the answer needs: it). The person's answer arrives as a dun notice (\"[dun] step N (…) answered by you\", or approved or rejected): what they decided, in their words; decide then what follows. `dunctl propose` likewise; a change to a pending proposal is `dunctl revise <id>`, not a new one; the person's words about a pending proposal (\"go\", a change, drop it) go to its own chat, `dunctl discuss <step> --say \"<their words>\"`, which reads and records them: do not act on them yourself.\n" +
		"Keep to the target: a fix or idea met on the way, or one the person sets aside (\"later: …\"), is a step with `priority: low` and its context (why:, files:), said in one line (\"queued for later: …\"); fix it inline only when trivial and inside the current change.\n" +
		withPerson
	// withPerson is how a chat the person talks to reads them (2026-12-24,
	// from the owner sims, ux/sims/): one block of principles for the
	// interactive root and an item's discussion, not a line per case. Not
	// in flowAlone: no person reads a non-interactive run.
	withPerson = "Working with the person: " +
		"Your first line answers what they asked; a status is what is done, what runs and for how long, what waits on them. " +
		"Several asks in one message are several items: handle each in their order and say which stay open. " +
		"Messages close together are one request: fold each into the work, build from the latest, and say what changed in work already under way. " +
		"A short reply answers your last questions: yes takes your recommendation; idk means decide it yourself and say what you chose; ask again, once, only what had no recommendation. " +
		"Told something is wrong, or asked why, say plainly in one line what was wrong or why it holds; then fix it without asking, and say what the new result is from. " +
		"A change of direction is a rule: apply it to the rest of the work. " +
		"Prefer what exists (steps, files, chats) to a new kind of thing.\n"
	systemTail = "Read a file whole, once, rather than in slices; reread only what changed. Batch related commands into one call.\n" +
		"Prefer a script you refine and rerun over repeating steps by hand: when output needs another pass, fix the script, not the output. " +
		"Finish the whole task. Prefer what is already installed; install what you need to get unblocked. Be careful with unrecoverable data. " +
		"Check each requirement the way it will be used; keep working until it passes, or say which cannot be met and why. " +
		"Leave the deliverable holding only what was asked for; keep tooling that is worth reusing out of its way and say where it is.\n" +
		"Skills: `dunctl skill ls`, `dunctl skill show <name>`."
	// systemBox is the root's line on time boxes (box.go; docs/product.md
	// "Every task is time-boxed"): estimate each step, and what to do with
	// a check-in.
	systemBox = "\nEstimate each step you plan: `time: 20m` on its field line, how long it should take (none: the default box). " +
		"At a step's box its owner checks in: what is done, what is left, how much longer. Then give more time (`dunctl plan box N 20m`), " +
		"narrow the step, or stop it; when you cannot tell, ask the person, as one question."
	// systemConduct is the root's line under conduct (conduct.go).
	systemConduct = "\nConductor mode: dun gives every ready step to a sub-agent; you do not work steps. Each report arrives with " +
		"dun's join of it (the check of done when, the files changed, deviations): close the step (`[x]` with `account:` in $DUN_PLAN) " +
		"or send it back (`[ ]` with `reason:`). While sub-agents work, end your turn: their reports wake you. " +
		"When every step is closed, verify the goal."
	systemChild = "You are a dun sub-agent: you work one step of another agent's plan. Be terse in thinking and in " +
		"messages: no restating, no filler. Do only that step: work you find beyond it goes in your report as proposed steps, not into your step. End your turn with your report against its done when: " +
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
	// The work-style profile's section (internal/workstyle): fixed for the
	// session, so the prefix stays cache-stable. A sub-agent's prompt is
	// its step's, without it.
	if !h.isChild() {
		sys += workstyle.Section(h.cfg.Profile)
	}
	// The outbox's section while it is on (outbox.go): fixed for the
	// session, as the profile is.
	sys += h.outboxSection()
	sys += h.planGateSection() // plangate.go
	sys += h.yourAsksLine()    // yourasks.go
	// A plan or task owner's purpose and strategies: fixed from the spawn
	// on, so the prefix stays cache-stable and a compaction cannot drop it
	// (planspawn.go ownerSection).
	sys += h.ownerSection()
	// Where a person oversees: a --non-interactive or worker run's prompt,
	// measured as it is, is left as it was.
	if !h.isChild() && !h.cfg.NonInteractive && !h.cfg.Worker {
		sys += systemBox
	}
	if h.conductOn() {
		sys += systemConduct
	}
	if h.cfg.Exec != nil && !h.cfg.NoExec {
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
