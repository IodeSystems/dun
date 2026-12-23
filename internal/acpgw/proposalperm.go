package acpgw

// A pending proposal, asked of the session's ACP clients (aw4
// i_1ma2a71c4ey30gej46tpcq; docs/dun-acp.md "Outbox and proposals"): an
// editor that is not the desk (Zed, another ACP client on the gateway)
// sees the gateway's own proposal as a session/request_permission it can
// allow or reject. The request is the gateway's, not the agent's (as a
// loop's gate is, loopgate.go): its answer comes from a client and is
// taken by the gateway, never sent to the agent, and becomes the person's
// answer on the kept ask (taskHub.answer, the one answer path the desk's
// card and the queue take). So the approval stays the person's protected
// act: the agent has no way to answer a request it did not make, and a
// request of its own that carries the proposal marker has it taken out
// (stripProposalMeta), so it cannot pass for one.
//
// The kept ask is the record; the request follows it. syncProposals
// raises one request per pending proposal of a session this gateway
// holds, and withdraws ($/cancel_request) a request whose ask is gone:
// answered elsewhere (the desk's card, the queue, another client), or
// dropped with its step. It runs at start, after a proposal, after an
// answer and after a plan change. The desk shows the proposal card it
// already has from /plans and not the request (store.ts onRequest), and
// /plans lists the kept ask once, not the request beside it.

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// metaProposal marks the gateway's proposal request in its _meta:
// {id, step, use, artifacts}.
const metaProposal = "dunacp/proposal"

// isProposal reports whether rec is a pending proposal.
func isProposal(rec plansvc.Rec) bool {
	return rec.Kind == proto.AskApprove && len(rec.Artifacts) > 0
}

// syncProposals brings the proposal requests in line with the pending
// proposals: one request for each, on its session; none for an ask gone.
//
// One at a time (propMu): each one's want is read and applied whole, so
// two at once cannot raise a request the other just withdrew. A proposal
// whose request was just answered is not raised again (answering).
func (s *Server) syncProposals() {
	h := s.tasks
	if h == nil || !h.enabled() || h.isClosed() {
		return
	}
	s.propMu.Lock()
	defer s.propMu.Unlock()
	h.prune()
	// The pending proposals, by agent, each on its session (an owner with
	// no session yet waits for one).
	want := map[string]map[string]proposalAsk{}
	for _, rec := range h.asks.All() {
		if !isProposal(rec) {
			continue
		}
		agent, sid, ok := h.sessionOf(rec.Session)
		if !ok || sid == "" {
			continue
		}
		if want[agent] == nil {
			want[agent] = map[string]proposalAsk{}
		}
		want[agent][rec.ID] = proposalAsk{sid: sid, rec: rec}
	}
	for _, a := range s.agentList() {
		if a == nil {
			continue
		}
		mine := want[a.Name]
		a.mu.Lock()
		have := map[string]bool{}
		for k, r := range a.in {
			if r.proposal == "" {
				continue
			}
			if p, ok := mine[r.proposal]; ok && p.sid == r.sid && plansvc.AskVersion(p.rec.StepAsk) == r.pver && !have[r.proposal] {
				have[r.proposal] = true
				continue
			}
			delete(a.in, k) // its ask is gone, or revised since (or a second for one ask)
			a.settle(r, nil, nil)
		}
		for id, p := range mine {
			if !have[id] && !a.answering[id] { // one being answered: its answer decides
				a.askProposalLocked(s, p)
			}
		}
		a.mu.Unlock()
	}
}

type proposalAsk struct {
	sid string
	rec plansvc.Rec
}

// askProposalLocked raises p's request on its session's clients (one
// that attaches later gets it on its load: reattach). a.mu is held.
func (a *Agent) askProposalLocked(s *Server, p proposalAsk) {
	rec := p.rec
	id := a.gid()
	var labels []string
	arts := make([]artifactRow, 0, len(rec.Artifacts))
	for i, x := range rec.Artifacts {
		labels = append(labels, x.Label(i))
		arts = append(arts, artifactRow{Label: x.Label(i), Name: x.Name, Link: x.Link, Version: x.Version, Text: x.Text})
	}
	title := "Approve " + strings.Join(labels, ", ")
	if rec.Use != "" {
		title += " for " + rec.Use
	}
	text := title + "?"
	if rec.Why != "" {
		text += "\n\n" + rec.Why
	}
	for i, x := range rec.Artifacts {
		switch {
		case x.Link != "":
			text += "\n\n" + x.Label(i) + ": " + x.Link
			if x.Version != "" {
				text += " at " + x.Version
			}
		case x.Text != "":
			text += "\n\n" + x.Label(i) + ":\n" + x.Text
		}
	}
	m := notification(methodPermission, map[string]any{"sessionId": p.sid,
		"toolCall": map[string]any{
			"toolCallId": "dunacp-proposal-" + rec.ID,
			"title":      title,
			"kind":       "other",
			"rawInput":   map[string]any{"proposal": rec.ID, "use": rec.Use, "artifacts": rec.Artifacts},
			"content":    []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": text}}},
		},
		"options": []any{
			map[string]any{"optionId": "reject", "name": "Reject", "kind": "reject_once"},
			map[string]any{"optionId": "approve", "name": "Approve", "kind": "allow_once"},
		},
		"_meta": map[string]any{metaProposal: map[string]any{"id": rec.ID, "step": rec.Step, "use": rec.Use, "artifacts": arts}},
	}).withID(id)
	askID, ver := rec.ID, plansvc.AskVersion(rec.StepAsk)
	r := &inReq{sid: p.sid, m: m, at: time.Now(), proposal: askID, pver: ver}
	r.answer = func(m msg) { s.proposalAnswered(a, askID, ver, m) }
	a.in[idKey(id)] = r
	a.ask(r)
}

// proposalAnswered takes a client's answer to proposal id's request (the
// request is already withdrawn from the other clients: fromDesk): approve
// or reject, as the person's answer on the kept ask. A cancelled one (a
// client that dismissed it) answers nothing; the ask stays pending, and
// the next sync asks again. Then every surface is brought in line.
func (s *Server) proposalAnswered(a *Agent, id string, ver int, m msg) {
	// Its request was taken out of a.in when the answer came (fromDesk),
	// and the ask stays pending until the answer below is applied: a sync
	// meanwhile would raise a second request, withdrawn a moment later
	// (aw4 i_1ma5gwcyy8pzrxa22wt3em). answering holds it off till then.
	defer func() {
		a.mu.Lock()
		delete(a.answering, id)
		a.mu.Unlock()
		s.syncProposals()
	}()
	var res struct {
		Outcome struct {
			Outcome  string `json:"outcome"`
			OptionID string `json:"optionId"`
		} `json:"outcome"`
	}
	_ = json.Unmarshal(m["result"], &res)
	if res.Outcome.Outcome == "selected" {
		p := proto.PlanAnswer{ID: id, Version: ver}
		if res.Outcome.OptionID == "approve" {
			yes := true
			p.Approve = &yes
		} else {
			p.Reject = true
		}
		if _, err := s.tasks.answer(p); err != nil {
			s.Logf("dun-acp: proposal %s: %v", id, err)
		}
	}
}

// stripProposalMeta takes the proposal marker out of an agent's own
// request: only the gateway's request is a proposal's.
func stripProposalMeta(m msg) msg {
	var p map[string]json.RawMessage
	if json.Unmarshal(m["params"], &p) != nil {
		return m
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(p["_meta"], &meta) != nil || meta == nil {
		return m
	}
	if _, ok := meta[metaProposal]; !ok {
		return m
	}
	delete(meta, metaProposal)
	p["_meta"], _ = json.Marshal(meta)
	out := msg{}
	for k, v := range m {
		out[k] = v
	}
	out["params"], _ = json.Marshal(p)
	return out
}
