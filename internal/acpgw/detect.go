package acpgw

// Finding the ACP agents on a host (docs/dun-acp.md "Agents on a host (as
// built)"). Carl 2026-12-11: "When we start an agent in a host, we should
// be able to select any agent, and it should be able to see what ACP
// enabled agents we have on the host; if none, we propose dun."
//
// The agents are agents.json's (as before, first), the dun dun-acp manages
// (managed.go), and the agents of KnownAgents found on PATH and in the
// usual install folders. Nothing else is ever run: a file is a candidate
// only when it has one of the table's names. Each is verified with a short
// ACP initialize (its agentInfo: name, version; its capabilities), killed
// by its PID after the answer or the timeout. Results are cached by the
// file (its resolved path, size, modification time and inode), so
// detecting again runs only what changed. A dun that is a script (a
// wrapper that execs the build it picks when it runs) is the exception:
// its file's state does not say what it runs, so each background look
// probes it again (verify). A failure that says nothing about the file (it
// could not start for a moment, it did not answer in time, the look ended:
// probeResult.Transient) is never the file's verdict: a background look
// (LookBackground, the bridge watcher's) probes it again, every time; a
// look that answers a request (LookAnswer) reuses it, so no request waits
// on it.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/update"
)

// KnownAgent is an ACP agent detection looks for.
type KnownAgent struct {
	Kind  string   // "dun", "claude", …
	Bins  []string // its executables' names, the current one first
	Args  []string // what makes it speak ACP on stdio
	Title string   // what to call it when it does not say
	Docs  string   // how to set it up
}

// KnownAgents is the table. A new agent is one line here.
var KnownAgents = []KnownAgent{
	{Kind: "dun", Bins: []string{"dun"}, Args: []string{"acp"}, Title: "dun",
		Docs: "https://github.com/iodesystems/dun"},
	// claude-agent-acp is the adapter's current name; claude-code-acp is
	// @zed-industries/claude-code-acp, the name it had before.
	{Kind: "claude", Bins: []string{"claude-agent-acp", "claude-code-acp"}, Title: "Claude Code",
		Docs: "https://github.com/agentclientprotocol/claude-agent-acp"},
	{Kind: "codex", Bins: []string{"codex-acp"}, Title: "Codex",
		Docs: "https://github.com/agentclientprotocol/codex-acp"},
	{Kind: "gemini", Bins: []string{"gemini"}, Args: []string{"--experimental-acp"}, Title: "Gemini CLI",
		Docs: "https://github.com/google-gemini/gemini-cli"},
}

// InstallDirs are looked in beside PATH (a gateway run by systemd or
// launchd often has a short PATH): ~ is the user's home.
var InstallDirs = []string{
	"~/.local/bin", "~/bin", "~/go/bin", "~/.npm-global/bin", "~/.bun/bin",
	"~/.volta/bin", "~/.cargo/bin", "~/.local/share/pnpm", "/usr/local/bin", "/opt/homebrew/bin",
}

// Where an agent came from.
const (
	SourceConfig  = "agents.json"
	SourcePATH    = "PATH"
	SourceManaged = "managed"
)

// ManagedDunID is the managed dun's entry: one entry, whatever its version.
const ManagedDunID = "dun.managed"

// Detected is one agent on the host, verified or not.
type Detected struct {
	ID      string   `json:"id"` // its gateway name: /a/<id>/acp; stable across restarts
	Kind    string   `json:"kind,omitempty"`
	Source  string   `json:"source"`
	Path    string   `json:"path,omitempty"`  // its file, symlinks resolved
	Found   string   `json:"found,omitempty"` // where it was found, as found
	Command string   `json:"-"`
	Args    []string `json:"-"`
	// From its initialize answer.
	Name    string          `json:"name,omitempty"`
	Title   string          `json:"title,omitempty"`
	Version string          `json:"version,omitempty"`
	Caps    json.RawMessage `json:"capabilities,omitempty"`
	Build   string          `json:"build,omitempty"` // "source build" (dun built from a checkout), "release"
	Label   string          `json:"label"`
	Error   string          `json:"error,omitempty"` // why it did not verify
	Setup   string          `json:"setup,omitempty"` // what it needs before it works
	Docs    string          `json:"docs,omitempty"`
	// file is its file as it was when it was verified (fileState): a
	// row whose file is no longer so is detected again (agents.go
	// recheckFiles). "" for one not found.
	file string
	// transient: its failure is not its file's verdict
	// (probeResult.Transient); the next background look probes it again.
	transient bool
	// last is the version its last answer said, for a row whose probe
	// failed transiently (probeResult.Last): /updates keeps such a dun's
	// row at it.
	last string
	// script: a dun whose file is not a binary (isBinary): its state does
	// not say what it runs, and each background look probes it again.
	script bool
}

// OK reports whether it verified.
func (d Detected) OK() bool { return d.Error == "" }

// Detector finds and verifies a host's agents.
type Detector struct {
	Home     string   // the gateway's home: the cache (agents-cache.json)
	UserHome string   // for ~ in Dirs and labels
	PATH     string   // the gateway's PATH
	Dirs     []string // InstallDirs, ~ expanded
	Table    []KnownAgent
	Managed  *Managed // nil: none
	// Timeout bounds a probe's wait for the initialize answer, from its
	// start (DefaultProbeTimeout when 0).
	Timeout time.Duration
	// TimeoutOf, when set, is the bound for the probe of the file found
	// at the path it is given, in place of Timeout (0: Timeout). Tests
	// bound a hanging fake short and the answering ones long.
	TimeoutOf func(found string) time.Duration
	// Env is what a probe runs with (cleanEnv(os.Environ())), before an
	// agents.json entry's own env.
	Env []string
	// NeedsModel says what dun needs before it can work ("" nothing): its
	// own check (dunNeedsModel). Tests replace it.
	NeedsModel func() string
	Logf       func(string, ...any)
	// Settle is how long a changed file must stay the same (its size and
	// modification time on two looks) before it is probed again, so a
	// file being written is not run half-written: DefaultSettle when 0.
	// After waits it (time.After when nil); tests replace it.
	Settle time.Duration
	After  func(time.Duration) <-chan time.Time
	// WatchEvery is how often the bridge watcher looks (watchBridges):
	// bridgeWatchEvery when 0. Tests shorten it.
	WatchEvery time.Duration
	// Start starts a probe's process (cmd.Start when nil); tests replace
	// it to refuse a start as busy.
	Start func(*exec.Cmd) error

	mu     sync.Mutex
	cache  map[string]probeResult
	loaded bool
	// installed is what the gateway's own installs put in place, by real
	// path: the file's state after the install and the build its install
	// record names (Installed).
	installed map[string][2]string
}

// Installed records that the gateway put the build version at real, the
// file as it is now (fileState). A probe of that state that fails
// transiently says version as the last known one (probeResult.Last), not
// the answer of the file the install replaced.
func (d *Detector) Installed(real, version string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.installed == nil {
		d.installed = map[string][2]string{}
	}
	d.installed[real] = [2]string{fileState(real), version}
}

// DefaultProbeTimeout bounds an agent's answer to the probe's initialize.
const DefaultProbeTimeout = 10 * time.Second

// NewDetector is a detector for this process's world: its PATH, the
// user's home, the table and the install folders.
func NewDetector(home string, managed *Managed, logf func(string, ...any)) *Detector {
	uh, _ := os.UserHomeDir()
	d := &Detector{Home: home, UserHome: uh, PATH: os.Getenv("PATH"), Table: KnownAgents, Managed: managed,
		Timeout: DefaultProbeTimeout, Env: cleanEnv(os.Environ()), NeedsModel: dunNeedsModel, Logf: logf}
	for _, dir := range InstallDirs {
		d.Dirs = append(d.Dirs, d.expand(dir))
	}
	return d
}

func (d *Detector) expand(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok && d.UserHome != "" {
		return filepath.Join(d.UserHome, rest)
	}
	return p
}

// candidate is an agent to verify.
type candidate struct {
	id, kind, source, found, real string
	command                       string
	args                          []string
	env                           map[string]string
	known                         *KnownAgent
	err                           string // found but not runnable
}

// Look is what a detection is for, which says what failed before it
// probes again. What verified is taken from the cache while its file is
// unchanged, and a changed file is probed, in every look.
type Look int

const (
	// LookAnswer answers a request (/agents, /updates, a CLI command):
	// every cached failure is reused, so it never waits on a re-probe.
	LookAnswer Look = iota
	// LookBackground is the bridge watcher's: it probes again the
	// failures that were transient (probeResult.Transient).
	LookBackground
	// LookRetry is Refresh's: it probes again every failure.
	LookRetry
)

// Detect finds the host's agents: agents.json's (cfg) first, then the
// managed dun, then the table's on PATH and in Dirs, one entry per file
// (two names for one file are one agent: agents.json's wins), each
// verified, the cache's failures probed again as look says.
func (d *Detector) Detect(ctx context.Context, cfg Config, look Look) []Detected {
	cands := d.candidates(cfg)
	out := make([]Detected, len(cands))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, c := range cands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = d.verify(ctx, c, look)
		}()
	}
	wg.Wait()
	d.saveCache()
	return out
}

func (d *Detector) candidates(cfg Config) []candidate {
	var out []candidate
	seen := map[string]bool{} // real paths taken
	ids := map[string]bool{}
	for _, n := range cfg.Names() {
		a := cfg.Agents[n]
		c := candidate{id: n, source: SourceConfig, command: a.Command, args: a.Args, env: a.Env}
		c.found = d.lookPath(a.Command)
		if c.found == "" {
			c.err = fmt.Sprintf("%s: not found (on PATH %s)", a.Command, d.PATH)
		} else if r, err := filepath.EvalSymlinks(c.found); err == nil {
			c.real = r
		} else {
			c.real = c.found
		}
		c.known = d.knownFor(filepath.Base(c.found), filepath.Base(a.Command))
		if c.known != nil {
			c.kind = c.known.Kind
		}
		if c.real != "" && sameArgs(c.args, c.known) {
			seen[c.real] = true // the same agent as a detected one: agents.json's is it
		}
		ids[n] = true
		out = append(out, c)
	}
	if v, p, ok := d.Managed.Current(); ok {
		_ = v
		real := p
		if r, err := filepath.EvalSymlinks(p); err == nil {
			real = r
		}
		if !seen[real] {
			seen[real] = true
			k := d.known("dun")
			out = append(out, candidate{id: ManagedDunID, kind: "dun", source: SourceManaged, found: p, real: real,
				command: p, args: argsOf(k), known: k})
			ids[ManagedDunID] = true
		}
	}
	dirs := append(filepath.SplitList(d.PATH), d.Dirs...)
	for i := range d.Table {
		k := &d.Table[i]
		for _, bin := range k.Bins {
			for _, dir := range dirs {
				if dir == "" || !filepath.IsAbs(dir) {
					continue
				}
				p := filepath.Join(dir, bin)
				if !isExec(p) {
					continue
				}
				real, err := filepath.EvalSymlinks(p)
				if err != nil || seen[real] {
					continue
				}
				seen[real] = true
				id := d.idFor(bin, p, ids)
				ids[id] = true
				out = append(out, candidate{id: id, kind: k.Kind, source: SourcePATH, found: p, real: real,
					command: p, args: argsOf(k), known: k})
			}
		}
	}
	return out
}

func argsOf(k *KnownAgent) []string {
	if k == nil {
		return nil
	}
	return append([]string(nil), k.Args...)
}

// sameArgs: an agents.json entry runs its file as the table would (dun
// with "acp"), so a detected one at the same file is the same agent.
func sameArgs(args []string, k *KnownAgent) bool {
	if k == nil {
		return true
	}
	return strings.Join(args, "\x00") == strings.Join(k.Args, "\x00")
}

func (d *Detector) known(kind string) *KnownAgent {
	for i := range d.Table {
		if d.Table[i].Kind == kind {
			return &d.Table[i]
		}
	}
	return nil
}

// knownFor is the table's entry an executable's name is, if any.
func (d *Detector) knownFor(names ...string) *KnownAgent {
	for i := range d.Table {
		for _, b := range d.Table[i].Bins {
			for _, n := range names {
				if n == b {
					return &d.Table[i]
				}
			}
		}
	}
	return nil
}

// lookPath finds cmd as exec would with the detector's PATH.
func (d *Detector) lookPath(cmd string) string {
	if strings.Contains(cmd, "/") {
		if isExec(cmd) {
			return cmd
		}
		return ""
	}
	for _, dir := range filepath.SplitList(d.PATH) {
		if dir == "" {
			continue
		}
		if p := filepath.Join(dir, cmd); isExec(p) {
			return p
		}
	}
	return ""
}

func isExec(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

var slugBad = regexp.MustCompile(`[^A-Za-z0-9]+`)

// idFor is a detected agent's id, from its name and its folder: dun in
// ~/.local/bin is "dun.local-bin", in /usr/local/bin "dun.usr-local-bin".
// The same file is the same id after a restart, so a session's log names
// its agent for good. One that would clash, or run long, is the name and
// a hash of the path.
func (d *Detector) idFor(bin, found string, taken map[string]bool) string {
	dir := filepath.Dir(found)
	if d.UserHome != "" {
		if rel, err := filepath.Rel(d.UserHome, dir); err == nil && !strings.HasPrefix(rel, "..") {
			dir = rel
		}
	}
	slug := strings.Trim(slugBad.ReplaceAllString(strings.ToLower(dir), "-"), "-")
	id := bin + "." + slug
	if slug == "" {
		id = bin + ".home"
	}
	if !agentName.MatchString(id) || taken[id] {
		sum := sha256.Sum256([]byte(SourcePATH + "\x00" + found))
		id = bin + "." + hex.EncodeToString(sum[:4])
	}
	return id
}

// probeResult is what verifying one file found; cached by its key.
type probeResult struct {
	Name    string          `json:"name,omitempty"`
	Title   string          `json:"title,omitempty"`
	Version string          `json:"version,omitempty"`
	Caps    json.RawMessage `json:"caps,omitempty"`
	Err     string          `json:"err,omitempty"`
	SrcDir  string          `json:"srcDir,omitempty"`
	Release bool            `json:"release,omitempty"`
	// Transient: Err says nothing about the file. It could not start for
	// a moment (ETXTBSY after busyTries, EAGAIN, ENOMEM, EMFILE, ENFILE,
	// no pipe), it did not answer initialize within the timeout, or the
	// look's ctx ended. Never the file's verdict: each LookBackground
	// probes it again; LookAnswer reuses it (verify).
	Transient bool `json:"transient,omitempty"`
	// Last, on a transient failure, is the version the file's last answer
	// said (this state's or the one before), "" when none answered.
	Last string `json:"last,omitempty"`
}

// fileState is the file at path as it is now: its size, modification time
// and inode ("" when it is not there). Two equal states are the same file,
// unchanged, as far as a stat can tell.
func fileState(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	_, ino, _ := fileOwner(fi)
	return fmt.Sprintf("%d\x00%d\x00%d", fi.Size(), fi.ModTime().UnixNano(), ino)
}

// cacheKey is a file as it is now: its resolved path, its state
// (fileState), and how it is run. state is the state it was keyed with.
func cacheKey(c candidate) (key, state string, ok bool) {
	state = fileState(c.real)
	if state == "" {
		return "", "", false
	}
	env, _ := json.Marshal(c.env)
	return fmt.Sprintf("%s\x00%s\x00%s\x00%s", c.real, state, strings.Join(c.args, " "), env), state, true
}

// rowFile is what a row's file is now: where its name leads (symlinks
// resolved) and that file's state; "" when it is gone.
func rowFile(found string) string {
	real, err := filepath.EvalSymlinks(found)
	if err != nil {
		return ""
	}
	st := fileState(real)
	if st == "" {
		return ""
	}
	return real + "\x00" + st
}

// DefaultSettle is how long a changed file must keep still before it is
// probed again.
const DefaultSettle = time.Second

// settleTries bounds the waits for a file that keeps changing: after them
// the answer is the last detection's, and the next look tries again.
const settleTries = 5

// changed is the rows whose file is no longer what was verified (a new
// build at the same path, a symlink moved, the file gone), each with what
// it is now.
func changedFiles(rows []Detected) map[string]string {
	var out map[string]string
	for _, r := range rows {
		if r.file == "" || r.Found == "" {
			continue
		}
		if now := rowFile(r.Found); now != r.file {
			if out == nil {
				out = map[string]string{}
			}
			out[r.Found] = now
		}
	}
	return out
}

// settle waits until each of files (found → its state, rowFile) is the
// same on two looks Settle apart; false when one keeps changing past
// settleTries, or ctx ends.
func (d *Detector) settle(ctx context.Context, files map[string]string) bool {
	after, wait := d.After, d.Settle
	if after == nil {
		after = time.After
	}
	if wait <= 0 {
		wait = DefaultSettle
	}
	for range settleTries {
		select {
		case <-after(wait):
		case <-ctx.Done():
			return false
		}
		still := true
		for f, was := range files {
			if now := rowFile(f); now != was {
				files[f], still = now, false
			}
		}
		if still {
			return true
		}
	}
	return false
}

func (d *Detector) cachePath() string {
	if d.Home == "" {
		return ""
	}
	return filepath.Join(d.Home, "agents-cache.json")
}

func (d *Detector) loadCacheLocked() {
	if d.loaded {
		return
	}
	d.loaded = true
	d.cache = map[string]probeResult{}
	if p := d.cachePath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &d.cache)
		}
	}
	if d.cache == nil { // a file of "null"
		d.cache = map[string]probeResult{}
	}
}

func (d *Detector) saveCache() {
	p := d.cachePath()
	if p == "" {
		return
	}
	d.mu.Lock()
	b, err := json.MarshalIndent(d.cache, "", " ")
	d.mu.Unlock()
	if err == nil {
		_ = fsutil.WriteAtomic(p, append(b, '\n'), 0o600)
	}
}

func (d *Detector) verify(ctx context.Context, c candidate, look Look) Detected {
	r := Detected{ID: c.id, Kind: c.kind, Source: c.source, Path: c.real, Found: c.found, Command: c.command, Args: c.args}
	if c.known != nil {
		r.Docs = c.known.Docs
	}
	if c.err != "" {
		r.Error = c.err
		r.Label = d.label(r, c)
		return r
	}
	key, state, ok := cacheKey(c)
	if ok && c.found != "" {
		r.file = c.real + "\x00" + state
		r.script = c.kind == "dun" && !isBinary(c.real)
	}
	var res probeResult
	d.mu.Lock()
	d.loadCacheLocked()
	cached, hit := d.cache[key]
	prevState, prev, had := "", probeResult{}, false
	if ok && !hit {
		prevState, prev, had = d.entryLocked(c.real)
	}
	d.mu.Unlock()
	switch {
	case ok && hit && !(look == LookBackground && r.script) &&
		(cached.Err == "" || look == LookAnswer || (look == LookBackground && !cached.Transient)):
		res = cached
	case look == LookBackground && had:
		// The file changed since its probe: recheckFiles probes it once
		// it has kept still. A background look does not run it, maybe
		// half-written; the row stays the last probe's, of that state.
		res, r.file = prev, c.real+"\x00"+prevState
	default:
		res = d.probe(ctx, c)
		if res.Err != "" && res.Transient {
			// What answered before carries over: this file's earlier
			// probe, or the one before it changed.
			before, was := cached, hit
			if !was {
				before, was = prev, had
			}
			if was {
				res.Last = before.Version
				if before.Err != "" {
					res.Last = before.Last
				}
			}
			// The gateway's own install of this state knows better.
			d.mu.Lock()
			if in, put := d.installed[c.real]; put && in[0] == state {
				res.Last = in[1]
			}
			d.mu.Unlock()
		}
		if ok {
			d.mu.Lock()
			// One entry per file: a file that changed leaves its old key.
			for k := range d.cache {
				if strings.HasPrefix(k, c.real+"\x00") {
					delete(d.cache, k)
				}
			}
			d.cache[key] = res
			d.mu.Unlock()
		}
	}
	r.Name, r.Title, r.Version, r.Caps, r.Error = res.Name, res.Title, res.Version, res.Caps, res.Err
	r.transient = res.Transient
	if res.Err != "" {
		r.last = res.Last
	}
	switch {
	case res.SrcDir != "":
		r.Build = "source build"
	case res.Release:
		r.Build = "release"
	}
	if r.Error == "" && c.kind == "dun" && d.NeedsModel != nil {
		r.Setup = d.NeedsModel()
	}
	r.Label = d.label(r, c)
	return r
}

// isBinary reports whether the file at path is an executable binary
// (ELF, Mach-O, PE): what it runs is the file, so its state (fileState)
// says what it runs. Anything else (a #! script: Carl's ~/.local/bin/dun
// execs the build managed.json names) may run another program each time
// with its file unchanged. Only dun's rows ask (Detected.script): its
// sessions follow their install (bridges.go), and probing the node
// scripts other agents are (gemini, claude-agent-acp) each 30 s would
// start node each time for a label.
func isBinary(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [4]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return false
	}
	switch string(b[:]) {
	case "\x7fELF",
		"\xfe\xed\xfa\xce", "\xce\xfa\xed\xfe", // Mach-O 32-bit
		"\xfe\xed\xfa\xcf", "\xcf\xfa\xed\xfe", // Mach-O 64-bit
		"\xca\xfe\xba\xbe": // Mach-O universal
		return true
	}
	return string(b[:2]) == "MZ" // PE
}

// entryLocked is the cache's entry for the file at real, under the state
// it was probed in (one entry per file). d.mu is held.
func (d *Detector) entryLocked(real string) (state string, res probeResult, ok bool) {
	for k, v := range d.cache {
		rest, found := strings.CutPrefix(k, real+"\x00")
		if !found {
			continue
		}
		if f := strings.SplitN(rest, "\x00", 4); len(f) == 4 {
			return strings.Join(f[:3], "\x00"), v, true
		}
	}
	return "", probeResult{}, false
}

// ranVersion is what a session's process the gateway started from file
// (rowFile at its start) said its version is in initialize: the file's
// version now, as a probe of it would find, so the cached result for that
// file takes it (Server.ranVersion).
func (d *Detector) ranVersion(file, v string) {
	d.mu.Lock()
	d.loadCacheLocked()
	for k, res := range d.cache {
		if strings.HasPrefix(k, file+"\x00") && res.Err == "" {
			res.Version = v
			d.cache[k] = res
		}
	}
	d.mu.Unlock()
	d.saveCache()
}

// busyTries and busyWait bound probe's tries of a file refused as busy
// (ETXTBSY).
const (
	busyTries = 5
	busyWait  = 50 * time.Millisecond
)

// probe runs c, sends it an ACP initialize and reads its answer, then
// kills it by its PID: an answer within the timeout verifies it. A Go
// binary's build information (dun's -ldflags: a source build names its
// checkout) is read from the file, without running it.
func (d *Detector) probe(ctx context.Context, c candidate) probeResult {
	var res probeResult
	if c.kind == "dun" {
		res.SrcDir, res.Release = goBuild(c.real)
	}
	timeout := d.Timeout
	if d.TimeoutOf != nil {
		if t := d.TimeoutOf(c.found); t > 0 {
			timeout = t
		}
	}
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	// The file found, not the command: exec would look it up on this
	// process's PATH, which need not be the detector's.
	newCmd := func() *exec.Cmd {
		cmd := exec.Command(c.found, c.args...)
		cmd.Env = append([]string(nil), d.Env...)
		for k, v := range c.env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		if d.UserHome != "" {
			cmd.Dir = d.UserHome
		}
		return cmd
	}
	start := d.Start
	if start == nil {
		start = (*exec.Cmd).Start
	}
	// fail is a failure's answer, logged; transient when it says nothing
	// about the file (probeResult.Transient), or the look's ctx ended.
	fail := func(pid int, why string, transient bool) probeResult {
		res.Err, res.Transient = why, transient || ctx.Err() != nil
		switch {
		case d.Logf == nil:
		case pid == 0: // it did not start
			d.Logf("dun-acp: detect: %s: %s", c.found, why)
		default:
			d.Logf("dun-acp: detect: %s (pid %d): %s", c.found, pid, why)
		}
		return res
	}
	var (
		cmd            *exec.Cmd
		stdin          io.WriteCloser
		stdout, stderr io.ReadCloser
	)
	for try := 0; ; try++ {
		cmd = newCmd()
		var err error
		if stdin, err = cmd.StdinPipe(); err != nil {
			return fail(0, err.Error(), true) // this process's descriptors, not the file
		}
		if stdout, err = cmd.StdoutPipe(); err != nil {
			return fail(0, err.Error(), true)
		}
		if stderr, err = cmd.StderrPipe(); err != nil {
			return fail(0, err.Error(), true)
		}
		err = start(cmd)
		if err == nil {
			break
		}
		// "text file busy": a file just written can be refused for a
		// moment while a fork of another goroutine of this process (a
		// session's bridge starting) still holds its descriptor (Go issue
		// 22315; dundcli's probeBuild has it too). Asked again after a
		// moment; past busyTries the failure is transient, not the file's
		// verdict: the next background look probes it again
		// (TestBridgesWatcher, aw4 i_1max116n25066sfm27yjr7).
		if errors.Is(err, syscall.ETXTBSY) && try < busyTries {
			select {
			case <-time.After(busyWait):
				continue
			case <-ctx.Done():
			}
		}
		return fail(0, "cannot run it: "+err.Error(), busyStart(err))
	}
	pid := cmd.Process.Pid
	errTail := &tailBuffer{max: 600}
	errDone := make(chan struct{})
	go func() {
		defer close(errDone)
		_, _ = io.Copy(errTail, stderr)
	}()
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false},"clientInfo":{"name":"dun-acp","title":"dun-acp agent detection"}}}` + "\n"
	_, _ = io.WriteString(stdin, init)

	type answer struct {
		result json.RawMessage
		err    string
	}
	got := make(chan answer, 1)
	go func() {
		br := bufio.NewReaderSize(stdout, 64<<10)
		for {
			line, err := br.ReadBytes('\n')
			if t := strings.TrimSpace(string(line)); t != "" {
				var m struct {
					ID     json.RawMessage `json:"id"`
					Result json.RawMessage `json:"result"`
					Error  json.RawMessage `json:"error"`
				}
				if json.Unmarshal([]byte(t), &m) != nil {
					got <- answer{err: fmt.Sprintf("not an ACP agent: it wrote %q", clipTo(t, 120))}
					return
				}
				if string(m.ID) == "1" {
					if len(m.Error) > 0 && string(m.Error) != "null" {
						got <- answer{err: "it refused initialize: " + clipTo(string(m.Error), 200)}
					} else {
						got <- answer{result: m.Result}
					}
					return
				}
				// a notification, or a request of its own: not the answer yet
			}
			if err != nil {
				got <- answer{err: "exited before answering initialize"}
				return
			}
		}
	}()
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var a answer
	timedOut := false
	select {
	case a = <-got:
	case <-tctx.Done():
		a.err, timedOut = fmt.Sprintf("did not answer initialize within %s", timeout), true
	}
	_ = stdin.Close()
	_ = cmd.Process.Kill() // by its PID; it has answered, or failed
	waited := make(chan error, 1)
	go func() {
		select {
		case <-errDone:
		case <-time.After(2 * time.Second): // a child of its kept stderr open
		}
		waited <- cmd.Wait()
	}()
	if a.err != "" {
		werr := <-waited
		why := a.err
		if strings.HasPrefix(why, "exited") && werr != nil {
			why += " (" + werr.Error() + ")"
		}
		if t := strings.TrimSpace(errTail.String()); t != "" && !timedOut {
			why += ": " + clipTo(lastLine(t), 200)
		}
		return fail(pid, why, timedOut)
	}
	go func() { <-waited }() // reaped in the background
	var init2 struct {
		Info *struct {
			Name    string `json:"name"`
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"agentInfo"`
		Caps            json.RawMessage `json:"agentCapabilities"`
		ProtocolVersion json.RawMessage `json:"protocolVersion"`
	}
	if json.Unmarshal(a.result, &init2) != nil || len(init2.ProtocolVersion) == 0 {
		return fail(pid, "not an ACP agent: its initialize answer has no protocolVersion", false)
	}
	if init2.Info != nil {
		res.Name, res.Title, res.Version = init2.Info.Name, init2.Info.Title, init2.Info.Version
	}
	res.Caps = init2.Caps
	return res
}

// busyStart reports whether a start's error is this moment's, not the
// file's: busy (ETXTBSY), or this process or the host out of processes,
// memory or descriptors. A missing file, no permission or a bad format is
// the file's.
func busyStart(err error) bool {
	for _, e := range []syscall.Errno{syscall.ETXTBSY, syscall.EAGAIN, syscall.ENOMEM, syscall.EMFILE, syscall.ENFILE} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// goBuild reads a Go binary's build information: the checkout a source
// build of dun names (-X main.srcDir=…), and whether it is a release
// (-X main.channel=release).
func goBuild(path string) (srcDir string, release bool) {
	bi, err := update.ReadBuildInfo(path)
	if err != nil {
		return "", false
	}
	for _, s := range bi.Settings {
		if s.Key != "-ldflags" {
			continue
		}
		for _, f := range strings.Fields(s.Value) {
			if v, ok := strings.CutPrefix(f, "main.srcDir="); ok {
				srcDir = strings.Trim(v, `"'`)
			}
			if f == "main.channel=release" {
				release = true
			}
		}
	}
	return srcDir, release
}

var describeTail = regexp.MustCompile(`-g[0-9a-f]{7,40}(-dirty)?$`)

// shortVersion drops a git describe's commit hash: v0.19.0-27-g9ae9b170 is
// v0.19.0-27.
func shortVersion(v string) string { return describeTail.ReplaceAllString(v, "") }

// label is how the desk names an agent: "dun v0.19.0-27 · ~/.local/bin
// (source build)", "dun v0.20.0 · managed".
func (d *Detector) label(r Detected, c candidate) string {
	name := r.Title
	if name == "" {
		name = r.Name
	}
	if name == "" && c.known != nil {
		name = c.known.Title
	}
	if name == "" {
		name = r.ID
	}
	s := name
	if v := shortVersion(r.Version); v != "" {
		s += " " + v
	}
	where := "managed"
	if r.Source != SourceManaged {
		p := r.Found
		if p == "" {
			p = c.command
		}
		where = tildePath(filepath.Dir(p), d.UserHome)
	}
	s += " · " + where
	var notes []string
	if r.Build == "source build" {
		notes = append(notes, "source build")
	}
	if r.Source == SourceConfig {
		notes = append(notes, "agents.json: "+r.ID)
	}
	if len(notes) > 0 {
		s += " (" + strings.Join(notes, ", ") + ")"
	}
	return s
}

func tildePath(p, home string) string {
	if home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, home+string(filepath.Separator)); ok {
		return "~/" + rest
	}
	return p
}

func clipTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	b   []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// DefaultAgent is the agent New session starts with: setting when it
// names an agent that verified, else the managed dun, else the first that
// verified, else "".
func DefaultAgent(setting string, rows []Detected) string {
	for _, r := range rows {
		if r.ID == setting && r.OK() {
			return r.ID
		}
	}
	for _, r := range rows {
		if r.Source == SourceManaged && r.OK() {
			return r.ID
		}
	}
	for _, r := range rows {
		if r.OK() {
			return r.ID
		}
	}
	return ""
}

// ErrNoSuchAgent: a default that names no agent.
var ErrNoSuchAgent = errors.New("no such agent on this host")

// sortRows puts the default first and keeps the rest in detection order
// (agents.json, managed, PATH).
func sortRows(rows []Detected, def string) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ID == def && rows[j].ID != def })
}
