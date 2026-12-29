package acpgw

// Restarting a dun session's engine from the desk (Carl 2026-12-17: a
// turn stuck on a lost question, and the only way out was ps and kill;
// docs/dun-acp.md "Restarting a session's engine").
//
//	→ _dunacp/session/restart_engine {sessionId}
//	← {restarted: true}   or an error: why not
//
// The gateway runs the host's `dun session <id> restart` with the agent's
// command and environment, as it runs `dun sessions` (dundsessions.go): it
// links none of dun's session code. dund stops the engine with the
// engine's own stop (an open question is suspended, and the new engine
// asks it again with the same ask id), kills one that does not stop after
// a bound, and starts it again on the same conversation. The session's
// `dun acp` stays attached to dund through it; the desk reloads the
// session when the answer comes.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	methodRestartEngine = "_dunacp/session/restart_engine"
	methodStopEngine    = "_dunacp/session/stop_engine"
)

// restartTimeout bounds the restart: dund's stop waits for the engine,
// then kills it.
var restartTimeout = 90 * time.Second

// restartEngine runs `dun session <id> <verb>` for session sid of a:
// verb "restart" (_dunacp/session/restart_engine, the mutation
// restartEngine) or "stop" (stop_engine, stopEngine). It takes a.mu
// itself. Its answer is {restarted: true} or {stopped: true}.
func (s *Server) restartEngine(a *Agent, sid, verb string) *opErr {
	done := map[string]string{"restart": "restarted", "stop": "stopped"}[verb]
	if !s.isDunAgent(a) {
		return &opErr{http.StatusBadRequest, a.Name + " is not dun: only a dun session's engine is " + done + " here"}
	}
	as := a.dundIDOf(sid)
	ctx, cancel := context.WithTimeout(context.Background(), restartTimeout)
	defer cancel()
	if _, err := a.runDun(ctx, "session", as, verb); err != nil {
		s.Logf("dun-acp: %s: %s of %s: %v", a.Name, verb, as, err)
		return &opErr{http.StatusBadGateway, err.Error()}
	}
	s.Logf("dun-acp: %s: %s the engine of %s", a.Name, done, as)
	return nil
}

// runDun runs a's command with args, in its environment, as `dun
// session …` and `dun sessions` are run: its stdout, or the last line of
// its stderr as the error.
func (a *Agent) runDun(ctx context.Context, args ...string) ([]byte, error) {
	a.mu.Lock()
	command := a.cfg.Command
	env := cleanEnv(os.Environ())
	for k, v := range a.cfg.Env {
		env = append(env, k+"="+v)
	}
	a.mu.Unlock()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env, cmd.Dir = env, "/"
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			err = errors.New(strings.TrimSpace(lastLine(strings.TrimSpace(string(ee.Stderr)))))
		}
	}
	return out, err
}
