package acpgw

// The session review (docs/dun-acp.md "The session review"; Carl
// 2026-12-12: "a subagent to review the session for churn, hard won
// research, and propose changes to rules, documentation, and the project
// to make agents more efficient and obvious").
//
// Closing a session with review ticked (archive.go) starts a new session
// with the same agent in the same folder, titled "Review: <name>" and
// marked as a review of the closed one (archive.json's reviews, and
// _dunacp/session_mark's reviewOf), so it is never nudged for a name.
// Its first prompt is the review's instructions, then the handoff:
//
//   - the instructions: the project's own when it has them, the nearest
//     folder up from the session's winning, and in each folder
//     .dun/session-review.md before a "## Session review" section in
//     AGENTS.md, then CLAUDE.md (the subprojects' lookup, nearestText);
//     else defaultReviewTemplate;
//   - the transcript: a compact rendering of the gateway's log (transcriptBody)
//     written to <home>/reviews/, its path and size, and the raw log's path;
//     never the transcript itself in the prompt;
//   - the project's review log, .dun/reviews.log: its path and its last
//     reviewLogTail lines, so recurring task kinds show.
//
// Then it is a session like any: its turn ends on the person, who answers
// "apply 1 and 3" or closes it.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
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

// defaultReviewTemplate is the review's instructions when the project has
// none of its own. docs/dun-acp.md "The session review" quotes it.
const defaultReviewTemplate = `Review the closed session below. Read its transcript first.

Identify:
1. The task kind, in a few generic words (for example "add a DB migration", "fix a flaky test").
2. Churn: repeated failures, re-discovery, wrong turns, and what caused each.
3. Hard-won research worth keeping.
4. Whether the project's rules, docs, helpers and tooling made this task easy and obvious for its complexity.

Read the review log first, and call out a task kind that recurs in it.

Then either propose numbered, concrete changes, or conclude that the project's resources were sufficient and efficient for this task and propose nothing. Proposals can be rules (AGENTS.md or CLAUDE.md), docs, a helper script or make target, or a fix in the project. Prefer a generic helper for the task kind over a one-off note: if the session had to work out how to do a kind of task, make that kind easy and obvious next time.

Do not edit anything yet. End your turn with the proposals and wait for the person to say which to apply ("apply 1 and 3"). Then apply those on a new git branch named review/<short-name>, and commit.

At the end, append one line to the review log: the date, the task kind, the verdict (sufficient or improved), and the titles of the applied proposals, or "none". For example:
2026-12-12 | add a DB migration | improved | make migration target; AGENTS.md migration rule`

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
		return defaultReviewTemplate, ""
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

// reviewPrompt is the review's first prompt: its instructions (from file,
// "" for the default) and the handoff.
func (s *Server) reviewPrompt(a *Agent, sid, title, cwd string) (instr, from, handoff string) {
	instr, from = reviewInstructions(cwd)
	var b strings.Builder
	fmt.Fprintf(&b, "The closed session: %q (%s, id %s), in %s.\n", title, a.Name, sid, cwd)
	if a.logs.on() {
		if fi, err := os.Stat(a.logs.path(sid)); err == nil {
			fmt.Fprintf(&b, "Its raw log (JSON lines of ACP messages, %s): %s\n", sizeText(fi.Size()), a.logs.path(sid))
		}
	}
	switch p, size, n, err := s.writeReviewTranscript(a, sid); {
	case err != nil:
		fmt.Fprintf(&b, "Its transcript could not be written: %v.\n", err)
	case p == "":
		b.WriteString("The gateway has no transcript of it: read the agent's own record of the session if you can.\n")
	default:
		fmt.Fprintf(&b, "Its transcript (the person's and the agent's messages and the tool calls; no thoughts or tool output; %s, %d lines): %s\n", sizeText(int64(size)), n, p)
		b.WriteString("Read it from the file; it is not pasted here.\n")
	}
	lp := reviewLogPath(cwd)
	if tail := fileTail(lp, reviewLogTail); tail != "" {
		fmt.Fprintf(&b, "\nThe project's review log, %s, its last lines:\n\n%s\n", lp, tail)
	} else {
		fmt.Fprintf(&b, "\nThe project's review log, %s, is empty or not made yet: this is its first review. Make it when you append your line.\n", lp)
	}
	return instr, from, b.String()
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

// startReview starts the review of session sid (named title, in cwd): a
// new session of a's there, titled and marked before its first prompt
// goes. Its id and title.
func (s *Server) startReview(ctx context.Context, a *Agent, sid, title, cwd string) (string, string, error) {
	instr, from, handoff := s.reviewPrompt(a, sid, title, cwd)
	rt := titleOfArg("Review: " + title)
	src := "the default review"
	if from != "" {
		src = from
	}
	head := fmt.Sprintf("[Session review instructions (%s), from dun-acp for the person, who closed the session %q and asked for its review.]", src, title)
	blocks := []json.RawMessage{instrPromptBlock("review", title, from, head, instr), textBlock(handoff)}
	ctx, cancel := context.WithTimeout(ctx, initTimeout+10*time.Second)
	defer cancel()
	rsid, err := a.startPrompted(ctx, cwd, blocks, func(rsid string) {
		_ = s.marks.setReview(a.Name, rsid, sid)
		a.markReview(rsid, rt, sid)
	})
	if err != nil {
		return "", "", err
	}
	s.Logf("dun-acp: %s: review %s of session %s started", a.Name, rsid, sid)
	return rsid, rt, nil
}

// markReview titles review session rsid and marks it as sid's review, in
// its log and to its desks; it is never nudged for a name.
func (a *Agent) markReview(rsid, title, sid string) {
	_ = a.rename(rsid, title) // names.go: titled, so no nudge
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[rsid]; s != nil {
		s.nudged = true
		n := markNote(rsid, nil, sid)
		s.record(n)
		s.broadcast(n, nil)
	}
}
