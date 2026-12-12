package acp

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// The startup ledger over ACP (docs/acp.md, "Startup phases";
// docs/decisions.md, "Startup: instant, and every phase timed"). The
// bridge times its own part of session/new (dund, its hello, the create,
// the subscribe) and passes on the engine's phases as they run (the
// engine's proto.Phases events), each as a session_info_update whose _meta
// carries them under phasesKey: ACP's update for a session's metadata,
// which a client that does not know the key ignores. A client shows
// "Starting dun: <running>… <elapsed>" until done, and the summary after.

// phasesKey is the _meta key of a session_info_update that carries phases.
const phasesKey = "dun/phases"

// phasesMeta is that key's value.
type phasesMeta struct {
	// Scope: "startup" (the session's start, to ready) or "turn" (a turn's
	// work before its first model request).
	Scope string `json:"scope"`
	// Running is the phase in progress; "" when none is.
	Running   string `json:"running,omitempty"`
	ElapsedMS int64  `json:"elapsedMs"`
	Done      bool   `json:"done,omitempty"`
	// Summary is the timing in a line: "0.32s (tools 0.04, …)".
	Summary string `json:"summary,omitempty"`
	// Bridge is the bridge's own part of session/new: dund, the create,
	// the subscribe.
	Bridge *proto.Timing `json:"bridge,omitempty"`
	Engine *proto.Timing `json:"engine,omitempty"`
}

// timingsOut is where the bridge prints the phases as they end: stderr
// (the editor's agent log) with --timings or DUN_TIMINGS; nil otherwise.
var timingsOut io.Writer

func init() {
	if v := os.Getenv("DUN_TIMINGS"); v != "" && v != "0" {
		timingsOut = os.Stderr
	}
}

// EnableTimings prints the bridge's phases and the engine's to w
// (dun acp --timings).
func EnableTimings(w io.Writer) { timingsOut = w }

// newOpenClock is a clock for one session/new or load: its phases printed
// with --timings.
func newOpenClock(now time.Time) *harness.PhaseClock {
	c := harness.NewPhaseClock(now)
	if w := timingsOut; w != nil {
		var mu sync.Mutex
		c.OnPhase(func(n harness.PhaseNote) {
			if n.Done {
				mu.Lock()
				fmt.Fprintf(w, "dun acp: timing session/new +%ss %6dms  %s\n", proto.Secs(n.StartMS), n.MS, n.Name)
				mu.Unlock()
			}
		})
	}
	return c
}

// onPhases passes the engine's phases on to the editor.
func (s *session) onPhases(p *proto.Phases) {
	m := phasesMeta{Scope: p.Scope, Running: p.Running, ElapsedMS: p.ElapsedMS, Done: p.Done, Engine: p.Timing}
	if p.Scope == proto.PhasesStartup {
		s.mu.Lock()
		m.Bridge = s.openTiming
		s.mu.Unlock()
	}
	if p.Done {
		m.Summary = p.Timing.Summary()
		if timingsOut != nil {
			fmt.Fprintf(timingsOut, "dun acp: %s %s: %s\n", s.id, p.Scope, m.Summary)
		}
	}
	// Before session/new's response the editor does not know the session
	// id and drops its updates: the latest is held (each carries every
	// phase so far) and sent with the first prompt (heldPhases). One sent
	// live after the response supersedes the held one of its scope, which
	// is dropped: sent at the first prompt after the live done, the stale
	// "setup" was the editor's last word on the start, and the desk said
	// "Starting dun: setup… 0.3s" for good (2026-12-11). phasesMu keeps a
	// held one taken by heldPhases from going out after a newer one.
	s.phasesMu.Lock()
	defer s.phasesMu.Unlock()
	s.mu.Lock()
	if !s.cfgLive {
		s.phasesHeld = &m
		s.mu.Unlock()
		return
	}
	if s.phasesHeld != nil && s.phasesHeld.Scope == m.Scope {
		s.phasesHeld = nil
	}
	s.mu.Unlock()
	s.sendPhases(m)
}

// heldPhases sends the phases held back before the response, once.
func (s *session) heldPhases() {
	s.phasesMu.Lock()
	defer s.phasesMu.Unlock()
	s.mu.Lock()
	m := s.phasesHeld
	s.phasesHeld = nil
	s.mu.Unlock()
	if m != nil {
		s.sendPhases(*m)
	}
}

// sendPhases sends m as a session_info_update.
func (s *session) sendPhases(m phasesMeta) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	s.update(sdk.SessionUpdate{SessionInfoUpdate: &sdk.SessionSessionInfoUpdate{
		Meta: sdk.PatchSet(sdk.Meta{phasesKey: json.RawMessage(b)}),
	}})
}
