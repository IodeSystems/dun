package harness

import (
	"slices"
	"strings"
	"testing"
)

// The decimal cuts the ladder into runs, the end runs no shorter than the
// inner ones (USER 2026-12-01: on low/medium/high/xhigh, .0-.2 low … .7-.9
// xhigh); .0 is off where the model can turn thinking off (Carl
// 2026-12-09).
func TestScaleIndex(t *testing.T) {
	for n, want := range map[int]string{
		1: "0000000000",
		2: "0000011111",
		3: "0000112222",
		4: "0001122333",
		6: "0011234455",
	} {
		var b strings.Builder
		for f := 0; f <= 9; f++ {
			b.WriteByte(byte('0' + scaleIndex(f, n)))
		}
		if b.String() != want {
			t.Errorf("n=%d: %s, want %s", n, b.String(), want)
		}
	}
	// No client: the default ladder.
	got := ScaleLevels(RoleModel{})
	want := []string{"none", "low", "low", "medium", "medium", "high", "high", "xhigh", "xhigh", "xhigh"}
	if !slices.Equal(got, want) {
		t.Errorf("default ladder: %v", got)
	}
	if r := ScaleRuns(RoleModel{}); r != ".0 off · .1-.2 low · .3-.4 medium · .5-.6 high · .7-.9 xhigh" {
		t.Errorf("runs %q", r)
	}
	// The parent's own step, as a child's (USER 2026-12-01): the decimal
	// on the model's ladder; a bare integer names no level; a value off the
	// scale is left as it is.
	for in, want := range map[string]string{"2.5": "high", "1.0": "none", "lowest": "none", "1.1": "low", "3.9": "xhigh", "highest": "xhigh",
		"medium-low": "low", "low-low": "low", "2": "", "3": "", "low": "high", "high": "high", "high-high": "xhigh", "xhigh": "xhigh"} {
		if got := (&Harness{}).stepLevel(RoleModel{}, in); got != want {
			t.Errorf("stepLevel(%q) = %q, want %q", in, got, want)
		}
	}
	// A model that cannot turn thinking off: .0 is its lowest level, as .1.
	only := RoleModelOf("", "small", capsRunner{scriptRunner: &scriptRunner{}, client: thinkingOnlyClient("small")}, 0)
	if l := ScaleLevels(only); l[0] == EffortOff || l[0] != l[1] {
		t.Errorf("thinking-only ladder: %v", l)
	}
	// A provider level is refused where an effort is asked for.
	if err := checkScale("xhigh"); err == nil || !strings.Contains(err.Error(), "provider level") {
		t.Errorf("xhigh: %v", err)
	}
	for _, ok := range []string{"high", "low-high", "2.5", "1"} {
		if err := checkScale(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	// A tier's default effort is the decimal on its model.
	if got := tierLevel(RoleModel{}, ".7"); got != "xhigh" {
		t.Errorf("tier .7: %q", got)
	}
	if got := tierLevel(RoleModel{}, EffortLowest); got != EffortLowest {
		t.Errorf("built-in lowest: %q", got)
	}
}
