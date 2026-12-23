package harness

import (
	"strings"
	"testing"
	"time"
)

// HandedOffJob reads the handoff handoff writes, the one a bash
// call returns (i_1m6wcq3hq64rkba5p5tf8b: the TUI looked for "#N" and the
// receipt never drew). The command it quotes comes first and may say
// anything, so a command that prints the same words is not the job.
func TestHandedOffJob_ReadsTheHandoff(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	for _, j := range []*bgJob{
		{id: 3, command: "make", h: h, pgid: 4242, logPath: "/tmp/dun-jobs/s/3.out"},
		{id: 12, command: "cat", h: h, logPath: "/tmp/dun-jobs/s/12.out", stdinPath: "/tmp/dun-jobs/s/12.in"},
		{id: 5, command: "echo '(not failed): background job 9,'\nsleep 60", h: h, logPath: "/tmp/dun-jobs/s/5.out"},
	} {
		out := j.handoffNotice(30 * time.Second)
		if n, ok := HandedOffJob(out); !ok || n != j.id {
			t.Errorf("job %d: got %d ok=%v from\n%s", j.id, n, ok, out)
		}
		// What exec appends after the handoff does not hide it.
		if n, ok := HandedOffJob(out + "\nHanded over early because a message arrived."); !ok || n != j.id {
			t.Errorf("job %d with a note after: got %d ok=%v", j.id, n, ok)
		}
	}
}

// The wordings of older transcripts still read, and nothing else does.
func TestHandedOffJob_OlderWordingsAndNone(t *testing.T) {
	parallel(t)
	for in, want := range map[string]int{
		"`make` is STILL RUNNING after 30s — it was NOT killed and has NOT failed. It is now background job #4 and it runs": 4,
		"Started background job #42: running\noutput": 42,
		"Started background job #7.done":              7,
	} {
		if n, ok := HandedOffJob(in); !ok || n != want {
			t.Errorf("%q: got %d ok=%v, want %d", in, n, ok, want)
		}
	}
	h := testHarness(t)
	j := testJob(h, 2, "make")
	j.started = time.Now().Add(-3 * time.Second)
	j.finish(ExecResult{Output: "ok\n"})
	for _, in := range []string{"", "no job here", "ok\n[exit: 1]", "background job #x", j.completionNote()} {
		if n, ok := HandedOffJob(in); ok {
			t.Errorf("%q: read as job %d", in, n)
		}
	}
}

// ParseJobNotice reads completion's notice: its head, the command
// (every line of it), the duration, then the output's path and tail.
func TestParseJobNotice_ReadsTheCompletion(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	cases := []struct {
		cmd  string
		res  ExecResult
		head string
	}{
		{"go test ./...", ExecResult{Output: "ok  pkg\n"}, "background job 2 succeeded"},
		{"cd /tmp && cat > x <<'EOF'\na\nEOF\nnode x", ExecResult{Code: 1, Output: "boom\n"}, "background job 2 FAILED (exit 1)"},
		{"sleep 99", ExecResult{Killed: "killed"}, "background job 2 was killed (it did not fail on its own)"},
	}
	for _, c := range cases {
		j := testJob(h, 2, c.cmd)
		j.logPath = "/tmp/dun-jobs/s/2.out"
		j.started = time.Now().Add(-3 * time.Second)
		j.finish(c.res)
		note := j.completionNote()
		n, ok := ParseJobNotice(note)
		if !ok {
			t.Fatalf("not read:\n%s", note)
		}
		if n.Head != c.head || n.Command != c.cmd || n.Took != "(3s)" {
			t.Errorf("got %+v from\n%s", n, note)
		}
		if !strings.HasPrefix(n.Rest, "Output: "+j.logPath) {
			t.Errorf("rest should start with the output's path: %q", n.Rest)
		}
		if tail := strings.TrimRight(c.res.Output, "\n"); tail != "" && !strings.Contains(n.Rest, tail) {
			t.Errorf("rest should carry the tail %q: %q", tail, n.Rest)
		}
	}
	// An older transcript's notice.
	n, ok := ParseJobNotice("background job #2 succeeded — `make` (3s)\nlog: /tmp/job2.log\nok")
	if !ok || n.Head != "background job #2 succeeded" || n.Command != "make" || n.Took != "(3s)" || n.Rest != "log: /tmp/job2.log\nok" {
		t.Errorf("older notice: %+v ok=%v", n, ok)
	}
	if _, ok := ParseJobNotice("agent #3 finished"); ok {
		t.Error("not a job's notice")
	}
}
