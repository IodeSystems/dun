//go:build unix

package dundcli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/proto"
)

// Each process's build against the installed one: the ones that differ are
// stale, each with its fix; unknown builds are not.
func TestVersionReportFormat(t *testing.T) {
	hello := &proto.HelloReply{Version: "v1", Upgradable: true,
		Upgrade: &proto.UpgradeStatus{State: "pending", Version: "v2"}}
	list := []proto.SessionSummary{
		{ID: "s-old", Workspace: "/w/a", Running: true, Engine: "v1", Clients: []proto.ClientState{
			{Kind: proto.ClientACP, Name: "IntelliJ IDEA 2026.3", Version: "v1"},
			{Kind: proto.ClientTUI, Version: "v2"},
			{Kind: proto.ClientHeadless},
		}},
		{ID: "s-new", Workspace: "/w/b", Running: true, Engine: "v2"},
		{ID: "s-unknown", Workspace: "/w/c", Running: true},
		{ID: "s-stopped", Workspace: "/w/d"},
	}
	r := buildReport("v2", "/home/u/bin/dun", hello, 42, list)
	if !r.Dund.Stale || !strings.Contains(r.Dund.Fix, "/upgrade now") || !strings.Contains(r.Dund.Note, "pending") {
		t.Fatalf("dund: %+v", r.Dund)
	}
	if len(r.Sessions) != 3 {
		t.Fatalf("sessions (the stopped one with no client is left out): %+v", r.Sessions)
	}
	old := r.Sessions[0]
	if !old.Engine.Stale || !strings.Contains(old.Engine.Fix, "new session") {
		t.Fatalf("old engine: %+v", old.Engine)
	}
	if len(old.Clients) != 2 || !old.Clients[0].Stale || old.Clients[0].Fix != "restart the agent in the editor" || old.Clients[1].Stale {
		t.Fatalf("clients (headless left out): %+v", old.Clients)
	}
	if r.Sessions[1].Engine.Stale || r.Sessions[2].Engine.Stale {
		t.Fatalf("current or unknown engine marked stale: %+v", r.Sessions[1:])
	}

	var b bytes.Buffer
	if err := formatReport(&b, r); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	t.Log("\n" + out)
	for _, want := range []string{
		"installed  v2",
		"dund       v1       pid 42; upgrade to v2 pending",
		"STALE: `/upgrade now` in any session",
		"session s-old",
		"  acp      v1       IntelliJ IDEA 2026.3; STALE: restart the agent in the editor",
		"  tui      v2",
		"  engine   unknown",
		"3 not on the installed build (v2)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}

	// Every process current; a dund that cannot upgrade itself.
	r = buildReport("v2", "", &proto.HelloReply{Version: "v2"}, 0, nil)
	b.Reset()
	_ = formatReport(&b, r)
	if !strings.Contains(b.String(), "every process runs the installed build") || !strings.Contains(b.String(), "no live session") {
		t.Fatalf("current:\n%s", b.String())
	}
	r = buildReport("v2", "", &proto.HelloReply{Version: "v1", NoUpgrade: "read-only"}, 0, nil)
	if !strings.Contains(r.Dund.Fix, "dun dund service restart") {
		t.Fatalf("service fix: %+v", r.Dund)
	}

	// No dund: said, and nothing else.
	r = buildReport("v2", "", nil, 0, nil)
	r.Down = dundDown("/x.sock", 0, nil)
	b.Reset()
	_ = formatReport(&b, r)
	if !strings.Contains(b.String(), "dund is not running") {
		t.Fatalf("down:\n%s", b.String())
	}
}

// askBuilds gets dund's build from its hello and each client's from the
// session list: a bridge's hello build shows beside its client_state, an
// engine's from its ready.
func TestAskBuilds(t *testing.T) {
	home := t.TempDir()
	// An engine of an older build: it names its session, says ready, and
	// runs until dund says stop.
	eng := filepath.Join(t.TempDir(), "engine")
	line := func(p any) string {
		b, err := json.Marshal(proto.NewEvent(p))
		if err != nil {
			t.Fatal(err)
		}
		return "echo '" + string(b) + "'\n"
	}
	script := "#!/bin/sh\n" + line(&proto.Session{ID: "s1"}) + line(&proto.Ready{Version: "v-engine"}) +
		"while read -r l; do case \"$l\" in *\\\"stop\\\"*) exit 0;; esac; done\n"
	if err := os.WriteFile(eng, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	svc, err := dund.New(filepath.Join(home, "dund"), dund.ExecSpawner{Bin: eng})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	srv := dund.NewServer(svc, func(net.Conn) (string, error) { return "unix:1", nil })
	srv.SetBuild("v-dund", "/bin/true", nil)
	l := &loader{home: home}
	ln, err := net.Listen("unix", l.socket())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go srv.Serve(ln)

	// A bridge of an older build: hello, a session, its client_state.
	nc, err := net.Dial("unix", l.socket())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	enc := json.NewEncoder(nc)
	sc := bufio.NewScanner(nc)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	_ = nc.SetReadDeadline(time.Now().Add(20 * time.Second))
	until := func(cid string) proto.Event {
		t.Helper()
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Re == cid {
				return ev
			}
		}
		t.Fatalf("no answer to %s: %v", cid, sc.Err())
		return proto.Event{}
	}
	_ = enc.Encode(proto.NewCommand("h", &proto.Hello{Version: "v-bridge"}))
	until("h")
	_ = enc.Encode(proto.NewCommand("c", &proto.Create{Workspace: t.TempDir()}))
	cev := until("c")
	if a, ok := cev.Payload.(*proto.Ack); !ok || a.Error != "" {
		t.Fatalf("create: %+v", cev.Payload)
	}
	id := cev.Session
	_ = enc.Encode(inSession("s", id, &proto.Subscribe{}))
	until("s")
	_ = enc.Encode(inSession("cs", id, &proto.ClientState{Kind: proto.ClientACP}))
	until("cs")

	// The engine's ready, which carries its build, is read apart from the
	// create's ack: the list may come before it (test-pinned, 2026-12-10).
	var hello *proto.HelloReply
	var list []proto.SessionSummary
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		hello, list, err = askBuilds(l.socket())
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Engine != "" || time.Now().After(deadline) {
			break
		}
	}
	if hello.Version != "v-dund" {
		t.Fatalf("dund's build: %q", hello.Version)
	}
	r := buildReport("v-dund", "", hello, 0, list)
	if r.Dund.Stale || len(r.Sessions) != 1 || len(r.Sessions[0].Clients) != 1 {
		t.Fatalf("report: %+v (list %+v)", r, list)
	}
	if c := r.Sessions[0].Clients[0]; c.Build != "v-bridge" || !c.Stale {
		t.Fatalf("bridge: %+v", c)
	}
	if e := r.Sessions[0].Engine; e == nil || e.Build != "v-engine" || !e.Stale {
		t.Fatalf("engine: %+v", e)
	}

	// Nothing on the socket: askBuilds fails, and the report says dund is down.
	if _, _, err := askBuilds(filepath.Join(t.TempDir(), "none.sock")); err == nil {
		t.Fatal("no dund, no error")
	}
}

// inSession is a command addressed to session id.
func inSession(cid, id string, payload any) proto.Command {
	c := proto.NewCommand(cid, payload)
	c.Session = id
	return c
}
