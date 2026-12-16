package cron

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the DST tests name zones; keep them hermetic
)

func TestParse(t *testing.T) {
	for _, ok := range []string{
		"* * * * *",
		"0 2 * * *",
		"*/15 9-17/2 * * mon-fri",
		"0 0 1 jan *",
		"30 9 * * SAT",
		"0 9 * * 7",    // 7 is Sunday
		"5/20 * * * *", // N/k: 5 to 59, every 20th
		"10- * * * *",  // N-: 10 to 59
		"0 12 15 * mon",
		"0,30 8-10 * * *",
		"0 0 * * mon,wed,tue", // names may repeat across items
	} {
		if _, err := Parse(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"",
		"* * * *",
		"* * * * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * 32 * *",
		"* * * 0 *",
		"* * * 13 *",
		"* * * * 8",
		"10-5 * * * *",
		"*/0 * * * *",
		"*/x * * * *",
		"1,,2 * * * *",
		"a b c d e",
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	// An ambiguous name says so; a unique abbreviation works.
	if _, err := Parse("0 0 * * s"); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Errorf("s (sun/sat): %v", err)
	}
	if _, err := Parse("0 0 * ju *"); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Errorf("ju (jun/jul): %v", err)
	}
	if _, err := Parse("0 0 * * tu"); err != nil {
		t.Errorf("tu: %v", err)
	}
}

// TestNextMatchesBruteForce walks expressions against a plain minute-
// by-minute matcher: the two must agree on every match in a window.
func TestNextMatchesBruteForce(t *testing.T) {
	loc := time.Local
	for _, expr := range []string{
		"*/7 * * * *",
		"30 9 * * *",
		"0 2 * * mon",
		"0 12 15 * mon",  // the OR rule
		"*/13 */5 * * *", // steps in the hour field too
	} {
		s, err := Parse(expr)
		if err != nil {
			t.Fatalf("%q: %v", expr, err)
		}
		start := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
		prev := start.Add(-time.Minute)
		for i := 0; i < 1000; i++ {
			got := s.Next(prev)
			if got.IsZero() {
				t.Fatalf("%q: no match within the window", expr)
			}
			// brute force: the first matching minute after prev
			var want time.Time
			for m := prev.Add(time.Minute); ; m = m.Add(time.Minute) {
				if matches(s, m) {
					want = m
					break
				}
				if !m.Before(got) {
					t.Fatalf("%q: Next(%v) = %v, but no minute up to it matches", expr, prev, got)
				}
			}
			if !want.Equal(got) {
				t.Fatalf("%q: Next(%v) = %v, brute force says %v", expr, prev, got, want)
			}
			prev = got
			if prev.After(start.Add(4 * 24 * time.Hour)) {
				break
			}
		}
	}
}

// matches is the definition, written out plainly, for the test above.
func matches(s *Schedule, t time.Time) bool {
	if !s.minute[t.Minute()] || !s.hour[t.Hour()] || !s.month[int(t.Month())] {
		return false
	}
	return s.dayOK(t.Year(), int(t.Month()), t.Day())
}

func TestNextWallClock(t *testing.T) {
	loc := time.Local
	cases := []struct {
		expr string
		from time.Time
		want time.Time
	}{
		// Strictly after: the minute one is in does not fire twice.
		{"*/5 * * * *", time.Date(2026, 10, 27, 10, 0, 0, 0, loc), time.Date(2026, 10, 27, 10, 5, 0, 0, loc)},
		{"*/5 * * * *", time.Date(2026, 10, 27, 10, 4, 59, 5e8, loc), time.Date(2026, 10, 27, 10, 5, 0, 0, loc)},
		{"*/5 * * * *", time.Date(2026, 10, 27, 10, 5, 30, 0, loc), time.Date(2026, 10, 27, 10, 10, 0, 0, loc)},
		// Across the day, month and year.
		{"0 2 * * *", time.Date(2026, 10, 27, 14, 0, 0, 0, loc), time.Date(2026, 10, 28, 2, 0, 0, 0, loc)},
		{"0 0 1 * *", time.Date(2026, 10, 31, 23, 0, 0, 0, loc), time.Date(2026, 11, 1, 0, 0, 0, 0, loc)},
		{"0 0 1 jan *", time.Date(2026, 6, 1, 12, 0, 0, 0, loc), time.Date(2027, 1, 1, 0, 0, 0, 0, loc)},
		// The OR rule: the 15th or a Monday, whichever comes first.
		{"0 12 15 * mon", time.Date(2026, 10, 14, 13, 0, 0, 0, loc), time.Date(2026, 10, 15, 12, 0, 0, 0, loc)},
		{"0 12 15 * mon", time.Date(2026, 10, 15, 12, 0, 0, 0, loc), time.Date(2026, 10, 19, 12, 0, 0, 0, loc)},
		// Feb 29 across a non-leap year.
		{"0 0 29 2 *", time.Date(2027, 6, 1, 0, 0, 0, 0, loc), time.Date(2028, 2, 29, 0, 0, 0, 0, loc)},
		// 7 is Sunday, as 0 is.
		{"0 9 * * 7", time.Date(2026, 10, 27, 10, 0, 0, 0, loc), time.Date(2026, 11, 1, 9, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		s, err := Parse(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Next(c.from); !got.Equal(c.want) {
			t.Errorf("%q from %v: %v, want %v", c.expr, c.from, got, c.want)
		}
	}
	// February 30th names nothing: the zero time, not a panic.
	s, _ := Parse("0 0 30 2 *")
	if got := s.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, loc)); !got.IsZero() {
		t.Errorf("Feb 30: %v", got)
	}
}

// TestNextDST is the promise this trigger makes: the expression's
// wall-clock minutes survive a DST change, and a minute the zone does
// not have is skipped, not shifted.
func TestNextDST(t *testing.T) {
	nyc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// Spring forward 2026-03-08: 02:00 does not exist. "30 2" on that
	// day names nothing; the next 2:30 is the day after.
	s, err := Parse("30 2 * * *")
	if err != nil {
		t.Fatal(err)
	}
	got := s.Next(time.Date(2026, 3, 8, 1, 0, 0, 0, nyc))
	want := time.Date(2026, 3, 9, 2, 30, 0, 0, nyc)
	if !got.Equal(want) || got.Hour() != 2 || got.Minute() != 30 {
		t.Errorf("gap: %v, want %v", got, want)
	}
	// A daily 9:00 keeps its wall clock across the change: March 7
	// (EST) to March 8 (EDT), one hour of real time apart.
	s, _ = Parse("0 9 * * *")
	got = s.Next(time.Date(2026, 3, 7, 9, 0, 0, 0, nyc))
	want = time.Date(2026, 3, 8, 9, 0, 0, 0, nyc)
	if !got.Equal(want) || got.Hour() != 9 || got.Minute() != 0 {
		t.Errorf("spring: %v, want %v", got, want)
	}
	if gotOffset, wantOffset := got.Format("-07:00"), "-04:00"; gotOffset != wantOffset {
		t.Errorf("spring: offset %s, want %s (the zone moved, the wall clock did not)", gotOffset, wantOffset)
	}
	// Fall back 2026-11-01: 01:30 comes twice; the first (EDT) counts.
	s, _ = Parse("30 1 * * *")
	got = s.Next(time.Date(2026, 11, 1, 0, 0, 0, 0, nyc))
	if got.Hour() != 1 || got.Minute() != 30 || got.Format("-07:00") != "-04:00" {
		t.Errorf("fall: %v (%s), want 01:30 EDT", got, got.Format("-07:00"))
	}
}
