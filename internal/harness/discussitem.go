package harness

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

// Discussing a file or a link an agent's message named (Carl 2026-12-21:
// "Right now, we pull linked files and url-s, I treat these as agent
// artifacts that can also be discussed. So, imagine me asking about a
// mockup, and for one of the mockups, I want to adjust it, so I chat with
// it"; "Or it references a design document, I should be able to click on
// that and discuss with that as well"; docs/asks.md "Items and their
// discussions"). The same machinery as a step's discussion (discuss.go),
// keyed "item:<path or url>" (no step id starts so): one sub-agent of the
// session whose message named it, started when the person first writes to
// it, found again after (the key is kept in the child's agent.json, as
// the other keys are). The desk says what it is: produced (the ask wrote
// it) or referenced (it was only named), and the step it is under, if
// any. Either way the discussion edits the file itself, in place, as a
// new version, when the person asks for it there (Carl 2026-12-27: "the
// subagent doesn't think they can edit the file, super annoying"): the
// request in the file's own chat is the person's approval for that file
// alone. Another file, and an act that cannot be undone (publish, send,
// delete), stay a proposal to the parent (reviseToParent). Its owner is
// told of each new version (noteItemChange), and a write over a version
// it has not read is refused (withItemGuard). It reports to its parent
// when it ends, as a step's does.

// itemKeyPrefix marks a discussion's key as a file's or a link's.
const itemKeyPrefix = "item:"

// itemOf is the file or link a discussion key names, "" none.
func itemOf(key string) string {
	ref, ok := strings.CutPrefix(key, itemKeyPrefix)
	if !ok {
		return ""
	}
	return ref
}

// ItemInfo is the desk's account of an item (the discuss control's item,
// as JSON): wrote (the ask produced it) or refers (it only named it), and
// the step of the ask's plan it is under ("" the ask itself).
type ItemInfo struct {
	Kind string `json:"kind"`
	Step string `json:"step,omitempty"`
}

// Produced: the ask wrote the item, so its discussion may revise it.
func (i ItemInfo) Produced() bool { return i.Kind == "wrote" }

// DiscussItem is the discussion of the item key names ("item:<ref>"):
// the sub-agent that discusses it, started when start and there is none,
// briefed with info (ItemInfo as JSON; none: a referenced item).
func (h *Harness) DiscussItem(key, info string, start bool) (DiscussResult, error) {
	if h.parent != nil {
		return DiscussResult{}, errors.New(depthRefusal())
	}
	key = strings.TrimSpace(key)
	ref := strings.TrimSpace(itemOf(key))
	if ref == "" {
		return DiscussResult{}, fmt.Errorf("discuss: %q names no file or link", key)
	}
	key = itemKeyPrefix + ref
	if sa := h.discussionOf(key); sa != nil {
		return DiscussResult{Agent: sa.num}, nil
	}
	if !start {
		return DiscussResult{}, nil
	}
	var it ItemInfo
	if strings.TrimSpace(info) != "" {
		if err := json.Unmarshal([]byte(info), &it); err != nil {
			return DiscussResult{}, fmt.Errorf("discuss: the item's account: %v", err)
		}
	}
	var n *taskgraph.Node
	g := h.currentPlan()
	if it.Step != "" && g != nil {
		n = g.Get(it.Step)
	}
	r, err := h.startDiscussion(key, "discussion of "+ref, "discusses "+ref, itemBrief(g, n, ref, it))
	if err != nil {
		return r, err
	}
	if sa := h.discussionOf(key); sa != nil {
		sum := fileSum(h.itemPath(ref))
		sa.mu.Lock()
		sa.itemStep, sa.itemProduced, sa.itemSum = it.Step, it.Produced(), sum
		sa.mu.Unlock()
	}
	return r, nil
}

// itemPath is ref as a file on this host ("" a link): a relative one
// against the session's workspace.
func (h *Harness) itemPath(ref string) string {
	if strings.Contains(ref, "://") {
		return ""
	}
	if !filepath.IsAbs(ref) {
		ref = filepath.Join(h.cfg.Workspace, ref)
	}
	return ref
}

// fileSum is path's content's sum, "" none (no such file, or a link).
func fileSum(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// noteItemChange tells the item's owner (s's parent) when a run of its
// discussion left the item changed (Carl 2026-12-21: "parents get
// notified when their assets are modified"): what changed, by whom and
// why, as one resolution. It wakes the owner when the item is under a
// step still open (its next step may depend on it); otherwise it goes in
// quietly. The first look only takes the sum.
func (s *subAgent) noteItemChange(key string) {
	ref := itemOf(key)
	p := s.parent
	sum := fileSum(p.itemPath(ref))
	s.mu.Lock()
	was, step, produced := s.itemSum, s.itemStep, s.itemProduced
	s.itemSum = sum
	s.mu.Unlock()
	if was == "" || sum == "" || sum == was {
		return
	}
	_, _, final, _ := s.snapshot()
	why := strings.Join(strings.Fields(final), " ")
	if r := []rune(why); len(r) > 300 {
		why = string(r[:299]) + "…"
	}
	what := []string{fmt.Sprintf("Changed by agent #%d, its discussion with the person, at their request.", s.num)}
	if why != "" {
		what = append(what, "It says: "+why)
	}
	if !produced {
		what = append(what, "You did not write it: check that the change is wanted.")
	}
	open := false
	if step != "" {
		if g := p.currentPlan(); g != nil {
			if n := g.Get(step); n != nil && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
				open = true
			}
		}
	}
	r := plansvc.Resolution{Item: ref, Event: "revised", What: what, Wake: open}
	if open {
		r.Next = []string{"Step " + step + " is open: take the new version into account."}
		p.notifyAndWake(r.Notice().Text())
		return
	}
	p.notifyQuietly(r.Notice().Text())
}

// itemBrief is an item's discussion's first message.
func itemBrief(g *taskgraph.Graph, n *taskgraph.Node, ref string, it ItemInfo) string {
	var b strings.Builder
	what := "a file or link your parent's chat named"
	if it.Produced() {
		what = "a file or link your parent wrote"
	}
	fmt.Fprintf(&b, "Discuss one item with the person: %s, %s", what, ref)
	if n != nil {
		fmt.Fprintf(&b, ", under step %s of its plan", n.ID)
	}
	b.WriteString(".\n\nThe person opened it to talk it over with you, apart from your parent's chat.")
	if g != nil {
		if goal := strings.TrimSpace(g.Goal); goal != "" {
			b.WriteString(" Your parent's goal: " + goal + ".")
		}
	}
	if n != nil {
		b.WriteString("\n\nThe step, as your parent's plan has it:\n\n" + planfile.Section(g, n.ID))
	}
	b.WriteString("\nWhat you do:\n- Read it first (a file with read, a link with the tools you have), then answer the person's questions about it.\n")
	if strings.Contains(ref, "://") {
		b.WriteString("- It is a link: you cannot change it. Asked to, say what you would change; your report takes it to your parent.\n")
	} else {
		b.WriteString("- Asked to change it, change it yourself, in place: the person's request in this chat is their approval for this file alone. " +
			"Edit it with write, never with a shell command (and render it again if it is made from another, a mockup from its HTML), " +
			"then say in a line or two what changed. That is its new version; your parent is told.\n" +
			"- If it changed since you read it (your parent or the person wrote it meanwhile), write refuses: read it again and make the change on the new text, never over it.\n")
	}
	b.WriteString("- Anything beyond this file (another file, or an act that cannot be undone: publish, send, delete) you never do. " +
		"Stage it as a proposal: run dunctl propose with the change (--name the file, --text the new content), --use, --why, --tldr and --risks. " +
		"It goes to your parent, which proposes it to the person; tell them so.\n")
	b.WriteString(askParentLine)
	b.WriteString("- " + withPerson)
	b.WriteString("- Your replies go to the person, not to your parent. When the discussion ends, your reply then is your report to your parent: " +
		"what they asked, what you answered and what changed.\n" +
		"- Anything beyond this item, the person takes to your parent.\n\n" +
		"Start with the item in two or three lines; then wait for the person.")
	return b.String()
}

// askParentLine is every discussion's word on its parent's reasons (Carl
// 2026-12-21: "children can ask parents for more context"): its plan
// first, then a question, which its parent answers in its next turn.
const askParentLine = "- Asked why your parent did something (chose X, wrote it so), read its plan ($DUN_PLAN) and the files first; " +
	"if they do not say, run dunctl ask \"<question>\" and end your turn: your parent answers in its next turn, and its answer is your next message.\n"

// stepHasItems: n has deliverables (its files:, its artifact:, its
// report) or linked items (an owner it was delegated to, a sub-agent on
// it, needs on other plans' steps), each of which the person may want to
// talk over with the step's session (docs/asks.md "Items and their
// discussions").
func stepHasItems(n *taskgraph.Node) bool {
	return len(planfile.Files(n)) > 0 || planfile.Meta(n, planfile.MetaArtifact) != "" || n.Result != "" ||
		planfile.Delegate(n) != "" || strings.HasPrefix(n.Owner, "child ") || len(planfile.XNeeds(n)) > 0
}

// withItemGuard refuses an item discussion's write to its file when the
// file changed since the discussion last read or wrote it: its parent or
// the person wrote it meanwhile, and a write then would drop their
// version (Carl 2026-12-27). The discussion reads it again and makes its
// change on the new text. The version is the content's sum (fileSum),
// taken on each read and each write of the file by this discussion; a
// file not there yet takes any write. Only write is guarded: the brief
// says to change the file with write, never a shell command.
func withItemGuard(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		sa := h.self
		name := tc.Function.Name
		if sa == nil || h.parent == nil || (name != toolWrite && name != "file_read" && name != toolRead) {
			return inner(ctx, tc)
		}
		key, _ := sa.discussState()
		ref := itemOf(key)
		if ref == "" {
			return inner(ctx, tc) // not an item's discussion
		}
		path := h.parent.itemPath(ref)
		var a struct {
			Path string `json:"path"`
		}
		if path == "" || json.Unmarshal([]byte(tc.Function.Arguments), &a) != nil || a.Path == "" {
			return inner(ctx, tc)
		}
		abs := a.Path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(h.Workspace(), abs)
		}
		if filepath.Clean(abs) != filepath.Clean(path) {
			return inner(ctx, tc)
		}
		if name == toolWrite {
			sa.mu.Lock()
			read := sa.itemRead
			sa.mu.Unlock()
			if now := fileSum(path); now != "" && now != read {
				what := "it changed since you last read it: your parent or the person wrote it meanwhile"
				if read == "" {
					what = "you have not read it in this chat yet"
				}
				return llm.TextResult("ERROR: write refused: " + ref + ": " + what + ". Read it again, then make your change on the text it has now; never write over their version."), nil
			}
		}
		out, err := inner(ctx, tc)
		if err == nil && !strings.HasPrefix(out.Text, "ERROR") {
			sum := fileSum(path)
			sa.mu.Lock()
			sa.itemRead = sum
			sa.mu.Unlock()
		}
		return out, err
	}
}
