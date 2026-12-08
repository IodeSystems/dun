package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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

// The readers of these two notices live beside them, so the wording and
// what parses it change together: a client draws a handoff as the job's
// receipt and a completion as the job's end (the TUI's renderers.go and
// shellnotice.go; mobile's tooltext.ts and notices.ts mirror them). The
// tests feed them leanHandoff's and leanCompletion's own output. Older
// wordings stay readable, for transcripts written before: "It is now
// background job #N", and before that "Started background job #N".

// handoffJobMark is the words before the job's number in leanHandoff.
const handoffJobMark = "(not failed): background job "

// HandedOffJob is the job a tool result handed its command to: the N of
// leanHandoff's "(not failed): background job N," or of an older
// "is now background job #N" or "Started background job #N". The current
// wording is looked for from the end: the command it quotes comes first.
func HandedOffJob(result string) (int, bool) {
	rest := ""
	if i := strings.LastIndex(result, handoffJobMark); i >= 0 {
		rest = result[i+len(handoffJobMark):]
	} else {
		for _, old := range []string{"is now background job #", "Started background job #"} {
			if i := strings.Index(result, old); i >= 0 {
				rest = result[i+len(old):]
				break
			}
		}
	}
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	n, err := strconv.Atoi(rest[:end])
	return n, err == nil && n > 0
}

// JobNotice is a finished job's notice, read (ParseJobNotice).
type JobNotice struct {
	Head    string // "background job 2 succeeded"
	Command string // as it ran, every line
	Took    string // "(3s)"
	Rest    string // what follows: where the output is, then its tail
}

// jobNoticeRe reads a job notice: its head up to the opening backtick of
// the command, and the command to the backtick followed by " (" (the
// duration). A "#" before the number is an older transcript's.
var jobNoticeRe = regexp.MustCompile("(?s)^(background job #?\\d+ [^`]*?— )`(.*?)`( \\(.*)$")

// ParseJobNotice reads leanCompletion's notice, or an older one
// ("background job #2 succeeded — `cmd` (3s)\nlog: …").
func ParseJobNotice(text string) (JobNotice, bool) {
	m := jobNoticeRe.FindStringSubmatch(text)
	if m == nil {
		return JobNotice{}, false
	}
	n := JobNotice{
		Head:    strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[1]), "—")),
		Command: m[2],
	}
	first, rest, _ := strings.Cut(strings.TrimPrefix(m[3], " "), "\n")
	n.Took = first
	// "(3s). Output: /tmp/…": the duration; the path goes with the rest.
	if i := strings.Index(first, ")"); strings.HasPrefix(first, "(") && i > 0 {
		n.Took = first[:i+1]
		if more := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(first[i+1:]), ".")); more != "" {
			rest = strings.TrimSuffix(more+"\n"+rest, "\n")
		}
	}
	n.Rest = rest
	return n, true
}
