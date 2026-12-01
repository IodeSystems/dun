package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/leanplan"
)

// effortscale.go: the effort scale N.F, 1.0 to 3.9 (USER 2026-12-01;
// leanplan.ParseEffort reads it). N is the tier (1 low, 2 medium, 3 high);
// F is the thinking level on the model that serves it, spread evenly over
// the levels that model takes (scaleLadder), .0 the lowest, .9 the highest.
// A word (low, medium, high) or a bare integer names the tier only: its
// default effort.
//
// Where a value may be a raw level as well (dunctl agent run --effort, the
// spawn's effort), a value that starts with a digit is the scale and a word
// is the level of that name, as before the scale (isScale). A plan step's
// effort is always the scale: its words are tiers.

// scaleDefaultLadder is the ladder of a model dun knows nothing of (no
// client that clamps): the levels most endpoints take. A level an endpoint
// refuses (xhigh on one that has none) is learned from its 400 and resent
// one lower by agentkit; the record then gives the model's own ladder.
var scaleDefaultLadder = []string{EffortLow, EffortMedium, EffortHigh, EffortXHigh}

// isScale says whether s is a scale value where a raw level is also taken:
// it starts with a digit.
func isScale(s string) bool { return s != "" && s[0] >= '0' && s[0] <= '9' }

// scaleLadder is the levels p's model takes as asked, minimal to max (its
// capability record, through agentkit's clamp: takenLadder), or
// scaleDefaultLadder for a model with no client.
func scaleLadder(p ModelProfile) []string {
	if p.client == nil {
		return scaleDefaultLadder
	}
	if l := takenLadder(p); len(l) > 0 {
		return l
	}
	return scaleDefaultLadder
}

// scaleIndex is the rung of decimal frac (0-9) on a ladder of n levels:
// the ten decimals cut into n runs, the runs at the ends no shorter than
// the inner ones, the same from either end (.0 the first rung, .9 the
// last). On four levels: .0-.2, .3-.4, .5-.6, .7-.9.
func scaleIndex(frac, n int) int {
	if n <= 1 {
		return 0
	}
	if frac < 5 {
		return frac * n / 10
	}
	return n - 1 - (9-frac)*n/10
}

// scaleLevel is decimal frac on p's model's ladder.
func scaleLevel(p ModelProfile, frac int) string {
	l := scaleLadder(p)
	return l[scaleIndex(frac, len(l))]
}

// ScaleLevels is the level each decimal .0 to .9 asks of p's model, for a
// summary (dunctl plan go) and the docs' table.
func ScaleLevels(p ModelProfile) []string {
	out := make([]string, 10)
	for f := range out {
		out[f] = scaleLevel(p, f)
	}
	return out
}

// ScaleRuns is ScaleLevels in runs: ".0-.2 low · .3-.4 medium · …".
func ScaleRuns(p ModelProfile) string {
	l := ScaleLevels(p)
	var parts []string
	for i := 0; i < len(l); {
		j := i
		for j+1 < len(l) && l[j+1] == l[i] {
			j++
		}
		r := fmt.Sprintf(".%d", i)
		if j > i {
			r += fmt.Sprintf("-.%d", j)
		}
		parts = append(parts, r+" "+l[i])
		i = j + 1
	}
	return strings.Join(parts, " · ")
}

// parseScale is leanplan.ParseEffort: the tier and the decimal (-1 none).
func parseScale(s string) (tier string, frac int, err error) { return leanplan.ParseEffort(s) }
