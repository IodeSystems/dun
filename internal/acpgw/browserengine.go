package acpgw

// Browser engines: the browser binaries a gateway runs its windows in, and
// starting one. Two are built in and found by themselves: "shell"
// (chrome-headless-shell, light, no extensions: throwaway windows by
// default) and "chrome" (full Google Chrome under --headless=new:
// extensions, so tab capture and the video transport, browservideo.go;
// named browsers by default). browser.json may name others, or other binaries
// for these. One process per engine for throwaway windows, and one per
// open named browser (browsernamed.go), each started on first use. Design:
// docs/dun-acp.md "Browser engines and named browsers".

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The built-in engines.
const (
	engineShell  = "shell"
	engineChrome = "chrome"
)

// EngineConfig is one engine in browser.json's "engines".
type EngineConfig struct {
	// Command is its binary; else the built-in engine's search.
	Command string `json:"command,omitempty"`
	// Args are more flags for it (else the top-level "args").
	Args []string `json:"args,omitempty"`
	// NoSandbox runs it without its sandbox (else the top-level
	// "no_sandbox").
	NoSandbox *bool `json:"no_sandbox,omitempty"`
}

// BrowserConfig is browser.json in the gateway's home. Every field is
// optional: with none, the gateway finds its engines itself.
//
// The top-level command, args and no_sandbox are browser.json as it was
// before engines: command is the throwaway windows' engine's binary
// (unless "engines" names one for it), and args and no_sandbox apply to
// every engine that does not set its own.
type BrowserConfig struct {
	// Command is the throwaway windows' browser binary (Chromium, Chrome or
	// chrome-headless-shell).
	Command string `json:"command,omitempty"`
	// Args are more flags for every engine.
	Args []string `json:"args,omitempty"`
	// NoSandbox runs the engines with --no-sandbox. Only where the sandbox
	// cannot run (Ubuntu 23.10 and later restrict the unprivileged user
	// namespaces it needs, unless an AppArmor profile allows the binary):
	// a page then runs with the gateway's own rights.
	NoSandbox bool `json:"no_sandbox,omitempty"`
	// CDPURL attaches to a running browser instead of starting one:
	// http://127.0.0.1:9222 (a Chrome started with
	// --remote-debugging-port) or its ws:// URL. Throwaway windows then
	// open in its default context, with its logins; the gateway closes the
	// tabs it opened and leaves the browser running. Named browsers are not
	// offered then.
	CDPURL string `json:"cdp_url,omitempty"`
	// Engines are named engines: "shell" and "chrome" are built in (found
	// when not named here); others need a command.
	Engines map[string]EngineConfig `json:"engines,omitempty"`
	// Default is the throwaway windows' engine ("shell").
	Default string `json:"default,omitempty"`
	// BrowserDefault is a new named browser's engine ("chrome").
	BrowserDefault string `json:"browser_default,omitempty"`
	// OldBrowserDefault is browser_default's key before 2026-12-17, read
	// when it is unset. Deprecated: write browser_default.
	OldBrowserDefault string `json:"profile_default,omitempty"`
	// "scripts_any_site" (before 2026-12-28) is ignored: the setting is
	// the person's approved system change (browserscript.go).
}

// LoadBrowserConfig reads path; a missing file is the defaults.
func LoadBrowserConfig(path string) (BrowserConfig, error) {
	var c BrowserConfig
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.BrowserDefault == "" {
		c.BrowserDefault = c.OldBrowserDefault
	}
	return c, nil
}

func (c BrowserConfig) throwawayEngine() string {
	if c.Default != "" {
		return c.Default
	}
	return engineShell
}

func (c BrowserConfig) namedEngine() string {
	if c.BrowserDefault != "" {
		return c.BrowserDefault
	}
	return engineChrome
}

// engineNames are the engines a person can pick: the built-in two and
// browser.json's, sorted.
func (c BrowserConfig) engineNames() []string {
	set := map[string]bool{engineShell: true, engineChrome: true}
	for n := range c.Engines {
		set[n] = true
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// engine is an engine resolved to its binary and flags.
type engine struct {
	Name      string
	Bin       string
	Args      []string
	NoSandbox bool
}

// resolveEngine is the engine name as browser.json and this host have it.
func (c BrowserConfig) resolveEngine(name string) (engine, error) {
	e := engine{Name: name, Args: c.Args, NoSandbox: c.NoSandbox}
	ec, named := c.Engines[name]
	cmd := ec.Command
	if named {
		if ec.Args != nil {
			e.Args = ec.Args
		}
		if ec.NoSandbox != nil {
			e.NoSandbox = *ec.NoSandbox
		}
	}
	if cmd == "" && name == c.throwawayEngine() && c.Command != "" {
		cmd = c.Command // browser.json before engines
	}
	if cmd != "" {
		p, err := exec.LookPath(cmd)
		if err != nil {
			return e, fmt.Errorf("browser.json engine %s: command %q: %w", name, cmd, err)
		}
		e.Bin = p
		return e, nil
	}
	var err error
	switch name {
	case engineChrome:
		e.Bin, err = findChrome()
	case engineShell:
		e.Bin, err = findShell()
	default:
		return e, fmt.Errorf("no browser engine %q (browser.json names %s)", name, strings.Join(c.engineNames(), ", "))
	}
	return e, err
}

// engineFor is the engine name, else (not found on this host) the other
// built-in one, so a window still opens: a named browser on a host without
// Chrome runs in the headless shell (no extensions, no video), a
// throwaway window on one without the shell runs in Chrome. fellBack says
// it did.
func (c BrowserConfig) engineFor(name string) (e engine, fellBack bool, err error) {
	e, err = c.resolveEngine(name)
	if err == nil {
		return e, false, nil
	}
	if !slices.Contains(c.engineNames(), name) {
		return e, false, err // not an engine at all
	}
	for _, alt := range []string{engineShell, engineChrome} {
		if alt == name {
			continue
		}
		if a, aerr := c.resolveEngine(alt); aerr == nil {
			return a, true, nil
		}
	}
	return e, false, err
}

// FindBrowser is the throwaway windows' browser binary: the default
// engine's, else the other built-in one's.
func FindBrowser(cfg BrowserConfig) (string, error) {
	e, _, err := cfg.engineFor(cfg.throwawayEngine())
	return e.Bin, err
}

// firstFound is the first of names on PATH, then of globs (the newest
// match first).
func firstFound(names, globs []string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	for _, g := range globs {
		ms, _ := filepath.Glob(g)
		sort.Sort(sort.Reverse(sort.StringSlice(ms))) // the newest build first
		for _, m := range ms {
			if fi, err := os.Stat(m); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				return m
			}
		}
	}
	return ""
}

// findChrome is full Google Chrome: /opt/google/chrome/chrome, or
// google-chrome on PATH (the Mac's app), else Chromium.
func findChrome() (string, error) {
	globs := []string{"/opt/google/chrome/chrome"}
	if runtime.GOOS == "darwin" {
		globs = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium"}
	}
	if p := firstFound(nil, globs); p != "" {
		return p, nil
	}
	if p := firstFound([]string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"}, nil); p != "" {
		return p, nil
	}
	return "", errors.New("no Chrome found for the chrome engine: install Google Chrome, or set engines.chrome.command in browser.json")
}

// findShell is a headless shell: chrome-headless-shell on PATH, in /opt,
// or Playwright's; else, as before engines, Chromium or Chrome on PATH or
// Playwright's Chromium.
func findShell() (string, error) {
	home, _ := os.UserHomeDir()
	globs := []string{"/opt/chrome-headless-shell/chrome-headless-shell"}
	rest := []string{}
	switch runtime.GOOS {
	case "darwin":
		globs = append(globs, filepath.Join(home, "Library/Caches/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-mac*/chrome-headless-shell"))
		rest = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium",
			filepath.Join(home, "Library/Caches/ms-playwright/chromium-*/chrome-mac*/Chromium.app/Contents/MacOS/Chromium")}
	default:
		globs = append(globs, filepath.Join(home, ".cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell"))
		rest = []string{filepath.Join(home, ".cache/ms-playwright/chromium-*/chrome-linux*/chrome")}
	}
	if p := firstFound([]string{"chrome-headless-shell"}, globs); p != "" {
		return p, nil
	}
	if p := firstFound([]string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"}, rest); p != "" {
		return p, nil
	}
	return "", errors.New("no browser found: install chrome-headless-shell, Chromium or Chrome, or set \"command\" in browser.json (or \"cdp_url\" for a running one)")
}

// browserProc is a running browser: one the gateway started (an engine's,
// for throwaway windows, or a named browser's), or one it attached to.
type browserProc struct {
	conn     *cdpConn
	cmd      *exec.Cmd // nil when attached
	attached bool
	exited   chan struct{} // closed when the process (or the connection) is gone
	tmpDir   string        // a user-data dir to remove, for a gateway with no home

	key     string // in browserHub.procs
	engine  string // the engine it runs ("" attached)
	named   string // the named browser it holds; "" for throwaway windows
	product string // Browser.getVersion's
	ext     bool   // the capture extension is loaded (browservideo.go)

	capMu sync.Mutex
	cap   *capturer // its tab capture, started on first use

	exitBound time.Duration // 0: browserExitBound (shutdown)
}

// browserStartTimeout is how long a started browser has to answer CDP.
var browserStartTimeout = 60 * time.Second

// shell reports whether it is a headless shell (no extensions): started
// as the shell engine, or saying so in its product. The product alone is
// not enough: chrome-headless-shell 158 says "Chrome/…", not
// "HeadlessChrome/…".
func (p *browserProc) shell() bool {
	return p.engine == engineShell || strings.HasPrefix(p.product, "HeadlessChrome")
}

// stderrTail keeps the end of the browser's stderr for an error message.
type stderrTail struct {
	mu sync.Mutex
	b  []byte
}

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

func (t *stderrTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

// launchBrowser starts e with its CDP on a pipe (--remote-debugging-pipe):
// no port, so no other local user can drive it. A named browser's browser may
// load extensions (its own, and the capture extension, over the pipe:
// Extensions.loadUnpacked needs --enable-unsafe-extension-debugging, which
// the pipe keeps to this gateway); a throwaway one loads none.
func launchBrowser(e engine, dataDir string, profile bool, logf func(string, ...any)) (*browserProc, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	args := []string{
		"--headless", "--remote-debugging-pipe", "--user-data-dir=" + dataDir,
		"--no-first-run", "--no-default-browser-check", "--disable-background-networking",
		"--disable-sync", "--disable-features=Translate,MediaRouter", "--hide-scrollbars",
		"--mute-audio", "--password-store=basic", "--use-mock-keychain",
		// WebGL in software (SwiftShader): headless Chrome has no GPU, and
		// since Chrome 137 it gives a page no WebGL context at all without
		// these, so a map (Mapbox GL) or a canvas app does not draw (Carl
		// 2026-12-15). "unsafe" is Chrome's word for running shaders on the
		// CPU through a JIT: more for a hostile page to aim at, inside the
		// renderer's sandbox.
		"--use-angle=swiftshader", "--enable-unsafe-swiftshader",
	}
	if profile {
		args = append(args, "--enable-unsafe-extension-debugging", "--allowlisted-extension-id="+captureExtID)
	} else {
		args = append(args, "--disable-extensions")
	}
	if e.NoSandbox {
		args = append(args, "--no-sandbox")
	}
	args = append(append(args, e.Args...), "about:blank")
	cmd := exec.Command(e.Bin, args...)
	inR, inW, err := os.Pipe() // the browser reads fd 3
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe() // and writes fd 4
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{inR, outW}
	tail := &stderrTail{}
	cmd.Stderr = tail
	cmd.SysProcAttr = browserSysProcAttr()
	if err := cmd.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, fmt.Errorf("browser %s: %w", e.Bin, err)
	}
	inR.Close()
	outW.Close()
	p := &browserProc{cmd: cmd, exited: make(chan struct{}), engine: e.Name}
	p.conn = newCDPConn(&pipeTransport{r: bufio.NewReaderSize(outR, 1<<20), w: inW, rc: outR})
	go func() {
		_ = cmd.Wait()
		p.conn.close()
		close(p.exited)
	}()
	// A cold start can be slow (a snap's Chromium, a busy machine: 20s was
	// not enough in CI); one that never answers still fails, with its stderr.
	ctx, cancel := context.WithTimeout(context.Background(), browserStartTimeout)
	defer cancel()
	var v struct {
		Product string `json:"product"`
	}
	if err := p.conn.call(ctx, "", "Browser.getVersion", nil, &v); err != nil {
		p.kill()
		msg := tail.String()
		hint := ""
		if !e.NoSandbox && strings.Contains(strings.ToLower(msg), "sandbox") {
			hint = "; its sandbox cannot run here: set \"no_sandbox\": true in browser.json if you accept pages running with the gateway's rights (docs/dun-acp.md \"Cobrowsing as built\")"
		}
		if strings.Contains(msg, "SingletonLock") || strings.Contains(msg, "ProcessSingleton") {
			hint = "; its profile directory " + dataDir + " is in use by another browser"
		}
		if msg != "" {
			msg = ": " + lastLines(msg, 3)
		}
		return nil, fmt.Errorf("browser %s did not start%s%s", e.Bin, msg, hint)
	}
	p.product = v.Product
	logf("dun-acp: browser %s (engine %s, %s), pid %d", v.Product, e.Name, e.Bin, cmd.Process.Pid)
	return p, nil
}

func lastLines(s string, n int) string {
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, " / ")
}

// kill ends the browser and its children (its process group).
func (p *browserProc) kill() {
	if p.cmd == nil {
		p.conn.close()
		return
	}
	if p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
	}
	if p.tmpDir != "" {
		_ = os.RemoveAll(p.tmpDir)
	}
}

// browserSaveNote is how long a closing browser runs before logf says it
// is still saving its profile. A message only: nothing is killed then.
const browserSaveNote = 8 * time.Second

// browserExitBound is how long a closing browser has, from its
// Browser.close (or the SIGTERM sent when that is not answered), to exit
// before it is killed: well past Chrome's own limit on saving (about
// 10.6 s after Browser.close), so only a hung browser meets it, and a
// gateway's Close (an update, a restart) never waits for ever.
// browserProc.exitBound, set by a test, replaces it.
const browserExitBound = 60 * time.Second

// shutdown closes the browser the way a person quitting it would
// (Browser.close; SIGTERM, Chrome's own clean shutdown, if that is not
// answered: one that answered is shutting down already), so a named browser's cookies and storage
// are written out, and waits for it to exit. Chrome exits only once its
// network service has saved the cookies; on a busy box that took past the
// 8 s this used to wait before a kill, and a named browser lost its logins
// (2026-12-31, TestBrowserShutdownWaitsForTheExit). One that has not
// exited its exit bound after that is killed, and logf says so in
// the person's words. The kill after the exit ends only helpers that
// outlived it.
func (p *browserProc) shutdown(logf func(string, ...any)) {
	if p.cmd == nil {
		p.conn.close()
		return
	}
	name := p.named
	if name == "" {
		name = fmt.Sprintf("the browser (pid %d)", p.cmd.Process.Pid)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err := p.conn.call(ctx, "", "Browser.close", nil, nil)
	cancel()
	if err != nil {
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
	}
	limit := p.exitBound
	if limit == 0 {
		limit = browserExitBound
	}
	noteAt := min(browserSaveNote, limit)
	note := time.NewTimer(noteAt)
	defer note.Stop()
	select {
	case <-p.exited:
	case <-note.C:
		logf("dun-acp: browser %s is still saving its profile %s after Browser.close (%v); waiting for it to exit", name, noteAt, err)
		bound := time.NewTimer(limit - noteAt)
		defer bound.Stop()
		select {
		case <-p.exited:
		case <-bound.C:
			logf("dun-acp: browser %s didn't exit in %s and was stopped; its last logins may not be saved", name, limit)
		}
	}
	p.kill() // its process group: helpers that outlived it, or a hung browser
}
