package harness

import (
	"os"
	"time"
)

// Waits are fixed waits a test shortens for its own harness. They were
// package vars a test set and put back, which made every such test serial:
// a parallel test would see another's value (i_1m7rcydjs33e96z8aghtwq,
// 2026-12-07). A zero field is the default.
type Waits struct {
	// ServerGrace is how long Start waits for the servers (serverGrace).
	ServerGrace time.Duration
	// ExecGraceMax caps a model-set exec timeout (execGraceMax).
	ExecGraceMax time.Duration
	// StillEvery is how often a start in flight says it is still at it
	// (stillEvery).
	StillEvery time.Duration
	// ListChanged is how long a server's tools/list_changed waits for more
	// (listChangedDelay).
	ListChanged time.Duration
	// Handover is how long an exec whose wait a message or another end cut
	// short still waits for its command (handoverWait).
	Handover time.Duration
}

// orDefault is d, or def when d is zero.
func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// handoverWait: a wait cut short by a message or another end still gives
// its command this long to end, so a quick command whose own work raised
// the notice (a plan edit that closes the last step under conduct) answers
// inline, not as a job.
const handoverWait = 250 * time.Millisecond

func (h *Harness) handoverWait() time.Duration {
	if h == nil {
		return handoverWait
	}
	return orDefault(h.cfg.Waits.Handover, handoverWait)
}

func (h *Harness) serverGrace() time.Duration {
	return orDefault(h.cfg.Waits.ServerGrace, serverGrace)
}

// execGraceMax caps a model-set exec timeout: Waits' when set, else
// execGraceChat in the chat with the person, else execGraceMax.
func (h *Harness) execGraceMax() time.Duration {
	if h.cfg.Waits.ExecGraceMax > 0 {
		return h.cfg.Waits.ExecGraceMax
	}
	if h.inChat() {
		return execGraceChat
	}
	return execGraceMax
}

// inChat: h is a chat with the person, who waits on its turns: not a
// step's child (its spawner waits on its report), a --non-interactive run
// or an MCP worker.
func (h *Harness) inChat() bool {
	return h != nil && h.cfg.StepOf == "" && !h.cfg.NonInteractive && !h.cfg.Worker
}

func (h *Harness) stillEvery() time.Duration {
	return orDefault(h.cfg.Waits.StillEvery, stillEvery)
}

// getenv is Config.Getenv, else the process's environment.
func (h *Harness) getenv(key string) string {
	if h != nil && h.cfg.Getenv != nil {
		return h.cfg.Getenv(key)
	}
	return os.Getenv(key)
}
