// Package testlint runs github.com/iodesystems/std/testlint over dun's
// tests: no time.Sleep, no go tool, no wall-clock deadline but the test's
// own, no failing testwait.Within (rules sleep, gotool, timer and within;
// std/testlint's package doc has each rule, its message and why, with
// Carl's words from 2026-12-11 and 2026-12-26). The rules moved to std on
// 2026-12-26 (docs/decisions.md "testwait and testlint live in std"); dun
// keeps its reviewed exceptions here, in allow.txt, and has no rules of its
// own.
//
// What a test runs of this tree is the test binary run again, as the
// program (docs/decisions.md "Tests need no prebuilt fixtures"); the real
// pinned releases a test runs it fetches itself (internal/testfixture).
// The check is a test, so make test and CI run it.
package testlint

import (
	"testing"

	"github.com/iodesystems/std/testlint"
)

func TestNoSleepGoToolOrTimerInTests(t *testing.T) {
	testlint.Check(t, testlint.Config{Root: "../..", Allow: "allow.txt"})
}
