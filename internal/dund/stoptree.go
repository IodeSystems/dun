package dund

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Stop all's sessions (proto.StopTree; docs/sessions.md "Stop all", docs/
// dun-acp.md "Stop all"). Since 6c every child is a spawned session, a
// dund row whose SpawnedBy is its parent: no engine reaches them, so dund
// stops them. StopTree on a session stops every session under it by
// SpawnedBy, every level:
//
//  1. Mark: each is stopped as a plan is at its budget's Stop (its plan
//     paused "stopped", plansvc.PausedStopped), its queued commands
//     dropped; once all are marked, out of the queue (a slot one gives
//     back starts no sibling not yet marked). Paused, the queue starts none of them,
//     an engine's exit does not queue one again (planHeld), a delivery
//     waits in its queued commands, and no session spawns under one
//     (budgetAbove, spawnOwner). The mark is taken until no session
//     comes under the tree that is not marked: a spawn registered before
//     its spawner's mark is found by the next look, one after it is
//     refused (spawnOwner looks under s.mu). The session itself is not
//     marked (its conversation goes on): it is in stoppingTree while the
//     stop runs, and spawnOwner refuses a spawn by it then.
//  2. Stop, deepest level first, each level at once: a running engine
//     gets its stop-all control (harness StopAll: its turn, its commands'
//     process groups, its calls) and dund waits for the answer, then its
//     engine is stopped (session.stop).
//
// The answer is proto.StopAllResult: Agents the sessions that were
// running or queued, Jobs and Calls what their engines ended, Failed
// what did not end. The person's own message to a stopped session still
// reaches it (sendPerson starts its engine); it stays paused for the
// queue and its spawns, as after the budget's Stop.

// treeStopAction prefixes the action of dund's stop-all control: the
// engine echoes it in its answer, and readEvents takes that answer for
// dund (not the session's clients, whose own stop-all has action "").
const treeStopAction = "tree "

// treeStopWait bounds the wait for an engine's stop-all answer: it waits
// for each command's kill (harness jobKillWait), all at once.
var treeStopWait = proto.TreeStopWait

// treeStops pairs dund's stop-all controls with their answers.
type treeStops struct {
	mu  sync.Mutex
	ans map[string]chan proto.ControlEvent
}

// StopTree stops every session under principal's session id by
// SpawnedBy (above).
func (s *Service) StopTree(principal, id string) (proto.StopAllResult, error) {
	return s.stopTree(principal, id, false)
}

// stopTree is StopTree; keepJobs stops each engine with no stop-all
// control first, so its background jobs (their own process groups) run
// on, as a standalone run's exit leaves them (endClientOwned).
func (s *Service) stopTree(principal, id string, keepJobs bool) (proto.StopAllResult, error) {
	var r proto.StopAllResult
	root, err := s.Get(principal, id)
	if err != nil {
		return r, err
	}
	if root.host != nil {
		return r, errLegacyChild(root)
	}
	s.mu.Lock()
	if s.stoppingTree == nil {
		s.stoppingTree = map[string]int{}
	}
	s.stoppingTree[id]++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.stoppingTree[id]--; s.stoppingTree[id] <= 0 {
			delete(s.stoppingTree, id)
		}
		s.mu.Unlock()
	}()
	marked := map[string]bool{}
	live := map[string]bool{} // running or queued when marked
	for fresh := true; fresh; {
		fresh = false
		for _, level := range s.treeLevels(id) {
			for _, c := range level {
				if !marked[c.id] {
					marked[c.id], fresh = true, true
					live[c.id] = s.markStopped(c)
				}
			}
		}
	}
	if len(marked) == 0 {
		return r, nil
	}
	// Out of the queue once every one is paused: a slot one gives back
	// starts no sibling not yet marked.
	for id := range marked {
		s.plans.Forget(id)
	}
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
	s.planPoke()
	levels := s.treeLevels(id)
	for i := len(levels) - 1; i >= 0; i-- {
		parts := make([]proto.StopAllResult, len(levels[i]))
		var wg sync.WaitGroup
		for j, c := range levels[i] {
			wg.Add(1)
			go func() {
				defer wg.Done()
				parts[j] = s.stopMarked(c, id, keepJobs)
			}()
		}
		wg.Wait()
		for j, c := range levels[i] {
			if live[c.id] {
				r.Agents = append(r.Agents, c.id)
			}
			r.Jobs = append(r.Jobs, parts[j].Jobs...)
			r.Calls = append(r.Calls, parts[j].Calls...)
			r.Failed = append(r.Failed, parts[j].Failed...)
		}
	}
	log.Printf("dund: stop all: %s: %d stopped, %d not ended", id, len(r.Agents), len(r.Failed))
	return r, nil
}

// treeLevels is the sessions under id by SpawnedBy: its children, then
// theirs, one slice a level, bounded by maxGrantChain.
func (s *Service) treeLevels(id string) [][]*session {
	var out [][]*session
	at := []string{id}
	seen := map[string]bool{id: true}
	for range maxGrantChain {
		var next []*session
		for _, p := range at {
			for _, c := range s.children(p) {
				if !seen[c.id] {
					seen[c.id] = true
					next = append(next, c)
				}
			}
		}
		if len(next) == 0 {
			break
		}
		out = append(out, next)
		at = at[:0]
		for _, c := range next {
			at = append(at, c.id)
		}
	}
	return out
}

// markStopped is step 1 for c: paused "stopped", its queued commands
// dropped; stopTree then takes the tree out of the queue. live: its engine ran, or it waited for a
// slot or had commands waiting (a start the queue had chosen, not yet
// begun).
func (s *Service) markStopped(c *session) (live bool) {
	queued := s.plans.Queued(c.id)
	// Under mu, as start's gate looks: a queue's start after this sees the
	// pause; one under way is waited for and is running, its stop in step 2.
	c.lockSettled()
	c.actMu.Lock()
	live = c.running || queued || len(c.queued) > 0
	c.spend.Paused = plansvc.PausedStopped
	c.queued = nil
	c.actMu.Unlock()
	c.mu.Unlock()
	return live // stopTree takes it out of the queue once the tree is marked
}

// stopMarked is step 2 for c: its engine's stop-all (not with keepJobs),
// then its engine stopped. root is the session the stop was asked on, for
// the log.
func (s *Service) stopMarked(c *session, root string, keepJobs bool) proto.StopAllResult {
	var r proto.StopAllResult
	c.mu.Lock()
	running := c.running
	c.mu.Unlock()
	if running && !keepJobs {
		got, err := s.engineStopAll(c)
		if err != nil {
			r.Failed = append(r.Failed, c.id+": "+err.Error())
		}
		r.Jobs, r.Calls = got.Jobs, got.Calls
		for _, f := range got.Failed {
			r.Failed = append(r.Failed, c.id+": "+f)
		}
	}
	c.personEnded(proto.NewCommand("", &proto.Stop{})) // nothing continues the cut turn
	c.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: "stopped with " + root + " (Stop all)"}))
	c.stop()
	return r
}

// engineStopAll sends c's engine the stop-all control and waits for its
// answer: the engine's exit, dund's close or treeStopWait end the wait.
func (s *Service) engineStopAll(c *session) (proto.StopAllResult, error) {
	var r proto.StopAllResult
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	rid := hex.EncodeToString(b)
	ans := make(chan proto.ControlEvent, 1)
	s.trees.mu.Lock()
	if s.trees.ans == nil {
		s.trees.ans = map[string]chan proto.ControlEvent{}
	}
	s.trees.ans[rid] = ans
	s.trees.mu.Unlock()
	defer func() {
		s.trees.mu.Lock()
		delete(s.trees.ans, rid)
		s.trees.mu.Unlock()
	}()
	c.mu.Lock()
	done := c.engDone
	c.mu.Unlock()
	if err := c.sendIfRunning(proto.NewCommand("", &proto.ControlCmd{ID: "stop-all", Action: treeStopAction + rid})); err != nil {
		return r, nil // it stopped meanwhile: nothing of it runs
	}
	t := time.NewTimer(treeStopWait)
	defer t.Stop()
	select {
	case ev := <-ans:
		if err := json.Unmarshal([]byte(ev.Message), &r); err != nil {
			return r, fmt.Errorf("its engine's answer to stop all: %q", ev.Message)
		}
		return r, nil
	case <-done:
		return r, nil
	case <-s.done:
		return r, errors.New("dund is closing")
	case <-t.C:
		return r, fmt.Errorf("its engine did not answer stop all in %s; its engine is stopped", treeStopWait)
	}
}

// treeStopDone takes an engine's answer to dund's stop-all (readEvents).
func (s *Service) treeStopDone(ev proto.ControlEvent) {
	rid, _ := strings.CutPrefix(ev.Action, treeStopAction)
	s.trees.mu.Lock()
	ans := s.trees.ans[rid]
	s.trees.mu.Unlock()
	if ans != nil {
		select {
		case ans <- ev:
		default:
		}
	}
}

// isTreeStop: ev is an engine's answer to dund's stop-all.
func isTreeStop(ev *proto.ControlEvent) bool {
	return ev.ID == "stop-all" && strings.HasPrefix(ev.Action, treeStopAction)
}

// spawnStoppedLocked refuses a spawn by session by while a Stop all
// stops its tree, or once it was stopped (s.mu held; above).
func (s *Service) spawnStoppedLocked(by string) error {
	if s.stoppingTree[by] > 0 {
		return fmt.Errorf("plan_spawn: session %s is being stopped with everything it started (Stop all): no new session starts under it", by)
	}
	p := s.sessions[by]
	if p == nil {
		return nil
	}
	p.actMu.Lock()
	stopped := p.spend.Paused == plansvc.PausedStopped
	p.actMu.Unlock()
	if stopped {
		return errStopped(by)
	}
	return nil
}

// spawnEnded refuses a spawn by from once its client left (clientrun.go):
// it is out of s.sessions then, where spawnStoppedLocked looks.
func spawnEnded(from *session) error {
	if from.ended.Load() {
		return fmt.Errorf("plan_spawn: session %s ended with its client (a client-owned session): no new session starts under it", from.id)
	}
	return nil
}

// errStopped refuses a spawn under a session stopped by the person
// (Stop all, or its budget's Stop).
func errStopped(id string) error {
	return fmt.Errorf("plan_spawn: session %s was stopped by the person (Stop all, or its budget's Stop): no new session starts under it", id)
}
