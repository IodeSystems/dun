package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Lean mode's jobs (docs/lean.md "Jobs"): a long command hands off as it
// does by default (exec.go, bgjob.go), and the notice gives its pid and
// /tmp/dun-jobs/<session>/N.out (stdout and stderr together, as the
// backends capture them) and N.in (a FIFO, its stdin, when the call set
// stdin:true). The model uses tail, kill and echo, or dunctl bash ls|kill|
// monitor (leanls.go); the job's end comes as a notice. No jobs tool.

// leanJobsDir is this harness's jobs dir, made.
func (h *Harness) leanJobsDir() string {
	dir := JobsDir(h.cfg.SessionFile)
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	return dir
}

// JobsDir is the jobs dir of the session logged to sessionFile:
// <temp>/dun-jobs/<session id>, "session" for an in-memory one. The
// session's read, grep and list open it with no question, and a
// sub-agent's open its ancestors' (sessionReadDirs).
func JobsDir(sessionFile string) string {
	id := strings.TrimSuffix(filepath.Base(sessionFile), ".jsonl")
	if sessionFile == "" || id == "" {
		id = "session"
	}
	return filepath.Join(os.TempDir(), "dun-jobs", id)
}

// leanOpenLogLocked is openLogLocked in lean mode: N.out in the jobs dir,
// and the stdin FIFO moved to N.in. Caller holds j.mu.
func (j *bgJob) leanOpenLogLocked() {
	dir := j.h.leanJobsDir()
	if dir == "" {
		return
	}
	p := filepath.Join(dir, fmt.Sprintf("%d.out", j.id))
	f, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	if len(j.early) > 0 {
		_, _ = f.Write(j.early)
		j.early = nil
	}
	j.log, j.logPath = f, p
	if j.stdinPath != "" {
		in := filepath.Join(dir, fmt.Sprintf("%d.in", j.id))
		_ = os.Remove(in)
		if os.Rename(j.stdinPath, in) == nil {
			j.stdinPath = in
		}
	}
}

// leanHandoff is the notice for a command that outlived its wait.
func (j *bgJob) leanHandoff(waited time.Duration) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	pid := "pid unknown (in a container)"
	if j.pgid > 0 {
		pid = fmt.Sprintf("pid %d (its process group: kill -- -%d)", j.pgid, j.pgid)
	}
	in := "its stdin is /dev/null"
	if j.stdinPath != "" {
		in = "stdin: echo … > " + j.stdinPath
	}
	return fmt.Sprintf("`%s` is still running after %s (not failed): background job %d, %s. Output: %s (tail it); %s. "+
		"Its end arrives as a notice: do other work or end your turn, do not sleep or poll. dunctl bash ls|kill|monitor %d manages it.",
		j.command, roundDur(waited), j.id, pid, j.logPath, in, j.id)
}

// leanCompletion is the notice for a finished job.
func (j *bgJob) leanCompletion() string {
	return fmt.Sprintf("background job %d %s — `%s` (%s). Output: %s\n%s",
		j.id, outcome(j.res), j.command, roundDur(j.ended.Sub(j.started)), j.logPath, tailOf(j.res.Output, bgTailBytes))
}
