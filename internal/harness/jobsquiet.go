package harness

import "time"

// QuietJobEnd is how long every job left running must print nothing
// before a one-shot run ends (cmd/dun's quiet end): a job silent this long
// is taken for one that will never print, and the run returns its answer
// instead of blocking until --timeout. Standalone, the run's loop reads it
// (AllJobsQuiet); through dund, OnJobs says it (quiet), the engine's jobs
// event carries it, and dund's tree check counts a quiet session's jobs
// as nothing left (docs/sessions-and-dund.md "Tree settled").
var QuietJobEnd = 30 * time.Second

// quietRecheck is how often a quiet said is checked again: a job busy
// again (CPU or IO, QuietIn) without printing turns it back within this.
// Standalone has no such poll (its run ends once quiet); through dund the
// tree may wait on others meanwhile. One /proc sample a job each time.
const quietRecheck = 5 * time.Second

// jobsQuiet: jobs run, and every one is quiet for QuietJobEnd (QuietIn).
func (h *Harness) jobsQuiet() bool {
	return len(h.liveJobs()) > 0 && h.AllJobsQuiet(QuietJobEnd)
}

// jobsChanged pushes the job list to the UI, on the same terms as
// agentsChanged: every transition a human would want to see. Start and
// finish are the only ones, and quiet turning: progress is a byte count,
// and a pane that repainted on every chunk of a build log would be a
// firehose, not a monitor. The quiet word is computed, said and its timer
// armed under quietMu, so a stale one cannot follow a fresh one.
func (h *Harness) jobsChanged() {
	if h == nil || h.cfg.OnJobs == nil {
		return
	}
	h.quietMu.Lock()
	defer h.quietMu.Unlock()
	if h.quietClosed {
		return
	}
	h.sayJobsLocked()
}

// sayJobsLocked says the jobs and quiet, and arms the timer. quietMu held.
func (h *Harness) sayJobsLocked() {
	q := h.jobsQuiet()
	h.quietSaid.Store(q)
	h.cfg.OnJobs(h.Jobs(), q)
	h.armQuietLocked(q)
}

// quietClose stops the quiet timer: nothing is said after Close.
func (h *Harness) quietClose() {
	h.quietMu.Lock()
	defer h.quietMu.Unlock()
	h.quietClosed = true
	if h.quietTimer != nil {
		h.quietTimer.Stop()
		h.quietTimer = nil
	}
}

// armQuietLocked sets the one timer that checks quiet again while jobs
// run: not quiet, at the next job's quiet deadline; quiet, every
// quietRecheck (a job busy again without printing; a quiet job's output
// turns it back at once, bgJob.Write). None runs with no job. quietMu
// held.
func (h *Harness) armQuietLocked(quiet bool) {
	if h.quietTimer != nil {
		h.quietTimer.Stop()
		h.quietTimer = nil
	}
	if len(h.liveJobs()) == 0 || h.quietClosed {
		return
	}
	in := quietRecheck
	if h.quietEvery > 0 {
		in = h.quietEvery // a test's
	}
	if !quiet {
		in = h.QuietIn(QuietJobEnd)
	}
	h.quietTimer = time.AfterFunc(in, func() {
		h.quietMu.Lock()
		defer h.quietMu.Unlock()
		if h.quietClosed || h.cfg.OnJobs == nil {
			return
		}
		if h.jobsQuiet() != h.quietSaid.Load() {
			h.sayJobsLocked()
			return
		}
		h.armQuietLocked(h.quietSaid.Load())
	})
}
