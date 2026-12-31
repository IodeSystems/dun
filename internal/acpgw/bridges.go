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
// A move that fails goes back: when the new build's process exits, refuses
// the session or does not answer initialize, wakeFailed wakes the session
// once more on the file it is pinned to (the build it ran), what waited on
// the move kept for that wake; its desks are told why in plain words
// (movedBack, moveCause). movedTo keeps the failed install: no look moves
// the session toward it again (in memory: a restart tries it once more).
// Only the managed dun keeps the old file; a dun replaced in place fails
// the way back too, and the error says the move's failure first
// (afterFailedMove).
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
//
// No move loop (Carl's box 2026-12-27: ~/.local/bin/dun, a wrapper that
// execs the build managed.json names, was cached at the build it ran on
// Dec 16; each session's process said the new one; the session moved
// every 30 s, its MCP servers and the desk's chat reopened each time):
//   - A process the gateway started from the install's file (its file at
//     start is the detection's) answers initialize with the version that
//     file runs now. When that is not the detection's, the detection and
//     its cache take it (Server.ranVersion), before the process is ready,
//     so no look moves a session for the stale version. Taking it, not
//     probing the file again: the answer is a probe of that file at that
//     moment, and a second probe costs a process and could say otherwise
//     (a wrapper that picks by its working folder).
//   - A session is moved toward an install (its file and version) once
//     (session.movedTo). A move whose new process still runs another
//     version is not repeated for that install; a new install moves it.
//   - A dun script's file does not say what it runs: each background look
//     probes it again (detect.go isBinary), so a wrapper's new build is
//     seen with its file unchanged.

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// bridgeWatchEvery is how often the gateway looks at its dun agents'
// files while a session's process runs, unless Detector.WatchEvery says.
const bridgeWatchEvery = 30 * time.Second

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
		if p == nil || p.stopping || !p.isReady || !p.older(in) || s.tried(in) {
			continue
		}
		st.Older++
		st.Running = p.version
		if s.prompting {
			s.movedTo = in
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
		s.follow, s.movedTo = true, in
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
		if p == nil || p.stopping || !p.isReady || !p.older(in) || s.tried(in) {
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

// tried reports whether s was moved toward in already and that move is
// done: it is not moved toward in again. a.mu is held.
func (s *session) tried(in installed) bool {
	return s.movedTo == in && !s.follow
}

// ranVersion: a process of agent id the gateway started from file (rowFile
// at its start) said it runs version. When file is still the detection's
// row's and the row says another version, the row, the agent's entry and
// the cache take version: the file runs it now (a wrapper whose build
// changed). The registry's locks only: called with no agent's lock held.
func (s *Server) ranVersion(id, file, version string) {
	if file == "" || version == "" {
		return
	}
	s.dmu.Lock()
	det := s.det
	var row Detected
	took, was := false, ""
	if det != nil {
		for i, r := range det.rows {
			if r.ID != id || !r.OK() || r.file != file || r.Version == version {
				continue
			}
			was, r.Version = r.Version, version
			r.Label = det.d.label(r, candidate{known: det.d.known(r.Kind), command: r.Command})
			rows := append([]Detected(nil), det.rows...) // a reader may range the old slice
			rows[i] = r
			det.rows, row, took = rows, r, true
			break
		}
	}
	s.dmu.Unlock()
	if !took {
		return
	}
	det.d.ranVersion(file, version)
	if a := s.agent(id); a != nil {
		a.logf("dun-acp: %s: its file runs %s now, not %s as probed; the detection takes it", id, verOr(version), verOr(was))
		a.setEntry(row)
	}
}

// startErr is a process that did not start a session: msg for the log
// and the desk's error, plain the cause in the person's words (a moved
// session's note, movedBack).
type startErr struct{ plain, msg string }

func (e *startErr) Error() string { return e.msg }

// The causes a moved session's note names.
const (
	causeExited  = "its process exited"
	causeRefused = "it refused to start"
	causeSilent  = "it did not answer"
)

// moveCause is err in the person's words: a startErr's cause, else its
// text (the gateway's own, never an agent's JSON).
func moveCause(err error) string {
	var se *startErr
	if errors.As(err, &se) {
		return se.plain
	}
	return err.Error()
}

// afterFailedMove is err, the failure of s's wake back to its pinned build
// after its move failed, with the move's failure first: a pin error keeps
// its code and data for the desk. a.mu is held.
func afterFailedMove(s *session, err error) error {
	pinned := "the build it ran"
	if s.pin != nil && s.pin.Version != "" {
		pinned = "dun " + s.pin.Version
	}
	head := fmt.Sprintf("dun was updated to %s, but the session could not start on it (%s), and ", verOr(s.movedTo.version), s.moveFailed)
	var pe *pinError
	if errors.As(err, &pe) {
		c := *pe
		c.msg = head + pinned + " is no longer installed: " + pe.msg
		return &c
	}
	return errors.New(head + "going back to " + pinned + " failed too (" + moveCause(err) + ").")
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

// watchBridges looks every Detector.WatchEvery, bridgeWatchEvery when 0
// (watchLook).
func (s *Server) watchBridges(stop <-chan struct{}) {
	every := bridgeWatchEvery
	s.dmu.Lock()
	if s.det != nil && s.det.d.WatchEvery > 0 {
		every = s.det.d.WatchEvery
	}
	s.dmu.Unlock()
	t := time.NewTicker(every)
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

// watchLook is the watcher's look. A changed file is probed once it has
// kept still (detected, recheckFiles), while a dun session's process runs
// or a row is to probe again. A row to probe again, its file unchanged
// (LookBackground, RefreshAgents): a transient failure, any agent's; a
// dun script (its file does not say what it runs: Detected.script) while
// a dun session's process runs or while it failed, a failure of a script
// being no more its file's verdict than its success. The re-probe runs
// outside recheckFiles' one look at a time, so no request waits on it.
// Then the processes older than their install are moved.
func (s *Server) watchLook() {
	dun := s.runsDun()
	again := s.rowsTo(func(r Detected) bool { return r.transient || (r.script && (dun || !r.OK())) })
	if !dun && !again {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	go func() { // Close ends the look: its probes are killed
		select {
		case <-s.bridgeStop:
			cancel()
		case <-ctx.Done():
		}
	}()
	if dun || again {
		s.detected(ctx) // a changed file, once it kept still
	}
	if again {
		s.RefreshAgents(ctx, LookBackground) // unchanged files: never changed ones
	}
	s.followBridges("")
}

// rowsTo reports whether a row of the last detection is one to probe
// again (probe: Detected.transient, Detected.script).
func (s *Server) rowsTo(probe func(Detected) bool) bool {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	if s.det == nil {
		return false
	}
	for _, r := range s.det.rows {
		if probe(r) {
			return true
		}
	}
	return false
}
