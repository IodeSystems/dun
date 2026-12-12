package updatetest

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/iodesystems/dun/internal/update"
)

// Fake builds: a stand-in file with the build information of a build the
// test does not make (a release, a go install at a module version, a
// stamped source build), so that no test builds a binary to have its build
// information read (tools/testfixtures, docs/decisions.md). What reads a
// file's build information in dun reads it through update.ReadBuildInfo;
// UseFakeBuilds answers a stand-in's there first. A stand-in is known by
// its bytes, so a copy of it (a test that places it in a folder, or an
// update that keeps the old one) has the same build information.
//
// The text a fake is given is what `go version -m` prints for the build,
// without the file name (debug.ParseBuildInfo): recorded from the real
// build of that kind, so what is read is what the go command writes.

var fakes struct {
	mu sync.Mutex
	by map[[32]byte]*debug.BuildInfo
}

var using atomic.Bool

// maxFake is the largest file looked up: stand-ins are small, and a real
// binary is never read whole to be looked up.
const maxFake = 64 << 10

// UseFakeBuilds makes update.ReadBuildInfo answer FakeBuild's stand-ins.
// Call it in TestMain before m.Run: it sets a variable the tests read.
func UseFakeBuilds() {
	if using.Swap(true) {
		return
	}
	real := update.ReadBuildInfo
	update.ReadBuildInfo = func(path string) (*debug.BuildInfo, error) {
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Size() <= maxFake {
			if b, err := os.ReadFile(path); err == nil {
				fakes.mu.Lock()
				bi := fakes.by[sha256.Sum256(b)]
				fakes.mu.Unlock()
				if bi != nil {
					return bi, nil
				}
			}
		}
		return real(path)
	}
}

// FakeBuild writes body to path (executable, its folder made) and gives
// it the build information info (`go version -m`'s text). It fails t
// unless UseFakeBuilds was called, or if info does not parse.
func FakeBuild(t testing.TB, path string, body []byte, info string) string {
	t.Helper()
	if !using.Load() {
		t.Fatal("updatetest.FakeBuild: the package's TestMain must call updatetest.UseFakeBuilds")
	}
	if len(body) > maxFake {
		t.Fatalf("updatetest.FakeBuild: a stand-in of %d bytes (at most %d)", len(body), maxFake)
	}
	bi, err := debug.ParseBuildInfo(info)
	if err != nil {
		t.Fatalf("updatetest.FakeBuild: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o755); err != nil {
		t.Fatal(err)
	}
	fakes.mu.Lock()
	if fakes.by == nil {
		fakes.by = map[[32]byte]*debug.BuildInfo{}
	}
	fakes.by[sha256.Sum256(body)] = bi
	fakes.mu.Unlock()
	return path
}
