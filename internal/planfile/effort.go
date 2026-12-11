package planfile

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The effort scale of a step (USER 2026-12-01, docs/sessions.md "Which model a
// step's child runs on"): a number N.F from 1.0 to 3.9, N the tier the
// step's child runs on (1 low, 2 medium, 3 high) and F the thinking level on
// that tier's model (.0 thinking off, or its lowest level where it cannot
// turn thinking off; .1 its lowest, .9 its highest; Carl 2026-12-09;
// harness effortscale.go). Words are named points: lowest 1.0 (off),
// highest 3.9, a tier's name its middle (low 1.5, medium 2.5, high 3.5),
// <tier>-low N.1, <tier>-medium N.5, <tier>-high N.9. A bare integer names
// the tier only: the tier's default effort.

// EffortScaleWords names the values a step's effort takes.
const EffortScaleWords = "N.F from 1.0 to 3.9 (N the tier: 1 low, 2 medium, 3 high; F the thinking level on its model, .0 off, .1 lowest, .9 highest), " +
	"1, 2 or 3 (the tier at its default effort), or a word: lowest (1.0), highest (3.9), low, medium, high (1.5, 2.5, 3.5), <tier>-low, <tier>-medium, <tier>-high (N.1, N.5, N.9)"

// scaleTiers are the tiers by the scale's integer, less one.
var scaleTiers = []string{"low", "medium", "high"}

// scaleWords are the named points: their tier and decimal.
var scaleWords = func() map[string]struct {
	tier string
	frac int
} {
	type pt = struct {
		tier string
		frac int
	}
	out := map[string]pt{"lowest": {"low", 0}, "highest": {"high", 9}}
	for _, t := range scaleTiers {
		out[t] = pt{t, 5}
		out[t+"-low"] = pt{t, 1}
		out[t+"-medium"] = pt{t, 5}
		out[t+"-high"] = pt{t, 9}
	}
	return out
}()

// ParseEffort reads a step's effort: its tier, and the decimal (0-9), or -1
// when it names none (a bare integer). "" is no effort: tier "".
func ParseEffort(s string) (tier string, frac int, err error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", -1, nil
	}
	if w, ok := scaleWords[s]; ok {
		return w.tier, w.frac, nil
	}
	if len(s) == 1 && s[0] >= '1' && s[0] <= '3' {
		return scaleTiers[s[0]-'1'], -1, nil
	}
	if len(s) == 3 && s[0] >= '1' && s[0] <= '3' && s[1] == '.' && s[2] >= '0' && s[2] <= '9' {
		return scaleTiers[s[0]-'1'], int(s[2] - '0'), nil
	}
	return "", -1, fmt.Errorf("effort %q: want %s", s, EffortScaleWords)
}

// IsScaleWord says whether s is one of the scale's named points.
func IsScaleWord(s string) bool {
	_, ok := scaleWords[strings.ToLower(strings.TrimSpace(s))]
	return ok
}

// scaleEfforts are every value ParseEffort takes but "": the words, the
// integers and the 30 decimals. taskgraph checks a node's effort against
// its Efforts list; dun widens it to the scale, so the plan file, plan_add
// and dunctl plan add all take it.
func scaleEfforts() []string {
	out := []string{"lowest", "highest"}
	for _, t := range scaleTiers {
		out = append(out, t, t+"-low", t+"-medium", t+"-high")
	}
	out = append(out, "1", "2", "3")
	for n := 1; n <= 3; n++ {
		for f := 0; f <= 9; f++ {
			out = append(out, fmt.Sprintf("%d.%d", n, f))
		}
	}
	taskgraph.Efforts = out
	return out
}

// CanonEffort is s as the scale writes it: "2.5", or "2" for a bare
// integer; a word as its point (medium "2.5"). The main session keeps its
// effort in this form (harness effort.go), so a stored word never meets a
// provider level of the same name.
func CanonEffort(s string) (string, error) {
	tier, frac, err := ParseEffort(s)
	if err != nil {
		return "", err
	}
	if tier == "" {
		return "", nil
	}
	n := 1
	for i, t := range scaleTiers {
		if t == tier {
			n = i + 1
		}
	}
	if frac < 0 {
		return fmt.Sprint(n), nil
	}
	return fmt.Sprintf("%d.%d", n, frac), nil
}

// Point is a named point of the scale.
type Point struct{ Name, Value string }

// MainPoints are the points the main session's /effort picker and the ACP
// thinking option list (USER 2026-12-01): each distinct point a word names,
// lowest first; high-high is highest, and the <tier>-medium words are the
// tier's own. lowest is off (Carl 2026-12-09), low-low the lowest thinking.
var MainPoints = []Point{
	{"lowest", "1.0"}, {"low-low", "1.1"}, {"low", "1.5"}, {"low-high", "1.9"},
	{"medium-low", "2.1"}, {"medium", "2.5"}, {"medium-high", "2.9"},
	{"high-low", "3.1"}, {"high", "3.5"}, {"highest", "3.9"},
}

// PointName is the word of MainPoints at value v ("2.5" medium), "" when v
// is none of them.
func PointName(v string) string {
	for _, p := range MainPoints {
		if p.Value == v {
			return p.Name
		}
	}
	return ""
}
