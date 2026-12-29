package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/internal/plansvc"
)

// The outbox in dun's own engine (docs/sessions.md "The outbox";
// internal/outbox). A toggle, fixed when the session starts (Config.Outbox,
// SessionMeta.Outbox): on, the system prompt has the outbox section, the
// rule that what publishes as the person is proposed first (`dunctl
// propose`, propose.go) and published as approved. Nothing refuses a call:
// what is protected is the approval (the person's alone, plansvc
// propose.go).

// outboxOn: the outbox is on for the session (the root's setting: a
// sub-agent is under its parent's).
func (h *Harness) outboxOn() bool { return h.root().cfg.Outbox }

// outboxSection is the system prompt's outbox part: "" while it is off;
// a sub-agent's one line (its proposal goes to its parent, and it
// publishes nothing itself);
// else the rule, proposing with dunctl propose, with an owner's line for
// an owner.
func (h *Harness) outboxSection() string {
	if !h.outboxOn() {
		return ""
	}
	if h.isChild() {
		return plansvc.OutboxChildLine
	}
	return "\n\n" + plansvc.OutboxSection(h.ownerSection() != "", "`dunctl propose`", "`dunctl propose --status <id>`")
}

// OutboxFor is the session's outbox setting, kept in its meta: a new
// session (no history yet) takes want; one with history keeps the one it
// started under (note says so when asked named another). A meta from
// before the toggle records want.
func OutboxFor(root, id, sessionFile string, want, asked bool) (on bool, note string, err error) {
	meta := LoadSessionMeta(root, id)
	if !sessionHasHistory(sessionFile) || meta.Outbox == nil {
		if meta.Outbox == nil || *meta.Outbox != want {
			meta.Outbox = &want
			return want, "", SaveSessionMeta(root, id, meta)
		}
		return want, "", nil
	}
	kept := *meta.Outbox
	if asked && want != kept {
		note = fmt.Sprintf("this session runs with the outbox %s, fixed when it started; --outbox %s is not applied", outbox.Word(kept), outbox.Word(want))
	}
	return kept, note, nil
}

// OutboxWanted resolves the outbox setting. Order: --outbox, DUN_OUTBOX,
// config.json's outbox (the person's), then off (a new install's
// default). A session the gateway starts is given its setting (_meta.dun
// .outbox, its own default when the desk names none). asked is true for
// the flag and the env var.
func OutboxWanted(flagSet bool, flagVal, envVal string, configured *bool) (on, asked bool, err error) {
	switch {
	case flagSet:
		v, ok := outbox.Parse(flagVal)
		if !ok {
			return false, true, fmt.Errorf("--outbox %q: on or off", flagVal)
		}
		return v, true, nil
	case strings.TrimSpace(envVal) != "":
		v, ok := outbox.Parse(envVal)
		if !ok {
			return false, true, fmt.Errorf("DUN_OUTBOX %q: on or off", envVal)
		}
		return v, true, nil
	}
	return outbox.Default(configured), false, nil
}

// OutboxConfigured is config.json's outbox key (nil: unset).
func OutboxConfigured() *bool {
	return dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Outbox
}
