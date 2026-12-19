package acpgw

// The session review (docs/dun-acp.md "The session review"; Carl
// 2026-12-12: "a subagent to review the session for churn, hard won
// research, and propose changes to rules, documentation, and the project
// to make agents more efficient and obvious").
//
// What the reviews read (reviews.go runs them; reviewrun.go is their
// engine):
//
//   - the project review's instructions: the project's own when it has
//     them, the nearest folder up from the session's winning, and in each
//     folder .dun/session-review.md before a "## Session review" section in
//     AGENTS.md, then CLAUDE.md (the subprojects' lookup, nearestText);
//     else defaultProjectReview;
//   - the transcript: a compact rendering of the gateway's log
//     (transcriptBody) written to <home>/reviews/<agent>/, its path and
//     size; never the transcript itself in the prompt;
//   - the project's review log, .dun/reviews.log: its path and its last
//     reviewLogTail lines, so recurring task kinds show.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// reviewFile is a project's own review instructions, in a folder's .dun/.
	reviewFile = ".dun/session-review.md"
	// reviewSection is the heading of a project's review instructions in
	// AGENTS.md or CLAUDE.md.
	reviewSection = "session review"
	// reviewLog is the project's review log, one line per review.
	reviewLog = ".dun/reviews.log"
	// reviewLogTail is how many of its last lines the review is given.
	reviewLogTail = 50
)

// reviewInstructions is the review's instructions for a session in cwd,
// and the file they came from ("" for the default).
func reviewInstructions(cwd string) (string, string) {
	t, f := nearestText(cwd, string(filepath.Separator), func(d string) (string, string) {
		p := filepath.Join(d, reviewFile)
		if b, err := readHead(p, 1<<20); err == nil && strings.TrimSpace(string(b)) != "" {
			return strings.TrimSpace(string(b)), p
		}
		return sectionIn(d, func(text string) string { return headingSection(text, reviewSection) })
	})
	if t == "" {
		return defaultProjectReview, ""
	}
	return t, f
}

// headingSection is the text under text's heading named name (any level,
// case ignored) up to the next heading of its level or higher, trimmed;
// "" when there is none. Headings in fenced code do not count.
func headingSection(text, name string) string {
	fence := false
	level := 0
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = !fence
		}
		if m := headingRE.FindStringSubmatch(l); m != nil && !fence {
			n := len(m[1])
			if level > 0 && n <= level {
				break
			}
			if level == 0 && strings.EqualFold(strings.TrimSpace(m[2]), name) {
				level = n
				continue
			}
		}
		if level > 0 {
			out = append(out, l)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// reviewLogPath is the project's review log for a session in cwd: the
// nearest folder up with one, else the top of the git checkout cwd is in,
// else cwd. It may not exist yet: the review makes it.
func reviewLogPath(cwd string) string {
	cwd = filepath.Clean(cwd)
	if p, _ := nearestText(cwd, string(filepath.Separator), func(d string) (string, string) {
		p := filepath.Join(d, reviewLog)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, p
		}
		return "", ""
	}); p != "" {
		return p
	}
	if top, _ := nearestText(cwd, string(filepath.Separator), func(d string) (string, string) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d, d
		}
		return "", ""
	}); top != "" {
		return filepath.Join(top, reviewLog)
	}
	return filepath.Join(cwd, reviewLog)
}

// fileTail is file p's last n lines, "" when it cannot be read.
func fileTail(p string, n int) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	ls := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, "\n")
}

// writeReviewTranscript writes session sid's transcript, from its log, to
// <home>/reviews/<agent>/<sid>.md; its path, and its size in bytes and
// lines. "" when there is no log or nothing in it.
func (s *Server) writeReviewTranscript(a *Agent, sid string) (path string, size, lines int, err error) {
	saved, err := a.logs.read(sid)
	if err != nil || saved == nil {
		return "", 0, 0, err
	}
	body := transcriptBody(saved.log)
	if body == "" {
		return "", 0, 0, nil
	}
	path = filepath.Join(s.Home, "reviews", a.Name, strings.TrimSuffix(logFileName(sid), ".jsonl")+".md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", 0, 0, err
	}
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
		return "", 0, 0, err
	}
	return path, len(body) + 1, strings.Count(body, "\n") + 1, nil
}

// sizeText is a size for a person: "812 B", "14 KB", "3.2 MB".
func sizeText(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", n>>10)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
}
