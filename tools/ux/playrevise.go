package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Correcting an item in its discussion, in play (docs/graphs/
// flow-correct-proposal.yaml): the person says "change X to Y in the
// proposal" or "drop this", and the stub does what a model would, through
// the real verbs only, so a trial fails where dun does:
//
//   - a revision: the item's text from the brief, X replaced by Y, sent
//     with the discussion's `dunctl propose` (harness reviseToParent);
//   - a withdrawal: `dunctl withdraw <step> --reason "<their words>"`, the verb
//     the proposal adds (on dev there is none, and the reply says what the
//     verb answered);
//   - the parent, told by a discussion to "propose the revision as a new
//     item: <command>", runs the command, as a model following the notice
//     would.

var (
	// "change '3x faster' to 'three times faster' in the proposal"
	playRevise = regexp.MustCompile(`(?i)\bchange\s+["“']([^"”']+)["”']\s+to\s+["“']([^"”']+)["”']`)
	// "drop this", "withdraw it", "remove the proposal"
	playWithdraw = regexp.MustCompile(`(?i)\b(drop|withdraw|remove|delete|cancel)\s+(this|it|the (proposal|post|item|ask))\b`)
	// the brief's "(id pa3)"
	playBriefID = regexp.MustCompile(`\(id ([A-Za-z0-9_-]+)\)`)
	// playBriefStep is the discussed item's step ("step 3 of its plan"):
	// dunctl revise and withdraw take the step.
	playBriefStep = regexp.MustCompile(`step ([A-Za-z0-9._-]+) of its plan`)
	// the brief's fenced text artifact
	playBriefText = regexp.MustCompile("(?s)(?:```|~~~)text\n(.*?)\n(?:```|~~~)")
	// the parent's notice from a discussion
	playRevisionCmd = regexp.MustCompile(`propose the revision as a new item: (dunctl propose [^\n]+)`)
)

// rawFirstUser is the first user message as it was written (firstUser
// lowers it), a discussion's system-prompt brief first.
func rawFirstUser(req chatRequest) string {
	if b := systemBriefOf(req); b != "" {
		return b
	}
	for _, raw := range req.Messages {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != "user" {
			continue
		}
		s, _ := m.Content.(string)
		return s
	}
	return ""
}

// briefField is a "key: value" line of the item's section in the brief.
func briefField(brief, key string) string {
	for _, l := range strings.Split(brief, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), key+": "); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// playDiscussCorrect answers a person's correction in a discussion: ok
// false when the message is none.
func playDiscussCorrect(req chatRequest, text string) (reply, call, args string, ok bool) {
	brief := rawFirstUser(req)
	if m := playRevise.FindStringSubmatch(text); m != nil {
		body := playBriefText.FindStringSubmatch(brief)
		if body == nil || !strings.Contains(body[1], m[1]) {
			return say("The item does not say " + quoteShort(m[1]) + ", so there is nothing to change.")
		}
		name := strings.TrimSpace(strings.TrimPrefix(briefField(brief, "propose"), "text"))
		cmd := "dunctl propose --text " + shq(strings.ReplaceAll(body[1], m[1], m[2]))
		if st := playBriefStep.FindStringSubmatch(brief); st != nil {
			cmd = "dunctl revise " + st[1] + " --text " + shq(strings.ReplaceAll(body[1], m[1], m[2]))
		}
		if name != "" {
			cmd += " --name " + shq(name)
		}
		cmd += " --use " + shq(orWord(briefField(brief, "use"), "the revised item")) +
			" --why " + shq(orWord(briefField(brief, "why"), "the person asked for the change")) +
			" --tldr " + shq(orWord(briefField(brief, "tldr"), "The item, revised as the person asked.")) +
			" --risks " + shq(orWord(briefField(brief, "risks"), "none: only the words the person named change"))
		return bashCall(req, cmd, 0)
	}
	if playWithdraw.MatchString(text) {
		id := ""
		if m := playBriefStep.FindStringSubmatch(brief); m != nil {
			id = m[1]
		}
		if id == "" {
			return say("This item has no step I can withdraw it by.")
		}
		return bashCall(req, "dunctl withdraw "+id+" --reason "+shq(text), 0)
	}
	return "", "", "", false
}

// playCorrection answers a correction's turns, in a discussion or in the
// main chat (the Asks view's Discuss opens the owner's chat when the
// lookup finds no discussion): the person's words, the command's result,
// and the parent's notice of a discussion's revision. ok false for any
// other turn.
func playCorrection(req chatRequest) (reply, call, args string, ok bool) {
	role, text := lastMessage(req)
	discussion := strings.HasPrefix(firstUser(req), "discuss one item with the person")
	// The discussion's brief is its first message, and it names the verbs
	// ("Asked to drop it, withdraw it"): it is no correction of the person's.
	if role == "user" && discussion && strings.EqualFold(strings.TrimSpace(text), strings.TrimSpace(rawFirstUser(req))) {
		return "", "", "", false
	}
	switch {
	case role == "user" && playNotice(text) && !playRevisionCmd.MatchString(text):
		// dun's notice of an edit (a discussion's or the person's
		// withdrawal, a revision): information, not a request, even when it
		// quotes the person's "drop this".
		if playCorrects(text) || strings.Contains(text, "withdr") || strings.Contains(text, "revised") {
			return say(playNoticeReply(text))
		}
	case role == "user" && playCorrects(text) && discussion:
		return playDiscussCorrect(req, text)
	case role == "user" && playCorrects(text):
		return playMainCorrect(req, text)
	case role == "user" && !discussion && playRevisionCmd.MatchString(text):
		return playRevisionNotice(req, text)
	case role == "tool":
		cmds := bashCommands(req)
		if len(cmds) == 0 {
			break
		}
		last := cmds[len(cmds)-1]
		switch {
		case strings.HasPrefix(last, "dunctl revise "), discussion && strings.HasPrefix(last, "dunctl propose "):
			return say("I revised it. dun said: " + quoteShort(text))
		case strings.HasPrefix(last, "dunctl withdraw "):
			return say("I withdrew it. dun said: " + quoteShort(text))
		}
	}
	return "", "", "", false
}

// playNotice: text is dun's notice ("[dun] …", or a notification lifted
// into the turn, "[notification] …", "[background] …"), not the person's
// words.
func playNotice(text string) bool {
	t := strings.TrimSpace(text)
	for _, p := range []string{"[dun]", "[notification]", "[background]"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// playNoticeReply is the main agent's reply to an edit's notice.
func playNoticeReply(text string) string {
	if strings.Contains(text, "withdr") {
		if m := playNoticeStep.FindStringSubmatch(text); m != nil {
			return "Noted: step " + m[1] + " is withdrawn, so I will not use it."
		}
		return "Noted: the proposal is withdrawn, so I will not use it."
	}
	return "Noted: the proposal was revised in place."
}

// playNoticeStep is the step a notice names.
var playNoticeStep = regexp.MustCompile(`\bstep ([A-Za-z0-9._-]+)`)

// playProposalID is the id of the conversation's last proposal: what its
// propose call answered ("{"id":"pa1", …}").
var playProposalID = regexp.MustCompile(`"id":\s*"([A-Za-z0-9_-]+)"`)

// playProposalStep is the step its propose call answered ("step":"3").
var playProposalStep = regexp.MustCompile(`"step":\s*"([A-Za-z0-9._-]+)"`)

// lastProposalStep is the step of the conversation's last proposal: the
// one dunctl revise and withdraw take.
func lastProposalStep(req chatRequest) string {
	step := ""
	for _, raw := range req.Messages {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != "tool" {
			continue
		}
		c, _ := m.Content.(string)
		if strings.Contains(strings.ToLower(c), "added as step") {
			if x := playProposalStep.FindStringSubmatch(c); x != nil {
				step = x[1]
			}
		}
	}
	return step
}

func lastProposalID(req chatRequest) string {
	id := ""
	for _, raw := range req.Messages {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != "tool" {
			continue
		}
		c, _ := m.Content.(string)
		if strings.Contains(strings.ToLower(c), "added as step") {
			if x := playProposalID.FindStringSubmatch(c); x != nil {
				id = x[1]
			}
		}
	}
	return id
}

// playMainCorrect is the main agent's correction of its own pending
// proposal, with the real verbs: dunctl revise <step> (the same fields,
// the text changed as asked) and dunctl withdraw <step> --reason.
func playMainCorrect(req chatRequest, text string) (reply, call, args string, ok bool) {
	id := lastProposalStep(req)
	if id == "" {
		return say("I have no proposal waiting on you to change.")
	}
	if playWithdraw.MatchString(text) && !playRevise.MatchString(text) {
		return bashCall(req, "dunctl withdraw "+id+" --reason "+shq(text), 0)
	}
	m := playRevise.FindStringSubmatch(text)
	cmds := bashCommands(req)
	for i := len(cmds) - 1; i >= 0; i-- {
		if !strings.HasPrefix(cmds[i], "dunctl propose ") || strings.HasPrefix(cmds[i], "dunctl propose --status") {
			continue
		}
		w := shellWords(cmds[i])
		out := []string{"dunctl", "revise", id}
		found := false
		for j := 2; j < len(w); j++ {
			v := w[j]
			if j > 0 && w[j-1] == "--text" && strings.Contains(v, m[1]) {
				v, found = strings.ReplaceAll(v, m[1], m[2]), true
			}
			if strings.HasPrefix(v, "--") {
				out = append(out, v)
			} else {
				out = append(out, shq(v))
			}
		}
		if !found {
			return say("The proposal does not say " + quoteShort(m[1]) + ", so there is nothing to change.")
		}
		return bashCall(req, strings.Join(out, " "), 0)
	}
	return say("I have no proposal of mine to revise here.")
}

// playRevisionNotice is the parent's turn on a discussion's revision: the
// command the notice names; ok false for any other message.
func playRevisionNotice(req chatRequest, text string) (reply, call, args string, ok bool) {
	m := playRevisionCmd.FindStringSubmatch(text)
	if m == nil {
		return "", "", "", false
	}
	return bashCall(req, strings.TrimSpace(m[1]), 0)
}

// playCorrects: the message asks for a revision or a withdrawal.
func playCorrects(text string) bool {
	return playRevise.MatchString(text) || playWithdraw.MatchString(text)
}
