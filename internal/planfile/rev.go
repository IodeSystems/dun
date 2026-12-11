package planfile

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Revisions (docs/sessions.md "Revisions"). Each step carries a rev in the
// store (Node.Meta["rev"], not in the file): the plan's rev at which its
// section last changed. The plan's rev is the largest step rev, and the file
// shows it in one comment line after the header (RevLine). A whole text
// whose rev line is older than the store's is checked against the steps
// changed since (Stale), so a write made from an old read does not undo
// them.

// MetaRev is the step's revision in Node.Meta.
const MetaRev = "rev"

// StepRev is n's revision (0: none yet).
func StepRev(n *taskgraph.Node) int {
	v, _ := strconv.Atoi(meta(n, MetaRev))
	return v
}

// Rev is the plan's revision: its largest step rev.
func Rev(g *taskgraph.Graph) int {
	r := 0
	if g == nil {
		return 0
	}
	for _, n := range g.Nodes {
		r = max(r, StepRev(n))
	}
	return r
}

// Stamp gives each step of next that is new, or whose section differs from
// stored's, the revision Rev(stored)+1; the others keep stored's.
func Stamp(stored, next *taskgraph.Graph) {
	if next == nil {
		return
	}
	rev := strconv.Itoa(Rev(stored) + 1)
	for _, n := range next.Nodes {
		var s *taskgraph.Node
		if stored != nil {
			s = stored.Get(n.ID)
		}
		switch {
		case s == nil:
			SetMeta(n, MetaRev, rev)
		case Section(stored, n.ID) != Section(next, n.ID):
			SetMeta(n, MetaRev, rev)
		default:
			SetMeta(n, MetaRev, meta(s, MetaRev))
		}
	}
}

// RevLine is the file's line for revision rev.
func RevLine(rev int) string {
	return fmt.Sprintf("<!-- rev %d: the plan's revision (dun's). Keep this line in a whole-file write. -->", rev)
}

var revLine = regexp.MustCompile(`^<!-- rev (\d+)\b.*-->\s*$`)

// TextRev is the rev line's revision in text, before the first step; false
// when there is none.
func TextRev(text string) (int, bool) {
	lines := strings.Split(text, "\n")
	if i := revAt(lines); i >= 0 {
		v, err := strconv.Atoi(revLine.FindStringSubmatch(strings.TrimSpace(lines[i]))[1])
		return v, err == nil
	}
	return 0, false
}

// revAt is the rev line's index in lines (-1 none): a line of its own before
// the first step, outside a comment of several lines (the header's example
// heading is not a step).
func revAt(lines []string) int {
	comment := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case comment:
			comment = !strings.Contains(t, "-->")
		case revLine.MatchString(t):
			return i
		case strings.HasPrefix(t, "<!--"):
			comment = !strings.Contains(t, "-->")
		case stepHead.MatchString(l):
			return -1
		}
	}
	return -1
}

// SetRev is text with its rev line saying rev: the line replaced, or put
// after the header (at the top without one). rev 0 takes the line out.
func SetRev(text string, rev int) string {
	lines := strings.Split(text, "\n")
	if i := revAt(lines); i >= 0 {
		if rev == 0 {
			return strings.Join(append(lines[:i:i], lines[i+1:]...), "\n")
		}
		lines[i] = RevLine(rev)
		return strings.Join(lines, "\n")
	}
	if rev == 0 {
		return text
	}
	if rest, ok := strings.CutPrefix(text, Header); ok {
		return Header + RevLine(rev) + "\n" + rest
	}
	return RevLine(rev) + "\n" + text
}

// staleMax bounds the lines of a Stale message's diff.
const staleMax = 40

// Stale is why text, parsed (and merged) as next, may not replace stored:
// its rev line is older than stored's, and a step changed since then is not
// in next as it is now (the text would undo or contradict that change). The
// message has a short diff of each such step: "-" the text's line, "+" the
// store's. "" when the text has no rev line, is current, or holds every
// changed step as it is now.
func Stale(stored, next *taskgraph.Graph, text string) string {
	base, ok := TextRev(text)
	now := Rev(stored)
	if !ok || base >= now || stored == nil || next == nil {
		return ""
	}
	var b strings.Builder
	lines := 0
	for _, s := range stored.Nodes {
		if StepRev(s) <= base {
			continue
		}
		cur, mine := Section(stored, s.ID), Section(next, s.ID)
		if cur == mine {
			continue
		}
		fmt.Fprintf(&b, "step %s (rev %d):\n", s.ID, StepRev(s))
		for _, d := range LineDiff(mine, cur) {
			if lines == staleMax {
				b.WriteString("…\n")
				break
			}
			b.WriteString(d + "\n")
			lines++
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return fmt.Sprintf("the plan changed after your text's rev %d (it is rev %d now), and your text would undo these changes "+
		"(- your text, + the plan now):\n%sRead the plan again and make the write again, or write one step (write with section or old/new).",
		base, now, b.String())
}

// LineDiff is the lines that differ between a and b: "- " a line only in a,
// "+ " one only in b, in order (a longest common subsequence of lines).
func LineDiff(a, b string) []string {
	x, y := splitLines(a), splitLines(b)
	// lcs[i][j]: the common subsequence's length of x[i:] and y[j:].
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			i, j = i+1, j+1
		case i < len(x) && (j == len(y) || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, "- "+x[i])
			i++
		default:
			out = append(out, "+ "+y[j])
			j++
		}
	}
	return out
}

func splitLines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
