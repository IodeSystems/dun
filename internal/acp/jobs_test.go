package acp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// jobsSent is the _meta.dun.jobs lists among us, in order: nil for an
// update with no such key.
func jobsSent(t *testing.T, us []sdk.SessionUpdate) [][]jobMeta {
	t.Helper()
	var out [][]jobMeta
	for _, u := range us {
		if u.SessionInfoUpdate == nil {
			continue
		}
		m, ok := u.SessionInfoUpdate.Meta.Value()
		if !ok || m["dun"] == nil {
			continue
		}
		var d struct {
			Jobs *[]jobMeta `json:"jobs"`
		}
		if err := json.Unmarshal(m["dun"], &d); err != nil {
			t.Fatal(err)
		}
		if d.Jobs != nil {
			out = append(out, *d.Jobs)
		}
	}
	return out
}

// The rows: the engine's states as the editor's, an exit code only with
// done or failed, the command on one line and clipped, the session's jobs
// as main and a child's as child N with its step, and an ended job only
// within the last 10 minutes.
func TestJobsList_Rows(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	at := func(ago time.Duration) int64 { return now.Add(-ago).Unix() }
	long := "make " + strings.Repeat("x", 300)
	own := []proto.JobInfo{
		{ID: 1, Command: "go test ./...\n  -count=1", State: "running", Started: at(time.Minute)},
		{ID: 2, Command: "true", State: "ok", Started: at(5 * time.Minute), Ended: at(4 * time.Minute)},
		{ID: 3, Command: "false", State: "failed", Code: 2, Started: at(3 * time.Minute), Ended: at(2 * time.Minute)},
		{ID: 4, Command: long, State: "killed", Code: -1, Started: at(2 * time.Minute), Ended: at(time.Minute)},
		{ID: 5, Command: "old", State: "ok", Started: at(30 * time.Minute), Ended: at(11 * time.Minute)},
		{ID: 6, Command: "nope", State: "error", Started: at(time.Minute), Ended: at(time.Minute)},
	}
	kids := []proto.JobInfo{
		{ID: 1, Command: "sleep 99", State: "running", Started: at(time.Minute), Agent: 4},
		{ID: 1, Command: "npm run build", State: "running", Started: at(time.Minute), Agent: 2, Step: "3.1"},
	}
	rows := jobsList(own, kids, now)
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.Owner+"#"+string(rune('0'+r.ID)))
	}
	if got := strings.Join(ids, " "); got != "main#1 main#2 main#3 main#4 main#6 child 2#1 child 4#1" {
		t.Fatalf("rows: %s", got)
	}
	r := rows[0]
	if r.Cmd != "go test ./... -count=1" || r.State != "running" || r.Exit != nil || r.Ended != "" ||
		r.Started != time.Unix(at(time.Minute), 0).UTC().Format(time.RFC3339) {
		t.Errorf("running: %+v", r)
	}
	if r := rows[1]; r.State != "done" || r.Exit == nil || *r.Exit != 0 || r.Ended == "" {
		t.Errorf("done: %+v", r)
	}
	if r := rows[2]; r.State != "failed" || r.Exit == nil || *r.Exit != 2 {
		t.Errorf("failed: %+v", r)
	}
	if r := rows[3]; r.State != "stopped" || r.Exit != nil || len([]rune(r.Cmd)) > jobCmdMax+1 || !strings.HasSuffix(r.Cmd, "…") {
		t.Errorf("stopped: %+v", r)
	}
	if r := rows[4]; r.State != "failed" || r.Exit != nil {
		t.Errorf("error: %+v", r)
	}
	if r := rows[5]; r.Owner != "child 2" || r.Step != "3.1" || r.Cmd != "npm run build" {
		t.Errorf("child: %+v", r)
	}
	if r := rows[6]; r.Step != "" {
		t.Errorf("a child with no step: %+v", r)
	}
	if b, _ := json.Marshal(rows[0]); strings.Contains(string(b), "exit") || strings.Contains(string(b), "ended") ||
		strings.Contains(string(b), "step") {
		t.Errorf("absent fields are left out: %s", b)
	}
}

// The jobs reach the editor as session_info_update _meta.dun.jobs, the
// whole list, when it changes: the session's jobs and its children's
// together; the same list again sends nothing; no jobs is an empty list.
func TestJobs_SentWhenTheListChanges(t *testing.T) {
	r := newRig(t)
	r.newSession()
	now := time.Now().Unix()
	r.d.emit(&proto.Jobs{Jobs: []proto.JobInfo{{ID: 1, Command: "make test", State: "running", Started: now}}})
	r.barrier()
	got := jobsSent(t, r.ed.take())
	if len(got) != 1 || len(got[0]) != 1 || got[0][0].Owner != "main" || got[0][0].Cmd != "make test" || got[0][0].State != "running" {
		t.Fatalf("the start: %+v", got)
	}

	// The same list (a job re-tuned: muted) changes nothing the editor shows.
	r.d.emit(&proto.Jobs{Jobs: []proto.JobInfo{{ID: 1, Command: "make test", State: "running", Started: now, Muted: true}}})
	r.barrier()
	if got := jobsSent(t, r.ed.take()); len(got) != 0 {
		t.Fatalf("an unchanged list was sent again: %+v", got)
	}

	r.d.emit(&proto.AgentJobs{Jobs: []proto.JobInfo{{ID: 1, Command: "go vet ./...", State: "running", Started: now, Agent: 2, Step: "4"}}})
	r.barrier()
	got = jobsSent(t, r.ed.take())
	if len(got) != 1 || len(got[0]) != 2 || got[0][1].Owner != "child 2" || got[0][1].Step != "4" || got[0][0].Owner != "main" {
		t.Fatalf("a child's job: %+v", got)
	}

	r.d.emit(&proto.Jobs{Jobs: []proto.JobInfo{{ID: 1, Command: "make test", State: "ok", Started: now, Ended: now}}})
	r.barrier()
	got = jobsSent(t, r.ed.take())
	if len(got) != 1 || got[0][0].State != "done" || got[0][0].Exit == nil || *got[0][0].Exit != 0 {
		t.Fatalf("the end: %+v", got)
	}

	// The engine stops: its jobs went with it.
	r.d.emit(&proto.EngineState{State: "stopped"})
	r.barrier()
	got = jobsSent(t, r.ed.take())
	if len(got) != 1 || got[0] == nil || len(got[0]) != 0 {
		t.Fatalf("no jobs is an empty list: %+v", got)
	}
}

// A session with no jobs sends no jobs update at all.
func TestJobs_NoneSendsNothing(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	r.d.emit(&proto.Jobs{Jobs: []proto.JobInfo{}})
	r.prompt(sid, "hi")
	r.d.next()
	r.barrier()
	if got := jobsSent(t, r.ed.take()); len(got) != 0 {
		t.Fatalf("an empty list with none sent before: %+v", got)
	}
}

// Jobs in the snapshot, before session/new's response, are held and sent
// with the first prompt: the editor drops updates for a session it does
// not know yet.
func TestJobs_HeldUntilTheFirstPrompt(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{&proto.Jobs{Jobs: []proto.JobInfo{{ID: 7, Command: "npm run dev", State: "running", Started: time.Now().Unix()}}}}
	sid := r.newSession()
	r.prompt(sid, "hi")
	r.d.next()
	r.barrier()
	got := jobsSent(t, r.ed.take())
	if len(got) != 1 || len(got[0]) != 1 || got[0][0].ID != 7 {
		t.Fatalf("the held jobs: %+v", got)
	}
}
