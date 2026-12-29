package main

import "testing"

// pickAnswer is `-p`'s reading of a typed answer (headlessPrinter.ask).
func TestPickAnswer(t *testing.T) {
	opts := []string{"a", "b", "c"}
	for _, c := range []struct {
		line            string
		multi, noCustom bool
		want            string
		ok              bool
	}{
		{"2", false, true, "b", true},
		{"yes, please", false, true, "yes, please", false}, // a closed question: asked again
		{"yes, please", false, false, "yes, please", true}, // free text
		{"1,3", true, false, "a, c", true},
		{"1 3", true, true, "a, c", true},
		{"4", false, true, "4", false},
		{"", false, false, "", true},
	} {
		got, ok := pickAnswer(c.line, opts, c.multi, c.noCustom)
		if got != c.want || ok != c.ok {
			t.Errorf("pickAnswer(%q, multi %v, noCustom %v) = %q, %v; want %q, %v", c.line, c.multi, c.noCustom, got, ok, c.want, c.ok)
		}
	}
}
