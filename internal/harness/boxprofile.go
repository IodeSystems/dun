package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/isoprofile"
)

// The session's isolation profile (aw4 i_1m9zsm0bh0bznfmgm0s9qp;
// docs/dun-acp.md "Isolation profiles"): one of agentkit's
// (internal/isoprofile), chosen when the session starts (dun --profile
// secure, an editor's _meta.dun.profile, the desk's New session) and kept
// in the session's meta, so a resumed engine runs at the same one. A
// sub-agent runs at its parent's, or a stricter one it is started with
// (dunctl agent run --profile); never a looser one: a model, a sub-agent
// or a fallback can only ask the person, who widens the session.
//
// The profile is carried, gated and reported; the engine's exec does not
// run in an agentkit box yet, so it does not yet confine a command (aw4
// i_1ma0752xe41bskdabrzvcm).

// BoxProfileFor is the session's profile: ref when the start names one
// (and then kept), else the one its meta keeps (none for a new session).
// A kept stamp this release does not resolve to the same tables is
// refused: the session is started again with --profile.
func BoxProfileFor(root, id, ref string) (isoprofile.Stamp, error) {
	meta := LoadSessionMeta(root, id)
	if ref == "" {
		if meta.Box == nil {
			return isoprofile.None, nil
		}
		if err := isoprofile.Verify(*meta.Box); err != nil {
			return isoprofile.None, fmt.Errorf("this session's isolation profile: %w; start it with --profile <name>", err)
		}
		return *meta.Box, nil
	}
	s, err := isoprofile.Lookup(ref)
	if err != nil {
		return isoprofile.None, err
	}
	if isoprofile.IsNone(s) {
		meta.Box = nil
	} else {
		meta.Box = &s
	}
	return s, SaveSessionMeta(root, id, meta)
}

// childBox is a sub-agent's profile: its parent's, or asked when that is
// stricter. A looser one is refused, saying who can widen it.
func childBox(parent isoprofile.Stamp, asked string) (isoprofile.Stamp, error) {
	if asked == "" {
		return parent, nil
	}
	s, err := isoprofile.Lookup(asked)
	if err != nil {
		return parent, err
	}
	if isoprofile.Loosens(parent, s) {
		return parent, fmt.Errorf("a sub-agent at isolation profile %s refused: this session runs at %s, and a sub-agent only narrows it (%s would widen %s). "+
			"Leave --profile out to run at %s; only the person widens the session's profile",
			isoprofile.Name(s), isoprofile.Name(parent), isoprofile.Name(s), widensWords(isoprofile.Widens(parent, s)), isoprofile.Name(parent))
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
