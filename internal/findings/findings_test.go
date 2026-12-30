package findings

import (
	"fmt"
	"strings"
	"testing"
)

const report = "# Refunds doubled\n\nThe batch job ran twice.\n\n## Findings\n\n" +
	"### f1: the refund job runs twice a night\n" +
	"- evidence: `crontab -l` → two lines for refund.sh\n" +
	"- evidence: logs/refund-2026-12-03.log\n" +
	"- fix: drop the second cron line\n" +
	"- measure: `grep -c refund.sh crontab.txt`\n" +
	"- lesson: duplicate-cron\n\n" +
	"### F2. no test covers a refund's idempotency\n" +
	"evidence: https://ci.example/run/7\n" +
	"fix: a test that runs the job twice\n" +
	"measure: `go test ./refund/ -run Twice`\n\n" +
	"## Next\n\n- fix: not a finding's line\n"

// The format parsed: each finding's parts, a section after them not read.
func TestParse_TheFormat(t *testing.T) {
	fs, err := Parse(report)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 2 {
		t.Fatalf("%d findings: %+v", len(fs), fs)
	}
	f1, f2 := fs[0], fs[1]
	if f1.ID != "f1" || f1.Claim != "the refund job runs twice a night" || len(f1.Evidence) != 2 || f1.Fix != "drop the second cron line" ||
		f1.Measure != "grep -c refund.sh crontab.txt" || f1.Lesson != "duplicate-cron" {
		t.Errorf("f1: %+v", f1)
	}
	if f2.ID != "f2" || f2.Measure != "go test ./refund/ -run Twice" || f2.Fix != "a test that runs the job twice" || f2.Lesson != "" {
		t.Errorf("f2: %+v", f2)
	}
}

// The format refused: no findings, or a finding that lacks a part, names
// the format.
func TestParse_Refused(t *testing.T) {
	for name, text := range map[string]string{
		"no findings":  "# Refunds\n\nThe batch job ran twice.\n",
		"no measure":   "### f1: x\nevidence: a\nfix: b\nmeasure: run the tests\n",
		"no evidence":  "### f1: x\nfix: b\nmeasure: `true`\n",
		"a bad lesson": "### f1: x\nevidence: a\nfix: b\nmeasure: `true`\nlesson: Two Words\n",
		"an id twice":  "### f1: x\nevidence: a\nfix: b\nmeasure: `true`\n### f1: y\nevidence: a\nfix: b\nmeasure: `true`\n",
	} {
		if _, err := Parse(text); err == nil || !strings.Contains(err.Error(), "### f1: <claim>") {
			t.Errorf("%s: %v", name, err)
		}
	}
	var b strings.Builder
	for i := 1; i <= Max+1; i++ {
		fmt.Fprintf(&b, "### f%d: x\nevidence: a\nfix: b\nmeasure: `true`\n", i)
	}
	if _, err := Parse(b.String()); err == nil || !strings.Contains(err.Error(), "21 findings, more than 20") {
		t.Errorf("21 findings: %v", err)
	}
}

// A measure's reading: the last number of its last line, else its exit.
func TestReading(t *testing.T) {
	for _, c := range []struct {
		out  string
		pass bool
		want string
	}{{"2\n", true, "2"}, {"ok  \tpkg\t0.3s\n", true, "0.3"}, {"PASS\n", true, "pass"}, {"", false, "fail"}, {"lines: 12 of 40\nleft 7", false, "7"}} {
		if got := Reading(c.out, c.pass); got != c.want {
			t.Errorf("Reading(%q, %v) = %q, want %q", c.out, c.pass, got, c.want)
		}
	}
}
