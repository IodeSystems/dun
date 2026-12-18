package plansvc

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// Briefings (docs/asks.md; decisions.md "Asks are briefings, made by a
// sub-agent", Carl 2026-12-17): an ask reaches the person prepared, with
// the decision in two lines, each option's pros, cons and risks, the
// recommendation and why, and the links and files that matter. The ask
// tools refuse less, saying exactly what to add, and refuse a choice over
// many items: those are one item, "here is what I would do with each",
// approved or discussed whole.
//
// The words name the fields in backticks (`tldr`, `pros` …) as ask_user's
// do; each tool puts them in its own (dunctl ask's flags: harness
// askWording).

// AskOptionsMax is the most options a choice offers: more is a list of
// items, which is one item (the one-item form).
const AskOptionsMax = 5

// askMultiMax is the most options a multiple choice offers: picking which
// of many items to act on is the list the one-item form replaces.
const askMultiMax = 3

// oneItemForm is how to ask about many items: one ask.
const oneItemForm = "Ask about them as one item: the question \"Triage these N: approve my plan for each?\", " +
	"your plan for each item in `why` (or a file in `files`), and two options, \"Approve the plan\" and \"Discuss\", recommending one. " +
	"The person approves it whole or talks it through with you"

var digits = regexp.MustCompile(`[0-9]+`)

// ManyItems is why options are a list of items rather than a choice ("" a
// choice): more than AskOptionsMax, a multiple choice over more than
// askMultiMax, or three or more that differ only by a number (PR 12, PR
// 13, PR 14).
func ManyItems(options []string, multi bool) string {
	n := 0
	shapes := map[string]int{}
	for _, o := range options {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		n++
		if digits.MatchString(o) {
			shapes[digits.ReplaceAllString(strings.ToLower(o), "#")]++
		}
	}
	switch {
	case n > AskOptionsMax:
		return fmt.Sprintf("ask_user offers %d options: a choice has at most %d, and more is a list of items. %s — ask again", n, AskOptionsMax, oneItemForm)
	case multi && n > askMultiMax:
		return fmt.Sprintf("ask_user asks the person to pick among %d items: that is a list, each item needing an action. %s — ask again", n, oneItemForm)
	}
	for _, c := range shapes {
		if c >= 3 {
			return "ask_user's options are items that differ only by a number (one action each), not a choice. " + oneItemForm + " — ask again"
		}
	}
	return ""
}

// CheckBrief is what an ask's briefing lacks, in ask_user's words ("" it
// is complete): ManyItems first, then the tl;dr, each option's pros, cons
// and risks (b.Options lines up with options), the recommendation's why,
// and a link or a file.
func CheckBrief(options []string, multi bool, b proto.Brief) string {
	if msg := ManyItems(options, multi); msg != "" {
		return msg
	}
	var miss []string
	if strings.TrimSpace(b.TLDR) == "" {
		miss = append(miss, "`tldr` \"<the decision in two lines>\"")
	}
	for i, o := range options {
		var bo proto.BriefOption
		if i < len(b.Options) {
			bo = b.Options[i]
		}
		var lack []string
		for _, f := range []struct{ name, v string }{{"pros", bo.Pros}, {"cons", bo.Cons}, {"risks", bo.Risks}} {
			if strings.TrimSpace(f.v) == "" {
				lack = append(lack, "`"+f.name+"`")
			}
		}
		if len(lack) > 0 {
			miss = append(miss, fmt.Sprintf("for option %q: %s", o, strings.Join(lack, ", ")))
		}
	}
	if strings.TrimSpace(b.Why) == "" {
		miss = append(miss, "`why` \"<why you recommend it>\"")
	}
	if len(nonEmpty(b.Links)) == 0 && len(nonEmpty(b.Files)) == 0 {
		miss = append(miss, "at least one `link` or `file` (what you read for it: paths, PRs, issues, runs)")
	}
	if len(miss) == 0 {
		return ""
	}
	return "ask_user needs a briefing before it reaches the person; add " + strings.Join(miss, "; ") +
		" (risks may be \"none\", said so) — ask again"
}

// CheckProposalBrief is what a proposal's briefing lacks, in the
// propose tool's words ("" complete): the tl;dr and the risks of
// approving it. The artifacts are its links; why is checked as before.
func CheckProposalBrief(b proto.Brief) string {
	var miss []string
	if strings.TrimSpace(b.TLDR) == "" {
		miss = append(miss, "`tldr` (what is proposed, in two lines)")
	}
	if strings.TrimSpace(b.Risks) == "" {
		miss = append(miss, "`risks` (what could go wrong once it is approved; \"none\", said so)")
	}
	if len(miss) == 0 {
		return ""
	}
	return "propose needs a briefing before it reaches the person; add " + strings.Join(miss, " and ")
}

func nonEmpty(xs []string) []string {
	var out []string
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			out = append(out, strings.TrimSpace(x))
		}
	}
	return out
}

// CleanBrief is b with its fields trimmed to one line each and the empty
// links and files left out; nil when it holds nothing.
func CleanBrief(b proto.Brief) *proto.Brief {
	one := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	out := proto.Brief{TLDR: strings.TrimSpace(b.TLDR), Recommend: one(b.Recommend), Why: strings.TrimSpace(b.Why),
		Risks: strings.TrimSpace(b.Risks), Links: nonEmpty(b.Links), Files: nonEmpty(b.Files)}
	has := out.TLDR != "" || out.Why != "" || out.Risks != "" || len(out.Links) > 0 || len(out.Files) > 0
	for _, o := range b.Options {
		bo := proto.BriefOption{Label: one(o.Label), Pros: one(o.Pros), Cons: one(o.Cons), Risks: one(o.Risks)}
		has = has || bo.Pros != "" || bo.Cons != "" || bo.Risks != ""
		out.Options = append(out.Options, bo)
	}
	if !has {
		return nil
	}
	return &out
}
