package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/iodesystems/dun/internal/modelperm"
	"github.com/iodesystems/dun/proto"
)

// A spawn's model move is dund's ask (docs/dun-acp.md "Model approvals (as
// built)"; dund modelask.go): the engine asks dund on each such spawn
// (MoveAskLink, peer op move_ask) and keeps no answer of its own. dund
// says allow (the person's Allow for this session, or an Allow once it
// spends now), deny, or wait on the ask it keeps open; the spawn returns at
// once. The person's answer arrives as the control model-answer
// (ModelAnswerCmd), which tells the model.

// MoveAskLink is a PeerLink that asks dund about a spawn's model move
// (cmd/dun's peerLink). ErrNoMoveAsk: this dund has no move_ask (an older
// one): the engine asks in the call instead.
type MoveAskLink interface {
	MoveAsk(ctx context.Context, m proto.ModelMove) (verdict, ask, note string, err error)
}

// ErrNoMoveAsk is a dund without the peer op move_ask.
var ErrNoMoveAsk = errors.New("dund has no move_ask")

// BriefAsker is a brief's asker in a move's fingerprint: a hash of its
// text, so a retry of the same brief is the same move and another brief
// is not.
func BriefAsker(brief string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(brief)))
	return "brief:" + hex.EncodeToString(h[:8])
}

// StepAsker is a plan step's asker in a move's fingerprint.
func StepAsker(id string) string { return "step:" + id }

// modelRef is a model as a move's fingerprint names it.
func modelRef(provider, model string) string { return provider + "/" + model }

// moveAskDund asks dund about move m (r's): nil allowed, else a moveError
// the model reads; ErrNoMoveAsk from an older dund.
func (h *Harness) moveAskDund(ctx context.Context, link MoveAskLink, m modelperm.Move, r moveReq, from, to string) error {
	verdict, id, note, err := link.MoveAsk(ctx, proto.ModelMove{Asker: r.asker, From: from, To: to, FromName: m.From, ToName: m.To, Question: m.Question(), Why: r.why})
	switch {
	case errors.Is(err, ErrNoMoveAsk):
		return err
	case err != nil:
		return &moveError{msg: refusedWords(m, "dun could not ask the person ("+err.Error()+"); try again in a moment", r.instead)}
	}
	switch verdict {
	case proto.ModelAllow:
		return nil
	case proto.ModelRefused:
		said := "the person said no"
		if note != "" {
			said += ": " + note
		}
		return &moveError{msg: refusedWords(m, said, r.instead)}
	}
	h.moves.waiting(id, m)
	return &moveError{msg: pendingAskWords(m, id)}
}

// pendingAskWords is a spawn's move waiting on the person's answer to
// dund's ask id.
func pendingAskWords(m modelperm.Move, id string) string {
	return m.What + " on " + m.To + ": waiting on the person to allow " + m.To + " (" + m.Reason() + "), ask:" + id + "; don't retry until told. " +
		"Use the session's model (leave --model and --tier out), or wait: the person's answer arrives as a message."
}

// ModelAnswerCmd is dund's control model-answer: the person answered a
// model ask (proto.ModelAnswer as JSON). The model is told once per ask;
// the answer wakes the session, unless dund says Quiet: the person pressed
// Stop after the spawn asked (dund keeps that with the ask, past a
// restart), and their Stop starts no turn.
func (h *Harness) ModelAnswerCmd(action string) string {
	var a proto.ModelAnswer
	if err := json.Unmarshal([]byte(action), &a); err != nil || a.Ask == "" {
		return "model-answer: not an answer"
	}
	m, first := h.moves.answered(a.Ask)
	if !first {
		return ""
	}
	if m.What == "" {
		m = modelperm.Move{What: "a sub-agent", To: a.To}
	}
	wake := !a.Quiet
	switch a.Choice {
	case proto.ModelAllowOnce, proto.ModelAllowSession:
		h.tell("The person allowed "+m.What+" on "+m.To+" ("+a.Choice+"). Run the same dunctl agent run again: it passes without asking.", wake, wake, "")
	default:
		said := "The person refused " + m.What + " on " + m.To
		if a.Note != "" {
			said += ": " + a.Note
		}
		h.tell(said+". Use the session's model (leave --model and --tier out), or a model that costs the same or less.", wake, wake, "")
	}
	return ""
}
