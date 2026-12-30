package acttext

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// The intake list (docs/notes/intake.md): a meeting's obligations, one
// numbered line each, "<kind> <target> | <title> | done when: <check>",
// and under a new or investigate line its child's brief, indented (the
// desk folds it under the line). The kinds are the acts' (proto.ActExtend,
// ActRefine, ActNew, ActInvestigate).

// Line is one obligation: its kind, its target (an ask's address, or a
// folder), its title and done when; Owner is dun's (the session that owns
// it), Fix why it cannot start as written ("" it can), Brief its child's
// brief (a new or investigate line's).
type Line struct {
	Kind, Target, Title, DoneWhen string
	Owner, Fix                    string
	Brief                         string
}

// NotesHead starts the list's notes: nothing after it is a line.
const NotesHead = "## Notes"

// lineBriefPad leads each line of an intake line's brief: past "10. ".
const lineBriefPad = "    "

// ParseIntakeLine reads "<kind> <target> | <title> | done when: <check>"
// (and dun's "| owner: …" and "| fix: …", which it sets again); ok false
// for a line of another shape.
func ParseIntakeLine(s string) (Line, bool) {
	parts := strings.Split(s, "|")
	if len(parts) < 2 {
		return Line{}, false
	}
	kt := strings.Fields(parts[0])
	if len(kt) == 0 {
		return Line{}, false
	}
	l := Line{Kind: strings.ToLower(kt[0]), Target: strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(parts[0]), kt[0])), Title: strings.TrimSpace(parts[1])}
	for _, p := range parts[2:] {
		p = strings.TrimSpace(p)
		k, v, _ := strings.Cut(p, ":")
		if strings.EqualFold(strings.TrimSpace(k), "done when") {
			l.DoneWhen = strings.TrimSpace(v)
		}
	}
	return l, true
}

// numbered is a list line: "3. …".
var numbered = regexp.MustCompile(`^\d+\.\s+(.*)$`)

// ParseIntakeFile is the list's lines as the person left them, each with
// the brief under it.
func ParseIntakeFile(text string) []Line {
	var out []Line
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		s := lines[i]
		if strings.HasPrefix(s, NotesHead) {
			break
		}
		m := numbered.FindStringSubmatch(strings.TrimRight(s, " \t"))
		if m == nil {
			continue
		}
		l, ok := ParseIntakeLine(m[1])
		if !ok {
			l = Line{Title: strings.TrimSpace(m[1]), Fix: "not a line of the list: <kind> <target> | <title> | done when: <check>"}
		}
		var next int
		l.Brief, next = under(lines, i, lineBriefPad)
		i = next - 1
		out = append(out, l)
	}
	return out
}

// ExpandFolder is a folder as typed: ~ is the home folder.
func ExpandFolder(s string) string {
	s = strings.TrimSpace(s)
	if s == "~" || strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(s, "~"))
		}
	}
	return s
}

// RootOf is the session an ask is tied to: its chain's last, else the
// session it was heard in (docs/notes/coordinators-and-asks.md).
func RootOf(it proto.YourAsk) string {
	if n := len(it.Chain); n > 0 {
		return it.Chain[n-1]
	}
	return it.Session
}

// AskOf is target's ask in open: ya3 or ask:ya3.
func AskOf(target string, open []proto.YourAsk) (proto.YourAsk, bool) {
	id := strings.TrimPrefix(strings.TrimSpace(target), proto.KindAsk+":")
	for _, it := range open {
		if it.ID == id {
			return it, true
		}
	}
	return proto.YourAsk{}, false
}

// Resolve sets each line's owner, or why it cannot start: an ask's owner
// is its root session; a new or investigate line's is self, which spawns
// it.
func Resolve(lines []Line, open []proto.YourAsk, self string) []Line {
	for i := range lines {
		l := &lines[i]
		if l.Fix != "" && l.Kind == "" {
			continue
		}
		l.Owner, l.Fix = "", ""
		switch l.Kind {
		case proto.ActExtend, proto.ActRefine:
			it, ok := AskOf(l.Target, open)
			if !ok {
				l.Fix = "no open ask " + l.Target + ": name one (dunctl asks ls --all), or make it new <folder>"
				break
			}
			l.Target, l.Owner = proto.KindAsk+":"+it.ID, RootOf(it)
		case proto.ActNew, proto.ActInvestigate:
			if f := ExpandFolder(l.Target); filepath.IsAbs(f) {
				l.Target, l.Owner = filepath.Clean(f), self
			} else {
				l.Fix = "a folder, as an absolute path or ~/…"
			}
			if l.Kind == proto.ActInvestigate {
				l.DoneWhen = proto.ReportDoneWhen
			}
		default:
			l.Fix = "the kind: extend, refine, new or investigate"
		}
		if l.Fix == "" && l.Title == "" {
			l.Fix = "a title"
		}
		if l.Fix == "" && l.DoneWhen == "" {
			l.Fix = "a done when"
		}
	}
	return lines
}

// Text is the line as the list shows it, its brief left out.
func (l Line) Text(self string) string {
	s := strings.TrimSpace(l.Kind+" "+l.Target) + " | " + l.Title + " | done when: " + l.DoneWhen
	switch {
	case l.Fix != "":
		s += " | fix: " + l.Fix
	case l.Owner == self:
		s += " | owner: this session (" + self + ")"
	case l.Owner != "":
		s += " | owner: " + l.Owner
	}
	return s
}

// Spawns: the line starts a child (new, investigate).
func (l Line) Spawns() bool { return l.Kind == proto.ActNew || l.Kind == proto.ActInvestigate }

// IntakeText is the list: the meeting it is for (sub), the lines, each
// child's brief under its line, how to fix them, the notes.
func IntakeText(sub proto.AskSubject, meeting string, lines []Line, notes, self string) string {
	var b strings.Builder
	b.WriteString("# Intake: " + meeting + "\n\n" + SubjectLines(sub) + "\n")
	b.WriteString("Fix a line in place: its words, its target (a move: an ask, or a folder), its brief, or delete it (a drop). Approve starts the list as it is then.\n\n")
	for i, l := range lines {
		fmt.Fprintf(&b, "%d. %s\n", i+1, l.Text(self))
		if br := strings.TrimSpace(l.Brief); br != "" && l.Spawns() {
			b.WriteString("\n" + indent(br, lineBriefPad) + "\n\n")
		}
	}
	b.WriteString("\n" + NotesHead + "\n\n" + notes + "\n")
	return b.String()
}

// IntakeBrief is a new or investigate line's brief as the engine proposes
// it, before the F22 check: the line, with the notes it came from.
func IntakeBrief(meeting, notes string, l Line) string {
	if len(notes) > 4<<10 {
		notes = notes[:4<<10] + "…"
	}
	return l.Title + "\n\nDone when: " + l.DoneWhen + "\nFolder: " + l.Target +
		"\n\nFrom the meeting " + strconv.Quote(meeting) + ", whose list the person approved. The notes:\n\n" + notes
}

// IntakeTask is a new or investigate line's child's task, as dund gives
// it: the line approved, then the brief under it.
func IntakeTask(meeting string, l Line) string {
	s := l.Title + "\n\nDone when: " + l.DoneWhen + "\nFolder: " + l.Target +
		"\n\nFrom the meeting " + strconv.Quote(meeting) + ", whose list the person approved."
	if l.Brief != "" {
		s += "\n\nThe brief, as the person approved it:\n\n" + l.Brief
	}
	return s
}

// IntakeDelta is an extend or refine line's words to its ask's session.
func IntakeDelta(meeting string, l Line) string {
	return fmt.Sprintf("From the meeting %q, which the person approved as a list: %s %s: %s. Done when: %s.",
		meeting, l.Kind, l.Target, l.Title, l.DoneWhen)
}
