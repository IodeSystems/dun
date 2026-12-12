package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

// jobs is every fixture, grouped by what must be made in order. The test
// that runs each is named beside it.
func jobs(race bool) []job {
	js := []job{
		// cmd/dun (testDun) and internal/harness (builtDun, the dunctl the
		// CLI-through-bash tests run): a static dun, no ldflags.
		dunJob("dun", []string{"CGO_ENABLED=0"}),
	}
	for _, sfx := range raceSuffixes(race) {
		var extra []string
		if sfx != "" {
			extra = []string{"-race"}
		}
		// cmd/dun's adoption test (adopt_integration_test.go): two builds
		// that differ only in the version they are stamped with.
		for _, v := range []string{"v9.9.1", "v9.9.2"} {
			js = append(js, dunJob("dun-adopt-"+v+sfx, []string{"GOWORK=off"}, append([]string{"-ldflags", "-X main.version=" + v}, extra...)...))
		}
		js = append(js, crossJobs(sfx, extra)...)
	}
	return append(js, updateJob(), fakeDunJob(), fakeDunCheckoutJob(), fakeDunGoInstallJob(), detectJob(), fakeToolJob(), oldDunJob())
}

func raceSuffixes(race bool) []string {
	if race {
		return []string{"", ".race"}
	}
	return []string{""}
}

// dunJob builds cmd/dun of this tree.
func dunJob(name string, env []string, args ...string) job {
	return job{names: []string{name}, do: func(b *builder, c *jobCtx) error {
		return c.build(filepath.Join(b.root, "cmd", "dun"), env, args...)
	}}
}

// build builds the package in dir and puts it in place as the next
// fixture, with facts.
func (c *jobCtx) build(dir string, env []string, args ...string) error {
	return c.buildFacts(dir, env, nil, args...)
}

func (c *jobCtx) buildFacts(dir string, env, facts []string, args ...string) error {
	out, err := c.b.out()
	if err != nil {
		return err
	}
	if err := goBuild(dir, env, out, args...); err != nil {
		return err
	}
	return c.done(out, facts...)
}

// crossJobs are cmd/dun's TestCrossBuildHandshake's two builds: "old" is
// this tree as it is, "new" a copy of it with proto.Version one higher
// (the bump a wire change comes with). -trimpath: the copy's packages that
// did not change hit the build cache this tree's builds filled. The new
// build's .ok says its protocol (proto=N), which the test checks is
// proto.Version+1.
func crossJobs(sfx string, extra []string) []job {
	env := []string{"GOWORK=off"}
	args := func(ver string) []string {
		return append([]string{"-trimpath", "-ldflags", "-X main.version=" + ver}, extra...)
	}
	return []job{
		{names: []string{"dun-cross-old" + sfx}, do: func(b *builder, c *jobCtx) error {
			return c.buildFacts(filepath.Join(b.root, "cmd", "dun"), env, []string{"version=v9.8.1"}, args("v9.8.1")...)
		}},
		{names: []string{"dun-cross-new" + sfx}, do: func(b *builder, c *jobCtx) error {
			src, err := b.src("cross" + sfx)
			if err != nil {
				return err
			}
			if err := copyCheckout(b.root, src); err != nil {
				return err
			}
			n, err := bumpProtoVersion(filepath.Join(src, "proto", "proto.go"))
			if err != nil {
				return err
			}
			defer os.RemoveAll(src)
			return c.buildFacts(filepath.Join(src, "cmd", "dun"), env,
				[]string{"version=v9.8.2", "proto=" + strconv.Itoa(n)}, args("v9.8.2")...)
		}},
	}
}

// bumpProtoVersion raises `const Version = N` in proto.go at path by one
// and returns the new N. The line must be there exactly once: a build that
// bumped nothing would refuse nothing.
func bumpProtoVersion(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	re := regexp.MustCompile(`(?m)^const Version = (\d+)$`)
	m := re.FindAllSubmatch(b, -1)
	if len(m) != 1 {
		return 0, fmt.Errorf("%s: %d lines `const Version = N`, want 1", path, len(m))
	}
	n, _ := strconv.Atoi(string(m[0][1]))
	n++
	b = re.ReplaceAll(b, []byte("const Version = "+strconv.Itoa(n)))
	return n, os.WriteFile(path, b, 0o644)
}

// smallEnv is the environment of the tiny modules' builds: the user's
// GOFLAGS and go.work kept out.
var smallEnv = []string{"CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off"}

// updateJob: internal/update's TestOfFile_RealBinaries reads these
// builds' build info. A tiny module built plain, as a release, then from a
// git checkout: clean, stamped by make install's -ldflags (a srcDir with a
// space too), and modified. The stamped ones' .ok say their srcdir.
func updateJob() job {
	return job{names: []string{"update-plain", "update-rel", "update-co", "update-stamped", "update-stamped-space", "update-mod"},
		do: func(b *builder, c *jobCtx) error {
			dir, err := b.src("update")
			if err != nil {
				return err
			}
			if err := writeFiles(dir, map[string]string{
				"go.mod":  "module example.com/tiny\n\ngo 1.22\n",
				"main.go": "package main\n\nfunc main() {}\n",
			}); err != nil {
				return err
			}
			if err := c.build(dir, smallEnv, "-buildvcs=false"); err != nil {
				return err
			}
			if err := c.build(dir, smallEnv, "-buildvcs=false", "-trimpath", "-tags", "release"); err != nil {
				return err
			}
			for _, a := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "x"}} {
				if err := gitCmd(dir, a...); err != nil {
					return err
				}
			}
			if err := c.build(dir, smallEnv); err != nil {
				return err
			}
			for _, src := range []string{"/the/checkout", "/the check out"} {
				if err := c.buildFacts(dir, smallEnv, []string{"srcdir=" + src},
					"-ldflags", "-X main.version=v9 -X 'main.srcDir="+src+"'"); err != nil {
					return err
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() { println() }\n"), 0o644); err != nil {
				return err
			}
			return c.build(dir, smallEnv)
		}}
}

// fakeDunSrc is a dun for internal/acpgw's update tests, as a Go program,
// so its build info is real (release, go install, source): --version
// prints its version, update is a fake of dun's own updater (it moves to
// the version in <exe>.to, writes <exe>.version and logs to <exe>.runs),
// and anything else runs the acpgw test binary as the fake ACP agent at
// its version. The test binary is $ACPGW_FAKE_DUN_AGENT, which acpgw's
// TestMain sets (it was a -X main.testBin of the test executable when the
// tests built this; a fixture is built before that executable exists).
const fakeDunSrc = `package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
)

var version = "v0.0.0"

func exe() string { e, _ := os.Executable(); return e }

func ver() string {
	if b, err := os.ReadFile(exe() + ".version"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return version
}

func main() {
	a := os.Args[1:]
	if len(a) > 0 && a[0] == "--version" {
		fmt.Println("dun " + ver())
		return
	}
	if len(a) > 0 && a[0] == "update" {
		cur := ver()
		f, _ := os.OpenFile(exe()+".runs", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, strings.Join(a, " "))
		f.Close()
		res := map[string]any{"origin": "release", "current": cur}
		if b, err := os.ReadFile(exe() + ".to"); err == nil && strings.TrimSpace(string(b)) != cur {
			to := strings.TrimSpace(string(b))
			os.WriteFile(exe()+".version", []byte(to), 0o644)
			now := time.Now().Add(time.Second)
			os.Chtimes(exe(), now, now)
			res["updated"], res["to"], res["note"] = true, to, "running sessions keep the build they started on"
		}
		json.NewEncoder(os.Stdout).Encode(res)
		return
	}
	testBin := os.Getenv("ACPGW_FAKE_DUN_AGENT")
	if testBin == "" {
		fmt.Fprintln(os.Stderr, "fake dun: ACPGW_FAKE_DUN_AGENT is not set")
		os.Exit(2)
	}
	env := append(os.Environ(), "ACPGW_FAKE_AGENT=1", "ACPGW_FAKE_NAME=dun", "ACPGW_FAKE_VERSION="+ver())
	syscall.Exec(testBin, append([]string{testBin}, a...), env)
}
`

const fakeDunMod = "module example.com/fakedun\n\ngo 1.22\n"

// fakeDunJob: the fake dun built as a release, a plain build, and two
// source builds (make install's -X main.srcDir) outside version control.
func fakeDunJob() job {
	return job{names: []string{"acpgw-fakedun-rel", "acpgw-fakedun-plain", "acpgw-fakedun-src-routes", "acpgw-fakedun-src-auto"},
		do: func(b *builder, c *jobCtx) error {
			dir, err := b.src("fakedun")
			if err != nil {
				return err
			}
			if err := writeFiles(dir, map[string]string{"go.mod": fakeDunMod, "main.go": fakeDunSrc}); err != nil {
				return err
			}
			for _, args := range [][]string{
				{"-trimpath", "-buildvcs=false", "-tags", "release", "-ldflags", "-X main.version=v0.20.0"},
				{"-buildvcs=false", "-ldflags", "-X main.version=dev"},
				{"-buildvcs=false", "-ldflags", "-X main.srcDir=/the/checkout -X main.version=v0.19.0-27-gabcdef1"},
				{"-buildvcs=false", "-ldflags", "-X main.srcDir=/c -X main.version=v0.20.0"},
			} {
				if err := c.build(dir, smallEnv, args...); err != nil {
					return err
				}
			}
			return nil
		}}
}

// fakeDunCheckoutJob: the fake dun built from a modified git checkout,
// stamped with it as make install does. Its .ok says the checkout's path
// (srcdir), which the build info carries.
func fakeDunCheckoutJob() job {
	return job{names: []string{"acpgw-fakedun-src"}, do: func(b *builder, c *jobCtx) error {
		co, err := b.src("fakedun-checkout")
		if err != nil {
			return err
		}
		if err := writeFiles(co, map[string]string{"go.mod": fakeDunMod, "main.go": fakeDunSrc}); err != nil {
			return err
		}
		for _, a := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "x"}} {
			if err := gitCmd(co, a...); err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(co, "extra.go"), []byte("package main\n"), 0o644); err != nil { // dirty
			return err
		}
		return c.buildFacts(co, smallEnv, []string{"srcdir=" + co},
			"-ldflags", "-X main.srcDir="+co+" -X main.version=v0.19.0-27-gabcdef1-dirty")
	}}
}

// proxyModule puts module mod at version v, with files, in a file GOPROXY
// at proxy.
func (b *builder) proxyModule(proxy, mod, v string, files map[string]string) error {
	src, err := b.src(filepath.Base(proxy) + "-" + filepath.Base(mod) + "-" + v)
	if err != nil {
		return err
	}
	if err := writeFiles(src, files); err != nil {
		return err
	}
	dir := filepath.Join(proxy, mod, "@v")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(dir, v+".zip"))
	if err != nil {
		return err
	}
	if err := modzip.CreateFromDir(f, module.Version{Path: mod, Version: v}, src); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := writeFiles(dir, map[string]string{
		v + ".mod":  files["go.mod"],
		v + ".info": `{"Version":"` + v + `","Time":"2026-01-01T00:00:00Z"}`,
	}); err != nil {
		return err
	}
	l, err := os.OpenFile(filepath.Join(dir, "list"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = l.WriteString(v + "\n")
	if cerr := l.Close(); err == nil {
		err = cerr
	}
	return err
}

// goInstall is `go install mod@v` from the file proxy, into a new GOBIN;
// it answers the binary. The module cache is one of its own, at the same
// path every run.
func (b *builder) goInstall(proxy, mod, v string, env ...string) (string, error) {
	bin, err := b.out()
	if err != nil {
		return "", err
	}
	gobin := filepath.Dir(bin)
	key := filepath.Base(proxy) + "-" + filepath.Base(mod) + "-" + v
	modcache, err := b.src(key + "-modcache")
	if err != nil {
		return "", err
	}
	run, err := b.src(key + "-run")
	if err != nil {
		return "", err
	}
	env = append([]string{"GOPROXY=file://" + filepath.ToSlash(proxy), "GOSUMDB=off", "GONOSUMDB=*",
		"GOMODCACHE=" + modcache, "GOBIN=" + gobin, "GOWORK=off", "CGO_ENABLED=0"}, env...)
	if err := goCmd(run, env, "install", mod+"@"+v); err != nil {
		return "", err
	}
	return filepath.Join(gobin, filepath.Base(mod)), nil
}

// fakeDunGoInstallJob: the fake dun as `go install
// example.com/fakedun@v1.2.3` builds it, from a module proxy on disk.
func fakeDunGoInstallJob() job {
	return job{names: []string{"acpgw-fakedun-gi"}, do: func(b *builder, c *jobCtx) error {
		proxy, err := b.src("fakedun-proxy")
		if err != nil {
			return err
		}
		const mod, v = "example.com/fakedun", "v1.2.3"
		if err := b.proxyModule(proxy, mod, v, map[string]string{"go.mod": fakeDunMod, "main.go": fakeDunSrc}); err != nil {
			return err
		}
		exe, err := b.goInstall(proxy, mod, v, "GOFLAGS=-mod=mod -modcacherw")
		if err != nil {
			return err
		}
		return c.done(exe)
	}}
}

// detectJob: internal/acpgw's TestDetectSourceBuild reads a source
// build's checkout from its build info without running it.
func detectJob() job {
	return job{names: []string{"acpgw-detect-src"}, do: func(b *builder, c *jobCtx) error {
		dir, err := b.src("detect")
		if err != nil {
			return err
		}
		if err := writeFiles(dir, map[string]string{
			"go.mod":  "module x\n\ngo 1.21\n",
			"main.go": "package main\n\nvar srcDir, version string\n\nfunc main() { println(srcDir, version) }\n",
		}); err != nil {
			return err
		}
		return c.build(dir, []string{"GOFLAGS=", "GOWORK=off"},
			"-ldflags", "-X main.version=v0.19.0-27-g9ae9b170 -X main.srcDir=/home/me/src/dun")
	}}
}

// fakeToolJob: cmd/dun's TestToolOrigin_RealBinaries. A tool go-installed
// at three module versions, from a proxy on disk: its build info says go
// install and the version.
func fakeToolJob() job {
	vs := []string{"v0.1.0", "v0.2.5", "v0.3.0"}
	var names []string
	for _, v := range vs {
		names = append(names, "faketool-"+v)
	}
	return job{names: names, do: func(b *builder, c *jobCtx) error {
		proxy, err := b.src("faketool-proxy")
		if err != nil {
			return err
		}
		const mod = "example.com/faketool"
		files := map[string]string{"go.mod": "module " + mod + "\n\ngo 1.22\n", "main.go": "package main\n\nfunc main() {}\n"}
		for _, v := range vs {
			if err := b.proxyModule(proxy, mod, v, files); err != nil {
				return err
			}
		}
		for _, v := range vs {
			exe, err := b.goInstall(proxy, mod, v, "GOFLAGS=-modcacherw", "GOTOOLCHAIN=local")
			if err != nil {
				return err
			}
			if err := c.done(exe, "version="+v); err != nil {
				return err
			}
		}
		return nil
	}}
}
