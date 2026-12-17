package acpgw

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update/updatetest"
)

// The fake duns the update tests run: each is a small script that runs
// this test binary as a dun of one kind (a release, a go install, a plain
// build, a source build), and has that kind's build information
// (updatetest.FakeBuild, recorded from the real build of that kind), so
// that no test builds one (tools/testfixtures, docs/decisions.md). The
// fake (fakeDunMain, from TestMain):
//
//   - --version prints "dun <version>";
//   - update is a fake of dun's own updater: it moves to the version in
//     <exe>.to, writes <exe>.version and logs its arguments to <exe>.runs;
//     with <exe>.nochannel, it is a dun update from before --channel and
//     refuses that flag as the old one did;
//   - anything else is the fake ACP agent (TestMain's) at its version.
//
// <exe> is the script, so a test that lets one write beside itself
// places it in a folder of its own.

// fakeDunEnvVar is the fake's version; fakeDunExeEnv the script's path.
const (
	fakeDunEnvVar = "ACPGW_FAKE_DUN"
	fakeDunExeEnv = "ACPGW_FAKE_DUN_EXE"
)

// fakeDunCheckout is the checkout the modified source build names
// (-X main.srcDir), as its build information says it.
const fakeDunCheckout = "/home/me/src/fakedun"

// fakeDunKinds is each kind's version and build information, as
// `go version -m` printed it for the fake dun tools/testfixtures built
// before 2026-12-12 (example.com/fakedun; the DefaultGODEBUG line left out).
var fakeDunKinds = map[string]struct{ version, build string }{
	// -trimpath -buildvcs=false -tags release -ldflags "-X main.version=v0.20.0"
	"rel": {"v0.20.0", `go	go1.26.11
path	example.com/fakedun
mod	example.com/fakedun	(devel)
build	-buildmode=exe
build	-compiler=gc
build	-tags=release
build	-trimpath=true
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`},
	// -buildvcs=false -ldflags "-X main.version=dev"
	"plain": {"dev", `go	go1.26.11
path	example.com/fakedun
mod	example.com/fakedun	(devel)
build	-buildmode=exe
build	-compiler=gc
build	-ldflags="-X main.version=dev"
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`},
	// make install's stamp, outside version control
	"src-routes": {"v0.19.0-27-gabcdef1", `go	go1.26.11
path	example.com/fakedun
mod	example.com/fakedun	(devel)
build	-buildmode=exe
build	-compiler=gc
build	-ldflags="-X main.srcDir=/the/checkout -X main.version=v0.19.0-27-gabcdef1"
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`},
	"src-auto": {"v0.20.0", `go	go1.26.11
path	example.com/fakedun
mod	example.com/fakedun	(devel)
build	-buildmode=exe
build	-compiler=gc
build	-ldflags="-X main.srcDir=/c -X main.version=v0.20.0"
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`},
	// from a modified git checkout, stamped with it
	"src": {"v0.19.0-27-gabcdef1-dirty", `go	go1.26.11
path	example.com/fakedun
mod	example.com/fakedun	v0.0.0-20260101000000-73979f1c7c2e+dirty
build	-buildmode=exe
build	-compiler=gc
build	-ldflags="-X main.srcDir=` + fakeDunCheckout + ` -X main.version=v0.19.0-27-gabcdef1-dirty"
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
build	vcs=git
build	vcs.revision=73979f1c7c2ef055b4916620001dc98a4d893cbd
build	vcs.time=2026-01-01T00:00:00Z
build	vcs.modified=true
`},
	// go install example.com/fakedun@v1.2.3 (no -X: the module's own default)
	"gi": {"v0.0.0", `go	go1.26.11
path	example.com/fakedun
mod	example.com/fakedun	v1.2.3	h1:W0is2YKPH8YrFVpLTu0ECkDZ+RodSAIPIXQ2FOMYmM8=
build	-buildmode=exe
build	-compiler=gc
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`},
	// releaseinstall_test.go's source build of an old dun: make install's
	// stamp, outside version control (example.com/olddun)
	"old-src": {"v0.19.0-27-gabcdef1", `go	go1.26.11
path	example.com/olddun
mod	example.com/olddun	(devel)
build	-buildmode=exe
build	-compiler=gc
build	-ldflags="-X main.srcDir=/the/checkout -X main.version=v0.19.0-27-gabcdef1"
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`},
}

// fakeDun puts the fake dun of kind at path and returns path.
func fakeDun(t *testing.T, kind, path string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("runs the fake duns")
	}
	k, ok := fakeDunKinds[kind]
	if !ok {
		t.Fatalf("no fake dun %q", kind)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n# a fake dun: " + kind + "\n" +
		fakeDunEnvVar + "='" + k.version + "' " + fakeDunExeEnv + "=\"$0\" exec '" + self + "' \"$@\"\n"
	return updatetest.FakeBuild(t, path, []byte(script), k.build)
}

// fakeDunMain is the fake dun at version; it returns only for what the
// fake ACP agent answers, with the agent's environment set.
func fakeDunMain(version string) {
	exe := os.Getenv(fakeDunExeEnv)
	ver := version
	if b, err := os.ReadFile(exe + ".version"); err == nil {
		ver = strings.TrimSpace(string(b))
	}
	a := os.Args[1:]
	if len(a) > 0 && a[0] == "--version" {
		fmt.Println("dun " + ver)
		os.Exit(0)
	}
	if len(a) > 0 && a[0] == "update" {
		if f, err := os.OpenFile(exe+".runs", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			fmt.Fprintln(f, strings.Join(a, " "))
			f.Close()
		}
		if _, err := os.Stat(exe + ".nochannel"); err == nil {
			for _, x := range a[1:] {
				if x == "--channel" {
					fmt.Fprintf(os.Stderr, "dun update: unknown argument %q\n\nusage: dun update [--check] [--json]\n", x)
					os.Exit(2)
				}
			}
		}
		res := map[string]any{"origin": "release", "current": ver}
		if b, err := os.ReadFile(exe + ".to"); err == nil && strings.TrimSpace(string(b)) != ver {
			to := strings.TrimSpace(string(b))
			_ = os.WriteFile(exe+".version", []byte(to), 0o644)
			now := time.Now().Add(time.Second) // a new file, as the updater's rename makes it
			_ = os.Chtimes(exe, now, now)
			res["updated"], res["to"], res["note"] = true, to, "running sessions keep the build they started on"
		}
		_ = json.NewEncoder(os.Stdout).Encode(res)
		os.Exit(0)
	}
	os.Unsetenv(fakeDunEnvVar)
	os.Setenv(fakeAgentEnv, "1")
	os.Setenv(fakeNameEnv, "dun")
	os.Setenv(fakeVersionEnv, ver)
}
