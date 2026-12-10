package dund

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/internal/procps"
	"github.com/iodesystems/dun/internal/pssample"

	"github.com/iodesystems/dun/proto"
)

// dund lists its own commands in its hello reply, and runs them with
// dund_command: /sessions answers with the live table as text, /persist
// sets and says the session's setting. Words it does not take are
// answered with the usage; a command or a session it does not have is an
// error ack.
func TestDundCommands(t *testing.T) {
	r := newCmdRig(t, nil)
	cl, svc := r.cl, r.svc
	cl.send("h", "", &proto.Hello{Version: "v2"})
	hr := cl.until(typed("hello")).Payload.(*proto.HelloReply)
	var names []string
	for _, c := range hr.Commands {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"sessions", "persist", "who", "ps", "dund", "reconnect", "upgrade", "new", "resume"}) {
		t.Fatalf("hello's commands: %q", names)
	}

	id := r.create(t.TempDir())
	run := r.run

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
	if got := run("x", id, "nope"); !strings.HasPrefix(got, "error: dund has no command /nope") {
		t.Errorf("/nope: %q", got)
	}
	if got := run("n", "nope", "persist"); !strings.HasPrefix(got, "error: ") {
		t.Errorf("/persist in no session: %q", got)
	}
}

// cmdRig is a dund served on a socket, and a client of it that runs dund's
// commands. setup, when not nil, sets the server up before it serves.
type cmdRig struct {
	t   *testing.T
	svc *Service
	sp  *fakeSpawner
	cl  *client
	n   int
}

func newCmdRig(t *testing.T, setup func(*Server)) *cmdRig {
	t.Helper()
	svc, sp, _ := newSvc(t)
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv := NewServer(svc, func(net.Conn) (string, error) { return alice, nil })
	if setup != nil {
		setup(srv)
	}
	go srv.Serve(ln)
	return &cmdRig{t: t, svc: svc, sp: sp, cl: dial(t, sock)}
}

// create makes a session in ws and returns its id.
func (r *cmdRig) create(ws string) string {
	r.t.Helper()
	r.n++
	cid := fmt.Sprintf("c%d", r.n)
	r.cl.send(cid, "", &proto.Create{Workspace: ws})
	return r.cl.until(ackOf(cid)).Session
}

// run runs line in session: dund's reply's text, or "error: " and the
// ack's error.
func (r *cmdRig) run(cid, session, line string) string {
	r.t.Helper()
	r.cl.send(cid, session, &proto.DundCommand{Line: line})
	ev := r.cl.until(func(ev proto.Event) bool { return ev.Re == cid })
	switch p := ev.Payload.(type) {
	case *proto.DundReply:
		if ev.Session != session {
			r.t.Errorf("%s: reply for session %q", line, ev.Session)
		}
		return p.Text
	case *proto.Ack:
		return "error: " + p.Error
	}
	r.t.Fatalf("%s: answered with %s", line, ev.Type)
	return ""
}

// /who: this session by dund's name, marked, its sub-agents under it as
// the engine last said them, then the other live sessions and the
// listeners, under a line with who this is and the counts.
func TestDundCommand_Who(t *testing.T) {
	r := newCmdRig(t, nil)
	root := t.TempDir()
	mk := func(name string) string {
		ws := filepath.Join(root, name)
		if err := os.Mkdir(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		return ws
	}
	id := r.create(mk("anvil"))
	other := r.create(mk("basalt"))
	if _, _, _, err := r.svc.Listen(alice, proto.MsgListen{Name: "ci-bot"}); err != nil {
		t.Fatal(err)
	}
	ses, err := r.svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	ses.track(proto.NewEvent(&proto.Agents{Agents: []proto.AgentInfo{
		{ID: 1, State: "running", Status: "reading the tests", Prompt: "check the tests", Tokens: 1200, Seconds: 62},
		{ID: 2, State: "idle", Prompt: "write the docs\nand more", Tokens: 300, Seconds: 40}}}))

	// dund's names (dun_list's): the folder, and more where two could clash.
	name := map[string]string{}
	for _, p := range r.svc.Peers(alice, "") {
		name[p.ID] = p.Name
	}
	anvil, basalt := name[id], name[other]
	if !strings.HasPrefix(anvil, "anvil") || !strings.HasPrefix(basalt, "basalt") {
		t.Fatalf("names: %q", name)
	}

	got := r.run("w", id, "who")
	lines := strings.Split(got, "\n")
	if len(lines) != 7 {
		t.Fatalf("/who: %d lines:\n%s", len(lines), got)
	}
	if lines[0] != "you are "+anvil+" · 2 sub-agents (2 live) · 1 other sessions · 1 listeners" || lines[1] != "" {
		t.Errorf("/who's head: %q", lines[0])
	}
	if !strings.HasPrefix(lines[2], anvil+"  (you)  idle") {
		t.Errorf("this session: %q", lines[2])
	}
	if !strings.HasPrefix(lines[3], "  ├─ #1 running 1m0") || !strings.HasSuffix(lines[3], "1.2kt  reading the tests") {
		t.Errorf("agent #1: %q", lines[3])
	}
	if lines[4] != "  └─ #2 idle 40s 300t  write the docs and more" {
		t.Errorf("agent #2: %q", lines[4])
	}
	if !strings.HasPrefix(lines[5], basalt+"  idle") {
		t.Errorf("the other session: %q", lines[5])
	}
	if lines[6] != "ci-bot  listener (dun msg)" {
		t.Errorf("the listener: %q", lines[6])
	}
	// From the other session, it is that one.
	if got := r.run("w2", other, "who"); !strings.HasPrefix(got, "you are "+basalt+" · 0 sub-agents (0 live)") || !strings.Contains(got, "\n"+anvil+"  idle") {
		t.Errorf("/who from basalt:\n%s", got)
	}
}

// /ps: the reading as dun ps's table and footer, dund's own sessions
// (Procs) given to the reading.
func TestDundCommand_PS(t *testing.T) {
	r := newCmdRig(t, nil)
	id := r.create(t.TempDir())
	var listed []string
	old := psRead
	psRead = func(fetch pssample.Fetch, _ procps.Snapshot, _ *pssample.Cache) (pssample.View, procps.Snapshot, error) {
		list, err := fetch()
		if err != nil {
			return pssample.View{}, procps.Snapshot{}, err
		}
		for _, s := range list.Sessions {
			listed = append(listed, s.ID)
		}
		rows := []procps.Row{{PID: 4242, Group: id, Session: id + " ws", Job: "engine", Argv: "dun --resume " + id,
			CPU: 12.5, RSS: 64 << 20, ReadBps: 0, WritBps: 1024, AgeSec: 60}}
		return pssample.View{At: time.Date(2026, 12, 9, 15, 4, 5, 0, time.Local), Window: 1, Groups: procps.Groups(rows), Sessions: len(list.Sessions)},
			procps.Snapshot{}, nil
	}
	t.Cleanup(func() { psRead = old })
	got := r.run("p", id, "ps")
	if !slices.Equal(listed, []string{id}) {
		t.Errorf("the reading had dund's sessions %q", listed)
	}
	for _, want := range []string{"SESSION", "4242", "engine", "1 process, 1 session running; CPU% and IO over 1.0s; 15:04:05"} {
		if !strings.Contains(got, want) {
			t.Errorf("/ps has no %q:\n%s", want, got)
		}
	}
}

// /dund: the peer ops, as the CLI's: bare and peers list them, name and
// pair and unpair say what they did, connect answers with the code and
// the other dund's key while the pairing waits on; wrong words are the
// usage, a failed op its error, as text.
func TestDundCommand_Dund(t *testing.T) {
	var ops []proto.DundPeer
	connected := make(chan struct{})
	r := newCmdRig(t, func(srv *Server) {
		srv.SetPeers(func(p proto.DundPeer, reply func(proto.DundPeers)) error {
			ops = append(ops, p)
			st := proto.DundPeers{Name: "anvil", Fingerprint: "SHA256:aaaa",
				Peers: []proto.DundPeerInfo{{Name: "basalt", Fingerprint: "SHA256:bbbb", State: "connected", Addr: "10.0.0.2:7777", Dial: true}}}
			switch p.Op {
			case "pair":
				return fmt.Errorf("no pairing waits for code %s", p.Arg)
			case "name":
				st.Said = "this dund is now called " + p.Arg
			case "connect":
				st.Connect = &proto.DundPeerConnect{State: "waiting", Code: "K7Q-2MX", Name: "basalt", Fingerprint: "SHA256:bbbb",
					Expires: time.Now().Add(5 * time.Minute)}
				reply(st)
				<-connected // the pairing waits for its code past the answer
				st.Connect = &proto.DundPeerConnect{State: "linked", Name: "basalt", Fingerprint: "SHA256:bbbb"}
			}
			reply(st)
			return nil
		})
	})
	id := r.create(t.TempDir())
	for _, line := range []string{"dund", "dund peers"} {
		got := r.run("d", id, line)
		if !strings.HasPrefix(got, "this dund: anvil  key SHA256:aaaa\nreachable at: nowhere announced") || !strings.Contains(got, "\nPEER") || !strings.Contains(got, "basalt") || !strings.Contains(got, "connected") {
			t.Errorf("/%s:\n%s", line, got)
		}
	}
	if got := r.run("n", id, "dund name forge"); got != "this dund is now called forge" {
		t.Errorf("/dund name: %q", got)
	}
	if got := r.run("p", id, "dund pair XXX-YYY"); got != "/dund pair: no pairing waits for code XXX-YYY" {
		t.Errorf("/dund pair: %q", got)
	}
	for _, line := range []string{"dund pair", "dund frob"} {
		if got := r.run("u", id, line); got != "usage: /dund "+dundpeer.SlashUsage {
			t.Errorf("/%s: %q", line, got)
		}
	}
	got := r.run("c", id, "dund connect 10.0.0.2:7777")
	if !strings.Contains(got, "code: K7Q-2MX") || !strings.Contains(got, "key SHA256:bbbb") || !strings.Contains(got, "/dund pair K7Q-2MX") {
		t.Errorf("/dund connect:\n%s", got)
	}
	close(connected)
	if want := (proto.DundPeer{Op: "connect", Arg: "10.0.0.2:7777"}); ops[len(ops)-1] != want {
		t.Errorf("ops: %+v", ops)
	}

	// A dund without peer links says so.
	r2 := newCmdRig(t, nil)
	if got := r2.run("x", r2.create(t.TempDir()), "dund"); !strings.Contains(got, "no peer links") {
		t.Errorf("/dund with no peers: %q", got)
	}
}

// /reconnect restarts the session's engine on its flags and conversation;
// clients following it see the engine start again; the answer says what
// it did, and what it ended.
func TestDundCommand_Reconnect(t *testing.T) {
	r := newCmdRig(t, nil)
	r.cl.send("c", "", &proto.Create{Workspace: t.TempDir(), Args: []string{"--model", "m"}})
	id := r.cl.until(ackOf("c")).Session
	ses, err := r.svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	_, sub, _ := ses.log.Subscribe(ses.log.Last(), 1000)
	defer sub.Close()

	got := r.run("r", id, "reconnect")
	if got != "reconnect: restarted this session's engine on the same conversation" {
		t.Errorf("/reconnect: %q", got)
	}
	for _, want := range []string{"stopped", "started"} {
		if st := next(t, sub, "engine").Payload.(*proto.EngineState); st.State != want {
			t.Fatalf("after /reconnect: %+v, want %s", st, want)
		}
	}
	args := r.sp.spawnArgs()
	if len(args) != 2 || !slices.Equal(args[1], []string{"--model", "m", "--resume", id}) {
		t.Fatalf("spawns: %q", args)
	}

	// In a turn: it says it ended it.
	ses.track(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWorking}))
	if got := r.run("r2", id, "reconnect"); got != "reconnect: restarted this session's engine on the same conversation; it ended a turn running" {
		t.Errorf("/reconnect in a turn: %q", got)
	}
	if got := r.run("r3", "nope", "reconnect"); !strings.HasPrefix(got, "error: ") {
		t.Errorf("/reconnect in no session: %q", got)
	}
}
