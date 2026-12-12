package main

// The dun binaries these tests run are built by tools/testfixtures (make
// test builds them beside go test; internal/testfixture waits for them),
// not by the tests: a test runs binaries, it does not build them (Carl,
// 2026-12-11).

// raceFixture names the -race build of a fixture when the tests run under
// -race (raceBuild), so a binary they start is checked the same way
// (make test-fixtures RACE=1 builds those).
func raceFixture(name string) string {
	if raceBuild {
		return name + ".race"
	}
	return name
}
