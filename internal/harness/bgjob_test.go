package harness

import (
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/heartbeat"
	"github.com/iodesystems/dun/internal/procstat"
	"github.com/iodesystems/dun/internal/testwait"
)

// testHarness is the smallest Harness a background job needs: a store (Notify
// reads its callback) and the wake channel.
func testHarness(t *testing.T) *Harness {
	t.Helper()
	testTmp(t)
	st, err := openSessionStore("")
	if err != nil {
		t.Fatal(err)
	}
	h := &Harness{
		store: st,
		wake:  make(chan struct{}, 1),
		cfg:   Config{SessionFile: testSessionFile(t, t.TempDir())},
		procs: &procstat.Sampler{},
	}
	t.Cleanup(h.bg.Close) // no Close here: what it started off a caller's ends before the temp dirs go
	return h
}

// testJob is a job built the way production builds one, with the id and the
// `bg` flag a test wants to pin. Tests must not hand-roll the struct literal: a
// job without its channels panics the moment anything finishes it, and one with
// bg unset is provisional, so it stays silent and proves nothing about the
// notifications these tests are about.
func testJob(h *Harness, id int, command string) *bgJob {
	j := h.newJob(command)
	j.id, j.bg = id, true
	return j
}

// notes drains what the harness has buffered for the model.
func (h *Harness) notes() []string {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	out := make([]string, 0, len(h.queue))
	for _, q := range h.queue {
		out = append(out, q.text)
	}
	h.queue = nil
	return out
}

// The default has to stay silent. Streaming every background job by default
// would spend the context window narrating a build nobody asked about — the
// monitor exists so the model can OPT IN per job.
func TestBgJob_SilentUntilAsked(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 1, "build")

	j.Write([]byte("compiling a\ncompiling b\n"))
	if n := h.notes(); len(n) != 0 {
		t.Fatalf("an unmonitored job must not report progress: %q", n)
	}
	j.finish(ExecResult{Output: "compiling a\ncompiling b\n"})
	if note := j.completionNote(); note == "" {
		t.Fatal("completion is always reported unless the job is muted")
	}
}

// every_bytes is the chattiness bound: report once enough has been written,
// and say how much, not what (USER 2026-11-06: the text is the log's).
func TestBgJob_ProgressOnlyAfterEveryBytes(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 2, "build")
	j.mon = bgMonitor{EveryBytes: 20}

	j.Write([]byte("short\n"))
	if n := h.notes(); len(n) != 0 {
		t.Fatalf("under the threshold must stay quiet: %q", n)
	}
	j.Write([]byte("now this is definitely more than twenty bytes\n"))
	n := h.notes()
	if len(n) != 1 {
		t.Fatalf("crossing the threshold should report exactly once, got %d: %q", len(n), n)
	}
	if !strings.Contains(n[0], "+52 B, +2 lines") || strings.Contains(n[0], "twenty") {
		t.Errorf("a report counts everything since the last one, and carries no text: %q", n[0])
	}
}

// mute is for a job whose answer stopped mattering: no progress AND no
// completion, or it is not actually muted.
func TestBgJob_MuteSilencesCompletionToo(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 5, "build")
	j.mon = bgMonitor{EveryBytes: 1, Mute: true}

	j.Write([]byte("noise\n"))
	j.finish(ExecResult{Code: 1})
	if note := j.completionNote(); note != "" {
		t.Errorf("a muted job must not announce its completion: %q", note)
	}
	if n := h.notes(); len(n) != 0 {
		t.Errorf("a muted job must not report progress: %q", n)
	}
}

// A job configured with match: a complete line that matches the regex
// produces a notice carrying the matching line plus 2 lines of surrounding
// context. The rate cap is independent of the progress-report floor.
func TestBGMonitorPatternMatch(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 1, "build")
	re, err := regexp.Compile(`error|fail|panic`)
	if err != nil {
		t.Fatal(err)
	}
	j.mon = bgMonitor{Match: re}

	// No match: context lines accumulate, no notice.
	j.Write([]byte("step 1\nstep 2\nstep 3\n"))
	if n := h.notes(); len(n) != 0 {
		t.Fatalf("non-matching lines must not produce a notice: %q", n)
	}

	// A match: the notice carries the matching line plus 2 preceding lines.
	j.Write([]byte("step 4\nbuild failed: exit 1\n"))
	n := h.notes()
	if len(n) != 1 {
		t.Fatalf("a matching line should produce exactly one notice, got %d: %q", len(n), n)
	}
	notice := n[0]
	// The notice must contain the matching line.
	if !strings.Contains(notice, "build failed: exit 1") {
		t.Errorf("notice must contain the matching line: %q", notice)
	}
	// The 2 lines of context are step 3 and step 4 (immediately preceding).
	if !strings.Contains(notice, "step 3") || !strings.Contains(notice, "step 4") {
		t.Errorf("notice must include 2 lines of context (step 3, step 4): %q", notice)
	}
	// step 1 and step 2 are outside the 2-line window.
	if strings.Contains(notice, "step 1") || strings.Contains(notice, "step 2") {
		t.Errorf("context must be exactly 2 lines, not more: %q", notice)
	}

	// Independence from the progress-report floor: no EveryBytes/EverySecs
	// set, so no progress report is due; the match notice is independent.
	// Also verify a second match works (the ring has moved on).
	j.Write([]byte("step 5\nstep 6\nanother failure here\n"))
	n = h.notes()
	if len(n) != 1 {
		t.Fatalf("second match should produce one notice, got %d: %q", len(n), n)
	}
	if !strings.Contains(n[0], "another failure here") {
		t.Errorf("second notice must contain the matching line: %q", n[0])
	}
	if !strings.Contains(n[0], "step 5") || !strings.Contains(n[0], "step 6") {
		t.Errorf("second notice must include 2 lines of context: %q", n[0])
	}

	// Rate cap independence: set EveryBytes to a tiny value so a progress
	// report IS due. Both should fire: the progress report and the match
	// notice are independent.
	h2 := testHarness(t)
	j2 := testJob(h2, 2, "build")
	j2.mon = bgMonitor{Match: re, EveryBytes: 1}
	j2.Write([]byte("line a\nline b\npanic: bad thing\n"))
	n2 := h2.notes()
	// Expect at least 2 notices: one progress report, one match notice.
	if len(n2) < 2 {
		t.Fatalf("expected progress report AND match notice, got %d: %q", len(n2), n2)
	}
	foundProgress, foundMatch := false, false
	for _, s := range n2 {
		if strings.Contains(s, "since the last report") {
			foundProgress = true
		}
		if strings.Contains(s, "pattern match") {
			foundMatch = true
		}
	}
	if !foundProgress {
		t.Errorf("expected a progress report among notices: %q", n2)
	}
	if !foundMatch {
		t.Errorf("expected a match notice among notices: %q", n2)
	}

	// Mute suppresses match notices too.
	h3 := testHarness(t)
	j3 := testJob(h3, 3, "build")
	j3.mon = bgMonitor{Match: re, Mute: true}
	j3.Write([]byte("x\ny\na panic occurs\n"))
	if n := h3.notes(); len(n) != 0 {
		t.Fatalf("a muted job must not send match notices: %q", n)
	}

	// No match pattern: no notice.
	h4 := testHarness(t)
	j4 := testJob(h4, 4, "build")
	j4.Write([]byte("error: something\n"))
	if n := h4.notes(); len(n) != 0 {
		t.Fatalf("a job without a match pattern must not send match notices: %q", n)
	}
}

// A job configured with ignore: a complete line it matches is never a
// pattern match, is not context in a match notice, and is not activity:
// it does not move outAt, is not in a progress report's count and is not
// the job's last line. The log and the totals still have it.
func TestBGMonitorIgnore(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 1, "server")
	j.mon = bgMonitor{Match: regexp.MustCompile(`error`), Ignore: regexp.MustCompile(`^DEBUG`)}

	j.Write([]byte("DEBUG retry after error\nDEBUG error again\n"))
	if n := h.notes(); len(n) != 0 {
		t.Fatalf("an ignored line must not be a match: %q", n)
	}
	if !j.outAt.IsZero() || j.last != "" || j.pendBytes != 0 || j.pendLines != 0 {
		t.Fatalf("an ignored line is not activity: outAt %v, last %q, pend %d B %d lines", j.outAt, j.last, j.pendBytes, j.pendLines)
	}
	if j.written == 0 || j.lines != 2 {
		t.Errorf("the totals count every line: %d B, %d lines", j.written, j.lines)
	}

	// An ignored line split across writes: neither half is activity.
	j.Write([]byte("DEBUG half"))
	if !j.outAt.IsZero() {
		t.Errorf("a partial line already matching ignore moved outAt")
	}
	j.Write([]byte(" a line\n"))
	if !j.outAt.IsZero() || j.pendBytes != 0 {
		t.Errorf("an ignored line completed by a second write counted: outAt %v, pend %d", j.outAt, j.pendBytes)
	}

	// A line still being written that does not read as noise is activity.
	j.Write([]byte("Password: "))
	if j.outAt.IsZero() {
		t.Errorf("a partial line not matching ignore must move outAt")
	}
	j.outAt = time.Time{}

	// A real match: its context skips the ignored lines between.
	j.Write([]byte("step 1\nDEBUG noise\nstep 2\nDEBUG more noise\nreal error here\n"))
	n := h.notes()
	if len(n) != 1 || !strings.Contains(n[0], "real error here") {
		t.Fatalf("one match notice for the line not ignored: %q", n)
	}
	if strings.Contains(n[0], "DEBUG") || !strings.Contains(n[0], "step 2") {
		t.Errorf("context must be the lines not ignored: %q", n[0])
	}
	if j.outAt.IsZero() || j.last != "real error here" {
		t.Errorf("a line not ignored is activity: outAt %v, last %q", j.outAt, j.last)
	}
	// "Password: " completed by "step 1": 16 bytes; step 2 (7) and the match (16).
	if want := int64(len("Password: step 1\n") + len("step 2\n") + len("real error here\n")); j.pendBytes != want || j.pendLines != 3 {
		t.Errorf("pending: %d B %d lines, want %d B 3 lines", j.pendBytes, j.pendLines, want)
	}

	// Progress reports count only the lines not ignored.
	h2 := testHarness(t)
	j2 := testJob(h2, 2, "server")
	j2.mon = bgMonitor{EveryBytes: 1, Ignore: regexp.MustCompile(`^DEBUG`)}
	j2.Write([]byte("DEBUG a\nDEBUG b\n"))
	if n := h2.notes(); len(n) != 0 {
		t.Fatalf("ignored output must not trigger a progress report: %q", n)
	}
	j2.Write([]byte("ok\nDEBUG c\n"))
	n2 := h2.notes()
	if len(n2) != 1 || !strings.Contains(n2[0], "+3 B, +1 line written") {
		t.Fatalf("a report of the line not ignored only: %q", n2)
	}

	// QuietIn: a job that printed only ignored lines is quiet from its start.
	h3 := testHarness(t)
	j3 := testJob(h3, 3, "server")
	j3.mon = bgMonitor{Ignore: regexp.MustCompile(`^DEBUG`)}
	j3.started = time.Now().Add(-time.Hour)
	addLiveJob(h3, j3)
	j3.Write([]byte("DEBUG tick\n"))
	if in := h3.QuietIn(30 * time.Second); in != 0 {
		t.Errorf("QuietIn: %v, want 0 (only ignored output, started an hour ago)", in)
	}
	j3.Write([]byte("served a request\n"))
	if in := h3.QuietIn(30 * time.Second); in <= 0 {
		t.Errorf("QuietIn after a line not ignored: %v, want > 0", in)
	}
}

// tuneJob sets ignore from its regex, says a bad one, and the monitor line
// names it.
func TestTuneJobIgnore(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 1, "server")
	if told := tuneJob(h, j, nil, nil, "fail", "^DEBUG", nil, ""); told != "" {
		t.Fatalf("told: %q", told)
	}
	if j.mon.Ignore == nil || j.mon.Ignore.String() != "^DEBUG" {
		t.Fatalf("ignore not set: %v", j.mon.Ignore)
	}
	if got := monitorLine(j.mon); got != "end notice, match /fail/, ignore /^DEBUG/" {
		t.Errorf("line: %q", got)
	}
	if told := tuneJob(h, j, nil, nil, "", "(", nil, ""); !strings.HasPrefix(told, "ERROR: ignore") {
		t.Errorf("a bad regex: %q", told)
	}
	if j.mon.Ignore.String() != "^DEBUG" {
		t.Errorf("a bad regex replaced the ignore: %v", j.mon.Ignore)
	}
}

// End to end against a real command: the log file is written, the exit CODE
// survives, and the completion notice names both.
func TestStartBackground_LogsAndReportsTheExitCode(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := h.newJobStarted(HostExec{Dir: t.TempDir()}, "echo hello-bg; exit 2")

	waitFor(t, 10*time.Second, func() bool { return strings.Contains(j.status(), "FAILED") })

	if j.res.Code != 2 {
		t.Errorf("exit code lost: %+v", j.res)
	}
	if j.logPath == "" {
		t.Fatal("no log file was created")
	}
	b, err := os.ReadFile(j.logPath)
	if err != nil {
		t.Fatalf("log unreadable: %v", err)
	}
	if !strings.Contains(string(b), "hello-bg") {
		t.Errorf("the log should hold the output: %q", b)
	}
	// The status turns FAILED a moment before the notice is posted; doneCh
	// closes last, after it (finish): every notice the end makes is queued
	// by then.
	testwait.Until(t, "the job's end", 10*time.Second, func() bool { return isClosed(j.doneCh) })
	notes := h.notes()
	if len(notes) != 1 {
		t.Fatalf("want one completion notice, got %q", notes)
	}
	if !strings.Contains(notes[0], "FAILED (exit 2)") {
		t.Errorf("the notice must carry the exit code: %q", notes[0])
	}
	// The log's path in the isolation tmp: the same file on the host and
	// under --docker (isotmp.go).
	if !strings.Contains(notes[0], "Output: "+j.logPath) || !strings.HasSuffix(j.logPath, "1.out") {
		t.Errorf("the notice must name the log and how to read it: %q", notes[0])
	}
	if strings.Contains(notes[0], "grep it with exec") {
		t.Error("the notice must not tell the model to shell out for a file it may not be able to reach")
	}
}

// A background job is exempt from the foreground deadline, so nothing bounds it
// and nothing announced it: a job wedged in second two produced exactly the same
// output as one doing honest work — none. The heartbeat is what separates them.
func TestBgJob_HeartbeatSaysStillRunning(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 7, "sleep 300")
	j.hb = fastHeartbeat()
	stopped := make(chan struct{})
	go func() { j.heartbeat(); close(stopped) }()

	waitFor(t, 3*time.Second, func() bool { return len(h.notes()) > 0 })

	// It keeps going: one reminder is a notification, a heartbeat is a series.
	waitFor(t, 3*time.Second, func() bool {
		for _, n := range h.notes() {
			if strings.Contains(n, "STILL RUNNING") && strings.Contains(n, "sleep 300") {
				return true
			}
		}
		return false
	})

	// And it stops with the job, rather than reminding forever about something
	// that finished.
	j.finish(ExecResult{})
	testwait.Until(t, "the heartbeat to stop", 3*time.Second, func() bool { return isClosed(stopped) })
	h.notes() // drain whatever was in flight as it exited
	if n := h.notes(); len(n) != 0 {
		t.Errorf("a finished job must stop reminding: %q", n)
	}
}

// `mute` means the model stopped caring about this job's outcome, and a
// heartbeat is exactly the outcome-adjacent noise it asked not to hear.
func TestBgJob_HeartbeatRespectsMute(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 8, "sleep 300")
	j.mon = bgMonitor{Mute: true}
	hb, step, stepUntil := steppedHeartbeat()
	j.hb = hb
	stopped := make(chan struct{})
	go func() { j.heartbeat(); close(stopped) }()
	t.Cleanup(func() {
		j.finish(ExecResult{})
		// Its last wait ends and it sees the job done; or it was still in
		// the last step's turn, saw done there and returned without
		// another wait, which a bare step() would wait on forever (the
		// 5m package timeout under load, i_1ma17rjcva27ker7hn7x26).
		stepUntil(stopped)
	})

	// Thirteen steps of the clock: when the loop has taken the thirteenth,
	// twelve reminders were due and their turns have run.
	for range 13 {
		step()
	}
	if n := h.notes(); len(n) != 0 {
		t.Errorf("a muted job must not send heartbeats: %q", n)
	}
}

// fastHeartbeat is the real interval compressed, so a reminder test runs in
// milliseconds. Per-instance, never a global: writing the package schedule
// while a loop reads it is a data race, which is how the first version failed.
func fastHeartbeat() *heartbeat.Beat {
	return &heartbeat.Beat{
		Every: 10 * time.Millisecond,
		Last:  time.Now(),
	}
}

// steppedHeartbeat is a heartbeat on a clock the test steps: each step
// ends one wait, a whole interval later, so the loop's turn (a reminder
// due) runs. step returns once the loop has taken it; the loop is then
// in that turn or the next wait, and the turn before it is done.
// stepUntil steps until stopped closes: for the loop's end, which may
// come with no wait left to take a step.
func steppedHeartbeat() (b *heartbeat.Beat, step func(), stepUntil func(stopped <-chan struct{})) {
	var mu sync.Mutex
	now := time.Now()
	steps := make(chan struct{})
	b = &heartbeat.Beat{Every: 10 * time.Millisecond, Last: now}
	b.Now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	b.Sleep = func(d time.Duration) {
		<-steps
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}
	stepUntil = func(stopped <-chan struct{}) {
		for {
			select {
			case steps <- struct{}{}:
			case <-stopped:
				return
			}
		}
	}
	return b, func() { steps <- struct{}{} }, stepUntil
}

func waitFor(t *testing.T, limit time.Duration, ok func() bool) {
	t.Helper()
	testwait.Until(t, "the condition", limit, ok)
}

// The human's view of a job is pushed, not polled: once on start (so a running
// job is visible while it runs) and once on finish (so a row never sits on
// "running" after the process is gone). Nothing in between — a push per output
// chunk would repaint on every line of a build log.
func TestJobs_PushedOnStartAndOnFinish(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	var mu sync.Mutex
	var pushes [][]JobInfo
	h.cfg.OnJobs = func(js []JobInfo) {
		mu.Lock()
		pushes = append(pushes, js)
		mu.Unlock()
	}
	last := func() []JobInfo {
		mu.Lock()
		defer mu.Unlock()
		if len(pushes) == 0 {
			return nil
		}
		return pushes[len(pushes)-1]
	}

	h.newJobStarted(HostExec{Dir: t.TempDir()}, "echo hello-bg; exit 2")

	first := last()
	if len(first) != 1 || first[0].State != "running" {
		t.Fatalf("start must push one running job, got %+v", first)
	}
	if first[0].Log == "" {
		t.Error("the row must carry the log path — it is pushed AFTER the log is opened")
	}
	if first[0].Started == 0 || first[0].Ended != 0 {
		t.Errorf("a running job has a start and no end: %+v", first[0])
	}
	if first[0].Command != "echo hello-bg; exit 2" {
		t.Errorf("the row must carry the command that started it: %q", first[0].Command)
	}

	waitFor(t, 10*time.Second, func() bool {
		l := last()
		return len(l) == 1 && l[0].State != "running"
	})
	fin := last()[0]
	// The verdict is the exit CODE, and the row carries it as a token rather
	// than prose so the UI switches instead of matching strings.
	if fin.State != "failed" || fin.Code != 2 {
		t.Errorf("the row must carry the exit code as a state: %+v", fin)
	}
	if fin.Ended < fin.Started {
		t.Errorf("a finished job needs an end time: %+v", fin)
	}
}

// `ignore` silences the MODEL, not the human. A muted job that vanished from
// the pane would be indistinguishable from a lost one.
func TestJobs_MutedJobIsStillPushed(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	var mu sync.Mutex
	var finished bool
	h.cfg.OnJobs = func(js []JobInfo) {
		mu.Lock()
		for _, j := range js {
			if j.State != "running" {
				finished = true
			}
		}
		mu.Unlock()
	}

	j := h.newJobStarted(HostExec{Dir: t.TempDir()}, "echo quiet")
	j.mu.Lock()
	j.mon.Mute = true
	j.mu.Unlock()

	waitFor(t, 10*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return finished
	})
	if n := h.notes(); len(n) != 0 {
		t.Errorf("a muted job must still say nothing to the model: %q", n)
	}
}

// At most 12 progress reports of one job wake the agent in an hour; after
// that they are asides until the person writes, then they wake again. Older
// than an hour does not count.
func TestBgJob_ReportWakesCappedPerHour(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 4, "build")
	queuedKinds := func() (notes, asides int) {
		h.noteMu.Lock()
		defer h.noteMu.Unlock()
		for _, q := range h.queue {
			switch q.kind {
			case queuedNotification:
				notes++
			case queuedAside:
				asides++
			}
		}
		h.queue = nil
		return
	}
	for range maxReportWakesPerHour {
		j.sendReport("+1 KB")
	}
	if n, a := queuedKinds(); n != maxReportWakesPerHour || a != 0 {
		t.Fatalf("under the cap: %d notes, %d asides", n, a)
	}
	j.sendReport("+1 KB")
	j.sendReport("+1 KB")
	if n, a := queuedKinds(); n != 0 || a != 2 {
		t.Fatalf("past the cap: %d notes, %d asides; want asides", n, a)
	}
	select {
	case <-h.wake: // the earlier notifies posted one
	default:
	}
	j.sendReport("+1 KB")
	select {
	case <-h.wake:
		t.Error("a capped report woke the agent")
	default:
	}
	queuedKinds()

	// The person writes: reports wake again.
	h.Say("how is it going?")
	j.sendReport("+1 KB")
	if n, _ := queuedKinds(); n != 1 {
		t.Errorf("after a person message a report must wake again, notes %d", n)
	}

	// The window is an hour: wakes older than that do not count.
	j2 := testJob(h, 5, "build")
	old := time.Now().Add(-61 * time.Minute)
	j2.reportGen = h.personMsgs.Load()
	for range maxReportWakesPerHour {
		j2.reportWakes = append(j2.reportWakes, old)
	}
	if !j2.reportMayWake(time.Now()) {
		t.Error("wakes older than an hour still counted")
	}
}

// The reminder is DEBOUNCED by anything the job itself says. A job reporting
// progress is already evidence of life, so a chatty job should never trigger a
// reminder at all — and the reminder must not reset the silence it is reporting
// on, or it would only ever fire once.
//
// The beat runs on a stepped clock: with real sleeps (a write every 5ms
// against a 10ms reminder) a loaded CI runner held the writer past the
// interval and the reminder fired, correctly, at a job that had gone quiet
// (the v0.4.0 release run).
func TestBgJob_HeartbeatIsDebouncedByTheJobsOwnOutput(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 10, "chatty")
	j.mon = bgMonitor{EveryBytes: 1}
	clk := newStepClock()
	j.hb = &heartbeat.Beat{Every: 10 * time.Millisecond,
		Last: clk.Now(), Now: clk.Now, Sleep: clk.Sleep}
	go j.heartbeat()
	defer clk.release()
	defer j.finish(ExecResult{})

	reminded := func() int {
		n := 0
		for _, s := range h.notes() {
			if strings.Contains(s, "STILL RUNNING") {
				n++
			}
		}
		return n
	}
	// Keep talking, each time before the reminder is due, for many intervals.
	d := clk.slept()
	for range 50 {
		clk.add(d / 2)
		j.Write([]byte("still going\n"))
		clk.add(d - d/2)
		d = clk.step()
	}
	if n := reminded(); n != 0 {
		t.Fatalf("a job that keeps reporting must not also be reminded about: %d reminders", n)
	}

	// Stop talking, and the reminder comes back; and again, since a reminder
	// is not the job speaking.
	for i := range 2 {
		clk.add(d)
		d = clk.step()
		if n := reminded(); n != 1 {
			t.Fatalf("quiet interval %d: %d reminders, want 1", i+1, n)
		}
	}
}

// stepClock is a heartbeat.Beat clock the test steps: Sleep hands the
// duration to the test and blocks until step.
type stepClock struct {
	mu    sync.Mutex
	t     time.Time
	sleep chan time.Duration
	wake  chan struct{}
}

func newStepClock() *stepClock {
	return &stepClock{t: time.Unix(1_800_000_000, 0), sleep: make(chan time.Duration), wake: make(chan struct{})}
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *stepClock) Sleep(d time.Duration) {
	c.sleep <- d
	<-c.wake
}

func (c *stepClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// slept waits for the beat to sleep and returns for how long.
func (c *stepClock) slept() time.Duration {
	select {
	case d := <-c.sleep:
		return d
	case <-time.After(10 * time.Second):
		panic("the heartbeat never slept")
	}
}

// step wakes the beat and waits for its next sleep: whatever it fired in
// between has been queued.
func (c *stepClock) step() time.Duration {
	c.wake <- struct{}{}
	return c.slept()
}

// release lets a sleeping beat run to its end (after the job finished).
func (c *stepClock) release() { close(c.wake) }

// A heartbeat reports the ABSENCE of news, and must not buy a turn to do it.
//
// It used to go through notifyAndWake: the wake ran a full autonomous turn, and
// the turn (until the suggestion trigger moved to the UI) bought a second call
// on top. A session with one long job and nobody typing therefore billed two
// requests per reminder, starting one minute in, to say nothing had happened.
func TestBgJob_HeartbeatDoesNotBuyATurn(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 11, "sleep 300")
	j.hb = fastHeartbeat()
	go j.heartbeat()
	defer j.finish(ExecResult{})

	// The human still hears about it...
	waitFor(t, 3*time.Second, func() bool {
		for _, n := range h.notes() {
			if strings.Contains(n, "STILL RUNNING") {
				return true
			}
		}
		return false
	})
	// ...but it was queued as an ASIDE (never a reason to run) and no wake was
	// posted. The wake is the operative half: it is what drives continueTurn.
	h.noteMu.Lock()
	kinds := make([]queuedKind, 0, len(h.queue))
	for _, q := range h.queue {
		kinds = append(kinds, q.kind)
	}
	h.noteMu.Unlock()
	for _, k := range kinds {
		if k != queuedAside {
			t.Errorf("a reminder must queue as an aside, got kind %d", k)
		}
	}
	select {
	case <-h.Wake():
		t.Error("a reminder must not wake the turn loop")
	default:
	}
}

// The completion of a job is real news and must still wake a turn — otherwise
// the result the model asked for waits for something else to happen first.
// This is j.notify, the path the runner actually takes (finished() only builds
// the line; the goroutine that owns the job publishes it).
func TestBgJob_CompletionStillWakesATurn(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := testJob(h, 12, "true")
	j.hb = fastHeartbeat()
	j.finish(ExecResult{Output: "done"})
	h.noteMu.Lock()
	n, kind := len(h.queue), queuedAside
	if n > 0 {
		kind = h.queue[0].kind
	}
	h.noteMu.Unlock()
	if n == 0 || kind != queuedNotification {
		t.Errorf("a finished job is news, not an aside: %d queued, kind %d", n, kind)
	}
	select {
	case <-h.Wake():
	default:
		t.Error("a finished job must wake the turn loop")
	}
}

// The handoff says ending the turn is safe (every driver — root and
// sub-agent — waits for a running job and wakes the model with its end),
// not to sleep or poll, and names the commands that manage the job
// (Terminal-Bench: a model slept beside its job). A sub-agent's work loop
// waits for its jobs too, so it gets the same message as a root.
func TestHandoffNotice_SaysEndingTheTurnIsSafe(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := &bgJob{id: 3, command: "make", h: h}
	out := j.handoffNotice(15 * time.Minute)
	for _, want := range []string{"background job 3", "do not sleep or poll", "end your turn",
		"Its end arrives as a notice", "dunctl bash ls|kill|monitor 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("handoff missing %q:\n%s", want, out)
		}
	}
	// A sub-agent gets the same "safe" message: its work loop waits for
	// jobs and wakes on completion, just like the root drivers.
	child := &bgJob{id: 1, command: "make", h: &Harness{parent: h}}
	out = child.handoffNotice(time.Minute)
	if !strings.Contains(out, "end your turn") {
		t.Errorf("a sub-agent must be told ending its turn is safe:\n%s", out)
	}
}

// blockedUsage is a procstat sample of a group whose process is asleep on a
// pipe read — the /proc signature of a command waiting on stdin.
func blockedUsage() procstat.Usage {
	return procstat.Usage{
		Rated: true,
		Procs: []procstat.Proc{{PID: 1, Name: "bash", State: "S", CPU: 0, WChan: "pipe_read"}},
	}
}

// busyUsage is the same group doing honest work: sleeping on a timer, not a
// pipe read. The input-wait check must not fire for this.
func busyUsage() procstat.Usage {
	return procstat.Usage{
		Rated: true,
		Procs: []procstat.Proc{{PID: 1, Name: "bash", State: "S", CPU: 0, WChan: "hrtimer_nanosleep"}},
	}
}

// A job blocked reading stdin says so once, and the notice names the input
// file for a FIFO job and advises stdin:true (or `yes |`) for a non-FIFO job.
// The composition here is inputWaitFromSample: it calls stdinWait on the
// sample, builds the notice, and notifies — so this test is what proves the
// model hears about the block, for both FIFO and non-FIFO, and that a non-block
// sample neither notifies nor leaves a stale flag behind.
func TestBGMonitorInputWait(t *testing.T) {
	parallel(t)
	t.Run("FIFO names the input file", func(t *testing.T) {
		h := testHarness(t)
		j := testJob(h, 1, "cat")
		j.stdinPath = "/tmp/fifo-1" // a FIFO job: stdin is this file

		j.inputWaitFromSample(blockedUsage())
		n := h.notes()
		if len(n) != 1 {
			t.Fatalf("a blocked FIFO job must notify exactly once, got %d: %q", len(n), n)
		}
		if !strings.Contains(n[0], "1.in") && !strings.Contains(n[0], j.stdinPath) {
			t.Errorf("a FIFO job's notice must name its input file:\n%s", n[0])
		}
		// Staying blocked on the next sample must not re-notify: the flag is
		// set for the duration of this continuous block.
		j.inputWaitFromSample(blockedUsage())
		if n := h.notes(); len(n) != 0 {
			t.Errorf("a still-blocked job must not re-notify on the next sample: %q", n)
		}
	})

	t.Run("non-FIFO advises stdin:true or yes", func(t *testing.T) {
		h := testHarness(t)
		j := testJob(h, 2, "build")
		// No stdinPath: the job was not started with exec stdin:true.

		j.inputWaitFromSample(blockedUsage())
		n := h.notes()
		if len(n) != 1 {
			t.Fatalf("a blocked non-FIFO job must notify exactly once, got %d: %q", len(n), n)
		}
		if !strings.Contains(n[0], "stdin:true") {
			t.Errorf("a non-FIFO job's notice must advise restarting with stdin:true:\n%s", n[0])
		}
		if !strings.Contains(n[0], "yes |") && !strings.Contains(n[0], `yes |`) {
			t.Errorf("a non-FIFO job's notice must offer `yes |` as an alternative:\n%s", n[0])
		}
	})

	t.Run("a non-blocked sample notifies nothing and clears the flag", func(t *testing.T) {
		h := testHarness(t)
		j := testJob(h, 3, "build")
		j.stdinPath = "/tmp/fifo-3"

		// A busy sample must not fire at all.
		j.inputWaitFromSample(busyUsage())
		if n := h.notes(); len(n) != 0 {
			t.Fatalf("a busy (non pipe-read) job must not notify: %q", n)
		}

		// Once a block has been reported, a busy sample clears the flag, so a
		// later re-block is told again.
		j.inputWaitFromSample(blockedUsage())
		if n := h.notes(); len(n) != 1 {
			t.Fatalf("a first block must notify once, got %d: %q", len(n), n)
		}
		j.inputWaitFromSample(busyUsage())    // the block ends
		j.inputWaitFromSample(blockedUsage()) // blocks again
		if n := h.notes(); len(n) != 1 {
			t.Errorf("a re-block after the flag cleared must notify again, got %d: %q", len(n), n)
		}
	})
}

// TestBGMonitorPeriodicStat is the composition test for the periodic stat
// report: a job configured with --every D fires a report at interval D even
// without new output, carrying procstat Usage.Line, Verdict, cumulative CPU
// time, and peak RSS.
//
// It composes three parts: the bgMonitor.Every field (jobs tool, below),
// the statReport goroutine (bgjob.go), and the procstat sampler (procstat
// package). The sampler is a fixed reading so the test cannot flake on a
// real process's sampling gaps.
func TestBGMonitorPeriodicStat(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	s := &statSampler{
		rated: procstat.Usage{
			Rated:   true,
			Procs:   []procstat.Proc{{PID: 42, State: "S", RSS: 1 << 20}},
			CPU:     0,
			RSS:     1 << 20,
			CPUTime: 2.5,
		},
	}
	h.procs = s

	j := testJob(h, 1, "sleep 30")
	s.pgid = 100
	j.mu.Lock()
	j.pgid = 100
	j.mon.Every = 100 * time.Millisecond
	j.started = time.Now()
	j.mu.Unlock()
	addLiveJob(h, j)

	go j.statReport()
	defer j.finish(ExecResult{})

	// The report arrives even though the job produced no output: pendBytes
	// is 0 the whole time, so the periodic report is the only thing sent.
	// notes() drains the queue, so capture the report as it is seen.
	var report string
	waitFor(t, 3*time.Second, func() bool {
		for _, n := range h.notes() {
			if strings.Contains(n, "stat report") {
				report = n
				return true
			}
		}
		return false
	})
	if report == "" {
		t.Fatal("no stat report arrived within 3s")
	}

	// No output was written; the report must still have been sent.
	j.mu.Lock()
	pend := j.pendBytes
	j.mu.Unlock()
	if pend != 0 {
		t.Fatalf("the job must have produced no output for this test to be about sending without output: pendBytes=%d", pend)
	}
	// Usage.Line: "N procs (S1) · 1.0 MB"
	if !strings.Contains(report, "proc") {
		t.Errorf("stat report must carry Usage.Line (procs): %q", report)
	}
	// Verdict: a sleeping process gets a verdict about being idle
	if !strings.Contains(report, "sleeping") && !strings.Contains(report, "idle") {
		t.Errorf("stat report must carry procstat Verdict: %q", report)
	}
	// Cumulative CPU time
	if !strings.Contains(report, "CPU time") {
		t.Errorf("stat report must include cumulative CPU time: %q", report)
	}
	// Peak RSS
	if !strings.Contains(report, "peak RSS") {
		t.Errorf("stat report must include peak RSS: %q", report)
	}
}

// statSampler is a deterministic procstat reading for the periodic stat
// report test: a fixed rated reading for one pgid, so the test cannot flake
// on a real process's sampling gaps.
type statSampler struct {
	pgid  int
	rated procstat.Usage
}

func (s *statSampler) Sample(pgid int) procstat.Usage {
	if pgid == s.pgid {
		return s.rated
	}
	return procstat.Usage{Rated: false}
}
