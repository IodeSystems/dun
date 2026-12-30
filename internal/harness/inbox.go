package harness

import (
	"context"
	"strings"

	"github.com/iodesystems/dun/internal/plansvc"

	"github.com/iodesystems/dun/proto"
)

// inbox.go — a session's one inbox (docs/sessions.md "The inbox";
// docs/decisions.md "One inbox a session", Carl 2026-12-17).
//
// Whatever is told to a session from outside its own rounds goes into one
// buffer, h.queue, and the session reads it at its boundaries only: the
// next tool result of a running turn (liftQueued; the person's words as a
// user message right after it, midreply.go), or the start of its next turn
// (prepareTurn: flushSilent, then flushQueued). The senders:
//
//   - the person, typing while a turn runs, through the turn gate (SayAs):
//     a desk's message, ACP's _session/steering (internal/acp/steer.go is a
//     prompt like any) and a scheduled firing (dund sends it as the
//     person's message, "[scheduled …] …"). These are the person's words
//     and keep their own form: a user message, never inside the envelope;
//   - dun, in one envelope, "[dun] <plan> step N: <event> by <who>" or
//     "[dun] <event> by <who>" (plansvc.Notice), through Tell: a plan's
//     change (plantell.go; dund's and the gateway's plans by ServiceNotice),
//     a running child's step changed under it (TurnGate.Notice), another
//     agent's dunctl msg (PeerMessage), dund about the service itself
//     (ServiceNotice, ServiceNoticeQuiet).
//
// Background jobs (Notify) and asides (Aside) share the buffer and the
// boundaries; they are the session's own machinery, not a sender's word,
// and keep their labels ("[background] ", "[session] ").
//
// dun's notices that the model has not read are one item: a new one joins
// it, one identical to the last is left out, so the model reads them as
// one message, oldest first, and the session log records that message
// once — in the tool result that carried it, or as one notification entry
// when a turn's start or end took it. The item's text is the envelope
// itself, so it reads the same all three ways. Notice.Wake decides an idle
// session: a notice that needs action starts a turn (h.wake), one that
// does not waits for the next turn that runs anyway. A running turn reads
// either at its next boundary, so either frees a tool that waits
// (userWaitCh); only a waking one keeps later waits from starting.

// noticeKey marks the queued item that holds dun's notices.
const noticeKey = "dun-notice"

// Tell puts n in the session's inbox: n.Wake wakes an idle session for it.
func (h *Harness) Tell(n plansvc.Notice) { h.tell(n.Text(), n.Wake, false, "") }

// tell is Tell for a notice already written out (dund's ServiceNotice text
// is one, or a digest of several); the envelope's mark is added when it has
// none. person: a person sent it (`dun msg` from a shell), so the turn it
// starts is theirs (autoturn.go).
func (h *Harness) tell(text string, wake, person bool, item string) {
	text = strings.TrimSpace(text)
	if text == "" {
		h.CommitItems(item)
		return
	}
	if !plansvc.IsNotice(text) {
		text = plansvc.NoticeMark + text
	}
	if !wake && item != "" {
		// A quiet one runs no turn: its slot's work is done once it is
		// queued here, as a pushed one is (kept in memory until a turn
		// reads it). Committed now, the slot goes back at the next Next.
		defer h.CommitItems(item)
		item = ""
	}
	h.noteMu.Lock()
	merged := false
	for i := range h.queue {
		q := &h.queue[i]
		if q.key != noticeKey {
			continue
		}
		if q.text != text && !strings.HasSuffix(q.text, "\n\n"+text) {
			q.text += "\n\n" + text
		}
		if wake {
			q.kind = queuedNotice
		}
		q.person = q.person || person
		q.items = append(q.items, itemList(item)...)
		merged = true
		break
	}
	if !merged {
		kind := queuedNoticeQuiet
		if wake {
			kind = queuedNotice
		}
		h.queue = append(h.queue, queued{kind: kind, text: text, key: noticeKey, person: person, items: itemList(item)})
	}
	if h.userWaitCh != nil {
		close(h.userWaitCh)
		h.userWaitCh = nil
	}
	h.noteMu.Unlock()
	if wake {
		select {
		case h.wake <- struct{}{}:
		default: // a turn is already due
		}
	}
}

// PeerMessage tells the session another agent's message (dunctl msg,
// through dund; msg.go): "[dun] <who> says:", the text, that it is not
// the user's, and how to reply. With wake an idle session starts a turn
// for it; without, it rides the next turn that runs for another reason.
//
// It never reaches an open ask_user: that waits on the client's answer
// channel alone, and a lifted message travels in a tool result, after the
// question's own.
func (h *Harness) PeerMessage(fromID, fromName, text string, wake bool) {
	h.PeerMessageAs(fromID, fromName, text, wake, false, "")
}

// PeerMessageAs is PeerMessage with whether a person sent it (`dun msg`
// from a shell: proto.PeerMsg.Human). A person's wakes the session as the
// person's own message does: its turn is not an automatic one
// (autoturn.go).
func (h *Harness) PeerMessageAs(fromID, fromName, text string, wake, human bool, item string) {
	if h.criticReported(fromID, text) { // a step's critic's verdict (critic.go)
		h.CommitItems(item)
		return
	}
	tell := func() {
		who, then := h.senderWho(context.Background(), fromID, fromName)
		h.tell(msgNotice(who, fromID, text, then).Text(), wake, human && wake, item)
	}
	if p, _, ok := proto.ParseChildSession(fromID); ok && p == h.SessionID() {
		// Its own sub-agent's: naming it may ask dund (a discussion's ask's
		// words, yoursWords), whose reply the caller, the engine's input
		// reader, reads. Off the caller.
		h.offCaller(tell)
		return
	}
	tell()
}

// ServiceNotice is dund telling the session: about the service itself (an
// upgrade to wrap up for, or one done; dund upgrade.go), or a plan's
// notices (dund's plans, as one digest). It wakes an idle session.
func (h *Harness) ServiceNotice(text string) { h.Notice(text, true, "") }

// Notice is dund's notice, waking or not, as work item item ("" none).
func (h *Harness) Notice(text string, wake bool, item string) {
	h.noteFindings(text)
	h.tell(text, wake, false, item)
}

// ServiceNoticeQuiet is ServiceNotice that wakes no idle session: while an
// upgrade is pending an idle session must not start a turn, and a plan's
// informational notices wait for the next turn. A running turn still reads
// it at its next boundary.
func (h *Harness) ServiceNoticeQuiet(text string) { h.Notice(text, false, "") }
