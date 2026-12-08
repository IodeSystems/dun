package tui

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/textfmt"
)

// A command in a notice opens as highlighted shell with its lines as written,
// through the same glamour renderer as a ```sh fence in a reply. The model's text
// is not touched: this is display only.

// shellMaxLines caps a command shown in a notice, so one cannot flood the
// conversation.
const shellMaxLines = 12

// shellBlock renders cmd as highlighted shell rows, at most shellMaxLines,
// each cut to w columns (w <= 0: not cut). Blank edge rows are dropped.
func shellBlock(cmd string, w int) []string {
	lines := strings.Split(strings.Trim(strings.ReplaceAll(cmd, "\r\n", "\n"), "\n"), "\n")
	more := 0
	if len(lines) > shellMaxLines {
		more = len(lines) - shellMaxLines
		lines = lines[:shellMaxLines]
	}
	widest := 0
	for _, l := range lines {
		widest = max(widest, ansi.StringWidth(l))
	}
	src := "```sh\n" + strings.Join(lines, "\n") + "\n```"
	rows := strings.Split(renderMarkdown(wideRenderer((widest+codeMargin+8+19)/20*20), src), "\n")
	for len(rows) > 0 && strings.TrimSpace(ansi.Strip(rows[0])) == "" {
		rows = rows[1:]
	}
	for len(rows) > 0 && strings.TrimSpace(ansi.Strip(rows[len(rows)-1])) == "" {
		rows = rows[:len(rows)-1]
	}
	for i, r := range rows {
		r = trimRightCells(r)
		if w > 0 && ansi.StringWidth(r) > w {
			r = ansi.Truncate(r, w, "…")
		}
		rows[i] = r
	}
	if more > 0 {
		rows = append(rows, StDim.Render(fmt.Sprintf("  … %d more lines", more)))
	}
	return rows
}

// noticeEntry is a notification for the conversation: one line, whatever came
// in, because a finished job's notice carries its output's tail and that used to
// flatten into a wall. Enter on it shows the rest: the command as shell rows, and
// the output with its lines as written.
func noticeEntry(text string, w int) convoEntry {
	e := noticeEntryAt(text, w)
	e.noticeSrc, e.noticeAt = text, w
	return e
}

// noticeEntryAt is noticeEntry's rows, cut for w columns.
func noticeEntryAt(text string, w int) convoEntry {
	// A finished job's notice, read by the harness that wrote it
	// (leanjobs.go ParseJobNotice).
	if n, ok := harness.ParseJobNotice(text); ok {
		cmd := strings.TrimSpace(n.Command)
		first, _, several := strings.Cut(cmd, "\n")
		line := n.Head + " " + n.Took + " · $ " + first
		if several {
			line += fmt.Sprintf(" (+%d lines)", strings.Count(cmd, "\n"))
		}
		out := []string{stNote.Render("🔔 " + n.Head + " " + n.Took)}
		out = append(out, shellBlock(n.Command, w)...)
		if rest := strings.TrimRight(n.Rest, "\n"); rest != "" {
			for _, l := range strings.Split(rest, "\n") {
				out = append(out, StDim.Render(l))
			}
		}
		return convoEntry{collapsed: noticeRow(line, w), full: strings.Join(out, "\n")}
	}
	first, _, several := strings.Cut(strings.TrimSpace(text), "\n")
	e := convoEntry{collapsed: noticeRow(first, w)}
	icon := noticeIcon(first)
	if several || (w > 0 && ansi.StringWidth(icon+" "+first) > w) {
		e.full = stNote.Render(icon + " " + strings.TrimSpace(text))
	}
	return e
}

// agentNoticeRe matches a notice about a sub-agent: "agent #34 …".
var agentNoticeRe = regexp.MustCompile(`^agent #\d+\b`)

// noticeIcon is a notice's leading icon: a robot for a sub-agent's notice
// (USER 2026-11-17), the bell for the rest.
func noticeIcon(text string) string {
	if agentNoticeRe.MatchString(strings.TrimSpace(text)) {
		return "🤖"
	}
	return "🔔"
}

// noticeRow is a notice's one row, cut to w columns (w <= 0: not cut).
func noticeRow(text string, w int) string {
	line := noticeIcon(text) + " " + textfmt.OneLine(text)
	if w > 0 {
		line = ansi.Truncate(line, w, "…")
	}
	return linkifyStyled(stNote.Render(line))
}

// noticeW is the width a notice's command rows are cut to.
func (m *tuiModel) noticeW() int {
	if m.w <= 0 {
		return 0
	}
	return max(1, m.w-1)
}
