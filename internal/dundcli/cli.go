// Package dundcli is the command line of dun's session service, run as
// `dun dund …` (or the standalone dund binary): it runs every session's
// engine, keeps each session's events, and serves clients over a unix socket.
//
//	dund serve       run the service (one per DUN_HOME)
//	dund wake        start it when its last stop left work to resume (wake.go)
//	dund sessions    list your sessions
//	dund token create|list|revoke   named API tokens (the mcp socket's, docs/mcpx-protocol.md)
//	dund rag         search and fill the retrieval indexes (docs/rag.md)
//	dund enable|disable web   the HTTP listener peer dunds dial, at runtime (web.go)
//	dund status|name|connect|pair|unpair|peers   peer dunds (peercmd.go)
//	dund version     the installed build beside dund's, each engine's and each client's (versioncmd.go)
//
// Paths: $DUN_HOME (default ~/.dun) holds dund.sock (0600), mcp.sock (0600:
// MCP tools for a shell, docs/mcpx-protocol.md), dund.pid, the
// registry in dund/, the retrieval indexes in dund/rag/ and, when a client started the service, dund.log.
package dundcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/internal/managedrun"
	"github.com/iodesystems/dun/internal/ragd"
	"github.com/iodesystems/dun/proto"
)

// Main runs the command line with args (without the program name) and
// returns the process exit code.
func Main(args []string) int {
	root := newRoot()
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "dund:", err)
		if errors.Is(err, errHandover) {
			return handoverExit
		}
		return 1
	}
	return 0
}

// maxSocketPath is the longest unix socket path bind accepts
// (ctl.MaxHomeSock).
func maxSocketPath() int { return ctl.MaxHomeSock() }

// Socket is the service's socket for a DUN_HOME, as a client finds it
// (SocketFile).
func Socket(home string) string { return SocketFile(home, "dund") }

// MCPSocket is dund's mcp socket (docs/mcpx-protocol.md) where dund binds
// it: $DUN_MCP_SOCK, else ctl.HomeSocket(home, "mcp").
func MCPSocket(home string) string {
	if p := os.Getenv("DUN_MCP_SOCK"); p != "" {
		return p
	}
	return ctl.HomeSocket(home, "mcp")
}

// SocketFile is where a client finds one of DUN_HOME's sockets: the first
// of ctl.HomeSocketPaths that is this user's socket (ctl.CheckSocket),
// else the first. <home>/<name>.sock, or for a long home
// <name>-<hash of home>.sock in $XDG_RUNTIME_DIR, else in <temp>/dun-<uid>;
// a server before v0.27 bound that one in the shared temp dir (remove after
// v0.27.x). The server binds ctl.HomeSocket.
func SocketFile(home, name string) string {
	paths := ctl.HomeSocketPaths(home, name)
	for _, p := range paths {
		if ctl.CheckSocket(p) == nil {
			return p
		}
	}
	return paths[0]
}

// loader holds the flags every command shares.
type loader struct {
	home string
	sock string
}

func (l *loader) load() {
	if l.home == "" {
		l.home = os.Getenv("DUN_HOME")
	}
	if l.home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			l.home = filepath.Join(h, ".dun")
		}
	}
}

func (l *loader) socket() string {
	if l.sock != "" {
		return l.sock
	}
	return Socket(l.home)
}

// bindSocket is where serve binds: --socket, else ctl.HomeSocket.
func (l *loader) bindSocket() string {
	if l.sock != "" {
		return l.sock
	}
	return ctl.HomeSocket(l.home, "dund")
}

func (l *loader) pidfile() string { return filepath.Join(l.home, "dund.pid") }

func newRoot() *cobra.Command {
	l := &loader{}
	root := &cobra.Command{
		Use:           "dund",
		Short:         "dun's session service",
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&l.home, "home", "", "state directory (default $DUN_HOME, else ~/.dun)")
	root.PersistentFlags().StringVar(&l.sock, "socket", "", "unix socket (default <home>/dund.sock)")
	root.AddCommand(serveCmd(l), sessionsCmd(l), tokenCmd(l), serviceCmd(l), ragCmd(l), enableCmd(l), disableCmd(l),
		statusCmd(l), nameCmd(l), connectCmd(l), pairCmd(l), unpairCmd(l), peersCmd(l), addressCmd(l), versionCmd(l), wakeCmd(l))
	addPS(root, l)
	return root
}

func serveCmd(l *loader) *cobra.Command {
	var bin, httpAddr string
	var checkOnly bool
	var handoverFrom int
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "run the service",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l.load()
			if bin == "" {
				bin = defaultDun()
			}
			for _, f := range removedServeFlags {
				if cmd.Flags().Changed(f) {
					fmt.Fprintf(os.Stderr, "dund: --%s ignored: the web client, sign-in and the Android releases were removed (use dun-acp)\n", f)
				}
			}
			if checkOnly {
				return check(l, bin, httpAddr, handoverFrom)
			}
			return serve(cmd.Context(), l, bin, httpAddr)
		},
	}
	cmd.Flags().StringVar(&bin, "dun", "", "the dun binary engines run (default: beside dund, else on PATH)")
	cmd.Flags().BoolVar(&checkOnly, "check", false, "prove these settings can run, then exit (the unit's ExecStartPre)")
	// --http was the flag's first name: still accepted, with a warning, so
	// an installed service keeps running. Since 2026-11-17 the flag only
	// seeds <home>/dund/web.json (web.go); `dun dund enable web` is the way
	// to turn it on. Kept 2026-12-17: a unit installed by an older dun on
	// a machine we cannot see may pass it, and a dund that refuses its unit's
	// flags does not start; it goes once `dund install` rewrites units on
	// upgrade.
	cmd.Flags().StringVar(&httpAddr, "web-experimental", "", "seed the HTTP listener (/peer, for peer dunds) at this address while <home>/dund/web.json does not exist; use `dund enable web` instead")
	cmd.Flags().StringVar(&httpAddr, "http", "", "")
	_ = cmd.Flags().MarkDeprecated("http", "use --web-experimental")
	// The flags of what was removed on 2026-12-12 (docs/decisions.md): an
	// installed unit may still pass them, and a new build's --check runs
	// with the unit's flags, so they are taken, said and ignored.
	for _, f := range removedServeFlags {
		if f == "oidc-allow" {
			cmd.Flags().StringArray(f, nil, "")
		} else {
			cmd.Flags().String(f, "", "")
		}
		_ = cmd.Flags().MarkHidden(f)
	}
	// The check a service's dund runs on a new build before it hands over
	// (serveCheck): that live dund owns the pidfile and the HTTP port.
	cmd.Flags().IntVar(&handoverFrom, "handover-from", 0, "with --check: the live dund (pid) this build replaces")
	_ = cmd.Flags().MarkHidden("handover-from")
	return cmd
}

// removedServeFlags served the web client, its sign-in and the Android
// releases, removed on 2026-12-12; serve still takes them, and ignores them.
// Kept 2026-12-17, as --http: they go once no installed unit can name them
// (v0.23.0, 2026-12-12, the last release that took them).
var removedServeFlags = []string{"web-root", "oidc-issuer", "oidc-client-id", "oidc-allow", "oidc-redirect", "releases"}

// engineSpawner starts engines on the engine link in <home>/dund/engines,
// so they outlive dund's restart (docs/engine-adoption.md): in a systemd
// scope of their own when systemd runs dund, which would otherwise end
// them with its cgroup. Version is bin's build, which an adopted engine of
// another build moves to at its next idle.
func engineSpawner(home, bin string) dund.ExecSpawner {
	sp := dund.ExecSpawner{Bin: bin, EnginesDir: filepath.Join(home, "dund", "engines"),
		Scope: runtime.GOOS == "linux" && os.Getenv("INVOCATION_ID") != ""}
	if self, err := os.Executable(); err == nil && sameFile(self, bin) {
		sp.Version = Version
	} else {
		sp.Version = ProbeVersion(bin)
	}
	return sp
}

func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// defaultDun is the binary engines run: this one when it is dun itself (run
// as `dun dund`), else the dun next to it, else the one on PATH.
func defaultDun() string {
	if exe, err := os.Executable(); err == nil {
		if filepath.Base(exe) == "dun" {
			return exe
		}
		p := filepath.Join(filepath.Dir(exe), "dun")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("dun"); err == nil {
		return p
	}
	return "dun"
}

func serve(ctx context.Context, l *loader, bin, httpAddr string) error {
	if err := os.MkdirAll(l.home, 0o700); err != nil {
		return err
	}
	if err := claimPidfile(l.pidfile(), l.bindSocket()); err != nil {
		return err
	}
	defer releasePidfile(l.pidfile())
	// A managed dun's folder is in use while this dund runs from it: the
	// updater keeps it (managedrun). A re-exec lets go (close-on-exec).
	if exe, err := os.Executable(); err == nil {
		defer managedrun.Hold(exe)()
	}

	svc, err := dund.New(filepath.Join(l.home, "dund"), engineSpawner(l.home, bin))
	if err != nil {
		return err
	}
	sock := l.bindSocket()
	if err := ctl.MkHomeSocketDir(sock); err != nil {
		return fmt.Errorf("socket dir: %w", err)
	}
	// Past the kernel's limit bind fails with "invalid argument", which
	// names nothing.
	if n := maxSocketPath(); len(sock) > n {
		return fmt.Errorf("socket path is %d bytes, over the %d a unix socket allows here: %s (use --socket)", len(sock), n, sock)
	}
	_ = os.Remove(sock) // a stale socket; the pidfile says no service owns it
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return fmt.Errorf("listen %s: %w", sock, err)
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		ln.Close()
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigc)
	errc := make(chan error, 2)
	self, _ := os.Executable() // now: after a rebuild it names the deleted file
	if underServiceManager() {
		rollbackGuard(l.home, self) // counts this start; rolls back at the Nth failure
	}
	srv := dund.NewServer(svc, dund.UnixPeer)
	serveArgs := slices.Clone(os.Args[1:]) // the service's flags, for the new build's check
	var upgrade func(exe, version string) error
	handover := false
	switch {
	case !underServiceManager():
		upgrade = func(exe, version string) error { return requestUpgrade(svc, exe, version) }
	default:
		// A service: the upgrade installs the new build where the unit
		// starts it, and exits for the manager to restart it (handover.go).
		if why := canHandOver(self); why != nil {
			srv.SetNoUpgrade(why.Error())
			break
		}
		handover = true
		upgrade = func(exe, version string) error {
			ver, err := handoverCandidate(self, exe, version)
			if err == nil {
				err = serveCheck(exe, serveArgs) // said now, not at the quiet point
			}
			if err != nil {
				return err
			}
			return svc.RequestUpgrade(exe, ver)
		}
		svc.SetUpgradeInstall(func(exe, version string) error {
			return installHandover(self, exe, version, serveArgs)
		})
	}
	srv.SetBuild(Version, self, upgrade)
	// Retrieval opens after the socket answers (below): with many indexes
	// its walk took long enough that clients gave up on a dund that was
	// only starting (Carl 2026-12-09). Rag commands wait for it.
	srv.RagOpening()
	// Peer dunds (docs/multi-host.md): /peer on the HTTP listener, the
	// links, and the redials of the peers this dund dialled.
	peers, err := dundpeer.Open(dundpeer.Config{Dir: filepath.Join(l.home, "dund"), Build: Version,
		Notify: func(text string) { srv.Notify("dund_peer", text) }})
	if err != nil {
		ln.Close()
		return err
	}
	defer peers.Close()
	srv.SetPeers(PeerOps(peers))
	// Providers and MCP servers shared between hosts (share.go).
	if share, err := openShare(l.home, peers); err != nil {
		fmt.Fprintf(os.Stderr, "dund: sharing: %v\n", err)
	} else {
		defer share.Close()
	}
	// The HTTP listener (web.go): web.json decides; the flag seeds it.
	webSt, seeded, err := effectiveWeb(l.home, httpAddr)
	if err != nil {
		ln.Close()
		return err
	}
	if n := ignoredWebKeys(l.home); n != "" {
		fmt.Fprintln(os.Stderr, "dund: web:", n)
	}
	web := newWebCtl(l.home, peers)
	if seeded {
		if err := saveWebState(l.home, webSt); err != nil {
			fmt.Fprintf(os.Stderr, "dund: web: %v\n", err)
		} else {
			fmt.Fprintf(os.Stderr, "dund: web: saved the flag's %s in %s; from now on it decides (dun dund enable|disable web)\n", httpAddr, webStatePath(l.home))
		}
	} else if httpAddr != "" {
		fmt.Fprintf(os.Stderr, "dund: web: %s decides; the flag's %s is not used (dun dund enable web --addr to change it)\n", webStatePath(l.home), httpAddr)
	}
	web.onListen = peers.SetListen // the listener's addresses are peer candidates
	web.start(webSt)
	srv.SetWeb(web.set)
	// The mcp socket (dund/mcpsock.go): MCP tools for a shell with no
	// session. One that does not open costs only itself.
	mcpSock, merr := svc.ServeMCP(MCPSocket(l.home), l.home)
	if merr != nil {
		fmt.Fprintf(os.Stderr, "dund: mcp socket: %v\n", merr)
	}
	go func() { errc <- srv.Serve(ln) }()
	// Disarmed once a stop begins: a stop closes the socket first.
	stopWatch := startWatchdog(l.pidfile(), sock)
	defer stopWatch()
	var follow func(exe, version string) error
	if !handover {
		// A managed dun follows managed.json's current (FollowManaged); a
		// service's unit names its binary, and is not moved this way.
		follow = upgrade
	}
	go watchSelf(ctx, svc, self, follow)
	// Config edits restart idle engines (dund/configwatch.go): one that
	// cannot be watched costs only that.
	if stopCfg, err := svc.WatchConfig(l.home); err != nil {
		fmt.Fprintf(os.Stderr, "dund: %v; an engine takes a config edit when it next starts\n", err)
	} else {
		defer stopCfg()
	}
	peers.Start()
	fmt.Fprintf(os.Stderr, "dund: serving %s (engines: %s)\n", sock, bin)
	var rag *ragd.Host
	stopRagAuto := func() {}
	ragOpened := make(chan struct{})
	go func() {
		defer close(ragOpened)
		h, err := openRag(l.home)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dund: rag: did not open: %v\n", err)
			srv.RagFailed(err)
			return
		}
		h.SetSourceGate(dund.SourceGate(svc, h))
		rag, stopRagAuto = h, dund.StartRagAuto(h)
		srv.SetRag(h)
		fmt.Fprintln(os.Stderr, "dund: rag: open")
	}()
	if underServiceManager() {
		rollbackClear(l.home, self) // a build that serves ends the refusal
	}
	reexec, detached := false, false
	select {
	case sig := <-sigc:
		// A planned stop (a service restart, a kill): sessions that are
		// working are interrupted, recorded, and resumed by the next start.
		fmt.Fprintf(os.Stderr, "dund: %v — stopping engines\n", sig)
		if perr := svc.PrepareStop(fmt.Sprintf("dund was stopped (%v)", sig)); perr != nil {
			// A signal is not refused: the engines stop without a record.
			fmt.Fprintf(os.Stderr, "dund: %v\n", perr)
		}
	case <-ctx.Done():
		fmt.Fprintln(os.Stderr, "dund: stopping engines")
	case err = <-errc:
	case exe := <-svc.UpgradeReady():
		// The upgrade's waiting is over (or was cut short and recorded):
		// restart into the new binary, engines too, so the two agree.
		// The engines on the link run on; the next dund adopts them
		// (docs/engine-adoption.md). Before the drain, so clients get
		// every event the engines' last words put in the logs.
		svc.Detach()
		detached = true
		if handover {
			// The new build is already at self: the manager starts it.
			fmt.Fprintf(os.Stderr, "dund: %s is the new build — exiting %d for the service manager to start it\n", self, handoverExit)
			err = errHandover
			srv.Drain(time.Second)
			break
		}
		fmt.Fprintf(os.Stderr, "dund: restarting into %s\n", exe)
		if exe != self {
			os.Args = withFlag(os.Args, "--dun", exe)
		}
		self, reexec = exe, true
		srv.Drain(time.Second) // clients read "restarting" before the socket goes
	}
	stopWatch()
	// Every path out: the listener stops, before a re-exec or a handover's
	// exit.
	web.stop()
	peers.Close() // its links are hijacked sockets, which the listener's stop leaves
	ln.Close()
	os.Remove(sock)
	if mcpSock != nil {
		mcpSock.Close()
	}
	// Before the re-exec too: a job cut off here goes back on the queue for
	// the next dund, rather than showing as an error.
	// An open under way finishes first, so it is closed too; one stuck
	// (a model endpoint that does not answer) does not hold the stop.
	select {
	case <-ragOpened:
		stopRagAuto()
		if rag != nil {
			rag.Close(ragd.DrainGrace)
		}
	case <-time.After(30 * time.Second):
		fmt.Fprintln(os.Stderr, "dund: rag: still opening after 30s; stopping without it")
	}
	if !detached {
		svc.Close() // a stop: every engine ends (PrepareStop recorded the work)
	}
	if reexec {
		keepPidLockForExec()
		return syscall.Exec(self, os.Args, os.Environ())
	}
	return err
}

// openRag starts retrieval (docs/rag.md): the indexes under
// <home>/dund/rag, with the model roles from <home>/config.json's facets,
// each said once.
func openRag(home string) (*ragd.Host, error) {
	capsDir := filepath.Join(home, "capabilities")
	roles := ragd.ResolveServed(context.Background(), dunconfig.LoadConfigFile(filepath.Join(home, "config.json")), capsDir)
	roles.CapsDir = capsDir
	for _, line := range roles.Said {
		fmt.Fprintln(os.Stderr, "dund: rag:", line)
	}
	return ragd.Open(filepath.Join(home, "dund", "rag"), roles, nil)
}

// Version is the build this dund runs, set by the binary that embeds it.
var Version = "dev"

// underServiceManager reports whether systemd or launchd started this
// process: then an upgrade puts the new build where the unit starts it and
// exits for the manager to restart it (handover.go), never a re-exec into a
// client's binary.
func underServiceManager() bool {
	b, _ := os.ReadFile("/proc/self/cgroup")
	return serviceManaged(os.Getenv, os.Getpid(), string(b))
}

// serviceManaged is underServiceManager's rule. INVOCATION_ID and
// XPC_SERVICE_NAME are inherited, so by themselves they also name a dund
// that a service's process started: the gateway's `dun acp`, whose dund
// runs in a scope of its own (dundServeArgv, start.go) and is no unit's. Taken
// for a service, that dund refused to re-exec and its upgrade became a
// handover no manager would restart (2026-12-23, Carl's beta desk). So
// under systemd this process must be the unit's own: SYSTEMD_EXEC_PID
// (systemd 248+) is the pid systemd exec'd; without it, this process's
// cgroup is a service's and not dun-acp's. Under launchd the label is
// one of dun's and not dun-acp's.
func serviceManaged(getenv func(string) string, pid int, cgroup string) bool {
	if l := getenv("XPC_SERVICE_NAME"); strings.HasPrefix(l, "com.iodesystems.") && !strings.HasPrefix(l, "com.iodesystems.dun-acp") {
		return true
	}
	if getenv("INVOCATION_ID") == "" {
		return false
	}
	if p := getenv("SYSTEMD_EXEC_PID"); p != "" {
		return p == strconv.Itoa(pid)
	}
	if runtime.GOOS != "linux" {
		return true
	}
	unit := ServiceCgroupUnit(cgroup)
	return unit != "" && !strings.HasPrefix(unit, "dun-acp")
}

// ServiceCgroupUnit is the systemd service whose cgroup /proc/self/cgroup's
// text puts this process in (cgroup v2's "0::/…/x.service", or v1's
// name=systemd line), "" when it is in none: a scope, a slice, no
// systemd. A service's stop or restart ends everything in its cgroup.
func ServiceCgroupUnit(text string) string {
	for _, line := range strings.Split(text, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 || (parts[1] != "" && parts[1] != "name=systemd") {
			continue
		}
		if b := filepath.Base(strings.TrimSpace(parts[2])); strings.HasSuffix(b, ".service") {
			return b
		}
	}
	return ""
}

// requestUpgrade checks exe and makes the upgrade into it pending (see
// dund.Service.RequestUpgrade): it answers at once; the restart follows
// when nothing is busy, or on "now", or after the grace period.
func requestUpgrade(svc *dund.Service, exe, version string) error {
	if err := checkUpgradeExe(exe); err != nil {
		return err
	}
	if version == "" {
		version = ProbeVersion(exe)
	}
	return svc.RequestUpgrade(exe, version)
}

// checkUpgradeExe: an upgrade names an absolute, executable, regular file of
// this user.
func checkUpgradeExe(exe string) error {
	if !filepath.IsAbs(exe) {
		return fmt.Errorf("upgrade: %q is not an absolute path", exe)
	}
	st, err := os.Stat(exe)
	if err != nil {
		return fmt.Errorf("upgrade: %w", err)
	}
	if !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return fmt.Errorf("upgrade: %s is not an executable file", exe)
	}
	if !ownedByMe(st) {
		return fmt.Errorf("upgrade: %s is not owned by this user", exe)
	}
	return nil
}

// ProbeVersion asks a dun or dund binary which build it is (`--version`,
// whose last word is the version); "" when it does not say in time.
func ProbeVersion(exe string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--version")
	// A child: no self-rebuild, no launcher.
	cmd.Env = append(os.Environ(), "DUN_CHILD=1", "DUN_NO_AUTOBUILD=1")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return lastWord(string(out))
}

// lastWord is the first line's last word: "dun v1.2" and "dund version v1.2"
// both name v1.2.
func lastWord(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	f := strings.Fields(line)
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// withFlag sets --name's value in args (either spelling), adding it if absent.
func withFlag(args []string, name, value string) []string {
	out := append([]string(nil), args...)
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == name && i+1 < len(out):
			out[i+1] = value
			return out
		case strings.HasPrefix(out[i], name+"="):
			out[i] = name + "=" + value
			return out
		}
	}
	return append(out, name, value)
}

// selfCheck is how often dund looks at its own binary.
const selfCheck = 2 * time.Second

// watchSelf makes an upgrade pending each time this process's executable is
// replaced (a rebuild renames a new binary over it), until ctx ends. The
// upgrade restarts once nothing is busy (see dund.Service.RequestUpgrade);
// clients reconnect on their own, engines resume on first use. For a service
// exe is the unit's binary, so a new build put there (the launcher's rebuild,
// a copy) hands over the same way; `make install` writes ~/.local/bin/dun
// instead, and reaches the service through the next TUI of that build, which
// asks it to upgrade (tui.checkDundBuild, on every connect, including the one
// after a source build's self-rebuild; only when that TUI is the newer build,
// never a downgrade, and the restart waits for an idle dund).
func watchSelf(ctx context.Context, svc *dund.Service, exe string, follow func(exe, version string) error) {
	last, err := os.Stat(exe)
	if err != nil && follow == nil {
		return
	}
	t := time.NewTicker(selfCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if follow != nil {
			// Before the stat: a managed folder the updater removed is
			// gone, and this dund must still move to the current one.
			if ver, err := svc.FollowManaged(exe, follow); ver != "" {
				if err != nil {
					fmt.Fprintf(os.Stderr, "dund: the managed dun is now %s, and this dund cannot move to it: %v\n", ver, err)
				} else {
					fmt.Fprintf(os.Stderr, "dund: the managed dun is now %s — restarting into it once nothing is busy\n", ver)
				}
			}
		}
		if last == nil {
			continue
		}
		now, err := os.Stat(exe)
		if err != nil || os.SameFile(last, now) && now.ModTime().Equal(last.ModTime()) {
			continue
		}
		last = now
		ver := ProbeVersion(exe)
		fmt.Fprintf(os.Stderr, "dund: a new build (%s) is in place — restarting into it once nothing is busy\n", orNew(ver))
		if err := svc.RequestUpgrade(exe, ver); err != nil {
			fmt.Fprintf(os.Stderr, "dund: %v\n", err)
		}
	}
}

func orNew(v string) string {
	if v == "" {
		return "version unknown"
	}
	return v
}

// Running is the pid of the dund that owns home, and whether it is alive —
// which, with nothing answering its socket, means it is still stopping (or
// wedged: its watchdog ends it).
func Running(home string) (int, bool) { return pidAlive(filepath.Join(home, "dund.pid")) }

func tokenCmd(l *loader) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "named API tokens: create, list, revoke",
		Long: "Named bearer tokens, each revoked on its own. The mcp socket takes them\n" +
			"(docs/mcpx-protocol.md); dund keeps its own, \"mcp\", in <home>/dund/mcp.token.\n" +
			"A phone paired before 2026-12-12 shows here as paired-…; revoke it.",
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(tokenCreateCmd(l), tokenListCmd(l), tokenRevokeCmd(l))
	return cmd
}

func tokenCreateCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "create <name>",
		Short: "make a named API token; shown once",
		Long: "Prints a new bearer token called <name>, which acts as you on the mcp socket.\n" +
			"Only its hash is kept. A name in use is refused; revoke it first.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l.load()
			tok, err := dund.CreateAPIToken(filepath.Join(l.home, "dund"), args[0])
			if err != nil {
				return err
			}
			fmt.Println(tok)
			return nil
		},
	}
}

func tokenListCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "list named API tokens (name, created; never the secret)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l.load()
			toks, err := dund.ListAPITokens(filepath.Join(l.home, "dund"))
			if err != nil {
				return err
			}
			for _, t := range toks {
				fmt.Printf("%s\t%s\n", t.Name, t.Created.Format(time.RFC3339))
			}
			return nil
		},
	}
}

func tokenRevokeCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <name>",
		Short: "revoke a named API token; takes effect at once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l.load()
			return dund.RevokeAPIToken(filepath.Join(l.home, "dund"), args[0])
		},
	}
}

func sessionsCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "sessions",
		Short: "list your sessions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l.load()
			c, err := net.DialTimeout("unix", l.socket(), 2*time.Second)
			if err != nil {
				return fmt.Errorf("no service at %s (dund serve): %w", l.socket(), err)
			}
			defer c.Close()
			if err := json.NewEncoder(c).Encode(proto.NewCommand("ls", &proto.ListSessions{})); err != nil {
				return err
			}
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			dec := json.NewDecoder(c)
			for {
				var ev proto.Event
				if err := dec.Decode(&ev); err != nil {
					return err
				}
				if ev.Re != "ls" {
					continue
				}
				if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
					return errors.New(a.Error)
				}
				list, ok := ev.Payload.(*proto.SessionList)
				if !ok {
					continue
				}
				w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
				fmt.Fprintln(w, "ID\tRUNNING\tATTACHED\tEVENTS\tWORKSPACE")
				for _, s := range list.Items {
					fmt.Fprintf(w, "%s\t%v\t%d\t%d\t%s\n", s.ID, s.Running, s.Attached, s.LastSeq, s.Workspace)
				}
				return w.Flush()
			}
		},
	}
}
