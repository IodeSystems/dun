package dund

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// serveHello listens on dir/<pid>.sock as an engine left by an earlier
// dund, and answers every dial with a hello naming hello's pid. The
// socket's peer is this process, whatever the hello says.
func serveHello(t *testing.T, dir string, pid, helloPid int) {
	t.Helper()
	sock := filepath.Join(dir, strconv.Itoa(pid)+".sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	info, _ := json.Marshal(proto.EngineInfo{Pid: pid, Sock: sock, Session: "s1"})
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(pid)+".json"), info, 0o600); err != nil {
		t.Fatal(err)
	}
	h, _ := json.Marshal(proto.LinkHello{Type: proto.LinkHelloType, Link: proto.LinkVersion, Proto: proto.Version, Pid: helloPid, Session: "s1"})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write(append(h, '\n'))
			t.Cleanup(func() { c.Close() })
		}
	}()
}

// A socket whose peer is not the pid its hello names (a tool of the same
// uid that bound a <pid>.sock of its own) is refused at adopt; one whose
// peer is that pid is adopted.
func TestAdoptRefusesAPeerNotTheHellosPid(t *testing.T) {
	dir, err := os.MkdirTemp("", "lp") // short: a socket path's limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	const forged = 999999 // not this process: the hello's word alone
	serveHello(t, dir, forged, forged)
	ok, failed := adoptEngines(dir)
	if len(ok) != 0 || len(failed) != 1 || !strings.Contains(failed[0].Why, "socket's peer is pid "+strconv.Itoa(os.Getpid())) {
		t.Fatalf("adopted %d, failed %+v", len(ok), failed)
	}

	dir2, err := os.MkdirTemp("", "lp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir2) })
	serveHello(t, dir2, os.Getpid(), os.Getpid())
	ok, failed = adoptEngines(dir2)
	if len(ok) != 1 || len(failed) != 0 {
		t.Fatalf("the true peer: adopted %d, failed %+v", len(ok), failed)
	}
	ok[0].conn.Close()
}
