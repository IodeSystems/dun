package planfile

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The proposal and clarify fields (docs/plan-format.md "Proposals" and
// "Clarify"). Kept in a block of their own, beside the ask's, so another
// set of fields merges without a conflict.
//
// A proposal is an approve ask with one or more artifacts attached, made
// by the propose tool (plansvc Propose), never written by hand: the step
// carries its artifacts as "propose: link <url> <version>; text <name>;
// text" (a real draft by its link and its version there; an inline text,
// named or not, as the body's next fenced block, in order); "use:" is what
// will be done with them, and why: why. On a [!] step blocked by you it is
// the person's to approve, reject or discuss, whole; it is its own ask (no
// ask: line). Only dun changes a proposal's step (plansvc edit.go).
//
// A clarify ask is an ask with "kind: clarify": its readings (each with
// what it would do), the one recommended, whose call it is (decides:
// findable, you, requester or a name, then the one-line why), and the
// request it is about (in reply to:).
const (
	MetaPropose   = "propose"
	MetaUse       = "use"
	MetaInReplyTo = "in reply to"
	MetaKind      = "kind"
	MetaReadings  = "readings"
	MetaDecides   = "decides"
	// An ask's briefing (docs/asks.md): the decision in two lines, and the
	// links and files that matter (a comma list).
	MetaTLDR = "tldr"
	MetaSee  = "see"
)

// The propose field's item kinds.
const (
	ProposeLink = "link"
	ProposeText = "text"
)

// KindClarify is the kind field's one value: a clarify ask.
const KindClarify = "clarify"

// The decides field's routes beside a name.
const (
	DecidesFindable  = "findable"
	DecidesYou       = "you"
	DecidesRequester = "requester"
)

// MoreAskFields are the proposal and clarify fields, in the order the
// file writes them (after the ask's).
var MoreAskFields = []string{MetaPropose, MetaUse, MetaInReplyTo, MetaKind, MetaReadings, MetaDecides, MetaTLDR, MetaSee}

// Use is the step's use field: a proposal's ("" none).
func Use(n *taskgraph.Node) string { return meta(n, MetaUse) }

// IsProposal: the step holds a proposal (a propose: line).
func IsProposal(n *taskgraph.Node) bool { return meta(n, MetaPropose) != "" }

// DecidedWhen starts an ask step's done when (docs/asks.md): the step is
// done when the person decided, the decision and why in it.
const DecidedWhen = "the person decided"

// AskStepDoneWhen is an ask step's done when, as the form writes it.
const AskStepDoneWhen = DecidedWhen + " (the decision and why are in the step)"

// DecidedDoneWhen reports whether done when dw is an ask step's: the
// person decided.
func DecidedDoneWhen(dw string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(dw)), DecidedWhen)
}

// IsAskStep: the step is an ask step (docs/asks.md): an ask: on a step
// handed to an owner (delegate: spawn, then the owner's id), who
// researches, briefs and asks the person. Its ask is the owner's brief,
// not one the host keeps: the owner's question is.
func IsAskStep(n *taskgraph.Node) bool { return Ask(n) != "" && Delegate(n) != "" }

// IsAsk: the step holds a question for the person, an ask: line or a
// proposal.
func IsAsk(n *taskgraph.Node) bool { return Ask(n) != "" || IsProposal(n) }

// Artifact is one artifact of a proposal: a link at a version, or a text
// (Name and Mime optional; Mime is the text block's info string).
type Artifact struct {
	Name, Link, Version, Text, Mime string
}

// ProposeLine is the propose field for artifacts: each a link item
// ("link <url> <version>") or a text item ("text" or "text <name>"),
// joined by "; ". The texts go in the body, in order (ProposeBody).
func ProposeLine(as []Artifact) string {
	var items []string
	for _, a := range as {
		if a.Link != "" {
			items = append(items, ProposeLink+" "+a.Link+" "+a.Version)
			continue
		}
		it := ProposeText
		if a.Name != "" {
			it += " " + a.Name
		}
		items = append(items, it)
	}
	return strings.Join(items, "; ")
}

// ProposeBody is the texts of as, each as a fenced block (~~~ when it
// holds a ``` line) whose info string is its MIME type, else "text", with
// a blank line between.
func ProposeBody(as []Artifact) string {
	var blocks []string
	for _, a := range as {
		if a.Link != "" {
			continue
		}
		fence := "```"
		if hasFence(a.Text, fence) {
			fence = "~~~"
		}
		info := ProposeText
		if a.Mime != "" {
			info = a.Mime
		}
		blocks = append(blocks, fence+info+"\n"+strings.TrimSpace(a.Text)+"\n"+fence)
	}
	return strings.Join(blocks, "\n\n")
}

// hasFence: a line of text starts with fence.
func hasFence(text, fence string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), fence) {
			return true
		}
	}
	return false
}

// Artifacts are a proposal's artifacts as the step holds them, in order:
// the propose field's items, each text item the body's next fenced block
// (its info string, when a MIME type, the text's Mime); nil when the step
// has none, and the first thing wrong when its fields do not read.
func Artifacts(n *taskgraph.Node) ([]Artifact, error) {
	v := meta(n, MetaPropose)
	if v == "" {
		return nil, nil
	}
	blocks := FencedBlocks(n.Details)
	var out []Artifact
	for _, item := range strings.Split(v, ";") {
		f := strings.Fields(item)
		if len(f) == 0 {
			continue
		}
		switch strings.ToLower(f[0]) {
		case ProposeLink:
			if len(f) != 3 {
				return nil, fmt.Errorf("propose: %q: a link item is \"link <url> <version>\"", strings.TrimSpace(item))
			}
			if u, err := url.Parse(f[1]); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return nil, fmt.Errorf("propose: %s is not a URL: a draft's link, https://…", f[1])
			}
			out = append(out, Artifact{Link: f[1], Version: f[2]})
		case ProposeText:
			if len(blocks) == 0 {
				return nil, errors.New("propose: each text item needs its text as the body's next fenced block (```text … ```)")
			}
			t, mime := strings.TrimSpace(blocks[0].Text), ""
			if i := strings.ToLower(blocks[0].Info); strings.Contains(i, "/") {
				mime = i
			}
			blocks = blocks[1:]
			if t == "" {
				return nil, errors.New("propose: a text item's block is empty")
			}
			out = append(out, Artifact{Name: strings.Join(f[1:], " "), Text: t, Mime: mime})
		default:
			return nil, fmt.Errorf("propose: %q: each item is \"link <url> <version>\" or \"text [<name>]\", separated by ;", strings.TrimSpace(item))
		}
	}
	if len(out) == 0 {
		return nil, errors.New("propose: no artifact")
	}
	return out, nil
}

// Fences are the fenced blocks of a Markdown body, in order, without
// their fences (FencedBlocks without the info strings).
func Fences(body string) []string {
	var out []string
	for _, b := range FencedBlocks(body) {
		out = append(out, b.Text)
	}
	return out
}

// Fenced is one fenced block: the info string after its opening fence
// (its first word, "" none) and its text.
type Fenced struct {
	Info, Text string
}

// FencedBlocks are the fenced blocks of a Markdown body, in order; a
// block not closed is not one.
func FencedBlocks(body string) []Fenced {
	var blocks []Fenced
	var cur []string
	in, fence, info := false, "", ""
	for _, l := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if !in {
			if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				in, fence, cur = true, t[:3], nil
				info = ""
				if f := strings.Fields(strings.TrimLeft(t, t[:1])); len(f) > 0 {
					info = f[0]
				}
			}
			continue
		}
		if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]) == "" {
			blocks = append(blocks, Fenced{Info: info, Text: strings.Join(cur, "\n")})
			in = false
			continue
		}
		cur = append(cur, l)
	}
	return blocks
}

// FirstFence is the first fenced block of a Markdown body (Fences); ok
// false when it has none.
func FirstFence(body string) (string, bool) {
	if bs := Fences(body); len(bs) > 0 {
		return bs[0], true
	}
	return "", false
}

// Reading is one reading of a clarify ask: its name, and what it would do.
type Reading struct {
	Label, Does string
}

// Readings is a readings field: "<name>: <what it would do>; <name>: …".
func Readings(v string) []Reading {
	var out []Reading
	for _, part := range strings.Split(v, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		label, does, _ := strings.Cut(part, ":")
		out = append(out, Reading{Label: strings.TrimSpace(label), Does: strings.TrimSpace(does)})
	}
	return out
}

// Decides is a decides field: whose call it is (findable, you, requester,
// or a name) and the one-line why after the first ":".
func Decides(v string) (who, why string) {
	who, why, _ = strings.Cut(v, ":")
	who, why = strings.TrimSpace(who), strings.TrimSpace(why)
	switch l := strings.ToLower(who); l {
	case DecidesFindable, DecidesYou, DecidesRequester:
		who = l
	}
	return who, why
}

// ProposalKey is what makes a proposal one proposal: a change of any of
// it is a new one for the person. "" when n has none.
func ProposalKey(n *taskgraph.Node) string {
	if !IsProposal(n) {
		return ""
	}
	parts := []string{"proposal", Use(n), meta(n, MetaPropose), meta(n, MetaWhy)}
	as, _ := Artifacts(n)
	for _, a := range as {
		parts = append(parts, a.Text)
		if a.Mime != "" { // none: the key of a proposal made before mime
			parts = append(parts, "mime "+a.Mime)
		}
	}
	return strings.Join(parts, "\x00")
}

// AskKey is what makes a step's ask one ask: its question, or its
// proposal ("" none). A host keeps a new ask when it changes.
func AskKey(n *taskgraph.Node) string {
	if k := ProposalKey(n); k != "" {
		return k
	}
	return Ask(n)
}

// MoreAskProblems are what is wrong with the proposal and clarify fields
// of step n, in the plan's words ("" none each).
func MoreAskProblems(n *taskgraph.Node) []string {
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	switch {
	case !IsProposal(n):
		if Use(n) != "" {
			add("use: is a proposal's, and the step has no propose: (the propose tool makes a proposal)")
		}
	default:
		if Ask(n) != "" {
			add("a proposal is its own ask: take out ask: (the person approves, rejects or discusses the proposal)")
		}
		if meta(n, MetaKind) != "" || meta(n, MetaReadings) != "" || meta(n, MetaDecides) != "" {
			add("kind:, readings: and decides: are a clarify ask's, not a proposal's")
		}
		for _, k := range []string{MetaOptions, MetaRecommend, MetaDoc, MetaPicks} {
			if meta(n, k) != "" {
				add("%s: is another ask's field: a proposal shows its artifacts", k)
				break
			}
		}
		if Use(n) == "" {
			add("a proposal needs use: (what will be done with it: where, in reply to what)")
		}
		if _, err := Artifacts(n); err != nil {
			add("%s", err.Error())
		}
	}
	if meta(n, MetaInReplyTo) != "" && meta(n, MetaKind) != KindClarify {
		add("in reply to: is a clarify ask's (kind: clarify)")
	}
	switch k := meta(n, MetaKind); k {
	case "":
		if meta(n, MetaReadings) != "" || meta(n, MetaDecides) != "" {
			add("readings: and decides: are a clarify ask's: add kind: clarify")
		}
	case KindClarify:
		if Ask(n) == "" {
			add("kind: clarify needs ask: (the question that is ambiguous)")
		}
		rs := Readings(meta(n, MetaReadings))
		if len(rs) < 2 {
			add("kind: clarify needs readings: (two or more, each with what it would do: \"a: what a does; b: what b does\")")
		}
		for _, r := range rs {
			if r.Label == "" || r.Does == "" {
				add("readings: %q: each reading is \"<name>: <what it would do>\", separated by ;", r.Label+":"+r.Does)
				break
			}
		}
		if rec := meta(n, MetaRecommend); rec == "" {
			add("kind: clarify needs recommend: (the reading you would pick)")
		} else if !hasReading(rs, rec) {
			add("recommend: %s names none of the readings", rec)
		}
		if meta(n, MetaOptions) != "" {
			add("a clarify ask has readings:, not options:")
		}
		who, why := Decides(meta(n, MetaDecides))
		switch {
		case who == "":
			add("kind: clarify needs decides: (whose call it is: findable, you, requester or a name, then \": <why>\")")
		case who == DecidesFindable:
			add("decides: findable: the answer is in the code, the docs, the history or the thread: look it up, do not ask")
		case why == "":
			add("decides: %s needs its one-line why after a colon (decides: %s: <why>)", who, who)
		}
	default:
		add("kind %q: the only value is \"kind: clarify\" (the other kinds follow from the fields)", k)
	}
	return out
}

func hasReading(rs []Reading, label string) bool {
	for _, r := range rs {
		if r.Label == label {
			return true
		}
	}
	return false
}
