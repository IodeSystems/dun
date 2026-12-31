package acpgw

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// fakeCDPEnv makes the test binary a browser on CDP's pipe (fd 3 in, fd 4
// out): it answers Browser.getVersion and anything else with {}, and after
// answering Browser.close it reads the FIFO the variable names, so it
// exits only once the test opens it: a browser slow to save its profile.
const fakeCDPEnv = "ACPGW_FAKE_CDP"

func fakeCDPMain(gate string) {
	in, out := os.NewFile(3, "cdp-in"), os.NewFile(4, "cdp-out")
	r := bufio.NewReader(in)
	for {
		b, err := r.ReadBytes(0)
		if err != nil {
			os.Exit(0)
		}
		var m struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(b[:len(b)-1], &m)
		res := map[string]any{}
		if m.Method == "Browser.getVersion" {
			res["product"] = "FakeChrome/1"
		}
		a, _ := json.Marshal(map[string]any{"id": m.ID, "result": res})
		_, _ = out.Write(append(a, 0))
		if m.Method == "Browser.close" {
			_, _ = os.ReadFile(gate) // blocks until the test opens it
			os.Exit(0)
		}
	}
}

// A browser that exits only well after Browser.close (its profile slow to
// save) is waited for: shutdown says it is still saving, does not kill it,
// and returns once it exited by itself. Before, shutdown killed it 8 s
// after Browser.close and a named browser lost its logins.
func TestBrowserShutdownWaitsForTheExit(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	gate := filepath.Join(dir, "gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "chrome")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+fakeCDPEnv+"='"+gate+"' exec '"+exe+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := launchBrowser(engine{Name: "fake", Bin: bin}, filepath.Join(dir, "profile"), true, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	saving, killed := make(chan struct{}, 1), make(chan struct{}, 1)
	logf := func(f string, a ...any) {
		t.Logf(f, a...)
		switch {
		case strings.Contains(f, "still saving"):
			saving <- struct{}{}
		case strings.Contains(f, "killed"):
			killed <- struct{}{}
		}
	}
	done := make(chan struct{})
	go func() { p.shutdown(logf); close(done) }()
	select {
	case <-saving:
	case <-killed:
		t.Fatal("shutdown killed the browser before it exited")
	case <-p.exited:
		t.Fatalf("the browser exited before its gate opened: %v", p.cmd.ProcessState)
	case <-testwait.After(t):
		t.Fatal("shutdown did not say the browser is still saving")
	}
	select {
	case <-p.exited:
		t.Fatalf("the browser is gone while it saves: %v", p.cmd.ProcessState)
	default:
	}
	f, err := os.OpenFile(gate, os.O_WRONLY, 0) // the save done: it exits
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	select {
	case <-done:
	case <-testwait.After(t):
		t.Fatal("shutdown did not return once the browser exited")
	}
	if st := p.cmd.ProcessState; st == nil || !st.Exited() || st.ExitCode() != 0 {
		t.Fatalf("the browser's end: %v, want its own exit 0", st)
	}
}
