// Package composition carries the module's standing rule about
// cross-package paths, and the checker that enforces it.
//
// The rule: every production path that crosses a package boundary ships
// with proof of the real composition. Concretely, when a type in one
// package implements an interface declared in a peer package, the
// implementation must carry
//
//	var _ peerpkg.Interface = (*mypkg.Type)(nil)
//
// so the boundary fails to compile when the method goes away, AND at
// least one test in the type's own package must reference the real
// production type, so a test that substitutes a fake for the peer cannot
// stand as the boundary's proof. The incident that wrote this rule
// (st_1m9fxjak3c08v1fz22v8zh, dev round 1): every package's suite was
// green while the boundary was dead end to end, because the tests ran
// against fakes (harness's fake gateLoops; dund's test calling svc.loopCtl
// directly) and the production peerLink was never wired to
// harness.LoopGater — `dunctl loop gate` could not gate in a real dund
// session. A fake proves the fake.
//
// TestCompositionCoverage (composition_test.go) parses the whole module
// and fails when a cross-package pair — an interface in one package
// implemented by a type in a peer package — has no compile-time
// assertion, or has one but no _test.go in the implementing type's
// package references the production type. Pairs listed in
// testdata/baseline.txt are waived: the baseline is the ratchet, seeded
// from the checker's first run over the module as it stood, and it only
// ever shrinks. A new boundary that ships without its assertion, or
// with its assertion proven only by fakes, fails the suite.
//
// The checker is deliberately structural (go/ast, no type-checking):
// it matches method names and normalized signatures, so it can run over
// the whole module in a unit test. Known blind spots, all in the
// permissive direction (a missed pair is invisible to the ratchet, never
// a false failure): generic types and interfaces are not matched,
// methods promoted from embedded fields of external packages are not
// resolved, and a test in a peer package that drives an exported
// production type by selector does not count as that type's real-type
// test — the reference must be in the type's own package, where an
// unexported production type can be driven at all.
package composition
