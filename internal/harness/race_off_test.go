//go:build !race

package harness

// raceScale stretches a test's time limit under -race, which runs this
// package's code (and the fakes built from it) several times slower.
const raceScale = 1
