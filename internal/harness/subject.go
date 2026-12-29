package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Discussions and artifact chats are spawned sessions (6e; docs/sessions.md
// "Discussions"; dund subject.go). The spawner keys each by what it is of
// (a step id, "yours:<id>", "item:<ref>", "review:<hex>",
// "artifact:<path>"); dund keeps one open child per (spawner, key) and
// starts it with --subject <spawner>#<key> (Config.Subject).
//
// Who owns what:
//   - The discussion's transcript is its own session's. Its turns are the
//     person's and its own, in its chat: nobody else takes a turn there.
//   - The item is the spawner's: its plan step, its proposal, its ask. A
//     discussion's change to it (revise, withdraw, interpret, a changed
//     file) is sent through dund to the spawner's engine (subject_edit),
//     which makes it on its plan, tells its own model, and answers
//     (SubjectEdit). Its report reaches the spawner as a message, once,
//     when the spawner ends it (EndSubject).

// SubjectLink is a PeerLink with dund's subject ops (cmd/dun's peerLink).
type SubjectLink interface {
	// EndSubject ends this session's child keyed key: text is the end's
	// message to it, whose reply is its report; "" ends it with none.
	EndSubject(ctx context.Context, key, text string) error
	// EditSubject is a discussion's change to its item, made by its
	// spawner's engine (SubjectEdit): kind and the call's params; the
	// answer is the spawner's.
	EditSubject(ctx context.Context, kind string, params json.RawMessage) (string, error)
}

// subjectParts are h's Subject: its spawner and key ("" "" none).
func (h *Harness) subjectParts() (spawner, key string) {
	s, k, ok := strings.Cut(h.cfg.Subject, "#")
	if !ok {
		return "", ""
	}
	return s, k
}

// discussKey is the key of the item h discusses, "" when h is no
// discussion (an artifact chat is none).
func (h *Harness) discussKey() string {
	if _, k := h.subjectParts(); proto.IsDiscussion(k) {
		return k
	}
	return ""
}

// stepDiscussion: key is a plan step's discussion's (not a your ask's, an
// item's, a review's).
func stepDiscussion(key string) bool {
	return key != "" && yoursOf(key) == "" && itemOf(key) == "" && reviewOf(key) == "" && closedOf(key) == "" && proto.IsDiscussion(key)
}

// subjectLink is h's link to dund's subject ops, or why there is none.
func (h *Harness) subjectLink() (SubjectLink, error) {
	link, _ := h.cfg.Peers.(SubjectLink)
	if link == nil {
		return nil, errors.New("this session runs without dund: a discussion is a session dund starts")
	}
	return link, nil
}

// editSubject is a discussion's change to its item: sent to its spawner's
// engine, which answers.
func (h *Harness) editSubject(ctx context.Context, kind string, params any) (string, error) {
	if spawner, k := h.subjectParts(); closedOf(k) != "" { // a closed ask's discussion changes nothing: it tells its parent
		return "", errClosedDiscussion(closedOf(k), sessionAddress(spawner))
	}
	link, err := h.subjectLink()
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	return link.EditSubject(ctx, kind, b)
}

// subjectNotes are the spawner's records of its item discussions'
// accounts (DiscussItem), for a changed file's notice. Lost with the
// engine: a change after a restart is told as an item it did not write.
type subjectNotes struct {
	mu    sync.Mutex
	items map[string]ItemInfo
}

func (n *subjectNotes) set(key string, it ItemInfo) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.items == nil {
		n.items = map[string]ItemInfo{}
	}
	n.items[key] = it
}

func (n *subjectNotes) get(key string) ItemInfo {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.items[key]
}

// editParams are a subject edit's params, as the discussion's dunctl call
// sent them: revise's, withdraw's and interpret's fields, and a changed
// file's.
type editParams struct {
	ID string `json:"id"`
	proposeParams
	Question  string   `json:"question"`
	Options   []string `json:"options"`
	Recommend string   `json:"recommend"`
	Reason    string   `json:"reason"`
	As        string   `json:"as"`
	Words     string   `json:"words"`
	Note      string   `json:"note"`
	Message   string   `json:"message"`
	// Said: a changed file's ("changed"): what the discussion said of it.
	Said string `json:"said"`
}

// SubjectEdit is dund's control subject-edit: discussion r.Child's change
// to the item r.Key names, made here, on this session's plan. This
// engine's model is told, as it was of an in-process discussion's.
func (h *Harness) SubjectEdit(ctx context.Context, r proto.SubjectReq) (string, error) {
	var p editParams
	if len(r.Params) > 0 {
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return "", err
		}
	}
	who := r.ChildName
	if who == "" {
		who = r.Child
	}
	if r.Child != "" && r.Child != who {
		who += " (" + r.Child + ")"
	}
	key := strings.TrimSpace(r.Key)
	if r.Kind == "changed" {
		return "", h.itemChanged(key, who, p)
	}
	if c := closedOf(key); c != "" { // a closed ask's discussion changes nothing (docs/asks.md "Closed asks")
		return "", errClosedDiscussion(c, sessionAddress(h.SessionID()))
	}
	if !stepDiscussion(key) {
		return "", fmt.Errorf("you discuss %s: it has no step of your parent's to change", key)
	}
	if ref := strings.TrimSpace(p.ID); ref != "" {
		if step, _ := h.stepOfRef(ctx, ref); step != key {
			return "", fmt.Errorf("you discuss step %s: it is the one item you may revise or withdraw, not %s", key, ref)
		}
	}
	switch r.Kind {
	case "revise":
		out, d, question, err := h.reviseStep(ctx, key, "discussion", p)
		if err != nil {
			return "", err
		}
		what := "proposal"
		if question {
			what = "question"
		}
		h.notifyAndWake(fmt.Sprintf("%s revised your %s, step %s, with the person (the same item, its next version): %s", who, what, key, d))
		return out, nil
	case "withdraw":
		if err := h.withdrawProposal(ctx, key, "discussion", p.Reason); err != nil {
			return "", err
		}
		h.notifyAndWake(fmt.Sprintf("%s withdrew your proposal, step %s, with the person: %s", who, key, strings.TrimSpace(p.Reason)))
		return fmt.Sprintf("Step %s withdrawn: kept as withdrawn with its discussion; the person is told why.", key), nil
	case "interpret":
		return h.interpretFor(ctx, key, who, p)
	}
	return "", fmt.Errorf("subject-edit: %q is no change", r.Kind)
}

// itemChanged is an item discussion's word that its file changed (Carl
// 2026-12-21: "parents get notified when their assets are modified"): this
// session is told what changed, by whom and why, as one resolution. It is
// woken when the item is under a step still open (its next step may
// depend on it); otherwise it is told quietly.
func (h *Harness) itemChanged(key, who string, p editParams) error {
	ref := itemOf(key)
	if ref == "" {
		return fmt.Errorf("%s is no file's discussion", key)
	}
	it := h.subjects.get(key)
	what := []string{fmt.Sprintf("Changed by %s, its discussion with the person, at their request.", who)}
	if why := oneLine(strings.Join(strings.Fields(p.Said), " "), 300); why != "" {
		what = append(what, "It says: "+why)
	}
	if !it.Produced() {
		what = append(what, "You did not write it: check that the change is wanted.")
	}
	open := false
	if it.Step != "" {
		if n := h.currentPlan().Get(it.Step); n != nil && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
			open = true
		}
	}
	res := plansvc.Resolution{Item: ref, Event: "revised", What: what, Wake: open}
	if open {
		res.Next = []string{"Step " + it.Step + " is open: take the new version into account."}
		h.notifyAndWake(res.Notice().Text())
		return nil
	}
	h.notifyQuietly(res.Notice().Text())
	return nil
}
