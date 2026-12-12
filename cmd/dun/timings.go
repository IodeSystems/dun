package main

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// The startup ledger (docs/decisions.md, "Startup: instant, and every
// phase timed"). startClock times the process from its start (the kernel's
// record of it, so the runtime's and the packages' init are in it) to
// ready, phase by phase. Always on: a phase is a lock and an append.
// --timings (or DUN_TIMINGS=1) prints each phase to stderr as it ends; the
// engine's log always gets the summary at ready, the session's
// <id>.timings.jsonl always gets the ledger (harness.AppendTimings), and
// dun doctor shows the newest one.
var startClock = newStartClock(time.Now())

func newStartClock(now time.Time) *harness.PhaseClock {
	st, ok := procStart(now)
	if !ok {
		return harness.NewPhaseClock(now)
	}
	c := harness.NewPhaseClock(st)
	// The exec, the runtime's start and every package's init: before main
	// can run anything (GODEBUG=inittrace=1 names the packages).
	c.Mark("process start and package init")
	return c
}

// timingsWanted: --timings or DUN_TIMINGS (any value but 0). Read before
// flag.Parse, so the phases before it are printed too.
func timingsWanted(args []string, getenv func(string) string) bool {
	if v := getenv("DUN_TIMINGS"); v != "" && v != "0" {
		return true
	}
	for _, a := range args {
		if a == "--" {
			break
		}
		switch a {
		case "--timings", "-timings", "--timings=true", "-timings=true":
			return true
		}
	}
	return false
}

// printPhases writes each ended phase to w, as it ends: its start, its
// time and its name. A background phase (a Span) says so.
func printPhases(w io.Writer, scope string) func(harness.PhaseNote) {
	var mu sync.Mutex
	return func(n harness.PhaseNote) {
		if !n.Done {
			return
		}
		bg := ""
		if n.Bg {
			bg = " (background)"
		}
		mu.Lock()
		fmt.Fprintf(w, "dun: timing %s +%ss %6dms  %s%s\n", scope, proto.Secs(n.StartMS), n.MS, n.Name, bg)
		mu.Unlock()
	}
}

// phaseEvents turns a clock's phases into proto.Phases events: one when a
// phase starts and one when it ends, so a client says what runs now.
func phaseEvents(clk *harness.PhaseClock, scope string, emit func(any)) func(harness.PhaseNote) {
	return func(n harness.PhaseNote) {
		if n.Bg {
			return // beside the path: a client's "Starting dun: …" names what it waits on
		}
		t := clk.Timing()
		emit(&proto.Phases{Scope: scope, Running: t.Running, ElapsedMS: n.TotalMS, Timing: t})
	}
}

// startupDone ends the startup ledger: the summary to the log (stderr),
// the ledger beside the session, and the done event for a client.
func startupDone(sessionFile string, emit func(any), w io.Writer) *proto.Timing {
	startClock.End()
	t := startClock.Timing()
	fmt.Fprintf(w, "dun: startup %s\n", t.Summary())
	harness.AppendTimings(sessionFile, proto.PhasesStartup, t)
	if emit != nil {
		emit(&proto.Phases{Scope: proto.PhasesStartup, ElapsedMS: t.TotalMS, Done: true, Timing: t})
	}
	return t
}

// printLastTimings is dun doctor's view of the newest session's ledgers:
// its start, phase by phase, and its last turns' work before the model.
func printLastTimings(w io.Writer) {
	path := harness.LatestTimings()
	if path == "" {
		return
	}
	lines := harness.ReadTimings(path)
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(w, "\nthe last session's timings (%s):\n", path)
	var start *harness.TimingsLine
	var turns []harness.TimingsLine
	for i := range lines {
		if lines[i].Scope == proto.PhasesStartup {
			start = &lines[i]
		} else {
			turns = append(turns, lines[i])
		}
	}
	if start != nil {
		fmt.Fprintf(w, "  startup %s, %s:\n%s", start.TS.Local().Format("2006-01-02 15:04:05"), start.Timing.Summary(), start.Timing.Table("    "))
	}
	if len(turns) > 3 {
		turns = turns[len(turns)-3:]
	}
	for _, t := range turns {
		fmt.Fprintf(w, "  turn %d, before its first model request: %s\n", t.Turn, t.Timing.Summary())
	}
	fmt.Fprintln(w, "  (dun --timings -p … prints them as they run; DUN_TIMINGS=1 for an editor's dun acp)")
}

// timingsLog is where a headless run's startup summary goes: stderr with
// --timings, else nowhere (its stderr is the person's).
func timingsLog() io.Writer {
	if harness.TimingsOut != nil {
		return os.Stderr
	}
	return io.Discard
}

// timingsInit installs the --timings printer on the start clock, before
// anything is timed.
func timingsInit() {
	if timingsWanted(os.Args[1:], os.Getenv) {
		harness.TimingsOut = os.Stderr
		startClock.OnPhase(printPhases(os.Stderr, "startup"))
	}
}
