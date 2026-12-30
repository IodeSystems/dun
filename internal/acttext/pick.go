package acttext

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/internal/findings"
	"github.com/iodesystems/dun/proto"
)

// The pick: one investigation's findings for the person, one box per
// finding with its fix and measure, and under each line its child's
// brief, indented (the desk folds it under the line).

// Pick is a finding's line in the pick as the person left it: ticked or
// not, its fix, its measure and its child's brief.
type Pick struct {
	Finding string
	Picked  bool
	Fix     string
	Measure string
	Brief   string
}

// briefPad leads each line of a pick's brief: the list item's content.
const briefPad = "  "

// PickText is the pick's text: the investigation and its folder (sub, what
// the approval is for), a box per finding, every one ticked, its brief
// (briefs, by finding) under it, then the evidence.
func PickText(inv proto.YourAsk, sub proto.AskSubject, briefs map[string]string) string {
	var b strings.Builder
	b.WriteString("# Pick fixes: " + inv.Words + "\n\n" + SubjectLines(sub) + "\n")
	b.WriteString("Untick a finding to leave it out ([x] picked, [ ] not), or fix its words, its measure or its brief in place. Approve starts an ask for each picked finding, its child given the brief under it; it is done when its measure passes.\n\n")
	for _, f := range inv.Findings {
		fmt.Fprintf(&b, "- [x] %s: %s | fix: %s | measure: `%s`\n", f.ID, f.Claim, f.Fix, f.Measure)
		if br := strings.TrimSpace(briefs[f.ID]); br != "" {
			b.WriteString("\n" + indent(br, briefPad) + "\n\n")
		}
	}
	b.WriteString("\n## Evidence\n\n")
	for _, f := range inv.Findings {
		fmt.Fprintf(&b, "- %s: %s\n", f.ID, strings.Join(f.Evidence, "; "))
	}
	b.WriteString("\nThe report: " + inv.Report + "\n")
	return b.String()
}

// pickLine is a finding's line in the pick.
var pickLine = regexp.MustCompile(`^[-*]\s+\[([ xX])\]\s+([Ff]\d+)\s*:\s*(.*)$`)

// ParsePicks is the pick's findings, as the person left them: ticked or
// not, its fix, its measure and its brief. The lines end at the first
// heading not indented.
func ParsePicks(text string) []Pick {
	var out []Pick
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		s := strings.TrimRight(lines[i], " \t")
		if strings.HasPrefix(s, "## ") {
			break
		}
		m := pickLine.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		p := Pick{Finding: strings.ToLower(m[2]), Picked: m[1] != " "}
		// The measure last, a command in backticks that may hold " | "
		// itself; the fix before it.
		head, measure, ok := cutLast(m[3], " | measure:")
		if ok {
			p.Measure = findings.Command(measure)
		}
		if _, fix, ok := strings.Cut(head, " | fix:"); ok {
			p.Fix = strings.TrimSpace(fix)
		}
		var next int
		p.Brief, next = under(lines, i, briefPad)
		i = next - 1
		out = append(out, p)
	}
	return out
}

// Picked is how many of picks are ticked.
func Picked(picks []Pick) int {
	n := 0
	for _, p := range picks {
		if p.Picked {
			n++
		}
	}
	return n
}

// cutLast is strings.Cut at sep's last place.
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// FixDoneWhen is a picked finding's ask's done when: the fix, then its
// measure in backticks, so the done check runs it (planfile.CheckCommand
// reads the first span in backticks: the fix's own backticks become ').
func FixDoneWhen(fix, measure string) string {
	return strings.ReplaceAll(fix, "`", "'") + "; `" + measure + "` passes"
}

// FixBrief is a finding's brief as the engine proposes it, before the F22
// check: the fix and its measure, the finding's claim and evidence.
func FixBrief(inv proto.YourAsk, folder string, f proto.Finding) string {
	return f.Fix + "\n\nDone when: " + FixDoneWhen(f.Fix, f.Measure) + "\nFolder: " + folder +
		"\n\nThe finding (" + f.ID + " of the investigation " + proto.KindAsk + ":" + inv.ID + ", " + inv.Words + "): " + f.Claim +
		"\nIts evidence:\n- " + strings.Join(f.Evidence, "\n- ")
}

// FixTask is a picked finding's child's task, as dund gives it: the fix
// and done when of the line approved, the folder, then the brief approved
// under it.
func FixTask(p Pick, inv proto.YourAsk, folder string) string {
	s := p.Fix + "\n\nDone when: " + FixDoneWhen(p.Fix, p.Measure) + "\nFolder: " + folder +
		"\n\nThe person picked " + p.Finding + " of the investigation " + proto.KindAsk + ":" + inv.ID + " (" + inv.Words + ") for a fix. Its measure, `" + p.Measure + "`, is the ask's done check: done is refused until it passes."
	if p.Brief != "" {
		s += "\n\nThe brief, as the person approved it:\n\n" + p.Brief
	}
	return s
}

// FixWords are a fix ask's words: the finding, the investigation, the fix.
func FixWords(p Pick, inv proto.YourAsk) string {
	return clip(p.Finding+" of "+inv.Words+": "+p.Fix, 300)
}

// clip is s cut to n bytes.
func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// CheckPicks refuses a pick text that lists a finding twice: the person
// would approve two fixes, or the second line would be dropped unread.
func CheckPicks(ps []Pick) error {
	seen := map[string]bool{}
	for _, p := range ps {
		id := strings.ToLower(p.Finding)
		if seen[id] {
			return fmt.Errorf("%s is listed twice", p.Finding)
		}
		seen[id] = true
	}
	return nil
}
