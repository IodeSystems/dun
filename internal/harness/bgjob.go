package harness

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/heartbeat"
	"github.com/iodesystems/dun/internal/procstat"
)

// Background jobs — what a long command looks like while it is still running.
//
// A background job used to be ONE event. `startBackground` called Run, which
// buffered everything, and nothing reached the model until the process exited:
// `sleep 10; echo hi; sleep 30` delivered "hi" at t≈40s. A job that died in its
// second second and a job still working looked identical for as long as it ran
// — the same shape as the foreground hang that motivated the exec deadline,
// except a deadline is exactly what a background job must not have.
//
// Two changes. Output streams to a FILE, and the path goes to the model, so a
// 50k-line build log is grep-able instead of spent on the context window. And
// the model can ask to hear about a job WHILE it runs — bounded, because
// streaming without a bound is worse than silence: an unfiltered `go build`
// would narrate itself into the context window one line at a time.

// bgTailBytes is how much of a log the completion notice and a monitor read
// carry inline. Enough to see the failure; the file has the rest.
const bgTailBytes = 4000

// bgMonitor is what a job is allowed to say while it runs. The zero value is
// the old behaviour — silent until it exits — which stays the DEFAULT: a job
// nobody asked about should not spend context.
//
// A progress report says THAT output was written and how much, never the
// output itself (USER 2026-11-06: "No output, just notifying the change,
// xbytes/lines written to combined stdioe"): the text is in the job's log,
// read with file_read. The throttle is bytes or time, whichever comes first.
type bgMonitor struct {
	// EveryBytes reports once this many unreported bytes are written; 0 = no
	// byte threshold.
	EveryBytes int
	// Match is the compiled regex for a pattern-match notice. When a
	// complete output line matches, the model gets a notice with the line
	// plus matchContextLines of context. Rate-capped independently of
	// the progress-report floor.
	Match *regexp.Regexp
	// Ignore is the compiled regex for lines that are noise: a complete
	// line it matches is not a match (Match is not tried on it) and not
	// activity: it does not move outAt (the quiet clock QuietIn, the stat
	// report's verdict and a child's stuck reading go by), is not counted
	// in a progress report's +bytes/+lines, is not the job's last line and
	// is not context in a match notice. The log keeps it, and the job's
	// totals count it. With Ignore set, a line's bytes count when its
	// newline arrives; a line not yet complete moves outAt only while it
	// does not match Ignore.
	Ignore *regexp.Regexp
	// EverySecs reports new output at most this often; 0 = no time threshold.
	// With neither set, nothing is reported until the job finishes.
	EverySecs int
	// Every is the interval for the periodic stat report: a sample of the
	// job's process group (procstat Usage.Line, Verdict, cumulative CPU
	// time, peak RSS) sent at every tick of this duration, even when no
	// new output has been written since the last report. 0 = off.
	// Unlike EverySecs it does not depend on new output and has no floor.
	Every time.Duration
	// Mute silences the job completely, INCLUDING its completion. For a job
	// whose answer stopped mattering — the model moved on, the check was
	// superseded — where the notification is pure noise.
	Mute bool
}

// bgJob is one background command: its log, its monitor settings, and whatever
// it has produced so far.
type bgJob struct {
	id      int
	command string
	logPath string
	started time.Time
	h       *Harness

	// hb is the "still running" reminder (internal/heartbeat). Debounced by anything
	// this job says, which is why every notification goes through j.notify.
	hb *heartbeat.Beat

	// promoteCh is closed when the job goes background; it is what donates the
	// shell (HostShell.RunPromotable). doneCh is closed when the command
	// returns, and is what the tool call waits on for its grace.
	promoteCh chan struct{}
	doneCh    chan struct{}

	// ctx is what the command runs under; cancel is how a kill ends it (the
	// backend turns cancellation into SIGTERM, then SIGKILL, for the whole
	// process group — see bgkill.go). Not the turn's context: an interrupt
	// must not kill a job.
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	mon     bgMonitor
	log     io.WriteCloser // dualLog: the bg dir and the isolation tmp (isotmp.go)
	early   []byte         // output held in memory while the job has no log file yet
	partial []byte         // bytes since the last newline: the last line is not complete yet
	written int64
	lines   int64 // newlines written in all
	// What the next progress report counts: bytes and lines since the last
	// one, and when that was. reportAt fires a due time-throttled report when
	// no more output arrives to trigger it.
	pendBytes, pendLines int64
	reportedAt           time.Time
	reportAt             *time.Timer
	done                 bool
	bg                   bool // promoted: has a number, a row in the pane, and a voice
	settled              bool // someone has claimed the result — inline or background
	res                  ExecResult
	ended                time.Time
	last                 string // the last non-empty complete line of output (/jobs shows it)

	// pgid is the process group the command runs in, once a host backend
	// reported it (notePGID); 0 unknown (docker). usage reads it.
	pgid int
	// pgidCh is closed, once, by the same notePGID sink: a test that needs
	// the group waits on it with an absolute cap, rather than polling info().
	pgidCh chan struct{}
	// outAt is when the command last printed anything; zero before it has.
	outAt time.Time

	// killedBy is who asked for the kill ("user", "model"), and killAfter how
	// long the job had run then. Set once, by kill.
	killedBy  string
	killAfter time.Duration

	// stdin is the write end of the job's stdin FIFO (exec stdin:true),
	// set by startJob before the command runs. nil for jobs without a
	// stdin pipe. Closed by finish so the command's read gets EOF.
	stdin io.WriteCloser
	// stdinPath is the FIFO's path, removed by finish.
	stdinPath string

	// escalations counts the heartbeats that woke the agent (capped at
	// maxHeartbeatEscalations, asidettl.go).
	escalations atomic.Int32
	// reportWakes is when each progress report that woke the agent was sent,
	// within the last hour; reportCapped is set when they reach
	// maxReportWakesPerHour, until the person's next message (reportGen is
	// Harness.personMsgs when it was last read). Under mu.
	reportWakes  []time.Time
	reportCapped bool
	reportGen    uint64

	// recentLines is a ring of the last matchContextLines*2+1 complete lines,
	// for context around a match. Under mu.
	recentLines []string
	// matchWakes is when each match notice woke the agent, within the last
	// hour; matchCapped is set when they reach maxMatchWakesPerHour, until
	// the person's next message (matchGen). Under mu.
	matchWakes  []time.Time
	matchCapped bool
	matchGen    uint64

	// inputWaitSent is set when the input-wait notice has gone out for the
	// CURRENT continuous block: a job that is blocked on stdin says so once,
	// and not again on every heartbeat while it stays blocked. It clears the
	// moment the block is over (the sample no longer shows a pipe_read), so a
	// job that blocks, unblocks, blocks again is told again. Under mu.
	inputWaitSent bool

	// peakRSS is the highest resident-set size seen across the stat samples
	// the periodic stat report takes. Under mu.
	peakRSS int64

	// box is its time box (box.go): at its end the session is told once.
	// Under mu.
	box jobBox
}

// bgEarlyMax bounds the in-memory buffer a not-yet-promoted job keeps. Its
// output is already being accumulated into the ExecResult the tool call will
// return, so this is a second copy; past the cap a promoted job's log simply
// begins at the promotion point.
const bgEarlyMax = 1 << 20

// Write is the tee end of ExecBackend.Run: the command's combined output
// arrives here as it is produced. Everything goes to the log; only complete,
// matching lines are candidates for a progress report, because half a line
// tells the model nothing and a regexp cannot judge one.
func (j *bgJob) Write(p []byte) (int, error) {
	j.mu.Lock()
	if j.log != nil {
		_, _ = j.log.Write(p)
	} else if len(j.early) < bgEarlyMax {
		j.early = append(j.early, p...)
	}
	now := time.Now()
	j.written += int64(len(p))
	nl := int64(bytes.Count(p, []byte{'\n'}))
	j.lines += nl
	ignore := j.mon.Ignore
	if ignore == nil {
		// Every byte is activity, counted as it arrives.
		j.outAt = now
		j.pendBytes += int64(len(p))
		j.pendLines += nl
	}

	j.partial = append(j.partial, p...)
	matchNote := ""
	if i := lastNewline(j.partial); i >= 0 {
		// Extract ALL complete lines from partial, not just the last:
		// a single Write can carry many lines.
		completed := j.partial[:i]
		j.partial = append([]byte(nil), j.partial[i+1:]...)
		for _, l := range strings.Split(string(completed), "\n") {
			if ignore != nil {
				if ignore.MatchString(l) {
					continue // noise: not a match, not activity
				}
				j.outAt = now
				j.pendBytes += int64(len(l)) + 1
				j.pendLines++
			}
			if l == "" {
				continue
			}
			j.last = l
			j.pushRecentLine(l)
			if matchNote == "" {
				matchNote = j.matchNoteLocked(l)
			}
		}
	}
	if ignore != nil && len(j.partial) > 0 && !ignore.Match(j.partial) {
		// A line still being written (a prompt, a progress bar) is a sign
		// of life unless what there is of it already reads as noise.
		j.outAt = now
	}
	note := j.reportLocked(false)
	j.armReportLocked()
	j.mu.Unlock()

	// Notify outside the lock: it takes the harness's queue lock and may call
	// out to a UI callback, and nothing good comes of holding a job's lock
	// across either.
	if note != "" {
		j.sendReport(note)
	}
	if matchNote != "" {
		j.sendMatch(matchNote)
	}
	return len(p), nil
}

// pushRecentLine adds l to the ring of recent complete lines, keeping at
// most matchContextLines+1 entries. Caller holds mu.
func (j *bgJob) pushRecentLine(l string) {
	j.recentLines = append(j.recentLines, l)
	if len(j.recentLines) > matchContextLines+1 {
		j.recentLines = j.recentLines[len(j.recentLines)-(matchContextLines+1):]
	}
}

// matchNoteLocked returns the pattern-match notice if line matches the
// monitor's regex and the match cap is not exhausted. Caller holds mu.
func (j *bgJob) matchNoteLocked(line string) string {
	if j.mon.Match == nil || j.mon.Mute || !j.bg {
		return ""
	}
	if !j.mon.Match.MatchString(line) {
		return ""
	}
	if !j.matchMayWakeLocked(time.Now()) {
		return ""
	}
	// Build the notice: up to matchContextLines preceding lines, then the
	// matching line.
	var ctx []string
	if len(j.recentLines) > 1 {
		ctx = j.recentLines[:len(j.recentLines)-1]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "background job #%d — `%s` — pattern match:", j.id, j.command)
	for _, c := range ctx {
		fmt.Fprintf(&b, "\n  %s", c)
	}
	fmt.Fprintf(&b, "\n  %s", line)
	return b.String()
}

// matchMayWake records a match notice that wakes the agent at now, or says it
// may not: the job reached maxMatchWakesPerHour, and no person message came
// since. Mirrors reportMayWake but with its own budget. Caller holds mu.
func (j *bgJob) matchMayWakeLocked(now time.Time) bool {
	if g := j.h.personMsgs.Load(); g != j.matchGen {
		j.matchGen, j.matchCapped, j.matchWakes = g, false, nil
	}
	if j.matchCapped {
		return false
	}
	keep := j.matchWakes[:0]
	for _, t := range j.matchWakes {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	j.matchWakes = keep
	if len(j.matchWakes) >= maxMatchWakesPerHour {
		j.matchCapped = true
		return false
	}
	j.matchWakes = append(j.matchWakes, now)
	return true
}

// sendMatch delivers a pattern-match notice. It always wakes the agent (the
// rate cap is enforced in matchMayWakeLocked before the notice is built).
func (j *bgJob) sendMatch(text string) {
	j.notify(text)
}

// stdinWait reports whether a group sample shows a process blocked reading
// stdin: sleeping (state S) in the kernel's pipe_read. A process reading fd 0
// from a pipe (a FIFO, a pipe, or the inherited stdin) parks in pipe_read; a
// process reading from a regular file does not, so this is the /proc signal
// the spec calls for. It reads ONLY the sample: the procstat package has
// already done the /proc work (state from /proc/<pid>/stat, wchan from
// /proc/<pid>/wchan), and keeping this a pure function of the sample is what
// makes it testable without a live process group.
func stdinWait(u procstat.Usage) bool {
	for _, p := range u.Procs {
		if p.State == "S" && strings.Contains(p.WChan, "pipe_read") {
			return true
		}
	}
	return false
}

// inputWaitNoticeLocked returns the notice for a job blocked reading stdin,
// or "" when none is due. Due: the job is promoted (a provisional job's
// answer is the tool call's own return value), not muted, and not already
// told for THIS continuous block (inputWaitSent). It does NOT clear the flag
// here; checkInputWait owns that, because only it knows whether the block has
// ended and the flag should reset. Caller holds mu.
func (j *bgJob) inputWaitNoticeLocked() string {
	if !j.bg || j.mon.Mute || j.inputWaitSent {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "background job #%d — `%s` — is blocked reading its stdin (a process in its group is sleeping in pipe_read).",
		j.id, j.command)
	if j.stdinPath != "" {
		// FIFO job: name the input file and how to feed it.
		fmt.Fprintf(&b, " Its stdin is %s; feed it with jobs({job: %d, input: \"…\"]), or pipe input in. "+
			"It will unblock as soon as it reads a line.", j.stdinPath, j.id)
	} else {
		// No FIFO: it is reading fd 0 with nothing behind it (typically
		// /dev/null), so no notice is the right default — it is not going to
		// get input. Advise the model how to restart it so it can.
		fmt.Fprintf(&b, " It was not started with a stdin pipe (exec stdin:true); it cannot be fed. "+
			"To give it input, restart it with exec stdin:true, or pipe input in (e.g. `yes | %s`).", j.command)
	}
	return b.String()
}

// inputWaitFromSample looks at ONE process-group sample and, if a process in
// it is blocked reading stdin, sends the input-wait notice. It is called from
// the heartbeat ONCE PER SAMPLE, on the same sample the usage line is built
// from — a stdin-blocked job prints nothing, so no output ever reaches Write,
// and only a periodic /proc sample sees the block. Taking the sample as an
// argument (rather than sampling again here) keeps the heartbeat to a single
// Sample per tick.
//
// The flag reset is the important part: inputWaitSent is cleared whenever the
// sample no longer shows a pipe_read, so the notice fires once per CONTINUOUS
// block, and a block → unblock → re-block cycle is reported again.
func (j *bgJob) inputWaitFromSample(u procstat.Usage) {
	if !stdinWait(u) {
		// The block is over: clear the flag so a later re-block is reported.
		j.mu.Lock()
		j.inputWaitSent = false
		j.mu.Unlock()
		return
	}
	j.mu.Lock()
	note := j.inputWaitNoticeLocked()
	if note != "" {
		j.inputWaitSent = true
	}
	j.mu.Unlock()
	// notify OUTSIDE the lock, as Write does: it takes the harness's queue
	// lock and may call the UI callback, and nothing good comes of holding a
	// job's lock across either. This is news the model should act on (feed
	// the job), and it resets the heartbeat's debounce so the block is not
	// reported twice in back-to-back samples.
	if note != "" {
		j.notify(note)
	}
}

// notify is every word this job says to the model, and the ONE place the
// heartbeat's debounce is reset. Hooking it here rather than at each event
// means a new kind of report cannot forget to count as a sign of life — and the
// reminder itself deliberately does NOT go through here, or it would reset the
// silence it is reporting on.
func (j *bgJob) notify(text string) {
	if j.hb != nil {
		j.hb.Spoke()
	}
	j.h.notifyAndWake(text)
}

// reportLocked returns the progress note to send, if one is due, and resets
// what it counts. Due: EveryBytes unreported bytes, or EverySecs since the
// last report with something new. The note says how much was written and
// where, not what: the text is the log's.
func (j *bgJob) reportLocked(timeUp bool) string {
	if j.mon.Mute || j.pendBytes == 0 || !j.bg {
		return ""
	}
	since := time.Since(j.reportedAt)
	byBytes := j.mon.EveryBytes > 0 && j.pendBytes >= int64(j.mon.EveryBytes)
	byTime := j.mon.EverySecs > 0 && (timeUp || since >= time.Duration(j.mon.EverySecs)*time.Second)
	if !byBytes && !byTime {
		return ""
	}
	note := fmt.Sprintf("background job #%d — `%s` (still running, %s): +%s, +%s written to its "+
		"combined stdout/stderr since the last report (%s, %s in all).\n%s",
		j.id, j.command, roundDur(time.Since(j.started)), procstat.Bytes(float64(j.pendBytes)), linesOf(j.pendLines),
		procstat.Bytes(float64(j.written)), linesOf(j.lines), j.logLine())
	j.pendBytes, j.pendLines, j.reportedAt = 0, 0, time.Now()
	if j.reportAt != nil {
		j.reportAt.Stop()
		j.reportAt = nil
	}
	return note
}

func linesOf(n int64) string {
	if n == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", n)
}

// armReportLocked schedules the time-throttled report for output that arrived
// before EverySecs was up: without it, a burst followed by silence would wait
// for more output (or the end) to be reported.
func (j *bgJob) armReportLocked() {
	if j.mon.EverySecs <= 0 || j.mon.Mute || j.pendBytes == 0 || j.reportAt != nil || j.done || !j.bg {
		return
	}
	wait := time.Duration(j.mon.EverySecs)*time.Second - time.Since(j.reportedAt)
	j.reportAt = time.AfterFunc(max(wait, 0), func() {
		j.mu.Lock()
		j.reportAt = nil
		note := ""
		if !j.done {
			note = j.reportLocked(true)
		}
		j.mu.Unlock()
		if note != "" {
			j.sendReport(note)
		}
	})
}

// minReportSecs is the floor of every_secs (USER 2026-11-18): each
// time-based report is a wake, so every_secs:5 on an hour-long build was 720
// model calls to hear "+2 KB written".
const minReportSecs = 60

// maxReportWakesPerHour is how many progress reports of one job may wake
// the agent in an hour. Past it they are asides until the person's next
// message: the agent still reads them in the next turn that runs anyway.
const maxReportWakesPerHour = 12

// maxMatchWakesPerHour is the independent cap on pattern-match notices.
// A match is signal (the line the person asked to be told about), not
// progress reporting, so it gets its own budget: 30 per hour.
const maxMatchWakesPerHour = 30

// matchContextLines is how many lines of surrounding context a match notice
// carries on each side of the matching line.
const matchContextLines = 2

// sendReport delivers a progress report: a notify that wakes the agent while
// the job is under its hourly cap, an aside past it. Either way it is the job
// speaking, so the heartbeat's debounce is reset.
func (j *bgJob) sendReport(note string) {
	if j.reportMayWake(time.Now()) {
		j.notify(note)
		return
	}
	if j.hb != nil {
		j.hb.Spoke()
	}
	j.h.notifyQuietly(note + fmt.Sprintf("\n(This job sent %d progress reports in the last hour; until the person "+
		"writes, its reports no longer wake you. Its finish still does.)", maxReportWakesPerHour))
}

// reportMayWake records a report that wakes the agent at now, or says it
// may not: the job reached maxReportWakesPerHour, and no person message came
// since.
func (j *bgJob) reportMayWake(now time.Time) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if g := j.h.personMsgs.Load(); g != j.reportGen {
		j.reportGen, j.reportCapped, j.reportWakes = g, false, nil
	}
	if j.reportCapped {
		return false
	}
	keep := j.reportWakes[:0]
	for _, t := range j.reportWakes {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	j.reportWakes = keep
	if len(j.reportWakes) >= maxReportWakesPerHour {
		j.reportCapped = true
		return false
	}
	j.reportWakes = append(j.reportWakes, now)
	return true
}

// finish records the outcome and releases whoever is waiting on it. If the job
// was already promoted it also announces itself, because a background job's
// completion is news; a provisional job's is not — the tool call that started
// it is still holding the line and gets the result as its own return value.
func (j *bgJob) finish(res ExecResult) {
	j.mu.Lock()
	// A kill is the verdict unless the command beat it with a clean exit.
	if j.killedBy != "" && res.Failed() {
		res.Killed = fmt.Sprintf("killed by the %s after %s", j.killedBy, roundDur(j.killAfter))
	}
	j.done, j.res, j.ended = true, res, time.Now()
	j.stopBoxLocked()
	if j.reportAt != nil {
		j.reportAt.Stop() // the completion notice says the rest
		j.reportAt = nil
	}
	if j.log != nil {
		if res.Killed != "" {
			_, _ = fmt.Fprintf(j.log, "\n[dun: %s; it and everything it started were stopped]\n", res.Killed)
		}
		_ = j.log.Close()
		j.log = nil
	}
	if j.stdin != nil {
		_ = j.stdin.Close() // the command's read gets EOF
		j.stdin = nil
	}
	if j.stdinPath != "" {
		_ = os.Remove(j.stdinPath)
		j.stdinPath = ""
	}
	bg := j.bg
	j.mu.Unlock()

	if j.cancel != nil {
		j.cancel() // releases the context; the command is already gone
	}
	j.h.bgMu.Lock()
	delete(j.h.bgLive, j)
	j.h.bgMu.Unlock()
	// doneCh closes LAST: whoever it wakes (a kill waiting on the job) may look
	// for the completion notice at once. Closed before the notice was queued,
	// the kill's caller sometimes found none under load.
	defer close(j.doneCh)
	if !bg {
		return
	}
	j.h.ragRoot().ledgerJobEnd(j.h, j.id, j.command, res, j.ended.Sub(j.started)) // the turn ledger (ledger.go)
	j.h.bgMu.Lock()
	j.h.bgRun--
	j.h.bgMu.Unlock()
	// Pushed even for a MUTED job: `mute` silences the model, not the human,
	// and a row stuck on "running" forever is the bug the pane exists to stop.
	j.h.jobsChanged()
	if note := j.completionNote(); note != "" {
		if j.hb != nil {
			j.hb.Spoke()
		}
		j.h.notifyEnded(note)
	}
}

// completionNote is the sentence a finished background job says, or "" for a
// muted one. Split out of finish so the wording is testable without running a
// command.
func (j *bgJob) completionNote() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.mon.Mute {
		return ""
	}
	return j.completion()
}

// settle decides ONCE who reports this command: the tool call that started it,
// or the background machinery. It returns the result and true when the answer
// is already in hand; otherwise it promotes the job and returns false.
//
// The decision is made under j.mu against j.done, so it cannot race finish: a
// command that completed a microsecond before the grace expired is reported
// inline, and one that completes a microsecond after is reported by the job it
// has by then become. Exactly one of the two speaks.
func (j *bgJob) settle() (ExecResult, bool) {
	j.mu.Lock()
	if j.settled {
		// Already decided. A job can be promoted before it runs (newJobStarted,
		// or a slow command promoted on the fly), so a later read of the same
		// job must not promote a second time.
		res, bg := j.res, j.bg
		j.mu.Unlock()
		return res, !bg
	}
	if j.done {
		res := j.res
		j.settled = true
		j.mu.Unlock()
		return res, true
	}
	j.settled, j.bg = true, true
	j.h.bgMu.Lock()
	j.h.bgSeq++
	j.id = j.h.bgSeq
	j.h.bgRun++
	if j.h.bgJobs == nil {
		j.h.bgJobs = map[int]*bgJob{}
	}
	j.h.bgJobs[j.id] = j
	j.h.bgMu.Unlock()
	// Inside the lock, so the number and the log exist before finish can read
	// j.bg and start talking about them.
	j.openLogLocked()
	j.mu.Unlock()

	// Donate the shell. From here the command runs on its own and the next
	// exec gets a fresh shell instead of queueing behind this one.
	close(j.promoteCh)
	j.h.jobsChanged()
	go j.heartbeat()
	go j.statReport()
	j.armBox(j.h.boxDefault()) // its time box (box.go)
	return ExecResult{}, false
}

// openLogLocked gives a newly promoted job its log file and flushes into it
// everything the job has already produced. A provisional job writes to memory
// instead: a file per `ls` would bury the session directory in thousands of
// them, and nothing would ever read one.
//
// Caller must hold j.mu.
func (j *bgJob) openLogLocked() {
	j.openJobLogLocked() // N.out and N.in in the jobs dir (jobsctl.go)
}

// handoffNotice is what the model reads when a command outlives its grace.
//
// It has two jobs, and the wording is doing both deliberately. Say the command
// is not dead — the reflex on seeing anything other than output is to run it
// again, which is how one slow build becomes three. And name the ONE place its
// answer will come from, so the model stops thinking about it until then.
//
// "Ending your turn is safe" is said outright: a Terminal-Bench model told only
// "do other work or end your turn" ran `sleep 280` three times beside its job
// and killed it at 33 min. Every driver — including a sub-agent's work loop —
// waits for a running job and wakes the model with its completion (cmd/dun
// engine.go runLoop and drainStep, human.go; subAgent.work). The progress
// line names the one blind spot: a monitor counts only stdout/stderr, and
// that run sent its output to files.
func (j *bgJob) handoffNotice(waited time.Duration) string {
	return j.handoff(waited) // jobsctl.go
}

// logLine cites the job's log by path, in the session's isolation tmp: the
// same file on the host and under --docker (isotmp.go), read with file_read.
// It was a ref read with read_saved while the path named a host file the
// container could not open.
func (j *bgJob) logLine() string {
	if j.logPath == "" {
		return "(no log file)"
	}
	return "Output: " + j.logPath + " (tail it)."
}

// status is the one-line answer to "what is job N doing?".
func (j *bgJob) status() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.done {
		return fmt.Sprintf("#%d %s in %s — `%s`", j.id, outcome(j.res), roundDur(j.ended.Sub(j.started)), j.command)
	}
	return fmt.Sprintf("#%d RUNNING for %s (%d bytes out) — `%s`",
		j.id, roundDur(time.Since(j.started)), j.written, j.command)
}

func outcome(r ExecResult) string {
	switch {
	case r.Killed != "":
		return "was " + r.Killed + " (it did not fail on its own)"
	case r.Err != "":
		return "FAILED to run (" + r.Err + ")"
	case r.Code != 0:
		return fmt.Sprintf("FAILED (exit %d)", r.Code)
	}
	return "succeeded"
}

// tailOf keeps the END of a log: a failure is at the bottom, and the top of a
// build is the part nobody needs.
func tailOf(s string, max int) string {
	s = strings.TrimRight(s, "\n")
	if len(s) <= max {
		if s == "" {
			return "(no output)"
		}
		return s
	}
	cut := s[len(s)-max:]
	if i := strings.IndexByte(cut, '\n'); i >= 0 {
		cut = cut[i+1:]
	}
	return "…(truncated — see the log file)\n" + cut
}

func lastNewline(b []byte) int {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] == '\n' {
			return i
		}
	}
	return -1
}

func roundDur(d time.Duration) time.Duration { return d.Round(time.Second) }

// notifyAndWake is Notify plus the driver poke, which every background report
// needs and nothing else does.
func (h *Harness) notifyAndWake(text string) {
	h.Notify(text)
	select {
	case h.wake <- struct{}{}:
	default: // wake is buffered; a full buffer just means a turn is already due
	}
}

// notifyEnded is notifyAndWake for an END of background work: a job's
// completion or a sub-agent's report. It also releases an exec waiting out its
// grace (workEnded), so the model reads the news now, inside that exec's
// result, instead of after the wait.
//
// Queued BEFORE the release: the released exec's result lifts the queue
// (liftQueued), and that is the only delivery. The note is drained there, so
// flushQueued never publishes it a second time; the leftover wake runs a
// Continue with nothing pending, which is a no-op.
func (h *Harness) notifyEnded(text string) { h.notifyEndedOf(0, text) }

// notifyChildEnded is notifyEnded for sub-agent num's report: it counts
// toward the turn's agents.notice_chars (foldChildNotices).
func (h *Harness) notifyChildEnded(num int, text string) { h.notifyEndedOf(num, text) }

func (h *Harness) notifyEndedOf(child int, text string) {
	if child != 0 {
		if sa := h.agentByID(child); sa != nil {
			sa.mu.Lock()
			conv := sa.conv
			sa.mu.Unlock()
			if conv != "" && conv != h.ConversationID() {
				// The conversation that spawned this child was cleared:
				// its report goes to that conversation, not to the
				// successor now in the session (clearwork.go). The
				// human still sees it end; no turn wakes for it here.
				if cb := h.store.notifyCallback(); cb != nil {
					cb(text)
				}
				h.holdChildReport(conv, child, text)
				return
			}
		}
	}
	quiet := h.stopQuiet.Load() > 0 // Stop all's own ends start no turn (stopall.go)
	kind := queuedNotification
	if quiet {
		kind = queuedAside
	}
	q := queued{kind: kind, text: text, child: child}
	if child != 0 {
		if sa := h.agentByID(child); sa != nil {
			sa.mu.Lock()
			q.conv = sa.conv
			sa.mu.Unlock()
		}
	}
	h.noteMu.Lock()
	h.queue = append(h.queue, q)
	h.noteMu.Unlock()
	if cb := h.store.notifyCallback(); cb != nil {
		cb(text)
	}
	h.noteMu.Lock()
	if h.endWaitCh != nil {
		close(h.endWaitCh)
		h.endWaitCh = nil
	}
	h.noteMu.Unlock()
	if quiet {
		return
	}
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// workEnded is ready once a background job or a sub-agent's run ends after
// the call. An exec adds it to its wait, as it adds userWaiting.
//
// Only an end counts. A progress report or a quiet reminder is not a reason to
// stop a command the model chose to wait for; a finish is, because the model
// may be waiting for exactly that (a Terminal-Bench model ran `sleep 280`
// beside its job). A muted job says nothing and so releases nothing. The
// exec's own command does not count: it is provisional while it is waited on,
// and a provisional job's finish is the exec's own result.
//
// Unlike userWaiting it is not ready for a notice queued BEFORE the call: that
// notice rides this exec's result anyway, and releasing at once would turn
// every quick command after a finish into a job.
func (h *Harness) workEnded() <-chan struct{} {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	if h.endWaitCh == nil {
		h.endWaitCh = make(chan struct{})
	}
	return h.endWaitCh
}

// notifyQuietly is what a REMINDER gets: the human sees it immediately, the
// model reads it whenever it next runs a turn anyway, and it never buys a turn
// of its own. (notifyQuietlyWith can: a heartbeat with EscalateAfter wakes the
// agent if no turn carried it in time, a bounded number of times.)
//
// The distinction matters because a heartbeat is not news. It reports the
// ABSENCE of news — "still running, still quiet" — and routing it through
// notifyAndWake made that absence cost a full turn: the wake ran continueTurn,
// which called the model, which (until this change) also bought a suggestion
// call. A session with one long job and nobody typing therefore billed two
// requests per heartbeat, on a schedule that starts at one minute, for saying
// that nothing had happened.
//
// Aside is the existing primitive for exactly this — see Harness.Aside: it can
// never CAUSE a turn, and it waits indefinitely if none comes, which is the
// correct fate for a reminder nobody needed. The onNotify ping is kept so the
// human still sees the line the moment it fires.
func (h *Harness) notifyQuietly(text string) { h.notifyQuietlyWith(text, AsideOpts{}) }

// notifyQuietlyWith is notifyQuietly with an aside's delivery rule
// (asidettl.go): a heartbeat is keyed, so the newer one replaces the older,
// and may escalate, so an agent asleep on a silent job is woken to decide
// (heartbeatOpts: off at 0, at most maxHeartbeatEscalations per job or child).
func (h *Harness) notifyQuietlyWith(text string, o AsideOpts) {
	h.AsideWith(text, o)
	if cb := h.store.notifyCallback(); cb != nil {
		cb(text)
	}
}

// bgLogDir is where job logs live: beside the session file when there is one,
// so a resumed session's logs are still findable, else a temp dir.
func (h *Harness) bgLogDir() string {
	dir := filepath.Join(os.TempDir(), "dun-bg")
	if h.cfg.SessionFile != "" {
		dir = filepath.Join(filepath.Dir(h.cfg.SessionFile), "bg")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	return dir
}

// startJob launches command and returns immediately. The job starts
// PROVISIONAL: no number, no log file, no row in the pane, no voice — because
// most commands finish in seconds and none of that would ever be read. If it is
// still running when the caller's grace runs out, settle promotes it into a
// real background job; if it finishes first it stays invisible and its output
// is returned inline as an ordinary tool result.
//
// One machine for both, on purpose. There is no separate foreground runner that
// can block forever: what used to hold a session silent for ten minutes is now
// just a job nobody promoted yet.
func (h *Harness) startJob(backend ExecBackend, command string) *bgJob {
	return h.startJobStdin(backend, command, "")
}

// startJobStdin is startJob with a stdin FIFO: when stdinPath is non-empty,
// the FIFO is opened for writing and stored on the job so jobs(job:N,
// input:"…") can feed it. The shell's script already points the command's
// stdin at it (SetStdinPath was called before this).
func (h *Harness) startJobStdin(backend ExecBackend, command, stdinPath string) *bgJob {
	j := h.newJob(command)
	if stdinPath != "" {
		// O_RDWR so the open does not block waiting for a reader: the
		// shell's < redirect is the reader, and it starts after this returns.
		if f, err := os.OpenFile(stdinPath, os.O_RDWR, 0); err == nil {
			j.stdin = f
			j.stdinPath = stdinPath
		}
	}
	j.run(backend)
	return j
}

// newJobStarted is the test seam for a job that is promoted BEFORE it runs —
// the direct equivalent of what a slow command becomes on the fly.
func (h *Harness) newJobStarted(backend ExecBackend, command string) *bgJob {
	j := h.newJob(command)
	j.settle() // nothing is running yet, so this always promotes
	j.run(backend)
	return j
}

// newJob builds a provisional job. It is not running until run is called.
func (h *Harness) newJob(command string) *bgJob {
	ctx, cancel := context.WithCancel(context.Background())
	j := &bgJob{
		command: command, started: time.Now(), h: h, hb: heartbeat.New(h.jobHeartbeat()),
		promoteCh: make(chan struct{}), doneCh: make(chan struct{}),
		pgidCh: make(chan struct{}),
		cancel: cancel,
	}
	j.ctx = withPGIDSink(ctx, func(pgid int) {
		j.mu.Lock()
		j.pgid = pgid
		select {
		case <-j.pgidCh:
		default:
			close(j.pgidCh)
		}
		j.mu.Unlock()
	})
	h.bgMu.Lock()
	if h.bgLive == nil {
		h.bgLive = map[*bgJob]struct{}{}
	}
	h.bgLive[j] = struct{}{}
	h.bgMu.Unlock()
	return j
}

// run starts the command. No time limit here, ever: the grace lives in the tool
// call, which can walk away from it; the command itself is allowed to take as
// long as it takes.
func (j *bgJob) run(backend ExecBackend) {
	go func() {
		j.finish(runPromotable(j.ctx, backend, j.command, j, j.promoteCh))
	}()
}

// runPromotable runs command on backend, letting it hand over its shell if it
// has one to hand over. A stateless backend (HostExec, DockerExec) gives every
// command its own process already, so there is nothing to donate and nothing
// queued behind it — promotion is simply not its concern.
func runPromotable(ctx context.Context, backend ExecBackend, command string, w io.Writer, promote <-chan struct{}) ExecResult {
	if p, ok := backend.(PromotableExec); ok {
		return p.RunPromotable(ctx, command, w, promote)
	}
	return backend.Run(ctx, command, w)
}

// heartbeat says "still running" on the bgHeartbeats schedule until the job
// finishes. One goroutine per job, which exits with it.
//
// A MUTED job stays silent here too: `ignore` means the model stopped caring
// about this job's outcome, and a heartbeat is precisely the outcome-adjacent
// noise it asked not to hear. The human still sees the row in the pane, which
// is where a muted job is supposed to remain visible.
func (j *bgJob) heartbeat() {
	if j.hb == nil {
		return
	}
	j.hb.Run(
		func() bool {
			j.mu.Lock()
			defer j.mu.Unlock()
			return j.done
		},
		func(quiet time.Duration) {
			j.mu.Lock()
			muted, written := j.mon.Mute, j.written
			j.mu.Unlock()
			// A muted job stays silent here too: `mute` means the model stopped
			// caring about this job's outcome, and a reminder is exactly that
			// noise. The human still sees the row in the pane.
			if muted {
				return
			}
			out := "no new output"
			if written > 0 {
				out = fmt.Sprintf("%d bytes of output, none new", written)
			}
			// ONE sample serves both readings: the usage line and the
			// input-wait check. A stdin-blocked job is exactly the case the
			// usage line is silent about (every process sleeping, no CPU),
			// so the two are read from the same /proc reading, not two.
			read := "Nothing is necessarily wrong; this is so a wedged job does not look like a working one."
			if u, ok := j.sampleUsage(); ok {
				line, verdict := u.Line(), u.Verdict(quiet)
				read = "Its processes: " + line + "."
				if verdict != "" {
					read += " " + verdict + "."
				}
				// A stdin-blocked job is real news (the model can feed it),
				// not a "still running" reminder, so it is checked HERE on
				// the same sample and sent on its own path.
				j.inputWaitFromSample(u)
			}
			// notifyQuietly, NOT j.notify: the reminder must not reset the
			// silence it is reporting on. It is an aside; it buys a turn only
			// by escalating (undelivered after asideEscalate), and at most
			// maxHeartbeatEscalations times for this job.
			j.h.notifyQuietlyWith(fmt.Sprintf(
				"exec #%d is STILL RUNNING, quiet for %s — `%s` (%s).\n%s\n%s",
				j.id, roundDur(quiet), j.command, out, j.logLine(), read),
				j.h.heartbeatOpts(fmt.Sprintf("job:%d:quiet", j.id), &j.escalations, true))
		},
	)
}

// statReport sends a periodic stat report at mon.Every elapsing, even when
// no new output has been written. The report carries the procstat Usage line,
// verdict, cumulative CPU time, and peak RSS. mon.Every is 0 until the model
// sets it via jobs({job: N, every: "30s"}); the goroutine polls for that and
// starts ticking when it appears.
func (j *bgJob) statReport() {
	for {
		j.mu.Lock()
		every, done := j.mon.Every, j.done
		j.mu.Unlock()
		if done {
			return
		}
		if every <= 0 {
			time.Sleep(500 * time.Millisecond)
			continue
		}
		time.Sleep(every)
		j.mu.Lock()
		done, muted := j.done, j.mon.Mute
		j.mu.Unlock()
		if done || muted {
			continue
		}
		if note := j.statReportNote(); note != "" {
			j.sendReport(note)
		}
	}
}

// statReportNote builds one periodic stat report from a fresh sample of the
// job's process group. Returns "" when the group is unknown or the job is
// done. The peak RSS is updated from this sample.
func (j *bgJob) statReportNote() string {
	j.mu.Lock()
	done := j.done
	j.mu.Unlock()
	if done {
		return ""
	}
	u, ok := j.sampleUsage()
	if !ok {
		return ""
	}
	j.mu.Lock()
	if u.RSS > j.peakRSS {
		j.peakRSS = u.RSS
	}
	peak, id, command := j.peakRSS, j.id, j.command
	outAt := j.outAt
	j.mu.Unlock()
	if outAt.IsZero() {
		outAt = j.started
	}
	line, verdict := u.Line(), u.Verdict(time.Since(outAt))
	note := fmt.Sprintf("background job #%d — `%s` — stat report (still running, %s): %s.",
		id, command, roundDur(time.Since(j.started)), line)
	if verdict != "" {
		note += " " + verdict + "."
	}
	note += fmt.Sprintf(" CPU time: %s, peak RSS: %s.",
		roundDur(time.Duration(u.CPUTime*float64(time.Second))), procstat.Bytes(float64(peak)))
	return note
}

// JobInfo is one background job as the UI sees it. The counterpart of
// AgentInfo, and deliberately the same shape of thing: the two together are the
// session's activity, and the pane that shows them does not care which is which.
//
// Times are UNIX SECONDS, not a pre-computed elapsed. A job is pushed on start
// and on finish and not in between — pushing per output chunk would fire on
// every write of a build log — so a duration computed at push time would sit
// frozen on screen for the whole run. The UI ticks its own clock against these.
type JobInfo struct {
	ID      int    `json:"id"`
	Command string `json:"command"`
	Log     string `json:"log,omitempty"`
	State   string `json:"state"` // running · ok · failed · error · killed
	Bytes   int64  `json:"bytes"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended,omitempty"` // 0 while running
	Code    int    `json:"code,omitempty"`
	// Muted is jobs' `ignore` — a job whose completion the model asked
	// not to hear about. Shown because a silenced job is a choice, and an
	// invisible silenced job is indistinguishable from a lost one.
	Muted bool `json:"muted,omitempty"`
	// Last is the job's last line of output so far.
	Last string `json:"last,omitempty"`
	// PGID is the process group the command runs in, for inspecting it
	// (internal/procstat); 0 unknown.
	PGID int `json:"pgid,omitempty"`
	// Agent is the child whose job it is, in AgentJobs; 0 in Jobs (the
	// session's own). Step is the plan step that child works: "" since 6d
	// (an in-process child works no step), kept on the wire for older
	// readers until 6g.
	Agent int    `json:"agent,omitempty"`
	Step  string `json:"step,omitempty"`
}

// info snapshots a job under its lock.
func (j *bgJob) info() JobInfo {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := JobInfo{
		ID: j.id, Command: j.command, Log: j.logPath, State: "running",
		Bytes: j.written, Started: j.started.Unix(), Muted: j.mon.Mute, Last: j.last, PGID: j.pgid,
	}
	if j.done {
		out.State, out.Code, out.Ended = jobState(j.res), j.res.Code, j.ended.Unix()
	}
	return out
}

// jobState is outcome() as a token rather than a sentence — the same verdict,
// but one the UI can switch on instead of matching prose.
func jobState(r ExecResult) string {
	switch {
	case r.Killed != "":
		return "killed"
	case r.Err != "":
		return "error"
	case r.Code != 0:
		return "failed"
	}
	return "ok"
}

// Jobs is every background job this session has started, oldest first.
func (h *Harness) Jobs() []JobInfo {
	list := h.bgJobList()
	out := make([]JobInfo, 0, len(list))
	for _, j := range list {
		out = append(out, j.info())
	}
	return out
}

// jobsChanged pushes the job list to the UI, on the same terms as
// agentsChanged: every transition a human would want to see. Start and finish
// are the only ones — progress is a byte count, and a pane that repainted on
// every chunk of a build log would be a firehose, not a monitor.
func (h *Harness) jobsChanged() {
	if h == nil || h.cfg.OnJobs == nil {
		return
	}
	h.cfg.OnJobs(h.Jobs())
}

// AgentJobs is every child's background jobs, by child then oldest first,
// each with its Agent and Step: what each child's own job list last said
// (the child's OnJobs, hooked in subAgent.hook). A stopped child keeps the
// list it had, its ended jobs still news for a while; a job it said runs
// is left out, since its shell went with it whether or not the end was
// said.
func (h *Harness) AgentJobs() []JobInfo {
	var out []JobInfo
	for _, sa := range h.agentList() {
		gone := sa.harness() == nil
		sa.jobsMu.Lock()
		for _, j := range sa.jobs {
			if !gone || j.State != "running" {
				out = append(out, j)
			}
		}
		sa.jobsMu.Unlock()
	}
	return out
}

// agentJobsChanged pushes every child's jobs to the UI when one child's
// list changed, on jobsChanged's terms.
func (h *Harness) agentJobsChanged() {
	if h == nil || h.cfg.OnAgentJobs == nil {
		return
	}
	h.cfg.OnAgentJobs(h.AgentJobs())
}

// spillExec saves a foreground result too large to hand the model whole, and
// returns the path. Beside the background job logs, because it is the same kind
// of thing: output that exists, is wanted occasionally, and must not be paid
// for on every turn.
func (h *Harness) spillExec(command, output string) string {
	h.bgMu.Lock()
	h.bgSeq++
	n := h.bgSeq
	h.bgMu.Unlock()
	body := fmt.Sprintf("$ %s\n\n%s", command, output)
	return h.saveBoth(fmt.Sprintf("exec-%d.out", n), []byte(body))
}

// bgJobByID looks a job up for the jobs tool.
func (h *Harness) bgJobByID(id int) *bgJob {
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	return h.bgJobs[id]
}

// bgJobList is every job this session has started, oldest first.
func (h *Harness) bgJobList() []*bgJob {
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	out := make([]*bgJob, 0, len(h.bgJobs))
	for _, j := range h.bgJobs {
		out = append(out, j)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].id < out[b].id })
	return out
}

// sampleUsage reads the job's process group once, resampling a moment later
// when the first sample has no rates (the first-tick case). ok is false when
// the group is unknown (a docker job) or the job is done. The heartbeat uses
// this to build BOTH its usage line and its input-wait check from a single
// sample, so a tick is one Sample, not two.
func (j *bgJob) sampleUsage() (procstat.Usage, bool) {
	j.mu.Lock()
	pgid, done := j.pgid, j.done
	j.mu.Unlock()
	if pgid == 0 || done {
		return procstat.Usage{}, false
	}
	u := j.h.procs.Sample(pgid)
	if !u.Rated && len(u.Procs) > 0 {
		time.Sleep(300 * time.Millisecond)
		u = j.h.procs.Sample(pgid)
	}
	return u, true
}
