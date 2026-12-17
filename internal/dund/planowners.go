package dund

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Spawned plan owners, dund's half (harness/planspawn.go; docs/sessions.md
// "Spawned plan owners"). plan_spawn registers a session that owns a plan
// and sends it, through send (queued until it has a running slot:
// planslots.go), the controls and the message a person would: plan-owner (who
// spawned it), plan-import (the plan), until (its stop condition) and the
// kickoff. plan_report carries an owner's word to its originator through the
// scheduler, as `/schedule --to` would: a message that wakes a session
// asleep, marked "[scheduled … from session <owner>]". No new channel.

// inheritedFlags are the spawner's engine flags an owner keeps: where its
// commands run (--docker, --docker-network) and the data policy (--data).
// A spawn is never a way out of the spawner's confinement.
var inheritedFlags = []string{"--docker", "--docker-network", "--data"}

// planSpawn starts a plan owner for session from. Quick, and no engine
// starts here: the session is registered on a transcript of its own
// (harness.NewSessionFile, as a fork's is) and its controls and kickoff
// go through send, which queues them until the owner has a running slot
// (planslots.go). Spawning 16 at once is 16 registrations; plans.running
// of them start.
func (s *Service) planSpawn(from *session, req *proto.PlanSpawnReq) (proto.PeerReply, error) {
	switch {
	case req == nil:
		return proto.PeerReply{}, errors.New("plan_spawn: no request")
	case strings.TrimSpace(req.Text) == "":
		return proto.PeerReply{}, errors.New("plan_spawn: the plan is empty")
	case strings.TrimSpace(req.Folder) == "":
		return proto.PeerReply{}, errors.New("plan_spawn: no folder")
	case req.Budget != nil && (*req.Budget < 0 || math.IsNaN(*req.Budget) || math.IsInf(*req.Budget, 0)):
		return proto.PeerReply{}, errors.New("plan_spawn: the budget is an amount in USD, 0 for none")
	}
	by := from.id
	if req.Person {
		by = proto.PlanOwnerOf
	}
	args := slices.Clone(req.Args)
	for _, name := range inheritedFlags {
		args = append(args, copyFlag(from.args, name)...)
	}
	if flagOf(args, "--model") == "" {
		// Its model is the spawner's, on the spawner's provider, unless named.
		for _, name := range []string{"--model", "--url"} {
			args = append(args, copyFlag(from.args, name)...)
		}
	}
	if err := checkArgs(args); err != nil {
		return proto.PeerReply{}, err
	}
	ws, err := NormalizeWorkspace(req.Folder)
	if err != nil {
		return proto.PeerReply{}, err
	}
	if s.isClosing() {
		return proto.PeerReply{}, errors.New("service is shutting down")
	}
	_, budget := planKnobs()
	if req.Budget != nil {
		budget = *req.Budget
	}
	byName := ""
	if by != proto.PlanOwnerOf {
		byName = s.sessionNames(from.owner)[by]
	}
	s.mu.Lock()
	id, err := s.newOwnerFile(ws)
	if err != nil {
		s.mu.Unlock()
		return proto.PeerReply{}, err
	}
	ses := &session{svc: s, id: id, workspace: ws, owner: from.owner, members: []string{from.owner},
		args: args, log: proto.NewLog(id, logCapacity), ownWT: hasFlag(args, "--worktree")}
	ses.spawnedBy, ses.planUntil, ses.budget, ses.budgetAdd = by, req.Until, budget, budget
	owner, _ := json.Marshal(map[string]string{"by": by, "by_name": byName})
	plan, _ := json.Marshal(map[string]string{"text": req.Text})
	// Queued whole before anyone can start it: an owner seen between two of
	// its first commands would look idle.
	for _, c := range []any{
		&proto.ControlCmd{ID: "plan-owner", Action: string(owner)},
		&proto.ControlCmd{ID: "plan-import", Action: string(plan)},
		&proto.ControlCmd{ID: "until", Action: req.Until},
		&proto.User{Content: ownerKickoff(by, byName)},
	} {
		ses.queued = append(ses.queued, proto.NewCommand("", c))
	}
	s.sessions[id] = ses
	s.mu.Unlock()
	s.plans.mu.Lock()
	s.plans.wait[id] = time.Now()
	s.plans.mu.Unlock()
	if err := s.saveRegistry(); err != nil {
		return proto.PeerReply{}, fmt.Errorf("session %s is made, but its plan could not be kept for it: %w", id, err)
	}
	s.planKick() // it starts now when a slot is free
	note := s.planWaitNote(ses)
	if budget > 0 {
		note = strings.TrimSpace(note + fmt.Sprintf(" Its spend budget is $%s, as the gateway reports cost: at it, the plan pauses and the person is asked; a model that reports no cost cannot trip it.", money(budget)))
	}
	return proto.PeerReply{ID: id, Name: nameOr(s.sessionNames(from.owner)[id], id), Sent: note}, nil
}

// newOwnerFile makes an owner's empty transcript in ws and names it: a
// session id as dun makes them (the time, and -N after the first), not
// one dund has already, in any folder (16 spawned in one second).
// s.mu is held.
func (s *Service) newOwnerFile(ws string) (string, error) {
	dir := harness.RootDir(ws)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("plan_spawn: %w", err)
	}
	base := time.Now().Format("20060102-150405")
	for n := 1; n <= 999; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		if _, taken := s.sessions[id]; taken {
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, id+".jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("plan_spawn: %w", err)
		}
		f.Close()
		return id, nil
	}
	return "", errors.New("plan_spawn: no session id free this second; try again")
}

// copyFlag is name's tokens in args (either spelling, its value with it),
// the last one given.
func copyFlag(args []string, name string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == name && takesValue[name] && i+1 < len(args):
			out = []string{name, args[i+1]}
			i++
		case args[i] == name || strings.HasPrefix(args[i], name+"="):
			out = []string{args[i]}
		}
	}
	return out
}

// ownerKickoff is the owner's first message: what it is for, and that its
// closes are its own (Carl 2026-12-16: an owner closes its plan itself when
// its checks pass, as steps close today, and then reports).
func ownerKickoff(by, byName string) string {
	who := "the person"
	if by != proto.PlanOwnerOf {
		who = "session " + nameOr(byName, by)
	}
	return "[plan owner] You own this session's plan ($DUN_PLAN; dunctl plan show), spawned by " + who + ". " +
		"Carry it out to completion: work each step, and close it yourself with `dunctl plan close N --account \"…\"` once its done-when check passes; nobody confirms a close. " +
		"A step that waits on someone: `dunctl plan block N --blocked-by <who> --reason \"…\"`. " +
		"A question for the person (a choice, a document to approve, images to pick from): `dunctl plan ask N \"…\"`; it does not hold your turn, so go on with the other steps, and the answer arrives as a message. " +
		"dun tells " + who + " when the plan is done, when a step is blocked on someone, and when your run stops short: you need not message it."
}

// planReport delivers an owner's word to its originator: through the
// scheduler, due now, as `/schedule --to <originator>` would. For the
// person nothing is sent: the owner's session shows it.
func (s *Service) planReport(from *session, text string) (proto.PeerReply, error) {
	from.actMu.Lock()
	by := from.spawnedBy
	from.actMu.Unlock()
	switch {
	case by == "":
		return proto.PeerReply{}, errors.New("plan_report: this session was not spawned to own a plan")
	case strings.TrimSpace(text) == "":
		return proto.PeerReply{}, errors.New("plan_report: nothing to say")
	case by == proto.PlanOwnerOf:
		return proto.PeerReply{ID: by, Name: by}, nil
	case s.sched == nil:
		return proto.PeerReply{}, errors.New("plan_report: dund has no scheduler")
	}
	if _, err := s.Get(from.owner, by); err != nil {
		return proto.PeerReply{}, fmt.Errorf("plan_report: the session that spawned this one (%s) is gone", by)
	}
	names := s.sessionNames(from.owner)
	s.sched.add(schedEntry{Owner: from.owner, SchedEntry: proto.SchedEntry{Session: by, At: s.sched.now(),
		Text: text, By: from.id, ByName: names[from.id]}})
	return proto.PeerReply{ID: by, Name: nameOr(names[by], by)}, nil
}
