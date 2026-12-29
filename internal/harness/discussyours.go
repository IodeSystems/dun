package harness

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// Discussing one of the person's asks (Carl 2026-12-19: "when reviewing
// an ask, it should also have the chat interface (lazy subagent off of
// the parent session again) - to allow the user to discuss, refine, or
// correct it. Owner convo gets notified of the correction or confirmation
// (if any)"; docs/asks.md "Discuss on an item"). The same machinery as a
// plan step's discussion (discuss.go), keyed by the item instead of a
// step: one sub-agent of the session the ask was heard in, started when
// the person first writes to it, found again after. Its brief is the
// item. It may research, and suggest a change of the item's words,
// condensed answer or done when (dunctl asks suggest), kept on the item
// for the person to apply; it cannot accept, drop or close the item, nor
// set it (those are the person's, or the main agent's). It reports to
// nobody: the person's confirmation or correction is told to the session
// by dund, once (internal/dund yourasks.go), and the item's archiving
// ends it (dund yoursClosed).

// yoursKeyPrefix marks a discussion's key as one of the person's asks
// (a plan step's id never starts so).
const yoursKeyPrefix = "yours:"

// yoursKey is the discussion key of the person's item id.
func yoursKey(id string) string { return yoursKeyPrefix + strings.TrimSpace(id) }

// yoursOf is the item a discussion key names, "" a plan step's.
func yoursOf(key string) string {
	id, _ := strings.CutPrefix(key, yoursKeyPrefix)
	if id == key {
		return ""
	}
	return id
}

// DiscussYours is the discussion of the person's item id: the sub-agent
// that discusses it, started when start and there is none. One per item.
func (h *Harness) DiscussYours(ctx context.Context, id string, start bool, say string) (DiscussResult, error) {
	if h.noSpawn() {
		return DiscussResult{}, errors.New(h.spawnRefusal())
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return DiscussResult{}, errors.New("discuss: the item")
	}
	key := yoursKey(id)
	if r, err := h.discussionOf(key); err != nil || r.Session != "" || !start {
		return r, err
	}
	link, err := h.yourAsksLink()
	if err != nil {
		return DiscussResult{}, err
	}
	open, err := link.RecordAsks(ctx, proto.YoursRecord{List: true})
	if err != nil {
		return DiscussResult{}, err
	}
	var it *proto.YourAsk
	for i := range open {
		if open[i].ID == id {
			it = &open[i]
		}
	}
	if it == nil {
		return DiscussResult{}, fmt.Errorf("your ask %s is not open in this session: reopen it to discuss it", id)
	}
	return h.startDiscussion(key, yoursBrief(*it, sessionAddress(h.SessionID())), say)
}

// yoursBrief is the discussion's first message: the item, its condensed
// answer, done when and evidence, and what to do.
func yoursBrief(it proto.YourAsk, parent string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Discuss one item with the person: their %s %s, which your parent recorded from their message and works on.\n\n", it.Kind, it.ID)
	b.WriteString("The person opened it to talk it over with you, apart from your parent's chat: to discuss it, refine it, or correct it.\n\n")
	fmt.Fprintf(&b, "Their words: %s\n", strconv.Quote(it.Words))
	if t := strings.TrimSpace(it.Message.Text); t != "" && t != it.Words {
		fmt.Fprintf(&b, "From their message: %s\n", strconv.Quote(t))
	}
	for _, m := range it.More {
		fmt.Fprintf(&b, "Refined by: %s\n", strconv.Quote(m.Text))
	}
	fmt.Fprintf(&b, "State: %s", it.State)
	if it.Progress != "" {
		b.WriteString(" · so far: " + it.Progress)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "Done when: %s\n", noneYet(it.DoneWhen))
	fmt.Fprintf(&b, "Condensed answer: %s\n", noneYet(it.Resolution))
	if len(it.Evidence) > 0 {
		b.WriteString("Evidence: " + strings.Join(it.Evidence, " · ") + "\n")
	}
	if len(it.Sources) > 0 {
		b.WriteString("Sources: " + strings.Join(it.Sources, " · ") + "\n")
	}
	if len(it.Steps) > 0 {
		b.WriteString("Plan steps on it: " + strings.Join(it.Steps, ", ") + "\n")
	}
	b.WriteString("\nWhat you do:\n" +
		"- Answer the person's questions about this item alone. Research first: read the sources and evidence, run read-only commands.\n" +
		"- When the words, the condensed answer or the done when are wrong or could be sharper, suggest the change: dunctl asks suggest " + it.ID +
		" with --words, --resolution or --done-when, and --why. It is shown on the item; the person applies it or not. Tell them so.\n" +
		"- When the person says it is not done until more work is (a step, a watch), tell your parent in plain words: dunctl msg " + parent + " \"The person says " + it.ID +
		" isn't done until <the work>, with a watch: <the condition>, every <how often> (their words). Set it working, plan it, and set it done when that is met.\" " +
		"Your parent plans the step and its watch; you do not. Tell the person it comes back to them to check when the work is done.\n" +
		"- Anything else your parent should know: dunctl msg " + parent + " \"<note>\".\n" +
		"- Never accept, drop, reopen or close it, and never say it is accepted: that is the person's act on the item. You cannot set it either: your parent works it.\n" +
		"- Your replies go to the person. When they confirm or correct the item, dun tells your parent; you report nothing.\n" +
		"- Anything beyond this item, the person takes to your parent.\n\n" +
		openLine("item", true))
	return b.String()
}

func noneYet(s string) string {
	if strings.TrimSpace(s) == "" {
		return "none yet"
	}
	return s
}

// errYoursDiscussion: a your-ask discussion's call that is not its suggestion.
func errYoursDiscussion(id string) error {
	return fmt.Errorf("you discuss the person's ask %s: suggest a change to it with dunctl asks suggest %s (--words, --resolution, --done-when, --why); the person applies it, your parent works the item", id, id)
}

// yoursSuggest is a your-ask discussion's dunctl asks suggest: kept on its
// item for the person, nothing of it applied.
func (h *Harness) yoursSuggest(ctx context.Context, p asksParams) (string, error) {
	key := h.discussKey()
	if key == "" {
		return "", errors.New("dunctl asks suggest is a discussion's: the item's discussion suggests, the person applies")
	}
	mine := yoursOf(key)
	if mine == "" {
		return "", errChildAsks
	}
	if id := strings.TrimSpace(p.ID); id != "" && id != mine {
		return "", fmt.Errorf("you discuss %s, not %s", mine, id)
	}
	link, err := h.yourAsksLink()
	if err != nil {
		return "", err
	}
	g := proto.YourAskSuggestion{ID: mine, Words: strings.TrimSpace(p.Words), Resolution: strings.TrimSpace(p.Resolution), DoneWhen: strings.TrimSpace(p.DoneWhen), Why: strings.TrimSpace(p.Why)}
	if _, err := link.RecordAsks(ctx, proto.YoursRecord{Suggest: &g}); err != nil { // dund names this session as its agent (subject.go)
		return "", err
	}
	return "Suggested on " + mine + ": the person sees it on the item and applies it or not. Tell them what you suggested and why.", nil
}
