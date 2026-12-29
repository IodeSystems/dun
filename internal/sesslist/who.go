package sesslist

import (
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// /who's rows: this session, its sub-agents under it as a tree, every other
// live session of this user, and the `dun msg` listeners. The TUI's /who
// screen (internal/tui/whoview.go) lays its rows out with WhoSession,
// WhoAgent and WhoListener; dund's /who (internal/dund/commands.go)
// answers with WhoText, the same rows as text.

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

// WhoBranch is the tree's glyph before sub-agent i of n.
func WhoBranch(i, n int) string {
	if i == n-1 {
		return "└─ "
	}
	return "├─ "
}

// WhoAgent is a sub-agent's label ("#2 running 1m02s 1.2kt": its time
// and tokens when it has any) and its detail: what it is doing, else what
// it was asked, on one line.
func WhoAgent(id int, state string, secs, tokens int, status, prompt string) (label, detail string) {
	label = fmt.Sprintf("#%d %s", id, state)
	if secs > 0 {
		label += " " + numfmt.MinSec(secs)
	}
	if tokens > 0 {
		label += " " + numfmt.KTok(tokens)
	}
	detail = status // what it is doing beats what it was asked
	if detail == "" {
		detail = prompt
	}
	return label, textfmt.OneLine(detail)
}

// WhoAgentLive: a sub-agent in this state is live (working or idle), as
// /who counts them.
func WhoAgentLive(state string) bool { return proto.AgentBusy(state) || state == "idle" }

// WhoAgentCounts is "3 sub-agents (2 live)".
func WhoAgentCounts(n, live int) string { return fmt.Sprintf("%d sub-agents (%d live)", n, live) }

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
// self its row (nil: not live); agents its sub-agents as the engine last
// said them, at agentsAt (a working one's time counts on from there);
// peers the other live sessions; listeners the `dun msg` names.
func WhoText(name string, self *proto.PeerSession, agents []proto.AgentInfo, agentsAt time.Time,
	peers []proto.PeerSession, listeners []string, now time.Time) string {
	live := 0
	for _, a := range agents {
		if WhoAgentLive(a.State) {
			live++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "you are %s · %s · %s\n\n", name, WhoAgentCounts(len(agents), live), WhoOtherCounts(len(peers), len(listeners)))
	head, _, _ := WhoSession(name, self, true, false)
	b.WriteString(head + "\n")
	for i, a := range agents {
		secs := a.Seconds
		if proto.AgentBusy(a.State) && !agentsAt.IsZero() && now.After(agentsAt) {
			secs += int(now.Sub(agentsAt) / time.Second)
		}
		label, detail := WhoAgent(a.ID, a.State, secs, a.Tokens, a.Status, a.Prompt)
		line := "  " + WhoBranch(i, len(agents)) + label
		if detail != "" {
			line += "  " + detail
		}
		b.WriteString(line + "\n")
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
