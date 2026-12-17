// Package cron parses the 5-field cron expressions /loop takes as a
// loop's pace (docs/scheduling.md): minute hour day-of-month month
// day-of-week, in the machine's local zone. The engine parses an
// expression when the person types it, and dund recomputes the next
// instant after each run, so both sides share this parser.
//
// A field is a comma-separated list of items; an item is
//
//   - every value
//     */n      every n'th value
//     N        one value
//     N-M      a range, both ends in
//     N-M/k    every k'th value in the range
//     N-       N to the field's maximum
//     N/k      N to the field's maximum, every k'th
//
// Month and day-of-week also take names (jan..dec, sun..sat, in any
// case, a uniquely abbreviated name too), and day-of-week takes 7 for
// Sunday. When both day-of-month and day-of-week are restricted (neither
// starts with *), a day matches when either does — Vixie cron's OR; a
// field that starts with * (*, */2) ANDs instead.
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// maxYears bounds Next's search: a day-of-month and day-of-week
// constraint can put the next match eight years out (Feb 29ths eight
// years apart across a century that is not a leap year). Past that
// there is no match in any horizon a loop lives in.
const maxYears = 8

// The names of the month and day-of-week fields, in the order their
// values run (jan is 1 .. dec is 12; sun is 0 .. sat is 6).
var (
	monthNames = [...]string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
	dowNames   = [...]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
)

// Schedule is a parsed expression. The sets are indexed by value:
// minute and hour from 0, month and day-of-month from 1, day-of-week
// from 0 (7 in the field means Sunday, stored as 0).
type Schedule struct {
	minute, hour [60]bool
	month        [13]bool
	dom          [32]bool
	dow          [7]bool
	// domStar and dowStar say whether each day field was * — the OR rule
	// applies only when both are restricted.
	domStar, dowStar bool
}

// Parse reads a 5-field expression: minute hour day-of-month month
// day-of-week, whitespace-separated, items within a field
// comma-separated. A bad field is an error; an expression naming no
// instant at all is not one here — Parse accepts it and Next returns
// the zero time for it (schedAdd refuses such an expression).
func Parse(expr string) (*Schedule, error) {
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, fmt.Errorf("cron %q has %d fields, want 5 (minute hour day-of-month month day-of-week, as \"0 2 * * *\")", expr, len(f))
	}
	s := &Schedule{}
	minute, err := parseField(f[0], 0, 59, "minute", nil)
	if err != nil {
		return nil, err
	}
	for i, v := range minute {
		s.minute[i] = v
	}
	hour, err := parseField(f[1], 0, 23, "hour", nil)
	if err != nil {
		return nil, err
	}
	for i, v := range hour {
		s.hour[i] = v
	}
	dom, err := parseField(f[2], 1, 31, "day-of-month", nil)
	if err != nil {
		return nil, err
	}
	s.domStar = strings.HasPrefix(f[2], "*") // Vixie: */n counts as a star for the OR rule
	for i, v := range dom {
		s.dom[i+1] = v
	}
	month, err := parseField(f[3], 1, 12, "month", monthNames[:])
	if err != nil {
		return nil, err
	}
	for i, v := range month {
		s.month[i+1] = v
	}
	dow, err := parseField(f[4], 0, 7, "day-of-week", dowNames[:])
	if err != nil {
		return nil, err
	}
	s.dowStar = strings.HasPrefix(f[4], "*")
	for i, v := range dow {
		if v {
			s.dow[i%7] = true
		}
	}
	return s, nil
}

// parseField is one field's set of values, lo..hi inclusive; the
// returned set is indexed v-lo. names, when given, are the field's
// value names in order (jan..dec, sun..sat).
func parseField(field string, lo, hi int, what string, names []string) ([]bool, error) {
	set := make([]bool, hi-lo+1)
	for _, item := range strings.Split(field, ",") {
		if item == "" {
			return set, fmt.Errorf("cron: %s: empty item in %q", what, field)
		}
		rng, stepStr, hasStep := strings.Cut(item, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n < 1 {
				return set, fmt.Errorf("cron: %s: step %q in %q: want a number from 1", what, stepStr, field)
			}
			step = n
		}
		a, b, err := parseRange(rng, lo, hi, what, names, hasStep)
		if err != nil {
			return set, err
		}
		for v := a; v <= b; v += step {
			set[v-lo] = true
		}
	}
	return set, nil
}

// parseRange is the range part of one item (what is left of it after
// its /step): * lo..hi, N-M, N- (N to hi), or N alone — which with a
// step runs N to hi, as Vixie cron reads N/k.
func parseRange(rng string, lo, hi int, what string, names []string, hasStep bool) (a, b int, err error) {
	switch {
	case rng == "*":
		return lo, hi, nil
	case strings.HasPrefix(rng, "*"):
		return 0, 0, fmt.Errorf("cron: %s: %q: * takes no range", what, rng)
	}
	from, to, hasRange := strings.Cut(rng, "-")
	a, err = valueOf(from, what, names, lo, hi)
	if err != nil {
		return 0, 0, err
	}
	switch {
	case !hasRange && hasStep:
		return a, hi, nil // N/k: N to the maximum, every k'th
	case !hasRange:
		return a, a, nil
	case to == "":
		return a, hi, nil // N-
	}
	if b, err = valueOf(to, what, names, lo, hi); err != nil {
		return 0, 0, err
	}
	if b < a {
		return 0, 0, fmt.Errorf("cron: %s: range %q runs backwards", what, rng)
	}
	return a, b, nil
}

// valueOf is one value of a field: a number in lo..hi, or one of names
// (exact, or a prefix no other name shares).
func valueOf(s, what string, names []string, lo, hi int) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("cron: %s: empty value", what)
	}
	if v, err := strconv.Atoi(s); err == nil {
		if v < lo || v > hi {
			return 0, fmt.Errorf("cron: %s: %q is not a value from %d to %d", what, s, lo, hi)
		}
		return v, nil
	}
	if names != nil {
		low := strings.ToLower(s)
		exact, prefix, ambig := -1, -1, false
		for i, n := range names {
			switch {
			case n == low:
				exact = i
			case strings.HasPrefix(n, low):
				if prefix < 0 {
					prefix = i
				} else {
					ambig = true
				}
			}
		}
		switch {
		case exact >= 0:
			return lo + exact, nil
		case !ambig && prefix >= 0:
			return lo + prefix, nil
		case ambig:
			return 0, fmt.Errorf("cron: %s: %q names more than one of %s", what, s, strings.Join(names, ", "))
		}
	}
	return 0, fmt.Errorf("cron: %s: %q is not a value from %d to %d", what, s, lo, hi)
}

// Next is the first instant the expression names strictly after t, in
// t's location: the minute t falls in does not count again, however far
// t is into it. A minute the zone does not have (a spring-forward
// gap) is skipped, not shifted; one it has twice (a fall-back) counts
// the first time. It returns the zero time when the expression names
// nothing within maxYears — "0 0 30 2 *", February 30th.
func (s *Schedule) Next(t time.Time) time.Time {
	loc := t.Location()
	t0 := t
	t = t.Truncate(time.Minute).Add(time.Minute) // strictly after t
	limit := t.AddDate(maxYears, 0, 0)
	for !t.After(limit) {
		yi, mo, d := t.Date()
		if !s.month[uint(mo)] {
			t = time.Date(yi, mo+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		if !s.dayOK(yi, int(mo), d) {
			t = time.Date(yi, mo, d+1, 0, 0, 0, 0, loc)
			continue
		}
		h0 := t.Hour()
		for h := h0; h < 24; h++ {
			if !s.hour[h] {
				continue
			}
			m0 := 0
			if h == h0 {
				m0 = t.Minute()
			}
			for m := m0; m < 60; m++ {
				if !s.minute[m] {
					continue
				}
				c := time.Date(yi, mo, d, h, m, 0, 0, loc)
				if c.Hour() != h || c.Minute() != m {
					continue // the zone skipped this wall clock minute (a DST gap); later minutes of the hour may exist
				}
				if !c.After(t0) {
					// t is in a fall-back's second pass: time.Date reads the
					// repeated wall clock minute as its first, earlier pass.
					continue
				}
				return c
			}
		}
		t = time.Date(yi, mo, d+1, 0, 0, 0, 0, loc)
	}
	return time.Time{}
}

// dayOK is whether day d of month mo in year yi is named, by the
// day-of-month and day-of-week fields and the OR rule between them.
func (s *Schedule) dayOK(yi int, mo int, d int) bool {
	dom, dow := s.dom[d], s.dow[int(time.Date(yi, time.Month(mo), d, 0, 0, 0, 0, time.UTC).Weekday())]
	switch {
	case s.domStar || s.dowStar:
		// Vixie cron: a field starting with * (*, */2) does not OR; the
		// day must be in both sets (a bare * names every day).
		return dom && dow
	default:
		return dom || dow // Vixie cron: either restricted field naming the day fires it
	}
}
