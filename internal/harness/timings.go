package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/proto"
)

// The ledgers of a session's start and of each turn's work before its first
// model request (phaseclock.go; docs/decisions.md, "Startup: instant, and
// every phase timed"): kept beside the session as <id>.timings.jsonl, one
// line a ledger, for dun doctor and a reader after the fact.

// TimingsOut, when set (--timings, DUN_TIMINGS), gets each turn's phases
// as they end, as the start's are printed.
var TimingsOut io.Writer

// TimingsLine is one ledger in a session's timings file.
type TimingsLine struct {
	TS     time.Time     `json:"ts"`
	Scope  string        `json:"scope"`
	Turn   int           `json:"turn,omitempty"`
	Timing *proto.Timing `json:"timing"`
}

// TimingsPath is the timings file beside a session file.
func TimingsPath(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".timings.jsonl"
}

// timingsKeep bounds a session's timings file: the start and the latest
// turns are what anyone reads.
const timingsKeep = 200

// AppendTimings adds a ledger to the session's timings file. Best effort:
// a ledger that cannot be written is not worth a failed start.
func AppendTimings(sessionFile, scope string, t *proto.Timing) {
	appendTimings(sessionFile, TimingsLine{TS: time.Now(), Scope: scope, Timing: t})
}

func appendTimings(sessionFile string, l TimingsLine) {
	if sessionFile == "" || l.Timing == nil {
		return
	}
	b, err := json.Marshal(l)
	if err != nil {
		return
	}
	p := TimingsPath(sessionFile)
	if st, err := os.Stat(p); err == nil && st.Size() > timingsKeep*2048 {
		_ = os.Remove(p) // a long session's: start again rather than grow
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// ReadTimings is a timings file's ledgers, oldest first.
func ReadTimings(path string) []TimingsLine {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []TimingsLine
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var l TimingsLine
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.Timing != nil {
			out = append(out, l)
		}
	}
	return out
}

// LatestTimings is the newest session timings file under the sessions
// directory ("" when none).
func LatestTimings() string {
	files, _ := filepath.Glob(filepath.Join(SessionsDir(), "*", "*.timings.jsonl"))
	nodir, _ := filepath.Glob(filepath.Join(SessionsDir(), "*.timings.jsonl"))
	files = append(files, nodir...)
	best, bestT := "", time.Time{}
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(bestT) {
			best, bestT = f, st.ModTime()
		}
	}
	return best
}

// turnClock times a root turn's work from the person's message to its
// first model request: the turn's setup, the docs and memory recall, the
// prompt's build. The first request ends it (firstRequest); later rounds
// are not timed here (the request event has their speed).
type turnClock struct {
	clk  *PhaseClock
	turn int
	done atomic.Bool
}

// beginTurnClock starts the turn's ledger. A child's turns are not timed:
// their parent's tool call is.
func (h *Harness) beginTurnClock() {
	if h.isChild() {
		return
	}
	h.turnSeq++
	clk := NewPhaseClock(time.Now())
	if h.cfg.OnTurnPhase != nil {
		on := h.cfg.OnTurnPhase
		clk.OnPhase(func(n PhaseNote) {
			if !n.Bg {
				on(clk.Timing(), false)
			}
		})
	}
	if TimingsOut != nil {
		turn := h.turnSeq
		clk.OnPhase(func(n PhaseNote) {
			if n.Done {
				fmt.Fprintf(TimingsOut, "dun: timing turn %d +%ss %6dms  %s\n", turn, proto.Secs(n.StartMS), n.MS, n.Name)
			}
		})
	}
	h.turnTiming.Store(&turnClock{clk: clk, turn: h.turnSeq})
	clk.Begin("turn setup")
}

// turnPhase starts a phase of the turn's ledger; nothing once its first
// request went.
func (h *Harness) turnPhase(name string) {
	if tc := h.turnTiming.Load(); tc != nil && !tc.done.Load() {
		tc.clk.Begin(name)
	}
}

// turnSpan times a phase beside the turn's path (nil-safe end).
func (h *Harness) turnSpan(name string) func() {
	if tc := h.turnTiming.Load(); tc != nil && !tc.done.Load() {
		return tc.clk.Span(name)
	}
	return func() {}
}

// firstRequest ends the turn's ledger as its first model request goes:
// the log line, the session's timings file and the client's event.
func (h *Harness) firstRequest() {
	tc := h.turnTiming.Load()
	if tc == nil || tc.done.Swap(true) {
		return
	}
	tc.clk.End()
	t := tc.clk.Timing()
	log.Printf("dun: turn %d: first model request after %s", tc.turn, t.Summary())
	appendTimings(h.cfg.SessionFile, TimingsLine{TS: time.Now(), Scope: proto.PhasesTurn, Turn: tc.turn, Timing: t})
	if h.cfg.OnTurnPhase != nil {
		h.cfg.OnTurnPhase(t, true)
	}
}
