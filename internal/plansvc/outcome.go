package plansvc

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/proto"
)

// A step's report's outcome (proto.StepOutcome) is kept beside its report:
// <step>.report.md's <step>.outcome.json, written by the harness when it
// saves the report and at each check of done when; read by the listing
// (OpenPlanStep Summary, Check), so the listing carries a line, not the
// report.

const (
	reportSuffix  = ".report.md"
	outcomeSuffix = ".outcome.json"
)

// OutcomePath is the outcome file beside report ("" when report is not a
// step's report).
func OutcomePath(report string) string {
	if !strings.HasSuffix(report, reportSuffix) {
		return ""
	}
	return strings.TrimSuffix(report, reportSuffix) + outcomeSuffix
}

// ReadOutcome is the outcome kept beside report (false: none).
func ReadOutcome(report string) (proto.StepOutcome, bool) {
	var o proto.StepOutcome
	p := OutcomePath(report)
	if p == "" {
		return o, false
	}
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &o) != nil {
		return proto.StepOutcome{}, false
	}
	return o, true
}

// WriteOutcome keeps o beside report.
func WriteOutcome(report string, o proto.StepOutcome) error {
	p := OutcomePath(report)
	if p == "" {
		return nil
	}
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(p, b, 0o644)
}

// ReportSummary is a report's resolution line: its first line that is not
// blank, a heading's marks off; "" when it starts with its closing block.
func ReportSummary(report string) string {
	for _, l := range strings.Split(report, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "```") {
			return ""
		}
		l = strings.TrimSpace(strings.TrimLeft(l, "#"))
		if r := []rune(l); len(r) > 200 {
			l = string(r[:200]) + "…"
		}
		return l
	}
	return ""
}
