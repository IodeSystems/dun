package acpgw

import "encoding/json"

// Steering (docs/dun-acp.md, "Messages while the agent works"): a message
// typed while a turn runs goes to the agent as the extension request
// `_session/steering` (dun's: docs/acp.md, "Steering"). The gateway
// forwards it like any request of a session. The message is the user's
// once the model has it, and is logged then, as user_message_chunks marked
// steered, so every desk and every later replay shows it where it landed:
//
//   - an agent that says what becomes of it (initialize's
//     agentCapabilities._meta["dun/steering"].notifications: dun) is
//     followed by its `_dun/steering` notifications: delivered logs it
//     (into the running turn, or as the input of a turn that starts for
//     it, which the gateway then follows as it does a prompt's: prompt
//     started, and done when that turn ends); withdrawn goes to the desks
//     unlogged;
//   - another agent's result is taken as delivery: logged at once;
//   - an agent that does not know the method answers -32601 and nothing is
//     logged; the desk then holds the message for the turn's end.

const (
	methodSteering = "_session/steering"
	// metaSteered marks a logged user_message_chunk as sent during a turn:
	// {"part": i, "id"?}, the block's index in the message (a desk starts a
	// new message at part 0 and joins the rest to it) and the desk's id for
	// it.
	metaSteered = "dunacp/steered"
	// noteSteering is dun's notification of what became of a steering
	// message (internal/acp/steer.go): {sessionId, id?, text, state:
	// delivered|withdrawn|done, callId?, stopReason?}.
	noteSteering = "_dun/steering"
	// noteAgentView is dun's events of a sub-agent a desk views
	// (internal/acp/childview.go): sent to the session's desks, not logged,
	// since a replay of the owner's session is the owner's conversation and
	// a view asks for the child's history itself.
	noteAgentView = "_dun/agent"
	// noteProposalEdit is a proposal of the session revised or withdrawn
	// (internal/acp/proposaledit.go, and the gateway's own asks:
	// proposaledit.go): {sessionId, edit}. Live only: the desk reads its
	// asks again on it, and a replay has nothing to add to that.
	noteProposalEdit = "_dun/proposal_edit"
	// steerIDKey is where in the request's _meta the desk puts its id.
	steerIDKey = "dun/steeringId"
)

// steeringBlocks is the message a desk's _session/steering carries: its
// `prompt` (content blocks, as session/prompt's), else a string under
// `text` or `message` as one text block.
func steeringBlocks(params json.RawMessage) []json.RawMessage {
	var p struct {
		Prompt  []json.RawMessage `json:"prompt"`
		Text    string            `json:"text"`
		Message string            `json:"message"`
	}
	if json.Unmarshal(params, &p) != nil {
		return nil
	}
	if len(p.Prompt) > 0 {
		return p.Prompt
	}
	for _, t := range []string{p.Text, p.Message} {
		if t != "" {
			b, _ := json.Marshal(map[string]string{"type": "text", "text": t})
			return []json.RawMessage{b}
		}
	}
	return nil
}

// steeringID is the desk's id for a steering message, from its _meta.
func steeringID(params json.RawMessage) string {
	var p struct {
		Meta map[string]any `json:"_meta"`
	}
	_ = json.Unmarshal(params, &p)
	id, _ := p.Meta[steerIDKey].(string)
	return id
}

// steerNotes reports whether the agent says what becomes of a steering
// message (_dun/steering).
func (a *Agent) steerNotes() bool {
	var r struct {
		Caps struct {
			Meta map[string]struct {
				Notifications bool `json:"notifications"`
			} `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(a.initRes, &r)
	return r.Caps.Meta["dun/steering"].Notifications
}

// steerTaken: the agent answered a steering request with a result. With
// its notifications to come, the message waits for delivery; else it is
// logged now, and the desk that sent it shows it on the answer.
func (a *Agent) steerTaken(o *outReq) {
	s := a.sessions[o.sid]
	if s == nil || len(o.steer) == 0 || o.steerLogged {
		return
	}
	if o.steerID != "" && a.steerNotes() {
		if s.steers == nil {
			s.steers = map[string][]json.RawMessage{}
		}
		s.steers[o.steerID] = o.steer
		return
	}
	except := o.from
	if !a.peers[o.from] {
		except = nil
	}
	s.logSteered(o.steer, o.steerID, except)
}

// logSteered records a steering message as the user's and sends it to the
// session's desks but except.
func (s *session) logSteered(blocks []json.RawMessage, id string, except peer) {
	for i, block := range blocks {
		mark := map[string]any{"part": i}
		if id != "" {
			mark["id"] = id
		}
		u := notification("session/update", map[string]any{
			"sessionId": s.id,
			"update": map[string]any{
				"sessionUpdate": "user_message_chunk",
				"content":       block,
				"_meta":         map[string]any{metaSteered: mark},
			},
		})
		s.record(u)
		s.broadcast(u, except)
	}
}

// steerPending is the desk's steering request for session sid with id
// that the agent has not answered yet, or nil.
func (a *Agent) steerPending(sid, id string) *outReq {
	for _, o := range a.out {
		if o.method == methodSteering && o.sid == sid && o.steerID == id && len(o.steer) > 0 {
			return o
		}
	}
	return nil
}

// onSteering handles dun's _dun/steering for s.
func (a *Agent) onSteering(s *session, m msg) {
	var p struct {
		ID         string `json:"id"`
		Text       string `json:"text"`
		State      string `json:"state"`
		CallID     string `json:"callId"`
		StopReason string `json:"stopReason"`
	}
	_ = json.Unmarshal(m["params"], &p)
	switch p.State {
	case "delivered":
		blocks, ok := s.steers[p.ID]
		if !ok && p.ID != "" {
			// Said before the agent answered the request (dun's events
			// and its answer race): the request still waits here.
			if o := a.steerPending(s.id, p.ID); o != nil {
				blocks, ok = o.steer, true
				o.steerLogged = true
			}
		}
		if !ok {
			if p.ID != "" || p.Text == "" {
				return // a desk's not sent through here; or nothing to show
			}
			b, _ := json.Marshal(map[string]string{"type": "text", "text": p.Text})
			blocks = []json.RawMessage{b}
		}
		delete(s.steers, p.ID)
		s.logSteered(blocks, p.ID, nil)
		if p.CallID == "" {
			// The turn had ended: the message is the next turn's input.
			// Followed as a prompt's turn, until its done.
			s.steerTurn = p.ID
			if s.steerTurn == "" {
				s.steerTurn = "-"
			}
			if !s.prompting {
				s.prompting = true
				s.broadcast(notification(notePromptStarted, map[string]string{"sessionId": s.id}), nil)
				s.sideChanged()
			}
		}
	case "withdrawn":
		delete(s.steers, p.ID)
		s.broadcast(m, nil) // a desk shows it queued again
	case "done":
		// The turn that took it ended: dun says done only of a message the
		// model had. One whose delivery was never said is logged now, so no
		// desk shows it waiting.
		if blocks, ok := s.steers[p.ID]; ok && p.ID != "" {
			delete(s.steers, p.ID)
			s.logSteered(blocks, p.ID, nil)
		}
		if s.steerTurn == "" || (s.steerTurn != p.ID && s.steerTurn != "-") {
			return
		}
		s.steerTurn = ""
		s.prompting = false
		n := notification(notePromptDone, map[string]any{"sessionId": s.id, "stopReason": p.StopReason})
		s.record(n)
		s.broadcast(n, nil)
		a.flushHeld(s) // msg.go
	}
}
