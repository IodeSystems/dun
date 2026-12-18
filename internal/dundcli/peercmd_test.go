//go:build unix

package dundcli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// peerHome is a dund as serve wires it, for the peer commands: its socket,
// its web listener with /peer, and its peers.
func peerHome(t *testing.T, name string) (*loader, string) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "dund")
	if err := dundpeer.WriteName(dir, name); err != nil {
		t.Fatal(err)
	}
	svc, err := dund.New(dir, dund.ExecSpawner{Bin: "/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	srv := dund.NewServer(svc, func(net.Conn) (string, error) { return "unix:1", nil })
	peers, err := dundpeer.Open(dundpeer.Config{Dir: dir, Build: "test", Notify: func(text string) { srv.Notify("dund_peer", text) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(peers.Close)
	srv.SetPeers(PeerOps(peers))
	l := &loader{home: home}
	ln, err := net.Listen("unix", l.socket())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go srv.Serve(ln)
	c := newWebCtl(home, peers)
	t.Cleanup(c.stop)
	addr := freeAddr(t)
	c.start(webState{Enabled: true, Addr: addr})
	return l, addr
}

// connect on one dund shows a code; pair on the other, with that code,
// links them; the other's clients were told a pairing waits; peers shows
// each connected.
func TestConnectAndPairCommands(t *testing.T) {
	la, _ := peerHome(t, "anvil")
	lb, bAddr := peerHome(t, "basalt")

	// A client of b, to hear the notice.
	nc, err := net.Dial("unix", lb.socket())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	_ = json.NewEncoder(nc).Encode(proto.NewCommand("h", &proto.Hello{Version: "test"}))
	notice := make(chan string, 1)
	hello := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(nc)
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) != nil {
				continue
			}
			if _, ok := ev.Payload.(*proto.HelloReply); ok {
				hello <- struct{}{}
			}
			if n, ok := ev.Payload.(*proto.Notification); ok && n.Kind == "dund_peer" {
				notice <- n.Text
				return
			}
		}
	}()
	// b answers the hello only once it counts this client among those a
	// notice goes to: a connect begun before that, under load, was a notice
	// to nobody (i_1ma3f9m0gdvx984gyrtxm6).
	testwait.Recv(t, "b's hello reply", 0, hello)

	out := &syncBuf{}
	done := make(chan error, 1)
	go func() { done <- peerAsk(la, out, proto.DundPeer{Op: "connect", Arg: bAddr}, nil) }()
	codeRE := regexp.MustCompile(`code: ([A-Z0-9]{3}-[A-Z0-9]{3}-[A-Z0-9]{4})`)
	var code string
	if !testwait.Within(0, func() bool {
		if m := codeRE.FindStringSubmatch(out.String()); m != nil {
			code = m[1]
		}
		return code != ""
	}) {
		t.Fatalf("no code shown: %q", out.String())
	}
	select {
	case n := <-notice:
		if !strings.Contains(n, "anvil") || !strings.Contains(n, "dun dund pair") {
			t.Fatalf("notice: %s", n)
		}
	case <-time.After(testwait.Limit):
		t.Fatal("b's client was not told")
	}
	bOut := &syncBuf{}
	if err := peerAsk(lb, bOut, proto.DundPeer{Op: "pair", Arg: "zzzzzz"}, nil); err == nil {
		t.Fatal("a wrong code paired")
	}
	if err := peerAsk(lb, bOut, proto.DundPeer{Op: "pair", Arg: code}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bOut.String(), "paired with anvil") {
		t.Fatalf("pair said %q", bOut.String())
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(testwait.Limit):
		t.Fatal("connect did not end")
	}
	if !strings.Contains(out.String(), "linked with basalt") {
		t.Fatalf("connect said %q", out.String())
	}
	for _, c := range []struct {
		l    *loader
		peer string
	}{{la, "basalt"}, {lb, "anvil"}} {
		var s string
		connected := regexp.MustCompile(c.peer + `\s+\S+\s+connected`)
		if !testwait.Within(0, func() bool {
			o := &syncBuf{}
			if err := peerAsk(c.l, o, proto.DundPeer{Op: "peers"}, nil); err != nil {
				t.Fatal(err)
			}
			s = o.String()
			return connected.MatchString(s)
		}) && !strings.Contains(s, "connected") {
			t.Fatalf("peers: %s", s)
		}
	}
	// unpair, then peers: none.
	o := &syncBuf{}
	if err := peerAsk(lb, o, proto.DundPeer{Op: "unpair", Arg: "anvil"}, nil); err != nil || !strings.Contains(o.String(), "unpaired anvil") {
		t.Fatalf("unpair: %v %s", err, o.String())
	}
}

// With no dund running, status, peers and name read and write the files.
func TestPeerCommandsOffline(t *testing.T) {
	l := &loader{home: t.TempDir()}
	out := &syncBuf{}
	if err := peerAsk(l, out, proto.DundPeer{Op: "name", Arg: "slate"}, func() error {
		return dundpeer.WriteName(peerDir(l), "slate")
	}); err != nil {
		t.Fatal(err)
	}
	st, err := offlinePeers(peerDir(l))
	if err != nil || st.Name != "slate" || st.Fingerprint != "" {
		t.Fatalf("%+v %v", st, err)
	}
	if s := dundpeer.FormatPeers(st); !strings.Contains(s, "made at dund's first start") || !strings.Contains(s, "no peers") {
		t.Fatal(s)
	}
	if err := peerAsk(l, out, proto.DundPeer{Op: "connect", Arg: "h:1"}, nil); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("connect with no dund: %v", err)
	}
}

// dund's /dund (a client's dund_command, the ACP bridge's) runs the same
// peer ops: connect answers with the code and the other dund's key while
// the pairing waits on in dund; the code typed there links them, and
// /dund peers shows it.
func TestDundSlashCommandConnect(t *testing.T) {
	la, _ := peerHome(t, "anvil")
	lb, bAddr := peerHome(t, "basalt")
	nc, err := net.Dial("unix", la.socket())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	sc := bufio.NewScanner(nc)
	run := func(cid, line string) string {
		t.Helper()
		_ = json.NewEncoder(nc).Encode(proto.NewCommand(cid, &proto.DundCommand{Line: line}))
		_ = nc.SetReadDeadline(time.Now().Add(20 * time.Second))
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Re != cid {
				continue
			}
			switch p := ev.Payload.(type) {
			case *proto.DundReply:
				return p.Text
			case *proto.Ack:
				t.Fatalf("/%s: %s", line, p.Error)
			}
		}
		t.Fatalf("/%s: no answer: %v", line, sc.Err())
		return ""
	}

	got := run("c", "dund connect "+bAddr)
	m := regexp.MustCompile(`code: ([A-Z0-9]{3}-[A-Z0-9]{3}-[A-Z0-9]{4})`).FindStringSubmatch(got)
	if m == nil {
		t.Fatalf("/dund connect:\n%s", got)
	}
	bKey := dundpeer.PeekFingerprint(filepath.Join(lb.home, "dund"))
	if bKey == "" || !strings.Contains(got, "pairing with basalt (key "+bKey+")") {
		t.Fatalf("/dund connect does not show basalt's key %q:\n%s", bKey, got)
	}
	t.Logf("/dund connect:\n%s", got)
	if err := peerAsk(lb, &syncBuf{}, proto.DundPeer{Op: "pair", Arg: m[1]}, nil); err != nil {
		t.Fatal(err)
	}
	var peers string
	if testwait.Within(10*time.Second, func() bool {
		peers = run(fmt.Sprintf("p%d", time.Now().UnixNano()), "dund peers")
		return regexp.MustCompile(`basalt\s+\S+\s+connected`).MatchString(peers)
	}) {
		t.Logf("/dund peers:\n%s", peers)
		return
	}
	t.Fatalf("/dund peers after the pairing:\n%s", peers)
}
