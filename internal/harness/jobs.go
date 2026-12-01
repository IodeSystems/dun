package harness

import (
	"fmt"
	"regexp"
	"time"
)

// The jobs tool: one view of the session's background work (USER
// 2026-10-27: "Can we fuse the concept of a background job? Keep exec and
// agent launch different though. They just output a typed background job
// that is monitored."). Since 2026-11-06 it only MANAGES commands (kill,
// mute, report thresholds) and lists sub-agents; output is read from the
// job's log with file_read, and a sub-agent is managed with the agent tool.
//
// A child has exec, so it has jobs for its own commands. It never has
// agents of its own (no `agent` tool), and its harness's agent list is its
// own, empty — so it cannot see or touch its parent's or its siblings'.

// jobsArgs is every parameter of jobs.
type jobsArgs struct {
	Job        *int   `json:"job"`
	Kill       bool   `json:"kill"`
	Mute       *bool  `json:"mute"`
	EveryBytes *int   `json:"every_bytes"`
	EverySecs  *int   `json:"every_secs"`
	Match      string `json:"match"`
	Input      string `json:"input"`
	Every      string `json:"every"`
	// unknown is what else the call sent: refused, naming what jobs takes.
	unknown []string
}

var jobsParams = map[string]bool{"job": true, "kill": true, "mute": true, "every_bytes": true, "every_secs": true, "match": true, "input": true, "every": true}

// jobsMessageStop is what a wait broken by a message says.
const jobsMessageStop = "Stopped waiting because a message arrived (the user wrote, or another dun session did) — it follows."

var pollDigits = regexp.MustCompile(`[0-9]+`)

// pollStrip is the report's live sample: the processes: line, from processes:
// to the end of the line, verdict included. It is a fresh /proc sample on
// every read, not a change in the job: under load its non-digit parts drift
// (cpu N% appears, io rates appear, the verdict flips), and a drift there
// must not count as "the job changed" and end the wait a repeated poll is in.
var pollStrip = regexp.MustCompile(`\nprocesses: [^\n]*`)

// tuneJob applies the monitor settings given. It returns what the model is
// told about a setting it did not get as asked: every_secs under
// minReportSecs is raised to it, an invalid match regex is refused.
func tuneJob(h *Harness, j *bgJob, everyBytes, everySecs *int, match string, mute *bool, every string) (told string) {
	if everyBytes == nil && everySecs == nil && match == "" && mute == nil && every == "" {
		return ""
	}
	j.mu.Lock()
	if everyBytes != nil {
		j.mon.EveryBytes = max(*everyBytes, 0)
	}
	if everySecs != nil {
		s := max(*everySecs, 0)
		if s > 0 && s < minReportSecs {
			told = fmt.Sprintf("every_secs %d raised to %d, the least it may be: each report wakes you.", s, minReportSecs)
			s = minReportSecs
		}
		j.mon.EverySecs = s
	}
	if match != "" {
		re, err := regexp.Compile(match)
		if err != nil {
			j.mu.Unlock()
			return fmt.Sprintf("ERROR: match %q is not a valid Go regex: %v", match, err)
		}
		j.mon.Match = re
	}
	if mute != nil {
		j.mon.Mute = *mute
	}
	if every != "" {
		d, err := time.ParseDuration(every)
		if err != nil {
			j.mu.Unlock()
			return fmt.Sprintf("ERROR: every %q is not a valid Go duration: %v", every, err)
		}
		j.mon.Every = d
		told = fmt.Sprintf("stat report every %s", d)
	}
	note := j.reportLocked(false)
	j.armReportLocked()
	j.mu.Unlock()
	if note != "" {
		j.sendReport(note)
	}
	h.jobsChanged() // muting/unmuting changes what the row says about itself
	return told
}
