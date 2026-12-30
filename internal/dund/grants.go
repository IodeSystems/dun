package dund

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/grant"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"
)

// dund's grants (internal/grant; docs/security.md "Who enforces a grant";
// docs/notes/coordinators-and-asks.md 6b). A root's grant is the person's:
// its own flags. A spawned session's is set at the spawn (grant.Clamp of
// its spawner's grant and what was asked) and clamped again against its
// spawner's grant at each start (spawnArgs). dund refuses past it: a spawn
// from a session with no spawn right, an mcp_share of a server not granted,
// and a sandbox widened from inside a session.

// maxGrantChain bounds the walk up a spawner chain (a cycle is a bug, not
// a reason to hang).
const maxGrantChain = 32

// ownGrant is ses's own grant, and whether it is a spawned session's:
// its record, else (a session an older dund spawned, or a root) read from
// args. Takes actMu.
func (ses *session) ownGrant(args []string) (grant.Grant, bool) {
	ses.actMu.Lock()
	rec, by := ses.grant, ses.spawnedBy
	ses.actMu.Unlock()
	if rec != nil {
		return *rec, true
	}
	return grant.FromArgs(args, metaBox(ses)), by != ""
}

// metaBox is the sandbox ref ses's meta keeps (what its engine starts at
// when its flags name none), "" none.
func metaBox(ses *session) string {
	if b := harness.LoadSessionMeta(ses.workspace, ses.id).Box; b != nil {
		return sandbox.Ref(*b)
	}
	return ""
}

// grantOf is ses's grant now: a root's its flags', a spawned session's its
// own clamped against its spawner's now. Takes each session's mu and actMu
// in turn, never two at once.
func (s *Service) grantOf(ses *session) grant.Grant { return s.grantAt(ses, 0) }

func (s *Service) grantAt(ses *session, depth int) grant.Grant {
	ses.mu.Lock()
	args := slices.Clone(ses.args)
	ses.mu.Unlock()
	own, spawned := ses.ownGrant(args)
	if !spawned {
		return own
	}
	if sp, ok := s.spawnerGrantAt(ses, depth+1); ok {
		return grant.Within(sp, own)
	}
	return own
}

// spawnerGrant is the grant of the session that spawned ses, now; ok false
// for a root, a session the person spawned (its grant was clamped at the
// spawn against the session the person typed in, and is the person's
// since), or a spawner dund no longer has.
func (s *Service) spawnerGrant(ses *session) (grant.Grant, bool) { return s.spawnerGrantAt(ses, 0) }

func (s *Service) spawnerGrantAt(ses *session, depth int) (grant.Grant, bool) {
	ses.actMu.Lock()
	by := ses.spawnedBy
	ses.actMu.Unlock()
	if by == "" || by == plansvc.Person || depth >= maxGrantChain {
		return grant.Grant{}, false
	}
	s.mu.Lock()
	sp := s.sessions[by]
	s.mu.Unlock()
	if sp == nil {
		return grant.Grant{}, false
	}
	return s.grantAt(sp, depth), true
}

// isPersonSpawn reports whether c is the person's /plan spawn (the control
// plan, "spawn …"), which the engine sends on as a plan_spawn with Ticket.
func isPersonSpawn(c proto.Command) bool {
	ctl, ok := c.Payload.(*proto.ControlCmd)
	if !ok || ctl.ID != "plan" {
		return false
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(ctl.Action), "spawn")
	return ok && (rest == "" || rest[0] == ' ')
}

// maxPersonTickets bounds the tickets a session's engine has not used (an
// engine that never sends its spawn on): the oldest goes first.
const maxPersonTickets = 16

// personTicket binds a client's /plan spawn to ses's engine, from pid (0
// not known), to the spawn it causes: from outside any session it is the
// person's, and c goes on with a one-time ticket (ControlCmd.Ticket) that
// the engine puts on that command's plan_spawn. From inside a session (a
// session's shell running a client) c goes on as is. Only the engine's
// /plan spawn handler reads the ticket; the model never sees it.
func (ses *session) personTicket(pid int, c proto.Command) proto.Command {
	if !isPersonSpawn(c) || pid > 0 && ses.svc.inSession(pid) {
		return c
	}
	t := rand.Text()
	ses.actMu.Lock()
	ses.personTickets = append(ses.personTickets, t)
	if n := len(ses.personTickets); n > maxPersonTickets {
		ses.personTickets = slices.Clone(ses.personTickets[n-maxPersonTickets:])
	}
	ses.actMu.Unlock()
	ctl := *c.Payload.(*proto.ControlCmd)
	ctl.Ticket = t
	c.Payload = &ctl
	return c
}

// takePersonTicket uses ticket t: true when ses's engine was sent it with
// the person's /plan spawn and it is not used yet. Any other spawn (a
// session's own, sent while the person's was in flight) has none, and is
// the session's.
func (ses *session) takePersonTicket(t string) bool {
	if t == "" {
		return false
	}
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	i := slices.Index(ses.personTickets, t)
	if i < 0 {
		return false
	}
	ses.personTickets = slices.Delete(ses.personTickets, i, i+1)
	return true
}

// errNoSpawn refuses a spawn from a session whose grant has no spawn right.
var errNoSpawn = errors.New("plan_spawn: this session may not start sessions (its spawner's grant withholds the spawn right): propose the plan to your spawner in your result instead")

// shareGranted refuses an mcp_share of a server ses's grant does not name.
func (s *Service) shareGranted(ses *session, request string) error {
	var sr harness.ShareRequest
	if err := json.Unmarshal([]byte(request), &sr); err != nil {
		return err
	}
	g := s.grantOf(ses)
	if grant.Allows(g, sr.Spec.ID) {
		return nil
	}
	named := "none"
	if len(g.MCP) > 0 {
		named = strings.Join(g.MCP, ", ")
	}
	return fmt.Errorf("mcp_share: server %s is not in this session's grant (granted: %s); its spawner's grant decides", sr.Spec.ID, named)
}

// errWidenInSession refuses a sandbox widened from inside a session.
var errWidenInSession = errors.New("a session's sandbox is widened by the person (the desk, an ACP client, the TUI), not from inside a session")

// widenFromSession refuses moving ses from its sandbox to ref when the ask
// comes from inside a session (pid; inSession): only the person widens.
// A narrowing goes from anyone.
func (s *Service) widenFromSession(pid int, ses *session, ref string) error {
	if pid <= 0 || !s.inSession(pid) {
		return nil
	}
	from, _ := sandbox.Lookup(s.grantOf(ses).Sandbox)
	to, err := sandbox.Lookup(ref)
	if err != nil {
		return err
	}
	if sandbox.Loosens(from, to) {
		return errWidenInSession
	}
	return nil
}

// grantNote is a spawn's word on its grant: the sandbox, and each field
// asked looser and set to the spawner's.
func grantNote(g grant.Grant, clamped []string) string {
	box, _ := sandbox.Lookup(g.Sandbox)
	out := "Its sandbox is " + sandbox.Name(box) + "."
	if !g.MaySpawn {
		out += " It may not start sessions."
	}
	if len(clamped) > 0 {
		out += " Clamped to the spawner's grant: " + strings.Join(clamped, "; ") + "."
	}
	return out
}

// setGrantSandbox is a sandbox switch on a spawned session's grant (a
// root's grant is its flags, which the switch sets). person: the person's
// switch; one past the spawner's grant is theirs (grant.Grant.Person), and
// a start does not clamp it back.
func (s *Service) setGrantSandbox(ses *session, ref string, person bool) {
	box, err := sandbox.Lookup(ref)
	if err != nil {
		return
	}
	sp, spawned := s.spawnerGrant(ses)
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	if ses.grant == nil {
		return
	}
	g := *ses.grant
	g.Sandbox = sandbox.Ref(box)
	if person && spawned {
		was, _ := sandbox.Lookup(sp.Sandbox)
		g.Person = g.Person || sandbox.Loosens(was, box)
	}
	ses.grant = &g
}

// restartWidens refuses a restart whose --sandbox widens the session's
// from inside a session, as SwitchSandbox does.
func (s *Service) restartWidens(principal string, pid int, id string, args []string) error {
	if !slices.ContainsFunc(args, func(a string) bool { return a == "--sandbox" || strings.HasPrefix(a, "--sandbox=") }) {
		return nil
	}
	ses, err := s.Get(principal, id)
	if err != nil {
		return nil // Restart says so
	}
	return s.widenFromSession(pid, ses, flagOf(args, "--sandbox"))
}
