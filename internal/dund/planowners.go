package dund

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Spawned plan owners, dund's half (harness/planspawn.go; docs/sessions.md
// "Spawned plan owners"). plan_spawn creates a session that owns a plan,
// through the same Create every client's new session takes, and starts it
// with the controls and the message a person would send: plan-owner (who
// spawned it), plan-import (the plan), until (its stop condition) and the
// kickoff. plan_report carries an owner's word to its originator through the
// scheduler, as `/schedule --to` would: a message that wakes a session
// asleep, marked "[scheduled … from session <owner>]". No new channel.

// inheritedFlags are the spawner's engine flags an owner keeps: where its
// commands run (--docker, --docker-network) and the data policy (--data).
// A spawn is never a way out of the spawner's confinement.
var inheritedFlags = []string{"--docker", "--docker-network", "--data"}

// planSpawn starts a plan owner for session from.
func (s *Service) planSpawn(from *session, req *proto.PlanSpawnReq) (proto.PeerReply, error) {
	switch {
	case req == nil:
		return proto.PeerReply{}, errors.New("plan_spawn: no request")
	case strings.TrimSpace(req.Text) == "":
		return proto.PeerReply{}, errors.New("plan_spawn: the plan is empty")
	case strings.TrimSpace(req.Folder) == "":
		return proto.PeerReply{}, errors.New("plan_spawn: no folder")
	}
	by := from.id
	if req.Person {
		by = proto.PlanOwnerOf
	}
	limit := max(req.Max, 1)
	// One spawn at a time: the count and the create are one step, so two
	// spawns at once cannot both take the last place.
	s.ownersMu.Lock()
	defer s.ownersMu.Unlock()
	if n := s.openOwners(from.owner, by); n >= limit {
		who := "this session"
		if req.Person {
			who = "you"
		}
		return proto.PeerReply{}, fmt.Errorf("agents.owners: %d plan owners spawned by %s are open, the most at once (%d). "+
			"One finishes when its plan is done; remove one that stopped (/sessions), or raise the limit: dun nudges set agents.owners %d",
			n, who, limit, limit+1)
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
	id, err := s.Create(from.owner, req.Folder, args, "")
	if err != nil {
		return proto.PeerReply{}, err
	}
	ses, err := s.Get(from.owner, id)
	if err != nil {
		return proto.PeerReply{}, err
	}
	ses.actMu.Lock()
	ses.spawnedBy = by
	ses.actMu.Unlock()
	if err := s.saveRegistry(); err != nil {
		return proto.PeerReply{}, err
	}
	names := s.sessionNames(from.owner)
	byName := ""
	if by != proto.PlanOwnerOf {
		byName = names[by]
	}
	owner, _ := json.Marshal(map[string]string{"by": by, "by_name": byName})
	plan, _ := json.Marshal(map[string]string{"text": req.Text})
	for _, c := range []any{
		&proto.ControlCmd{ID: "plan-owner", Action: string(owner)},
		&proto.ControlCmd{ID: "plan-import", Action: string(plan)},
		&proto.ControlCmd{ID: "until", Action: req.Until},
		&proto.User{Content: ownerKickoff(by, byName)},
	} {
		if err := ses.send(proto.NewCommand("", c)); err != nil {
			return proto.PeerReply{}, fmt.Errorf("session %s started, but its plan did not reach it: %w", id, err)
		}
	}
	return proto.PeerReply{ID: id, Name: names[id]}, nil
}

// openOwners is how many of principal's sessions spawned by by still own
// an open plan (or none yet: the import has not landed).
func (s *Service) openOwners(principal, by string) int {
	n := 0
	for _, ses := range s.all() {
		ses.actMu.Lock()
		sb := ses.spawnedBy
		ses.actMu.Unlock()
		if ses.owner != principal || sb != by {
			continue
		}
		if sum, ok := harness.PlanCountsOf(harness.SessionFile(ses.workspace, ses.id)); !ok || sum.Open() {
			n++
		}
	}
	return n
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
