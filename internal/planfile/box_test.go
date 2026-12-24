package planfile

import (
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
)

func TestParseBox(t *testing.T) {
	for in, want := range map[string]time.Duration{"20m": 20 * time.Minute, "1h30m": 90 * time.Minute, "45": 45 * time.Minute,
		"20 min": 20 * time.Minute, "2 minutes": 2 * time.Minute, "90s": 90 * time.Second} {
		if got, err := ParseBox(in); err != nil || got != want {
			t.Errorf("%q: %v %v, want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "soon", "0", "-5m"} {
		if _, err := ParseBox(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	// A bad estimate is a problem of the plan, at its line.
	if _, probs := Parse("# Plan: x\n\n## 1 [ ] a\ntime: soon\ndone when: x\n"); len(probs) != 1 || !strings.Contains(probs[0].Msg, "time: 20m") {
		t.Fatalf("problems: %v", probs)
	}
}

// The clock: a step starts it when it starts running ([>], or [!] with a
// watch: a wait on a long process), keeps it while it runs, moves its end
// when its estimate changes, and loses it when it stops; a todo or a step
// waiting on the person has none.
func TestStampBoxes(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	parse := func(text string) *taskgraph.Graph {
		g, probs := Parse("# Plan: x\n\n" + text)
		if len(probs) > 0 {
			t.Fatal(probs)
		}
		return g
	}
	prev := parse("## 1 [ ] a\ndone when: x\n\n## 2 [!] wait\nwatch: gh run view 7\nreason: the build\ndone when: x\n\n## 3 [!] ask\nblocked by: you\nask: which?\nreason: r\ndone when: x\n")
	StampBoxes(nil, prev, t0, 30*time.Minute)
	if _, at, ok := Clock(prev.Get("2")); !ok || !at.Equal(t0.Add(30*time.Minute)) {
		t.Fatalf("a watched wait has a box: %v %v", at, ok)
	}
	for _, id := range []string{"1", "3"} {
		if _, _, ok := Clock(prev.Get(id)); ok {
			t.Fatalf("step %s has a clock", id)
		}
	}
	next := parse("## 1 [>] a\ntime: 1h\ndone when: x\n\n## 2 [!] wait\nwatch: gh run view 7\nreason: the build\ndone when: x\n\n## 3 [!] ask\nblocked by: you\nask: which?\nreason: r\ndone when: x\n")
	next.Get("2").Meta = prev.Get("2").Meta // as Merge keeps dun's
	t1 := t0.Add(10 * time.Minute)
	StampBoxes(prev, next, t1, 30*time.Minute)
	if s, at, _ := Clock(next.Get("1")); !s.Equal(t1) || !at.Equal(t1.Add(time.Hour)) {
		t.Fatalf("started: %v %v", s, at)
	}
	if s, _, _ := Clock(next.Get("2")); !s.Equal(t0) {
		t.Fatalf("a running step keeps its clock: %v", s)
	}
	// The estimate changed: the end moves, from the start.
	more := next.Clone()
	SetMeta(more.Get("1"), MetaTime, "90m")
	StampBoxes(next, &more, t1.Add(5*time.Minute), 30*time.Minute)
	if _, at, _ := Clock(more.Get("1")); !at.Equal(t1.Add(90 * time.Minute)) {
		t.Fatalf("a new estimate: %v", at)
	}
	// More time: a new box from now.
	t2 := t1.Add(time.Hour)
	grant := more.Clone()
	GrantBox(grant.Get("1"), 20*time.Minute, t2)
	StampBoxes(&more, &grant, t2, 30*time.Minute)
	if s, at, _ := Clock(grant.Get("1")); !s.Equal(t1) || !at.Equal(t2.Add(20*time.Minute)) || Meta(grant.Get("1"), MetaTime) != "20m" {
		t.Fatalf("a grant: %v %v %q", s, at, Meta(grant.Get("1"), MetaTime))
	}
	// Done: the clock goes.
	done := grant.Clone()
	done.Get("1").Status = taskgraph.Done
	StampBoxes(&grant, &done, t2, 30*time.Minute)
	if _, _, ok := Clock(done.Get("1")); ok || Meta(done.Get("1"), MetaBoxAt) != "" {
		t.Fatal("a done step keeps a clock")
	}
}
