package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// _dun/job/kill: advertised, sent to the engine as its jobs control
// "kill N" (the /jobs kill path, which ends the process group: harness
// TestKillJob_EndsTheProcessGroup), answered with the engine's words; a
// job that is not running, unknown, or a sub-agent's is refused here
// without asking the engine. /jobs typed in the editor still gets its own
// reply.
func TestJobKill(t *testing.T) {
	r := newRig(t)
	for _, k := range []string{"dun/jobKill", "dun/jobOutput"} {
		if _, ok := agentMeta()[k]; !ok {
			t.Fatalf("initialize does not offer %s", k)
		}
	}
	sid := r.newSession()
	now := time.Now().Unix()
	r.d.emit(&proto.Jobs{Jobs: []proto.JobInfo{
		{ID: 3, Command: "make e2e", State: "running", Started: now},
		{ID: 1, Command: "true", State: "ok", Started: now, Ended: now},
	}})
	r.d.emit(&proto.AgentJobs{Jobs: []proto.JobInfo{{ID: 1, Command: "sleep 99", State: "running", Started: now, Agent: 2}}})
	r.barrier()
	r.ed.take()

	type answer struct {
		raw json.RawMessage
		err error
	}
	kill := func(p map[string]any) <-chan answer {
		ch := make(chan answer, 1)
		go func() {
			raw, err := r.cc.CallExtension(context.Background(), methodJobKill, p)
			ch <- answer{raw, err}
		}()
		return ch
	}
	got := kill(map[string]any{"sessionId": sid, "jobId": 3})
	c := r.d.next()
	cmd, ok := c.Payload.(*proto.ControlCmd)
	if !ok || cmd.ID != "jobs" || cmd.Action != "kill 3" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.ControlEvent{ID: "jobs", Action: "kill 3", Message: "#3 killed by the user after 2m"})
	if res := <-got; res.err != nil || !strings.Contains(string(res.raw), `"killed":true`) || !strings.Contains(string(res.raw), "killed by the user") {
		t.Fatalf("answer %s %v", res.raw, res.err)
	}

	for what, p := range map[string]map[string]any{
		"ended":     {"sessionId": sid, "jobId": 1},
		"unknown":   {"sessionId": sid, "jobId": 9},
		"a child's": {"sessionId": sid, "jobId": 1, "owner": "child 2"},
		"no job":    {"sessionId": sid},
	} {
		if res := <-kill(p); res.err == nil {
			t.Errorf("%s: taken: %s", what, res.raw)
		}
	}

	// A /jobs reply nobody here waits for is the slash command's.
	r.d.emit(&proto.ControlEvent{ID: "jobs", Action: "", Message: "no background jobs are running"})
	r.barrier()
}

// _dun/job/output: the end of the job's log, read from the path the
// engine named, a child's too; cut at a line's start past the bound.
func TestJobOutput(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	dir := t.TempDir()
	log := filepath.Join(dir, "job-3.log")
	if err := os.WriteFile(log, []byte("building\nok 12 packages\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "child.log")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", jobOutputMax)+"\nthe end\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	r.d.emit(&proto.Jobs{Jobs: []proto.JobInfo{{ID: 3, Command: "make e2e", State: "running", Started: now, Log: log}}})
	r.d.emit(&proto.AgentJobs{Jobs: []proto.JobInfo{{ID: 1, Command: "yes", State: "running", Started: now, Agent: 2, Log: big}}})
	r.barrier()

	var out struct {
		Text      string `json:"text"`
		State     string `json:"state"`
		Cmd       string `json:"cmd"`
		Truncated bool   `json:"truncated"`
	}
	read := func(p map[string]any) error {
		raw, err := r.cc.CallExtension(context.Background(), methodJobOutput, p)
		if err != nil {
			return err
		}
		out.Text, out.Truncated = "", false
		return json.Unmarshal(raw, &out)
	}
	if err := read(map[string]any{"sessionId": sid, "jobId": 3}); err != nil || out.Text != "building\nok 12 packages\n" || out.State != "running" || out.Cmd != "make e2e" || out.Truncated {
		t.Fatalf("main's: %+v %v", out, err)
	}
	if err := read(map[string]any{"sessionId": sid, "jobId": 1, "owner": "child 2"}); err != nil || out.Text != "the end\n" || !out.Truncated {
		t.Fatalf("a child's, cut: %q %v %v", out.Text, out.Truncated, err)
	}
	if err := read(map[string]any{"sessionId": sid, "jobId": 1}); err == nil {
		t.Error("main has no job 1: answered")
	}
}
