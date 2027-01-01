package dund

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/fswatch"
	"github.com/iodesystems/dun/proto"
)

// dund applies config edits (Carl 2026-12-18; docs/sessions-and-dund.md
// "Config edits"). An engine reads its config at start, its live keys
// aside: dund watches the files it reads there and, when one changes,
// restarts each idle
// engine on its conversation, as restart_engine does (moveEngine). A busy
// one is marked and restarts when it next goes idle: a turn is never cut,
// and an open question is carried across, or waited on (configIdle).
//
// What is watched:
//   - <home>/config.json and <home>/global-model.json: every engine.
//   - a workspace's committed dun.json and .dun/dun.json: the engines in
//     that workspace. dun.local.json and the project state directory's
//     files are dun's own writes (/mcp, /rag), which apply themselves.
//
// A burst of events (an editor's save is several writes) is looked at
// once, cfgDebounce after the last. A look compares each file's parse (its
// JSON, re-encoded: spacing and key order do not count) with the last, so
// a touch restarts nothing. config.json's live keys (dunconfig.LiveKeys)
// are not in the parse (dunconfig.RestartJSON): the engine reads them in
// place (dunconfig.Live), so an edit to them alone restarts nothing. A
// file that does not parse restarts nothing,
// and the marks waiting are dropped: the sessions keep their config, and
// are told so (proto.ConfigReload's Error), as dund's log is.
//
// fswatch watches the files' directories. A box out of inotify instances
// (max_user_instances, 128 by default) gives no watch, one out of inotify
// watches (max_user_watches) no watch of a directory: fswatch reads those
// files every fswatch.NoWatchLook (5 s) instead, a change its event, and
// tries for the watch again each time. dund's log says so, and so does
// `dun dund status` (Service.ConfigWatchNote).
//
// Off: DUN_NO_CONFIG_RELOAD=1 in dund's environment (no watch at all), or
// "no_config_reload": true in config.json (looked at on each change).

// cfgDebounce is how long a burst of events is waited out.
const cfgDebounce = 500 * time.Millisecond

// globalConfigFiles are the files in dund's home every engine reads at start.
var globalConfigFiles = []string{"config.json", "global-model.json"}

// workspaceConfigFiles are a workspace's files its engines read at start,
// relative to it.
var workspaceConfigFiles = []string{"dun.json", filepath.Join(".dun", "dun.json")}

// configWatch watches the config files and marks the sessions they change.
type configWatch struct {
	svc  *Service
	home string
	// afterFunc runs f once d has passed and returns its stop: the
	// debounce's clock (time.AfterFunc; a test's own).
	afterFunc func(d time.Duration, f func()) (stop func() bool)
	debounce  time.Duration

	fsw *fswatch.Watch

	mu     sync.Mutex
	stopT  func() bool // the debounce timer armed, or nil
	closed bool
	// global is the last parse of the global files; ws each watched
	// workspace's. badGlobal and badWS: the error last said, "" when none.
	global    string
	badGlobal string
	ws        map[string]string
	badWS     map[string]string
	looks     int // looks done, for tests
	lookMu    sync.Mutex
}

// WatchConfig starts dund's watch of the config files in home and the
// workspaces of the sessions that run (configWatch). Off with
// DUN_NO_CONFIG_RELOAD=1: it returns a stop that does nothing.
func (s *Service) WatchConfig(home string) (stop func(), err error) {
	if v := os.Getenv("DUN_NO_CONFIG_RELOAD"); v != "" && v != "0" {
		log.Printf("dund: config edits: not watched (DUN_NO_CONFIG_RELOAD=%s); an engine takes an edit when it next starts", v)
		return func() {}, nil
	}
	w, err := s.watchConfig(home, func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }, fswatch.Options{})
	if err != nil {
		return nil, err
	}
	return w.close, nil
}

// watchConfig is WatchConfig with the debounce's clock (afterFunc) and
// o's fsnotify maker and read interval (a test's).
func (s *Service) watchConfig(home string, afterFunc func(time.Duration, func()) func() bool, o fswatch.Options) (*configWatch, error) {
	w := &configWatch{svc: s, home: home, afterFunc: afterFunc, debounce: cfgDebounce,
		ws: map[string]string{}, badWS: map[string]string{}}
	o.Event = w.event
	o.Error = func(err error) { log.Printf("dund: config watch: %v", err) }
	o.Watched = func() { log.Printf("dund: config edits: watched again (a file-watch slot is free)") }
	w.fsw = fswatch.New(o)
	for _, n := range globalConfigFiles {
		if err := w.fsw.Add(filepath.Join(home, n)); err != nil {
			w.fsw.Close()
			return nil, fmt.Errorf("dund: config watch %s: %w", home, err)
		}
	}
	if err := w.fsw.Err(); err != nil {
		log.Printf("dund: config edits: %s", w.note())
	}
	g, _ := parseFiles(home, globalConfigFiles) // after the watch: an edit before it is in this parse, one after it an event
	w.mu.Lock()
	w.global = g
	w.mu.Unlock()
	s.mu.Lock()
	s.cfgw = w
	s.mu.Unlock()
	for _, ses := range s.all() {
		if ses.loaded() {
			w.noteWorkspace(ses.workspace)
		}
	}
	return w, nil
}

// note says, in plain words, why the config files are read on a timer ("":
// they are watched).
func (w *configWatch) note() string {
	err := w.fsw.Err()
	if err == nil {
		return ""
	}
	return fmt.Sprintf("read every %s, not watched: this box has no file-watch slots left (%v); dund tries again each time",
		w.fsw.Look(), err)
}

// ConfigWatchNote says why config edits are read on a timer, not watched
// ("": watched, or no watch at all).
func (s *Service) ConfigWatchNote() string {
	if w := s.cfgWatch(); w != nil {
		return w.note()
	}
	return ""
}

// noteWorkspace watches a workspace an engine starts in, its parse taken
// now as the one its engines start on.
func (w *configWatch) noteWorkspace(ws string) {
	if w == nil || ws == "" {
		return
	}
	ws = filepath.Clean(ws)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if _, ok := w.ws[ws]; ok {
		return
	}
	if err := w.fsw.Add(filepath.Join(ws, workspaceConfigFiles[0])); err != nil {
		return // a workspace gone, or out of watches: its edits wait for a start
	}
	_ = w.fsw.Add(filepath.Join(ws, workspaceConfigFiles[1])) // its directory is there only when the repo has one
	w.ws[ws], _ = parseFiles(ws, workspaceConfigFiles)
}

// watching: ws is watched (tests).
func (w *configWatch) watching(ws string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.ws[filepath.Clean(ws)]
	return ok
}

func (w *configWatch) close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	if w.stopT != nil {
		w.stopT()
	}
	w.mu.Unlock()
	w.fsw.Close()
	w.lookMu.Lock() // a look under way ends first
	w.lookMu.Unlock()
}

// event pokes the debounce when ev is about a watched file.
func (w *configWatch) event(ev fsnotify.Event) {
	dir, base := filepath.Dir(ev.Name), filepath.Base(ev.Name)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	watched := false
	switch {
	case dir == filepath.Clean(w.home):
		watched = slices.Contains(globalConfigFiles, base)
	case base == ".dun" && w.isWS(dir):
		if ev.Has(fsnotify.Create) {
			_ = w.fsw.Add(filepath.Join(ev.Name, "dun.json")) // made since: its directory watched from now
		}
		watched = true
	case base == "dun.json":
		watched = w.isWS(dir) || filepath.Base(dir) == ".dun" && w.isWS(filepath.Dir(dir))
	}
	if !watched {
		return
	}
	w.pokeLocked()
}

func (w *configWatch) isWS(dir string) bool { _, ok := w.ws[dir]; return ok }

// poke (re)arms the debounce: the look comes debounce after the last.
func (w *configWatch) pokeLocked() {
	if w.stopT != nil {
		w.stopT()
	}
	w.stopT = w.afterFunc(w.debounce, w.look)
}

// look compares the watched files' parse with the last and marks the
// sessions whose engines read a file that changed.
func (w *configWatch) look() {
	w.lookMu.Lock()
	defer w.lookMu.Unlock()
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.stopT = nil
	w.looks++
	wss := make([]string, 0, len(w.ws))
	for ws := range w.ws {
		wss = append(wss, ws)
	}
	w.mu.Unlock()
	slices.Sort(wss)

	off := reloadOff(w.home)
	sessions := w.svc.all()
	// The global files: every engine.
	g, gerr := parseFiles(w.home, globalConfigFiles)
	w.mu.Lock()
	gChanged, gWasBad := gerr == nil && g != w.global, w.badGlobal != ""
	gSaid := gerr != nil && w.badGlobal == gerr.Error()
	if gerr == nil {
		w.global, w.badGlobal = g, ""
	} else {
		w.badGlobal = gerr.Error()
	}
	w.mu.Unlock()
	if gerr != nil {
		if !gSaid { // said once, not at each look
			w.bad(gerr, sessions)
		}
		return
	}
	if gWasBad {
		w.clearBad(sessions, "")
	}
	marked := map[*session]bool{}
	if gChanged && !off {
		w.mark(sessions, "config changed ("+changedNames(w.home, globalConfigFiles, false)+")", marked,
			func(c *cfgSeen) bool { return c.global == g })
	}
	for _, ws := range wss {
		d, err := parseFiles(ws, workspaceConfigFiles)
		w.mu.Lock()
		changed, wasBad := err == nil && d != w.ws[ws], w.badWS[ws] != ""
		said := err != nil && w.badWS[ws] == err.Error()
		if err == nil {
			w.ws[ws] = d
			delete(w.badWS, ws)
		} else {
			w.badWS[ws] = err.Error()
		}
		w.mu.Unlock()
		inWS := sessionsIn(sessions, ws)
		if err != nil {
			if !said {
				w.bad(err, inWS)
			}
			continue
		}
		if wasBad {
			w.clearBad(inWS, ws)
		}
		if changed && !off {
			w.mark(inWS, "config changed ("+changedNames(ws, workspaceConfigFiles, true)+")", marked,
				func(c *cfgSeen) bool { return c.ws == d })
		}
	}
	if off && gChanged {
		log.Printf("dund: config edits: no_config_reload is set in %s; no engine restarts", filepath.Join(w.home, "config.json"))
	}
}

// lookCount is how many looks were done (tests).
func (w *configWatch) lookCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.looks
}

// bad says a file that does not parse: in dund's log, and to each running
// session, whose mark (if any) is dropped: its engine keeps its config.
func (w *configWatch) bad(err error, sessions []*session) {
	log.Printf("dund: %v; sessions keep their config", err)
	msg := err.Error() + "; sessions keep their config"
	for _, ses := range sessions {
		if ses.host != nil || !ses.loaded() {
			continue
		}
		ses.actMu.Lock()
		ses.cfgWait, ses.cfgWhy, ses.cfgAsking = false, "", false
		ses.actMu.Unlock()
		ses.log.Append(proto.NewEvent(&proto.ConfigReload{Error: msg}))
	}
}

// clearBad ends what bad said, the file fixed: the sessions' state goes
// back to nothing waiting.
func (w *configWatch) clearBad(sessions []*session, ws string) {
	if ws == "" {
		log.Printf("dund: config parses again")
	} else {
		log.Printf("dund: config parses again (%s)", ws)
	}
	for _, ses := range sessions {
		if ses.host != nil || !ses.loaded() {
			continue
		}
		ses.log.Append(proto.NewEvent(&proto.ConfigReload{}))
	}
}

// mark marks each running session's engine to restart on the change: at
// once when it is idle, else when it next is (checkConfig). One whose
// engine started on the files as they are now (current, of what dund read
// of them just before its spawn: cfgSeen) is left alone: it started after
// the edit, so it read it. A config write followed at once by a restart
// (the TUI's /login: it saves the model, then restarts the engine on it)
// would else restart the engine twice, the second one debounce later, under
// whatever the person typed meanwhile. marked: the sessions marked in this
// look, each once.
func (w *configWatch) mark(sessions []*session, why string, marked map[*session]bool, current func(*cfgSeen) bool) {
	n := 0
	for _, ses := range sessions {
		if ses.host != nil || !ses.loaded() || marked[ses] {
			continue
		}
		ses.actMu.Lock()
		seen := ses.cfgSeen
		ses.actMu.Unlock()
		if seen != nil && current(seen) {
			continue
		}
		marked[ses] = true
		n++
		ses.configChanged(why)
	}
	if n > 0 {
		log.Printf("dund: %s: %d engine(s) restart when idle", why, n)
	}
}

// cfgSeen is the parse of the config files an engine starts on, read by
// dund just before it is spawned (the engine reads them after, so it has
// this or newer): global, the files in dund's home; ws, its workspace's.
// "" for a file set that did not parse.
type cfgSeen struct{ global, ws string }

// seen is the parse of the files an engine starting now in ws reads, or
// nil with no watch (every change then marks it).
func (w *configWatch) seen(ws string) *cfgSeen {
	if w == nil {
		return nil
	}
	g, _ := parseFiles(w.home, globalConfigFiles)
	d, _ := parseFiles(filepath.Clean(ws), workspaceConfigFiles)
	return &cfgSeen{global: g, ws: d}
}

// sessionsIn are the sessions working in ws.
func sessionsIn(sessions []*session, ws string) []*session {
	var out []*session
	for _, ses := range sessions {
		if filepath.Clean(ses.workspace) == ws {
			out = append(out, ses)
		}
	}
	return out
}

// changedNames names the files of names in dir that are there, for the
// reason line; full: with dir.
func changedNames(dir string, names []string, full bool) string {
	var out []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		if _, err := os.Stat(p); err == nil {
			if full {
				n = p
			}
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return names[0]
	}
	return strings.Join(out, ", ")
}

// reloadOff: config.json sets no_config_reload.
func reloadOff(home string) bool {
	var c struct {
		Off bool `json:"no_config_reload"`
	}
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if err != nil {
		return false
	}
	return json.Unmarshal(b, &c) == nil && c.Off
}

// parseFiles is the parse of dir's files names, as one string: each file's
// JSON re-encoded (maps encode with their keys sorted, so spacing and key
// order do not count), config.json's less its state keys
// (dunconfig.StateKeys) and its live keys (dunconfig.LiveKeys), a missing
// one as none. A file that does not parse
// is the error, naming it.
func parseFiles(dir string, names []string) (string, error) {
	var b bytes.Buffer
	for _, n := range names {
		p := filepath.Join(dir, n)
		raw, err := os.ReadFile(p)
		b.WriteString(n)
		b.WriteByte(0)
		if err != nil {
			if os.IsNotExist(err) {
				b.WriteString("-\n")
				continue
			}
			return "", fmt.Errorf("%s cannot be read: %w", p, err)
		}
		if len(bytes.TrimSpace(raw)) == 0 { // an editor's truncate before its write; also what dun reads as none
			b.WriteString("-\n")
			continue
		}
		// config.json's state keys (an older dun's, moved out on load)
		// are not settings: their move restarts nothing. Its live keys
		// apply in place: their edit restarts nothing.
		enc, err := dunconfig.RestartJSON(raw)
		if n != "config.json" {
			var v any
			if err = json.Unmarshal(raw, &v); err == nil {
				enc, _ = json.Marshal(v)
			}
		}
		if err != nil {
			return "", fmt.Errorf("%s does not parse: %v", p, err)
		}
		b.Write(enc)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// configChanged marks the engine to restart on a config change (why), and
// restarts it now when it is idle (tryConfig); else it is said to wait
// (sayWait).
func (s *session) configChanged(why string) {
	s.actMu.Lock()
	s.cfgWait, s.cfgWhy = true, why
	s.actMu.Unlock()
	if s.tryConfig(false) {
		return
	}
	s.sayWait(true)
}

// sayWait says the engine waits for its idle, Asking when a question to
// the person holds it (one the restart cannot carry: see configIdle); once
// a wait was said, only a change to that. Not after the restart began.
func (s *session) sayWait(first bool) {
	asking := s.holdingQuestion()
	s.actMu.Lock()
	defer s.actMu.Unlock()
	if !s.cfgWait || s.moving || (!first && asking == s.cfgAsking) {
		return
	}
	s.cfgAsking = asking
	s.log.Append(proto.NewEvent(&proto.ConfigReload{Waiting: true, Asking: asking}))
}

// holdingQuestion: a question is open that the restart would cut (not
// kept: configIdle). Reads the session's files: not under actMu.
func (s *session) holdingQuestion() bool {
	s.actMu.Lock()
	asking, ask := s.asking, s.ask
	s.actMu.Unlock()
	return asking && (ask == nil || !questionPending(s.workspace, s.id))
}

// configIdle: nothing in the engine is cut by a restart now. Carl
// 2026-12-18, of the restart's open asks: "open proposals and toolcalls
// should be reimported and the model should not continue, and continues
// when the virtual toolcall resume finishes". A question open in a
// replayable call (ask_user, dunctl ask, a file tool's file-access
// question: the engine keeps it in <session>.pending.json) is carried: the
// stop suspends it, the new engine asks it again with the same ask id and
// waits on it (an answer sent meanwhile is saved for it: enqueue), and
// the turn goes on only with its answer. A proposal is the gateway's and
// dund's record, not the engine's: a restart does not touch it. What
// cannot be carried waits for its answer: a mount question, or a question
// of an engine that keeps none (an older one). A turn running, jobs or
// sub-agents wait. Called with actMu held; pending is whether the engine
// keeps its question (questionPending, read outside the lock).
func (s *session) configIdle(pending bool) bool {
	if len(s.jobs) > 0 || len(s.agents) > 0 {
		return false
	}
	if s.asking {
		return s.ask != nil && pending
	}
	return !s.inTurn
}

// cfgDue: the engine is marked and may be idle for it (configIdle, a
// question taken as kept). An engine that is to move anyway (stale: an
// adopted one) is left to that move, which starts it on the config as it
// is now. Called with actMu held.
func (s *session) cfgDue() bool {
	return s.cfgWait && !s.moving && s.stale == "" && s.configIdle(true)
}

// checkConfig is the event reader's look, after each event as checkStale
// is: a marked engine that may be idle now is restarted (tryConfig), off
// the reader, which must not wait on mu or a file.
func (s *session) checkConfig() {
	s.actMu.Lock()
	due := s.cfgDue()
	s.actMu.Unlock()
	if due {
		go s.tryConfig(true)
	}
}

// tryConfig restarts a marked engine that runs and is idle (configIdle),
// and reports whether it did. One a question holds is said to wait on it
// when say (a wait said already: configChanged says the first).
func (s *session) tryConfig(say bool) bool {
	s.actMu.Lock()
	due, asking := s.cfgDue(), s.asking
	s.actMu.Unlock()
	if !due || !s.loaded() {
		return false
	}
	pending := asking && questionPending(s.workspace, s.id)
	s.actMu.Lock()
	now := s.cfgDue() && s.configIdle(pending)
	why := s.cfgWhy
	if now {
		s.moving, s.cfgWait, s.cfgWhy, s.cfgAsking = true, false, "", false
	}
	held := say && !now && asking && s.cfgWait
	s.actMu.Unlock()
	if now {
		go s.configRestart(why)
	}
	if held {
		s.sayWait(false)
	}
	return now
}

// configRestart restarts the engine on its conversation for a config
// change, as restart_engine does (moveEngine). One that nothing needs
// running is stopped instead, as an adopted engine's move is (checkStale):
// its next client or message starts it on the new config.
func (s *session) configRestart(why string) {
	if s.unneeded() {
		s.stopUnneeded(why)
		s.log.Append(proto.NewEvent(&proto.ConfigReload{}))
		return
	}
	if err := s.moveEngine(why); err != nil {
		return // moveEngine logged it; the next message starts it
	}
	s.log.Append(proto.NewEvent(&proto.ConfigReload{Restarted: true}))
}

// configStarted: a new engine started, so it reads the config as it is
// now: a mark waiting is met. Off attach (which holds mu).
func (s *session) configStarted() {
	s.actMu.Lock()
	was := s.cfgWait
	s.cfgWait, s.cfgWhy, s.cfgAsking = false, "", false
	s.actMu.Unlock()
	if was {
		s.log.Append(proto.NewEvent(&proto.ConfigReload{}))
	}
	s.svc.cfgWatch().noteWorkspace(s.workspace)
}

// cfgWatch is the config watch, or nil.
func (s *Service) cfgWatch() *configWatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfgw
}
