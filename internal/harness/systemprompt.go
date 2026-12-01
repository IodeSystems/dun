package harness

import (
	"fmt"
	"strings"
)

// SessionStats returns the session-level counters for /context display.
// setSystemBreakdown replaces the context breakdown. Called twice per rebuild:
// once with estimates (immediate) and once with exact counts (when the
// tokenizer answers), so /context is never blank and never blocks setup.
func (h *Harness) setSystemBreakdown(bd SystemBreakdown) {
	h.noteMu.Lock()
	h.systemTokens = bd.Total
	h.systemParts = bd
	cb := h.cfg.OnSystemBreakdown
	h.noteMu.Unlock()
	// Outside the lock: this reaches the TUI, and a callback that blocks would
	// hold the mutex the queue counters share.
	if cb != nil {
		cb(bd)
	}
}

// SystemParts returns the pre-conversation context in parts, with Exact
// telling the caller whether the numbers were measured or estimated. The
// distinction is the point: rendering a guess like a measurement is the failure
// this replaced.
func (h *Harness) SystemParts() SystemBreakdown {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	return h.systemParts
}

// systemAlone is --non-interactive's: no one is there during the run
// (lean.go adds it to the lean prompt).
const systemAlone = "\n\nThis run is non-interactive: no one reads your messages until you finish, and no one answers questions. You are on your own to reach the goal."

func execDirRule(name string, exec ExecBackend) string {
	dir := execStartDir(exec)
	if dir == "" {
		dir = "the project root"
	}
	return "\n\nEach " + name + " starts in the project dir " + dir + "; never begin a command with `cd " + dir +
		"`. Only cd if the directory you want is not the project dir."
}

// HostedLine is the system prompt's sentence naming the servers hosted in
// the shell, "" for none: what scripting a server costs in every request
// (/mcp info prices it).
func HostedLine(hosted []string) string {
	if len(hosted) == 0 {
		return ""
	}
	return fmt.Sprintf(" MCP servers hosted in the shell, called inside eval as <ns>.<tool>({…}): %s — help(%q) lists one's commands.",
		strings.Join(hosted, ", "), hosted[0])
}
