package main

import "strings"

// The core flow (ux/goals/budgets.md, phase 0's budgets): on the empty
// fixture, a new ask in ~/drafts plans, a step runs, it asks the person to
// approve the note, and once approved the last step runs and the ask is
// finished. Every kind of change the budgets time happens on the way: a
// plan imported, a step marked, a question asked, turns ending.
const (
	coreRequest = "plan and write a welcome note for drafts"
	corePlan    = "dunctl plan import - <<'EOF'\n# Plan: A welcome note for drafts\n\n" +
		"## 1 [ ] Read what is in drafts\ndone when: the README is read\n\n" +
		"## 2 [ ] Write the welcome note\nneeds: 1\nfiles: welcome.md\ndone when: welcome.md greets a reader\nEOF"
	coreStep1 = "## 1 [x] Read what is in drafts\ndone when: the README is read\naccount: drafts holds only its README, which says nothing is here yet."
	coreStep2 = "## 2 [x] Write the welcome note\nneeds: 1\nfiles: welcome.md\ndone when: welcome.md greets a reader\naccount: welcome.md greets a reader and says what drafts is for."
	coreNote  = "# Welcome\n\nThis folder holds drafts: ideas before they are ready. Add one as a file; nothing here is final.\n"
	coreUse   = "the welcome note for drafts"
	// What the main agent says at the ends of its turns: each long and
	// its own, so the budget can find it on the screen (and with no
	// "Approve" in it: a script waits for that button).
	coreAsked    = "I read drafts and proposed welcome.md, a short welcome note. Once you say yes I write it; nothing is written until then."
	coreFinished = "Finished: welcome.md is written, the plan's two steps are done and nothing else waits on you."
)

// coreFlow answers the core flow's main session; ok false leaves the turn
// to the rest (a notice is playReply's).
func coreFlow(req chatRequest) (reply, call, args string, ok bool) {
	role, text := lastMessage(req)
	low := strings.ToLower(text)
	writes := toolResults(req, "wrote the plan")
	switch {
	case role == "user" && strings.TrimRight(strings.TrimSpace(low), ".?!") == coreRequest:
		return bashCall(req, corePlan, 0)
	case role == "tool" && strings.Contains(low, "imported"):
		return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "1", "content": coreStep1})
	case role == "tool" && strings.Contains(low, "wrote the plan") && writes == 1 && !ranPrefix(req, "dunctl propose"):
		return bashCall(req, "dunctl propose --name welcome.md --text "+shq(strings.TrimSpace(coreNote))+" --use "+shq(coreUse)+
			" --why "+shq("you asked for a welcome note")+" --tldr "+shq("A three-line welcome note for drafts.")+
			" --risks "+shq("none: a new file, nothing else changes"), 0)
	case role == "tool" && strings.Contains(low, "added as step"):
		return say(coreAsked)
	case role == "user" && strings.Contains(low, "approved by you") && strings.Contains(low, coreUse):
		return writeCall(req, map[string]any{"path": "welcome.md", "content": coreNote})
	case role == "tool" && strings.Contains(low, "wrote welcome.md"):
		return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "2", "content": coreStep2})
	case role == "tool" && strings.Contains(low, "wrote the plan") && writes >= 2:
		return say(coreFinished)
	}
	return "", "", "", false
}
