package main

import (
	"encoding/json"
	"strings"
)

// The desk's walks (bin/ux-desk, ux/walks/desk-*.json) ask the stub for
// what a session at the desk needs: the main agent asking the person a
// question, the way dun's prompt tells it to (a `dunctl ask` with its
// briefing, which makes the question a step of the session's plan and
// returns at once); the discussion's answer; and the main agent going on
// once the person has answered.

// deskAskCommand is the main agent's question about Friday's release:
// two options, each with its pros, cons and risks, a recommendation and
// why, as dunctl ask requires before anything reaches the person.
const deskAskCommand = `dunctl ask "Which greeting should Friday's release print?" ` +
	`--tldr "greet prints hello, team today. The team notes ask for a short greeting. Keep it, or shorten it before the release?" ` +
	`--option "Keep it as it is" --pros "nothing changes for the team" --cons "it stays longer than the notes ask" --risks "none" ` +
	`--option "Shorten it to hi" --pros "short, as the notes ask" --cons "the team sees a different greeting on Friday" --risks "a script that looks for the old words stops matching" ` +
	`--recommend "Keep it as it is" --why "nothing is broken, and a release day is not the day to change what people see" --file main.go`

// deskAsk2Command is its second question, once the first is answered
// (ux/walks/desk-ask-card.json): a line in the README, so the chat has an
// answered card and an open one.
const deskAsk2Command = `dunctl ask "Should the README say what greet prints?" ` +
	`--tldr "The README says greet prints a greeting for the team, not which one. Name it, or leave it as it is?" ` +
	`--option "Name it" --pros "a reader sees hello, team before running it" --cons "the README changes when the greeting does" --risks "none" ` +
	`--option "Leave it as it is" --pros "nothing to keep in step" --cons "a reader runs greet to see it" --risks "none" ` +
	`--recommend "Leave it as it is" --why "the greeting stays, and the README is right as it is" --file README.md`

// The words the walks type, and the stub's answers to them.
const (
	deskRequest = "get greet ready for friday's release" // the person's request to the main agent, word for word
	deskAsked   = "I have asked you which greeting the release should print: it is waiting for you. " +
		"Meanwhile I checked the rest: greet builds, and its README is up to date."
	deskDiscussed = "If you keep it, the team sees \"hello, team\" on Friday, as they do today. " +
		"If you shorten it, they see \"hi\", and anything that looks for the old words stops matching. " +
		"Nothing in greet changes until you answer."
	deskReady     = "I have read the question and main.go. Ask me what you want to know before you answer."
	deskReport    = "The person asked what the team would see each way, then chose to keep the greeting as it is."
	deskNoted     = "Noted: the person kept the greeting. Nothing else is waiting."
	deskKept      = "You chose to keep the greeting as it is, so main.go stays as it is. greet is ready for Friday's release."
	deskShortened = "You chose to shorten it: main.go now prints \"hi\". greet is ready for Friday's release."
	deskRequest2  = "should the readme say it?" // the person's second request, once the first ask is answered
	deskAsked2    = "I have asked you whether the README names the greeting: it is waiting for you."
)

// execTool is the name of the tool that runs a command, "" when the
// request offers none.
func execTool(tools []json.RawMessage) string {
	for _, n := range []string{"exec", "bash"} {
		if hasTool(tools, n) {
			return n
		}
	}
	return ""
}

// toolEnding is the name of the request's tool whose name ends with
// suffix (an MCP server's tools carry its id in front), "" when none.
func toolEnding(tools []json.RawMessage, suffix string) string {
	for _, raw := range tools {
		var t struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		if json.Unmarshal(raw, &t) == nil && strings.HasSuffix(t.Function.Name, suffix) {
			return t.Function.Name
		}
	}
	return ""
}

// lastUser is the text of the last message from the user role.
func lastUser(req chatRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(req.Messages[i], &m) != nil || m.Role != "user" {
			continue
		}
		if s, ok := m.Content.(string); ok {
			return s
		}
		b, _ := json.Marshal(m.Content)
		return string(b)
	}
	return ""
}

// lastMessage is the last message's role and text.
func lastMessage(req chatRequest) (role, text string) {
	if len(req.Messages) == 0 {
		return "", ""
	}
	var m struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	_ = json.Unmarshal(req.Messages[len(req.Messages)-1], &m)
	switch c := m.Content.(type) {
	case string:
		text = c
	case nil:
	default:
		b, _ := json.Marshal(c)
		text = string(b)
	}
	return m.Role, text
}

// deskReply answers the desk walks' messages; ok false leaves the request
// to cannedReply.
func deskReply(req chatRequest) (reply, call, args string, ok bool) {
	if len(req.Tools) == 0 {
		return "", "", "", false
	}
	// A session's MCP notice can land in the same turn as the person's
	// first words (an ask started and sent at once): the turn is theirs.
	if role, text := lastMessage(req); role == "user" && strings.HasPrefix(text, "[notification] MCP servers changed") && len(req.Messages) > 1 {
		prev := chatRequest{Tools: req.Tools, Messages: req.Messages[:len(req.Messages)-1]}
		if r, _ := lastMessage(prev); r == "user" {
			req = prev
		}
	}
	role, text := lastMessage(req)
	low := strings.ToLower(text)
	// The gateway asks a new session to name itself; a model does, with
	// its tool, and says nothing else.
	if strings.Contains(lastUser(req), "call dun_rename") {
		if tool := toolEnding(req.Tools, "dun_rename"); tool != "" && role == "user" {
			t, _ := json.Marshal(map[string]string{"title": titleOf(req)})
			return "", tool, string(t), true
		}
		return saidLast(req), "", "", true // a reply may not be empty: what it said before
	}
	// The other desk walks' flows (deskflows.go) first: their notices
	// read like this walk's.
	if r, c, a, ok := deskFlows(req); ok {
		return r, c, a, true
	}
	switch {
	case role == "user" && briefTurn(low):
		// The discussion's brief: it waits for the person's first words.
		return deskReady, "", "", true
	case role == "user" && strings.Contains(low, "the discussion is over"):
		return deskReport, "", "", true
	case role == "user" && strings.Contains(low, " finished: ") && strings.Contains(low, strings.ToLower(deskReport)):
		// The discussion's report, as dund delivers it to its parent: "<child> finished: <report>" (dund briefchild.go settleText).
		return deskNoted, "", "", true
	case role == "user" && (strings.Contains(low, "[plan ask]") || strings.HasPrefix(low, "[dun] step") && strings.Contains(low, " by you")):
		// dund's notice of the resolution: "[dun] step 1 (…) answered by
		// you" (plansvc.Resolution; "[plan ask] step 1 …" before it).
		// The person answered: dund wakes the main agent with their answer.
		if strings.Contains(low, "shorten") {
			return deskShortened, "", "", true
		}
		return deskKept, "", "", true
	case role == "tool" && strings.Contains(low, "added as step") && strings.TrimSpace(strings.ToLower(lastUser(req))) == deskRequest2:
		return deskAsked2, "", "", true
	case role == "tool" && strings.Contains(low, "added as step"):
		return deskAsked, "", "", true
	case role == "user" && strings.Contains(low, "the team see"):
		return deskDiscussed, "", "", true
	case role == "user" && (strings.TrimSpace(low) == deskRequest || strings.TrimSpace(low) == deskRequest2):
		if tool := execTool(req.Tools); tool != "" {
			cmd := deskAskCommand
			if strings.TrimSpace(low) == deskRequest2 {
				cmd = deskAsk2Command
			}
			b, _ := json.Marshal(map[string]string{"command": cmd})
			return "", tool, string(b), true
		}
	}
	return "", "", "", false
}

// titleOf is a session's name, as a model gives it: the person's first
// words, three of them.
func titleOf(req chatRequest) string {
	for _, raw := range req.Messages {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		_ = json.Unmarshal(raw, &m)
		c, _ := m.Content.(string)
		if m.Role != "user" || c == "" || strings.HasPrefix(c, "[") {
			continue
		}
		w := strings.Fields(strings.TrimRight(c, "?.!"))
		if len(w) > 3 {
			w = w[:3]
		}
		return strings.Join(w, " ")
	}
	return "Friday release"
}

// saidLast is the session's last words to the person before now, else its
// title: a session that named itself says nothing new.
func saidLast(req chatRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		_ = json.Unmarshal(req.Messages[i], &m)
		if c, _ := m.Content.(string); m.Role == "assistant" && strings.TrimSpace(c) != "" {
			return c
		}
	}
	return titleOf(req)
}
