package dundcli

import (
	"fmt"
	"io"
	"os"
	"runtime/pprof"
	"time"

	"github.com/iodesystems/dun/internal/dund"
)

// wedgedExit is dund's exit status when its watchdog finds it not
// answering: not 0, so systemd's Restart=on-failure and launchd's
// KeepAlive.SuccessfulExit=false start it again.
const wedgedExit = 70

// startWatchdog arms dund's liveness watchdog on its socket
// (dund/watchdog.go). DUND_WATCHDOG=off leaves it off (a debugger paused
// on a breakpoint is not a hang).
func startWatchdog(pidfile, sock string) (stop func()) {
	if os.Getenv("DUND_WATCHDOG") == "off" {
		return func() {}
	}
	w := &dund.Watchdog{
		Probe:  dund.SelfProbe(sock, dund.WatchLimit),
		Wedged: func(why string) { wedged(os.Stderr, pidfile, sock, why, os.Exit) },
	}
	return w.Start()
}

// wedged is the watchdog's way out: say why, every goroutine's stack (the
// log is where they are read afterwards: a person's SIGQUIT is no longer
// needed, and comes too late), let go of the socket and the pidfile so the
// next start is not refused, and exit for a restart. The engines on the
// link run on; the next dund adopts them (docs/engine-adoption.md). Nothing
// is stopped cleanly: a clean stop takes the locks that are wedged.
func wedged(out io.Writer, pidfile, sock, why string, exit func(int)) {
	fmt.Fprintf(out, "dund: watchdog: %s at %s — every goroutine's stack follows; exiting %d for a fresh dund (a service manager restarts it, else the next dun starts one); engines run on and are adopted\n",
		why, time.Now().Format(time.RFC3339), wedgedExit)
	_ = pprof.Lookup("goroutine").WriteTo(out, 2)
	fmt.Fprintf(out, "dund: watchdog: end of stacks; exiting %d\n", wedgedExit)
	if pidLock != nil && lockedIsPath(pidLock, pidfile) {
		// The socket at the path is this dund's while the pidfile is.
		_ = os.Remove(sock)
		releasePidfile(pidfile)
	}
	exit(wedgedExit)
}
