package harness

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/leanplan"
)

// checkTimeoutDefault is a done-when check's bound: DUN_CHECK_TIMEOUT (a Go
// duration or seconds), else ctl.DefaultCheckTimeout.
func checkTimeoutDefault() time.Duration {
	if v := strings.TrimSpace(os.Getenv("DUN_CHECK_TIMEOUT")); v != "" {
		if d, err := ctl.ParseWait(v); err == nil {
			return d
		}
	}
	return ctl.DefaultCheckTimeout
}

// checkTimeoutFor is plan close's --check-timeout over the default.
func checkTimeoutFor(s string) (time.Duration, error) {
	if strings.TrimSpace(s) == "" {
		return checkTimeoutDefault(), nil
	}
	d, err := ctl.ParseWait(s)
	if err != nil {
		return 0, fmt.Errorf("--check-timeout: %w", err)
	}
	return d, nil
}

// checkFlight is one step's done-when check in flight. Closers of the same
// step attach to it (one check runs, not one per retry); it is killed when
// the last of them goes.
type checkFlight struct {
	cmd    string
	start  time.Time
	cancel context.CancelFunc
	done   chan struct{}
	res    doneCheck
	refs   int // guarded by lean.mu
}

// leanFlightCheck runs n's check for a close under ctx (the request's: its
// end kills the check's process group), single-flight per step: a second
// close while the check runs waits on it and gets its result. The check
// stops when every waiter has gone. attached: the check was another close's.
func (h *Harness) leanFlightCheck(ctx context.Context, n *taskgraph.Node, timeout time.Duration) (doneCheck, bool) {
	id := n.ID
	attached := true
	h.lean.mu.Lock()
	f := h.lean.checks[id]
	if f == nil {
		cmd := leanplan.CheckCommand(n.DoneWhen)
		if cmd == "" {
			h.lean.mu.Unlock()
			return doneCheck{}, false
		}
		attached = false
		fctx, cancel := context.WithCancel(context.Background())
		f = &checkFlight{cmd: cmd, start: time.Now(), cancel: cancel, done: make(chan struct{})}
		if h.lean.checks == nil {
			h.lean.checks = map[string]*checkFlight{}
		}
		h.lean.checks[id] = f
		go func() {
			res := h.runDoneCheck(fctx, n, timeout)
			h.lean.mu.Lock()
			f.res = res
			delete(h.lean.checks, id)
			h.lean.mu.Unlock()
			cancel()
			close(f.done)
		}()
	}
	f.refs++
	h.lean.mu.Unlock()
	select {
	case <-f.done:
		return f.res, attached
	case <-ctx.Done():
		h.lean.mu.Lock()
		f.refs--
		last := f.refs == 0
		h.lean.mu.Unlock()
		if last {
			f.cancel()
			<-f.done // the process group is gone before the handler returns
		}
		return doneCheck{Command: f.cmd, Problem: "the client went away: check cancelled"}, attached
	}
}
