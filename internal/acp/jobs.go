package acp

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// The session's background jobs over ACP (docs/acp.md, "Background jobs").
// The engine says its own jobs (proto.Jobs) and its children's
// (proto.AgentJobs), each the whole list, when a job starts, ends or is
// re-tuned. The bridge keeps both and sends a session_info_update whose
// _meta.dun.jobs is the running jobs and those that ended in the last
// jobsRecent, when that list changed: no timer, so a job that ages out of
// the window leaves at the next change. An editor that does not know the
// key ignores it.

// jobsRecent is how long an ended job stays in the list.
const jobsRecent = 10 * time.Minute

// jobCmdMax clips a job's command line, in runes.
const jobCmdMax = 200

// jobMeta is one row of _meta.dun.jobs.
type jobMeta struct {
	ID      int    `json:"id"`
	Cmd     string `json:"cmd"`
	State   string `json:"state"` // running, done, failed, stopped
	Started string `json:"started"`
	Ended   string `json:"ended,omitempty"`
	Exit    *int   `json:"exit,omitempty"`
	Owner   string `json:"owner"` // "main" or "child N"
	Step    string `json:"step,omitempty"`
}

// jobState is the engine's job state (running, ok, failed, error, killed)
// as the editor reads it. An exit code only with done or failed: an error
// (the command did not run) and a stop have none worth showing.
func jobState(j proto.JobInfo) (string, *int) {
	code := j.Code
	switch j.State {
	case "running":
		return "running", nil
	case "ok":
		return "done", &code
	case "failed":
		return "failed", &code
	case "killed":
		return "stopped", nil
	}
	return "failed", nil
}

func rfc3339(unix int64) string {
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

// jobsList is the rows for the session's own jobs and its children's at
// now: the running ones and those that ended within jobsRecent, the
// session's first, then by child, each oldest first. Never nil.
func jobsList(own, children []proto.JobInfo, now time.Time) []jobMeta {
	out := []jobMeta{}
	add := func(j proto.JobInfo, owner string) {
		if j.State != "running" && (j.Ended == 0 || now.Sub(time.Unix(j.Ended, 0)) > jobsRecent) {
			return
		}
		st, exit := jobState(j)
		m := jobMeta{ID: j.ID, Cmd: textfmt.ClipRune(textfmt.OneLine(j.Command), jobCmdMax), State: st,
			Started: rfc3339(j.Started), Exit: exit, Owner: owner, Step: j.Step}
		if j.State != "running" {
			m.Ended = rfc3339(j.Ended)
		}
		out = append(out, m)
	}
	for _, j := range own {
		add(j, "main")
	}
	kids := append([]proto.JobInfo(nil), children...)
	sort.SliceStable(kids, func(a, b int) bool { return kids[a].Agent < kids[b].Agent })
	for _, j := range kids {
		add(j, fmt.Sprintf("child %d", j.Agent))
	}
	return out
}

// onJobs keeps the session's own jobs (own) or its children's, whichever
// is non-nil, and sends the list when it changed.
func (s *session) onJobs(own, children []proto.JobInfo) {
	s.mu.Lock()
	if own != nil {
		s.jobsOwn = own
	}
	if children != nil {
		s.jobsChildren = children
	}
	s.mu.Unlock()
	s.sendJobs()
}

// clearJobs: the engine is gone, and its jobs with it.
func (s *session) clearJobs() {
	s.onJobs([]proto.JobInfo{}, []proto.JobInfo{})
}

// sendJobs sends the list when it differs from the last one sent (an empty
// one only after a list with jobs was sent). Before
// session/new's response the editor drops the session's updates: the list
// is held and sent with the first prompt (Prompt calls sendJobs).
func (s *session) sendJobs() {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	s.mu.Lock()
	rows := jobsList(s.jobsOwn, s.jobsChildren, time.Now())
	live, sent := s.cfgLive, s.jobsSent
	s.mu.Unlock()
	b, err := json.Marshal(struct {
		Jobs []jobMeta `json:"jobs"`
	}{rows})
	// Nothing sent yet and no jobs: the editor's default is none already.
	if err != nil || !live || string(b) == sent || (sent == "" && len(rows) == 0) {
		return
	}
	s.mu.Lock()
	s.jobsSent = string(b)
	s.mu.Unlock()
	s.update(sdk.SessionUpdate{SessionInfoUpdate: &sdk.SessionSessionInfoUpdate{
		Meta: sdk.PatchSet(sdk.Meta{"dun": json.RawMessage(b)}),
	}})
}
