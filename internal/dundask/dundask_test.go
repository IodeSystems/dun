package dundask

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// fakeDund answers Hello with reply and acks Upgrade (refusing it with
// refuse, when set); it sends each Upgrade it gets on got.
func fakeDund(t *testing.T, reply proto.HelloReply, refuse string) (string, chan proto.Upgrade) {
	t.Helper()
	dir, err := os.MkdirTemp("", "dundask") // a short path: a unix socket's is bounded
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan proto.Upgrade, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		sc := bufio.NewScanner(c)
		enc := json.NewEncoder(c)
		for sc.Scan() {
			var cmd proto.Command
			if json.Unmarshal(sc.Bytes(), &cmd) != nil {
				return
			}
			var ev proto.Event
			switch p := cmd.Payload.(type) {
			case *proto.Hello:
				r := reply
				ev = proto.NewEvent(&r)
			case *proto.Upgrade:
				got <- *p
				ev = proto.NewEvent(&proto.Ack{Error: refuse})
			default:
				return
			}
			_ = enc.Encode(proto.NewEvent(&proto.Ack{})) // an event for someone else first
			ev.Re = cmd.CID
			_ = enc.Encode(ev)
		}
	}()
	return sock, got
}

func TestUpgrade(t *testing.T) {
	sock, got := fakeDund(t, proto.HelloReply{Version: "v0.19.0", Coordinated: true, Upgradable: true}, "")
	if !Upgrade(sock, "/home/c/.local/bin/dun", "v0.20.3", "dun-acp") {
		t.Fatal("not asked")
	}
	if u := <-got; u.Exe != "/home/c/.local/bin/dun" || u.Version != "v0.20.3" {
		t.Fatalf("asked %+v", u)
	}
	// A dund a service manager runs: not asked.
	sock, got = fakeDund(t, proto.HelloReply{Version: "v0.19.0", Coordinated: true}, "")
	if Upgrade(sock, "/x", "v1.0.0", "t") || len(got) != 0 {
		t.Fatal("asked a dund that cannot upgrade itself")
	}
	// A refusal is not a yes.
	sock, _ = fakeDund(t, proto.HelloReply{Coordinated: true, Upgradable: true}, "no")
	if Upgrade(sock, "/x", "v1.0.0", "t") {
		t.Fatal("a refused upgrade reported as taken")
	}
	// No dund.
	if Upgrade(filepath.Join(t.TempDir(), "none.sock"), "/x", "v1.0.0", "t") {
		t.Fatal("no dund, but asked")
	}
}
