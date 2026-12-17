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
//     nudges, tracked steps and sub-agents doing the churn. Its section is
//     a placeholder until the modes plan fills it in.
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

// taskDriverSection is task-driver's part of the system prompt. A
// placeholder: the modes plan's builder fills it in (the modes, the
// principles, the tracked steps), and the nudges that go with it.
const taskDriverSection = "\n\nWork style: task-driver. Track the work as steps in the plan, and hand the steps that churn to sub-agents."

// Section is profile p's part of a system prompt: "" for vanilla (and an
// unknown name). It is fixed text, so the prompt keeps its cache.
func Section(p string) string {
	if n, _ := Named(p); n == TaskDriver {
		return taskDriverSection
	}
	return ""
}
