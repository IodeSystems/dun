package dund

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/ragd"
	"github.com/iodesystems/dun/proto"
)

// connBuffer is how many frames may wait for one slow connection before it
// is closed. Each subscription has its own, larger buffer in the Log.
const connBuffer = 1024

// started is when this process started, for Hello's reply.
var started = time.Now().Format(time.RFC3339)

// Principal names who is on the other end of a connection.
type Principal func(net.Conn) (string, error)

// UnixPeer is the principal of a unix socket's peer: "unix:<uid>", from the
// kernel's peer credentials, not from anything the client says.
func UnixPeer(c net.Conn) (string, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return "", errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return "", err
	}
	var uid uint32
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		uid, cerr = peerUID(int(fd)) // peer_<os>.go
	}); err != nil {
		return "", err
	}
	if cerr != nil {
		return "", cerr
	}
	return "unix:" + strconv.FormatUint(uint64(uid), 10), nil
}

// Server speaks the protocol to clients over a listener.
type Server struct {
	svc       *Service
	principal Principal

	// The build this dund runs, and how to move it to another: set by
	// SetBuild; a nil upgrade means a service manager owns the process and
	// it cannot be upgraded from here (noUpgrade says why).
	version   string
	exe       string
	upgrade   func(exe, version string) error
	noUpgrade string

	// rag is retrieval (ragd), set by SetRag; nil refuses the rag commands.
	rag     atomic.Pointer[ragd.Host]
	ragWait chan struct{} // non-nil: retrieval is opening (RagOpening); closed when it is done
	ragErr  error         // why it did not open; read after ragWait closes
	ragOnce sync.Once
	// ragWaiting counts the rag commands waiting for the open now: a
	// test's sync point (nothing else says a command is waiting).
	ragWaiting atomic.Int32

	// web answers WebSet (dundcli's listener controller), set by SetWeb.
	web func(proto.WebSet) (proto.WebState, error)

	// peers answers DundPeer (dundcli's peer dunds, internal/dundpeer), set
	// by SetPeers; it may reply more than once.
	peers func(p proto.DundPeer, reply func(proto.DundPeers)) error

	mu    sync.Mutex
	conns map[*conn]struct{}
}

func NewServer(svc *Service, principal Principal) *Server {
	s := &Server{svc: svc, principal: principal, conns: map[*conn]struct{}{}}
	// The upgrade status goes to every connection, whatever it follows.
	svc.WatchUpgrade(s.broadcastUpgrade)
	return s
}

// SetBuild names this dund's build for Hello, and how to honour Upgrade (nil:
// refuse, a service manager restarts it). upgrade checks exe and makes the
// upgrade pending (Service.RequestUpgrade).
func (s *Server) SetBuild(version, exe string, upgrade func(exe, version string) error) {
	s.version, s.exe, s.upgrade = version, exe, upgrade
}

// SetWeb answers WebSet with web (nil: refused). Call it before Serve.
func (s *Server) SetWeb(web func(proto.WebSet) (proto.WebState, error)) { s.web = web }

// SetPeers answers DundPeer with peers (nil: refused). Call it before Serve.
func (s *Server) SetPeers(peers func(proto.DundPeer, func(proto.DundPeers)) error) { s.peers = peers }

// RagOpening says retrieval is opening in the background (Carl 2026-12-09:
// dund opened its socket only after a slow walk of every rag set, and
// clients gave up). Rag commands until then wait for it. Call it before
// Serve, then SetRag (or RagFailed) once.
func (s *Server) RagOpening() { s.ragWait = make(chan struct{}) }

// SetRag serves the rag commands from h. Safe once Serve has started.
func (s *Server) SetRag(h *ragd.Host) {
	s.rag.Store(h)
	s.ragDone()
}

// RagFailed: retrieval did not open; rag commands say err.
func (s *Server) RagFailed(err error) {
	s.ragErr = err
	s.ragDone()
}

func (s *Server) ragDone() {
	if s.ragWait != nil {
		s.ragOnce.Do(func() { close(s.ragWait) })
	}
}

// ragNow is the rag host, nil while it opens or when it did not.
func (s *Server) ragNow() *ragd.Host { return s.rag.Load() }

// ragHost is the rag host, waiting (up to ragOpenWait, or ctx) while it
// opens; the error says why there is none.
func (s *Server) ragHost(ctx context.Context) (*ragd.Host, error) {
	if h := s.rag.Load(); h != nil {
		return h, nil
	}
	if s.ragWait == nil {
		return nil, errors.New("retrieval is not running in this dund")
	}
	t := time.NewTimer(ragOpenWait)
	defer t.Stop()
	s.ragWaiting.Add(1)
	defer s.ragWaiting.Add(-1)
	select {
	case <-s.ragWait:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, errors.New("retrieval is still opening its indexes; try again shortly")
	}
	if h := s.rag.Load(); h != nil {
		return h, nil
	}
	if s.ragErr != nil {
		return nil, fmt.Errorf("retrieval did not open: %w", s.ragErr)
	}
	return nil, errors.New("retrieval is not running in this dund")
}

// ragOpenWait is how long a rag command waits for retrieval to open.
var ragOpenWait = 2 * time.Minute

// SetNoUpgrade says why Upgrade is refused (a nil upgrade in SetBuild): in
// Hello's reply, and in the refusal.
func (s *Server) SetNoUpgrade(why string) { s.noUpgrade = why }

// broadcastUpgrade queues st for every connection. A connection that cannot
// take it now gets it dropped rather than stalling the others: the next
// change, or its reconnect, brings it up to date.
func (s *Server) broadcastUpgrade(st proto.UpgradeStatus) { s.broadcast(&st, "an upgrade status") }

// Notify says text to every connection, as a notification of kind (a
// session-less event: every TUI shows it).
func (s *Server) Notify(kind, text string) {
	s.broadcast(&proto.Notification{Kind: kind, Text: text}, "a notice")
}

func (s *Server) broadcast(payload any, what string) {
	s.mu.Lock()
	to := make([]*conn, 0, len(s.conns))
	for c := range s.conns {
		to = append(to, c)
	}
	s.mu.Unlock()
	for _, c := range to {
		ev := proto.NewEvent(payload)
		ev.TS = time.Now()
		select {
		case c.out <- ev:
		case <-c.done:
		default:
			log.Printf("dund: a connection's queue is full; it misses %s", what)
		}
	}
}

// Drain waits, up to d, until every connection has written what is queued
// for it: the "restarting" status before dund execs a new build.
func (s *Server) Drain(d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		queued := 0
		for c := range s.conns {
			queued += len(c.out)
		}
		s.mu.Unlock()
		if queued == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Serve accepts connections until ln closes.
func (s *Server) Serve(ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		who, err := s.principal(c)
		if err != nil {
			// Said, not just done: a silent close reads at the client as "dund
			// closed the connection", which names nothing to fix.
			log.Printf("dund: refused a connection: cannot tell who it is: %v", err)
			ev := proto.NewEvent(&proto.Ack{Error: "dund cannot tell who is connecting: " + err.Error()})
			_ = c.SetWriteDeadline(time.Now().Add(time.Second))
			_ = json.NewEncoder(c).Encode(ev)
			_ = c.Close()
			continue
		}
		cn := &conn{srv: s, nc: c, who: who, pid: ctl.ConnPID(c), out: make(chan proto.Event, connBuffer),
			subs: map[string]*proto.Subscription{}, done: make(chan struct{})}
		uid, ok := connUID(c)
		cn.sameUser = ok && uid == dundUID // Create's Env and Exe (clientrun.go)
		s.mu.Lock()
		s.conns[cn] = struct{}{}
		s.mu.Unlock()
		if st := s.svc.UpgradeStatus(); st != nil {
			ev := proto.NewEvent(st)
			ev.TS = time.Now()
			cn.out <- ev // the queue is new and empty
		}
		go cn.write()
		go cn.read()
	}
}

// conn is one client connection. It may follow several sessions at once;
// every event names its session.
type conn struct {
	srv *Server
	nc  net.Conn
	who string
	pid int // the peer's, from the kernel (0: not known)
	// sameUser: the peer is a local process of dund's own uid, from the
	// kernel: its Create may carry its Env and Exe (clientrun.go).
	sameUser bool
	out      chan proto.Event
	done     chan struct{}
	once     sync.Once

	mu    sync.Mutex
	subs  map[string]*proto.Subscription // by session id
	build string                         // the client's, from its Hello
	hello bool                           // it said hello (versionErr's hint)
	// views are the sub-agent views this connection opened and has not
	// left, by session then agent id: a client that goes without "leave"
	// would otherwise keep the engine streaming that child's entries.
	views map[string]map[string]int
	// told are the sessions this connection sent a client_state for: each
	// forgets it when the connection detaches, leaves or closes.
	told map[string]bool
	// owned are the client-owned sessions this connection created: each
	// ends when it closes (clientrun.go endClientOwned).
	owned []string
	// inside is whether the peer runs for a session of this dund (callerSession),
	// read once (insideOnce): its word to a queued session waits for a
	// slot as a spawn's does.
	insideOnce sync.Once
	inside     bool
}

// insideSession: the peer runs for a session (its process tree).
func (c *conn) insideSession() bool {
	c.insideOnce.Do(func() {
		c.inside = c.srv.svc.callerSession(c.pid) != nil
	})
	return c.inside
}

// own makes session id end with this connection; one that closed already
// ends it now.
func (c *conn) own(id string) {
	c.mu.Lock()
	closed := false
	select {
	case <-c.done:
		closed = true
	default:
		c.owned = append(c.owned, id)
	}
	c.mu.Unlock()
	if closed {
		svc := c.srv.svc
		svc.bg.Go(func() { svc.endClientOwned(c.who, id, false) })
	}
}

// disown takes client-owned session id off this connection: true when it
// owned it (its caller ends it).
func (c *conn) disown(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.Index(c.owned, id)
	if i < 0 {
		return false
	}
	c.owned = slices.Delete(c.owned, i, i+1)
	return true
}

// helloBuild is the build the client said in its hello; "" for none.
func (c *conn) helloBuild() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.build
}

// forgetClient drops what this connection told session id it is.
func (c *conn) forgetClient(id string) {
	c.mu.Lock()
	told := c.told[id]
	delete(c.told, id)
	c.mu.Unlock()
	if !told {
		return
	}
	if ses, err := c.srv.svc.Get(c.who, id); err == nil {
		ses.dropClient(c)
	}
}

func (c *conn) close() {
	c.once.Do(func() {
		close(c.done)
		_ = c.nc.Close()
		c.mu.Lock()
		for _, sub := range c.subs {
			sub.Close()
		}
		c.subs = map[string]*proto.Subscription{}
		told := c.told
		c.told = nil
		views := c.views
		c.views = nil
		owned := c.owned
		c.owned = nil
		c.mu.Unlock()
		svc := c.srv.svc
		for _, id := range owned {
			svc.bg.Go(func() { svc.endClientOwned(c.who, id, false) })
		}
		for ses := range views {
			c.leaveViews(ses, views[ses])
		}
		for id := range told {
			if ses, err := c.srv.svc.Get(c.who, id); err == nil {
				ses.dropClient(c)
			}
		}
		c.srv.mu.Lock()
		delete(c.srv.conns, c)
		c.srv.mu.Unlock()
	})
}

// send queues a frame; a connection that cannot keep up is closed, not
// waited for.
// sendStall is how long a send waits for the writer before the connection is
// given up as dead.
var sendStall = 10 * time.Second

// send queues an event for the writer, waiting while the queue is full: a
// resume replays a backlog in one burst, and dropping the connection when the
// queue filled (as this did) made every resume of a long session fail the
// same way, silently. A writer that makes no progress for sendStall is a dead
// client: that closes the connection, and says so.
func (c *conn) send(ev proto.Event) {
	select {
	case <-c.done:
		return
	case c.out <- ev:
		return
	default:
	}
	t := time.NewTimer(sendStall)
	defer t.Stop()
	select {
	case <-c.done:
	case c.out <- ev:
	case <-t.C:
		log.Printf("dund: closed a connection: its client read nothing for %s", sendStall)
		c.close()
	}
}

func (c *conn) write() {
	enc := json.NewEncoder(c.nc)
	for {
		select {
		case <-c.done:
			return
		case ev := <-c.out:
			if enc.Encode(ev) != nil {
				c.close()
				return
			}
		}
	}
}

func (c *conn) read() {
	defer c.close()
	sc := newScanner(c.nc)
	for sc.Scan() {
		var cmd proto.Command
		if err := json.Unmarshal(sc.Bytes(), &cmd); err != nil {
			c.ack(cmd, "", fmt.Errorf("bad frame: %w", err))
			continue
		}
		if err := c.versionErr(cmd); err != nil {
			c.ack(cmd, cmd.Session, err)
			continue
		}
		c.handle(cmd)
	}
}

// versionErr refuses a command of another protocol version than dund's
// (proto.Version; a missing v reads as 0). hello is answered at any v: its
// reply is how a client learns dund's build and protocol.
//
// The hello is where a client checks the version (the ACP bridge, the
// TUI), but dund never required it, so a client that skipped it was served
// with no check at all (i_1m9c66z3d5ma102sf3frqf). Requiring hello would
// refuse clients of this very protocol that have never sent one (dun mcp,
// dun watch, dun msg, dun oauth, the engines' rag link, dund ps, dund web)
// and the long-lived ones an older build of them started; every one of
// them sends v (proto.NewCommand), so dund checks v instead, on every
// command from every client, hello or not: a frame of another protocol is
// never read as this one's (proto.Version's bump rule).
func (c *conn) versionErr(cmd proto.Command) error {
	if cmd.V == proto.Version {
		return nil
	}
	if _, ok := cmd.Payload.(*proto.Hello); ok {
		return nil
	}
	c.mu.Lock()
	said := c.hello
	c.mu.Unlock()
	build := c.srv.version
	if build == "" {
		build = "unknown"
	}
	msg := fmt.Sprintf("dund (build %s) speaks protocol v%d; this %s command is v%d, and frames of two protocols are not read — run the client and dund from one build",
		build, proto.Version, cmd.Type, cmd.V)
	if !said {
		msg += " (a client sends hello first: its reply names dund's build and protocol)"
	}
	return errors.New(msg)
}

func (c *conn) ack(cmd proto.Command, session string, err error) {
	if cmd.CID == "" && err == nil {
		return
	}
	a := &proto.Ack{}
	if err != nil {
		a.Error = err.Error()
	}
	ev := proto.NewEvent(a)
	ev.Re, ev.Session, ev.TS = cmd.CID, session, time.Now()
	c.send(ev)
}

func (c *conn) reply(cmd proto.Command, session string, payload any) {
	ev := proto.NewEvent(payload)
	ev.Re, ev.Session, ev.TS = cmd.CID, session, time.Now()
	c.send(ev)
}

func (c *conn) handle(cmd proto.Command) {
	svc := c.srv.svc
	switch p := cmd.Payload.(type) {
	case *proto.ListSessions:
		c.reply(cmd, "", &proto.SessionList{Items: svc.List(c.who)})
	case *proto.SchedList:
		c.reply(cmd, "", &proto.SchedListing{Entries: svc.SchedList(c.who)})
	case *proto.PlanList:
		l := svc.PlanList(c.who)
		c.reply(cmd, "", &l)
	case *proto.ModelGet:
		go func() { // the first read derives the model
			r := svc.ModelGet(c.who, *p)
			c.reply(cmd, "", &r)
		}()
	case *proto.ModelSubscribe:
		go c.followModel(cmd, *p) // model.go
	case *proto.ModelPut:
		go func() {
			c.ack(cmd, "", svc.ModelPut(c.who, *p))
		}()
	case *proto.PlanLive:
		go func() { // a poke or an edit may run a command (live.go)
			r, err := svc.PlanLive(c.who, *p)
			if err != nil {
				c.ack(cmd, "", err)
				return
			}
			c.reply(cmd, "", &r)
		}()
	case *proto.YourAsks:
		go func() { // a reopen wakes the session's engine
			r, err := svc.yourAsksModeled(c.who, c.pid, *p) // in the model before the reply (model.go)
			if err != nil {
				c.ack(cmd, "", err)
				return
			}
			c.reply(cmd, "", &r)
		}()
	case *proto.PlanAnswer:
		go func() { // the answer may start the session's engine
			r, err := svc.planAnswerModeled(c.who, c.pid, *p)
			if err != nil {
				c.ack(cmd, "", err)
				return
			}
			c.reply(cmd, "", &r)
		}()
	case *proto.ProposalWithdraw:
		go func() { // the control may start the session's engine
			r, err := svc.withdrawModeled(c.who, c.pid, *p)
			if err != nil {
				c.ack(cmd, "", err)
				return
			}
			c.reply(cmd, "", &r)
		}()
	case *proto.DecisionReverse:
		go func() { // the message may start the session's engine
			r, err := svc.DecisionReverseFrom(c.who, c.pid, *p)
			if err != nil {
				c.ack(cmd, "", err)
				return
			}
			c.reply(cmd, "", &r)
		}()
	case *proto.MsgWho:
		c.reply(cmd, "", &proto.MsgWhoList{Sessions: svc.Peers(c.who, ""), Listeners: svc.Listeners(c.who)})
	case *proto.MsgSend:
		sent, err := svc.MsgSend(c.who, *p)
		if err != nil {
			c.ack(cmd, "", err)
			return
		}
		c.reply(cmd, "", &sent)
	case *proto.MsgListen:
		b, gen, resumed, err := svc.Listen(c.who, *p)
		if err != nil {
			c.ack(cmd, "", err)
			return
		}
		c.reply(cmd, "", &proto.MsgToken{Name: b.name, Token: b.token, Resumed: resumed})
		// The name is this connection's: it goes when the connection does,
		// unless dund is stopping (mailbox.go).
		go func() {
			defer svc.Unlisten(b, gen)
			for {
				for _, m := range b.take() {
					c.reply(proto.Command{}, "", &m)
				}
				select {
				case <-c.done:
					return
				case <-b.wake:
				}
			}
		}()
	case *proto.MsgAck:
		svc.MsgAck(c.who, *p)
		c.ack(cmd, "", nil)
	case *proto.Create:
		// A handshake with a new engine takes seconds; the connection keeps
		// reading meanwhile.
		// Its Env and Exe only from a local peer of dund's uid; from inside
		// a session's process tree, that session's spawn (clientrun.go).
		go func() {
			id, reused, err := svc.CreateClient(c.who, caller{pid: c.pid, sameUser: c.sameUser}, *p)
			if err == nil && p.ClientOwned {
				c.own(id) // before the ack: a close after it ends the session
			}
			if err != nil || !reused {
				c.ack(cmd, id, err)
				return
			}
			c.reply(cmd, id, &proto.Ack{Reused: true})
		}()
	case *proto.Subscribe:
		c.subscribe(cmd, p)
	case *proto.Detach:
		c.mu.Lock()
		if sub, ok := c.subs[cmd.Session]; ok {
			sub.Close()
			delete(c.subs, cmd.Session)
		}
		c.mu.Unlock()
		c.forgetClient(cmd.Session)
		c.ack(cmd, cmd.Session, nil)
	case *proto.ClientState:
		ses, err := svc.Get(c.who, cmd.Session)
		if err == nil {
			c.mu.Lock()
			if c.told == nil {
				c.told = map[string]bool{}
			}
			c.told[cmd.Session] = true
			c.mu.Unlock()
			if ses.setClient(c, *p) {
				_ = svc.saveRegistry() // its origin, kept
			}
		}
		c.ack(cmd, cmd.Session, err)
	case *proto.UIGet:
		st, err := svc.UI(c.who, cmd.Session)
		if err != nil {
			c.ack(cmd, cmd.Session, err)
			return
		}
		c.reply(cmd, cmd.Session, &proto.UIState{State: st})
	case *proto.UIPut:
		err := svc.PutUI(c.who, cmd.Session, p.State)
		c.ack(cmd, cmd.Session, err)
		if err == nil {
			c.srv.uiChanged(c, cmd.Session, p.State)
		}
	case *proto.Restart:
		go func() {
			err := svc.restartWidens(c.who, c.pid, cmd.Session, p.Args)
			if err == nil {
				err = svc.Restart(c.who, cmd.Session, p.Args)
			}
			c.ack(cmd, cmd.Session, err)
		}()
	case *proto.SwitchModel:
		go func() { c.ack(cmd, cmd.Session, svc.SwitchModel(c.who, cmd.Session, p.URL, p.Model, p.Data)) }()
	case *proto.SwitchSandbox:
		go func() { c.ack(cmd, cmd.Session, svc.SwitchSandbox(c.who, c.pid, cmd.Session, p.Sandbox)) }()
	case *proto.MoveEngine:
		go func() { c.ack(cmd, cmd.Session, svc.MoveEngine(c.who, cmd.Session, p.Force)) }()
	case *proto.RestartEngine:
		go func() { c.ack(cmd, cmd.Session, svc.RestartEngine(c.who, cmd.Session)) }()
	case *proto.StopEngine:
		go func() { c.ack(cmd, cmd.Session, svc.StopEngine(c.who, cmd.Session)) }()
	case *proto.StopTree:
		go func() { // each stop waits for its engine (stoptree.go)
			r, err := svc.StopTree(c.who, cmd.Session)
			if err != nil {
				c.ack(cmd, cmd.Session, err)
				return
			}
			c.reply(cmd, cmd.Session, &r)
		}()
	case *proto.PruneEngines:
		go func() { // each stop waits for its engine
			c.reply(cmd, "", &proto.PrunedEngines{Engines: svc.PruneEngines(c.who, p.Workspace, p.IDs, p.DryRun), DryRun: p.DryRun})
		}()
	case *proto.Forget:
		go func() { c.ack(cmd, cmd.Session, svc.Forget(c.who, cmd.Session)) }()
	case *proto.DeleteEmpty:
		go func() { // the engine's stop waits for it
			removed, err := svc.DeleteEmpty(c.who, cmd.Session)
			if err != nil {
				c.ack(cmd, cmd.Session, err)
				return
			}
			c.reply(cmd, cmd.Session, &proto.DeletedEmpty{Removed: removed})
		}()
	case *proto.Stop:
		c.ack(cmd, cmd.Session, svc.Stop(c.who, cmd.Session))
	case *proto.Hello:
		c.mu.Lock()
		c.build, c.hello = p.Version, true
		c.mu.Unlock()
		c.reply(cmd, "", &proto.HelloReply{Version: c.srv.version, Exe: c.srv.exe, Upgradable: c.srv.upgrade != nil,
			NoUpgrade: c.srv.noUpgrade, Busy: svc.HelloBusy(), Coordinated: true, Upgrade: svc.UpgradeStatus(),
			Commands: CommandSpecs(), PID: os.Getpid(), Started: started, Caps: []string{proto.CapClientRun, proto.CapQuietJobs}})
	case *proto.Upgrade:
		if p.Exe == "" && p.Now {
			c.ack(cmd, "", svc.UpgradeNow())
			return
		}
		if c.srv.upgrade == nil {
			why := "a service manager runs this dund"
			if c.srv.noUpgrade != "" {
				why += " and it cannot upgrade itself: " + c.srv.noUpgrade
			}
			c.ack(cmd, "", errors.New(why+" — restart the service instead (dun dund service restart)"))
			return
		}
		ver := p.Version
		if ver == "" {
			c.mu.Lock()
			ver = c.build
			c.mu.Unlock()
		}
		err := c.srv.upgrade(p.Exe, ver)
		if err == nil && p.Now {
			err = svc.UpgradeNow()
		}
		c.ack(cmd, "", err)
	case *proto.WebSet:
		if c.srv.web == nil {
			c.ack(cmd, "", errors.New("this dund cannot change its HTTP listener"))
			return
		}
		go func() { // starting a listener can take a moment; reads go on
			st, err := c.srv.web(*p)
			if err != nil {
				c.ack(cmd, "", err)
				return
			}
			c.reply(cmd, "", &st)
		}()
	case *proto.DundPeer:
		if c.srv.peers == nil {
			c.ack(cmd, "", errors.New("this dund has no peer dunds"))
			return
		}
		go func() { // connect waits for its code to be typed
			if err := c.srv.peers(*p, func(r proto.DundPeers) {
				if p.Op == "status" {
					r.ConfigWatch = svc.ConfigWatchNote()
				}
				c.reply(cmd, "", &r)
			}); err != nil {
				c.ack(cmd, "", err)
			}
		}()
	case *proto.Procs:
		list := svc.Procs(c.who)
		if h := c.srv.ragNow(); h != nil {
			list.Rag = h.Status()
		}
		c.reply(cmd, "", list)
	case *proto.JobUsageReq:
		c.reply(cmd, cmd.Session, svc.JobUsage(c.who, cmd.Session, p.Job))
	case *proto.Persist:
		on, changed, err := svc.SetPersist(c.who, cmd.Session, p.Mode)
		if err != nil {
			c.ack(cmd, cmd.Session, err)
			return
		}
		c.reply(cmd, cmd.Session, &proto.PersistState{On: on, Changed: changed})
	case *proto.DundCommand:
		// dund's own slash command (commands.go). /sessions reads
		// transcripts' ends: the connection keeps reading meanwhile.
		go func() {
			re, after, err := c.srv.RunCommand(c.who, cmd.Session, p.Line)
			if err != nil {
				c.ack(cmd, cmd.Session, err)
				return
			}
			// The reply is queued first: /upgrade now's restart comes
			// after it, and the restart drains every queue (Drain).
			c.reply(cmd, cmd.Session, &re)
			if after != nil {
				after()
			}
		}()
	case *proto.OAuthCmd:
		// `dun oauth token`: it may wait on a login.
		var ses *session
		if cmd.Session != "" {
			var err error
			if ses, err = svc.Get(c.who, cmd.Session); err != nil {
				c.ack(cmd, cmd.Session, err)
				return
			}
		}
		// With no session (`dun mcp login`), a login's URL goes back to this
		// connection, the one waiting on it.
		show := func(id, url string) {
			c.reply(cmd, "", &proto.McpLogin{Server: id, URL: url, Phase: proto.LoginStarted})
		}
		go func() { c.reply(cmd, cmd.Session, svc.oauthShown(context.Background(), ses, p.OAuthReq, show)) }()
	case *proto.RagSearch, *proto.RagIngest, *proto.RagJobs, *proto.RagReembed, *proto.RagForget, *proto.RagSync, *proto.RagTag, *proto.RagIndex, *proto.RagGC, *proto.RagDrop:
		c.handleRag(cmd)
	case *proto.Leave:
		// A client-owned session's own client leaving ends it now, and the
		// ack says it ended: a resume right after finds it closed (`dun -p`
		// through dund waits for it).
		owned := c.disown(cmd.Session)
		// This connection's subscription goes first, so the service counts the
		// clients still attached without it.
		c.mu.Lock()
		if sub, ok := c.subs[cmd.Session]; ok {
			sub.Close()
			delete(c.subs, cmd.Session)
		}
		views := c.views[cmd.Session]
		delete(c.views, cmd.Session)
		c.mu.Unlock()
		c.forgetClient(cmd.Session)
		c.leaveViews(cmd.Session, views)
		if owned {
			if !svc.bg.Go(func() {
				svc.endClientOwned(c.who, cmd.Session, cmd.Payload.(*proto.Leave).KeepJobs)
				c.ack(cmd, cmd.Session, nil)
			}) {
				c.ack(cmd, cmd.Session, errors.New("dund is closing: the session ends with it"))
			}
			return
		}
		go func() { c.ack(cmd, cmd.Session, svc.Leave(c.who, cmd.Session)) }()
	default:
		// Anything else is for the session's engine.
		if cmd.Session == "" {
			c.ack(cmd, "", fmt.Errorf("%s needs a session", cmd.Type))
			return
		}
		ses, err := svc.Get(c.who, cmd.Session)
		if err == nil {
			// An automatic message while an upgrade is pending waits for the
			// restart; the sender is told, with or without a cid.
			if held, qerr := svc.queueIfUpgrading(ses, cmd); held {
				if qerr != nil {
					c.ack(cmd, cmd.Session, qerr)
					return
				}
				c.reply(cmd, cmd.Session, &proto.Ack{Queued: queuedText})
				return
			}
			ses.personEnded(cmd)
			if u, ok := cmd.Payload.(*proto.User); ok && (automatic(u) || ses.queuedSpawn() && c.insideSession()) {
				// A program's, or a session's process's to a spawn in the
				// queue (a `dun -p` run inside a session, clientrun.go):
				// it may queue for a slot.
				err = ses.send(cmd)
			} else {
				cmd = ses.personTicket(c.pid, cmd) // a /plan spawn from outside any session is the person's (grants.go)
				said := svc.personSaidOf(ses, cmd)
				err = ses.sendPerson(stampAnswer(cmd, c.who))
				svc.modelSaid(c.who, ses.id, said, err) // in the model now (model.go)
			}
		}
		if a, ok := p.(*proto.AgentCmd); ok && err == nil {
			c.countView(cmd.Session, a)
		}
		c.ack(cmd, cmd.Session, err)
	}
}

// handleRag answers a rag command, off the read loop: a search embeds the
// query, and a first ingest creates an index.
func (c *conn) handleRag(cmd proto.Command) {
	go func() {
		h, err := c.srv.ragHost(context.Background())
		if err != nil {
			c.ack(cmd, "", err)
			return
		}
		var out any
		switch p := cmd.Payload.(type) {
		case *proto.RagSearch:
			out, err = h.Search(context.Background(), *p)
		case *proto.RagIngest:
			out, err = h.Ingest(*p)
		case *proto.RagJobs:
			out, err = h.Jobs(*p)
		case *proto.RagReembed:
			out, err = h.Reembed(*p)
		case *proto.RagForget:
			out, err = h.Forget(*p)
		case *proto.RagSync:
			out, err = h.Sync(*p)
		case *proto.RagTag:
			out, err = h.Tag(*p)
		case *proto.RagIndex:
			out, err = ragIndex(h, *p)
		case *proto.RagGC:
			out, err = h.GC()
		case *proto.RagDrop:
			out, err = h.Drop(*p)
		}
		if err != nil {
			c.ack(cmd, "", err)
			return
		}
		c.reply(cmd, "", out)
	}()
}

// countView keeps the connection's open sub-agent views: a view opens one,
// a leave closes one.
func (c *conn) countView(session string, a *proto.AgentCmd) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch a.Action {
	case "view":
		if c.views == nil {
			c.views = map[string]map[string]int{}
		}
		if c.views[session] == nil {
			c.views[session] = map[string]int{}
		}
		c.views[session][a.ID]++
	case "leave":
		if n := c.views[session][a.ID]; n > 1 {
			c.views[session][a.ID] = n - 1
		} else {
			delete(c.views[session], a.ID)
		}
	}
}

// leaveViews sends the leaves a departed client did not, to a running
// engine only: a stopped one has no watchers left to drop.
func (c *conn) leaveViews(session string, views map[string]int) {
	if len(views) == 0 {
		return
	}
	ses, err := c.srv.svc.Get(c.who, session)
	if err != nil {
		return
	}
	for id, n := range views {
		for range n {
			_ = ses.sendIfRunning(proto.NewCommand("", &proto.AgentCmd{ID: id, Action: "leave"}))
		}
	}
}

// subscribe catches the connection up on a session and follows it live.
// Following starts the engine if it is not running.
func (c *conn) subscribe(cmd proto.Command, p *proto.Subscribe) {
	ses, err := c.srv.svc.Get(c.who, cmd.Session)
	if err != nil {
		c.ack(cmd, cmd.Session, err)
		return
	}
	snap, replay, sub, err := ses.subscribeRecord(p.After, p.Epoch, p.RecordAfter, p.RecordMax)
	if err != nil {
		c.ack(cmd, cmd.Session, err)
		return
	}
	c.mu.Lock()
	if old, ok := c.subs[cmd.Session]; ok {
		old.Close()
	}
	c.subs[cmd.Session] = sub
	c.mu.Unlock()
	c.ack(cmd, cmd.Session, nil)
	if snap != nil {
		c.send(*snap)
	}
	for _, ev := range replay {
		c.send(ev)
	}
	go func() {
		var last uint64
		for ev := range sub.C() {
			last = ev.Seq
			c.send(ev)
		}
		// Dropped for falling behind: say so, and from where to resume.
		if errors.Is(sub.Err(), proto.ErrSlow) {
			c.ack(cmd, cmd.Session, fmt.Errorf("dropped: fell behind; subscribe after %d", last))
		}
	}()
	if err := ses.startIfMay(); err != nil {
		c.reply(proto.Command{}, cmd.Session, &proto.EngineState{State: "start_failed", Reason: err.Error()})
	}
}

// uiChanged sends a member's new UI state to that member's other
// connections following the session. Nobody else sees it.
func (s *Server) uiChanged(from *conn, session string, state map[string]any) {
	s.mu.Lock()
	var to []*conn
	for c := range s.conns {
		if c == from || c.who != from.who {
			continue
		}
		c.mu.Lock()
		_, following := c.subs[session]
		c.mu.Unlock()
		if following {
			to = append(to, c)
		}
	}
	s.mu.Unlock()
	for _, c := range to {
		ev := proto.NewEvent(&proto.UIState{State: state})
		ev.Session, ev.TS = session, time.Now()
		c.send(ev)
	}
}
