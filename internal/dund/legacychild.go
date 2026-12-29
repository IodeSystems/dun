package dund

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// An older engine's in-process sub-agents (6f; docs/sessions.md "Sub-agents
// are sessions"). Since 6e no child runs in its parent's engine: each is a
// session dund spawns, with a registry record and SpawnedBy. What is left
// of the hosted path is the legacy read: an id <parent>.<n> whose
// transcript (<parent>.sub<n>.jsonl) is on disk is a session a client can
// attach to and read (getHosted). It takes no command: no engine runs it.
// No registry record is written for one, so a rollback to an older dund
// still finds it as that dund did. An older engine's events tagged with a
// child's id are dropped (readEvents): no log of a child is fed.
//
// Two reads, two lifetimes (6g). The busy list of an adopted engine of
// v0.26.x (session.go track, proto.Agents) goes after v0.27.x: by then no
// such engine runs. The read-only open of an S.n transcript stays while
// such transcripts are on disk: it is the history, not a rollback.

// errLegacyChild refuses a command for an older engine's in-process child.
func errLegacyChild(c *session) error {
	return fmt.Errorf("session %s was an in-process sub-agent of session %s, which an older engine ran: it is read only (no engine runs it)", c.id, c.host.id)
}

// spawner is the session's SpawnedBy, its one parent link (6a): its
// registry record's, or for an older engine's in-process child the
// session whose engine ran it (dund keeps no registry record for one).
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

// getHosted is id's session when id is an older engine's in-process
// sub-agent's (<parent>.<n>) of a session principal may see, and its
// transcript is there.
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
	if _, err := os.Stat(harness.SessionFile(parent.workspace, id)); err != nil {
		return nil, ErrNoSession
	}
	return svc.hostedFor(parent, n), nil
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
