package budget

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]Limits{
		"turns 20 time 45m cost $2": {Turns: 20, Wall: 45 * time.Minute, Cost: 2},
		"20 turns":                  {Turns: 20},
		"$2":                        {Cost: 2},
		"2.50":                      {Cost: 2.5},
		"cost 0.5 TIME 2h":          {Cost: 0.5, Wall: 2 * time.Hour},
		"off":                       {},
	} {
		got, set, err := Parse(in)
		if err != nil || got != want || !set.Any() {
			t.Errorf("Parse(%q) = %+v %+v %v, want %+v", in, got, set, err, want)
		}
	}
	if _, set, _ := Parse("cost off"); !set.Cost || set.Turns {
		t.Errorf("cost off sets only the cost: %+v", set)
	}
	for _, bad := range []string{"turns", "turns x", "time 5", "cost -1", "speed 3", "$x"} {
		if _, _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q): want an error", bad)
		}
	}
}

func TestApplyAndString(t *testing.T) {
	l := Limits{Turns: 20, Cost: 2}
	p, s, _ := Parse("cost off time 30m")
	l = l.Apply(p, s)
	if l != (Limits{Turns: 20, Wall: 30 * time.Minute}) || l.String() != "turns 20 time 30m" {
		t.Errorf("applied %+v %q", l, l.String())
	}
	if (Limits{}).String() != "none" {
		t.Error("none")
	}
}

func TestReached(t *testing.T) {
	l := Limits{Turns: 3, Wall: time.Hour, Cost: 2}
	if r := l.Reached(Used{Turns: 2, Wall: time.Minute, Cost: 1, CostKnown: true}); r != "" {
		t.Errorf("reached %q early", r)
	}
	if r := l.Reached(Used{Turns: 3}); r != "its 3 turns" {
		t.Errorf("turns: %q", r)
	}
	if r := l.Reached(Used{Wall: 2 * time.Hour}); r != "its 1h00m of wall time" {
		t.Errorf("wall: %q", r)
	}
	if r := l.Reached(Used{Cost: 2.13, CostKnown: true}); r != "its $2 spend budget ($2.13 spent)" {
		t.Errorf("cost: %q", r)
	}
	if r := l.Reached(Used{Cost: 5}); r != "" {
		t.Errorf("an unreported cost reached it: %q", r)
	}
	if got := l.Line(Used{Turns: 1, Wall: 12 * time.Minute, Cost: 0.31, CostKnown: true}); got != "turns 1 of 3 · time 12m of 1h00m · cost $0.31 of $2" {
		t.Errorf("line %q", got)
	}
}
