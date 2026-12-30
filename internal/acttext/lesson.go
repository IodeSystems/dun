package acttext

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// A lesson's rule change: a lesson found in two investigations, proposed
// as one line added to a rule file under the investigation's folder.

// LessonArtifact is a lesson's proposal's artifact name; LessonKey is the
// key in such a name ("" another name).
func LessonArtifact(key string) string { return "lesson-" + key + ".md" }

func LessonKey(name string) string {
	if !strings.HasPrefix(name, "lesson-") || !strings.HasSuffix(name, ".md") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(name, "lesson-"), ".md")
}

// LessonText is the proposal's text: the investigation and its folder
// (what the approval is for), the lesson, both findings, the rule file and
// the rule.
func LessonText(inv proto.YourAsk, sub proto.AskSubject, file string, f proto.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# A lesson found twice: %s\n\n%s\n", f.Lesson, SubjectLines(sub))
	fmt.Fprintf(&b, "- %s %s: %s (fix: %s)\n", f.Seen.Item, f.Seen.Finding, f.Seen.Claim, f.Seen.Fix)
	fmt.Fprintf(&b, "- %s:%s %s: %s (fix: %s)\n\n", proto.KindAsk, inv.ID, f.ID, f.Claim, f.Fix)
	fmt.Fprintf(&b, "The rule file: %s\n\n", filepath.Join(sub.Folder, file))
	fmt.Fprintf(&b, "The rule, added to it:\n\n- %s: %s. Found twice (%s %s, %s:%s %s).\n", f.Lesson, f.Fix, f.Seen.Item, f.Seen.Finding, proto.KindAsk, inv.ID, f.ID)
	return b.String()
}

// LessonParts reads a lesson's text as the person left it: the rule file
// and the rule line, the first line after "The rule, added to it:".
func LessonParts(text string) (file, line string) {
	after := false
	for _, s := range strings.Split(text, "\n") {
		t := strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(t, "The rule file:"):
			file = filepath.Clean(strings.TrimSpace(strings.TrimPrefix(t, "The rule file:")))
		case strings.HasPrefix(t, "The rule, added to it:"):
			after = true
		case after && t != "":
			return file, t
		}
	}
	return file, ""
}

// ParseLesson is the rule file and line of a lesson's text, approved for
// folder: a line with no backtick (it would end the check's command), the
// file under folder with no symlink on its path (the person never approves
// a write through a link).
func ParseLesson(text, folder string) (file, line string, err error) {
	file, line = LessonParts(text)
	folder = filepath.Clean(folder)
	rel, rerr := filepath.Rel(folder, file)
	switch {
	case line == "":
		return "", "", errors.New("the text approved has no rule line")
	case strings.Contains(line, "`"):
		return "", "", errors.New("the rule line has a backtick: a check in backticks cannot hold it")
	case !filepath.IsAbs(file) || rerr != nil || rel == "." || strings.HasPrefix(rel, ".."):
		return "", "", fmt.Errorf("%s is not under %s", file, folder)
	}
	if l := LinkUnder(folder, rel); l != "" {
		return "", "", fmt.Errorf("%s is a symlink: no rule is written through a link", l)
	}
	return file, line, nil
}

// LinkUnder is the first part of rel's path under folder that is a
// symlink (Lstat each; a part not there yet is none), "" none.
func LinkUnder(folder, rel string) string {
	cur := folder
	for _, part := range strings.Split(filepath.Clean(rel), string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return ""
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return cur
		}
	}
	return ""
}

// RuleDoneWhen is a lesson's fix's done when: the line in the file, by
// grep, in backticks so the done check runs it.
func RuleDoneWhen(file, line string) string {
	return "`grep -qxF " + ShQuote(line) + " " + ShQuote(file) + "`"
}

// ShQuote is s in single quotes for a shell.
func ShQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// RuleWords are a lesson's fix ask's words.
func RuleWords(key, line string) string { return clip("rule "+key+": "+line, 300) }

// RuleTask is a lesson's fix child's task: the line, the file, its done
// when. Its child writes the file through its own tools; the grep checks.
func RuleTask(key, file, line, folder string, inv proto.YourAsk) string {
	return "Add this line, exactly, as its own line, to " + file + ":\n\n" + line +
		"\n\nDone when: " + RuleDoneWhen(file, line) + "\nFolder: " + folder +
		"\n\nThe person approved this rule (the lesson " + key + ", found twice; " + proto.KindAsk + ":" + inv.ID + "). Change nothing else in the file."
}
