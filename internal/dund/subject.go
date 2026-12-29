package dund

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The subject map (6e; docs/sessions.md "Discussions"; docs/notes/
// coordinators-and-asks.md). A discussion and an artifact chat are spawned
// sessions, each with its spawner's key for what it is of
// (PlanSpawnReq.Subject: a step id, "yours:<id>", "item:<ref>",
// "review:<hex>", "artifact:<path>"). dund keeps one open child per
// (spawner, key): a spawn with a key an open child has answers with that
// child (Started false), single-flight under subjectMu. Find looks it up
// and starts none.
//
//   - A discussion's turns are the person's: its spawner hears from it only
//     when it ends. The spawner ends it (subject_end): with a message, sent
//     by the one message verb, whose reply is its report (noteSettle), or
//     with none (a your ask archived, a review decided). Ended, its engine
//     stops; its row and transcript stay, and the next spawn of its key
//     starts a new one.
//   - A discussion is in no queue: the person waits on it. It counts against
//     agents.discussions (4), not agents.max or plans.running. A fifth is
//     refused, naming the cap.
//   - A discussion's change to its item (revise, withdraw, interpret, a
//     changed file) is its spawner's plan's: dund sends it to the spawner's
//     engine as the control subject-edit and waits for its answer
//     (subject_edit). The spawner's engine owns the item and its turn order;
//     the discussion owns its own transcript.
//   - An artifact chat is a brief's child with a key: in the queue, against
//     agents.max; refused when its spawner's children running are at
//     agents.max (it would not start now).

// discussionsMax is agents.discussions now (harness.DiscussionsMax). Tests
// swap it.
var discussionsMax = func() int { return harness.DiscussionsMax(dunconfig.LoadConfig().Nudges, os.Getenv) }

// subjectEditWait bounds a discussion's wait for its spawner's engine's
// answer to subject-edit: the engine may have to start first. A timer: the
// answer is an event that may never come (the spawner's engine gone).
var subjectEditWait = 2 * time.Minute

// subjectEditCtl is the control (and its answer's id) dund sends a
// spawner's engine for a discussion's change to its item.
const subjectEditCtl = "subject-edit"

// subjects pairs dund's subject-edit controls with their answers.
type subjects struct {
	mu    sync.Mutex // the subject map's single flight: find, then spawn
	editM sync.Mutex
	edits map[string]chan proto.ControlEvent
}

// subjectChild is spawner's open child keyed key, nil none.
func (s *Service) subjectChild(spawner, key string) *session {
	for _, c := range s.children(spawner) {
		c.actMu.Lock()
		open := c.child != nil && c.child.Subject == key && !c.child.Ended
		c.actMu.Unlock()
		if open {
			return c
		}
	}
	return nil
}

// openDiscussions is how many discussions spawner has open.
func (s *Service) openDiscussions(spawner string) int {
	n := 0
	for _, c := range s.children(spawner) {
		c.actMu.Lock()
		if c.child.discussion() && !c.child.Ended {
			n++
		}
		c.actMu.Unlock()
	}
	return n
}

// runningChildren is how many of spawner's queued children (not its
// discussions) run now.
func (s *Service) runningChildren(spawner string) int {
	n := 0
	for _, c := range s.children(spawner) {
		c.actMu.Lock()
		queued := c.inQueue()
		c.actMu.Unlock()
		if queued && c.loaded() {
			n++
		}
	}
	return n
}

// subjectSpawn is planSpawn with a Subject: the open child keyed so, else
// (unless Find) a new one. spawn is planSpawn's start of a new session.
func (s *Service) subjectSpawn(from *session, req *proto.PlanSpawnReq, spawn func() (proto.PeerReply, error)) (proto.PeerReply, error) {
	key := strings.TrimSpace(req.Subject)
	s.subj.mu.Lock()
	defer s.subj.mu.Unlock()
	if c := s.subjectChild(from.id, key); c != nil {
		return proto.PeerReply{ID: c.id, Name: nameOr(s.sessionNames(c.owner)[c.id], c.id)}, nil
	}
	if req.Find {
		return proto.PeerReply{}, nil
	}
	if proto.IsDiscussion(key) {
		from.actMu.Lock()
		inDiscussion := from.child.discussion()
		from.actMu.Unlock()
		if inDiscussion { // outside the queue: discussions under discussions would have no bound
			return proto.PeerReply{}, errors.New("plan_spawn: a discussion opens no discussion of its own: ask your spawner, or spawn a child")
		}
		if strings.TrimSpace(req.Say) == "" {
			return proto.PeerReply{}, errors.New("plan_spawn: a discussion needs its first message (say)")
		}
		if n, lim := s.openDiscussions(from.id), discussionsMax(); n >= lim {
			return proto.PeerReply{}, fmt.Errorf("plan_spawn: this session has %s open (agents.discussions %d): one ends when the person answers or closes its item", numfmt.Plural(n, "discussion", "discussions"), lim)
		}
	} else if n, lim := s.runningChildren(from.id), agentsMax(); lim > 0 && n >= lim {
		return proto.PeerReply{}, fmt.Errorf("plan_spawn: this session has %s running (agents.max %d): open the chat again when one finishes", numfmt.Plural(n, "child", "children"), lim)
	}
	rep, err := spawn()
	rep.Started = err == nil
	return rep, err
}

// briefFile is where a discussion's brief is kept for its engine
// (--brief-file): beside its transcript.
func briefFile(ws, id string) string {
	return strings.TrimSuffix(harness.SessionFile(ws, id), ".jsonl") + ".brief.md"
}

// endSubject is peer op subject_end: from ends its child keyed r.Key. With
// a text the child is told it by the one message verb, and its next turn's
// end is its report (noteSettle); with none it ends now, reporting
// nothing. No open child: nothing to end.
func (s *Service) endSubject(from *session, r *proto.SubjectReq) error {
	if r == nil || strings.TrimSpace(r.Key) == "" {
		return errors.New("subject_end: no key")
	}
	c := s.subjectChild(from.id, strings.TrimSpace(r.Key))
	if c == nil {
		return nil
	}
	if strings.TrimSpace(r.Text) == "" {
		c.actMu.Lock()
		c.child.Ended = true
		c.actMu.Unlock()
		s.subjectEnded(c, "its spawner closed it")
		return nil
	}
	c.actMu.Lock()
	c.child.Ending = true
	c.actMu.Unlock()
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
	name := nameOr(s.sessionNames(from.owner)[from.id], from.id)
	_, err := s.deliver(from.owner, message{from: from.id, fromName: name, src: from, to: c.id, text: r.Text, wake: true})
	return err
}

// subjectEnded keeps c's end and stops its engine: its row and transcript
// stay; its queued commands go.
func (s *Service) subjectEnded(c *session, why string) {
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
	c.actMu.Lock()
	c.queued = nil
	c.actMu.Unlock()
	s.plans.Forget(c.id)
	if c.loaded() {
		c.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: "stopped by dund: " + why}))
		c.stop()
	}
}

// subjectEdit is peer op subject_edit: from, a discussion, changes its item
// on its spawner's plan. dund sends it to the spawner's engine (started
// for it, past the queue, as the person's word is) and answers with the
// engine's answer.
func (s *Service) subjectEdit(from *session, r *proto.SubjectReq) (string, error) {
	if r == nil || strings.TrimSpace(r.Kind) == "" {
		return "", errors.New("subject_edit: no change")
	}
	from.actMu.Lock()
	rec, spawner := from.child, from.spawnedBy
	open := rec.discussion() && !rec.Ended
	key := ""
	if rec != nil {
		key = rec.Subject
	}
	from.actMu.Unlock()
	if !open {
		return "", errors.New("subject_edit: this session discusses no item of its spawner's")
	}
	p := s.byID(spawner)
	if p == nil {
		return "", fmt.Errorf("subject_edit: its spawner %s is gone", spawner)
	}
	q := proto.SubjectReq{Key: key, Kind: r.Kind, Params: r.Params, Child: from.id, ChildName: nameOr(s.sessionNames(from.owner)[from.id], from.id)}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	q.RID = hex.EncodeToString(b)
	ans := make(chan proto.ControlEvent, 1)
	s.subj.editM.Lock()
	if s.subj.edits == nil {
		s.subj.edits = map[string]chan proto.ControlEvent{}
	}
	s.subj.edits[q.RID] = ans
	s.subj.editM.Unlock()
	defer func() {
		s.subj.editM.Lock()
		delete(s.subj.edits, q.RID)
		s.subj.editM.Unlock()
	}()
	action, _ := json.Marshal(q)
	if err := p.sendNow(proto.NewCommand("", &proto.ControlCmd{ID: subjectEditCtl, Action: string(action)})); err != nil {
		return "", fmt.Errorf("subject_edit: its spawner %s: %w", spawner, err)
	}
	t := time.NewTimer(subjectEditWait)
	defer t.Stop()
	select {
	case ev := <-ans:
		var out struct {
			Text  string `json:"text"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(ev.Message), &out); err != nil {
			return "", fmt.Errorf("subject_edit: its spawner's answer: %q", ev.Message)
		}
		if out.Error != "" {
			return "", errors.New(out.Error)
		}
		return out.Text, nil
	case <-s.done:
		return "", errors.New("subject_edit: dund is closing")
	case <-t.C:
		return "", fmt.Errorf("subject_edit: its spawner %s did not answer in %s", spawner, subjectEditWait)
	}
}

// subjectEditDone takes a spawner's engine's answer to subject-edit.
func (s *Service) subjectEditDone(ev proto.ControlEvent) {
	s.subj.editM.Lock()
	ans := s.subj.edits[ev.Action]
	s.subj.editM.Unlock()
	if ans != nil {
		select {
		case ans <- ev:
		default:
		}
	}
}

// heardInDiscussion: the person said words in the chat of spawner's
// discussion of step: a reading there is checked against its own chat
// (planasks.go interpret).
func (s *Service) heardInDiscussion(spawner, step, words string) bool {
	c := s.subjectChild(spawner, step)
	return c != nil && s.heard.Said(c.id, words)
}

// discussionAsSpawner is the session a discussion's your-asks call is
// made for: its spawner, with agent its id, when from discusses one of its
// spawner's asks; else from itself.
func (s *Service) discussionAsSpawner(from *session) (*session, string) {
	from.actMu.Lock()
	rec, spawner := from.child, from.spawnedBy
	yours := rec != nil && !rec.Ended && strings.HasPrefix(rec.Subject, "yours:")
	from.actMu.Unlock()
	if !yours || spawner == "" || spawner == plansvc.Person {
		return from, ""
	}
	if p := s.byID(spawner); p != nil {
		return p, from.id
	}
	return from, ""
}
