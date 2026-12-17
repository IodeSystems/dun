package planfile

import (
	"strings"
	"testing"
	"time"
)

const livingPlan = `# Plan: watch the release

Notes first.
artifact: status.md · render: ./status.sh · on: plan change, every 15m
watch: gh pr checks 12 · every: 5m · on change: read the checks
artifact: notes.md

## 1 [ ] wait for CI
watch: gh run list --limit 1 · every: 2m
on change: when it is green, close this step
artifact: ci.md
render: gh run view --log | tail -20
on: watch, every 1h
done when: ` + "`gh run list --limit 1 | grep -q success`" + `

## 2 [ ] write it up
artifact: summary.md
done when: summary.md reads well
`

func TestLivings_Parse(t *testing.T) {
	g, pre, probs := ParsePreamble(livingPlan)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", Problems(probs))
	}
	ls := Livings(g, pre)
	var keys []string
	for _, l := range ls {
		keys = append(keys, l.Kind+":"+l.Key)
	}
	want := "artifact:status.md watch:watch-1 artifact:notes.md watch:step-1 artifact:ci.md artifact:summary.md artifact:plan.mmd"
	if strings.Join(keys, " ") != want {
		t.Fatalf("items %q, want %q", strings.Join(keys, " "), want)
	}
	byKey := map[string]Living{}
	for _, l := range ls {
		byKey[l.Key] = l
	}
	if s := byKey["status.md"]; !s.Scripted() || s.Step != "" || s.On != (Trigger{Plan: true, Every: 15 * time.Minute}) {
		t.Errorf("status.md: %+v", s)
	}
	if n := byKey["notes.md"]; !n.Raw() || n.Scripted() {
		t.Errorf("notes.md is raw: %+v", n)
	}
	if w := byKey["step-1"]; w.Every != 2*time.Minute || w.OnChange != "when it is green, close this step" || w.Step != "1" {
		t.Errorf("step-1: %+v", w)
	}
	if c := byKey["ci.md"]; c.On != (Trigger{Watch: true, Every: time.Hour}) || c.Command != "gh run view --log | tail -20" {
		t.Errorf("ci.md: %+v", c)
	}
	if w := byKey["watch-1"]; w.Every != 5*time.Minute || w.Command != "gh pr checks 12" {
		t.Errorf("watch-1: %+v", w)
	}
	if !byKey["plan.mmd"].Derived || !byKey["plan.mmd"].Scripted() {
		t.Errorf("plan.mmd is dun's own")
	}
	// The fields survive the round trip through the file.
	g2, pre2, probs := ParsePreamble(MarkdownWith(g, pre))
	if len(probs) > 0 {
		t.Fatalf("round trip: %v", Problems(probs))
	}
	if a, b := len(Livings(g2, pre2)), len(ls); a != b {
		t.Errorf("round trip: %d items, want %d", a, b)
	}
}

func TestLivings_Problems(t *testing.T) {
	for _, c := range []struct{ name, fields, want string }{
		{"every alone", "every: 5m", "every: is a watch's"},
		{"on change alone", "on change: wake", "on change: is a watch's"},
		{"render alone", "render: ./x.sh", "render: is an artifact's"},
		{"bad every", "watch: date · every: soon", `every "soon" is not an interval`},
		{"too often", "watch: date · every: 1s", "too often"},
		{"raw with on", "artifact: a.md · on: plan change", "a raw artifact (no render:) has nothing to run"},
		{"bad trigger", "artifact: a.md · render: x · on: tuesday", `"tuesday": the triggers are`},
		{"on watch with no watch", "artifact: a.md · render: x · on: watch", "no a watch: on step 1"},
		{"escape", "artifact: ../a.md", "inside the session directory"},
		{"absolute", "artifact: /etc/passwd", "relative to the session directory"},
		{"dun's", "artifact: plan.md", "dun's own file"},
		{"dot", "artifact: .runs/x", "start with a dot"},
		{"empty watch", "watch:  · every: 5m", "watch: a command"},
	} {
		text := "# Plan: x\n\n## 1 [ ] a\n" + c.fields + "\ndone when: it is\n"
		_, probs := Parse(text)
		got := Problems(probs).Error()
		if len(probs) == 0 || !strings.Contains(got, c.want) {
			t.Errorf("%s: problems %q, want %q", c.name, got, c.want)
			continue
		}
		if probs[0].Line != 4 {
			t.Errorf("%s: line %d, want 4", c.name, probs[0].Line)
		}
	}
	// Two artifacts on one file.
	_, probs := Parse("# Plan: x\nartifact: a.md\n\n## 1 [ ] a\nartifact: a.md\ndone when: it is\n")
	if len(probs) != 1 || !strings.Contains(probs[0].Msg, "kept by another item") {
		t.Errorf("one file twice: %v", probs)
	}
	// A preamble line with a stray field.
	_, probs = Parse("# Plan: x\nartifact: a.md · colour: red\n\n## 1 [ ] a\ndone when: it is\n")
	if len(probs) != 1 || probs[0].Line != 2 || !strings.Contains(probs[0].Msg, `"colour: red"`) {
		t.Errorf("stray field: %v", probs)
	}
	// Prose that only mentions a watch is not an item.
	if _, probs := Parse("# Plan: x\n\nWe watch: the build.\n\n## 1 [ ] a\ndone when: it is\n"); len(probs) > 0 {
		t.Errorf("prose: %v", probs)
	}
}

func TestSetLivingField(t *testing.T) {
	g, pre, _ := ParsePreamble(livingPlan)
	pre2, err := SetLivingField(g, pre, "step-1", MetaWatch, "gh run list --limit 2")
	if err != nil || pre2 != pre || Meta(g.Get("1"), MetaWatch) != "gh run list --limit 2" {
		t.Fatalf("a step's watch: %v %q", err, Meta(g.Get("1"), MetaWatch))
	}
	pre3, err := SetLivingField(g, pre, "status.md", MetaRender, "./status.sh --short")
	if err != nil || !strings.Contains(pre3, "artifact: status.md · render: ./status.sh --short · on: plan change, every 15m") {
		t.Fatalf("the plan's artifact: %v\n%s", err, pre3)
	}
	pre4, err := SetLivingField(g, pre3, "watch-1", MetaEvery, "20m")
	if err != nil || !strings.Contains(pre4, "watch: gh pr checks 12 · every: 20m · on change: read the checks") {
		t.Fatalf("the plan's watch: %v\n%s", err, pre4)
	}
	if _, err := SetLivingField(g, pre, "step-1", MetaEvery, "1s"); err == nil {
		t.Error("a bad interval is refused")
	}
	if _, err := SetLivingField(g, pre, "notes.md", MetaRender, "x"); err == nil {
		t.Error("a raw artifact has no script to edit")
	}
	if _, err := SetLivingField(g, pre, "plan.mmd", MetaRender, "x"); err == nil {
		t.Error("dun's own has no script")
	}
}

func TestScriptFile(t *testing.T) {
	for cmd, want := range map[string]string{
		"./status.sh":              "status.sh",
		"scripts/render.py --json": "scripts/render.py",
		"bash ./x.sh":              "x.sh",
		"python3 tools/a.py":       "tools/a.py",
		"gh pr checks 12":          "",
		"date | tee x":             "",
		"/usr/bin/x":               "",
		"../up.sh":                 "",
		"bash -c 'echo'":           "",
	} {
		if got := ScriptFile(cmd); got != want {
			t.Errorf("ScriptFile(%q) = %q, want %q", cmd, got, want)
		}
	}
}

// A closed step's watch stops: done or dropped, it is not run.
func TestLivings_ClosedStepsWatchStops(t *testing.T) {
	plan := "# Plan: watch a PR\n\n" +
		"## 1 [x] PR 212\ndone when: merged\naccount: merged at 14:02\nwatch: gh pr view 212 --json state\n\n" +
		"## 2 [-] PR 213\ndone when: merged\nreason: superseded by 230\nwatch: gh pr view 213 --json state\n\n" +
		"## 3 [ ] PR 230\ndone when: merged\nwatch: gh pr view 230 --json state\n"
	g, pre, probs := ParsePreamble(plan)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", Problems(probs))
	}
	var watched []string
	for _, l := range Livings(g, pre) {
		if l.Kind == KindWatch {
			watched = append(watched, l.Step)
		}
	}
	if strings.Join(watched, " ") != "3" {
		t.Fatalf("watched steps %q, want only the open one, 3", watched)
	}
}
