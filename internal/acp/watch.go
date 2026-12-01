package acp

import (
	"fmt"
	"time"

	"github.com/iodesystems/dun/proto"
)

// What the bridge tells dund and the trace about its prompts: an editor
// that shows a turn running while dun is idle (docs/acp.md, "Trace").
//
// The bridge sends dund a client_state (proto.ClientState) on its link at
// each change of its pending prompts, and again on each new link: dund
// shows it in the session list (`dun sessions`, /sessions). With
// DUN_ACP_TRACE=1, a watchdog logs each prompt older than stuckAfter while
// dun's last turn_state is idle, once, with the bridge's state for it.

// stuckAfter is how old a prompt is, with dun idle, before the trace calls
// it stuck; watchEvery is how often the watchdog looks.
var (
	stuckAfter = 60 * time.Second
	watchEvery = 10 * time.Second
)

// reportClient asks for dund to be sent this bridge's client_state, when
// it changed since the last one sent (always when force: a new link). One
// goroutine sends (reporter), off the event reader and every lock: a write
// to dund never holds up the events, and the states go in their order.
func (s *session) reportClient(force bool) {
	s.mu.Lock()
	if force {
		s.told = ""
	}
	s.mu.Unlock()
	select {
	case s.reportCh <- struct{}{}:
	default: // one is due already; it reads the state when it goes
	}
}

// reporter sends the client_state reportClient asks for, until the session
// or the ACP connection ends.
func (s *session) reporter() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.reportCh:
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		st := s.clientState()
		key := fmt.Sprintf("%+v", st)
		l := s.link
		send := l != nil && key != s.told
		if send {
			s.told = key
		}
		s.mu.Unlock()
		if send {
			_ = l.send(s.id, "", &st)
		}
	}
}

// clientState is what this bridge is for dund: an ACP client, the editor's
// name, and the prompts that wait. Called with mu held.
func (s *session) clientState() proto.ClientState {
	st := proto.ClientState{Kind: proto.ClientACP}
	if s.offer != nil {
		st.Name = s.offer.Client
	}
	var oldest time.Time
	for _, p := range s.prompts {
		st.Pending++
		if oldest.IsZero() || p.at.Before(oldest) {
			oldest = p.at
		}
	}
	if !oldest.IsZero() {
		st.PendingSince = oldest.UTC().Format(time.RFC3339)
	}
	return st
}

// noteTurnState keeps whether dun's engine is idle, for the watchdog.
func (s *session) noteTurnState(ts *proto.TurnState) {
	s.mu.Lock()
	s.engineIdle = ts.Phase == proto.PhaseIdle
	s.mu.Unlock()
}

// watch runs the watchdog until the session ends; only with the trace on.
func (s *session) watch() {
	if s.trace == nil {
		return
	}
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-t.C:
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			s.checkStuck(now)
		}
	}
}

// checkStuck logs STUCK for each prompt older than stuckAfter while dun is
// idle, once per prompt: the bridge's state that keeps it unanswered.
func (s *session) checkStuck(now time.Time) {
	s.mu.Lock()
	var lines []string
	if s.engineIdle {
		for _, p := range s.prompts {
			if p.stuck || now.Sub(p.at) < stuckAfter {
				continue
			}
			p.stuck = true
			lines = append(lines, fmt.Sprintf("STUCK id=%d echoed=%t inTurn=%t gap=%t slash=%t age=%s untilHeld=%t suspended=%t ask=%t cancel=%t",
				p.n, p.echoed, p.inTurn, p.gap, p.slash, now.Sub(p.at).Round(time.Second), s.untilHeld, s.suspended, s.ask != nil, s.cancel))
		}
	}
	s.mu.Unlock()
	for _, l := range lines {
		s.trace.note(s.id, l)
	}
}
