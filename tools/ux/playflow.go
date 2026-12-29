package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

// The play stub (bin/ux-desk play, `ux llm -play`): a model that answers
// anything, so a person can use the real desk in the sandbox and get
// something done. No walk's words are needed:
//
//   - a message that asks for a file change ("add a line 'ship it' to
//     README.md") is proposed with dunctl propose, so the plan gets a
//     node, the proposal its artifact, and Approve and Reject do
//     something; on approval the line is appended to the file with a real
//     bash call through dun, on rejection nothing changes;
//   - any other message gets a short reply that quotes it;
//   - a discussion (an item's chat) answers each message, revises its
//     item or withdraws it when asked (playrevise.go), a sub-agent's step
//     reports, and dund's notices are acknowledged.
//
// Each turn is told by the last message and what the conversation holds,
// never by state in the stub, so a session loaded from a fixture (with
// history the stub never saw) is answered the same way.

const playFallbackFile = "NOTES.md"

var (
	// a verb that asks for a change to a file
	playChangeVerb = regexp.MustCompile(`(?i)\b(add|append|change|edit|update|write|create|fix|put|insert|make|rename|note down|jot)\b`)
	// a word that looks like a file name: a dot and a short extension
	playFileWord = regexp.MustCompile(`(?:[\w~-]+/)*[\w-]+\.[A-Za-z][A-Za-z0-9]{0,7}\b`)
	// the text to add: quoted, else after "saying" / "that says" / ":"
	playQuoted = regexp.MustCompile(`"([^"]+)"|“([^”]+)”|'([^']{2,})'`)
	playSaying = regexp.MustCompile(`(?i)(?:saying|that says|which says|with the text|reading)\s+(.+)$`)
	// dund's notice of the person's verdict on a proposal
	playVerdict = regexp.MustCompile(`(?i)\b(approved|rejected) by you\b`)
	playUseFile = regexp.MustCompile(`a line for (\S+?) you asked for`)
)

// playChange is the file and the line a person's message asks for, ok
// false when it asks for no change.
func playChange(msg string) (file, line string, ok bool) {
	m := strings.TrimSpace(msg)
	if m == "" || strings.HasPrefix(m, "[") || !playChangeVerb.MatchString(m) {
		return "", "", false
	}
	for _, w := range playFileWord.FindAllString(m, -1) {
		lw := strings.ToLower(w)
		if lw == "e.g" || strings.HasPrefix(lw, "i.e") {
			continue
		}
		file = strings.TrimPrefix(w, "~/")
		break
	}
	if q := playQuoted.FindStringSubmatch(m); q != nil {
		line = q[1] + q[2] + q[3]
	} else if s := playSaying.FindStringSubmatch(m); s != nil {
		line = strings.TrimRight(s[1], ".!")
	} else if i := strings.Index(m, ":"); i > 0 && i < len(m)-1 {
		line = strings.TrimSpace(m[i+1:])
	}
	if file == "" {
		// "write down X", "make a note": a change without a file goes to the notes.
		if !regexp.MustCompile(`(?i)\b(file|line|note|notes|readme|page|doc|down)\b`).MatchString(m) {
			return "", "", false
		}
		file = playFallbackFile
	}
	if line == "" {
		line = m
	}
	line = strings.Join(strings.Fields(line), " ")
	if len(line) > 200 {
		line = line[:200]
	}
	return file, line, true
}

// shq is s single-quoted for the shell.
func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// playProposeCmd is the proposal of line for file.
func playProposeCmd(file, line string) string {
	return "dunctl propose --name " + shq(file) + " --text " + shq(line) +
		" --use " + shq("a line for "+file+" you asked for") +
		" --why " + shq("you asked for it; nothing is written until you approve") +
		" --tldr " + shq("Add one line to "+file+": "+line) +
		" --risks " + shq("none: the line is appended, nothing else in "+file+" changes")
}

// playAppendCmd appends line to file, in the session's folder.
func playAppendCmd(file, line string) string {
	return "printf '%s\\n' " + shq(line) + " >> " + shq(file) + " && tail -n 3 " + shq(file)
}

// bashCommands is every command the conversation's assistant ran with
// bash (or exec), oldest first.
func bashCommands(req chatRequest) []string {
	var out []string
	for _, raw := range req.Messages {
		var m struct {
			Role      string `json:"role"`
			ToolCalls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != "assistant" {
			continue
		}
		for _, tc := range m.ToolCalls {
			var a struct {
				Command string `json:"command"`
			}
			if json.Unmarshal([]byte(tc.Function.Arguments), &a) == nil && a.Command != "" {
				out = append(out, a.Command)
			}
		}
	}
	return out
}

// shellWords splits a command the way playProposeCmd quotes it (single
// quotes, '\” for a quote; double quotes and bare words too).
func shellWords(s string) []string {
	var out []string
	var cur strings.Builder
	in := false
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote, in = c, true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
			in = true
		case c == ' ' || c == '\t' || c == '\n':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteByte(c)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

// proposed is the file and line of the conversation's last proposal for
// file ("" any file).
func proposed(req chatRequest, file string) (string, string, bool) {
	cmds := bashCommands(req)
	for i := len(cmds) - 1; i >= 0; i-- {
		if !strings.HasPrefix(cmds[i], "dunctl propose ") {
			continue
		}
		w := shellWords(cmds[i])
		var name, text string
		for j := 0; j+1 < len(w); j++ {
			switch w[j] {
			case "--name":
				name = w[j+1]
			case "--text":
				text = w[j+1]
			}
		}
		if name != "" && (file == "" || name == file) {
			return name, text, true
		}
	}
	return "", "", false
}

// quoteShort is s as quoted back to the person: one line, 120 characters.
func quoteShort(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return "“" + s + "”"
}

// renameReply is the gateway's naming turn ("call dun_rename"), answered
// as deskReply does; ok false for any other turn.
func renameReply(req chatRequest) (reply, call, args string, ok bool) {
	role, text := lastMessage(req)
	tool := toolEnding(req.Tools, "dun_rename")
	switch {
	case role == "user" && strings.Contains(text, "call dun_rename"):
		if tool != "" {
			t, _ := json.Marshal(map[string]string{"title": titleOf(req)})
			return "", tool, string(t), true
		}
		return saidLast(req), "", "", true // a reply may not be empty: what it said before
	case role == "tool" && tool != "" && lastCallTo(req) == tool:
		return saidLast(req), "", "", true
	}
	return "", "", "", false
}

// lastCallTo is the tool the assistant's last call named.
func lastCallTo(req chatRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		var m struct {
			Role      string `json:"role"`
			ToolCalls []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tool_calls"`
		}
		if json.Unmarshal(req.Messages[i], &m) == nil && m.Role == "assistant" && len(m.ToolCalls) > 0 {
			return m.ToolCalls[len(m.ToolCalls)-1].Function.Name
		}
	}
	return ""
}

// dropMCPNotice is req without a trailing MCP notice that landed in the
// same turn as the person's words (deskReply does the same).
func dropMCPNotice(req chatRequest) chatRequest {
	if role, text := lastMessage(req); role == "user" && strings.HasPrefix(text, "[notification] MCP servers changed") && len(req.Messages) > 1 {
		prev := chatRequest{Model: req.Model, Stream: req.Stream, Tools: req.Tools, Messages: req.Messages[:len(req.Messages)-1]}
		if r, _ := lastMessage(prev); r == "user" {
			return prev
		}
	}
	return req
}

// playCall answers any turn in play mode: the rename turn, the walks'
// and the fixtures' own flows (so a fixture's session goes on as it was
// recorded), then the generic flow.
func playCall(req chatRequest) (reply, call, args string) {
	if len(req.Tools) == 0 {
		if n, ok := sessionName(lastUser(req)); ok { // dun's naming side call (stub.go)
			return n, "", ""
		}
		if completeCheck(lastUser(req)) { // dun's completeness check (stub.go)
			return "COMPLETE", "", ""
		}
		return "A short answer.", "", ""
	}
	req = dropMCPNotice(req)
	// The naming notice can land right after a tool's result, in the same
	// turn: with no tool to name the session by, the work goes on as a
	// model's would, from the result.
	if role, text := lastMessage(req); role == "user" && strings.Contains(text, "call dun_rename") && toolEnding(req.Tools, "dun_rename") == "" && len(req.Messages) > 1 {
		prev := chatRequest{Model: req.Model, Stream: req.Stream, Tools: req.Tools, Messages: req.Messages[:len(req.Messages)-1]}
		if r, _ := lastMessage(prev); r == "tool" {
			req = prev
		}
	}
	if r, c, a, ok := renameReply(req); ok {
		return r, c, a
	}
	// A correction of an item (playrevise.go), before the fixtures' flows:
	// a loaded session is corrected as any other.
	if r, c, a, ok := playCorrection(req); ok {
		return r, c, a
	}
	if r, c, a, ok := fixtureFlows(req); ok {
		return r, c, a
	}
	// deskFlows are the scripted walks' (a release note to discuss, …):
	// a discussion in play is of whatever item the person opened.
	if strings.HasPrefix(firstUser(req), "discuss one item with the person") {
		return playReply(req)
	}
	if r, c, a, ok := deskFlows(req); ok {
		return r, c, a
	}
	return playReply(req)
}

// playReply is the generic flow.
func playReply(req chatRequest) (reply, call, args string) {
	role, text := lastMessage(req)
	low := strings.ToLower(text)
	first := firstUser(req)
	pick := func(r, c, a string, _ bool) (string, string, string) { return r, c, a }

	switch {
	// ---- a discussion: the item's own chat
	case strings.HasPrefix(first, "discuss one item with the person"):
		switch {
		case strings.Contains(low, "the discussion is over"):
			return "The person talked the item over; nothing was changed in the discussion.", "", ""
		case role == "user" && briefTurn(low):
			return "I have read the item and what it is for. Ask me anything about it: nothing changes until you decide.", "", ""
		case role == "user" && strings.HasPrefix(text, "["):
			return "Noted.", "", ""
		case role == "user":
			return "About this item: you asked " + quoteShort(text) + ". I am the sandbox's stand-in model, so my answers are short, " +
				"but the item is beside us and nothing in it changes until you approve or answer it.", "", ""
		}
		return "Is there more you want to know about it?", "", ""

	// ---- a sub-agent working a step of its parent's plan
	case strings.HasPrefix(first, "work step "):
		return "Done: I looked at what the step names and found nothing that needs changing. Files changed: none.", "", ""

	// ---- an owner of a handed-off step
	case strings.Contains(first, "you own the step handed to you"), strings.Contains(allLower(req), "is a step handed to you, its root"): // the brief, or today's delegate notice (plansvc owners.go)
		return "I have the step and am working on it; I report when it is done.", "", ""
	}

	// ---- the main agent
	switch {
	case role == "user" && playVerdict.MatchString(text):
		v := strings.ToLower(playVerdict.FindStringSubmatch(text)[1])
		file := ""
		if m := playUseFile.FindStringSubmatch(text); m != nil {
			file = m[1]
		}
		if v == "rejected" {
			return "Understood: I left " + orWord(file, "the file") + " as it is.", "", ""
		}
		if f, line, ok := proposed(req, file); ok {
			return pick(bashCall(req, playAppendCmd(f, line), 0))
		}
		return "Approved, thank you.", "", ""
	case role == "user" && strings.Contains(low, "answered by you"):
		return "Thanks for the answer: I go on with it.", "", ""
	case role == "user" && strings.HasPrefix(text, "["):
		return "Noted.", "", ""
	case role == "user":
		if file, line, ok := playChange(text); ok {
			return pick(bashCall(req, playProposeCmd(file, line), 0))
		}
		return "You said " + quoteShort(text) + ". I am the sandbox's stand-in model: I answer every message. " +
			"Ask me to change a file (add a line \"ship it\" to README.md) and I propose the change; " +
			"it is made when you approve it.", "", ""
	case role == "tool" && strings.Contains(low, "added as step"):
		if f, line, ok := proposed(req, ""); ok {
			return "I proposed it: " + f + " gets the line " + quoteShort(line) + " once you approve. Nothing changes until then.", "", ""
		}
		return "I put it to you: it waits for your answer.", "", ""
	case role == "tool":
		cmds := bashCommands(req)
		if n := len(cmds); n > 0 && strings.HasPrefix(cmds[n-1], "printf '%s\\n' ") {
			if f, line, ok := proposed(req, ""); ok {
				return "Done: " + f + " now ends with " + quoteShort(line) + ".", "", ""
			}
		}
		return "Done.", "", ""
	}
	return "Done. What would you like to do next?", "", ""
}

func orWord(s, alt string) string {
	if s == "" {
		return alt
	}
	return s
}
