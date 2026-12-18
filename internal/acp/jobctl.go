package acp

// A background job from the desk's Background section (docs/desk-sections.md
// "Background: viewable and terminable"; docs/acp.md "Background jobs"):
// its output so far, and Kill.
//
//	→ _dun/job/output {sessionId, jobId, owner?}
//	← {text, bytes, truncated, state, cmd}   the log's last jobOutputMax bytes
//	→ _dun/job/kill   {sessionId, jobId}
//	← {killed: true, message}   or an error: no such job, not running, a child's
//
// owner is the row's owner in _meta.dun.jobs: "main" (the default) or
// "child N". Kill is /jobs kill <n>: the engine's jobs control, which ends
// the job's process group (SIGTERM, SIGKILL after the grace; harness
// bgkill.go) and answers with what it did. A sub-agent's job is the
// sub-agent's: it is not killed from here. The log is read here, in the
// bridge, from the path the engine named (proto.JobInfo.Log): the bridge
// runs on the engine's host.
//
// Advertised in initialize's agentCapabilities._meta["dun/jobOutput"] and
// ["dun/jobKill"]; a client shows the output and Kill only when they are.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

const (
	methodJobKill   = "_dun/job/kill"
	methodJobOutput = "_dun/job/output"
)

// jobCaps is initialize's agentCapabilities._meta entries.
var jobCaps = sdk.Meta{
	"dun/jobKill":   json.RawMessage(`{"method":"` + methodJobKill + `"}`),
	"dun/jobOutput": json.RawMessage(`{"method":"` + methodJobOutput + `"}`),
}

// jobOutputMax is how much of a job's log _dun/job/output answers with:
// its end.
const jobOutputMax = 64 << 10

// jobKillWait bounds the wait for the engine's answer: its kill waits for
// the group to be gone, SIGKILL after a grace.
var jobKillWait = 30 * time.Second

type jobParams struct {
	SessionId sdk.SessionId `json:"sessionId"`
	JobId     int           `json:"jobId"`
	Owner     string        `json:"owner"`
}

func readJobParams(params json.RawMessage) (jobParams, error) {
	var p jobParams
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" || p.JobId <= 0 {
		return p, sdk.NewInvalidParams(map[string]any{"error": "sessionId and jobId are required"})
	}
	if p.Owner == "" {
		p.Owner = "main"
	}
	return p, nil
}

// jobOf is the job owner's job id, as the engine last listed it.
func (s *session) jobOf(owner string, id int) (proto.JobInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner == "main" {
		for _, j := range s.jobsOwn {
			if j.ID == id {
				return j, true
			}
		}
		return proto.JobInfo{}, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(owner, "child "))
	if err != nil || !strings.HasPrefix(owner, "child ") {
		return proto.JobInfo{}, false
	}
	for _, j := range s.jobsChildren {
		if j.Agent == n && j.ID == id {
			return j, true
		}
	}
	return proto.JobInfo{}, false
}

// jobOutput answers _dun/job/output.
func (a *Agent) jobOutput(_ context.Context, params json.RawMessage) (any, error) {
	p, err := readJobParams(params)
	if err != nil {
		return nil, err
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	j, ok := s.jobOf(p.Owner, p.JobId)
	if !ok {
		return nil, sdk.NewInvalidParams(map[string]any{"error": fmt.Sprintf("no job %d of %s", p.JobId, p.Owner)})
	}
	st, _ := jobState(j)
	out := map[string]any{"state": st, "cmd": j.Command, "bytes": j.Bytes, "text": "", "truncated": false}
	if j.Log == "" {
		return out, nil
	}
	text, size, cut, err := tailFile(j.Log, jobOutputMax)
	if err != nil {
		return out, nil // no log yet (still in its grace), or gone: no output
	}
	out["text"], out["bytes"], out["truncated"] = text, size, cut
	return out, nil
}

// tailFile is path's last n bytes, from a line's start when it is cut.
func tailFile(path string, n int64) (string, int64, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", 0, false, err
	}
	size := fi.Size()
	off := max(0, size-n)
	buf, err := io.ReadAll(io.NewSectionReader(f, off, size-off))
	if err != nil {
		return "", 0, false, err
	}
	cut := off > 0
	if cut {
		if i := strings.IndexByte(string(buf), '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	return string(buf), size, cut, nil
}

// jobKill answers _dun/job/kill.
func (a *Agent) jobKill(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := readJobParams(params)
	if err != nil {
		return nil, err
	}
	if p.Owner != "main" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "a sub-agent's job is ended in the sub-agent (/jobs kill there), not from its parent"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	j, ok := s.jobOf("main", p.JobId)
	if !ok {
		return nil, sdk.NewInvalidParams(map[string]any{"error": fmt.Sprintf("no background job #%d", p.JobId)})
	}
	if j.State != "running" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": fmt.Sprintf("job #%d is not running: it ended already", p.JobId)})
	}
	action := "kill " + strconv.Itoa(p.JobId)
	ans := make(chan proto.ControlEvent, 1)
	s.mu.Lock()
	if s.jobKills == nil {
		s.jobKills = map[string]chan proto.ControlEvent{}
	}
	if s.jobKills[action] != nil {
		s.mu.Unlock()
		return nil, sdk.NewInvalidParams(map[string]any{"error": "that job is being killed already"})
	}
	s.jobKills[action] = ans
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.jobKills, action)
		s.mu.Unlock()
	}()
	if err := s.send("", &proto.ControlCmd{ID: "jobs", Action: action}); err != nil {
		return nil, err
	}
	t := time.NewTimer(jobKillWait)
	defer t.Stop()
	select {
	case ev := <-ans:
		if strings.HasPrefix(ev.Message, "no background job") {
			return nil, sdk.NewInvalidParams(map[string]any{"error": ev.Message})
		}
		return map[string]any{"killed": true, "message": ev.Message}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, errors.New("dun did not answer the kill of the job")
	}
}

// jobKillReply takes the engine's jobs answer when a kill from here waits
// for it (Action: "kill N"); false leaves it to the slash command's reply.
func (s *session) jobKillReply(ev *proto.ControlEvent) bool {
	s.mu.Lock()
	ans := s.jobKills[ev.Action]
	s.mu.Unlock()
	if ans == nil {
		return false
	}
	select {
	case ans <- *ev:
	default:
	}
	return true
}
