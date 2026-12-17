package planfile

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The contents block (docs/plan-format.md "The contents block"; Carl
// 2026-12-17: "So that we could use a tool like structure to print out a
// table of contents."). The host keeps one at the top of the plan file,
// between ContentsOpen and ContentsClose: a table of the steps (status,
// title, what each waits on, its line range in the file), then the ready
// steps, the error count and the plan's rev, then every error with its
// line. An agent reads the block first and then the sections it needs by
// line range. Every parse ignores the block (strip), so an edit in it
// changes nothing; the host writes it again after each applied change or
// error.

const (
	// ContentsOpen starts the block's first line.
	ContentsOpen = "<!-- dun: contents"
	// ContentsClose is the block's last line.
	ContentsClose = "<!-- /dun -->"
	contentsHead  = ContentsOpen + ": dun keeps this block, and edits in it are ignored. Read it first, then each step you need by its lines. -->"
)

// ContentsError is one error the block lists: its line in the text the
// block is put in (0: none), and what is wrong.
type ContentsError struct {
	Line int
	Msg  string
}

// SplitContents is text without its contents block, and where the block
// was: from line at (0-based) for n lines (n 0: none). Only a block before
// the first step counts.
func SplitContents(text string) (rest string, at, n int) {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if stepHead.MatchString(l) {
			break
		}
		if !strings.HasPrefix(t, ContentsOpen) {
			continue
		}
		end := len(lines) - 1
		for j := i; j < len(lines); j++ {
			if strings.Contains(lines[j], ContentsClose) {
				end = j
				break
			}
		}
		// The blank line after the block is the block's.
		if end+1 < len(lines) && strings.TrimSpace(lines[end+1]) == "" {
			end++
		}
		out := append(append([]string{}, lines[:i]...), lines[end+1:]...)
		return strings.Join(out, "\n"), i, end - i + 1
	}
	return text, 0, 0
}

// Span is one step's lines in a text, 1-based and inclusive.
type Span struct {
	ID         string
	Start, End int
}

// Spans is each step's lines in text, in the text's order: from its
// heading to its last line that is not blank.
func Spans(text string) []Span {
	var out []Span
	fenced, fields := false, false
	last := 0
	for i, l := range strings.Split(text, "\n") {
		no := i + 1
		t := strings.TrimSpace(l)
		if len(out) > 0 && !fields && strings.HasPrefix(t, "```") {
			fenced = !fenced
		}
		if !fenced && stepHead.MatchString(l) {
			if len(out) > 0 {
				out[len(out)-1].End = last
			}
			id, _, _ := strings.Cut(strings.TrimSpace(l[3:]), " ")
			out = append(out, Span{ID: id, Start: no})
			fields, last = true, no
			continue
		}
		if t == "" {
			fields = false
			continue
		}
		last = no
	}
	if len(out) > 0 {
		out[len(out)-1].End = last
	}
	return out
}

// WithContents is text with its contents block for g (the plan as kept)
// and errs (their lines text's): any block text has is taken out, and the
// new one goes first. The table's and the errors' lines are the result's.
func WithContents(text string, g *taskgraph.Graph, errs []ContentsError) string {
	rest, fixed := RestErrors(text, errs)
	return ContentsFor(rest, g, fixed)
}

// RestErrors is text without its contents block, and errs (their lines
// text's) with their lines the rest's.
func RestErrors(text string, errs []ContentsError) (string, []ContentsError) {
	rest, at, n := SplitContents(text)
	out := make([]ContentsError, len(errs))
	for i, e := range errs {
		if e.Line > at && n > 0 {
			e.Line -= n
		}
		out[i] = e
	}
	return rest, out
}

// ContentsFor is rest (a text with no block) with the block for g and
// errs (their lines rest's) first.
func ContentsFor(rest string, g *taskgraph.Graph, errs []ContentsError) string {
	return strings.Join(contentsLines(g, rest, errs), "\n") + "\n" + rest
}

// Contents is the block alone, as ContentsFor puts it before text.
func Contents(g *taskgraph.Graph, text string, errs []ContentsError) string {
	return strings.Join(contentsLines(g, text, errs), "\n") + "\n"
}

func contentsLines(g *taskgraph.Graph, rest string, errs []ContentsError) []string {
	if g == nil {
		g = &taskgraph.Graph{}
	}
	// The block's size does not depend on the numbers in it: count it
	// first, then shift the ranges by it.
	rows := []string{"| step | status | title | waiting on | lines |", "|---|---|---|---|---|"}
	spans := map[string]Span{}
	for _, s := range Spans(rest) {
		if _, ok := spans[s.ID]; !ok {
			spans[s.ID] = s
		}
	}
	var errLines []string
	for _, e := range errs {
		for i, l := range strings.Split(strings.TrimRight(e.Msg, "\n"), "\n") {
			if i == 0 {
				errLines = append(errLines, l)
			} else {
				errLines = append(errLines, "  "+l)
			}
		}
	}
	size := 1 + len(rows) + len(g.Nodes) + 2 + 1 + 1 // head, table, blank, summary, close, blank
	if len(errLines) > 0 {
		size += 1 + len(errLines)
	}
	for _, nd := range g.Nodes {
		lines := "—"
		if s, ok := spans[nd.ID]; ok {
			lines = fmt.Sprintf("%d-%d", s.Start+size, s.End+size)
		}
		rows = append(rows, fmt.Sprintf("| %s | %s | %s | %s | %s |", nd.ID, nd.Status, cell(nd.Title), cell(WaitingOn(g, nd)), lines))
	}
	ready := strings.Join(Ready(g), ", ")
	if ready == "" {
		ready = "none"
	}
	out := append([]string{contentsHead}, rows...)
	out = append(out, "", fmt.Sprintf("ready: %s · errors: %d · rev %d", ready, len(errs), Rev(g)))
	if len(errLines) > 0 {
		out = append(out, "")
		for _, e := range errs {
			for i, l := range strings.Split(strings.TrimRight(e.Msg, "\n"), "\n") {
				switch {
				case i > 0:
					out = append(out, "  "+l)
				case e.Line > 0:
					out = append(out, fmt.Sprintf("- line %d: %s", e.Line+size, l))
				default:
					out = append(out, "- "+l)
				}
			}
		}
	}
	return append(out, ContentsClose, "")
}

// cell is s for a table cell: one line, no bar.
func cell(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "|", "/")
}

// WaitingOn is what step n waits on, as the contents block says it: a
// todo step's needs not done (this plan's and other plans'), a blocked
// step's blocker (and "ask" while it holds one), the child working a [>]
// step; "" nothing.
func WaitingOn(g *taskgraph.Graph, n *taskgraph.Node) string {
	switch n.Status {
	case taskgraph.Todo:
		var w []string
		for _, d := range n.Needs {
			if dn := g.Get(d); dn != nil && dn.Status != taskgraph.Done {
				w = append(w, d)
			}
		}
		w = append(w, XUnmet(n)...)
		return strings.Join(w, ", ")
	case taskgraph.Blocked:
		by := BlockedBy(n)
		if by == "" {
			by = "you"
		}
		switch {
		case IsProposal(n):
			by += " (proposal)"
		case Ask(n) != "":
			by += " (ask)"
		}
		return by
	case taskgraph.Doing:
		if strings.HasPrefix(n.Owner, "child ") {
			return n.Owner
		}
	}
	return ""
}
