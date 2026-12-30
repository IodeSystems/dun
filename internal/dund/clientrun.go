package dund

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/iodesystems/dun/internal/grant"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// A client-run session (docs/sessions-and-dund.md "Client-run sessions";
// docs/notes/coordinators-and-asks.md, `dun -p` shape A'): what dund does
// for a client that runs one task through it and ends, as `dun -p` will.
//
//   - Create carries the client's environment and dun binary (Env, Exe):
//     taken only from a local peer of dund's own uid, by the socket's
//     peer credentials; refused from any other. dund starts that
//     session's engine as Exe in Env, on stdio. Never logged, never
//     written.
//   - ClientOwned: the session's lifetime is the connection's. When the
//     connection closes, dund runs StopTree on it, stops its engine and
//     drops it from the registry (endClientOwned). It is never in the
//     registry, so no persist, no resume after a dund restart and no move
//     to another engine (its engine is on stdio: an upgrade waits for it).
//   - TreeSettled: one check under one lock (checkSettled): its turn is
//     over, no session under it runs or waits for a slot, and no settle
//     report or queued delivery is in flight. dund sends one event each
//     time it turns true.
//   - A Create from inside a session's process tree is that session's
//     spawn (SpawnedBy, the grant clamped to its), or refused: never a
//     root with the person's grant.

// caller is who sent a Create: the peer's pid and whether it is a local
// process of dund's own uid.
type caller struct {
	pid      int
	sameUser bool
}

// dundUID is the uid a client must have to pass its Env and Exe (tests
// change it to fake another peer).
var dundUID = os.Getuid()

// connUID is c's peer's uid from the kernel; ok false for a connection that
// is no unix socket or whose credentials do not read.
func connUID(c net.Conn) (uid int, ok bool) {
	uc, isUnix := c.(*net.UnixConn)
	if !isUnix {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, false
	}
	var u uint32
	var cerr error
	if err := raw.Control(func(fd uintptr) { u, cerr = peerUID(int(fd)) }); err != nil || cerr != nil {
		return 0, false
	}
	return int(u), true
}

// errEnvNotSameUser refuses a Create's Env or Exe from a peer that is not
// a local process of dund's own uid.
var errEnvNotSameUser = errors.New("create: env and exe are taken only from a local client of dund's own user (the socket's peer credentials say otherwise)")

// errClientEnded refuses a start of a client-owned session whose client
// has gone: it ended with it.
var errClientEnded = errors.New("this session ended with its client (a client-owned session): nothing starts it again")

// droppedEnv are the variables dund takes out of a client's environment:
// the session markers of a client run inside a session (insession.go)
// name that session's control, not this engine's.
// proto.ClientRunEnv is dund's to set (clientEngine), from ClientOwned.
var droppedEnv = []string{"DUN_SESSION_TOKEN", "DUN_CTL", "DUN_SESSION", "DUN_SESSION_ID", "DUN_CHILD", "DUN_DUND", proto.ClientRunEnv}

// clientEngine checks a Create's Env and Exe and makes them the engine's
// start; nil when neither is given and the session is not client-owned.
// A client-owned session always gets one: its engine is on stdio, with
// proto.ClientRunEnv set.
func clientEngine(from caller, p proto.Create) (*ClientEngine, error) {
	ce, err := clientEngineOf(from, p)
	if err != nil || ce == nil || !p.ClientOwned {
		return ce, err
	}
	if ce.Env == nil {
		ce.Env = os.Environ()
	}
	ce.Env = append(slices.DeleteFunc(ce.Env, func(kv string) bool { return strings.HasPrefix(kv, proto.ClientRunEnv+"=") }), proto.ClientRunEnv+"=1")
	return ce, nil
}

func clientEngineOf(from caller, p proto.Create) (*ClientEngine, error) {
	if p.Env == nil && p.Exe == "" {
		if p.ClientOwned {
			return &ClientEngine{}, nil
		}
		return nil, nil
	}
	if !from.sameUser {
		return nil, errEnvNotSameUser
	}
	if p.Exe != "" {
		if err := checkClientExe(p.Exe); err != nil {
			return nil, err
		}
	}
	var env []string
	if p.Env != nil {
		env = make([]string, 0, len(p.Env))
		for _, kv := range p.Env {
			k, _, ok := strings.Cut(kv, "=")
			if !ok || k == "" {
				return nil, fmt.Errorf("create: env entry %d is not NAME=value", len(env))
			}
			if !slices.Contains(droppedEnv, k) {
				env = append(env, kv)
			}
		}
	}
	return &ClientEngine{Exe: p.Exe, Env: env}, nil
}

// checkClientExe: a client's dun is an absolute, executable, regular file
// of dund's user or root.
func checkClientExe(exe string) error {
	if !filepath.IsAbs(exe) {
		return fmt.Errorf("create: exe %q is not an absolute path", exe)
	}
	st, err := os.Stat(exe)
	if err != nil {
		return fmt.Errorf("create: exe: %w", err)
	}
	if !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return fmt.Errorf("create: exe %s is not an executable file", exe)
	}
	if !ownedByUserOrRoot(st) {
		return fmt.Errorf("create: exe %s is owned by neither dund's user nor root", exe)
	}
	return nil
}

func ownedByUserOrRoot(st fs.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && (int(sys.Uid) == os.Getuid() || sys.Uid == 0)
}

// spawnEngine starts an engine in workspace: ce nil by the spawner's own
// way, else as the client asked (ClientSpawner).
func (s *Service) spawnEngine(workspace string, args []string, ce *ClientEngine) (Engine, error) {
	if ce == nil {
		return s.spawner.Spawn(workspace, args)
	}
	cs, ok := s.spawner.(ClientSpawner)
	if !ok {
		return nil, errors.New("this dund cannot start an engine as a client asks (no client spawner)")
	}
	return cs.SpawnClient(workspace, args, *ce)
}

// callerSession is the session of this dund that pid runs for: the one
// whose engine pid descends from (its process ancestry), else the one an
// ancestor's environment names (DUN_SESSION, which the engine gives its
// commands: a process that left the tree, a double fork, keeps it). nil:
// outside any session of this dund. Best effort, as the proposal check
// (insession.go): a process that leaves the tree and drops its
// environment reads as the person's. A process of another dund's or
// dun-acp's session is outside this dund's: it has no grant here to
// widen.
func (s *Service) callerSession(pid int) *session {
	if pid <= 0 {
		return nil
	}
	engines := map[int]*session{}
	for _, x := range s.all() {
		x.mu.Lock()
		eng := x.eng
		x.mu.Unlock()
		if p, ok := eng.(pider); ok && p.PID() > 0 {
			engines[p.PID()] = x
		}
	}
	named := ""
	for p, i := pid, 0; p > 1 && i < 64; i++ {
		if x := engines[p]; x != nil {
			return x
		}
		if named == "" {
			named = procEnv(p, "DUN_SESSION")
		}
		p = parentPID(p)
	}
	if named != "" {
		return s.byID(named)
	}
	return nil
}

// CreateClient is a client's Create: the person's root (Create,
// CreateNamed, CreateOrReuse, with Env, Exe and ClientOwned), or, from
// inside a session's process tree, that session's spawn (createSpawn).
// A client-owned one from inside is refused (proto.ErrClientRunNested):
// the client runs standalone. The caller makes a client-owned session its connection's (conn.own).
func (s *Service) CreateClient(principal string, from caller, p proto.Create) (id string, reused bool, err error) {
	ce, err := clientEngine(from, p)
	if err != nil {
		return "", false, err
	}
	spawner := s.callerSession(from.pid)
	if p.ClientOwned && spawner != nil {
		return "", false, errors.New(proto.ErrClientRunNested)
	}
	if spawner != nil {
		if !spawner.isMember(principal) {
			return "", false, errors.New("create: this process runs for a session of another principal")
		}
		id, err := s.createSpawn(principal, spawner, p, ce)
		return id, false, err
	}
	if p.ClientOwned && s.UpgradeStatus() != nil {
		return "", false, errors.New(proto.ErrClientRunUpgrade) // waitsUpgrade waits for it: none new
	}
	co := &clientOpts{eng: ce, owned: p.ClientOwned}
	if ce == nil && !p.ClientOwned {
		co = nil
	}
	switch {
	case p.ReuseIdle && p.Resume == "" && co == nil:
		return s.CreateOrReuse(principal, p.Workspace, p.Args)
	case p.ID != "" && p.Resume == "":
		id, err := s.createNamed(principal, p.Workspace, p.Args, p.ID, co)
		return id, false, err
	}
	if co != nil && p.Resume != "" {
		return "", false, errors.New("create: a client-run session is a new one: no resume")
	}
	id, err = s.create(principal, p.Workspace, p.Args, p.Resume, false, co)
	return id, false, err
}

// clientRun: a client-owned session whose engine is the client's own exe
// (Create.Exe, same uid): it takes proto.ClientRunFlags (checkArgsFor).
func (co *clientOpts) clientRun() bool {
	return co != nil && co.owned && co.eng != nil && co.eng.Exe != ""
}

// clientOpts are a Create's client-run settings for spawnSession.
type clientOpts struct {
	eng   *ClientEngine
	owned bool
}

// createSpawn is a Create from inside from's process tree: from's spawn,
// as `dunctl agent run` makes one (spawnOwner): SpawnedBy from, the grant
// asked (its Args' flags) clamped to from's, an id dund makes, in the one
// queue. No engine starts here: the client's first message waits for a
// slot (planGate). Refused: a resume or an id of the client's, and a spawn
// from's grant or budget withholds.
func (s *Service) createSpawn(principal string, from *session, p proto.Create, ce *ClientEngine) (string, error) {
	if p.Resume != "" {
		if _, err := s.Get(principal, p.Resume); err == nil {
			return p.Resume, nil // a session dund has: no new engine, no grant
		}
		return "", errors.New("create: a session's process resumes no conversation dund does not run: it creates its spawn only")
	}
	if p.ID != "" {
		return "", errors.New("create: a spawn's id is dund's to make: no id from inside a session")
	}
	if err := spawnEnded(from); err != nil {
		return "", err
	}
	g := s.grantOf(from)
	if !g.MaySpawn {
		return "", errNoSpawn
	}
	if b := s.budgetAbove(from.id); b != nil {
		return "", errBudgetSpent(b)
	}
	from.mu.Lock()
	spawnerArgs := slices.Clone(from.args)
	from.mu.Unlock()
	req := &proto.PlanSpawnReq{Args: p.Args, Folder: p.Workspace}
	ng, clamped := grant.Clamp(g, askedGrant(spawnerArgs, req))
	args, err := ownerArgs(spawnerArgs, req, ng)
	if err != nil {
		return "", err
	}
	if err := checkArgs(args); err != nil {
		return "", err
	}
	ws, err := NormalizeWorkspace(p.Workspace)
	if err != nil {
		return "", err
	}
	if s.isClosing() {
		return "", errors.New(proto.ErrServiceClosing)
	}
	s.mu.Lock()
	if err := s.spawnStoppedLocked(from.id); err != nil {
		s.mu.Unlock()
		return "", err
	}
	id, err := s.newOwnerFile(ws)
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	ses := &session{svc: s, id: id, workspace: ws, owner: principal, members: []string{principal},
		args: args, log: s.newLog(id), ownWT: plansvc.Worktree(args), clientEng: ce, clientOwned: p.ClientOwned}
	ses.spawnedBy, ses.grant = from.id, &ng
	s.sessions[id] = ses
	s.mu.Unlock()
	if p.ClientOwned {
		s.watchSettled(ses)
	}
	if err := s.saveRegistry(); err != nil {
		return "", err
	}
	if len(clamped) > 0 {
		log.Printf("dund: session %s, created from inside session %s, is its spawn: %s", id, from.id, grantNote(ng, clamped))
	}
	return id, nil
}

// endClientOwned ends a client-owned session whose client's connection
// closed: no restart from here on (ended), every session under it stopped
// (StopTree), its own engine's stop-all and stop, then out of the
// registry. Its transcript stays in its workspace. keepJobs (its client's
// Leave.KeepJobs) skips the stop-alls: the tree's background jobs run on,
// as a standalone run's exit leaves them.
func (s *Service) endClientOwned(principal, id string, keepJobs bool) {
	ses, err := s.Get(principal, id)
	if err != nil || !ses.clientOwned {
		return
	}
	ses.ended.Store(true)
	if _, err := s.stopTree(principal, id, keepJobs); err != nil {
		log.Printf("dund: session %s: its client left; stopping its tree: %v", id, err)
	}
	ses.mu.Lock()
	running := ses.running
	ses.mu.Unlock()
	if running && !keepJobs {
		if _, err := s.engineStopAll(ses); err != nil {
			log.Printf("dund: session %s: its client left; its engine's stop-all: %v", id, err)
		}
	}
	ses.personEnded(proto.NewCommand("", &proto.Stop{}))
	ses.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: "its client left (a client-owned session)"}))
	ses.actMu.Lock()
	items, handed := ses.queued, ses.handed // out of the queue before the stop, as forget's
	ses.queued = nil
	ses.actMu.Unlock()
	ses.stop()
	gone := map[string]bool{id: true} // its tree, stopped above: not woken to hear it
	for _, c := range s.descendants(id) {
		gone[c.id] = true
	}
	s.undelivered(principal, nameOr(s.sessionNames(principal)[id], id), items, handed, gone)
	s.plans.Forget(id)
	s.unwatchSettled(ses)
	s.mu.Lock()
	if s.sessions[id] == ses {
		delete(s.sessions, id)
	}
	s.mu.Unlock()
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
}

// ── tree settled ───────────────────────────────────────────────────────

// watchSettled starts the tree-settled check for client-owned ses.
func (s *Service) watchSettled(ses *session) {
	s.settle.mu.Lock()
	if !ses.settleWatched {
		ses.settleWatched = true
		s.settle.n.Add(1)
	}
	s.settle.mu.Unlock()
}

func (s *Service) unwatchSettled(ses *session) {
	s.settle.mu.Lock()
	if ses.settleWatched {
		ses.settleWatched = false
		s.settle.n.Add(-1)
	}
	s.settle.mu.Unlock()
}

// settleEvent: ev can change whether a tree is settled.
func settleEvent(ev proto.Event) bool {
	switch ev.Payload.(type) {
	case *proto.TurnState, *proto.Turn, *proto.Done, *proto.Error, *proto.Until, *proto.Jobs, *proto.Agents, *proto.EngineState:
		return true
	}
	return false
}

// treeChanged asks for another look at each watched session at or up
// ses's chain (SpawnedBy): something of ses changed. Safe from ses's event
// reader: the look runs off it (it takes sessions' mu, which a write to an
// engine holds while that engine may wait for its reader), one queued per
// session at a time.
func (s *Service) treeChanged(ses *session) {
	if s.settle.n.Load() == 0 || ses.settlePoke.Swap(true) {
		return
	}
	if !s.bg.Go(func() { s.settleLook(ses) }) {
		ses.settlePoke.Store(false)
	}
}

// settleLook is treeChanged's look, off the reader.
func (s *Service) settleLook(ses *session) {
	ses.settlePoke.Store(false) // before the reads: a change after it queues another look
	id := ses.id
	for range maxGrantChain {
		x := s.byID(id)
		if x == nil {
			return
		}
		s.checkSettled(x)
		up := s.parentOf(id)
		if up == "" || up == plansvc.Person {
			return
		}
		id = up
	}
}

// checkSettled is the one check, under settle.mu: root's tree is settled
// when root's engine runs, and root and every session under it is idle
// (treeIdle). It sends TreeSettled when that is true and work was written
// to root's engine since the last one (settleArmed, write): once each time
// it turns true.
func (s *Service) checkSettled(root *session) {
	s.settle.mu.Lock()
	defer s.settle.mu.Unlock()
	if !root.settleWatched || !root.settleArmed.Load() || !root.loaded() || !s.treeIdle(root) {
		return
	}
	root.settleArmed.Store(false)
	root.log.Append(proto.NewEvent(&proto.TreeSettled{}))
}

// treeIdle: root and every session under it has nothing left to do by
// itself (sessionIdle), and none waits for a slot in the queue.
func (s *Service) treeIdle(root *session) bool {
	for _, x := range append([]*session{root}, s.descendants(root.id)...) {
		if !x.settleIdle() || s.plans.Queued(x.id) {
			return false
		}
	}
	return true
}

// settleIdle is the queue's idle rule (plansvc.Activity.Idle: no turn,
// question, job or child of an older engine; no user message written and
// unread; nothing queued for it or being sent; no /until run), no waking
// report written and unread (report), and no settle report of its on the
// way to its spawner. A session paused (its budget, Stop all) waits on the
// person: what it has queued does not hold the tree. The queue never reads
// it: an unread report holds no slot.
func (x *session) settleIdle() bool {
	x.actMu.Lock()
	defer x.actMu.Unlock()
	if x.reporting > 0 {
		return false
	}
	if x.pull {
		return x.pullSettled() // in Next with nothing to give it (pull.go)
	}
	occupied := x.inTurn || x.waitingOther || x.asking || x.loudJobs() || len(x.agents) > 0
	if x.report.UserPending {
		return false
	}
	paused := x.spend.Paused != ""
	queued := x.wakingQueued()
	if paused {
		queued = 0
	}
	return x.act.Idle(plansvc.IdleInputs{Occupied: occupied, Flushing: x.flushing, Tripping: x.tripping,
		Queued: queued, Paused: paused})
}

// loudJobs: x has jobs running that are not quiet (proto.Jobs.Quiet). The
// tree check alone reads it: quiet jobs hold the queue's slot and the
// folder as any job does. Called with actMu held.
func (x *session) loudJobs() bool { return len(x.jobs) > 0 && !x.jobsQuiet }

// queuedSpawn: ses is a spawned session the queue runs (inQueue).
func (x *session) queuedSpawn() bool {
	x.actMu.Lock()
	defer x.actMu.Unlock()
	return x.inQueue()
}
