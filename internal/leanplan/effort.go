package leanplan

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The effort scale of a step (USER 2026-12-01, docs/lean.md "Effort"): a
// word, low, medium or high, or a number N or N.F from 1.0 to 3.9. The
// word or the integer is the tier the step's child runs on (1 low, 2
// medium, 3 high), at the tier's default effort. The decimal is the
// thinking level on that tier's model: .0 its lowest level, .9 its highest,
// spread evenly over the levels the model takes (harness: effortscale.go).

// EffortScaleWords names the values a step's effort takes.
const EffortScaleWords = "low, medium or high (1, 2 or 3: the tier), or N.F from 1.0 to 3.9 (N the tier; F the thinking level on its model, .0 lowest, .9 highest)"

// scaleTiers are the tiers by the scale's integer, less one.
var scaleTiers = []string{"low", "medium", "high"}

// ParseEffort reads a step's effort: its tier, and the decimal (0-9), or -1
// when it names none (a word, a bare integer). "" is no effort: tier "".
func ParseEffort(s string) (tier string, frac int, err error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "":
		return "", -1, nil
	case "low", "medium", "high":
		return s, -1, nil
	}
	if len(s) == 1 && s[0] >= '1' && s[0] <= '3' {
		return scaleTiers[s[0]-'1'], -1, nil
	}
	if len(s) == 3 && s[0] >= '1' && s[0] <= '3' && s[1] == '.' && s[2] >= '0' && s[2] <= '9' {
		return scaleTiers[s[0]-'1'], int(s[2] - '0'), nil
	}
	return "", -1, fmt.Errorf("effort %q: want %s", s, EffortScaleWords)
}

// scaleEfforts are every value ParseEffort takes but "": the words, the
// integers and the 30 decimals. taskgraph checks a node's effort against
// its Efforts list; dun widens it to the scale, so the plan file, plan_add
// and dunctl plan add all take it.
func scaleEfforts() []string {
	out := []string{"low", "medium", "high", "1", "2", "3"}
	for n := 1; n <= 3; n++ {
		for f := 0; f <= 9; f++ {
			out = append(out, fmt.Sprintf("%d.%d", n, f))
		}
	}
	taskgraph.Efforts = out
	return out
}
