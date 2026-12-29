package dund

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Hosted sub-agent sessions (docs/sessions.md "Sub-agents are sessions";
// decisions.md "A sub-agent is a hosted session"). A session's sub-agent n
// is the session <parent>.<n>: a session of its own to every client (its
// log, its history from its own transcript, its asks, its list row under
// its parent), whose engine is its parent's. The parent's engine tags the
// child's events with the child's id, and readEvents puts them in the
// child's log (hostedEvent); a command for the child goes to the parent's
// engine with the child's id on it (writeHosted). dund keeps no registry
// record for one: it is its parent's, found again from its parent's agents
// event or its transcript (hostedFor).
//
// The io points that assumed one session = one engine pipe, and how each
// takes a hosted one:
//   - event numbering and storage: a log per session, fed by readEvents of
//     its parent's pipe (hostedEvent);
//   - attach and reload: subscribe reads the child's log and its transcript
//     (harness.SessionFile maps <parent>.<n> to <parent>.sub<n>.jsonl);
//   - commands: send/sendNow write on the parent's pipe (writeHosted), and
//     ensureRunning starts the parent;
//   - asks and approvals: the child's events and the answers carry its id;
//   - fork: a copy of its transcript, as any session's.

// hostedEvent puts an event the parent's engine sent for one of its
// sub-agents' sessions in that session's log. false: ev is the parent's.
func (s *session) hostedEvent(ev proto.Event) bool {
	if ev.Session == "" || ev.Session == s.id {
		return false
	}
	p, n, ok := proto.ParseChildSession(ev.Session)
	if !ok || p != s.id {
		return false
	}
	child := s.svc.hostedFor(s, n)
	child.track(ev)
	child.log.Append(ev)
	return true
}

// spawner is the session's SpawnedBy, its one parent link (6a): a plan
// owner's registry record's, or for a hosted sub-agent the session whose
// engine hosts it (dund keeps no registry record for one).
func (s *session) spawner() string {
	if s.host != nil {
		return s.host.id
	}
	s.actMu.Lock()
	defer s.actMu.Unlock()
	return s.spawnedBy
}

// hostedByID is the hosted sub-agent session id, if dund has made it.
func (svc *Service) hostedByID(id string) *session {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	return svc.hosted[id]
}

// hostedFor is parent's sub-agent n's session, made the first time.
func (svc *Service) hostedFor(parent *session, n int) *session {
	id := proto.ChildSession(parent.id, n)
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if svc.hosted == nil {
		svc.hosted = map[string]*session{}
	}
	if c := svc.hosted[id]; c != nil && c.host == parent {
		return c
	}
	c := &session{svc: svc, id: id, workspace: parent.workspace, owner: parent.owner,
		members: slices.Clone(parent.members), log: svc.newLog(id), host: parent, num: n}
	svc.hosted[id] = c
	return c
}

// getHosted is id's session when id is a sub-agent's (<parent>.<n>) of a
// session principal may see, and the child exists: its parent's engine said
// it, or its transcript is there.
func (svc *Service) getHosted(principal, id string) (*session, error) {
	p, n, ok := proto.ParseChildSession(id)
	if !ok {
		return nil, ErrNoSession
	}
	svc.mu.Lock()
	c := svc.hosted[id]
	parent, have := svc.sessions[p]
	svc.mu.Unlock()
	if !have || !parent.isMember(principal) {
		return nil, ErrNoSession
	}
	if c != nil && c.host == parent {
		return c, nil
	}
	if !parent.hasAgent(n) {
		if _, err := os.Stat(harness.SessionFile(parent.workspace, id)); err != nil {
			return nil, ErrNoSession
		}
	}
	return svc.hostedFor(parent, n), nil
}

// hasAgent: the parent's engine last listed sub-agent n.
func (s *session) hasAgent(n int) bool {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	for _, a := range s.agentList {
		if a.ID == n {
			return true
		}
	}
	return false
}

// hostedRows are the list rows of p's sub-agents: each child its engine
// last said, as a session with SpawnedBy p (the one parent link, 6a). Taken with p's summary, in the
// background (startSummary): its locks held do not hold the list. A
// child whose parent is not running is its transcript's row (the parent's
// agents are known while its engine runs).
func (svc *Service) hostedRows(p *session, running bool) []proto.SessionSummary {
	if p.host != nil {
		return nil
	}
	p.actMu.Lock()
	agents := slices.Clone(p.agentList)
	p.actMu.Unlock()
	var out []proto.SessionSummary
	for _, a := range agents {
		out = append(out, svc.hostedFor(p, a.ID).hostedSummary(a, running))
	}
	return out
}

// hostedSummary is a sub-agent session's row: its parent's running engine
// is its own, its state the agent's.
func (s *session) hostedSummary(a proto.AgentInfo, running bool) proto.SessionSummary {
	s.actMu.Lock()
	lastEv, lastEvAt := s.lastEv, s.lastEvAt
	s.actMu.Unlock()
	last := s.lastActive
	if mt, ok := transcriptTime(s.workspace, s.id); ok {
		last = mt
	}
	sum := proto.SessionSummary{ID: s.id, Workspace: s.workspace, Owner: s.owner, Members: slices.Clone(s.members),
		Running: running, LastSeq: s.log.Last(), Epoch: s.log.Epoch(), Attached: s.log.Subscribers(),
		LastActive: rfc3339(last), LastEvent: lastEv, LastEventAt: rfc3339(lastEvAt),
		SpawnedBy: s.spawner(), OldParent: s.host.id, Agent: a.ID, Title: hostedTitle(a.Prompt), AgentState: a.State}
	// A child started in another folder (dunctl agent run's dir, or its
	// worktree) works there: its row says so, for the desk's Asks view
	// (docs/asks.md "The agent chain").
	if filepath.IsAbs(a.Dir) {
		sum.Workspace = a.Dir
	}
	if running {
		switch {
		case a.State == "waiting-on-ask":
			sum.State = proto.SessionAsking
		case proto.AgentBusy(a.State):
			sum.State = proto.SessionBusy
		default:
			sum.State = proto.SessionIdle
		}
	}
	return sum
}

// writeHosted writes c for sub-agent session child on this, its parent's,
// engine, starting it first: the child's id on the command routes it there
// (cmd/dun inputStream). The child's own message resumes it if it is
// stopped (harness AgentMessage).
func (s *session) writeHosted(child *session, c proto.Command) error {
	if err := s.ensureRunning(); err != nil {
		return err
	}
	if !s.hostsAgents.Load() {
		// It would read the command as its own: a sub-agent's message
		// would be the parent's.
		return fmt.Errorf("session %s's engine is from before sub-agents were sessions: "+
			"it moves to a new engine at its next idle; until then sub-agent %d takes no message", s.id, child.num)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.eng == nil {
		return errors.New("engine not running")
	}
	if s.deleting {
		return errDeleted
	}
	c.CID, c.Session = "", child.id
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if _, err := s.eng.Stdin().Write(append(b, '\n')); err != nil {
		return fmt.Errorf("send to engine: %w", err)
	}
	return nil
}

// hostedOf is the sub-agent sessions of parent dund has made.
func (svc *Service) hostedOf(parent *session) []*session {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	var out []*session
	for _, c := range svc.hosted {
		if c.host == parent {
			out = append(out, c)
		}
	}
	return out
}

// hostedEnded: the parent's engine is gone, and with it every turn of its
// sub-agents (dund says it, as for the parent: proto.TurnState).
func (svc *Service) hostedEnded(parent *session) {
	for _, c := range svc.hostedOf(parent) {
		c.track(proto.NewEvent(&proto.EngineState{State: "stopped"}))
		c.log.Append(proto.NewEvent(idleTurn()))
	}
}

// localHostName is this host as an address names it (…@<host>): its
// hostname's first label. Another host's address is not this dund's to
// resolve: the gateway routes it (docs/multi-host.md).
func localHostName() string {
	h, _ := os.Hostname()
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	return h
}

// stepHeading is a plan step's heading in a step's brief ("## 2.1 [>]
// Write the parser"; planfile.Section).
var stepHeading = regexp.MustCompile(`^##\s+\S+\s+\[[^\]]*\]\s+(.+)$`)

// hostedTitle is a sub-agent's name on its row (proto.SessionSummary.Title):
// its brief's first line, and for a plan step's brief (harness agents.go
// brief: "Work step N of your parent's plan:", then the step's section)
// the step's title, which says what it does where the first line does not.
func hostedTitle(prompt string) string {
	var first string
	for _, l := range strings.Split(prompt, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if first == "" {
			first = l
			if !strings.HasPrefix(l, "Work step ") || !strings.HasSuffix(l, "of your parent's plan:") {
				return first
			}
			continue
		}
		if m := stepHeading.FindStringSubmatch(l); m != nil {
			return strings.TrimSpace(m[1])
		}
		return first
	}
	return first
}
