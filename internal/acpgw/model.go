package acpgw

// The host's model, served (docs/model.md "Serving it"): dund keeps it
// (internal/dund/model.go); the gateway serves it at /model, follows it
// (model_subscribe) and pushes each change to the desks connected
// (_dun/model, on the connection that carries _dunacp/sessions, so through
// the relay too), and registers its own source into it (model_put): its
// tasks (agents that are not dun, tasks.go), the live requests of the
// sessions it holds, and what it alone knows of a session (its title and
// words from its log, its close, how the desk opens it).
//
//	GET /model?since=<seq>&epoch=<epoch>  {host, schema, epoch, seq, snapshot?, records?, deltas?}
//
// The push is {host, schema, epoch, seq, deltas} per change, or {host,
// epoch, seq, reset: true} when the desk must read /model again (dund
// restarted: a new epoch).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iodesystems/dun/proto"
)

const noteModel = "_dun/model"

// modelPutDelay coalesces the gateway source's changes into one put
// (modelHub.putDelay when set). Nothing puts it on a timer: what no code
// path marks (a log written by a session the gateway does not hold) is
// seen by the logs' watch (watchModelLogs).
const modelPutDelay = time.Second

var (
	// sockSettle and sockSettleTries: after dund's socket changed and does
	// not take a dial yet, the follower looks sockSettleTries times more,
	// sockSettle, then twice that, and so on (followModel). Bounded, and
	// only after a socket event: no timer runs while dund is away.
	sockSettle      = 25 * time.Millisecond
	sockSettleTries = 4
	// modelLostMax bounds the wait before following a dund that answers
	// and dropped the follower again.
	modelLostMax = 30 * time.Second
)

// modelHub is the gateway's side of the model: where the follower is, and
// what the gateway source said last.
type modelHub struct {
	mu      sync.Mutex
	epoch   string
	seq     uint64
	once    sync.Once
	on      bool // startModel ran: the gateway source is kept in dund's model
	timer   *time.Timer
	lastPut string
	// putDelay is modelMark's coalescing delay: modelPutDelay when 0.
	// Tests shorten it, or lengthen it so no timer puts.
	putDelay time.Duration
	// factsOnly: the dund followed now said ReadsFactsOnly in its first
	// reply, so the gateway source may carry FactsOnly rows; false from
	// each new follow until that reply.
	factsOnly bool
	// logsErr is why the logs are not watched (armModelLogs), nil when
	// they are.
	logsErr error
	// sock is the follower's watch of dund's socket (sockwatch.go), once
	// it has one.
	sock *sockWatch
	// done is closed when the follower and the logs' watch have returned
	// (startModel made it); Close waits for it.
	done chan struct{}
}

// modelDelta is one change as the desk reads it.
type modelDelta struct {
	Seq  uint64        `json:"seq"`
	Put  *proto.Record `json:"put,omitempty"`
	Gone string        `json:"gone,omitempty"`
}

// ModelAnswer is /model's answer and the gat query model's (api.go).
type ModelAnswer struct {
	Host     string         `json:"host"`
	Schema   int            `json:"schema,omitempty"`
	Epoch    string         `json:"epoch"`
	Seq      uint64         `json:"seq"`
	Snapshot bool           `json:"snapshot,omitempty"`
	Records  []proto.Record `json:"records,omitempty"`
	Deltas   []modelDelta   `json:"deltas,omitempty"`
	// Sidebar: this gateway puts the side bar's facts into the host's
	// model and the dund behind it derives them (proto.Chat Attached,
	// Cost, Line, Activity, Next, Loops; ModelReply.ReadsFactsOnly), so a
	// desk reads them from the chats and not from _dunacp/sessions. An
	// older gateway's answer, or one of an older dund, has no sidebar
	// (docs/dun-acp.md "The side bar's data").
	Sidebar bool `json:"sidebar,omitempty"`
}

// modelPush is the _dun/model push's body: an answer, a reset, or setup.
type modelPush struct {
	ModelAnswer
	// Reset: the desk reads the model again (dund restarted: a new epoch).
	Reset bool `json:"reset,omitempty"`
	// Setup is pushed when the host enters setup mode (not up: what the
	// desk draws) or leaves it (up: read the model and the agents again);
	// setup.go.
	Setup *DundStatus `json:"setup,omitempty"`
}

// answerOf is dund's reply as the desk reads it, each record stamped with
// this host's name.
func (s *Server) answerOf(r proto.ModelReply) ModelAnswer {
	a := ModelAnswer{Host: s.Name, Schema: r.Schema, Epoch: r.Epoch, Seq: r.Seq, Snapshot: r.Snapshot, Sidebar: r.ReadsFactsOnly}
	for _, rec := range r.Records {
		rec.Host = s.Name
		a.Records = append(a.Records, rec)
	}
	if a.Snapshot && a.Records == nil {
		a.Records = []proto.Record{}
	}
	for _, d := range r.Deltas {
		md := modelDelta{Seq: d.Seq, Gone: d.Gone}
		if d.Put != nil {
			p := *d.Put
			p.Host = s.Name
			md.Put = &p
		}
		a.Deltas = append(a.Deltas, md)
	}
	return a
}

// serveModel serves GET /model.
func (s *Server) serveModel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET", http.StatusMethodNotAllowed)
		return
	}
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	a, err := s.modelRead(r.Context(), since, r.URL.Query().Get("epoch"))
	if err != nil {
		http.Error(w, err.Error(), err.code)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// modelRead asks dund for the model: a snapshot (since 0, or epoch not
// dund's), or the deltas after since in epoch. GET /model and the gat
// query model (api.go) both answer with it.
func (s *Server) modelRead(ctx context.Context, since uint64, epoch string) (ModelAnswer, *opErr) {
	sock := s.msg.dund()
	if sock == "" {
		return ModelAnswer{}, &opErr{http.StatusServiceUnavailable, "the host's model is dund's, and dund is not running"}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &proto.ModelGet{Since: since, Epoch: epoch})
	if err != nil {
		return ModelAnswer{}, &opErr{http.StatusBadGateway, "dund: " + err.Error()}
	}
	rep, ok := ev.Payload.(*proto.ModelReply)
	if !ok {
		return ModelAnswer{}, &opErr{http.StatusBadGateway, "dund does not keep the host's model (an older dund)"}
	}
	return s.answerOf(*rep), nil
}

// startModel follows dund's model and keeps the gateway source in it,
// until the server closes (UseDund; a test calls it). The logs' watch is
// armed before the follower starts: the follower's first put reads the
// logs after it, so a log written at any time is in a put.
func (s *Server) startModel() {
	s.model.once.Do(func() {
		s.model.mu.Lock()
		s.model.on = true
		s.model.done = make(chan struct{})
		s.model.mu.Unlock()
		lw := s.armModelLogs()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			s.followModel(s.msg.stop)
		}()
		go func() {
			defer wg.Done()
			s.watchModelLogs(lw, s.msg.stop)
		}()
		go func() {
			wg.Wait()
			close(s.model.done)
		}()
	})
}

// noWatchLook is how often a watch fsnotify could not make (no inotify
// instance or watch left: max_user_instances, max_user_watches) is made
// up for: a look, and another try at the watch. Only then does a timer
// run; it is logged.
var noWatchLook = 5 * time.Second

// newFSWatcher is fsnotify.NewWatcher; a test makes it fail, as a box out
// of inotify instances does.
var newFSWatcher = fsnotify.NewWatcher

// modelLogs is the logs' watch (watchModelLogs): fw nil while fsnotify
// cannot, err why.
type modelLogs struct {
	root    string
	fw      *fsnotify.Watcher
	err     error
	watched map[string]bool
}

// armModelLogs watches the logs' root and each agent's directory in it;
// nil with no home.
func (s *Server) armModelLogs() *modelLogs {
	if s.Home == "" {
		return nil
	}
	lw := &modelLogs{root: filepath.Join(s.Home, "logs")}
	_ = os.MkdirAll(lw.root, 0o700)
	lw.arm(s)
	if lw.err != nil {
		s.Logf("dun-acp: the host's model: no watch of the logs (%v): a log written by a session the gateway does not hold is looked for every %s until there is one", lw.err, noWatchLook)
	}
	s.model.mu.Lock()
	s.model.logsErr = lw.err
	s.model.mu.Unlock()
	return lw
}

// arm makes the watch when there is none, then watches each agent's
// directory not watched yet; whether one was added.
func (lw *modelLogs) arm(s *Server) (added bool) {
	if lw.fw == nil {
		fw, err := newFSWatcher()
		if err == nil {
			if err = fw.Add(lw.root); err != nil {
				fw.Close()
			}
		}
		if err != nil {
			lw.err = err
			return false
		}
		lw.fw, lw.err, lw.watched = fw, nil, map[string]bool{}
	}
	for _, a := range s.agentList() {
		if d := filepath.Join(lw.root, a.Name); !lw.watched[d] && lw.fw.Add(d) == nil {
			lw.watched[d] = true
			added = true
		}
	}
	return added
}

// watchModelLogs marks the gateway source when a session log is made or
// written (<home>/logs/<agent>/*.jsonl, what loggedSessions reads), until
// stop: a log no code path marks reaches the model by this event, not by
// a timer. An agent's directory not there yet is watched once the logs'
// root says it was made, and looked in then: a log written in it before
// its watch has sent no event.
func (s *Server) watchModelLogs(lw *modelLogs, stop <-chan struct{}) {
	if lw == nil {
		return
	}
	for lw.fw == nil {
		// No watch: look, and try again for one, every noWatchLook.
		select {
		case <-stop:
			return
		case <-time.After(noWatchLook):
		}
		s.modelMark()
		if lw.arm(s); lw.fw != nil {
			s.Logf("dun-acp: the host's model: the logs are watched now")
			s.model.mu.Lock()
			s.model.logsErr = nil
			s.model.mu.Unlock()
		}
	}
	defer lw.fw.Close()
	for {
		select {
		case <-stop:
			return
		case ev, ok := <-lw.fw.Events:
			if !ok {
				return
			}
			if filepath.Dir(ev.Name) == lw.root { // an agent's directory made
				if lw.arm(s) {
					s.modelMark()
				}
				continue
			}
			if strings.HasSuffix(ev.Name, ".jsonl") {
				s.modelMark()
			}
		case _, ok := <-lw.fw.Errors:
			if !ok {
				return
			}
			// An overflow (events dropped): look, since what it dropped
			// may be a log.
			s.modelMark()
		}
	}
}

// pushModel sends a to every desk that asked for the pushes (hub.go).
func (s *Server) pushModel(a modelPush) {
	s.pushes.publish(topicModel, notification(noteModel, a))
}

// followModel subscribes to dund's model and pushes its changes; a new
// epoch is a reset. While no dund answers nothing polls: the follower
// looks again when dund's socket changes on disk (sockwatch.go), when
// setup mode asks (setup.kick: an action ran, a desk looked at an old
// dund), or never. A dund gone with dun installed is started again, once
// (setup.go autoStart).
func (s *Server) followModel(stop <-chan struct{}) {
	said := "" // the last error logged
	var sw *sockWatch
	defer func() { sw.close() }()
	settle := 0 // looks left after the socket changed (sockSettleTries)
	// lost: the follow ended with dund still answering (it dropped this
	// subscriber): dial again after backoff, doubled each time it ends
	// before its first reply, up to modelLostMax.
	var backoff time.Duration
	for {
		if sw == nil {
			// Watched from before the first look, so a dund that comes
			// while this one is followed (or is not), or as the watch is
			// made, is an event or is seen by the look after it.
			at := s.msg.dundAt()
			if at == "" {
				at = s.msg.dund()
			}
			if at != "" {
				sw = newSockWatch(at, s.Logf)
				s.model.mu.Lock()
				s.model.sock = sw
				s.model.mu.Unlock()
			}
		}
		sock := s.msg.dund()
		s.setup.looked()
		if sock != "" {
			err := s.followOnce(sock, stop)
			if s.setup.setLive(false) {
				backoff = 0 // it had subscribed
			}
			var old *oldDundErr
			if errors.As(err, &old) && !s.closed() {
				// A dund too old to keep the model: setup mode, and no
				// retry. The follower waits for Restart (the socket
				// changes when it re-execs), a desk looking at the host
				// again (setup.go), or another dund on the socket.
				s.markOld(sock, old.msg)
				s.noteSetup(false)
				select {
				case <-stop:
					return
				case <-s.setup.retry:
				case <-sw.wake():
					s.setup.sockWoke()
				}
				continue
			}
			if err != nil && !errors.Is(err, net.ErrClosed) && !s.closed() && err.Error() != said {
				// Once per new error, not once per look: a dund that stays
				// away is setup mode, not a line each time it is looked at.
				said = err.Error()
				s.Logf("dun-acp: the host's model: %v", err)
			}
			if err == nil {
				said = ""
			}
		}
		up, at := s.dundReach(true)
		if !up && !s.closed() {
			s.autoStart()      // dun installed, dund not running: start it, once (setup.go)
			s.noteSetup(false) // setup mode, with the start under way when there is one
		}
		var again <-chan time.Time
		switch {
		case up && sock != "":
			// dund answers and the follow ended: follow it again, after
			// a backoff (no socket event is coming for a dund that stays).
			backoff = min(max(backoff*2, sockSettle), modelLostMax)
			again = time.After(backoff)
		case !up && at != "" && settle > 0:
			// A socket that has just appeared may not take a dial yet
			// (bound, not listening): a few looks, each later, after that
			// event only.
			again = time.After(sockSettle << (sockSettleTries - settle))
			settle--
		}
		select {
		case <-stop:
			return
		case <-s.setup.retry:
		case <-sw.wake():
			s.setup.sockWoke()
			settle = sockSettleTries
		case <-again:
		}
	}
}

func (s *Server) followOnce(sock string, stop <-chan struct{}) error {
	var d net.Dialer
	c, err := d.Dial("unix", sock)
	if err != nil {
		return err
	}
	defer c.Close()
	gone := make(chan struct{}) // followOnce returned
	defer close(gone)
	go func() {
		select {
		case <-stop:
		case <-gone:
		}
		c.Close()
	}()
	h := &s.model
	h.mu.Lock()
	since, epoch := h.seq, h.epoch
	h.factsOnly = false // until this dund's first reply says it reads them
	h.mu.Unlock()
	cmd := proto.NewCommand("model", &proto.ModelSubscribe{Since: since, Epoch: epoch})
	if err := json.NewEncoder(c).Encode(cmd); err != nil {
		return err
	}
	dec := json.NewDecoder(bufio.NewReader(c))
	events := make(chan proto.Event)
	subscribed := false // its first reply came
	errc := make(chan error, 1)
	go func() {
		for {
			var ev proto.Event
			if err := dec.Decode(&ev); err != nil {
				errc <- err
				return
			}
			select {
			case events <- ev:
			case <-gone:
				return
			}
		}
	}()
	for {
		select {
		case <-stop:
			return nil
		case err := <-errc:
			return err
		case ev := <-events:
			if a, ok := ev.Payload.(*proto.Ack); ok {
				if a.Error != "" && !subscribed {
					return &oldDundErr{a.Error} // an older dund: it does not know model_subscribe
				}
				if a.Error != "" {
					return errors.New(a.Error) // a subscriber dropped behind
				}
				continue
			}
			rep, ok := ev.Payload.(*proto.ModelReply)
			if !ok {
				continue
			}
			first := ev.Re == cmd.CID
			subscribed = true
			h.mu.Lock()
			reset := rep.Snapshot && (rep.Epoch != h.epoch || rep.Seq != h.seq)
			h.epoch, h.seq = rep.Epoch, rep.Seq
			if first {
				h.factsOnly = rep.ReadsFactsOnly
			}
			h.mu.Unlock()
			switch {
			case reset:
				s.pushModel(modelPush{ModelAnswer: ModelAnswer{Host: s.Name, Schema: rep.Schema, Epoch: rep.Epoch, Seq: rep.Seq}, Reset: true})
			case len(rep.Deltas) > 0:
				a := s.answerOf(*rep)
				a.Records = nil
				s.pushModel(modelPush{ModelAnswer: a})
			}
			if first {
				s.setup.setLive(true)
				s.clearOld()
				s.noteSetup(true)      // out of setup mode, if it was in it (setup.go)
				s.putModelSource(true) // a dund restarted forgot it
			}
		}
	}
}

// modelMark says the gateway source may have changed: put after
// putDelay (modelPutDelay).
func (s *Server) modelMark() {
	h := &s.model
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.on && h.timer == nil {
		d := h.putDelay
		if d == 0 {
			d = modelPutDelay
		}
		h.timer = time.AfterFunc(d, func() {
			h.mu.Lock()
			h.timer = nil
			h.mu.Unlock()
			s.putModelSource(false)
		})
	}
}

// modelPutNow puts the gateway source now, not modelPutDelay later: a
// change the person or an agent made through the gateway (a rename, a
// close) is in the host's model as it is made, before its answer goes.
func (s *Server) modelPutNow() {
	h := &s.model
	h.mu.Lock()
	on := h.on
	h.mu.Unlock()
	if on {
		s.putModelSource(false)
	}
}

// putModelSource registers the gateway source into dund's model when it
// changed since the last put (or always, with force).
func (s *Server) putModelSource(force bool) {
	sock := s.msg.dund()
	if sock == "" || s.closed() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	in := s.modelSource(ctx)
	b, _ := json.Marshal(in)
	h := &s.model
	h.mu.Lock()
	same := string(b) == h.lastPut
	h.mu.Unlock()
	if same && !force {
		return
	}
	if _, err := dundAsk(ctx, sock, &proto.ModelPut{Source: "gateway", Input: in}); err != nil {
		if s.closed() {
			return
		}
		s.Logf("dun-acp: the host's model: put: %v", err)
		return
	}
	h.mu.Lock()
	h.lastPut = string(b)
	h.mu.Unlock()
}

// modelSource is the gateway source (proto.ModelInput): the sessions it has
// logs of (by the id dund knows a dun session by, else as its tasks name
// them, "<agent>:<session>" or the owner's id), with their titles, words,
// closes and, for the ones it has attached, the side bar's facts (cost,
// line, activity, next firing); the host's loops; its own tasks; the
// live requests it has open.
func (s *Server) modelSource(ctx context.Context) proto.ModelInput {
	// The agents first: detection may add one (a managed dun no
	// agents.json names, as the installer leaves it), and the logs read
	// next are only the known agents'. Read after it, a gateway's first put
	// at its start had none of its logs, nor anything they alone say (a
	// stream's starter, a title), until a log changed.
	dunA := s.dunAgent(ctx)
	rows, _ := s.loggedSessions()
	if more, _ := s.dundRows(ctx, dundListN, rows); len(more) > 0 {
		rows = append(rows, more...)
	}
	s.markRows(rows)
	loops, dundNext := s.sideLoops(ctx) // the side bar's (sidebar.go): the host's loops, dund's soonest per session
	in := proto.ModelInput{}
	if dunA != nil {
		in.Agent = dunA.Name
	}
	idOf := map[[2]string]string{} // (agent, session) → the model's id
	type startedRow struct {
		i  int    // its row in in.Sessions
		by string // its log header's spawnedBy
	}
	var started []startedRow
	outcome := s.projects.outcomes()
	dun := map[string]bool{}
	for _, a := range s.agentList() {
		dun[a.Name] = s.isDunAgent(a)
	}
	for _, r := range rows {
		if r.Listed || r.ReviewOf != "" {
			continue
		}
		ms := proto.ModelSession{Agent: r.Agent, Workspace: r.Cwd, Title: r.Title, Prompt: r.Prompt, Last: r.Last, Updated: r.Updated.UTC()}
		if r.Archived != nil {
			ms.Archived = &proto.ChatClosed{Reason: r.Archived.Reason, Note: r.Archived.Note, At: r.Archived.At.UTC()}
		}
		ms.SpawnedBy = r.SpawnedBy
		switch {
		case r.Dund || dun[r.Agent]:
			ms.ID = r.SessionID
			if r.AgentSessionID != "" {
				ms.ID, ms.OpenID = r.AgentSessionID, r.SessionID
			}
		default:
			ms.ID, ms.OpenID = r.Agent+":"+r.SessionID, r.SessionID
			if o := s.tasks.ownerBySession(r.Agent, r.SessionID); o != "" {
				ms.ID = o
			}
		}
		if a := s.agent(r.Agent); a != nil && !r.Dund {
			a.mu.Lock()
			if ss := a.sessions[r.SessionID]; ss != nil {
				// Attached: the side bar's facts, as pushSide sends them.
				p := s.livePatch(a, ss, dundNext)
				ms.Attached, ms.Cost, ms.Line, ms.Activity, ms.Next = true, p.Cost, p.Line, p.Activity, p.Next
			}
			a.mu.Unlock()
		}
		ms.Outcome = outcome[r.Agent+":"+r.SessionID]
		idOf[[2]string{r.Agent, r.SessionID}] = ms.ID
		if ms.SpawnedBy == "" && r.StartedBy != "" {
			started = append(started, startedRow{len(in.Sessions), r.StartedBy})
		}
		in.Sessions = append(in.Sessions, ms)
	}
	// Who started a session, as the gateway recorded it (its log header's
	// spawnedBy), by the starter's model id: the model then puts it under
	// the starter's ask (hostmodel nodesOf). Only a starter among these rows:
	// one the host does not know would leave the session in no ask at all,
	// so it stays a root, as before (docs/notes/stream-children.md, phase a).
	for _, st := range started {
		agent, sid, ok := strings.Cut(st.by, ":")
		if !ok {
			continue
		}
		if id := idOf[[2]string{agent, sid}]; id != "" && id != in.Sessions[st.i].ID {
			in.Sessions[st.i].SpawnedBy = id
		}
	}
	// An attached session no row above names (a review, a log past the
	// newest maxListed): a row for its side bar facts only (FactsOnly), so
	// the side bar keeps showing it. Only to a dund that reads them
	// (ModelReply.ReadsFactsOnly): an older one would derive the row as an
	// ask.
	s.model.mu.Lock()
	factsOnly := s.model.factsOnly
	s.model.mu.Unlock()
	for _, a := range s.agentList() {
		if !factsOnly {
			break
		}
		type facts struct {
			sid string
			ms  proto.ModelSession
		}
		var add []facts
		a.mu.Lock()
		for sid, ss := range a.sessions {
			if idOf[[2]string{a.Name, sid}] != "" {
				continue
			}
			ms := proto.ModelSession{ID: a.Name + ":" + sid, OpenID: sid, Agent: a.Name, Workspace: ss.cwd, FactsOnly: true}
			switch {
			case dun[a.Name] && ss.agentID != "":
				ms.ID = ss.agentID
			case dun[a.Name]:
				ms.ID, ms.OpenID = sid, ""
			}
			p := s.livePatch(a, ss, dundNext)
			ms.Attached, ms.Cost, ms.Line, ms.Activity, ms.Next = true, p.Cost, p.Line, p.Activity, p.Next
			add = append(add, facts{sid, ms})
		}
		a.mu.Unlock()
		for _, f := range add {
			if !dun[a.Name] {
				if o := s.tasks.ownerBySession(a.Name, f.sid); o != "" {
					f.ms.ID = o
				}
			}
			idOf[[2]string{a.Name, f.sid}] = f.ms.ID
			in.Sessions = append(in.Sessions, f.ms)
		}
	}
	// The loops, each by its session's model id: a row's, else dund's id
	// (a dund entry on a session the gateway has no row of) or what a row
	// of it would be. A loop whose session no row names gets a FactsOnly
	// row, so it is on a chat (dund's own row of a dund session, when it
	// has one, makes that chat what it is).
	for _, l := range loops {
		k := [2]string{l.Agent, l.SessionID}
		id := idOf[k]
		if id == "" && !factsOnly {
			continue // no chat to carry it on an older dund
		}
		if id == "" {
			ms := proto.ModelSession{ID: l.Agent + ":" + l.SessionID, OpenID: l.SessionID, Agent: l.Agent, FactsOnly: true}
			if l.From == "dund" || dun[l.Agent] {
				ms.ID, ms.OpenID = l.SessionID, ""
			}
			id, idOf[k] = ms.ID, ms.ID
			in.Sessions = append(in.Sessions, ms)
		}
		in.Loops = append(in.Loops, proto.ModelLoop{Session: id, ChatLoop: l.ChatLoop})
	}
	in.Listing = s.tasks.listing()
	for _, l := range s.liveAsks() {
		id := idOf[[2]string{l.Agent, l.SessionID}]
		if id == "" {
			id = l.Session
		}
		row, _ := json.Marshal(l)
		in.Live = append(in.Live, proto.ModelLive{ID: l.ID, Session: id, Method: l.Live.Method, Question: l.Question, Row: row})
	}
	return in
}

// closed: the server is closing (its messaging stopped).
func (s *Server) closed() bool {
	select {
	case <-s.msg.stop:
		return true
	default:
		return false
	}
}
