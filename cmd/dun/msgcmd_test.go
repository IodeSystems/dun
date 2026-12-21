package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// One line is FROM>MESSAGE; several are fenced by a hash no line equals.
func TestMsgLine(t *testing.T) {
	if got := msgLine("a", "hi"); got != "a>hi\n" {
		t.Errorf("one line: %q", got)
	}
	got := msgLine("b", "x\ny")
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "b><") || lines[1] != "x" || lines[2] != "y" ||
		lines[3] != "</"+strings.TrimSuffix(strings.TrimPrefix(lines[0], "b><"), ">")+">" {
		t.Errorf("several lines: %q", got)
	}
}

type msgBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (m *msgBuf) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.b.Write(p)
}

func (m *msgBuf) String() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.b.String()
}

func waitFor(t *testing.T, b *msgBuf, s string) {
	t.Helper()
	if !testwait.Within(10*time.Second, func() bool { return strings.Contains(b.String(), s) }) {
		t.Fatalf("no %q in %q", s, b.String())
	}
}

// msgDund is a dund on a dir and a socket whose stop is a restart's: its
// connections close, its state stays.
type msgDund struct {
	svc   *dund.Service
	ln    net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func startMsgDund(t *testing.T, dir, sock string) *msgDund {
	t.Helper()
	svc, err := dund.New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	d := &msgDund{svc: svc, ln: ln}
	go dund.NewServer(svc, func(c net.Conn) (string, error) {
		d.mu.Lock()
		d.conns = append(d.conns, c)
		d.mu.Unlock()
		return "alice", nil
	}).Serve(ln)
	t.Cleanup(d.stop)
	return d
}

func (d *msgDund) stop() {
	d.ln.Close()
	d.svc.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.conns {
		c.Close()
	}
	d.conns = nil
}

// A listener whose dund restarts listens again with its token: what was
// printed before is not printed again, what is sent while it is away and
// after arrives once, and the token is printed once.
func TestMsgListen_ReconnectsAcrossARestart(t *testing.T) {
	// Not t.TempDir: a stop keeps the mailbox's file for the next dund,
	// and a handler a stop closed may still save it as the dir is
	// removed, so the removal waits until the dir stays gone.
	// Registered first, it runs after the dund stops below.
	dir, err := os.MkdirTemp("", "msglisten-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !testwait.Within(10*time.Second, func() bool { return os.RemoveAll(dir) == nil }) {
			t.Errorf("could not remove %s", dir)
		}
	})
	sock := filepath.Join(t.TempDir(), "d.sock")
	d := startMsgDund(t, dir, sock)
	dial := func() (net.Conn, error) { return net.Dial("unix", sock) }
	var out, log msgBuf
	l := &msgListener{name: "claude", out: &out, log: &log, dial: dial, redial: dial,
		redialFor: 20 * time.Second, pause: 20 * time.Millisecond,
		quit: make(chan struct{}), done: make(chan struct{})}
	go func() { _ = l.run() }()
	// Registered after the first dund, before the second: the dund
	// stops first, then the listener gives up, and only then the dir
	// is removed.
	t.Cleanup(func() {
		close(l.quit)
		<-l.done
	})
	waitFor(t, &out, "token=")
	if _, err := d.svc.MsgSend("alice", proto.MsgSend{To: "claude", Text: "before"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &out, "cli>before\n")

	d.stop()
	waitFor(t, &log, "went away")
	d = startMsgDund(t, dir, sock)
	if _, err := d.svc.MsgSend("alice", proto.MsgSend{To: "claude", Text: "while away"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &log, "listening again\n")
	if _, err := d.svc.MsgSend("alice", proto.MsgSend{To: "claude", Text: "after"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &out, "cli>after\n")
	got := out.String()
	for _, s := range []string{"token=", "cli>before\n", "cli>while away\n", "cli>after\n"} {
		if n := strings.Count(got, s); n != 1 {
			t.Errorf("%q printed %d times:\n%s", s, n, got)
		}
	}
	if strings.Contains(log.String(), "new token") {
		t.Errorf("the name was not kept: %s", log.String())
	}
}
