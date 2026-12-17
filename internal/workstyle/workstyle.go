// Package workstyle is a session's work-style profile (Carl 2026-12-17;
// docs/modes-plan.md "A profile, selected", docs/sessions.md "Profiles"):
// the one thing "profile" names in dun. A session starts under one, fixed
// for the session so the system prompt never changes in it (the prompt
// cache). A profile changes only prompt sections, nudges and defaults; it
// never disables a feature: the tools, the plan file, asks and sub-agents
// are there in every profile.
//
//   - vanilla: no additions, the plain agent. A session from before the
//     profiles were named (its meta says "default") is vanilla.
//   - task-driver: the modes and principles in the system prompt, the
//     nudges (harness/taskdriver.go), tracked steps and sub-agents doing
//     the churn. Its modes are ACP session modes (Modes).
//
// dun's engine puts the section in its system prompt (harness/profiles.go);
// dun-acp's gateway puts it in any other agent's instructions and in its
// built-in MCP server's (acpgw/profilemeta.go). The person's default is
// config.json's profile; a desk picks one per new session.
package workstyle

import (
	"fmt"
	"strings"
)

// The profiles.
const (
	Vanilla    = "vanilla"
	TaskDriver = "task-driver"
)

// Default is the profile when nothing names one.
const Default = Vanilla

// Names are the profiles, in the order a choice offers them.
var Names = []string{Vanilla, TaskDriver}

// oldNames are the names a session's meta or an engine flag may still
// carry: "default", the one profile's name until 2026-12-17.
// Deprecated: name vanilla.
var oldNames = map[string]string{"default": Vanilla}

// Named is the profile n means, case and space ignored, an old name
// resolved; an unknown name is an error.
func Named(n string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(n))
	for _, p := range Names {
		if k == p {
			return p, nil
		}
	}
	if p, ok := oldNames[k]; ok {
		return p, nil
	}
	return "", fmt.Errorf("unknown profile %q: %s", n, strings.Join(Names, " or "))
}

// Known reports whether n is a profile's name (an old one too).
func Known(n string) bool {
	_, err := Named(n)
	return err == nil
}

// taskDriverSection is task-driver's part of the system prompt: the
// modes and the nine principles (eight of docs/modes-plan.md, and a
// watch follows the outcome: docs/decisions.md), each with one
// example. Kept under 2048 characters (some clients cut instructions
// there; TestSectionSize). Irreversible actions are the prompt's judgment
// (principle 6), not a gate: the hard gates are the outbox, the budgets
// and no sub-agents from sub-agents.
const taskDriverSection = "\n\nWork style: task-driver. " + modeLine + "\n" + principles

// modeLine is dun's: its modes and the verb that switches them. Another
// agent's modes are its own (GatewaySection leaves the line out).
const modeLine = "Your mode says what you are doing (a hint; nothing is hidden by it): " +
	"research, thesis (shaping the plan), grilling (testing it), execute. Switch with `dunctl mode <name>`."

// principles are the nine, in dun's words (dunctlOnly: the parts another
// agent has no verb for).
const principles = "1. Keep the conversation clear: a quick lookup is yours, one or two calls; anything bigger goes to a probe sub-agent " +
	"(a plan step, then `dunctl agent run N`) that brings back only the conclusion. \"Where is X defined?\" is a grep; \"how does auth work?\" is a probe.\n" +
	"2. Offer a plan, don't impose one: \"the build is flaky\" gets one \"want me to plan that?\"; \"should we cache it?\" gets a researched answer.\n" +
	"3. Size it before you plan it: \"build a phone\" gets the smallest useful slice offered first; the whole arc goes in phases.\n" +
	"4. Grill yourself first, then talk: settle what the code, the docs or a probe can. Raise the rest with what you checked, links, " +
	"your pick and how sure you are: \"read a.go and the docs; B, fairly sure\". A question left open when the person goes becomes an ask.\n" +
	"5. Respect \"just do it\": skip the questions. If it grows past a few steps or hits a real blocker, say so once and offer to track it " +
	"(a step marked `track: <title>`).\n" +
	"6. Irreversible is a judgment call: asked for, plainly or by clear implication, do it; else confirm in one line. " +
	"Prefer the cheap reversible route: a branch over in-place edits, trash over delete.\n" +
	"7. Execute doesn't silently re-think: a deviation that changes what is done goes to the plan's owner as a question in its chat; " +
	"a wait on someone outside is just a blocked step.\n" +
	"8. Read the person, not keywords: \"obviously\" or \"duh\" means stop asking the obvious. The latest clear steer wins; " +
	"when unclear, state your working assumption in one line: \"Assuming staging, not prod.\"\n" +
	"9. A tracked step names the outcome; its watch is just how you check it. Same outcome, new thing: retarget the watch, " +
	"note it in the step, one-line FYI. Changed outcome: ask (track the new one, or stop). Abandoned: drop it with an account. " +
	"\"PR 212 split into 230 and 231\" is a retarget."

// Section is profile p's part of dun's system prompt: "" for vanilla
// (and an unknown name). It is fixed text, so the prompt keeps its cache.
func Section(p string) string {
	if n, _ := Named(p); n == TaskDriver {
		return taskDriverSection
	}
	return ""
}

// dunctlOnly takes out what names a dunctl verb another agent lacks.
var dunctlOnly = strings.NewReplacer(" (a plan step, then `dunctl agent run N`)", "")

// GatewaySection is Section for an agent other than dun (the gateway puts
// it in its instructions): the principles without dun's mode line and
// verbs; the agent's own modes, if any, are its own.
func GatewaySection(p string) string {
	if n, _ := Named(p); n == TaskDriver {
		return "\n\nWork style: task-driver.\n" + dunctlOnly.Replace(principles)
	}
	return ""
}

// Mode is one of a profile's modes (docs/modes-plan.md "Modes"): what the
// agent is doing, not what it may do. A hint kept in the session's state:
// nothing is hidden or refused by it.
type Mode struct {
	ID, Name, Desc string
}

// The task-driver modes, in the order a picker offers them; the first is
// a new session's.
var taskDriverModes = []Mode{
	{ID: "research", Name: "Research", Desc: "finding out: reading, probing, answering"},
	{ID: "thesis", Name: "Thesis", Desc: "shaping the plan and talking it through"},
	{ID: "grilling", Name: "Grilling", Desc: "testing the plan: open questions, risks"},
	{ID: "execute", Name: "Execute", Desc: "carrying the plan out"},
}

// Modes are profile p's modes: none for vanilla (and an unknown name).
func Modes(p string) []Mode {
	if n, _ := Named(p); n == TaskDriver {
		return taskDriverModes
	}
	return nil
}

// DefaultMode is profile p's first mode, "" with none.
func DefaultMode(p string) string {
	if ms := Modes(p); len(ms) > 0 {
		return ms[0].ID
	}
	return ""
}

// ModeNamed is the mode of profile p that n names (case and space
// ignored); an error names the profile's modes, or says it has none.
func ModeNamed(p, n string) (string, error) {
	ms := Modes(p)
	if len(ms) == 0 {
		name, _ := Named(p)
		if name == "" {
			name = Default
		}
		return "", fmt.Errorf("this session's profile (%s) has no modes: they are task-driver's", name)
	}
	k := strings.ToLower(strings.TrimSpace(n))
	ids := make([]string, len(ms))
	for i, m := range ms {
		if k == m.ID {
			return m.ID, nil
		}
		ids[i] = m.ID
	}
	return "", fmt.Errorf("unknown mode %q: %s", n, strings.Join(ids, ", "))
}

// Principles are task-driver's nine principles, as its prompt section
// has them: Principles()[0] is principle 1. The transcript checker
// (internal/transcheck) judges turns against them.
func Principles() []string { return strings.Split(principles, "\n") }
