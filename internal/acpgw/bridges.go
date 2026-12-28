package acpgw

// Bridges follow a dun update (Carl 2026-12-18; docs/dun-acp.md "Bridges
// follow a dun update", docs/decisions.md). `dun update` replaces dun's
// file and dund moves its engines to the new build, but each session's
// `dun acp` the gateway started is a process of the old file: a fix to the
// bridge looked shipped while the session ran the old code, and only a
// restart of dun-acp moved it.
//
// So the gateway compares each dun agent's processes with its install as
// the detection last verified it (its file's real path, size, mtime and
// inode, and the version its initialize said). A session whose process is
// older is moved: its process is stopped and a new one started from the
// install, the session loaded into it (session/load: dund's session goes
// on; its desks are told and reload it), and pinned to it. A session in a
// turn (one asking the person is in its turn) is moved at the turn's end
// (reloadAfterTurn), never cut. The gateway's own requests on a session
// (a proposal, a loop's gate) do not hold a move: they are the gateway's,
// not the process's, and stay open across it with their ids (Carl
// 2026-12-18: "open proposals and toolcalls should be reimported"). A session asleep is left as it is: its
// next wake is the pin's (pin.go).
//
// When it looks: after every detection that changed the served set
// (RefreshAgents: the desk's /agents and /updates notice a changed file,
// a desk-started update and the managed dun's install re-detect), and
// every bridgeWatchEvery while a dun session's process runs: the watcher
// is how `dun update` from a terminal is seen (dun does not tell the
// gateway). POST /agents/follow {"id"} (the desk's Restart) does it now.
// The watcher's tick is also the one look that probes again a row whose
// probe failed transiently (LookBackground), any agent's, dun or not: a
// request's look reuses that failure and does not wait on it.

import (
	"context"
	"time"
)

// bridgeWatchEvery is how often the gateway looks at its dun agents'
// files while a session's process runs. A variable for tests.
var bridgeWatchEvery = 30 * time.Second

// BridgeStatus is an agent's sessions' processes that run an older build
// than its install (/agents' "bridges"); nil when none does.
type BridgeStatus struct {
	Older   int    `json:"older"`             // sessions whose process is older
	Running string `json:"running,omitempty"` // the version one of them runs
	Waiting int    `json:"waiting,omitempty"` // of them, those in a turn: moved at its end
}

// installed is an agent's install as the detection verified it: what a
// process of it now would run.
type installed struct {
	file    string // rowFile
	version string
}

// installOf is agent id's install, when the detection verified it and its
// file is still that (a file changed since is detected again first: it
// may be half-written).
func (s *Server) installOf(id string) (installed, bool) {
	r, ok := s.describe(id)
	if !ok || !r.OK() || r.file == "" || r.Found == "" || rowFile(r.Found) != r.file {
		return installed{}, false
	}
	return installed{file: r.file, version: r.Version}, true
}

// older reports whether p runs another build than in.
func (p *process) older(in installed) bool {
	if p.file != "" && p.file != in.file {
		return true
	}
	return in.version != "" && p.version != "" && p.version != in.version
}

// followsInstall: a's sessions' processes are moved to its new build. A
// shared process (agents.json) is not: it is every session's at once.
// a.mu is held.
func (a *Agent) followsInstall() bool {
	return !a.closed && !a.gone && !a.shared() && a.isDun()
}

// follow moves each session of a whose process is older than in: at once
// when it is idle, at its turn's end when it is in one. It answers what
// still runs older.
func (a *Agent) follow(in installed) *BridgeStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.followsInstall() {
		return nil
	}
	busy := map[*process]bool{} // a request either way under way
	for _, o := range a.out {
		busy[o.proc] = true
	}
	for _, r := range a.in {
		busy[r.proc] = true
	}
	var st BridgeStatus
	for _, s := range a.sessions {
		p := s.proc
		if p == nil || p.stopping || !p.isReady || !p.older(in) {
			continue
		}
		st.Older++
		st.Running = p.version
		if s.prompting {
			if !s.follow {
				a.logf("dun-acp: %s: session %s runs %s; it moves to %s when its turn ends", a.Name, s.id, verOr(p.version), verOr(in.version))
			}
			s.follow, s.reloadAfterTurn = true, true
			st.Waiting++
			continue
		}
		if busy[p] || s.waking || s.restoring != nil || len(s.pending) > 0 || s.info == nil {
			st.Waiting++ // the next look moves it
			continue
		}
		a.logf("dun-acp: %s: session %s runs %s; moving it to %s", a.Name, s.id, verOr(p.version), verOr(in.version))
		s.follow = true
		a.reloadWhy(s, whyFollow)
		st.Older--
	}
	if st.Older == 0 {
		return nil
	}
	return &st
}

// bridges is follow's answer without moving anything (/agents).
func (a *Agent) bridges(in installed) *BridgeStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.followsInstall() {
		return nil
	}
	var st BridgeStatus
	for _, s := range a.sessions {
		p := s.proc
		if p == nil || p.stopping || !p.isReady || !p.older(in) {
			continue
		}
		st.Older++
		st.Running = p.version
		if s.prompting {
			st.Waiting++
		}
	}
	if st.Older == 0 {
		return nil
	}
	return &st
}

func verOr(v string) string {
	if v == "" {
		return "a build of no version"
	}
	return v
}

// followedTo names p's build for a moved session's note.
func followedTo(p *process) string {
	if p.version == "" {
		return "the new build"
	}
	return "dun " + p.version
}

// followBridges moves the older processes of every dun agent (only id's,
// when id is set) to its install.
func (s *Server) followBridges(id string) {
	for _, a := range s.agentList() {
		if id != "" && a.Name != id {
			continue
		}
		if in, ok := s.installOf(a.Name); ok {
			a.follow(in)
		}
	}
}

// bridgeStatus is a's older processes, for /agents.
func (s *Server) bridgeStatus(a *Agent) *BridgeStatus {
	in, ok := s.installOf(a.Name)
	if !ok {
		return nil
	}
	return a.bridges(in)
}

// runsDun reports whether a dun session's process runs on any agent: the
// watcher looks only then.
func (s *Server) runsDun() bool {
	for _, a := range s.agentList() {
		a.mu.Lock()
		on := a.followsInstall()
		n := 0
		if on {
			for _, ss := range a.sessions {
				if ss.proc != nil {
					n++
				}
			}
		}
		a.mu.Unlock()
		if n > 0 {
			return true
		}
	}
	return false
}

// watchBridges looks every bridgeWatchEvery (watchLook).
func (s *Server) watchBridges(stop <-chan struct{}) {
	t := time.NewTicker(bridgeWatchEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.watchLook()
		}
	}
}

// watchLook is the watcher's look. While a dun session's process runs,
// the detection notices a changed file (recheckFiles: once it has kept
// still, probed). While a row's probe failed transiently, its file is
// probed again (RefreshAgents, LookBackground), outside recheckFiles' one
// look at a time, so no request waits on it. Then the processes older
// than their install are moved.
func (s *Server) watchLook() {
	dun, again := s.runsDun(), s.transientRows()
	if !dun && !again {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if dun {
		s.detected(ctx)
	}
	if again {
		s.RefreshAgents(ctx, LookBackground)
	}
	s.followBridges("")
}

// transientRows reports whether a row of the last detection failed
// transiently (Detected.transient).
func (s *Server) transientRows() bool {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	if s.det == nil {
		return false
	}
	for _, r := range s.det.rows {
		if r.transient {
			return true
		}
	}
	return false
}
