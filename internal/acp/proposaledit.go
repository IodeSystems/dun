package acp

import "github.com/iodesystems/dun/proto"

// noteProposalEdit says a proposal of the session was revised or withdrawn
// (proto.ProposalEdit; docs/decisions.md "Correcting a proposal", Carl
// 2026-12-22): {sessionId, edit}. The desk reads its asks again on it, so
// an open desk shows the new version, or the withdrawal, without a reload.
const noteProposalEdit = "_dun/proposal_edit"

func (s *session) onProposalEdit(e *proto.ProposalEdit) {
	n := map[string]any{"sessionId": s.id, "edit": e}
	if err := s.peer.NotifyExtension(s.ctx, noteProposalEdit, n); err != nil {
		s.log.Debug("acp: "+noteProposalEdit, "session", s.id, "err", err)
	}
}
