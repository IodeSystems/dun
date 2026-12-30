// Package acttext is the texts the person approves that dund makes acts
// of (docs/notes/improve-process.md "What is trusted"): an investigation's
// pick, a lesson's rule change and a meeting's intake list. The engine
// writes each text when it proposes; dund parses the version the person
// was shown, after their approval, and makes one act per line. Every input
// of an act is in the text, so the hash the person approves covers it.
package acttext

import (
	"strings"

	"github.com/iodesystems/dun/proto"
)

// SubjectLines name an ask's subject in its text: the item and its folder.
func SubjectLines(sub proto.AskSubject) string {
	return "Item: " + proto.KindAsk + ":" + sub.Item + "\nFolder: " + sub.Folder + "\n"
}

// Tail is dund's last part of a child's first message: how it closes its
// ask id. An investigation's result is a report in the findings format.
func Tail(id string, investigation bool, format string) string {
	if investigation {
		return "\n\nIt is an investigation: its result is a report, a file, with its findings in this form: " + format +
			". When it is written: dunctl asks set " + id + " --state done --report <file> --resolution \"<the findings, in a line>\"."
	}
	return "\n\nIt is the person's ask " + id + ": move it as the work goes (dunctl asks set " + id + " --state working --progress …), and set it done with its --evidence when its done when holds."
}

// indent is s with each line led by pad (a blank line stays blank).
func indent(s, pad string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			lines[i] = pad + l
		} else {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

// under reads the lines after a list line, from lines[i+1]: the block
// indented under it (at least pad), its text dedented, and the index of
// the first line past it. A blank line is in the block only when an
// indented line follows it.
func under(lines []string, i int, pad string) (string, int) {
	var out []string
	j := i + 1
	end := j
	for ; j < len(lines); j++ {
		l := lines[j]
		if strings.TrimSpace(l) == "" {
			out = append(out, "")
			continue
		}
		if !strings.HasPrefix(l, pad) {
			break
		}
		out = append(out, strings.TrimPrefix(l, pad))
		end = j + 1
	}
	out = out[:min(len(out), end-(i+1))]
	return strings.TrimSpace(strings.Join(out, "\n")), end
}
