// Package findings is an investigation's findings (docs/product.md F20;
// docs/notes/improve-process.md): the format of a report's findings, read
// by dund's Your asks store when --report closes an investigation.
package findings

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// Format is the findings format, as a refusal names it.
const Format = "a report's findings: one heading per finding, `### f1: <claim>`, then its lines: " +
	"`evidence: <a path, a command and its output, or a link>` (one or more), " +
	"`fix: <the suggested fix>`, " +
	"`measure: ` and a command in backticks (it prints a number, or passes or fails; it runs again when the fix is done), " +
	"and `lesson: <slug>` (optional: a short key, the same in every report that finds it)"

// fileMax is the most of a report read.
const fileMax = 256 << 10

// head is a finding's heading: "### f1: <claim>" (any level from ##).
var head = regexp.MustCompile(`^#{2,6}\s+([Ff]\d+)\s*[:.]\s*(.*)$`)

// slugRe is a lesson's key.
var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// Max is the most findings one report has: each is a line the person
// reads on the pick, an ask and a child when picked.
const Max = 20

// Parse reads the findings in a report's text: none, or one that lacks a
// part, is an error that names it and the format.
func Parse(text string) ([]proto.Finding, error) {
	var out []proto.Finding
	var cur *proto.Finding
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if m := head.FindStringSubmatch(s); m != nil {
			out = append(out, proto.Finding{ID: strings.ToLower(m[1]), Claim: strings.TrimSpace(m[2])})
			cur = &out[len(out)-1]
			continue
		}
		if strings.HasPrefix(s, "#") {
			cur = nil // another section: its lines are not the finding's
			continue
		}
		if cur == nil {
			continue
		}
		s = strings.TrimSpace(strings.TrimLeft(s, "-*"))
		k, v, ok := strings.Cut(s, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "evidence":
			if v != "" {
				cur.Evidence = append(cur.Evidence, v)
			}
		case "fix":
			cur.Fix = v
		case "measure":
			cur.Measure = Command(v)
		case "lesson":
			cur.Lesson = strings.ToLower(v)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no findings: " + Format)
	}
	if len(out) > Max {
		return nil, fmt.Errorf("%d findings, more than %d: keep the %d that matter most, and the rest in the report's prose", len(out), Max, Max)
	}
	seen := map[string]bool{}
	var errs []error
	for _, f := range out {
		var miss []string
		if f.Claim == "" {
			miss = append(miss, "its claim")
		}
		if len(f.Evidence) == 0 {
			miss = append(miss, "evidence")
		}
		if f.Fix == "" {
			miss = append(miss, "a fix")
		}
		if f.Measure == "" {
			miss = append(miss, "a measure (a command in backticks)")
		}
		if len(miss) > 0 {
			errs = append(errs, fmt.Errorf("finding %s lacks %s", f.ID, strings.Join(miss, ", ")))
		}
		if f.Lesson != "" && !slugRe.MatchString(f.Lesson) {
			errs = append(errs, fmt.Errorf("finding %s: lesson %q is not a slug (a-z, 0-9 and -)", f.ID, f.Lesson))
		}
		if seen[f.ID] {
			errs = append(errs, fmt.Errorf("finding %s is there twice", f.ID))
		}
		seen[f.ID] = true
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("%w\n%s", err, Format)
	}
	return out, nil
}

// ParseFile is Parse of the report at path.
func ParseFile(path string) ([]proto.Finding, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) > fileMax {
		b = b[:fileMax]
	}
	return Parse(string(b))
}

// Command is a measure's command: the first backticked span, else "".
func Command(v string) string {
	_, rest, ok := strings.Cut(v, "`")
	if !ok {
		return ""
	}
	cmd, _, ok := strings.Cut(rest, "`")
	if !ok {
		return ""
	}
	return strings.TrimSpace(cmd)
}

// NoticeEvent is the event of dund's notice to an investigation's session
// ("[dun] findings by dun"): its body is PickLine and DoneLine lines.
const NoticeEvent = "findings"

// PickLine is the notice's line for investigation id, set done with n
// findings: its session lists them for the person to pick.
func PickLine(id string, n int) string {
	return fmt.Sprintf("ask:%s has %d findings: dun lists them for the person to pick.", id, n)
}

// pickRe reads a PickLine.
var pickRe = regexp.MustCompile(`^ask:(\S+) has \d+ findings: `)

// Picks are the investigations a notice's text names in its PickLines.
func Picks(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if m := pickRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// IsNotice is whether line is the head of dund's findings notice.
func IsNotice(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "[dun] "+NoticeEvent+" by ")
}

// numRe is a number in a measure's output.
var numRe = regexp.MustCompile(`-?\d+(?:\.\d+)?`)

// Reading is a measure's run as a "what moved" side reads it: the last
// number in its output's last line, else "pass" or "fail" by its exit.
func Reading(output string, passed bool) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		if ns := numRe.FindAllString(last, -1); len(ns) > 0 {
			return ns[len(ns)-1]
		}
	}
	if passed {
		return "pass"
	}
	return "fail"
}

// MoveLine is a finding's "what moved" line: "f1: 2 → 1, pass"; before the
// fix's done, "f1: 2 before the fix".
func MoveLine(m proto.FindingMove) string {
	if m.After == "" {
		return m.Finding + ": " + nameOr(m.Before, "?") + " before the fix"
	}
	v := "fail"
	if m.Pass {
		v = "pass"
	}
	return m.Finding + ": " + nameOr(m.Before, "?") + " → " + m.After + ", " + v
}

func nameOr(s, or string) string {
	if s == "" {
		return or
	}
	return s
}

// DoneLine is dund's notice line for fix, the ask of investigation inv's
// finding f, set done: its session runs the measure again.
func DoneLine(fix, inv, f string) string {
	return "ask:" + fix + " is done, the fix of ask:" + inv + " " + f + ": dun runs its measure again."
}

// doneRe reads a DoneLine.
var doneRe = regexp.MustCompile(`^ask:(\S+) is done, the fix of `)

// Dones are the fixes a notice's text names in its DoneLines.
func Dones(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if m := doneRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}
