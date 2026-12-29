package dund

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/grant"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Spawned plan owners, dund's half (harness/planspawn.go; docs/sessions.md
// "Spawned plan owners"; the rules are plansvc's). plan_spawn registers a
// session that owns a plan or a task, and queues its first commands
// (plansvc.StartCommands: plan-owner, plan-import, until and the kickoff)
// in the session's queued commands: they go when it has a running slot
// (planslots.go). plan_report carries an owner's word to its originator
// through the scheduler, as `/schedule --to` would (planHost.WakeSession):
// a message that wakes a session asleep, marked "[scheduled … from session
// <owner>]". No new channel.

// planSpawn starts a plan owner for session from. Who spawned it is
// dund's to say: the person only when the request carries the ticket dund
// put on the person's /plan spawn to from's engine (takePersonTicket),
// never because the engine says so. A session whose grant withholds the spawn right is
// refused; the person's own spawn is not.
func (s *Service) planSpawn(from *session, req *proto.PlanSpawnReq) (proto.PeerReply, error) {
	if err := plansvc.CheckSpawn(req); err != nil {
		return proto.PeerReply{}, err
	}
	by := from.id
	if from.takePersonTicket(req.Ticket) {
		by = plansvc.Person
	}
	g := s.grantOf(from)
	if !g.MaySpawn && by != plansvc.Person {
		return proto.PeerReply{}, errNoSpawn
	}
	from.mu.Lock()
	spawnerArgs := slices.Clone(from.args)
	from.mu.Unlock()
	return s.spawnOwner(from.owner, by, g, spawnerArgs, req)
}

// ownerArgs are an owner's engine flags: the ones asked (the grant's taken
// out: the grant sets them), the model asked (PlanSpawnReq.Model, else the
// spawner's --model and --url), then the grant's flags as an older dund
// reads them (grant.LegacyFlags).
func ownerArgs(spawnerArgs []string, req *proto.PlanSpawnReq, g grant.Grant) []string {
	args := grant.Without(req.Args)
	if req.Model != "" {
		args = setFlag(args, "--model", req.Model)
	}
	if flagOf(args, "--model") == "" {
		for _, name := range []string{"--model", "--url"} {
			if v := flagOf(spawnerArgs, name); v != "" {
				args = append(args, name, v)
			}
		}
	}
	return append(args, grant.LegacyFlags(g)...)
}

// askedGrant is what req asks: its grant, the sandbox an engine before 6b
// put in Args, and zero retention for a model other than the spawner's
// (the person's "use it without ZDR" was for the spawner's model only).
func askedGrant(spawnerArgs []string, req *proto.PlanSpawnReq) grant.Asked {
	asked := req.Grant
	if asked.Sandbox == "" {
		asked.Sandbox = flagOf(req.Args, "--sandbox")
	}
	model := req.Model
	if model == "" {
		model = flagOf(req.Args, "--model")
	}
	if asked.Data == "" && model != "" && model != flagOf(spawnerArgs, "--model") {
		asked.Data = datapolicy.ZDR
	}
	return asked
}

// spawnOwner registers an owner for principal, spawned by by (a session,
// or the person), at Clamp(the spawner's grant, what req asks). Quick, and
// no engine starts here: the session is registered on a transcript of its
// own and its first commands are queued until the owner has a running
// slot. Spawning 16 at once is 16 registrations; plans.running of them
// start.
func (s *Service) spawnOwner(principal, by string, spawner grant.Grant, spawnerArgs []string, req *proto.PlanSpawnReq) (proto.PeerReply, error) {
	g, clamped := grant.Clamp(spawner, askedGrant(spawnerArgs, req))
	args := ownerArgs(spawnerArgs, req, g)
	if err := checkArgs(args); err != nil {
		return proto.PeerReply{}, err
	}
	ws, err := NormalizeWorkspace(req.Folder)
	if err != nil {
		return proto.PeerReply{}, err
	}
	if err := s.spawnRefs(principal, req.Text); err != nil {
		return proto.PeerReply{}, err
	}
	if s.isClosing() {
		return proto.PeerReply{}, errors.New("service is shutting down")
	}
	_, def := planKnobs()
	budget := plansvc.SpawnBudget(req, def)
	byName := ""
	if by != plansvc.Person {
		byName = s.sessionNames(principal)[by]
	}
	s.mu.Lock()
	id, err := s.newOwnerFile(ws)
	if err != nil {
		s.mu.Unlock()
		return proto.PeerReply{}, err
	}
	ses := &session{svc: s, id: id, workspace: ws, owner: principal, members: []string{principal},
		args: args, log: s.newLog(id), ownWT: plansvc.Worktree(args)}
	ses.spawnedBy, ses.grant, ses.planUntil, ses.spend = by, &g, req.Until, budget
	ses.queued = plansvc.StartCommands(plansvc.OwnerControl{By: by, ByName: byName, Root: req.Root}, req.Text, req.Until)
	s.sessions[id] = ses
	s.mu.Unlock()
	s.plans.Wait(id)
	if err := s.saveRegistry(); err != nil {
		return proto.PeerReply{}, fmt.Errorf("session %s is made, but its plan could not be kept for it: %w", id, err)
	}
	s.plans.Kick() // it starts now when a slot is free
	note := strings.TrimSpace(s.planWaitNote(ses) + " " + plansvc.BudgetNote(budget.Limit) + " " + grantNote(g, clamped))
	return proto.PeerReply{ID: id, Name: nameOr(s.sessionNames(principal)[id], id), Sent: note}, nil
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

// planReport delivers an owner's word to its originator: a message from
// the owner, by the one route (PeerSend), waking it. For the person
// nothing is sent: the owner's session shows it.
func (s *Service) planReport(from *session, text string) (proto.PeerReply, error) {
	from.actMu.Lock()
	by := from.spawnedBy
	from.actMu.Unlock()
	to, send, err := plansvc.ReportTo(by, text)
	if err != nil {
		return proto.PeerReply{}, err
	}
	if !send {
		return proto.PeerReply{ID: to, Name: to}, nil
	}
	d, err := s.PeerSend(from.owner, from.id, to, plansvc.ReportText(text), true)
	if err != nil {
		return proto.PeerReply{}, fmt.Errorf("plan_report: %w", err)
	}
	return proto.PeerReply{ID: d.ID, Name: d.Name}, nil
}
