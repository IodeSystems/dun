package dund

import (
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// dund lists its own commands in its hello reply, and runs them with
// dund_command: /sessions answers with the live table as text, /persist
// sets and says the session's setting. Words it does not take are
// answered with the usage; a command or a session it does not have is an
// error ack.
func TestDundCommands(t *testing.T) {
	svc, _, _ := newSvc(t)
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go NewServer(svc, func(net.Conn) (string, error) { return alice, nil }).Serve(ln)

	cl := dial(t, sock)
	cl.send("h", "", &proto.Hello{Version: "v2"})
	r := cl.until(typed("hello")).Payload.(*proto.HelloReply)
	var names []string
	for _, c := range r.Commands {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"sessions", "persist"}) {
		t.Fatalf("hello's commands: %q", names)
	}

	ws := t.TempDir()
	cl.send("c", "", &proto.Create{Workspace: ws})
	id := cl.until(ackOf("c")).Session

	run := func(cid, session, line string) string {
		t.Helper()
		cl.send(cid, session, &proto.DundCommand{Line: line})
		ev := cl.until(func(ev proto.Event) bool { return ev.Re == cid })
		switch p := ev.Payload.(type) {
		case *proto.DundReply:
			if ev.Session != session {
				t.Errorf("%s: reply for session %q", line, ev.Session)
			}
			return p.Text
		case *proto.Ack:
			return "error: " + p.Error
		}
		t.Fatalf("%s: answered with %s", line, ev.Type)
		return ""
	}

	got := run("s", id, "sessions")
	if !strings.HasPrefix(got, "session ") || !strings.Contains(got, id+"•") || !strings.Contains(got, "last event") {
		t.Errorf("/sessions:\n%s", got)
	}
	if got := run("p1", id, "persist"); !strings.HasPrefix(got, "persist: on — this session and its sub-agents keep running") {
		t.Errorf("/persist: %q", got)
	}
	if ses, err := svc.Get(alice, id); err != nil || !ses.persists() {
		t.Errorf("/persist did not set it (%v)", err)
	}
	if got := run("p2", id, "persist"); !strings.HasPrefix(got, "persist: on — this session keeps running") {
		t.Errorf("/persist again (the status): %q", got)
	}
	if got := run("p3", id, "Persist OFF"); !strings.HasPrefix(got, "persist: off — with no client following it, this session's engine stops after 30m idle (") {
		t.Errorf("/persist off: %q", got)
	}
	if got := run("p4", id, "persist status"); !strings.HasPrefix(got, "persist: off") || !strings.Contains(got, "/persist to keep it running") {
		t.Errorf("/persist status: %q", got)
	}
	if got := run("p5", id, "persist maybe"); got != "usage: /persist [on|off|status]" {
		t.Errorf("/persist maybe: %q", got)
	}
	if got := run("x", id, "who"); !strings.HasPrefix(got, "error: dund has no command /who") {
		t.Errorf("/who: %q", got)
	}
	if got := run("n", "nope", "persist"); !strings.HasPrefix(got, "error: ") {
		t.Errorf("/persist in no session: %q", got)
	}
}
