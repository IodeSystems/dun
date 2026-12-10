package acp

import (
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// dund's pending upgrade, said in the editor (docs/acp.md, "What an ACP
// session is"; decisions.md "ACP shows a pending dund upgrade"). dund
// broadcasts `upgrade {state, version, waiting, deadline}` to every
// connection; the TUI shows it as a banner. An editor has no banner, so a
// session says it as agent text: at the start of each prompt while one is
// pending, and in a running prompt when what it waits for changes (never
// at every event: dund repeats the status on each new link). A person's
// prompt is not held by it (dund holds only automatic messages): the text
// says the prompt runs, and what restarts dund at once.

// upgradeKey is what a notice says: a change of it is said again.
func upgradeKey(st *proto.UpgradeStatus) string {
	if st == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.State + "|" + st.Version)
	for _, w := range st.Waiting {
		fmt.Fprintf(&b, "|%s %s %d", w.Session, w.What, w.ID)
	}
	return b.String()
}

// upgradeBuild names the build dund restarts into.
func upgradeBuild(v string) string {
	if v == "" {
		return "a new build"
	}
	return "build " + v
}

// maxWaitsSaid bounds the waits a notice lists.
const maxWaitsSaid = 5

// pendingNote is the notice for st in session self; "" for none.
func pendingNote(st *proto.UpgradeStatus, self string) string {
	if st == nil {
		return ""
	}
	to := upgradeBuild(st.Version)
	switch {
	case st.State == "restarting":
		return "[dun] dund is restarting into " + to + " now. This prompt goes on once the bridge has reconnected; " +
			"a turn the restart cuts is resumed on the new build."
	case st.State != "pending":
		return ""
	case len(st.Waiting) == 0:
		return "[dun] dund is restarting into " + to + " in a moment (nothing it waits for is running). " +
			"This prompt goes on once the bridge has reconnected."
	}
	waits := make([]string, 0, maxWaitsSaid+1)
	for i, w := range st.Waiting {
		if i == maxWaitsSaid {
			waits = append(waits, fmt.Sprintf("and %d more", len(st.Waiting)-i))
			break
		}
		waits = append(waits, waitText(w, self))
	}
	n := "[dun] dund is restarting into " + to + " once nothing it waits for is running (waiting for: " +
		strings.Join(waits, "; ") + ")"
	if st.Deadline > 0 {
		n += ", at the latest at " + time.Unix(st.Deadline, 0).Format("15:04") +
			", when what still runs is interrupted and resumed after the restart"
	}
	return n + ". Your prompt is not held: dun runs it now. /upgrade now restarts dund at once."
}

// waitText is one thing a pending upgrade waits for, as the editor reads
// it (the TUI's waitLine, with the editor's stop button for ctrl+c).
func waitText(w proto.UpgradeWait, self string) string {
	here := w.Session == self
	where := "in session " + w.Session
	if here {
		where = "in this session"
	}
	switch w.What {
	case "turn":
		if here {
			return "the turn in this session (stop it to end it)"
		}
		return "a turn " + where
	case "question":
		if here {
			return "a question in this session (answer it, or stop the turn)"
		}
		return "a question " + where
	case "job":
		s := fmt.Sprintf("job #%d %s", w.ID, clipWait(textfmt.OneLine(w.Detail)))
		if here {
			return s + fmt.Sprintf(" (/jobs kill %d)", w.ID)
		}
		return s + " " + where
	case "agent":
		return fmt.Sprintf("sub-agent #%d %s", w.ID, where)
	}
	return w.What + " " + where
}

func clipWait(s string) string {
	r := []rune(s)
	if len(r) <= 60 {
		return s
	}
	return string(r[:59]) + "…"
}

// onUpgrade takes dund's upgrade status. A change of what it says is said
// at once in a prompt that runs; between prompts the next prompt says it
// (sayUpgrade). A failed upgrade that was said is said to be off.
func (s *session) onUpgrade(st *proto.UpgradeStatus) {
	s.mu.Lock()
	var note string
	running := len(s.prompts) > 0
	if st.State == "pending" || st.State == "restarting" {
		c := *st
		s.upgrade = &c
		if k := upgradeKey(&c); running && k != s.upgradeSaid {
			s.upgradeSaid, note = k, pendingNote(&c, s.id)
		}
	} else {
		said := s.upgradeSaid != ""
		s.upgrade, s.upgradeSaid = nil, ""
		if said && running {
			note = "[dun] The dund upgrade to " + upgradeBuild(st.Version) + " did not happen"
			if st.Error != "" {
				note += " (" + st.Error + ")"
			}
			note += "; dund runs on as it was."
		}
	}
	s.mu.Unlock()
	if note != "" {
		s.text("\n\n" + note + "\n\n")
	}
}

// relinkUpgrade takes the upgrade a new link's hello names (nil: none
// pending). A restart that was said, and is over, is said in a running
// prompt: the bridge is back.
func (s *session) relinkUpgrade(st *proto.UpgradeStatus, build string) {
	if st != nil {
		s.onUpgrade(st)
		return
	}
	s.mu.Lock()
	said := s.upgradeSaid != "" && s.upgrade != nil
	running := len(s.prompts) > 0
	s.upgrade, s.upgradeSaid = nil, ""
	s.mu.Unlock()
	if said && running {
		s.text("\n\n[dun] dund is back, on " + upgradeBuild(build) + "; this prompt goes on.\n\n")
	}
}

// sayUpgrade says the pending upgrade at the start of a prompt, once per
// prompt: what dund waits for, and that the prompt runs.
func (s *session) sayUpgrade() {
	s.mu.Lock()
	st := s.upgrade
	note := pendingNote(st, s.id)
	if note != "" {
		s.upgradeSaid = upgradeKey(st)
	}
	s.mu.Unlock()
	if note != "" {
		s.text(note + "\n\n")
	}
}
