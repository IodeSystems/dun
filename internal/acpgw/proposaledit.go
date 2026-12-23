package acpgw

import "github.com/iodesystems/dun/proto"

// proposalEdited is told each revision and withdrawal of one of the
// gateway's own proposals (plansvc Asks.Edited; docs/decisions.md
// "Correcting a proposal", Carl 2026-12-22): the session's desks are told
// (noteProposalEdit: they read the asks again), and the clients' proposal
// requests follow the kept ask (a new version is asked anew, a withdrawn
// one is taken back: syncProposals).
func (h *taskHub) proposalEdited(e proto.ProposalEdit) {
	go h.tellEdit(e) // its caller may hold the hub's lock
}

func (h *taskHub) tellEdit(e proto.ProposalEdit) {
	if agent, sid, ok := h.sessionOf(e.Session); ok {
		if a := h.s.agent(agent); a != nil {
			a.mu.Lock()
			if s := a.sessions[sid]; s != nil {
				s.broadcast(notification(noteProposalEdit, map[string]any{"sessionId": sid, "edit": e}), nil)
			}
			a.mu.Unlock()
		}
	}
	h.s.syncProposals()
	h.s.modelMark() // model.go
}
