package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// The desk's other walks (ux/walks/desk-proposals.json, desk-subagents,
// desk-plans, desk-artifacts): Sam's request for each starts its own
// flow, told apart by its words, and each turn after it is told by the
// last message (a tool's result, dund's notice) and, where one flow says
// the same thing twice, by what the conversation already holds. Each is
// what a model would do with dun's tools as the ux container offers them
// (bash, read, write): dunctl propose, a plan imported and kept with
// write, a sub-agent started on a plan step, a plan's living artifact.

// The person's requests, word for word as the walks type them (lower case).
const (
	propRequest  = "write the release note for friday"
	subRequest   = "have someone check the readme and go.mod while i look at the code"
	planRequest  = "plan friday's release and work through it"
	artRequest   = "keep a page of what goes out on friday"
	planTitle    = "# Plan: Friday's release"
	artFile      = "whats-going-out.md"
	propUse      = "the release note for Friday, saved as release-note.md"
	propFirst    = "greet 1.1 is out. It prints hello, team, as before. Thanks to everyone who tested it."
	propRevised  = "greet 1.1 is out: a quiet release. Nothing changes for the team; it prints hello, team, as before."
	propAsked    = "I wrote the release note and put it to you: nothing is saved until you approve it."
	propReady    = "I have read the proposed release note. Ask me what you want to know before you decide."
	propAnswer   = "It says greet prints hello, team, as before: nothing about the greeting changes. It does not say the release is a quiet one."
	propReport   = "The person asked whether the note mentions the greeting, then asked for it to say the release is quiet."
	propRevisedS = "I revised the note as you asked: it now says this is a quiet release. It is waiting for your approval again."
	propSaved    = "Saved release-note.md word for word as you approved it. It goes out with Friday's release."
	subStarted   = "A sub-agent is checking the README and go.mod now. I will tell you what it finds; you can keep working meanwhile."
	subWaiting   = "Checking the README and go.mod; this takes a few seconds."
	subReport    = "README: it says to run greet with go run . and nothing in it is out of date. go.mod: it names the module example.invalid/greet. Nothing to fix."
	subDone      = "The sub-agent finished: the README and go.mod are fine, nothing to fix before Friday."
	planWorking  = "I made a plan of three steps for Friday and I am working through it."
	planWaiting  = "Steps 1 and 2 are done. Step 3 waits on you: which version number greet goes out as."
	planFinished = "All three steps are done: greet goes out as %s on Friday, and the changelog says so."
	artMade      = "I keep whats-going-out.md beside the plan: it lists what Friday's release has in it, and it updates when the plan changes. Open it from the plan."
	artAnswer    = "No: the README has not changed since the first commit, so it is not in the list. What goes out is the greeting change, say hello to the team."
)

// The page walks (ux/walks/desk-page-proposal.json, desk-page-chat.json):
// a mockup of greet's page as an HTML file. Proposed: the agent puts the
// page to the person with dunctl propose and writes it once approved.
// Written: the agent writes the page and names its path alone on a line
// (the desk note's way to show a page); the page's own chat, asked to make
// it dark, stages the change with the main chat when the page is one the
// chat only named (opened from the reply's link), which proposes it and
// writes it once approved; a page its parent wrote it rewrites in place.
const (
	pagePropRequest = "mock up a welcome page for greet"
	pagePropFile    = "welcome.html"
	pagePropUse     = "the welcome page for greet, saved as welcome.html"
	pagePropAsked   = "I drew the welcome page and put it to you: nothing is saved until you approve it."
	pageRequest     = "show me a mockup of greet's start page"
	pageFile        = "start-page.html"
	pageReady       = "I have read start-page.html. Say what you want changed."
	pageDarkSaid    = "It is dark now: light text on a near-black background. The words are as they were."
	pageDarkStaged  = "I sent the dark page to the main chat as a proposal: it puts it to you, and the page stays as it is until you approve it."
	pageDarkAsked   = "The page's chat asked for the start page in dark colors: I put the dark page to you. Nothing is saved until you approve it."
	pageReport      = "The person asked for the start page in dark colors; it is changed."
)

// The pages' HTML: no double quote, dollar or backtick, so a command can
// carry it in double quotes.
const (
	pageLight = "<!doctype html><html><head><meta charset=utf-8><title>greet</title>" +
		"<style>body{font-family:sans-serif;margin:2rem;background:#fff;color:#222}h1{font-size:2.4rem;margin:0 0 .5rem}p{font-size:1.1rem}</style>" +
		"</head><body><h1>hello, team</h1><p>greet prints a greeting for the team.</p><p>Run it with go run .</p></body></html>"
	pageDark = "<!doctype html><html><head><meta charset=utf-8><title>greet</title>" +
		"<style>body{font-family:sans-serif;margin:2rem;background:#111;color:#eee}h1{font-size:2.4rem;margin:0 0 .5rem}p{font-size:1.1rem}</style>" +
		"</head><body><h1>hello, team</h1><p>greet prints a greeting for the team.</p><p>Run it with go run .</p></body></html>"
)

// greetFile is a file in ~/greet, the walks' project, in the container.
func greetFile(name string) string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "greet", name)
}

// pageDarkProposeCmd is the page's chat's change, staged with its parent.
func pageDarkProposeCmd() string {
	return `dunctl propose --name "` + pageFile + `" --text "` + pageDark + `" --use "the start page in dark colors, saved over ` + pageFile + `" ` +
		`--why "the person asked for it dark" --tldr "greet's start page, dark: light text on a near-black background." ` +
		`--risks "none: the words stay as they are"`
}

// pagePropCmd proposes the welcome page.
func pagePropCmd() string {
	return `dunctl propose --name "` + pagePropFile + `" --text "` + pageLight + `" --use "` + pagePropUse + `" ` +
		`--why "greet's site needs a first page the team sees" --tldr "A welcome page for greet: its greeting and how to run it." ` +
		`--risks "none: nothing is saved until you approve it"`
}

// The site flow, first the Asks view's walk (ux/walks/desk-asks-view.json,
// retired with that view: docs/notes/desk-asks.md phase g; the model's
// side is kept for a desk walk of a delegated step): an ask in greet
// whose step 2 is handed to an owner in another folder (~/site), which
// writes the site notes and keeps checking them; the person opens the
// notes and discusses them; and a plain question in site, answered at once.
const (
	siteRequest  = "get the site ready for friday"
	siteTitle    = "# Plan: The site for Friday"
	siteStep2    = "write the site notes"
	siteWorking  = "Step 1 is done. Step 2, the site notes, is handed to an agent in the site folder; step 3 waits on it."
	siteNotes    = "# The site for Friday\n\nThe page goes up on Friday at 9:00, with the greeting change: greet says hello to the team.\n\n- Links: the README, the changelog\n"
	ownerWorking = "I wrote notes.md, what the site says on Friday. I am checking its links now; that takes a while."
	notesReady   = "I have read notes.md. Ask me what you want to know about it."
	notesAnswer  = "Yes: it says the page goes up on Friday at 9:00, with the greeting change."
	doneRequest  = "what is in the site folder?"
	doneAnswer   = "The site folder holds index.html, the page the team opens on Friday. Nothing in it needs you."
)

// siteFolder is the owner's folder: ~/site in the walk's container.
func siteFolder() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "site")
}

// siteStep2Delegated is step 2 handed to an owner in ~/site.
func siteStep2Delegated() string {
	return "## 2 [ ] Write the site notes\ndelegate: spawn\nfolder: " + siteFolder() + "\ndone when: notes.md says what goes up on Friday"
}

// The flows' commands and edits.
var (
	propCmd = func(text, tldr string) string {
		return `dunctl propose --name "release-note.md" --text "` + text + `" --use "` + propUse + `" ` +
			`--why "the release needs a note the team reads on Friday" --tldr "` + tldr + `" ` +
			`--risks "none: nothing is saved until you approve it"`
	}
	subPlan = "dunctl plan import - <<'EOF'\n" + planTitle + "\n\n## 1 [ ] Check the README and go.mod\nagent: sub\ndone when: the sub-agent reports what is out of date\nEOF"
	subRun  = "dunctl agent run --step 1"
	subWork = "sleep 20; grep -c 'go run' README.md; grep module go.mod"
	plan3   = "dunctl plan import - <<'EOF'\n" + planTitle + "\n\n" +
		"## 1 [ ] Check the README\ndone when: the README says how to run greet\n\n" +
		"## 2 [ ] Add the changelog line\ndone when: CHANGELOG.md has a line for Friday\n\n" +
		"## 3 [!] Pick the version number\nreason: the person decides\nblocked by: you\nask: Which version should Friday's release be?\n" +
		"options: v1.1.0, v2.0.0\nrecommend: v1.1.0\nwhy: nothing breaks for the team, so it is a minor release\ndone when: the person answered\nEOF"
	sitePlan = func() string {
		return "dunctl plan import - <<'EOF'\n" + siteTitle + "\n\n" +
			"## 1 [ ] Check the greeting\ndone when: greet says hello to the team\n\n" +
			"## 2 [ ] Write the site notes\ndone when: notes.md says what goes up on Friday\n\n" +
			"## 3 [ ] Tell the team the site is ready\nneeds: 2\ndone when: the team is told\nEOF"
	}
	artPlan = "dunctl plan import - <<'EOF'\n" + planTitle + "\n\nartifact: " + artFile + " · render: git log --format='- %s' · on: plan change\n\n" +
		"## 1 [ ] Tell Sam what goes out on Friday\ndone when: Sam has the page\nEOF"
)

// allLower is every message as sent, its tool calls' arguments with it,
// lower case, in order (JSON: a quote in a text is \").
func allLower(req chatRequest) string {
	var b strings.Builder
	for _, raw := range req.Messages {
		b.Write(raw)
		b.WriteString("\n")
	}
	return strings.ToLower(b.String())
}

// toolResults counts the tool results whose text holds s (lower case).
func toolResults(req chatRequest, s string) int { return roleCount(req, "tool", s) }

// roleCount counts the messages of a role that contain s (lower case).
func roleCount(req chatRequest, role, s string) int {
	n := 0
	for _, raw := range req.Messages {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != role {
			continue
		}
		t, _ := m.Content.(string)
		if t == "" {
			x, _ := json.Marshal(m.Content)
			t = string(x)
		}
		if strings.Contains(strings.ToLower(t), s) {
			n++
		}
	}
	return n
}

// firstUser is the text of the first message from the user role: a
// sub-agent's brief ("Work step 1 of your parent's plan", "Discuss one
// item with the person") or the person's first request. A discussion's
// brief is in its system prompt instead (harness discuss.go, "# Your
// brief"): that brief is its first user message's place here.
func firstUser(req chatRequest) string {
	if b := systemBriefOf(req); b != "" {
		return strings.ToLower(b)
	}
	for _, raw := range req.Messages {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != "user" {
			continue
		}
		if s, ok := m.Content.(string); ok {
			return strings.ToLower(s)
		}
		b, _ := json.Marshal(m.Content)
		return strings.ToLower(string(b))
	}
	return ""
}

// briefTurn: low (a message, lowered) is a discussion's first: its brief,
// or, its brief in its system prompt, dun's opening line (harness
// discuss.go discussKickoff).
func briefTurn(low string) bool {
	return strings.HasPrefix(low, "discuss one item") || strings.HasPrefix(low, "[dun] the person opened this chat")
}

// briefHead opens a discussion's brief in its system prompt (harness
// discuss.go briefSection).
const briefHead = "\n\n# Your brief\n\n"

// systemBriefOf is a discussion's brief as its system prompt carries it,
// from its head to the prompt's end (what follows it is dun's own), ""
// for a request with none.
func systemBriefOf(req chatRequest) string {
	for _, raw := range req.Messages {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != "system" {
			continue
		}
		s, _ := m.Content.(string)
		if _, b, ok := strings.Cut(s, briefHead); ok {
			return b
		}
	}
	return ""
}

// bashCall is a call to the request's command tool with command.
func bashCall(req chatRequest, command string, timeout int) (string, string, string, bool) {
	tool := execTool(req.Tools)
	if tool == "" {
		return "", "", "", false
	}
	a := map[string]any{"command": command}
	if timeout > 0 {
		a["timeout"] = timeout
	}
	b, _ := json.Marshal(a)
	return "", tool, string(b), true
}

// writeCall is a call to the write tool with args.
func writeCall(req chatRequest, args map[string]any) (string, string, string, bool) {
	if !hasTool(req.Tools, "write") {
		return "", "", "", false
	}
	b, _ := json.Marshal(args)
	return "", "write", string(b), true
}

func say(s string) (string, string, string, bool) { return s, "", "", true }

// deskFlows answers the other walks' turns; ok false leaves the request to
// deskReply's asks walk and cannedReply.
func deskFlows(req chatRequest) (reply, call, args string, ok bool) {
	role, text := lastMessage(req)
	low := strings.ToLower(text)
	first := firstUser(req)
	all := allLower(req)
	switch {
	// ---- the page walks: the start page's own chat. Opened from a link
	// in the reply, the page is one the chat only named: its brief says
	// never to edit it, so the change goes to the main chat as a proposal
	// (harness reviseToParent); a page its parent wrote is edited in place.
	case strings.HasPrefix(first, "discuss one item with the person") && strings.Contains(first, pageFile):
		named := strings.Contains(first, "you never edit it")
		switch {
		case strings.Contains(low, "the discussion is over"):
			return say(pageReport)
		case role == "user" && strings.Contains(low, "dark") && named:
			return bashCall(req, pageDarkProposeCmd(), 0)
		case role == "user" && strings.Contains(low, "dark"):
			return writeCall(req, map[string]any{"path": greetFile(pageFile), "content": pageDark + "\n"})
		case role == "tool" && strings.Contains(low, "sent to your parent"):
			return say(pageDarkStaged)
		case role == "tool" && strings.Contains(all, "dark"):
			return say(pageDarkSaid)
		}
		return say(pageReady)

	// ---- the page walks: main, the page proposed
	case strings.Contains(all, pagePropRequest):
		switch {
		case role == "user" && strings.TrimSpace(low) == pagePropRequest:
			return bashCall(req, pagePropCmd(), 0)
		case role == "tool" && strings.Contains(low, "your proposal"):
			return say(pagePropAsked)
		case strings.Contains(low, "approved by you"):
			return writeCall(req, map[string]any{"path": pagePropFile, "content": pageLight + "\n"})
		case role == "tool" && strings.Contains(all, "approved by you"):
			return say("Saved the welcome page as you approved it:\n\n" + greetFile(pagePropFile))
		case strings.Contains(low, "discussion of your step"):
			return say("Noted: the discussion of the welcome page is over.")
		}
		return "", "", "", false

	// ---- the page walks: main, the page written; its chat's change
	// proposed through it
	case strings.Contains(all, pageRequest):
		_, staged, isStaged := strings.Cut(text, "propose it to them: ")
		switch {
		case role == "user" && strings.TrimSpace(low) == pageRequest:
			return writeCall(req, map[string]any{"path": pageFile, "content": pageLight + "\n"})
		case role == "user" && isStaged:
			return bashCall(req, strings.TrimSpace(staged), 0)
		case role == "tool" && strings.Contains(low, "your proposal"):
			return say(pageDarkAsked)
		case strings.Contains(low, "approved by you"):
			return writeCall(req, map[string]any{"path": pageFile, "content": pageDark + "\n"})
		case role == "tool" && strings.Contains(all, "approved by you"):
			return say("Saved the dark start page as you approved it:\n\n" + greetFile(pageFile))
		case role == "tool":
			return say("Here is greet's start page as a mockup:\n\n" + greetFile(pageFile) + "\n\nOpen it to look at it; ask in its chat for changes.")
		case strings.Contains(low, "discussion of your step"), strings.Contains(low, "revised"):
			return say("Noted: the start page changed in its own chat.")
		}
		return "", "", "", false

	// ---- the site flow: the site notes' discussion (a file its owner wrote)
	case strings.HasPrefix(first, "discuss one item with the person") && strings.Contains(first, "notes.md"):
		if role == "user" && strings.Contains(low, "friday") && !strings.HasPrefix(low, "discuss one item") {
			return say(notesAnswer)
		}
		return say(notesReady)

	// ---- the site flow: the owner of step 2, in ~/site
	case strings.Contains(all, "you own the step handed to you") && strings.Contains(all, siteStep2):
		switch {
		case toolResults(req, "notes.md") == 0 && role == "user":
			return writeCall(req, map[string]any{"path": "notes.md", "content": siteNotes})
		case role == "tool" && !strings.Contains(all, "sleep 900"):
			return bashCall(req, "sleep 900; echo links ok", 2) // slow: a background job, so it is seen working
		}
		return say(ownerWorking)

	// ---- the site flow: main, in greet
	case strings.Contains(all, siteRequest):
		switch {
		case role == "user" && strings.TrimSpace(low) == siteRequest:
			return bashCall(req, sitePlan(), 0)
		case role == "tool" && strings.Contains(low, "imported"):
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "1", "content": "## 1 [x] Check the greeting\ndone when: greet says hello to the team\naccount: main.go prints hello, team."})
		case role == "tool" && strings.Contains(low, "step 1 is [x] done") && !strings.Contains(all, "delegate: spawn"):
			// A save that delegates a step spawns its owner (an import does not).
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "2", "content": siteStep2Delegated()})
		}
		return say(siteWorking)

	// ---- the site flow: a plain question, in site
	case strings.Contains(all, doneRequest):
		return say(doneAnswer)

	// ---- sub-agents: the child's own turns, by its brief
	case strings.HasPrefix(first, "work step 1 of your parent's plan") && strings.Contains(first, "check the readme and go.mod"):
		switch {
		case role == "user" && !strings.Contains(all, "grep module go.mod"):
			return bashCall(req, subWork, 2) // slow: a background job, so it is seen working
		case strings.Contains(low, "module example.invalid/greet"):
			return say(subReport)
		case role == "tool":
			return say(subWaiting)
		}
		return say(subReport)

	// ---- proposals: the discussion's sub-agent
	case strings.HasPrefix(first, "discuss one item with the person") && (strings.Contains(first, "release-note.md") || strings.Contains(first, "release note")):
		switch {
		case strings.Contains(low, "the discussion is over"):
			return say(propReport)
		case role == "user" && strings.Contains(low, "greeting"):
			return say(propAnswer)
		}
		return say(propReady)

	// ---- proposals: main
	case strings.Contains(all, propRequest):
		switch {
		case role == "user" && strings.TrimSpace(low) == propRequest:
			return bashCall(req, propCmd(propFirst, "A short release note for greet 1.1, to save as release-note.md."), 0)
		case role == "tool" && strings.Contains(low, "your proposal") && strings.Contains(all, "rejected by you"):
			return say(propRevisedS)
		case role == "tool" && strings.Contains(low, "your proposal"):
			return say(propAsked)
		case strings.Contains(low, "approved by you"):
			return writeCall(req, map[string]any{"path": "release-note.md", "content": propRevised + "\n"})
		case role == "tool" && strings.Contains(all, "approved by you"):
			return say(propSaved)
		case strings.Contains(low, "rejected by you"):
			return bashCall(req, propCmd(propRevised, "The release note again, now saying this is a quiet release."), 0)
		case strings.Contains(low, "discussion of your step"):
			return say("Noted: the discussion of the release note is over.")
		}
		return "", "", "", false

	// ---- sub-agents: main
	case strings.Contains(all, subRequest):
		switch {
		case role == "user" && strings.TrimSpace(low) == subRequest:
			return bashCall(req, subPlan, 0)
		case role == "tool" && strings.Contains(low, "imported"):
			return bashCall(req, subRun, 0)
		case role == "tool" && strings.Contains(low, "started child"):
			return say(subStarted)
		// The report arrives: close step 1 with its account, as dun's
		// "then check it and close the step" says, and then tell the person.
		case role == "user" && strings.Contains(low, "child 1 done"):
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "1", "content": "## 1 [x] Check the README and go.mod\nagent: sub\ndone when: the sub-agent reports what is out of date\naccount: " + subReport})
		case role == "tool" && strings.Contains(low, "wrote the plan"), strings.Contains(low, "nothing to fix"):
			return say(subDone)
		}
		return "", "", "", false

	// ---- plans: main
	case strings.Contains(all, planRequest):
		planWrite := role == "tool" && strings.Contains(low, "wrote the plan")
		writes := toolResults(req, "wrote the plan")
		answered := roleCount(req, "user", "answered by you") > 0 // the notice, not the system prompt's word for it
		switch {
		case role == "user" && strings.TrimSpace(low) == planRequest:
			return bashCall(req, plan3, 0)
		case role == "tool" && strings.Contains(low, "imported"):
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "1", "content": "## 1 [x] Check the README\ndone when: the README says how to run greet\naccount: the README says to run greet with go run ."})
		case role == "user" && strings.Contains(low, "answered by you"):
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "3", "content": "## 3 [x] Pick the version number\ndone when: the person answered\naccount: the person chose " + chosenVersion(low) + "."})
		case planWrite && answered:
			return say(strings.Replace(planFinished, "%s", chosenVersion(all), 1))
		case planWrite && writes == 1:
			return writeCall(req, map[string]any{"path": "CHANGELOG.md", "content": "# Changelog\n\n- Friday: greet says hello to the team.\n"})
		case role == "tool" && !planWrite && strings.Contains(low, "changelog.md"):
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "2", "content": "## 2 [x] Add the changelog line\ndone when: CHANGELOG.md has a line for Friday\naccount: CHANGELOG.md has the line for Friday."})
		case planWrite && writes >= 2:
			return say(planWaiting)
		}
		return "", "", "", false

	// ---- artifacts: main
	case strings.Contains(all, artRequest):
		switch {
		case role == "user" && strings.TrimSpace(low) == artRequest:
			return bashCall(req, artPlan, 0)
		case role == "tool" && strings.Contains(low, "imported"):
			return say(artMade)
		case role == "user" && strings.Contains(low, "readme"):
			return say(artAnswer)
		}
		return "", "", "", false
	}
	return "", "", "", false
}

// chosenVersion is the version the person chose, from dund's notice.
func chosenVersion(low string) string {
	if strings.Contains(low, `"v2.0.0"`) || strings.Contains(low, `\"v2.0.0\"`) {
		return "v2.0.0"
	}
	return "v1.1.0"
}
