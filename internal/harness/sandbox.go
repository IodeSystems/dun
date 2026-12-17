package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/sandbox"
)

// The session's sandbox (aw4 i_1m9zsm0bh0bznfmgm0s9qp;
// docs/dun-acp.md "Sandboxes"): one of agentkit's
// (internal/sandbox), chosen when the session starts (dun --sandbox
// secure, an editor's _meta.dun.sandbox, the desk's New session) and kept
// in the session's meta, so a resumed engine runs at the same one. A
// sub-agent runs at its parent's, or a stricter one it is started with
// (dunctl agent run --sandbox); never a looser one: a model, a sub-agent
// or a fallback can only ask the person, who widens the session.
//
// The sandbox is carried, gated and reported; the engine's exec does not
// run in an agentkit box yet, so it does not yet confine a command (aw4
// i_1ma0752xe41bskdabrzvcm).

// SandboxFor is the session's sandbox: ref when the start names one
// (and then kept), else the one its meta keeps (none for a new session).
// A kept stamp this release does not resolve to the same tables is
// refused: the session is started again with --sandbox.
func SandboxFor(root, id, ref string) (sandbox.Stamp, error) {
	meta := LoadSessionMeta(root, id)
	if ref == "" {
		if meta.Box == nil {
			return sandbox.None, nil
		}
		if err := sandbox.Verify(*meta.Box); err != nil {
			return sandbox.None, fmt.Errorf("this session's sandbox: %w; start it with --sandbox <name>", err)
		}
		return *meta.Box, nil
	}
	s, err := sandbox.Lookup(ref)
	if err != nil {
		return sandbox.None, err
	}
	if sandbox.IsNone(s) {
		meta.Box = nil
	} else {
		meta.Box = &s
	}
	return s, SaveSessionMeta(root, id, meta)
}

// childBox is a sub-agent's sandbox: its parent's, or asked when that is
// stricter. A looser one is refused, saying who can widen it.
func childBox(parent sandbox.Stamp, asked string) (sandbox.Stamp, error) {
	if asked == "" {
		return parent, nil
	}
	s, err := sandbox.Lookup(asked)
	if err != nil {
		return parent, err
	}
	if sandbox.Loosens(parent, s) {
		return parent, fmt.Errorf("a sub-agent at sandbox %s refused: this session runs at %s, and a sub-agent only narrows it (%s would widen %s). "+
			"Leave --sandbox out to run at %s; only the person widens the session's sandbox",
			sandbox.Name(s), sandbox.Name(parent), sandbox.Name(s), widensWords(sandbox.Widens(parent, s)), sandbox.Name(parent))
	}
	return s, nil
}

// widensWords is the dimensions a loosening widens, in words.
func widensWords(dims []string) string {
	if len(dims) == 0 {
		return "what this release cannot compare"
	}
	return strings.Join(dims, ", ")
}
