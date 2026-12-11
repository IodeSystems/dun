package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// The dun binaries the tests build, each built once per run and, on a full
// run, started from TestMain (prebuild): the tests that run them are
// parallel, and Go starts a parallel test only once every serial one is
// done, so a build started by its test began after cmd/dun's whole serial
// part. Started first, the builds (links, mostly: the compiles are in the
// build cache) overlap that part (docs/notes/test-times.md, 2026-12-11).
var (
	// cliBuild is testDun's: CGO_ENABLED=0, no ldflags.
	cliBuild = &goBuild{name: "dun", env: []string{"CGO_ENABLED=0"}}
	// adoptV1, adoptV2 are the adoption test's two builds, which differ
	// only in the version they are stamped with.
	adoptV1 = &goBuild{name: "adopt-v1/dun", args: versionArgs("v9.9.1"), env: []string{"GOWORK=off"}}
	adoptV2 = &goBuild{name: "adopt-v2/dun", args: versionArgs("v9.9.2"), env: []string{"GOWORK=off"}}
)

func versionArgs(ver string) []string {
	args := []string{"-ldflags", "-X main.version=" + ver}
	if raceBuild {
		args = append(args, "-race")
	}
	return args
}

// goBuild is one `go build` of this package, done at most once.
type goBuild struct {
	name string   // the binary's path under DUN_HOME/bin
	args []string // build flags besides -o
	env  []string // added to the environment

	prep sync.Once
	cmd  *exec.Cmd
	exe  string

	once sync.Once
	err  string
}

// prepare fixes the command and its environment. TestMain calls it before
// any test runs: a serial test's t.Setenv (HOME, DUN_HOME) must not reach
// a build that runs beside it.
func (b *goBuild) prepare() {
	b.prep.Do(func() {
		b.exe = filepath.Join(os.Getenv("DUN_HOME"), "bin", filepath.FromSlash(b.name))
		b.cmd = exec.Command("go", append(append([]string{"build", "-o", b.exe}, b.args...), ".")...)
		b.cmd.Env = append(os.Environ(), b.env...)
	})
}

func (b *goBuild) run() {
	b.once.Do(func() {
		b.prepare()
		if out, err := b.cmd.CombinedOutput(); err != nil {
			b.err = fmt.Sprintf("go build %s: %v\n%s", b.name, err, out)
		}
	})
}

// get waits for the build (starting it if TestMain did not) and answers
// the binary, failing t if it did not build.
func (b *goBuild) get(t *testing.T) string {
	t.Helper()
	b.run()
	if b.err != "" {
		t.Fatal(b.err)
	}
	return b.exe
}

// copyTo copies the built binary to dst (a test that may write over its
// binary, as a handover does, has its own copy).
func (b *goBuild) copyTo(t *testing.T, dst string) {
	t.Helper()
	src := b.get(t)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// prebuild starts every build in the background, on a run of the whole
// package (no -run, not -short, not -list): a run of some tests builds
// only what they ask for, when they ask.
func prebuild() {
	flag.Parse()
	if testing.Short() {
		return
	}
	for _, f := range []string{"test.run", "test.list", "test.skip"} {
		if fl := flag.Lookup(f); fl != nil && fl.Value.String() != "" {
			return
		}
	}
	for _, b := range []*goBuild{cliBuild, adoptV1, adoptV2} {
		b.prepare()
		go b.run()
	}
}
