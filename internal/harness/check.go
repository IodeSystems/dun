package harness

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/plansvc"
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

// execRunner is an ExecBackend as the plan's check runner
// (plansvc.Runner): a done-when check runs where the session's commands do.
type execRunner struct{ b ExecBackend }

var _ plansvc.Runner = (*execRunner)(nil)

// Run runs command on the backend.
func (r execRunner) Run(ctx context.Context, command string) plansvc.ExecResult {
	res := r.b.Run(ctx, command, nil)
	return plansvc.ExecResult{Output: res.Output, Code: res.Code, Err: res.Err, Failed: res.Failed()}
}

// checkRunner runs a check: the session's backend, but never its
// persistent shell (the model may be using it): a one-off host command in
// the same dir and environment.
func (h *Harness) checkRunner() plansvc.Runner { return execRunner{h.checkBackend()} }
