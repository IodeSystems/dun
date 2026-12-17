package planfile

import (
	"strings"
	"testing"
)

// track: lifts a step out under a short title; a delegated step is
// tracked under its title by default, and the field round-trips through
// the file.
func TestTrack_ParseDefaultAndRoundTrip(t *testing.T) {
	text := "# Plan: Site\n\n## 1 [ ] Fix the login redirect\ntrack: Login\ndone when: `true`\n\n" +
		"## 2 [ ] Write the hero copy for the landing page and the pricing page too\ndelegate: owner-3\ndone when: x\n\n## 3 [ ] Plain\ndone when: x\n"
	g, probs := Parse(text)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	if Track(g.Get("1")) != "Login" || TrackTitle(g.Get("1")) != "Login" {
		t.Fatalf("track: %q", TrackTitle(g.Get("1")))
	}
	if tt := TrackTitle(g.Get("2")); len([]rune(tt)) != TrackMax || !strings.HasPrefix(tt, "Write the hero copy") || !strings.HasSuffix(tt, "…") {
		t.Fatalf("a delegated step's default: %q", tt)
	}
	if TrackTitle(g.Get("3")) != "" || TrackTitle(nil) != "" {
		t.Fatal("not tracked")
	}
	out := Markdown(g)
	if !strings.Contains(out, "track: Login\n") {
		t.Fatalf("not written back:\n%s", out)
	}
	if g2, probs := Parse(out); len(probs) > 0 || Track(g2.Get("1")) != "Login" {
		t.Fatalf("round trip: %v %q", probs, Track(g2.Get("1")))
	}
	// The title's own spaces fold; a field line is one line.
	g3, _ := Parse("# Plan: x\n\n## 1 [ ] A\ntrack:   Fix   it \ndone when: x\n")
	if Track(g3.Get("1")) != "Fix it" {
		t.Fatalf("%q", Track(g3.Get("1")))
	}
}

// A track title is short and not empty.
func TestTrack_Validation(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{"track:", "track: a short title"},
		{"track: " + strings.Repeat("x", TrackMax+1), "a track title is short, 40 at most"},
	} {
		_, probs := Parse("# Plan: x\n\n## 1 [ ] A\n" + c.line + "\ndone when: x\n")
		if len(probs) == 0 || !strings.Contains(Problems(probs).Error(), c.want) || probs[0].Line != 4 {
			t.Errorf("%q: %v", c.line, probs)
		}
	}
	if _, probs := Parse("# Plan: x\n\n## 1 [ ] A\ntrack: " + strings.Repeat("x", TrackMax) + "\ndone when: x\n"); len(probs) > 0 {
		t.Fatalf("at the limit: %v", probs)
	}
	if !strings.Contains(Form, "track") {
		t.Fatal("the form lists the field")
	}
}
