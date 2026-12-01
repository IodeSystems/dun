// Package ragtable lays out /rag projects: the table of project sets and
// the lines about it, for the TUI and for the clients that get text.
package ragtable

import (
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// Head is the column heads. Files and size are right-aligned (Right).
var Head = []string{"project", "pin", "state", "files", "size", "last index"}

// Right marks the right-aligned columns of Head.
var Right = []bool{false, false, false, true, true, false}

// Cells is r as the table's cells, in Head's order. Files is "–" for a set
// that is closed (not opened to count); a project never indexed has no size.
func Cells(r proto.RagProjectRow) []string {
	pin := "–"
	if r.Pinned {
		pin = "pinned"
	}
	files := "–"
	if r.Files >= 0 {
		files = numfmt.Grouped(r.Files)
	}
	size := "–"
	if r.Bytes > 0 {
		size = numfmt.HumanBytes(r.Bytes)
	}
	last := "never"
	if r.LastIndex > 0 {
		last = textfmt.RelTime(time.Unix(r.LastIndex, 0))
	}
	return []string{r.Project, pin, r.State, files, size, last}
}

// Widths is each column's width over the head and every row.
func Widths(rows []proto.RagProjectRow) []int {
	w := make([]int, len(Head))
	for i, h := range Head {
		w[i] = len([]rune(h))
	}
	for _, r := range rows {
		for i, c := range Cells(r) {
			w[i] = max(w[i], len([]rune(c)))
		}
	}
	return w
}

// Pad writes cell in a column of width w, aligned as column i is.
func Pad(cell string, w int, right bool) string {
	n := len([]rune(cell))
	if n >= w {
		return cell
	}
	if right {
		return strings.Repeat(" ", w-n) + cell
	}
	return cell + strings.Repeat(" ", w-n)
}

// Line joins padded cells with two spaces; the last column is not padded.
func Line(cells []string, w []int) string {
	parts := make([]string, len(cells))
	for i, c := range cells {
		if i == len(cells)-1 {
			parts[i] = c
		} else {
			parts[i] = Pad(c, w[i], Right[i])
		}
	}
	return strings.Join(parts, "  ")
}

// Summary is the line over the table: dund's state and its open sets.
func Summary(p *proto.RagProjects) string {
	if p.Down {
		return "dund is not answering"
	}
	s := "dund up · " + numfmt.Grouped(p.Open) + " of " + numfmt.Grouped(p.MaxOpen) + " sets open"
	if p.BudgetMB > 0 {
		s += " · dund uses " + numfmt.Grouped(p.RSSMB) + " MB of its " + numfmt.Grouped(p.BudgetMB) + " MB budget"
	}
	return s
}

// CapsLine is the caps, read-only.
func CapsLine(p *proto.RagProjects) string {
	return numfmt.Commaf("max_open %d · idle_close_min %d · rss_budget_pct %d · autoload_every_min %d · autoload_max_mb %d",
		p.MaxOpen, p.IdleMin, p.BudgetPct, p.EveryMin, p.AutoMaxMB)
}

// KeepLine is the session retention, with where it comes from.
func KeepLine(p *proto.RagProjects) string {
	s := numfmt.Commaf("closed sessions' history is kept %d days, then pruned", p.Keep)
	if p.KeepProject > 0 {
		s += " (this project's own setting)"
	} else if p.KeepGlobal > 0 {
		s += " (every project)"
	} else {
		s += " (the default)"
	}
	return s
}

// Text is the whole report as plain text, for a client with no panel: the
// table, then the settings. now is for tests.
func Text(p *proto.RagProjects) string {
	var b strings.Builder
	b.WriteString("rag projects — " + Summary(p) + "\n")
	if p.Note != "" {
		b.WriteString(p.Note + "\n")
	}
	if len(p.Rows) == 0 {
		b.WriteString("no project indexed yet — /rag projects index <project> starts one\n")
	} else {
		w := Widths(p.Rows)
		b.WriteString(Line(Head, w) + "\n")
		for _, r := range p.Rows {
			b.WriteString(Line(Cells(r), w) + "\n")
		}
	}
	b.WriteString("caps, read-only (set in " + p.CapsFile + ", \"rag\"): " + CapsLine(p) + "\n")
	b.WriteString(KeepLine(p) + "\n")
	if len(p.Sources) > 0 {
		b.WriteString("sources, not configurable yet: " + strings.Join(p.Sources, " · ") + "\n")
	}
	if len(p.Boosts) > 0 {
		b.WriteString("search boost, not configurable yet: " + strings.Join(p.Boosts, " · ") + "\n")
	}
	b.WriteString("pin <project>: index it when dund starts and every " + numfmt.Grouped(p.EveryMin) + " min, in every session · unpin <project>: stop that; its index stays on disk\n")
	b.WriteString("index <project>: scan its files now and queue what changed · keep <days|unset> [--global | --project <project>]: how long closed sessions' history is kept")
	return b.String()
}
