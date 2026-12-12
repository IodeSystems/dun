package dundcli

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// HelloWait bounds a client's wait for dund's hello reply. A dund that
// accepts and does not answer (2026-12-11: hours of it) is said in that
// time, not waited on for the minutes a create may take: dund's own
// watchdog (dund/watchdog.go) ends such a dund within a minute.
const HelloWait = 15 * time.Second

// IsTimeout: err is a read deadline that passed.
func IsTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// NotAnswering is what a client says when dund's socket took the
// connection and no hello reply came: where, since when, whether its
// process lives, and what to run.
func NotAnswering(home string, since time.Time) error {
	msg := fmt.Sprintf("dund isn't answering at %s (since %s)", Socket(home), since.Format("15:04:05"))
	if p := Process(home); p.PID > 0 {
		msg += "; " + p.String()
		if p.Alive {
			msg += " — its watchdog restarts it within a minute of the hang"
		}
	}
	return errors.New(msg + "; run `dun doctor`")
}

// DundProcess is what can be told of the dund a home's pidfile names, for
// a dund that does not answer.
type DundProcess struct {
	PID     int
	Alive   bool          // pidAlive: its lock is held, or it is a live dund of an older build
	Age     time.Duration // 0: unknown
	LogPath string        // dund.log, when it exists (a service under systemd logs to the journal)
	LogAt   time.Time     // its last write
	LogLast string        // its last line
}

// Process reads the pidfile, the process and dund.log.
func Process(home string) DundProcess {
	var p DundProcess
	p.PID, p.Alive = pidAlive(filepath.Join(home, "dund.pid"))
	if p.Alive {
		p.Age = procAge(p.PID)
	}
	logf := filepath.Join(home, "dund.log")
	if st, err := os.Stat(logf); err == nil {
		p.LogPath, p.LogAt, p.LogLast = logf, st.ModTime(), lastLine(logf)
	}
	return p
}

func (p DundProcess) String() string {
	var b strings.Builder
	switch {
	case p.PID == 0:
		b.WriteString("no pidfile")
	case p.Alive:
		fmt.Fprintf(&b, "its process (pid %d) exists", p.PID)
		if p.Age > 0 {
			fmt.Fprintf(&b, ", up %s", p.Age.Round(time.Second))
		}
	default:
		fmt.Fprintf(&b, "its pidfile names pid %d, which is gone (or no dund)", p.PID)
	}
	if p.LogPath != "" {
		fmt.Fprintf(&b, "; %s last written %s (%s ago)", p.LogPath, p.LogAt.Format("2006-01-02 15:04:05"),
			time.Since(p.LogAt).Round(time.Second))
	}
	return b.String()
}

// procAge is how long pid has run (ps's etime: [[dd-]hh:]mm:ss), 0 when
// it cannot be read.
func procAge(pid int) time.Duration {
	out, err := exec.Command("ps", "-o", "etime=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	return parseEtime(strings.TrimSpace(string(out)))
}

func parseEtime(s string) time.Duration {
	var days int
	if d, rest, ok := strings.Cut(s, "-"); ok {
		n, err := strconv.Atoi(d)
		if err != nil {
			return 0
		}
		days, s = n, rest
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	var secs int
	for _, f := range parts {
		n, err := strconv.Atoi(f)
		if err != nil {
			return 0
		}
		secs = secs*60 + n
	}
	return time.Duration(days)*24*time.Hour + time.Duration(secs)*time.Second
}

// lastLine is a file's last non-empty line (from its last 8 KiB).
func lastLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	off := max(st.Size()-8<<10, 0)
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return ""
	}
	b, _ := io.ReadAll(f)
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
