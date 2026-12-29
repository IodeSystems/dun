package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The engine's half of spawned plan owners (harness/planspawn.go,
// docs/sessions.md "Spawned plan owners"): dund starts the owner (peer op
// plan_spawn) and carries the owner's word to its originator (plan_report,
// through its scheduler).

// The production link starts owners: the assertion fails to compile if a
// method below goes away.
var _ harness.PlanOwnerLink = (*peerLink)(nil)

// spawnTimeout bounds dund's start of an owner: an engine start, which
// waits its turn behind others (maxEngineStarts) and its own handshake.
var spawnTimeout = 2 * time.Minute

// SpawnOwner asks dund for a session that owns req's plan.
func (p *peerLink) SpawnOwner(ctx context.Context, req harness.PlanSpawnRequest) (harness.PlanSpawned, error) {
	rep, err := p.callFor(ctx, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{
		Text: req.Text, Folder: req.Folder, Args: req.Args, Until: req.Until, Budget: req.Budget, Ticket: req.Ticket, Root: req.Root,
		Model: req.Model, Grant: proto.SpawnGrant{Sandbox: req.Sandbox},
		Brief: req.Brief, Provider: req.Provider, Effort: req.Effort, Skills: req.Skills, Rules: req.Rules, Step: req.Step,
		Subject: req.Subject, Say: req.Say, Find: req.Find}}, spawnTimeout)
	if err != nil {
		return harness.PlanSpawned{}, err
	}
	if req.Subject != "" && (req.Find || !rep.Started) {
		return harness.PlanSpawned{ID: rep.ID, Name: rep.Name, Note: rep.Sent, Found: rep.ID != ""}, nil
	}
	if rep.ID == "" {
		return harness.PlanSpawned{}, errors.New("dund answered without a session (an older dund? restart it: /upgrade)")
	}
	if req.Subject != "" {
		p.em.emit(&proto.Notification{Kind: "agents", Text: "agents: started " + rep.Name + " on " + req.Subject})
	} else if req.Step != "" {
		p.em.emit(&proto.Notification{Kind: "agents", Text: "agents: started " + rep.Name + " on step " + req.Step})
	} else if req.Brief != "" {
		p.em.emit(&proto.Notification{Kind: "agents", Text: "agents: started " + rep.Name + " on a brief"})
	} else {
		p.em.emit(&proto.Notification{Kind: "plan", Text: "plan: spawned " + rep.Name + " to own a plan"})
	}
	return harness.PlanSpawned{ID: rep.ID, Name: rep.Name, Note: rep.Sent}, nil
}

// The production link reads its tree's spend (harness sessionbudget.go).
var _ harness.TreeSpendLink = (*peerLink)(nil)

// TreeSpend is the reported spend of the sessions under this one (dund's
// tree_spend); an older dund answers an unknown op: none known.
func (p *peerLink) TreeSpend(ctx context.Context) (float64, bool, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "tree_spend"})
	if err != nil || rep.Spent == nil {
		return 0, false, err
	}
	return *rep.Spent, true, nil
}

// The production link has dund's subject ops (harness subject.go).
var _ harness.SubjectLink = (*peerLink)(nil)

// EndSubject ends this session's child keyed key (dund subject.go).
func (p *peerLink) EndSubject(ctx context.Context, key, text string) error {
	_, err := p.callFor(ctx, proto.PeerRequest{Op: "subject_end", Subject: &proto.SubjectReq{Key: key, Text: text}}, spawnTimeout) // a delivery: dund may start the child
	return err
}

// EditSubject is a discussion's change to its item, made by its spawner's
// engine; the answer is that engine's. It waits as long as dund does.
func (p *peerLink) EditSubject(ctx context.Context, kind string, params json.RawMessage) (string, error) {
	rep, err := p.callFor(ctx, proto.PeerRequest{Op: "subject_edit", Subject: &proto.SubjectReq{Kind: kind, Params: params}}, spawnTimeout+30*time.Second)
	if err != nil {
		return "", err
	}
	return rep.Sent, nil
}

// ReportOwner sends text to the session that spawned this one, through
// dund; for the person (who spawned it by hand) nothing is sent, and the
// line is this session's to show.
func (p *peerLink) ReportOwner(ctx context.Context, text string) (string, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "plan_report", Text: text})
	if err != nil {
		return "", err
	}
	to := rep.Name
	if rep.ID == proto.PlanOwnerOf {
		to = proto.PlanOwnerOf
		p.em.emit(&proto.Notification{Kind: "plan", Text: strings.TrimPrefix(text, "[plan] ")})
	} else {
		p.em.emit(&proto.Notification{Kind: "plan", Text: "plan: told " + to + ": " + strings.TrimPrefix(text, "[plan] ")})
	}
	return to, nil
}

// planOwnerCmd is the control command plan-owner, dund's as it spawns
// the session: {"by": "<session id|you>", "by_name": "<name>", "task":
// "<root>", "ask": bool}. by is checked, not kept: dund's registry is the
// spawner's record.
func planOwnerCmd(h *harness.Harness, action string) string {
	var p plansvc.OwnerControl
	if err := json.Unmarshal([]byte(action), &p); err != nil {
		return "plan-owner: the action is not JSON: " + err.Error()
	}
	if strings.TrimSpace(p.By) == "" {
		return "plan-owner: no originator"
	}
	if err := h.SetPlanOwnerAsk(p.Root, p.Ask); err != nil {
		return err.Error()
	}
	who := p.ByName
	if who == "" {
		who = p.By
	}
	return "plan-owner: this session owns its plan for " + who
}

// splitList is a comma-separated flag's values, blanks dropped (--skill).
func splitList(v string) []string {
	var out []string
	for _, f := range strings.Split(v, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}
