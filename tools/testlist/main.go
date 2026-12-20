// Command testlist names every test in dun's corpus, one per line on
// stdout: the Go tests, the Python tests under examples/, and the desk
// (vitest) test files under desk/src/. A listing reader (aw4's project ListTests, behind
// feature attestation and test listing) takes every non-empty stdout line
// as a test name, so the shapes below are chosen to survive that reading:
//
//	Go      bare test identifiers, from `go test ./... -list .*`.
//	Python  unittest node-ids: examples/harbor/test_dun_agent.py::T::test_arms_run_lean_no_profile_flag
//	        (path::Class::method). The tail carries "." and "::", so aw4's
//	        ParseTestRef — which splits a name at its last slash only when
//	        the tail is a bare Go identifier — keeps the whole node-id as
//	        one name.
//	Desk    test-file paths: desk/src/net.test.ts. `vitest list` lines
//	        (`src/x.test.ts > suite > name`) are not listable as-is:
//	        measured 1481 lines / 1358 unique, free-text tails, so one
//	        line per test file (run it from desk/ with
//	        `pnpm exec vitest run <file>`) is the listable form; the
//	        `.test.ts` tail keeps the whole path as one name.
//
// The Python and desk sections degrade on their own: a missing python3 or
// a missing desk/src skips it with a note on stderr and the run still
// exits 0 — a listing that half-runs beats one that refuses. The Go
// section is the backbone: if it fails, the run fails.
//
// Diagnostics go to stderr ONLY. The listing reader takes every non-empty
// stdout line as a name, so a warning printed there would become a name
// that matches nothing.
//
// Usage: go run ./tools/testlist [-root DIR]
// (default root: the nearest ancestor of the working directory whose
// go.mod declares this module).
package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// goIdent is a bare Go identifier: a Go test name as `go test -list` prints it.
var goIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// goStatus are words `go test` prints that are never a test name.
var goStatus = map[string]bool{"ok": true, "FAIL": true, "PASS": true, "SKIP": true, "?": true}

// pyScript loads each test file given as an argument (paths relative to the
// working directory, which is the repo root) and prints one unittest
// node-id per test method: <path>::<Class>::<method>. A file that cannot be
// loaded is noted on stderr and skipped; the rest still list.
const pyScript = `
import importlib.util
import re
import sys
import unittest

def load(path):
    name = re.sub(r"\W", "_", path)
    spec = importlib.util.spec_from_file_location(name, path)
    if spec is None or spec.loader is None:
        raise ImportError("no import spec for " + path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod

for path in sys.argv[1:]:
    try:
        mod = load(path)
    except Exception as e:
        print("testlist: cannot load %s: %s" % (path, e), file=sys.stderr)
        continue
    for cls_name in sorted(vars(mod)):
        obj = getattr(mod, cls_name)
        if not (isinstance(obj, type) and issubclass(obj, unittest.TestCase)):
            continue
        if getattr(obj, "__module__", None) != getattr(mod, "__name__", None):
            continue  # imported, not defined here
        for method in unittest.TestLoader().getTestCaseNames(obj):
            print("%s::%s::%s" % (path, obj.__name__, method))
`

func main() {
	rootFlag := flag.String("root", "", "repo root (default: nearest ancestor of the working directory with dun's go.mod)")
	flag.Parse()
	root, err := findRoot(*rootFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testlist:", err)
		os.Exit(1)
	}
	os.Exit(list(root, os.Stdout, os.Stderr))
}

// findRoot resolves the repo root: the flag if given, else the nearest
// ancestor of the working directory whose go.mod declares dun.
func findRoot(flagRoot string) (string, error) {
	if flagRoot != "" {
		return filepath.Abs(flagRoot)
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("working directory: %w", err)
	}
	for {
		if isDunModule(filepath.Join(dir, "go.mod")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no dun go.mod at or above " + dir + " (pass -root)")
		}
		dir = parent
	}
}

func isDunModule(goMod string) bool {
	b, err := os.ReadFile(goMod)
	if err != nil {
		return false
	}
	return strings.Contains(string(b), "module github.com/iodesystems/dun")
}

// list prints the whole corpus to stdout and returns the exit status.
// Sections run in a fixed order (Go, Python, desk) so the listing is
// deterministic. A degraded Python section is a stderr note and
// the run still exits 0; a failed Go section fails the run.
//
// Names are unique across the whole listing: `go test ./... -list .*`
// prints a bare identifier per package, so the same test name can appear
// once per package that defines it. A repeated name is kept once (the
// reader takes every line as a name; a repeat is a repeat, not a second
// test) and the drop is noted on stderr.
//
// stdout and stderr are the process's in main; the tests pass their own
// (they run list in-process: a test does not build, and `go run` would).
func list(root string, stdout, stderr io.Writer) int {
	bad := false
	seen := map[string]bool{}
	note := func(format string, args ...any) {
		fmt.Fprintf(stderr, "testlist: "+format+"\n", args...)
	}
	dedup := func(sec string, names []string) {
		var uniq []string
		for _, n := range names {
			if seen[n] {
				note("%s: duplicate name dropped: %s", sec, n)
				continue
			}
			seen[n] = true
			uniq = append(uniq, n)
		}
		emit(stdout, uniq)
	}
	goNames, goNote, err := goSection(root)
	if err != nil {
		note("%v", err)
		bad = true
	} else if goNote != "" {
		note("%s", goNote)
	}
	dedup("go", goNames)
	for _, sec := range []struct {
		name string
		fn   func(string) ([]string, string, error)
	}{{"python", pythonSection}, {"desk", deskSection}} {
		names, secNote, err := sec.fn(root)
		if err != nil {
			note("%s section: %v", sec.name, err)
		} else if secNote != "" {
			note("%s section: %s", sec.name, secNote)
		}
		dedup(sec.name, names)
	}
	if bad {
		return 1
	}
	return 0
}

func emit(out io.Writer, names []string) {
	w := bufio.NewWriter(out)
	for _, n := range names {
		fmt.Fprintln(w, n)
	}
	w.Flush()
}

// goSection runs the declared Go listing and keeps the bare identifiers.
// `go test -list` compiles the module's test binaries to ask them: that is
// this tool's job (the Go tests are only known by asking), not a build
// its own tests do to get a binary.
func goSection(root string) ([]string, string, error) {
	cmd := exec.Command("go", "test", "./...", "-list", ".*")
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, "", fmt.Errorf("go test -list failed: %v: %s", err, strings.TrimSpace(stderr.String()))
		}
		return nil, "", fmt.Errorf("go test -list: %w (is go on PATH?)", err)
	}
	var names, dropped []string
	s := bufio.NewScanner(bytes.NewReader(out))
	s.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" {
			continue
		}
		if goIdent.MatchString(line) && !goStatus[line] {
			names = append(names, line)
		} else {
			dropped = append(dropped, line)
		}
	}
	note := ""
	if len(dropped) > 0 {
		note = fmt.Sprintf("go listing: dropped %d non-identifier line(s): %s", len(dropped), strings.Join(dropped, " | "))
	}
	return names, note, nil
}

// deskSection lists every vitest test file under desk/src/ as its
// root-relative path (desk/src/net.test.ts), needing no pnpm install.
// It deliberately lists files,
// not `vitest list` cases: the case lines duplicate (1481 lines, 1358
// unique, measured) and carry free-text tails, so they are not unique
// names; a file path is unique and its .test.ts(x) tail keeps it one
// whole name under ParseTestRef. Walking files needs no pnpm install, so
// the section degrades only when desk/src itself is absent.
func deskSection(root string) ([]string, string, error) {
	base := filepath.Join(root, "desk", "src")
	if _, err := os.Stat(base); err != nil {
		if os.IsNotExist(err) {
			return nil, "no desk/src; skipping the desk section", nil
		}
		return nil, fmt.Sprintf("stat desk/src: %v; skipping the desk section", err), nil
	}
	var files []string
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".test.ts") && !strings.HasSuffix(name, ".test.tsx") {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return relErr
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Sprintf("walking desk/src: %v; skipping the desk section", err), nil
	}
	if len(files) == 0 {
		return nil, "no desk test files under desk/src; nothing to list there", nil
	}
	return files, "", nil
}

// pythonSection lists every test method under examples/ as a node-id.
// Missing python3, or a file that will not load, degrades the section.
func pythonSection(root string) ([]string, string, error) {
	py, err := exec.LookPath("python3")
	if err != nil {
		return nil, "python3 not found; skipping the examples/ section", nil
	}
	var files []string
	err = filepath.WalkDir(filepath.Join(root, "examples"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".py") && (strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py")) {
			rel, relErr := filepath.Rel(root, p)
			if relErr != nil {
				return relErr
			}
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Sprintf("walking examples/: %v; skipping the Python section", err), nil
	}
	if len(files) == 0 {
		return nil, "no Python test files under examples/; nothing to list there", nil
	}
	args := append([]string{"-B", "-"}, files...)
	cmd := exec.Command(py, args...)
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(pyScript)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Sprintf("python listing failed: %v: %s; skipping the Python section", err, strings.TrimSpace(stderr.String())), nil
	}
	var names []string
	s := bufio.NewScanner(bytes.NewReader(out))
	for s.Scan() {
		if line := strings.TrimSpace(s.Text()); line != "" {
			names = append(names, line)
		}
	}
	note := strings.TrimSpace(stderr.String())
	return names, note, nil
}
