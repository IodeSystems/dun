package sesslist

import (
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// /who's rows: this session, the sessions it spawned under it as a tree
// (SpawnedBy), every other live session of this user, and the `dun msg`
// listeners. The TUI's /who screen (internal/tui/whoview.go) lays its rows
// out with WhoSession and WhoListener; dund's /who
// (internal/dund/commands.go) answers with WhoText, the same rows as text.

// WhoSession is a session's head (its name, "(you)", the facts, the
// task), the second line a narrow screen puts the facts and task on
// instead, and its details. p nil: dund has not said (only the name).
func WhoSession(name string, p *proto.PeerSession, you, narrow bool) (head, sub, body string) {
	head = name
	if you {
		head += "  (you)"
	}
	if p == nil {
		return head, "", name + "\n\nthis session"
	}
	facts := p.State
	if p.Attached > 0 {
		facts += fmt.Sprintf(" · %d attached", p.Attached)
	}
	if p.Worktree != "" {
		facts += " · wt " + p.Branch
	} else if p.Branch != "" {
		facts += " · " + p.Branch
	}
	task := textfmt.OneLine(p.Task)
	if narrow {
		sub = facts
		if task != "" {
			sub += " · " + task
		}
	} else {
		head += "  " + facts
		if task != "" {
			head += "  " + task
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nid: %s\nstate: %s · %d attached\nworkspace: %s", name, p.ID, p.State, p.Attached, p.Workspace)
	if p.Branch != "" {
		fmt.Fprintf(&b, "\nbranch: %s", p.Branch)
	}
	if p.Worktree != "" {
		fmt.Fprintf(&b, "\nworktree: %s", p.Worktree)
	}
	if p.Task != "" {
		fmt.Fprintf(&b, "\n\ntask:\n%s", p.Task)
	}
	return head, sub, b.String()
}

// WhoBranch is the tree's glyph before child i of n.
func WhoBranch(i, n int) string {
	if i == n-1 {
		return "└─ "
	}
	return "├─ "
}

// WhoChildCounts is "3 sub-agents (2 busy)": its children are sessions
// (dund's rows, SpawnedBy), busy as a session is.
func WhoChildCounts(n, busy int) string { return fmt.Sprintf("%d sub-agents (%d busy)", n, busy) }

// WhoOtherCounts is "4 other sessions · 1 listeners".
func WhoOtherCounts(peers, listeners int) string {
	return fmt.Sprintf("%d other sessions · %d listeners", peers, listeners)
}

// WhoListener is a `dun msg` listener's head and details.
func WhoListener(name string) (head, body string) {
	return name + "  listener (dun msg)",
		"a listener: a script, a person or an agent that runs `dun msg --name " + name + "` in a shell; dunctl msg " + name + " and `dun msg " + name + " …` reach it"
}

// WhoText is /who as text: who this is and the counts, then the rows as
// the screen's wide heads. name is this session's (dund's name for it);
// self its row (nil: not live); children the sessions it spawned
// (SpawnedBy), under it as a tree; peers the other live sessions;
// listeners the `dun msg` names.
func WhoText(name string, self *proto.PeerSession, children, peers []proto.PeerSession, listeners []string) string {
	busy := 0
	for _, c := range children {
		if c.State == proto.SessionBusy {
			busy++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "you are %s · %s · %s\n\n", name, WhoChildCounts(len(children), busy), WhoOtherCounts(len(peers), len(listeners)))
	head, _, _ := WhoSession(name, self, true, false)
	b.WriteString(head + "\n")
	for i := range children {
		head, _, _ := WhoSession(children[i].Name, &children[i], false, false)
		b.WriteString("  " + WhoBranch(i, len(children)) + head + "\n")
	}
	for i := range peers {
		head, _, _ := WhoSession(peers[i].Name, &peers[i], false, false)
		b.WriteString(head + "\n")
	}
	for _, l := range listeners {
		head, _ := WhoListener(l)
		b.WriteString(head + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
