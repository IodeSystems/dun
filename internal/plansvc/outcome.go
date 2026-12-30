package plansvc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/proto"
)

// A step's outcome (proto.StepOutcome) is kept in its plan's folder, the
// one its reports are in: <step>.outcome.json beside <step>.report.md.
// The harness writes it when it saves a report, at each check of done
// when, and when a step closes (the close's account, for a step with no
// report). The listing reads it (OpenPlanStep Summary, Check), so the
// listing carries a line, not the report.

const outcomeSuffix = ".outcome.json"

// OutcomeFile is step's outcome file in plan folder dir ("" no dir).
func OutcomeFile(dir, step string) string {
	if dir == "" || step == "" {
		return ""
	}
	return filepath.Join(dir, strings.ReplaceAll(step, "/", "_")+outcomeSuffix)
}

// ReadOutcome is step's outcome in dir (false: none).
func ReadOutcome(dir, step string) (proto.StepOutcome, bool) {
	var o proto.StepOutcome
	p := OutcomeFile(dir, step)
	if p == "" {
		return o, false
	}
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &o) != nil {
		return proto.StepOutcome{}, false
	}
	return o, true
}

// WriteOutcome keeps o as step's outcome in dir.
func WriteOutcome(dir, step string, o proto.StepOutcome) error {
	p := OutcomeFile(dir, step)
	if p == "" {
		return nil
	}
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fsutil.WriteAtomic(p, b, 0o644)
}

// ReportSummary is a report's resolution line: its first line that is not
// blank, a heading's marks off, cut to 200 runes; "" when it starts
// with its closing block.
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
