package leanplan

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Lint is the warnings for a plan's open steps, one line per problem, "" none
// (docs/plan-format.md, "Warnings"). Never a refusal: a check dun cannot run
// or one that proves little is the author's to fix, and the close still goes
// through. A done or dropped step is not looked at.
func Lint(g *taskgraph.Graph) []string {
	var out []string
	if g == nil {
		return nil
	}
	for _, n := range g.Nodes {
		if n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
			continue
		}
		for _, p := range LintStep(n) {
			out = append(out, fmt.Sprintf("step %s: %s", n.ID, p))
		}
	}
	return out
}

var (
	// A command-like string in prose: a tool word and what follows it up to
	// a verb that says it passes.
	proseCmd  = regexp.MustCompile("(?i)\\b((?:go|make|pytest|python3?|npm|npx|yarn|cargo|pip3?|curl|bash|sh|node|diff|cmp|jq|mvn|gradle|tsc|ruby|rspec|php|dotnet|\\./[\\w./-]+)\\s+[^`,;]*?)(?:\\s+(?:passes|pass|exits|exit|succeeds|reports|returns|prints|shows|outputs|is|are|gives|works)\\b|$|[;,]|\\.(?:\\s|$))")
	vagueWord = regexp.MustCompile(`(?i)\b(works?|working|correct(?:ly)?|equivalent|properly|verified|valid|good|fine|complete[sd]?|identified|done)\b`)
	existRe   = regexp.MustCompile(`^(?:test\s+-[efsdr]\b|\[\[?\s+-[efsdr]\b|ls(?:\s|$)|stat\s|find\s+\S+\s+-name\b)`)
	markerRe  = regexp.MustCompile(`(?i)^grep\b.*\b(PASS(?:ED)?|OK|SUCCESS|DONE)\b`)
	readRe    = regexp.MustCompile(`^(?:cat|grep|head|tail|wc|sed\s+-n)\b`)
)

// LintStep is the problems with n's done when, each one compact line.
func LintStep(n *taskgraph.Node) []string {
	dw := strings.TrimSpace(n.DoneWhen)
	if dw == "" {
		return []string{"no done when: nothing says when it is done"}
	}
	cmd := CheckCommand(dw)
	if cmd == "" {
		if m := proseCmd.FindStringSubmatch(dw); m != nil && len(strings.Fields(m[1])) >= 2 {
			return []string{fmt.Sprintf("done when has no backticked command, so dun runs nothing: write `%s` in backticks (single-quoted in bash)", strings.TrimSpace(m[1]))}
		}
		if w := vagueWord.FindString(dw); w != "" {
			return []string{fmt.Sprintf("done when %q is vague (%q) and names no command: put a command in backticks that fails until it is true", clip(dw, 50), w)}
		}
		return []string{"done when is prose only, so dun runs nothing: put a command in backticks that fails until the step is done"}
	}
	var out []string
	switch {
	case existRe.MatchString(cmd):
		out = append(out, fmt.Sprintf("check `%s` tests only that something exists: test behaviour (run it, compare output)", clip(cmd, 40)))
	case markerRe.MatchString(cmd):
		out = append(out, fmt.Sprintf("check `%s` looks for a marker word: whatever writes it passes; test behaviour", clip(cmd, 40)))
	case readRe.MatchString(cmd) && readsOwn(cmd, n):
		out = append(out, fmt.Sprintf("check `%s` reads a file this step writes itself: it attests, it does not test", clip(cmd, 40)))
	}
	return out
}

// readsOwn: a path the command reads is one the step itself creates (named
// in its files, provides, title or body).
func readsOwn(cmd string, n *taskgraph.Node) bool {
	own := strings.Join(append(append(Files(n), Provides(n)...), n.Title, n.Details), " ")
	for _, f := range strings.Fields(cmd)[1:] {
		f = strings.Trim(f, `"'`)
		if f == "" || strings.HasPrefix(f, "-") || !strings.ContainsAny(f, "./") || strings.ContainsAny(f, "|&;<>$") {
			continue
		}
		if strings.Contains(own, f) {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
