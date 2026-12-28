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
	// IdleOpen replaces agents.idle_open (idleOpenAfter).
	IdleOpen time.Duration
	// ChildJobPoll is how often a child waiting on its jobs looks at them
	// (childJobPoll).
	ChildJobPoll time.Duration
	// ListChanged is how long a server's tools/list_changed waits for more
	// (listChangedDelay).
	ListChanged time.Duration
	// QueuePoll is how often a session with queued spawns rereads
	// config.json's agents.max (queuePoll).
	QueuePoll time.Duration
}

// orDefault is d, or def when d is zero.
func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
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

// inChat: h is the root of a chat with the person, who waits on its
// turns: not a sub-agent, a --non-interactive run or an MCP worker.
func (h *Harness) inChat() bool {
	return h != nil && !h.isChild() && !h.cfg.NonInteractive && !h.cfg.Worker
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
