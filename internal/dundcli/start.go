package dundcli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/proto"
)

// The one starter (docs/sessions-and-dund.md "Starting dund"): every
// client in this binary reaches dund through Dial, which starts dund when
// nothing listens. The TUI calls it; dun msg, dun watch, dun acp and dun
// mcp through tui.DialDund; `dund wake --start` through Start, which is
// how dun-acp starts the host's dund (it runs that dun's `dund wake
// --start`: the dund it starts is the host's binary, not dun-acp's).

const (
	// dundStartWait bounds the wait for a started dund's socket: an upper
	// bound on an event wait (the socket's create), not a poll.
	dundStartWait = 10 * time.Second
	// dundStopWait is how long a dund that still holds its pidfile but no
	// longer answers (it is stopping its engines) is given to exit: an
	// upper bound on the wait for its lock's release.
	dundStopWait = 30 * time.Second
	// refusedRedial is when a dial refused right after the socket's
	// create is tried again: bind makes the file before listen, and where
	// no event follows (kqueue sends no chmod for a socket) nothing else
	// would wake the wait. One retry per refusal, not a poll.
	refusedRedial = 50 * time.Millisecond
)

// Dial connects to the service for DUN_HOME, starting it when nothing
// listens. key is the provider key to hand the service it starts, via
// DUN_LLM_KEY: it is off the engine's argv, so it reaches the engine
// through the service's environment, which the engine inherits.
//
// Starts are serialized by a lock on <home>/dund.start.lock: two callers
// at once (two processes, or two goroutines) start dund once; the second
// finds it answering once the first is done.
func Dial(key string) (net.Conn, error) {
	home := dunconfig.DunHome()
	sock := Socket(home)
	if c, err := DialRunning(); err == nil {
		return c, nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	unlock, err := startLock(home)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if c, err := net.Dial("unix", sock); err == nil {
		return c, nil // another starter's dund
	}
	if c, err := waitDundStopped(home, sock); err != nil || c != nil {
		return c, err
	}
	w, err := watchSocket(home, sock) // before the start: its create is not missed
	if err != nil {
		return nil, err
	}
	defer w.close()
	if err := startDund(home, key); err != nil {
		return nil, err
	}
	return w.ready(dundStartWait)
}

// DialRunning connects to the service for DUN_HOME if one answers; it
// never starts one (`dun -p`: a run that finds none runs standalone).
func DialRunning() (net.Conn, error) {
	return net.Dial("unix", Socket(dunconfig.DunHome()))
}

// startLock takes <home>/dund.start.lock, blocking while another starter
// has it. The kernel lets go when the holder dies.
func startLock(home string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(home, "dund.start.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("dund start lock: %w", err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("dund start lock: %w", err)
	}
	return func() { f.Close() }, nil
}

// sockWatch follows the socket's directory and home: the socket's create
// (dund listens) and the pidfile's removal (dund exited).
type sockWatch struct {
	w             *fsnotify.Watcher
	home, sock    string
	pidfile, logf string
}

func watchSocket(home, sock string) (*sockWatch, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("watch for dund's socket: %w", err)
	}
	dirs := []string{filepath.Dir(sock)}
	if filepath.Clean(home) != filepath.Dir(sock) {
		dirs = append(dirs, home)
	}
	for _, d := range dirs {
		if err := w.Add(d); err != nil {
			w.Close()
			return nil, fmt.Errorf("watch %s for dund's socket: %w", d, err)
		}
	}
	return &sockWatch{w: w, home: home, sock: sock, pidfile: filepath.Join(home, "dund.pid"), logf: dunconfig.DundLog()}, nil
}

func (s *sockWatch) close() { _ = s.w.Close() }

// ready waits for the socket to answer: a dial now, then one at each
// event naming the socket. The pidfile's removal is dund's exit.
func (s *sockWatch) ready(limit time.Duration) (net.Conn, error) {
	if c, err := net.Dial("unix", s.sock); err == nil {
		return c, nil
	}
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	var redial <-chan time.Time
	for {
		select {
		case ev, ok := <-s.w.Events:
			if !ok {
				return nil, errors.New("the watch for dund's socket closed")
			}
			if ev.Name == s.pidfile && ev.Has(fsnotify.Remove) {
				if c, err := net.Dial("unix", s.sock); err == nil {
					return c, nil
				}
				return nil, fmt.Errorf("dund exited before it answered at %s (see %s)", s.sock, s.logf)
			}
			if ev.Name != s.sock || ev.Has(fsnotify.Remove) {
				continue
			}
			c, err := net.Dial("unix", s.sock)
			if err == nil {
				return c, nil
			}
			if redial == nil {
				redial = time.After(refusedRedial)
			}
		case <-redial:
			redial = nil
			if c, err := net.Dial("unix", s.sock); err == nil {
				return c, nil
			}
		case err := <-s.w.Errors:
			return nil, fmt.Errorf("watch for dund's socket: %w", err)
		case <-deadline.C:
			_, err := net.Dial("unix", s.sock)
			return nil, fmt.Errorf("dund did not come up at %s (see %s): %w", s.sock, s.logf, err)
		}
	}
}

// waitDundStopped waits for a dund that is alive but not answering (one
// stopping its engines) to exit, so the one started next is not refused
// as "already running". It ends at the pidfile lock's release (the
// kernel's, at that dund's exit) or the socket answering (a re-exec keeps
// the lock: that conn is returned, and nothing is started).
func waitDundStopped(home, sock string) (net.Conn, error) {
	pid, alive := Running(home)
	if !alive {
		return nil, nil
	}
	w, err := watchSocket(home, sock)
	if err != nil {
		return nil, err
	}
	defer w.close()
	// Nothing printed: this runs behind the TUI's first frame (runTUI),
	// whose status line says it is starting the session.
	released := lockReleased(w.pidfile)
	if c, err := net.Dial("unix", sock); err == nil {
		return c, nil
	}
	deadline := time.NewTimer(dundStopWait)
	defer deadline.Stop()
	gone := func() bool { _, alive := Running(home); return !alive }
	for {
		select {
		case <-released:
			released = nil
			if gone() {
				return nil, nil
			}
			// An older build's dund takes no lock: its pidfile's removal
			// or its socket says the rest.
		case ev, ok := <-w.w.Events:
			if !ok {
				return nil, errors.New("the watch for dund's socket closed")
			}
			if ev.Name == w.pidfile && ev.Has(fsnotify.Remove) && gone() {
				return nil, nil
			}
			if ev.Name == sock && !ev.Has(fsnotify.Remove) {
				if c, err := net.Dial("unix", sock); err == nil {
					return c, nil // it came back (a re-exec): use it
				}
			}
		case err := <-w.w.Errors:
			return nil, fmt.Errorf("watch for dund's socket: %w", err)
		case <-deadline.C:
			return nil, fmt.Errorf("dund (pid %d) holds %s but has not answered for %s — it is stuck stopping: kill -9 %d, then start dun again (see %s)",
				pid, w.pidfile, dundStopWait, pid, w.logf)
		}
	}
}

// lockReleased is closed once a shared lock on path is granted: its dund's
// exclusive lock is gone. The lock is let go at once, so the next dund's
// claim is not refused. Past the caller's deadline the goroutine stays in
// flock until that dund dies (a blocked flock is not interruptible).
func lockReleased(path string) <-chan struct{} {
	ch := make(chan struct{})
	f, err := os.Open(path)
	if err != nil {
		close(ch) // no pidfile: no lock
		return ch
	}
	go func() {
		defer f.Close()
		for {
			err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH)
			if !errors.Is(err, syscall.EINTR) {
				break
			}
		}
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		close(ch)
	}()
	return ch
}

// startDund starts the service: the installed one (a systemd unit, or a
// launchd agent on macOS) when there is one for this DUN_HOME, so its flags
// apply; else `dun dund serve` from this binary, in its own session so it
// outlives the client, output to dund.log. Either way the web listener is
// what <home>/dund/web.json says (`dun dund enable web`).
func startDund(home, key string) error {
	if ServiceServes(ServiceUnit, home) {
		return StartService(ServiceUnit)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logf, err := os.OpenFile(dunconfig.DundLog(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	// Through sh, in the background: dund is sh's child, and sh exits at
	// once, so dund is not this process's. As this process's child a dund
	// that died stayed a zombie until this process reaped it, and a TUI
	// that re-exec'd itself (/reload, a new build) never did: its pid
	// stayed "alive" and every later start refused (Carl's Mac,
	// 2026-12-11; the pidfile's lock, pidlock.go, is the other half).
	argv := append([]string{"/bin/sh", "-c", `"$@" </dev/null & exit 0`, "sh"}, serveArgv(exe)...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = dundServeEnv(key)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("start dund: %w", err)
	}
	return nil
}

// serveArgv is the command startDund runs (tests start a fake dund).
var serveArgv = dundServeArgv

// dundServeArgv is the command a self-started dund runs: `dun dund serve`,
// in a transient systemd scope of its own when this process is in a
// service's cgroup (the gateway's `dun acp`, Carl 2026-12-18). Without
// the scope dund is in that cgroup, and the service's restart (dun-acp's
// update: KillMode=control-group) stopped dund with it: every turn cut,
// and nothing started dund again until the next session was opened. A
// new session (Setsid) leaves a process group, never a cgroup. Elsewhere
// (a terminal, a test run in its own capped scope) it starts plainly, as
// before. On a Mac launchd ends a job's process group, not its session's
// strays: Setsid already keeps dund out of it.
func dundServeArgv(exe string) []string {
	argv := []string{exe, "dund", "serve", "--dun", exe}
	if !inServiceCgroup() {
		return argv
	}
	if pre := dundScopePrefix(); pre != nil {
		return append(slices.Clone(pre), argv...)
	}
	return argv
}

// dundScopePrefix and inServiceCgroup are variables for the tests.
var (
	dundScopePrefix = dund.ScopePrefix
	inServiceCgroup = func() bool { return serviceCgroup(readSelfCgroup()) }
)

func readSelfCgroup() string {
	b, _ := os.ReadFile("/proc/self/cgroup")
	return string(b)
}

// serviceCgroup reports whether /proc/self/cgroup's text puts this process
// in a systemd service's cgroup: a unit whose stop or restart ends
// everything in it (ServiceCgroupUnit). INVOCATION_ID is not the test: a
// terminal's tmux can carry it from the session that started it.
func serviceCgroup(text string) bool { return ServiceCgroupUnit(text) != "" }

// runEnv are the variables of the starting client's run, not dund's: the
// session markers of a client inside a session (its control, not dund's)
// and `dun -p`'s routing (DUN_P_DUND; proto.ClientRunEnv, which dund sets
// per session). A dund that kept them would hand them to every engine it
// starts later.
var runEnv = []string{"DUN_SESSION_TOKEN", "DUN_CTL", "DUN_SESSION", "DUN_SESSION_ID", "DUN_DUND", "DUN_P_DUND", proto.ClientRunEnv}

// dundServeEnv is the environment a self-started dund runs in: this
// process's less runEnv, with the provider key as DUN_LLM_KEY when it is
// not already carried: a key in the environment wins over one passed on
// the CLI, and a present-but-empty value is not a key, so the passed one
// fills it. The engine dund spawns inherits it, which is how the key
// reaches the engine off its argv.
func dundServeEnv(key string) []string {
	have := envValue("DUN_LLM_KEY", os.Environ()) != ""
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case slices.Contains(runEnv, k), k == "DUN_CHILD":
		case k == "DUN_LLM_KEY" && !have:
		default:
			env = append(env, kv)
		}
	}
	if key != "" && !have {
		env = append(env, "DUN_LLM_KEY="+key)
	}
	return append(env, "DUN_CHILD=1")
}

// envValue reads name from env ("K=V" pairs), the empty string when absent.
func envValue(name string, env []string) string {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	return ""
}
