// Command testfixtures builds the binaries dun's tests run, so that no test
// builds one (Carl, 2026-12-11: "We should NOT build binaries in test.
// Running a binary for artifact conformance seems normal."). make test,
// test-pkg, test-changed and test-pinned run it beside go test; the tests
// wait for what they need (internal/testfixture).
//
//	go run ./tools/testfixtures -dir DIR [-race]
//
// Every fixture is a file DIR/NAME, written atomically (built to a temp
// name, then renamed), followed by a marker: NAME.ok when it built (its
// lines are the fixture's facts, key=value, for the test to check), or
// NAME.err holding the build's output when it did not. DIR/.building holds
// this process's pid while it runs and is removed when every fixture is
// done; a test waiting on a fixture fails if that pid is gone.
//
// Each fixture is built with exactly the flags its test used when the test
// built it (the test's comment says what it proves with them). -race adds
// the race-detector builds the cmd/dun tests ask for when they themselves
// run under -race (NAME.race); make test does not run -race.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

func main() {
	dirFlag := flag.String("dir", "", "where to put the fixtures (default <module root>/tmp/testfixtures)")
	race := flag.Bool("race", false, "also build the -race variants (NAME.race)")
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
	// Sources are made outside the repository (a module copy inside it
	// would be found by git and the go command's VCS stamping, as the
	// real checkout); outputs are made in dir, so the last step is a
	// rename on one file system.
	work, err := os.MkdirTemp("", "dun-testfixtures-")
	if err != nil {
		fatal(err)
	}
	outs, err := os.MkdirTemp(dir, ".tmp-")
	if err != nil {
		fatal(err)
	}
	b := &builder{root: root, dir: dir, work: work, outs: outs}

	var wg sync.WaitGroup
	for _, j := range jobs(*race) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.run(j)
		}()
	}
	wg.Wait()
	_ = chmodAll(work) // the module caches -modcacherw left writable; to be sure
	_ = os.RemoveAll(work)
	_ = os.RemoveAll(outs)
	_ = os.Remove(building)

	if len(b.failed) > 0 {
		sort.Strings(b.failed)
		fmt.Fprintf(os.Stderr, "testfixtures: %d failed (%s): see each NAME.err in %s\n", len(b.failed), strings.Join(b.failed, ", "), dir)
		os.Exit(1)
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

// A job makes one or more fixtures, in order (a later one may need the
// state an earlier one left: the update fixtures' checkout is committed,
// then modified). If a step fails, it and every fixture after it are
// marked failed with its output.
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
	work      string // sources: a temp dir outside the repository
	outs      string // build outputs before their rename: in dir

	mu     sync.Mutex
	failed []string
}

func (b *builder) run(j job) {
	c := &jobCtx{b: b, j: j}
	if err := j.do(b, c); err != nil {
		fmt.Fprintf(os.Stderr, "testfixtures: %s: %v\n", strings.Join(j.names[c.next:], ", "), err)
		for _, n := range j.names[c.next:] {
			b.mark(n, ".err", err.Error()+"\n")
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

// done puts the next fixture in place: src (a file or a directory) is
// renamed to it and its .ok written with facts ("key=value" lines).
func (c *jobCtx) done(src string, facts ...string) error {
	name := c.j.names[c.next]
	dst := filepath.Join(c.b.dir, name)
	_ = os.RemoveAll(dst)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	body := ""
	for _, f := range facts {
		body += f + "\n"
	}
	c.b.mark(name, ".ok", body)
	c.next++
	return nil
}

// out is a new temp path for a build's output, on dir's file system.
func (b *builder) out() (string, error) {
	d, err := os.MkdirTemp(b.outs, "o-")
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "bin"), nil
}

// src is a new temp dir for a source tree.
func (b *builder) src(name string) (string, error) {
	return os.MkdirTemp(b.work, name+"-")
}

// chmodAll makes every directory under dir writable (a module cache's are
// read-only), for the RemoveAll after.
func chmodAll(dir string) error {
	return filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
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

// gitCmd runs git in dir with no system or user config and a fixed
// identity, and no GIT_* variable from the caller (a hook's GIT_DIR would
// aim it at the real repository).
func gitCmd(dir string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(noGitEnv(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s (in %s): %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return nil
}

// noGitEnv is the environment without a GIT_* variable.
func noGitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

// writeFiles writes each path (relative to dir) with its body.
func writeFiles(dir string, files map[string]string) error {
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// copyCheckout copies this checkout's module into dst: the files
// `git ls-files --cached --others --exclude-standard` lists at the module
// root (tracked, and untracked but not ignored, so a copy builds the tree
// under test, edits included). Listing reads the repository, never writes
// it (GIT_OPTIONAL_LOCKS=0). .git is never copied: in a linked worktree it
// is a FILE naming the real gitdir, and copied, it would make the copy the
// real repository (fleet-ops 3a32161).
func copyCheckout(root, dst string) error {
	ls := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	ls.Dir = root
	ls.Env = append(noGitEnv(), "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	ls.Stderr = &stderr
	list, err := ls.Output()
	if err != nil {
		return fmt.Errorf("git ls-files in %s: %v\n%s", root, err, stderr.Bytes())
	}
	n := 0
	for _, rel := range strings.Split(string(list), "\x00") {
		if rel == "" || hasGitPart(rel) {
			continue
		}
		ok, err := copyEntry(filepath.Join(root, rel), filepath.Join(dst, rel))
		if err != nil {
			return err
		}
		if ok {
			n++
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "go.mod")); err != nil || n < 100 {
		return fmt.Errorf("the copy of the checkout has %d files and go.mod: %v", n, err)
	}
	return nil
}

func hasGitPart(rel string) bool {
	for _, p := range strings.Split(filepath.ToSlash(rel), "/") {
		if p == ".git" {
			return true
		}
	}
	return false
}

// copyEntry copies one listed file, a symlink as a symlink, keeping the
// executable bit. A path listed but gone or a directory (a nested
// repository) is skipped: false.
func copyEntry(src, dst string) (bool, error) {
	fi, err := os.Lstat(src)
	if err != nil || fi.IsDir() {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return false, err
		}
		return true, os.Symlink(target, dst)
	}
	if !fi.Mode().IsRegular() {
		return false, nil
	}
	in, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fi.Mode().Perm()|0o200)
	if err != nil {
		return false, err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return false, err
	}
	return true, out.Close()
}
