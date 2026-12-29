package dundcli

import (
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// fakeDundEnv runs the test binary as a fake dund (TestMain): it notes its
// pid in <home>/starts, waits for its gate (a FIFO the test closes), then
// listens on Socket(home) until it is killed. It claims no pidfile.
const (
	fakeDundEnv  = "DUNDCLI_FAKE_DUND"
	fakeGateEnv  = "DUNDCLI_FAKE_GATE"
	fakeStartsTo = "starts"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeDundEnv) != "" {
		fakeDund()
		return
	}
	os.Exit(m.Run())
}

func fakeDund() {
	home := os.Getenv("DUN_HOME")
	f, err := os.OpenFile(filepath.Join(home, fakeStartsTo), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(2)
	}
	_, _ = f.WriteString(strconv.Itoa(os.Getpid()) + "\n")
	f.Close()
	if gate := os.Getenv(fakeGateEnv); gate != "" {
		g, err := os.Open(gate) // blocks until the test opens it for writing
		if err != nil {
			os.Exit(2)
		}
		_, _ = g.Read(make([]byte, 1)) // EOF: the test closed it
		g.Close()
	}
	sock := Socket(home)
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		os.Exit(3)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = c.Read(make([]byte, 1)); c.Close() }()
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	ln.Close()
}

// fakeHome points the starter at a fresh home whose dund is the fake, and
// kills every fake started in it when the test ends.
func fakeHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	t.Setenv(fakeDundEnv, "1")
	old := serveArgv
	serveArgv = func(exe string) []string { return []string{exe} }
	t.Cleanup(func() {
		serveArgv = old
		for _, pid := range fakePIDs(home) {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	})
	return home
}

func fakePIDs(home string) []int {
	b, _ := os.ReadFile(filepath.Join(home, fakeStartsTo))
	var out []int
	for _, l := range strings.Fields(string(b)) {
		if pid, err := strconv.Atoi(l); err == nil {
			out = append(out, pid)
		}
	}
	return out
}

// Two callers at once on a home with no dund: both connect, and dund is
// started once (the start lock).
func TestDialStartsDundOnceForRacingCallers(t *testing.T) {
	home := fakeHome(t)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			c, err := Dial("")
			if c != nil {
				c.Close()
			}
			errs <- err
		}()
	}
	for range 2 {
		if err := testwait.Recv(t, "a Dial's answer", 0, errs); err != nil {
			t.Fatalf("Dial: %v", err)
		}
	}
	if pids := fakePIDs(home); len(pids) != 1 {
		t.Fatalf("dund started %d times (pids %v), want once", len(pids), pids)
	}
}

// Dial waits for the started dund's socket, however long it takes to
// listen: held at its gate, Dial has not answered; released, it does.
func TestDialWaitsForReadiness(t *testing.T) {
	home := fakeHome(t)
	gate := filepath.Join(t.TempDir(), "gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeGateEnv, gate)
	done := make(chan error, 1)
	go func() {
		c, err := Dial("")
		if c != nil {
			c.Close()
		}
		done <- err
	}()
	testwait.Until(t, "the fake dund to start", 0, func() bool { return len(fakePIDs(home)) == 1 })
	select {
	case err := <-done:
		t.Fatalf("Dial answered (%v) before dund listened", err)
	default:
	}
	w, err := os.OpenFile(gate, os.O_WRONLY, 0) // blocks until the fake opens its end
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	if err := testwait.Recv(t, "Dial's answer", 0, done); err != nil {
		t.Fatalf("Dial: %v", err)
	}
}
