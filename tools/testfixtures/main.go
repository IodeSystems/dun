// Command testfixtures makes the binaries dun's tests run, so that no test
// builds one (Carl, 2026-12-11: "We should NOT build binaries in test.
// Running a binary for artifact conformance seems normal."): this tree's
// dun, built, and the pinned real releases (releases.json), fetched and
// verified into the user's cache (releases.go). make test-build (and test,
// test-pkg, test-changed, test-pinned) run it beside go test; the tests
// wait for what they need (internal/testfixture).
//
//	go run ./tools/testfixtures [-dir DIR] [-releases CACHE]
//
// Every fixture is a file DIR/NAME, written atomically (built to a temp
// name, then renamed; a release is a symlink to its cached binary),
// followed by a marker: NAME.ok when it is ready (its lines are the
// fixture's facts, key=value, for the test to check, and go=<the
// toolchain>), or NAME.err holding the output when it is not. DIR/.building
// holds this process's pid while it runs and is removed when every fixture
// is done; a test waiting on a fixture fails if that pid is gone.
//
// A rebuild that comes out the same leaves NAME and NAME.ok untouched,
// mtime and all, when the .ok is still fresh (newer than the module's Go
// source, testfixture.NewestSource): go test caches a test's result on the
// size and mtime of the files it read, so a test that runs a fixture stays
// cached until the fixture changes.
//
// Nothing else is built: a fake a test runs is the test binary itself (its
// TestMain plays the fake when an env var says so), and a build whose build
// information a test reads is a stand-in file the test gives that build
// information (updatetest.FakeBuilds). docs/decisions.md has why.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
)

func main() {
	dirFlag := flag.String("dir", "", "where to put the fixtures (default <module root>/tmp/testfixtures)")
	relFlag := flag.String("releases", "", "where the releases are cached (default $XDG_CACHE_HOME or ~/.cache, then dun/releases)")
	flag.Parse()
	root, err := moduleRoot()
	if err != nil {
		fatal(err)
	}
	dir := *dirFlag
	if dir == "" {
		dir = filepath.Join(root, "tmp", "testfixtures")
	}
	if dir, err = filepath.Abs(dir); err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fatal(err)
	}
	building := filepath.Join(dir, ".building")
	if err := os.WriteFile(building, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o644); err != nil {
		fatal(err)
	}
	outs, err := os.MkdirTemp(dir, ".tmp-")
	if err != nil {
		fatal(err)
	}
	gover, err := exec.Command("go", "env", "GOVERSION").Output()
	if err != nil {
		fatal(fmt.Errorf("go env GOVERSION: %v", err))
	}
	_, srcMod := testfixture.NewestSource(root)
	b := &builder{root: root, dir: dir, outs: outs,
		goVersion: strings.TrimSpace(string(gover)), srcMod: srcMod}
	cache := *relFlag
	if cache == "" {
		if cache, err = cacheDir(); err != nil {
			fatal(err)
		}
	}
	js, err := jobs(root, cache)
	if err != nil {
		fatal(err)
	}

	prune(dir, js)

	var wg sync.WaitGroup
	for _, j := range js {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.run(j)
		}()
	}
	wg.Wait()
	_ = os.RemoveAll(outs)
	_ = os.Remove(building)

	if len(b.failed) > 0 {
		sort.Strings(b.failed)
		fmt.Fprintf(os.Stderr, "testfixtures: %d failed (%s): see each NAME.err in %s\n", len(b.failed), strings.Join(b.failed, ", "), dir)
		os.Exit(1)
	}
}

// prune removes from dir what no job makes (a fixture of an older
// version of this tool), its markers too.
func prune(dir string, js []job) {
	keep := map[string]bool{}
	for _, j := range js {
		for _, n := range j.names {
			for _, ext := range []string{"", ".ok", ".err"} {
				keep[n+ext] = true
			}
		}
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if n := e.Name(); !strings.HasPrefix(n, ".") && !keep[n] && !e.IsDir() {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "testfixtures:", err)
	os.Exit(1)
}

// moduleRoot is the nearest directory at or above the working directory
// whose go.mod is dun's.
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil && bytes.Contains(b, []byte("module github.com/iodesystems/dun\n")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no dun go.mod at or above the working directory")
		}
		dir = parent
	}
}

// A job makes one or more fixtures, in order. If a step fails, it and
// every fixture after it are marked failed with its output.
type job struct {
	names []string // the fixtures it makes, in order
	do    func(b *builder, j *jobCtx) error
}

type jobCtx struct {
	b    *builder
	next int // the index in names of the fixture being made
	j    job
}

type builder struct {
	root, dir string
	outs      string // build outputs before their rename: in dir
	goVersion string // go env GOVERSION, the .ok's go fact
	srcMod    time.Time

	mu     sync.Mutex
	failed []string
}

func (b *builder) run(j job) {
	c := &jobCtx{b: b, j: j}
	if err := j.do(b, c); err != nil {
		fmt.Fprintf(os.Stderr, "testfixtures: %s: %v\n", strings.Join(j.names[c.next:], ", "), err)
		for _, n := range j.names[c.next:] {
			_ = os.Remove(filepath.Join(b.dir, n+".ok"))
			b.mark(n, ".err", err.Error()+"\n")
			var off *offlineError
			if errors.As(err, &off) {
				continue // the tests that need it skip
			}
			b.mu.Lock()
			b.failed = append(b.failed, n)
			b.mu.Unlock()
		}
		return
	}
	if c.next != len(j.names) {
		panic(fmt.Sprintf("job %v made %d of its fixtures", j.names, c.next))
	}
}

// mark writes name's marker atomically.
func (b *builder) mark(name, ext, body string) {
	p := filepath.Join(b.dir, name+ext)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0o644); err == nil {
		_ = os.Rename(tmp, p)
	}
}

// done puts the next fixture in place: the file src is renamed to it and
// its .ok written with facts ("key=value" lines), unless the fixture there
// is the same file with the same facts and a fresh .ok: then both are left
// as they are (go test's cache reads their mtimes) and src is dropped.
func (c *jobCtx) done(src string, facts ...string) error {
	name := c.j.names[c.next]
	dst := filepath.Join(c.b.dir, name)
	ok := dst + ".ok"
	body := c.b.okBody(facts)
	_ = os.Remove(dst + ".err")
	same, err := sameFile(src, dst)
	if err != nil {
		return err
	}
	if same {
		_ = os.Remove(src)
		if c.b.freshOK(ok, body) {
			c.next++
			return nil
		}
	} else {
		_ = os.Remove(ok) // no fresh .ok for the old binary while it is replaced
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	c.b.mark(name, ".ok", body)
	c.next++
	return nil
}

// okBody is a .ok's text: the facts, then the toolchain's.
func (b *builder) okBody(facts []string) string {
	body := ""
	for _, f := range append(facts, testfixture.GoFact+"="+b.goVersion) {
		body += f + "\n"
	}
	return body
}

// freshOK says the .ok at path says body and is newer than the source.
func (b *builder) freshOK(path, body string) bool {
	old, err := os.ReadFile(path)
	if err != nil || string(old) != body {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.ModTime().After(b.srcMod)
}

// sameFile says the files a and b have the same bytes (false if b is not
// there).
func sameFile(a, b string) (bool, error) {
	fb, err := os.Open(b)
	if err != nil {
		return false, nil
	}
	defer fb.Close()
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	ia, err := fa.Stat()
	if err != nil {
		return false, err
	}
	if ib, err := fb.Stat(); err != nil || ib.Size() != ia.Size() || !ib.Mode().IsRegular() {
		return false, nil
	}
	ba, bb := make([]byte, 1<<20), make([]byte, 1<<20)
	for {
		na, ea := io.ReadFull(fa, ba)
		nb, eb := io.ReadFull(fb, bb)
		if na != nb || !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		if ea == io.EOF || ea == io.ErrUnexpectedEOF {
			return eb == ea, nil
		}
		if ea != nil {
			return false, ea
		}
		if eb != nil {
			return false, eb
		}
	}
}

// out is a new temp path for a build's output, on dir's file system.
func (b *builder) out() (string, error) {
	d, err := os.MkdirTemp(b.outs, "o-")
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "bin"), nil
}

// goCmd runs the go command in dir with env added to the environment.
func goCmd(dir string, env []string, args ...string) error {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go %s (in %s): %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return nil
}

// goBuild builds the package in dir to out: go build -o out args... .
func goBuild(dir string, env []string, out string, args ...string) error {
	return goCmd(dir, env, append(append([]string{"build", "-o", out}, args...), ".")...)
}
