// Package outbox is the outbox's toggle (Carl 2026-12-17; docs/modes-plan.md
// "What the harness enforces"). The outbox is only a rule in the prompt
// (plansvc OutboxSection): what publishes as the person is proposed first
// (the generic propose tool: artifacts for a use) and published as they
// approved it. A person turns it on or off, "some people don't care". It is
// fixed when a session starts, as its profile is, so the prompt keeps its
// cache, and it combines with any work-style profile. Nothing refuses a
// call: what is protected is the approval itself (plansvc propose.go).
package outbox

import "strings"

// Parse reads an on/off value: on, true, yes, 1 and off, false, no, 0
// (case and space ignored); ok false for anything else.
func Parse(v string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "true", "yes", "1":
		return true, true
	case "off", "false", "no", "0":
		return false, true
	}
	return false, false
}

// Word is on's word: "on" or "off".
func Word(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// Default is the outbox's setting when a session names none: configured
// (the person's config key) when set, else off.
func Default(configured *bool) bool {
	return configured != nil && *configured
}
