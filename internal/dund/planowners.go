package dund

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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

// takesValueFlag says whether flag name's value may be its next argument.
func takesValueFlag(name string) bool { return takesValue[name] }

// copyFlag is name's tokens in args (plansvc.CopyFlag with dund's flags).
func copyFlag(args []string, name string) []string {
	return plansvc.CopyFlag(args, name, takesValueFlag)
}

// planSpawn starts a plan owner for session from.
func (s *Service) planSpawn(from *session, req *proto.PlanSpawnReq) (proto.PeerReply, error) {
	if err := plansvc.CheckSpawn(req); err != nil {
		return proto.PeerReply{}, err
	}
	return s.spawnOwner(from.owner, plansvc.Originator(req, from.id), from.args, req)
}

// spawnOwner registers an owner for principal, spawned by by (a session,
// or the person), at the spawner's confinement (spawnerArgs). Quick, and
// no engine starts here: the session is registered on a transcript of its
// own and its first commands are queued until the owner has a running
// slot. Spawning 16 at once is 16 registrations; plans.running of them
// start.
func (s *Service) spawnOwner(principal, by string, spawnerArgs []string, req *proto.PlanSpawnReq) (proto.PeerReply, error) {
	args := plansvc.OwnerArgs(spawnerArgs, req.Args, takesValueFlag)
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
		args: args, log: proto.NewLog(id, logCapacity), ownWT: plansvc.Worktree(args)}
	ses.spawnedBy, ses.planUntil, ses.spend = by, req.Until, budget
	ses.queued = plansvc.StartCommands(plansvc.OwnerControl{By: by, ByName: byName, Task: req.Task}, req.Text, req.Until)
	s.sessions[id] = ses
	s.mu.Unlock()
	s.plans.Wait(id)
	if err := s.saveRegistry(); err != nil {
		return proto.PeerReply{}, fmt.Errorf("session %s is made, but its plan could not be kept for it: %w", id, err)
	}
	s.plans.Kick() // it starts now when a slot is free
	note := strings.TrimSpace(s.planWaitNote(ses) + " " + plansvc.BudgetNote(budget.Limit))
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

// planReport delivers an owner's word to its originator (plansvc.Report:
// the scheduler, due now). For the person nothing is sent: the owner's
// session shows it.
func (s *Service) planReport(from *session, text string) (proto.PeerReply, error) {
	from.actMu.Lock()
	by := from.spawnedBy
	from.actMu.Unlock()
	to, err := plansvc.Report(planHost{s}, from.owner, from.id, by, text)
	if err != nil {
		if !strings.HasPrefix(err.Error(), "plan_report:") {
			err = fmt.Errorf("plan_report: %w", err)
		}
		return proto.PeerReply{}, err
	}
	if to == plansvc.Person {
		return proto.PeerReply{ID: to, Name: to}, nil
	}
	return proto.PeerReply{ID: to, Name: nameOr(s.sessionNames(from.owner)[to], to)}, nil
}

// ── tasks, for the task tools (plansvc.TaskHost) ──────────────────────

var _ plansvc.TaskHost = (*Service)(nil)

// CreateTask makes a task for principal, as the person (the task tools:
// an MCP caller speaks for the person): a one-goal plan owned by a new
// session in o.Folder.
//
// dund's task tools speak for the person, who has no plan here: a task
// for a step (o.For) is made from that step's session (dunctl task create
// --for N), whose plan it is.
func (s *Service) CreateTask(_ context.Context, principal string, o plansvc.CreateOpts) (string, error) {
	if a := strings.TrimSpace(o.Agent); a != "" && a != "dun" {
		return "", fmt.Errorf("task create: dund's task owners are dun sessions; agent %q is an ACP agent, whose owners dun-acp runs (task_create from a session under dun-acp)", a)
	}
	if strings.TrimSpace(o.For) != "" {
		return "", errors.New("task create: for names a step of the caller's plan, and these tools have no plan of yours: " +
			"create it from the session whose step needs it (dunctl task create --for N)")
	}
	text, err := plansvc.TaskPlan(o.TaskSpec)
	if err != nil {
		return "", err
	}
	budget, err := plansvc.ParseBudget(o.Budget)
	if err != nil {
		return "", fmt.Errorf("task create: %w", err)
	}
	var args []string
	if m := strings.TrimSpace(o.Model); m != "" {
		args = append(args, "--model", m)
	}
	if p := strings.TrimSpace(o.Profile); p != "" {
		args = append(args, "--profile", p)
	}
	if o.Worktree {
		args = append(args, "--worktree")
	}
	req := &proto.PlanSpawnReq{Text: text, Folder: o.Folder, Args: args, Until: plansvc.OwnerUntil(1), Budget: budget,
		Person: true, Task: plansvc.TaskStep}
	if err := plansvc.CheckSpawn(req); err != nil {
		return "", errors.New(strings.Replace(err.Error(), "plan_spawn", "task create", 1))
	}
	rep, err := s.spawnOwner(principal, plansvc.Person, nil, req)
	if err != nil {
		return "", err
	}
	return plansvc.CreatedText(rep.Name, rep.ID, req.Folder, o.Title, "you", rep.Sent), nil
}

// ListTasks is principal's open plans and asks (PlanList).
func (s *Service) ListTasks(_ context.Context, principal string) (proto.PlanListing, error) {
	return s.PlanList(principal), nil
}

// AnswerTask answers principal's ask (PlanAnswer).
func (s *Service) AnswerTask(_ context.Context, principal string, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	return s.PlanAnswer(principal, p)
}
