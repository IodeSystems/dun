package acpgw

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update/updatetest"
	"github.com/iodesystems/std/testwait"
)

const (
	// The fake agent's agentInfo (fakeInfo): its name and version.
	fakeNameEnv    = "ACPGW_FAKE_NAME"
	fakeVersionEnv = "ACPGW_FAKE_VERSION"
	// fakeStartsEnv: a file the fake appends a line to each time it starts.
	fakeStartsEnv = "ACPGW_FAKE_STARTS"
)

func fakeInfo() map[string]any {
	info := map[string]any{"name": "fake"}
	if n := os.Getenv(fakeNameEnv); n != "" {
		info["name"] = n
	}
	if v := os.Getenv(fakeVersionEnv); v != "" {
		info["version"] = v
	}
	return info
}

// fakeBin writes an executable script at dir/name that runs the test
// binary as the fake agent with env; it returns its path. It writes in
// place, as some installers do. Written atomically (a temp file renamed
// over it) the file could still be refused as busy: a fork of another
// goroutine can inherit the temp file's write descriptor, and the rename
// keeps that inode (Go issue 22315). The product's answer is that a busy
// probe is transient (probeResult.Transient), not a different write here.
func fakeBin(t *testing.T, dir, name string, env map[string]string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	for k, v := range env {
		b.WriteString(k + "='" + v + "' ")
	}
	b.WriteString("exec '" + exe + "' \"$@\"\n")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Written beside it and renamed over it, as an install replaces a
	// binary: a write in place while the watcher runs the old one is
	// ETXTBSY ("text file busy", CI 52266244335).
	p := filepath.Join(dir, name)
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.WriteString(b.String()); err != nil {
		t.Fatal(err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		t.Fatal(err)
	}
	if err := tmp.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

func fakeDunEnv(version, starts string) map[string]string {
	return map[string]string{fakeAgentEnv: "1", fakeNameEnv: "dun", fakeVersionEnv: version, fakeStartsEnv: starts}
}

func starts(t *testing.T, f string) int {
	b, _ := os.ReadFile(f)
	return strings.Count(string(b), "\n")
}

// settled is a Detector.After that waits for nothing: a changed file is
// looked at again at once (the tests write theirs whole).
func settled(time.Duration) <-chan time.Time {
	c := make(chan time.Time, 1)
	c <- time.Time{}
	return c
}

// testDetector is a detector whose world is a temp home: PATH is path
// only, no install folders, and dun has a model unless needs says not.
// A probe may take to the test's deadline to answer: a 3 s bound failed a
// good probe at load 84 (TestBridgesWrapperMovesOnce, 2026-12-31). A test
// whose probe never answers bounds that file short (Detector.TimeoutOf).
func testDetector(t *testing.T, home, userHome, path string) *Detector {
	return &Detector{Home: home, UserHome: userHome, PATH: path, Table: KnownAgents, Timeout: time.Until(testwait.Deadline(t)),
		Env: cleanEnv(os.Environ()), NeedsModel: func() string { return "" }, Logf: t.Logf, After: settled}
}

func byID(rows []Detected) map[string]Detected {
	m := map[string]Detected{}
	for _, r := range rows {
		m[r.ID] = r
	}
	return m
}

func TestDetect(t *testing.T) {
	t.Parallel()
	uh := t.TempDir()
	home := t.TempDir()
	log := filepath.Join(t.TempDir(), "starts")
	localBin := filepath.Join(uh, ".local", "bin")
	optBin := filepath.Join(uh, "opt", "dun-0.20", "bin")
	linkBin := filepath.Join(uh, "links")
	npmBin := filepath.Join(uh, ".npm-global", "bin")
	junk := filepath.Join(uh, "junk")
	dun1 := fakeBin(t, localBin, "dun", fakeDunEnv("v0.19.0-27-g9ae9b170", log))
	fakeBin(t, optBin, "dun", fakeDunEnv("v0.20.0", log))
	// The same file under a second name: one agent.
	_ = os.MkdirAll(linkBin, 0o755)
	if err := os.Symlink(dun1, filepath.Join(linkBin, "dun")); err != nil {
		t.Fatal(err)
	}
	fakeBin(t, npmBin, "claude-code-acp", map[string]string{fakeAgentEnv: "1", fakeNameEnv: "@zed-industries/claude-code-acp", fakeVersionEnv: "0.5.1", fakeStartsEnv: log})
	hanging := fakeBin(t, junk, "codex-acp", map[string]string{fakeAgentEnv: "hang", fakeStartsEnv: log})
	// Only the hanging fake gets a short bound: the answering ones wait to
	// the test's deadline (a 1.5 s bound for all failed a good fake at
	// load 68, aw4 i_1mb66ha888jj0bzkx538jx).
	hangBound := func(found string) time.Duration {
		if found == hanging {
			return 1500 * time.Millisecond
		}
		return 0
	}
	_ = os.WriteFile(filepath.Join(junk, "gemini"), []byte("#!/bin/sh\necho 'gemini: unknown flag --experimental-acp'\nexit 1\n"), 0o755)
	_ = os.WriteFile(filepath.Join(junk, "notanagent"), []byte("#!/bin/sh\ntouch "+filepath.Join(home, "ran")+"\n"), 0o755)
	path := strings.Join([]string{linkBin, localBin, optBin, npmBin, junk}, ":")

	d := testDetector(t, home, uh, path)
	d.TimeoutOf = hangBound
	d.NeedsModel = func() string { return "dun needs a model: run `dun --setup` on the host" }
	t0 := time.Now()
	rows := d.Detect(context.Background(), Config{}, LookAnswer)
	if el := time.Since(t0); el > 30*time.Second { // the hanging agent hangs for ever: well under that, and a busy box is slow
		t.Fatalf("detection took %s: the hanging agent was not cut off", el)
	}
	m := byID(rows)
	if len(rows) != 5 {
		t.Fatalf("%d rows: %+v", len(rows), rows)
	}
	// Two dun installs, deduped by their real file: the link is the first
	// on PATH, so it names the agent; ~/.local/bin's file is that agent.
	a, b := m["dun.links"], m["dun.opt-dun-0-20-bin"]
	if !a.OK() || a.Version != "v0.19.0-27-g9ae9b170" || a.Path != dun1 || a.Source != SourcePATH {
		t.Fatalf("dun.links: %+v", a)
	}
	if _, dup := m["dun.local-bin"]; dup {
		t.Fatal("the link's file was listed twice")
	}
	if !b.OK() || b.Version != "v0.20.0" || b.Label != "dun v0.20.0 · ~/opt/dun-0.20/bin" {
		t.Fatalf("second dun: %+v", b)
	}
	if a.Label != "dun v0.19.0-27 · ~/links" {
		t.Fatalf("label %q", a.Label)
	}
	if a.Setup == "" || m["claude-code-acp.npm-global-bin"].Setup != "" {
		t.Fatalf("dun's setup note: %q; claude's: %q", a.Setup, m["claude-code-acp.npm-global-bin"].Setup)
	}
	c := m["claude-code-acp.npm-global-bin"]
	if !c.OK() || c.Kind != "claude" || c.Name != "@zed-industries/claude-code-acp" || c.Version != "0.5.1" || len(c.Caps) == 0 || c.Docs == "" {
		t.Fatalf("claude: %+v", c)
	}
	if h := m["codex-acp.junk"]; h.OK() || !strings.Contains(h.Error, "did not answer initialize within") {
		t.Fatalf("hanging codex: %+v", h)
	}
	if g := m["gemini.junk"]; g.OK() || !strings.Contains(g.Error, "not an ACP agent") || !strings.Contains(g.Error, "unknown flag") {
		t.Fatalf("non-ACP gemini: %+v", g)
	}
	if _, err := os.Stat(filepath.Join(home, "ran")); err == nil {
		t.Fatal("a file not in the table was run")
	}
	// The hanging one was killed.
	for _, line := range strings.Split(strings.TrimSpace(readFile(t, log)), "\n") {
		pid := strings.Fields(line)[0]
		var out []byte
		if !testwait.Eventually(t, func() bool {
			out, _ = exec.Command("ps", "-o", "stat=", "-p", pid).Output()
			st := strings.TrimSpace(string(out))
			return st == "" || strings.HasPrefix(st, "Z")
		}) {
			t.Fatalf("probe process %s still runs (%s)", pid, out)
		}
	}

	// Again: the cache answers for what verified, and a look that answers
	// a request reuses every failure; a background look runs the transient
	// ones, a retry every failure.
	// Counted as probes begun (d2.Start), not the fakes' log: under load a
	// hanging fake can be killed at its 1.5 s bound before it logs its start.
	d2 := testDetector(t, home, uh, path) // a new gateway: the cache is on disk
	d2.TimeoutOf = hangBound
	var (
		mu    sync.Mutex
		begun []string // the files probed since the last ran()
	)
	d2.Start = func(cmd *exec.Cmd) error {
		mu.Lock()
		begun = append(begun, filepath.Base(filepath.Dir(cmd.Path))+"/"+filepath.Base(cmd.Path))
		mu.Unlock()
		return cmd.Start()
	}
	ran := func() string {
		mu.Lock()
		defer mu.Unlock()
		sort.Strings(begun)
		s := strings.Join(begun, " ")
		begun = nil
		return s
	}
	rows2 := d2.Detect(context.Background(), Config{}, LookAnswer)
	if got := ran(); got != "" {
		t.Fatalf("a second detection ran %q", got)
	}
	for i := range rows {
		if rows[i].ID != rows2[i].ID {
			t.Fatalf("ids moved: %s, then %s", rows[i].ID, rows2[i].ID)
		}
	}
	// A background look runs the transient failure (the codex's timeout),
	// not the verdict (gemini's "not an ACP agent"), and the duns, which
	// are scripts here (Detected.script); claude's script is not dun's.
	d2.Detect(context.Background(), Config{}, LookBackground)
	if got := ran(); got != "bin/dun junk/codex-acp links/dun" {
		t.Fatalf("a background look ran %q, want the two duns and the hanging codex", got)
	}
	d2.Detect(context.Background(), Config{}, LookRetry)
	if got := ran(); got != "junk/codex-acp junk/gemini" {
		t.Fatalf("a retry ran %q, want the two failures", got)
	}
	// A file that changed is verified again.
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(filepath.Join(optBin, "dun"), future, future)
	d2.Detect(context.Background(), Config{}, LookAnswer)
	if got := ran(); got != "bin/dun" {
		t.Fatalf("a changed file: ran %q, want the changed dun", got)
	}
}

// A probe that fails for this moment's reason (here its start refused as
// busy past busyTries) is never the file's verdict: a look that answers a
// request reuses it without a probe, and each background look probes it
// again, the file unchanged, however many times it failed so. A failure
// about the file (not an ACP agent) is probed again only by a retry.
func TestDetectTransientFailure(t *testing.T) {
	t.Parallel()
	uh, home := t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, "bin")
	dun := fakeBin(t, bin, "dun", fakeDunEnv("v1", ""))
	gem := filepath.Join(bin, "gemini")
	if err := os.WriteFile(gem, []byte("#!/bin/sh\necho 'gemini: unknown flag'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := testDetector(t, home, uh, bin)
	var (
		mu     sync.Mutex
		busy   int // starts of dun still to refuse
		starts = map[string]int{}
	)
	d.Start = func(cmd *exec.Cmd) error {
		mu.Lock()
		starts[cmd.Path]++
		refuse := cmd.Path == dun && busy > 0
		if refuse {
			busy--
		}
		mu.Unlock()
		if refuse {
			return &fs.PathError{Op: "fork/exec", Path: cmd.Path, Err: syscall.ETXTBSY}
		}
		return cmd.Start()
	}
	// look detects; it answers dun's row and the starts of dun and gemini.
	look := func(l Look) (Detected, int, int) {
		t.Helper()
		mu.Lock()
		d0, g0 := starts[dun], starts[gem]
		mu.Unlock()
		m := byID(d.Detect(context.Background(), Config{}, l))
		if g := m["gemini.bin"]; g.OK() || g.transient || !strings.Contains(g.Error, "not an ACP agent") {
			t.Fatalf("gemini: %+v", g)
		}
		mu.Lock()
		defer mu.Unlock()
		return m["dun.bin"], starts[dun] - d0, starts[gem] - g0
	}

	mu.Lock()
	busy = 2 * (busyTries + 1) // two probes' tries
	mu.Unlock()
	if r, _, _ := look(LookAnswer); r.OK() || !r.transient || !strings.Contains(r.Error, "cannot run it") {
		t.Fatalf("the first busy probe: %+v", r)
	}
	if r, nd, _ := look(LookAnswer); r.OK() || !r.transient || nd != 0 {
		t.Fatalf("a request's look: %+v, %d dun starts", r, nd)
	}
	if r, nd, ng := look(LookBackground); r.OK() || !r.transient || nd != busyTries+1 || ng != 0 {
		t.Fatalf("the second busy probe, in the background: %+v; starts dun %d gemini %d", r, nd, ng)
	}
	if r, nd, ng := look(LookBackground); !r.OK() || r.Version != "v1" || r.transient || nd != 1 || ng != 0 {
		t.Fatalf("the next background look: %+v; starts dun %d gemini %d", r, nd, ng)
	}
	if r, nd, ng := look(LookRetry); !r.OK() || nd != 0 || ng != 1 {
		t.Fatalf("a retry: %+v; starts dun %d gemini %d", r, nd, ng)
	}
}

// A binary's file says what it runs; a script's does not.
func TestIsBinary(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := fakeBin(t, t.TempDir(), "dun", fakeDunEnv("v1", ""))
	if !isBinary(exe) || isBinary(script) || isBinary(filepath.Join(t.TempDir(), "none")) {
		t.Fatalf("isBinary: test binary %v, script %v", isBinary(exe), isBinary(script))
	}
}

func readFile(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// agents.json's agents come first and win over a detected one at the same
// file; one whose command is missing is listed with why.
func TestDetectAgentsJSON(t *testing.T) {
	t.Parallel()
	uh, home := t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	dun := fakeBin(t, bin, "dun", fakeDunEnv("v0.19.0", ""))
	cfg := Config{Agents: map[string]AgentConfig{
		"dun":     {Command: "dun", Args: []string{"acp"}},
		"missing": {Command: "no-such-agent"},
	}}
	rows := testDetector(t, home, uh, bin).Detect(context.Background(), cfg, LookAnswer)
	if len(rows) != 2 || rows[0].ID != "dun" || rows[1].ID != "missing" {
		t.Fatalf("rows: %+v", rows)
	}
	if r := rows[0]; !r.OK() || r.Source != SourceConfig || r.Path != dun || r.Kind != "dun" || r.Label != "dun v0.19.0 · ~/.local/bin (agents.json: dun)" {
		t.Fatalf("agents.json's dun: %+v", r)
	}
	if r := rows[1]; r.OK() || !strings.Contains(r.Error, "not found") {
		t.Fatalf("missing: %+v", r)
	}
}

func TestDetectIDs(t *testing.T) {
	t.Parallel()
	d := &Detector{UserHome: "/home/me"}
	taken := map[string]bool{}
	for _, c := range []struct{ bin, found, want string }{
		{"dun", "/home/me/.local/bin/dun", "dun.local-bin"},
		{"dun", "/usr/local/bin/dun", "dun.usr-local-bin"},
		{"gemini", "/home/me/.npm-global/bin/gemini", "gemini.npm-global-bin"},
		{"dun", "/home/me/dun", "dun.home"},
	} {
		if got := d.idFor(c.bin, c.found, taken); got != c.want {
			t.Errorf("idFor(%s) = %s, want %s", c.found, got, c.want)
		}
		taken[c.want] = true
	}
	// A clash, or a long folder, is the name and a hash of the path: the
	// same each time.
	a := d.idFor("dun", "/home/me/.local/bin/../bin/dun", taken)
	if !strings.HasPrefix(a, "dun.") || len(a) != len("dun.")+8 || a != d.idFor("dun", "/home/me/.local/bin/../bin/dun", taken) {
		t.Fatalf("clash: %s", a)
	}
	long := d.idFor("claude-agent-acp", "/"+strings.Repeat("very-long-folder/", 6)+"claude-agent-acp", taken)
	if !agentName.MatchString(long) {
		t.Fatalf("long: %s", long)
	}
	if shortVersion("v0.19.0-27-g9ae9b170") != "v0.19.0-27" || shortVersion("v0.20.0") != "v0.20.0" || shortVersion("v0.19.0-3-gabcdef1-dirty") != "v0.19.0-3" {
		t.Fatal("shortVersion")
	}
}

func TestDefaultAgent(t *testing.T) {
	t.Parallel()
	rows := []Detected{
		{ID: "dun", Source: SourceConfig},
		{ID: "broken", Source: SourceConfig, Error: "x"},
		{ID: ManagedDunID, Source: SourceManaged},
		{ID: "dun.local-bin", Source: SourcePATH},
	}
	for setting, want := range map[string]string{"": ManagedDunID, "dun.local-bin": "dun.local-bin", "broken": ManagedDunID, "gone": ManagedDunID} {
		if got := DefaultAgent(setting, rows); got != want {
			t.Errorf("DefaultAgent(%q) = %s, want %s", setting, got, want)
		}
	}
	if got := DefaultAgent("", []Detected{rows[1], rows[0], rows[3]}); got != "dun" {
		t.Errorf("no managed dun: %s", got)
	}
	if got := DefaultAgent("", []Detected{rows[1]}); got != "" {
		t.Errorf("nothing verified: %s", got)
	}
	sortRows(rows, "dun.local-bin")
	if rows[0].ID != "dun.local-bin" || rows[1].ID != "dun" {
		t.Fatalf("sorted: %+v", rows)
	}
}

// A source build names its checkout in its build information; dun-acp
// reads it from the file without running it. The file is a stand-in with
// the build information of `go build -ldflags "-X main.version=
// v0.19.0-27-g9ae9b170 -X main.srcDir=/home/me/src/dun"` (as go version -m
// printed it for that build, the DefaultGODEBUG line left out).
func TestDetectSourceBuild(t *testing.T) {
	t.Parallel()
	out := updatetest.FakeBuild(t, filepath.Join(t.TempDir(), "dun"), []byte("a source build of dun\n"), `go	go1.26.11
path	x
mod	x	(devel)
build	-buildmode=exe
build	-compiler=gc
build	-ldflags="-X main.version=v0.19.0-27-g9ae9b170 -X main.srcDir=/home/me/src/dun"
build	CGO_ENABLED=1
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`)
	if src, rel := goBuild(out); src != "/home/me/src/dun" || rel {
		t.Fatalf("goBuild: %q %v", src, rel)
	}
	r := Detected{ID: "dun.x", Version: "v0.19.0-27-g9ae9b170", Source: SourcePATH, Build: "source build", Found: "/home/me/.local/bin/dun", Name: "dun"}
	d := &Detector{UserHome: "/home/me"}
	if got := d.label(r, candidate{}); got != "dun v0.19.0-27 · ~/.local/bin (source build)" {
		t.Fatalf("label %q", got)
	}
}

// A real release, read as TestDetectSourceBuild reads a source build: not
// a source build. (A release is built -trimpath, which drops -ldflags from
// the record, so it does not read as -X main.channel=release either:
// update.OfFile knows it by its -tags.)
func TestDetectRelease(t *testing.T) {
	t.Parallel()
	if src, _ := goBuild(testfixture.Release(t, "v0.22.0")); src != "" {
		t.Fatalf("release v0.22.0 reads as a source build of %q", src)
	}
}
