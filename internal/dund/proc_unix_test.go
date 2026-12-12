//go:build unix

package dund

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// An engine whose child holds its stdout open (an MCP server, a job) used to
// keep a stop waiting for EOF forever: the dund kept its pidfile and the next
// one was refused as "already running". Killing the group closes it.
func TestKillReachesTheEnginesChildren(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "eng")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 600 &\necho started\nexec sleep 600\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	eng, err := ExecSpawner{Bin: bin}.Spawn(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The script says so once its child is started.
	started, eof := make(chan string, 1), make(chan struct{})
	go func() {
		r := bufio.NewReader(eng.Stdout())
		line, _ := r.ReadString('\n')
		started <- line
		_, _ = io.Copy(io.Discard, r)
		close(eof)
	}()
	if line := testwait.Recv(t, "the engine's child to start", 0, started); line != "started\n" {
		t.Fatalf("the engine said %q", line)
	}
	eng.Kill()
	select {
	case <-eof:
	case <-time.After(5 * time.Second):
		t.Fatal("stdout still open after Kill: a child outlived the engine")
	}
	_ = eng.Wait()
}
