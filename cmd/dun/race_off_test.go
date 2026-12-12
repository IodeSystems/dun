//go:build !race

package main

// raceBuild: the tests run under -race, so the binaries they run are
// -race builds too (raceFixture).
const raceBuild = false
