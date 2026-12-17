package planfile

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The outbox and clarify fields (docs/plan-format.md "Outbox items" and
// "Clarify"; aw4 i_1ma15bffm9jz6fsjxxpsjq). Kept in a block of their own,
// beside the ask's, so another set of fields merges without a conflict.
//
// Carl, 2026-12-17: "Outbox is for anything that will be public as me
// (linkable drafts are okay, emails, confluence, draft prs, anything that
// is a draft with the review cycle is okay, but should be linked for the
// outbox approval) anything without a draft like a slack message, goes
// through text review."
//
// An outbox item is a step's fields: "outbox: draft" (a draft the system
// keeps: its link, its version there, where it goes) or "outbox: text"
// (no draft: where it goes, what it answers, and the text as the body's
// first fenced block); why on both. On a [!] step blocked by you it is the
// person's to approve, reject or discuss; it is its own ask (no ask: line).
//
// A clarify ask is an ask with "kind: clarify": its readings (each with
// what it would do), the one recommended, and whose call it is (decides:
// findable, you, requester or a name, then the one-line why).
const (
	MetaOutbox    = "outbox"
	MetaLink      = "link"
	MetaVersion   = "version"
	MetaTo        = "to"
	MetaInReplyTo = "in reply to"
	MetaKind      = "kind"
	MetaReadings  = "readings"
	MetaDecides   = "decides"
)

// The outbox field's values.
const (
	ModeDraft = "draft"
	ModeText  = "text"
)

// KindClarify is the kind field's one value: a clarify ask.
const KindClarify = "clarify"

// The decides field's routes beside a name.
const (
	DecidesFindable  = "findable"
	DecidesYou       = "you"
	DecidesRequester = "requester"
)

// OutboxFields are the outbox and clarify fields, in the order the file
// writes them (after the ask's).
var OutboxFields = []string{MetaOutbox, MetaTo, MetaInReplyTo, MetaLink, MetaVersion, MetaKind, MetaReadings, MetaDecides}

// outboxOnly are the fields only an outbox item has.
var outboxOnly = []string{MetaTo, MetaLink, MetaVersion}

// Outbox is the step's outbox field ("" none; ModeDraft, ModeText).
func Outbox(n *taskgraph.Node) string { return meta(n, MetaOutbox) }

// IsAsk: the step holds a question for the person, an ask: line or an
// outbox item.
func IsAsk(n *taskgraph.Node) bool { return Ask(n) != "" || Outbox(n) != "" }

// OutboxText is an outbox text item's text: the first fenced block of the
// step's body, without its fences; ok false when the body has none.
func OutboxText(n *taskgraph.Node) (string, bool) {
	if n == nil {
		return "", false
	}
	return FirstFence(n.Details)
}

// FirstFence is the first fenced block of a Markdown body, without its
// fences (an info string after the opening fence is dropped); ok false
// when it has none, or the block is not closed.
func FirstFence(body string) (string, bool) {
	var out []string
	in, fence := false, ""
	for _, l := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if !in {
			if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				in, fence = true, t[:3]
			}
			continue
		}
		if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]) == "" {
			return strings.Join(out, "\n"), true
		}
		out = append(out, l)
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

// OutboxKey is what makes an outbox item one item: a change of any of it
// is a new item for the person (a revision comes back as a new ask). ""
// when n has none.
func OutboxKey(n *taskgraph.Node) string {
	mode := Outbox(n)
	if mode == "" {
		return ""
	}
	text, _ := OutboxText(n)
	return strings.Join([]string{"outbox", mode, meta(n, MetaTo), meta(n, MetaInReplyTo), meta(n, MetaLink), meta(n, MetaVersion), meta(n, MetaWhy), text}, "\x00")
}

// AskKey is what makes a step's ask one ask: its question, or its outbox
// item ("" none). A host keeps a new ask when it changes.
func AskKey(n *taskgraph.Node) string {
	if k := OutboxKey(n); k != "" {
		return k
	}
	return Ask(n)
}

// OutboxProblems are what is wrong with the outbox and clarify fields of
// step n, in the plan's words ("" none each). An outbox item may sit on any
// step (a todo one is being prepared); it goes to the person while the step
// is [!] blocked by you.
func OutboxProblems(n *taskgraph.Node) []string {
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	mode := Outbox(n)
	switch mode {
	case "":
		for _, k := range append(outboxOnly, MetaInReplyTo) {
			if meta(n, k) != "" && !(k == MetaInReplyTo && meta(n, MetaKind) == KindClarify) {
				add("%s: is an outbox item's field, and the step has no outbox: draft|text", k)
				break
			}
		}
	case ModeDraft, ModeText:
		if Ask(n) != "" {
			add("an outbox item is its own ask: take out ask: (the person approves, rejects or discusses the item)")
		}
		if meta(n, MetaTo) == "" {
			add("outbox: %s needs to: (where it goes: a channel, a thread, a list, a repo)", mode)
		}
		if meta(n, MetaWhy) == "" {
			add("outbox: %s needs why: (one line: why it goes out)", mode)
		}
		if meta(n, MetaKind) != "" || meta(n, MetaReadings) != "" || meta(n, MetaDecides) != "" {
			add("kind:, readings: and decides: are a clarify ask's, not an outbox item's")
		}
		for _, k := range []string{MetaOptions, MetaRecommend, MetaDoc, MetaPicks} {
			if meta(n, k) != "" {
				add("%s: is an ask's field: an outbox item shows its draft or its text", k)
				break
			}
		}
	default:
		add("outbox %q: the values are \"outbox: draft\" (a draft the system keeps, with link: and version:) or \"outbox: text\" (the text in the body's first fenced block)", mode)
	}
	switch mode {
	case ModeDraft:
		if l := meta(n, MetaLink); l == "" {
			add("outbox: draft needs link: (the draft's URL, for the person to open)")
		} else if u, err := url.Parse(l); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			add("link: %s is not a URL: the draft's link, https://…", l)
		}
		if meta(n, MetaVersion) == "" {
			add("outbox: draft needs version: (the draft's version there: a PR's head sha, a Confluence version, a hash of a mail draft's text)")
		}
	case ModeText:
		if meta(n, MetaLink) != "" || meta(n, MetaVersion) != "" {
			add("link: and version: are a draft's: outbox: text has no draft (make it outbox: draft, or take them out)")
		}
		if t, ok := OutboxText(n); !ok || strings.TrimSpace(t) == "" {
			add("outbox: text needs the text as the body's first fenced block (```text … ```)")
		}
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
