package harness

import (
	"fmt"
	"regexp"
	"time"
)

// A background job's monitor (dunctl bash monitor, leanls.go): its
// report thresholds and mute.

// tuneJob applies the monitor settings given. It returns what the model is
// told about a setting it did not get as asked: every_secs under
// minReportSecs is raised to it, an invalid match regex is refused.
func tuneJob(h *Harness, j *bgJob, everyBytes, everySecs *int, match, ignore string, mute *bool, every string) (told string) {
	if everyBytes == nil && everySecs == nil && match == "" && ignore == "" && mute == nil && every == "" {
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
	if ignore != "" {
		re, err := regexp.Compile(ignore)
		if err != nil {
			j.mu.Unlock()
			return fmt.Sprintf("ERROR: ignore %q is not a valid Go regex: %v", ignore, err)
		}
		j.mon.Ignore = re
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
