package dund

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"runtime/pprof"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/vclock"
	"github.com/iodesystems/dun/proto"
)

// The liveness watchdog (docs/sessions-and-dund.md, "When dund stops
// answering"). On 2026-12-11 a dund stayed alive for hours with its socket
// answering nothing: every client hung, and the only way out was a person
// noticing and killing it, which also lost the goroutine stacks that would
// have said why. Now dund asks itself, the way a client asks: a dial of
// its socket's path and a hello. When no hello has been answered for
// WatchLimit, Wedged runs (serve: every goroutine's stack to the log, then
// a non-zero exit, so the service manager or the next dun starts a fresh
// dund; the engines on the link run on and are adopted).

// Defaults for Watchdog.
const (
	WatchEvery = 10 * time.Second
	WatchLimit = 60 * time.Second
)

// Watchdog probes dund's own socket every Every and calls Wedged once when
// a probe has gone unanswered (or kept failing) for Limit.
type Watchdog struct {
	Every, Limit time.Duration
	Clock        vclock.Clock
	// Probe asks dund once: nil when it answered. It may block; the
	// watchdog does not wait for it (a wedged dund never answers).
	Probe func() error
	// Wedged is told why, once. It runs on the clock's goroutine.
	Wedged func(why string)
	// probed is told each probe's result once it is recorded (tests).
	probed func(error)
}

// Start arms the watchdog; stop disarms it.
func (w *Watchdog) Start() (stop func()) {
	clk := vclock.Or(w.Clock)
	every, limit := w.Every, w.Limit
	if every <= 0 {
		every = WatchEvery
	}
	if limit <= 0 {
		limit = WatchLimit
	}
	var (
		mu       sync.Mutex
		stopped  bool
		inflight bool
		// failing is when the first probe since the last answer started:
		// zero while dund answers. Measured from a probe's start, not the
		// last answer, so a gap in the ticks themselves (a suspended
		// machine, a stopped process) is not taken for a hang.
		failing time.Time
		lastErr error
		lastOK  time.Time
		timer   vclock.Timer
	)
	var tick func()
	tick = func() {
		mu.Lock()
		if stopped {
			mu.Unlock()
			return
		}
		now := clk.Now()
		if !failing.IsZero() && now.Sub(failing) >= limit {
			stopped = true
			why := fmt.Sprintf("no answer from dund's own socket for %s", now.Sub(failing).Round(time.Second))
			if lastErr != nil {
				why += " (" + lastErr.Error() + ")"
			}
			if !lastOK.IsZero() {
				why += "; it last answered at " + lastOK.Format(time.RFC3339)
			}
			mu.Unlock()
			w.Wedged(why)
			return
		}
		if !inflight {
			inflight = true
			if failing.IsZero() {
				failing = now
			}
			go func() {
				err := w.Probe()
				mu.Lock()
				inflight = false
				if err == nil {
					failing, lastErr, lastOK = time.Time{}, nil, clk.Now()
				} else {
					lastErr = err
				}
				mu.Unlock()
				if w.probed != nil {
					w.probed(err)
				}
			}()
		}
		timer = clk.AfterFunc(every, tick)
		mu.Unlock()
	}
	mu.Lock()
	timer = clk.AfterFunc(every, tick)
	mu.Unlock()
	return func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
		timer.Stop()
	}
}

// SelfProbe is the watchdog's default probe: a client's hello on sock,
// answered within limit by this process (a hello another dund answers is
// not an answer from this one: its socket is not reachable any more).
func SelfProbe(sock string, limit time.Duration) func() error {
	return func() error {
		r, err := ProbeHello(sock, limit)
		if err != nil {
			return err
		}
		if r.PID != 0 && r.PID != os.Getpid() {
			return fmt.Errorf("another dund (pid %d) answers at %s", r.PID, sock)
		}
		return nil
	}
}

// ProbeHello dials sock and says hello, as a client does, within limit
// in all: the reply, or why there is none.
func ProbeHello(sock string, limit time.Duration) (*proto.HelloReply, error) {
	c, err := net.DialTimeout("unix", sock, limit)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(limit))
	if err := json.NewEncoder(c).Encode(proto.NewCommand("probe", &proto.Hello{})); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		var ev proto.Event
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Re != "probe" {
			continue
		}
		if r, ok := ev.Payload.(*proto.HelloReply); ok {
			return r, nil
		}
		if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
			return nil, errors.New(a.Error)
		}
		return nil, fmt.Errorf("hello answered with %s", ev.Type)
	}
	if err := sc.Err(); err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, fmt.Errorf("no hello reply within %s", limit)
		}
		return nil, err
	}
	return nil, errors.New("the connection closed before a hello reply")
}

// stuckLockDump is how long a session's summary may wait on its locks
// before dund writes every goroutine's stack to its log (dumpStacks).
var stuckLockDump = WatchLimit

var (
	dumpMu   sync.Mutex
	dumpLast time.Time
)

// dumpStacks writes every goroutine's stack to dund's log, saying why; at
// most once in ten minutes, so one stuck lock does not fill the log.
func dumpStacks(why string) {
	dumpMu.Lock()
	defer dumpMu.Unlock()
	if !dumpLast.IsZero() && time.Since(dumpLast) < 10*time.Minute {
		log.Printf("dund: %s (stacks were written at %s)", why, dumpLast.Format(time.RFC3339))
		return
	}
	dumpLast = time.Now()
	log.Printf("dund: %s — every goroutine's stack follows", why)
	_ = pprof.Lookup("goroutine").WriteTo(log.Writer(), 2)
	log.Printf("dund: end of stacks")
}
