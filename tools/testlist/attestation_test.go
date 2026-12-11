package main

import (
	"go/token"
	"os"
	"strings"
	"testing"
)

// This file pins the listing's NAME FORMS against the parser a reviewer's
// feature.attest citation goes through, so that a spec proved by a non-Go
// test can be attested: D2's promise is that a spec attributed to a
// non-Go test the listing names is accepted, and the "cannot list it"
// refusal is not raised.
//
// The attestation path in aw4 (verified against the checkout at the time
// this test was written):
//
//   - project.ListTests (internal/project/run.go) takes every non-empty
//     stdout line of the project's test_suite.list as one test name,
//     trimmed and kept verbatim.
//   - The attest command (internal/command/command.go, resolveTests /
//     listTests) matches the cited name against those printed names in
//     two stages: (a) exact equality with a printed line — accepted as a
//     whole bare name, slashes included; (b) otherwise ParseTestRef
//     (internal/project/testref.go) re-parses the citation, and the
//     result must resolve to a printed bare name in a declaring package,
//     else it is refused as unknown or misplaced.
//
// ParseTestRef splits a name at its LAST slash only when the segment
// after the slash is a bare Go identifier (go/token.IsIdentifier,
// Unicode-aware) and the part before it holds no space or tab:
//
//	i := strings.LastIndex(s, "/")
//	if i <= 0 {
//		return TestRef{Name: s}
//	}
//	pkg, name := s[:i], s[i+1:]
//	if !token.IsIdentifier(name) || strings.ContainsAny(pkg, " \t") {
//		return TestRef{Name: s}
//	}
//	return TestRef{Package: pkg, Name: name}
//
// It never errors — but a name whose last slash-segment IS a bare Go
// identifier loses its whole-name reading: it becomes a Go package ref
// whose package/name must then exist among the Go listing. A jest path
// printed without its ".test.ts" tail, or any printed name ending in a
// bare identifier segment, would be re-split and could be refused at
// attest time even though the listing prints it. So the contract is:
// every printed name either holds no slash, or ends in a segment that is
// NOT a bare Go identifier (node-ids carry "." and "::", jest paths
// carry ".test.ts"). The entry point's name form is the contract; a
// mismatch is fixed here at the source, not worked around in the
// attestation. This test checks the real printed listing against that
// rule, and carries negative controls so it cannot pass vacuously.

// parseTestRef mirrors aw4's ParseTestRef (internal/project/testref.go):
// it returns the package part of a name aw4 would re-split at the last
// slash, and "" when the whole name survives as one bare test name.
func parseTestRef(s string) (pkg, name string) {
	i := strings.LastIndex(s, "/")
	if i <= 0 {
		return "", s
	}
	p, n := s[:i], s[i+1:]
	if !token.IsIdentifier(n) || strings.ContainsAny(p, " \t") {
		return "", s
	}
	return p, n
}

// attestationAccepted mirrors the attest resolution for a citation t
// against the set of printed names known: stage (a), exact equality with
// a printed line, is accepted; otherwise the citation is re-parsed and
// its name segment must itself be printed (the package-placement check
// that can still refuse a split citation is not modelled — it only
// refuses, and nothing here should reach it).
func attestationAccepted(t string, known map[string]bool) bool {
	if known[t] {
		return true
	}
	_, name := parseTestRef(t)
	return known[name] && name != t
}

func splitNames(stdout string) []string {
	var names []string
	for _, line := range strings.Split(strings.TrimRight(stdout, "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	return names
}

// TestListingNameFormsSurviveAttestationParsing runs the entry point over
// the real checkout and asserts, for EVERY printed name: it survives
// aw4's name parsing as one whole bare name (never re-split into a Go
// package ref), and an attestation citing it verbatim is accepted. Then
// negative controls show both halves discriminate: a name ending in a
// bare identifier segment is re-split, and a citation the listing does
// not name is refused.
func TestListingNameFormsSurviveAttestationParsing(t *testing.T) {
	t.Parallel() // its own process; the listing it reads is shared
	root := repoRoot(t)
	stdout, stderr, code := runEntryFullPath(t, root)
	if code != 0 {
		t.Fatalf("exit status %d, want 0\nstderr:\n%s", code, stderr)
	}
	names := splitNames(stdout)
	if len(names) == 0 {
		t.Fatalf("the listing prints no names at all, so no spec can be attested\nstderr:\n%s", stderr)
	}
	known := make(map[string]bool, len(names))
	for _, n := range names {
		known[n] = true
	}

	// The pin, on every printed name.
	for _, n := range names {
		if pkg, name := parseTestRef(n); pkg != "" {
			t.Errorf("listed name %q would be re-split by aw4's ParseTestRef as package %q / name %q: "+
				"attesting it could be refused as unknown or misplaced, so the entry point must not print it", n, pkg, name)
		}
		if !attestationAccepted(n, known) {
			t.Errorf("attesting the listed name %q verbatim would be refused", n)
		}
	}

	// The D2 scenario, named: the Python proof test under examples/ is
	// listed under its node-id, and citing that exact name is accepted.
	const pyName = "examples/harbor/test_dun_agent.py::T::test_arms_run_lean_no_profile_flag"
	if !known[pyName] {
		t.Errorf("the Python proof test is missing from the listing, so a spec attributed to it cannot be attested: want %q", pyName)
	} else if !attestationAccepted(pyName, known) {
		t.Errorf("attesting %q is refused", pyName)
	}
	// The jest shape must be present too when the toolchain is installed;
	// its name form is the other slash-bearing shape the pin must cover.
	jestBin := root + "/mobile/node_modules/.bin/jest"
	if _, err := os.Stat(jestBin); err != nil {
		t.Logf("mobile jest is not installed (%v); the jest name form is covered by the negative controls below instead", err)
	} else {
		found := false
		for _, n := range names {
			if strings.HasPrefix(n, "mobile/test/") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("the TS toolchain is installed but no mobile/ jest test appears on the listing")
		}
	}

	// Negative controls: the pin must discriminate, or it proves nothing.
	knownSet := map[string]bool{}
	knownSet["TestExample"] = true
	knownSet[pyName] = true
	knownSet["mobile/test/toolcalls.test.ts"] = true
	for _, c := range []struct {
		name string
		cite string
		want bool
	}{
		{"node-id cited verbatim", pyName, true},
		{"jest path cited verbatim", "mobile/test/toolcalls.test.ts", true},
		{"bare go identifier", "TestExample", true},
		{"name the listing does not print", "TestAbsent", false},
		// The mismatch class the pin guards: a slash-bearing name whose
		// last segment is a bare Go identifier is re-split, and the split
		// name "toolcalls" is not printed, so the citation is refused.
		{"jest path without its .test.ts tail", "mobile/test/toolcalls", false},
		{"package-style go ref", "internal/tui/TestFoo", false},
	} {
		if got := attestationAccepted(c.cite, knownSet); got != c.want {
			t.Errorf("%s: attesting %q = %v, want %v", c.name, c.cite, got, c.want)
		}
	}
	// And the split rule itself must fire on the mismatch class only.
	for _, c := range []struct {
		in      string
		wantPkg string
	}{
		{"mobile/test/toolcalls", "mobile/test"},
		{"internal/tui/TestFoo", "internal/tui"},
		{"mobile/test/toolcalls.test.ts", ""},
		{pyName, ""},
		{"TestExample", ""},
		{"/leading", ""},
		{"/leading/slash", "/leading"}, // only a slash AT index 0 keeps whole
	} {
		pkg, _ := parseTestRef(c.in)
		if pkg != c.wantPkg {
			t.Errorf("parseTestRef(%q) package = %q, want %q", c.in, pkg, c.wantPkg)
		}
	}
}