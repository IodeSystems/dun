package acpgw

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// wakeTimeout bounds `dun dund wake`: it waits for the dund it starts to
// listen (dundcli's dundStartWait, 10 s, and a stopping one's 30 s).
const wakeTimeout = 90 * time.Second

// WakeDund runs `dun dund wake` with the host's dun (the agent a dund
// session opens with, as listDund runs `dun sessions`), once, at the
// gateway's start: dund starts at once when its last stop left work — a
// turn an upgrade, a reboot or an old gateway's restart cut, a question,
// sub-agents, engines to adopt — so the recorded `[automatic]` continue
// fires with no desk open (Carl 2026-12-18: "interrupted sessions need a
// poke to resume"). Nothing to do starts nothing. A dun too old to know
// `dund wake` is logged, and dund starts with the first session, as
// before. The answer's last line, "" with no dun agent.
//
// A gateway that requires dund (UseDund) starts dund itself whenever dun is
// installed and dund is not running (setup.go autoStart), a superset of
// this: here it only wakes the follower to look, now that detection has
// found the host's dun, and answers "".
func (s *Server) WakeDund(ctx context.Context) string {
	s.setup.mu.Lock()
	req := s.setup.require
	s.setup.mu.Unlock()
	if req {
		s.setup.kick()
		return ""
	}
	a := s.dunAgent(ctx)
	if a == nil {
		return ""
	}
	line, err := s.dunDund(ctx, a, "wake")
	if err != nil {
		line = err.Error()
	}
	s.Logf("dun-acp: %s: %s", a.Name, line)
	return line
}

// dunDund runs `dun dund <args>` with a's command and environment, bound
// by wakeTimeout: the answer's last line, or an error with the last line
// of what it said on stderr ("dun dund wake: …").
func (s *Server) dunDund(ctx context.Context, a *Agent, args ...string) (string, error) {
	a.mu.Lock()
	command := a.cfg.Command
	env := cleanEnv(os.Environ())
	for k, v := range a.cfg.Env {
		env = append(env, k+"="+v)
	}
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, wakeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, append([]string{"dund"}, args...)...)
	cmd.Env, cmd.Dir = env, "/"
	// Its dund's output goes to dund.log, not here: Output does not wait on it.
	out, err := cmd.Output()
	line := lastLine(strings.TrimSpace(string(out)))
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			err = errors.New(lastLine(strings.TrimSpace(string(ee.Stderr))))
		}
		return line, errors.New("dun dund " + args[0] + ": " + err.Error())
	}
	return line, nil
}
