package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	for text, want := range map[string]string{
		"Permission is hereby granted,\nfree of charge, to any person":      "MIT",
		"Apache License\n Version 2.0, January 2004":                        "Apache-2.0",
		"GNU GENERAL PUBLIC LICENSE Version 3":                              "GPL",
		"GNU AFFERO GENERAL PUBLIC LICENSE":                                 "AGPL",
		"Mozilla Public License Version 2.0":                                "MPL-2.0",
		"Redistributions in binary form must reproduce the above copyright": "BSD-2-Clause",
		"something else entirely":                                           "",
	} {
		if got := classify(text); got != want {
			t.Errorf("classify(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestNpmAllowed(t *testing.T) {
	for expr, want := range map[string]bool{
		"MIT":                       true,
		"(MIT OR Apache-2.0)":       true,
		"(BSD-3-Clause OR GPL-2.0)": true,
		"MIT AND GPL-3.0":           false,
		"MPL-2.0":                   false,
		"GPL-3.0":                   false,
		"":                          false,
		"SEE LICENSE IN LICENSE":    false,
	} {
		if got := npmAllowed(expr); got != want {
			t.Errorf("npmAllowed(%q) = %v, want %v", expr, got, want)
		}
	}
}

func TestParseLock(t *testing.T) {
	lock := `lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      '@scope/a':
        specifier: ^1.0.0
        version: 1.2.3(react@19.0.0)
      b:
        specifier: ^2.0.0
        version: 2.0.0
    devDependencies:
      dev:
        specifier: ^1
        version: 1.0.0

packages:

  b@2.0.0:
    resolution: {integrity: x}

snapshots:

  '@scope/a@1.2.3(react@19.0.0)':
    dependencies:
      c: 3.0.0
      alias: npm:real@4.0.0
    optionalDependencies:
      d: 5.0.0

  b@2.0.0: {}
`
	lf := parseLock(lock)
	roots, snaps := lf.roots, lf.snaps
	if want := []string{"@scope/a@1.2.3(react@19.0.0)", "b@2.0.0"}; !reflect.DeepEqual(roots, want) {
		t.Errorf("roots = %v, want %v", roots, want)
	}
	if got, want := snaps["@scope/a@1.2.3(react@19.0.0)"].deps, []string{"c@3.0.0", "real@4.0.0", "d@5.0.0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("deps = %v, want %v", got, want)
	}
	if n, v := keyName("@scope/a@1.2.3(react@19.0.0)"); n != "@scope/a" || v != "1.2.3" {
		t.Errorf("keyName = %q %q", n, v)
	}
}

// The host's native package of a dev tool (typescript's, reached through
// vue's optional typescript peer) is installed but never listed: the notices
// are the same bytes on every architecture (docs/notes/build-once-promote.md
// "Reproducible"). A shipped optional peer, one the root depends on, still is.
func TestNpmPackages_HostNativePackage(t *testing.T) {
	dir := t.TempDir()
	lock := `lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      vue:
        specifier: ^3
        version: 3.5.47(typescript@7.0.2)
      lit:
        specifier: ^3
        version: 3.0.0(reactive@1.0.0)
      reactive:
        specifier: ^1
        version: 1.0.0
    devDependencies:
      typescript:
        specifier: ^7
        version: 7.0.2

packages:

  vue@3.5.47:
    resolution: {integrity: x}
    peerDependencies:
      typescript: '*'
    peerDependenciesMeta:
      typescript:
        optional: true

  lit@3.0.0:
    resolution: {integrity: x}
    peerDependencies:
      reactive: '*'
    peerDependenciesMeta:
      reactive:
        optional: true

  reactive@1.0.0:
    resolution: {integrity: x}

  typescript@7.0.2:
    resolution: {integrity: x}

  '@typescript/typescript-linux-x64@7.0.2':
    resolution: {integrity: x}
    cpu: [x64]
    os: [linux]

  '@typescript/typescript-linux-arm64@7.0.2':
    resolution: {integrity: x}
    cpu: [arm64]
    os: [linux]

snapshots:

  vue@3.5.47(typescript@7.0.2):
    optionalDependencies:
      typescript: 7.0.2

  lit@3.0.0(reactive@1.0.0):
    optionalDependencies:
      reactive: 1.0.0

  reactive@1.0.0: {}

  typescript@7.0.2:
    optionalDependencies:
      '@typescript/typescript-linux-arm64': 7.0.2
      '@typescript/typescript-linux-x64': 7.0.2

  '@typescript/typescript-linux-x64@7.0.2':
    optional: true

  '@typescript/typescript-linux-arm64@7.0.2':
    optional: true
`
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pnpm-lock.yaml", lock)
	for _, n := range []string{"vue@3.5.47", "lit@3.0.0", "reactive@1.0.0", "typescript@7.0.2", "@typescript/typescript-linux-x64@7.0.2"} {
		name, version := keyName(n)
		write(filepath.Join("node_modules", name, "package.json"), `{"name":"`+name+`","version":"`+version+`","license":"MIT"}`)
	}
	pkgs, problems, err := npmPackages(dir)
	if err != nil || len(problems) > 0 {
		t.Fatalf("%v %v", problems, err)
	}
	var got []string
	for _, p := range pkgs {
		got = append(got, p.Name)
	}
	if want := []string{"vue", "reactive", "lit"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("listed %v, want %v", got, want)
	}
}

// setExceptions swaps the global exceptions map for one test and restores
// the saved map when the test ends, so a test's waiver never leaks into
// another test's gate.
func setExceptions(t *testing.T, m map[string]string) {
	t.Helper()
	saved := exceptions
	exceptions = m
	t.Cleanup(func() { exceptions = saved })
}

// loadTestExceptions loads the shipped exceptions.txt into a fresh global
// map, restoring the saved map when the test ends.
func loadTestExceptions(t *testing.T) {
	t.Helper()
	setExceptions(t, map[string]string{})
	if err := loadExceptions("exceptions.txt"); err != nil {
		t.Fatal(err)
	}
}

// The elkjs exception is the gate's only waiver for a copyleft package, so
// its entry must say what approved it and where the shipped files' source
// is: the decision (RFX x_1m9k2yezyb86vpjvsrcy86) and the npm package,
// not a person and a repository page.
func TestExceptionsFile_EntryCitesDecisionAndSource(t *testing.T) {
	loadTestExceptions(t)
	reason, ok := exceptions["elkjs"]
	if !ok {
		t.Fatalf("exceptions.txt has no elkjs entry; exceptions: %v", exceptions)
	}
	for _, want := range []string{
		"x_1m9k2yezyb86vpjvsrcy86", // the RFX decision that approved it
		"npm",                      // where the unmodified source is
		"elkjs@0.12.2",             // the npm package, at the shipped version
		"unmodified",               // the shipped files are the npm files
	} {
		if !strings.Contains(reason, want) {
			t.Errorf("elkjs exception %q does not name %q", reason, want)
		}
	}
	for _, stale := range []string{"Carl", "github.com/kieler/elkjs"} {
		if strings.Contains(reason, stale) {
			t.Errorf("elkjs exception %q still cites %q, not the RFX decision and npm source", reason, stale)
		}
	}
}

// elkjsDesk builds a minimal desk tree shipping one copyleft package:
// elkjs@0.12.2, licensed EPL-2.0 OR GPL-3.0-or-later, as mermaid's ELK
// layout pulls it in.
func elkjsDesk(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	lock := `lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      elkjs:
        specifier: ^0.12.2
        version: 0.12.2

packages:

  elkjs@0.12.2:
    resolution: {integrity: x}

snapshots:

  elkjs@0.12.2: {}
`
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pnpm-lock.yaml", lock)
	write(filepath.Join("node_modules", "elkjs", "package.json"),
		`{"name":"elkjs","version":"0.12.2","license":"EPL-2.0 OR GPL-3.0-or-later"}`)
	return dir
}

// With no exception naming it, the copyleft license fails the gate: the
// package is still walked, and npmPackages reports it.
func TestNpmPackages_UnwaivedCopyleftFails(t *testing.T) {
	setExceptions(t, map[string]string{})
	pkgs, problems, err := npmPackages(elkjsDesk(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 || pkgs[0].Name != "elkjs" || pkgs[0].License != "EPL-2.0 OR GPL-3.0-or-later" {
		t.Fatalf("pkgs = %+v, want the elkjs package walked", pkgs)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "npm elkjs@0.12.2") ||
		!strings.Contains(problems[0], "not on the allow-list") {
		t.Fatalf("problems = %v, want one allow-list problem naming npm elkjs@0.12.2", problems)
	}
}

// The shipped exceptions.txt waives the same package: loading it and
// walking the same desk tree reports no problem, so the release check
// passes over a dependency kept only by its recorded decision.
func TestNpmPackages_ExceptionWaivesCopyleft(t *testing.T) {
	loadTestExceptions(t)
	if _, ok := exceptions["elkjs"]; !ok {
		t.Fatalf("exceptions.txt has no elkjs entry; exceptions: %v", exceptions)
	}
	pkgs, problems, err := npmPackages(elkjsDesk(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 0 {
		t.Fatalf("problems = %v, want none with the elkjs exception loaded", problems)
	}
	if len(pkgs) != 1 || pkgs[0].Name != "elkjs" || pkgs[0].Version != "0.12.2" {
		t.Fatalf("pkgs = %+v, want elkjs@0.12.2 listed", pkgs)
	}
}
