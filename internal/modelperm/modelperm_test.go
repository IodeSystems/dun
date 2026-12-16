package modelperm

import "testing"

func TestModelPerm_Costlier(t *testing.T) {
	p := func(i, o float64) Price { return Price{Input: i, Output: o} }
	for _, c := range []struct {
		from, to     Price
		fromOK, toOK bool
		want         bool
	}{
		{p(1, 5), p(1, 5), true, true, false},
		{p(1, 5), p(0.1, 0.5), true, true, false},
		{p(1, 5), p(2, 5), true, true, true},
		{p(1, 5), p(1, 6), true, true, true},
		{p(1, 5), p(0, 0), true, false, true},
		{p(0, 0), p(1, 5), false, true, true},
		{p(0, 0), p(0, 0), true, true, false},
	} {
		if got := Costlier(c.from, c.fromOK, c.to, c.toOK); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	if a, n := Parse(AllowSession + " — fine"); a != Session || n != "fine" {
		t.Errorf("parse: %v %q", a, n)
	}
	if a, n := Parse("sure"); a != Denied || n != "sure" {
		t.Errorf("own words: %v %q", a, n)
	}
}
