package harness

import (
	"errors"
	"fmt"
	"strings"
)

// Discussing a session review (Carl 2026-12-19, on one discussion for
// every item: "Yes. Since a review is basically a proposal"; docs/asks.md
// "A review is a proposal"). The same machinery as a plan step's
// discussion (discuss.go) and one of the person's asks (discussyours.go),
// keyed by the review's id ("review:<hex>", which no step id and no
// "yours:" key is): one sub-agent, started when the person first writes
// to it, found again after. The reviewed session is closed, so its parent
// is a session the gateway holds for the review's discussions: started in
// the reviewed folder with no exec and its tree read only (the review
// engine's bounds; internal/acpgw reviewdiscuss.go), never prompted
// itself. The child inherits those bounds (childConfig: the parent's
// NoExec and sandbox; the session scope's read-only workspace resolves up
// the chain). The gateway writes the item's part of the brief (the
// items, the summary, the transcript); the rules are here, beside the
// other discussions'. It approves nothing and reports to nobody: the
// person's act is on the review's card, and the gateway ends it
// (ReviewClosed).

// reviewKeyPrefix is a review's id's start, which is its discussion's key.
const reviewKeyPrefix = "review:"

// reviewOf is the review a discussion key names, "" none.
func reviewOf(key string) string {
	if strings.HasPrefix(key, reviewKeyPrefix) {
		return key
	}
	return ""
}

// DiscussReview is the discussion of review id: the sub-agent that
// discusses it, started (with item, the gateway's account of the review)
// when start and there is none. One per review.
func (h *Harness) DiscussReview(id, item string, start bool) (DiscussResult, error) {
	if h.parent != nil {
		return DiscussResult{}, errors.New(depthRefusal())
	}
	id = strings.TrimSpace(id)
	if reviewOf(id) == "" {
		return DiscussResult{}, fmt.Errorf("discuss: %q is not a review's id", id)
	}
	if sa := h.discussionOf(id); sa != nil {
		return DiscussResult{Agent: sa.num}, nil
	}
	if !start {
		return DiscussResult{}, nil
	}
	if strings.TrimSpace(item) == "" {
		return DiscussResult{}, errors.New("discuss: the review's items are required to start its discussion")
	}
	return h.startDiscussion(id, "discussion of "+id, fmt.Sprintf("discusses %s", id), reviewBrief(item))
}

// reviewBrief is a review's discussion's first message: the gateway's
// account of the review, then what to do.
func reviewBrief(item string) string {
	var b strings.Builder
	b.WriteString("Discuss one item with the person: a review of a closed session, which they approve item by item or reject.\n\n")
	b.WriteString("The person opened it to talk it over with you before deciding. The session it reviews is closed; you sit in its folder, which you can read and not change, and you run no commands.\n\n")
	b.WriteString(strings.TrimSpace(item) + "\n\n")
	b.WriteString("What you do:\n" +
		"- Answer the person's questions about this review alone. Research first: read the transcript and the files the items name.\n" +
		"- Asked to change an item, say how you would word it instead; the person decides on the card.\n" +
		"- Never approve, reject or submit any of it, and never say it is approved: that is the person's act on the review's card (approve by number, or reject).\n" +
		"- Change nothing: the folder is read only to you.\n" +
		"- Your replies go to the person. When they decide, the discussion ends; you report nothing.\n\n" +
		"Start with the review in two or three lines and what you would check first; then wait for the person.")
	return b.String()
}

// ReviewClosed ends review id's discussion: the person decided it (the
// gateway says so). It is dismissed without a report: there is no owner
// to tell, and the outcome is on the review.
func (h *Harness) ReviewClosed(id string) string {
	return h.root().closeDiscussion(strings.TrimSpace(id))
}
