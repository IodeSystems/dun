package harness

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/leanplan"
)

// effortscale.go: the effort scale N.F, 1.0 to 3.9 (USER 2026-12-01;
// leanplan.ParseEffort reads it). N is the tier (1 low, 2 medium, 3 high);
// F is the thinking level on the model that serves it, spread evenly over
// the levels that model takes (scaleLadder), .0 the lowest, .9 the highest.
// Words are named points (lowest 1.0, highest 3.9, low 1.5, medium 2.5,
// high 3.5, <tier>-low N.0, <tier>-medium N.5, <tier>-high N.9). A bare
// integer names the tier only: its default effort.
//
// The scale is the only effort a step, a spawn (dunctl agent run
// --effort, plan go, conduct) or a tier takes (USER 2026-12-01): a provider
// level word (xhigh, minimal) is refused there, pointing to the scale.
// Provider levels stay internal: the ladder, the clamp, logs, doctor. A
// tier's default effort is the decimal alone (".5"; dunconfig
// TierEffortFrac), on the tier's model's ladder (tierLevel). The session's
// own /effort is not the scale (a separate decision).

// scaleDefaultLadder is the ladder of a model dun knows nothing of (no
// client that clamps): the levels most endpoints take. A level an endpoint
// refuses (xhigh on one that has none) is learned from its 400 and resent
// one lower by agentkit; the record then gives the model's own ladder.
var scaleDefaultLadder = []string{EffortLow, EffortMedium, EffortHigh, EffortXHigh}

// isScale says whether s is a scale value: a scale word, or it starts
// with a digit (parseScale refuses one that is malformed).
func isScale(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && (s[0] >= '0' && s[0] <= '9' || leanplan.IsScaleWord(s))
}

// checkScale refuses an effort that is not on the scale: a provider level
// word (xhigh) is named as such.
func checkScale(e string) error {
	e = strings.TrimSpace(e)
	if e == "" {
		return nil
	}
	if _, _, err := parseScale(e); err != nil {
		if _, ok := NormalizeEffort(e); ok && !isScale(e) {
			return fmt.Errorf("effort %q is a provider level; efforts are on the scale now: %s", e, leanplan.EffortScaleWords)
		}
		return err
	}
	return nil
}

// tierLevel is a tier's effort as a level on p's model: its decimal
// (".5") on the model's ladder; a level word (a built-in default such as
// lowest, a legacy config) as it is.
func tierLevel(p ModelProfile, eff string) string {
	if f, ok := dunconfig.TierEffortFrac(eff); ok {
		return scaleLevel(p, f)
	}
	return eff
}

// scaleLadder is the levels p's model takes as asked, minimal to max (its
// capability record, through agentkit's clamp: takenLadder), once the
// record knows a refused level. Before that, the levels of
// scaleDefaultLadder and those the record saw served, among the ones the
// clamp takes as asked: a level no endpoint has shown it takes (max) is
// not asked on a guess. A model with no client: scaleDefaultLadder.
func scaleLadder(p ModelProfile) []string {
	if p.client == nil {
		return scaleDefaultLadder
	}
	caps := p.client.Capabilities()
	if refused, _ := caps.RefusedEfforts(); len(refused) > 0 {
		if l := takenLadder(p); len(l) > 0 {
			return l
		}
		return scaleDefaultLadder
	}
	accepted, _ := caps.AcceptedEfforts()
	var out []string
	for _, l := range takenLadder(p) {
		if slices.Contains(scaleDefaultLadder, l) || slices.Contains(accepted, l) {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return scaleDefaultLadder
	}
	return out
}

// scaleIndex is the rung of decimal frac (0-9) on a ladder of n levels:
// the ten decimals cut into n runs, the runs at the ends no shorter than
// the inner ones, the same from either end (.0 the first rung, .9 the
// last). On four levels: .0-.2, .3-.4, .5-.6, .7-.9.
func scaleIndex(frac, n int) int { return spanIndex(frac, 10, n) }

// spanIndex is point pos of span points (0 … span-1) on n rungs, cut as
// scaleIndex cuts ten.
func spanIndex(pos, span, n int) int {
	if n <= 1 {
		return 0
	}
	if pos < span/2 {
		return pos * n / span
	}
	return n - 1 - (span-1-pos)*n/span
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

// StoredScaleLevel is decimal frac as a level on model at url, from the
// model's stored capability record (no request is made): for a display
// (/model's tier rows). dialect is the provider's named reasoning dialect
// ("" detected).
func StoredScaleLevel(url, model, dialect string, frac int) string {
	if url == "" || model == "" {
		return scaleLevel(ModelProfile{}, frac)
	}
	c := llm.NewClient(url, "", model)
	TrackCaps(c, "")
	if dialect != "" {
		SetReasoningDialect(c, dialect)
	}
	return scaleLevel(ProfileOf("", model, c, 0), frac)
}

// parseScale is leanplan.ParseEffort: the tier and the decimal (-1 none).
func parseScale(s string) (tier string, frac int, err error) { return leanplan.ParseEffort(s) }
