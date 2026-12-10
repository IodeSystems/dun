package dund

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/internal/procps"
	"github.com/iodesystems/dun/internal/pssample"
	"github.com/iodesystems/dun/internal/sesslist"
	"github.com/iodesystems/dun/proto"
)

// dund's own slash commands (docs/acp.md "dund's commands"; proto/dundcmd.go).
// A few of the TUI's commands are about dund's state, not one engine's: the
// sessions it runs, whether a session persists. The engine's command list
// cannot carry them (its control "slash" runs in the engine), so a client
// that knows only that list (an ACP editor, the web app) could not reach
// them. dund lists these in its hello reply; a client offers them beside
// the engine's and sends one as proto.DundCommand, and the answer is text.
//
// A command is its spec and run, which gets the caller, the session it was
// typed in and the words after its name. run's text is the answer; an
// error is for a command that could not run at all (no such session).
// Wrong words are answered with the usage, as text: the person typed them.

type dundCommand struct {
	spec proto.CommandSpec
	run  func(c cmdCall, args []string) (string, error)
}

// cmdCall is where a command runs: the service, the server (its peers and
// retrieval), the caller and the session the command was typed in. out
// takes what a command answers besides its text.
type cmdCall struct {
	svc     *Service
	srv     *Server
	who     string
	session string
	out     *cmdOut
}

// cmdOut is what a command answers besides its text: open, the session
// the asking client is to open (proto.DundReply.Open: /new, /resume
// <id>), and after, what runs once the reply is queued to the client
// (/upgrade now: dund restarts after its answer is on its way).
type cmdOut struct {
	open  string
	after func()
}

// dundCommands is dund's command list. To add one, add its entry here;
// clients offer it with no change.
var dundCommands = []dundCommand{
	{proto.CommandSpec{Name: "sessions", Group: "session",
		Description: "the sessions dund runs, every workspace: clients, busy or idle, editor prompts waiting, last event; SPINNING where an editor waits on a turn dun does not run"},
		runSessions},
	{proto.CommandSpec{Name: "persist", Usage: "[on|off|status]", Group: "session",
		Description: "keep this session running when no client follows it, past dund's idle stop (bare: on, or the status if already on)",
		Choices: []proto.CommandChoice{{Value: "on", Description: "keep it running"}, {Value: "off", Description: "let it stop when nobody follows it"},
			{Value: "status", Description: "say which"}}},
		runPersist},
	{proto.CommandSpec{Name: "who", Group: "session",
		Description: "who is here: this session's name, its sub-agents under it, and every other live session and dun msg listener"},
		runWho},
	{proto.CommandSpec{Name: "ps", Group: "maintenance",
		Description: "every process dun runs, by session: CPU, memory, IO (read-only; kill and stop are in `dun ps --watch`)"},
		runPS},
	{proto.CommandSpec{Name: "dund", Usage: dundpeer.SlashUsage, Group: "maintenance",
		Description: "peer dunds on other hosts: the paired ones and their state; connect dials another dund's web listener and shows a pairing code, pair approves one here by its code, unpair forgets one at once, name renames this dund",
		Choices: []proto.CommandChoice{{Value: "peers", Description: "the paired dunds and their state"},
			{Value: "connect", Description: "connect <host:port>: pair with the dund whose web listener that is"},
			{Value: "pair", Description: "pair <code>: approve a waiting pairing by its code"},
			{Value: "unpair", Description: "unpair <name>: forget a peer, closing its link"},
			{Value: "name", Description: "name <name>: rename this dund"}}},
		runDund},
	{proto.CommandSpec{Name: "reconnect", Group: "session",
		Description: "restart this session's engine, keeping the session and its conversation (ends a turn under way)"},
		runReconnect},
	{proto.CommandSpec{Name: "upgrade", Usage: upgradeUsage, Group: "maintenance",
		Description: "dund's pending upgrade, this session's engine against dund's build, and each tool (poly-lsp-mcp, raglit) against the version this dun pins; now restarts dund into the pending upgrade (cut work resumes after), or moves this session's older engine to dund's build (--force: though busy); off|on: a release build's daily update check; --channel=release on a source build installs the newest release for dund, --channel=source says how to go back. Installing the tools is `dun tools --upgrade`'s (or the TUI's /upgrade now)",
		Choices: []proto.CommandChoice{{Value: "now", Description: "restart dund into the pending upgrade, or move this session's engine to dund's build"},
			{Value: "off", Description: "stop the daily release check"}, {Value: "on", Description: "check for a new release once a day"},
			{Value: "--channel=release", Description: "install the newest release for dund (a source build)"},
			{Value: "--channel=source", Description: "how to go back to a source build"}}},
		runUpgrade},
	{proto.CommandSpec{Name: "new", Group: "session",
		Description: "start a fresh session in this workspace; a client that can switch opens it, an editor is told its id (this session keeps running)"},
		runNew},
	{proto.CommandSpec{Name: "resume", Usage: "[id]", Group: "session",
		Description: "bare: this workspace's sessions, saved and running; with an id, open that one (adopted from its session file if dund does not run it): a client that can switch opens it, an editor is told how"},
		runResume},
}

// CommandSpecs is dund's command list as clients get it (HelloReply).
func CommandSpecs() []proto.CommandSpec {
	out := make([]proto.CommandSpec, len(dundCommands))
	for i, c := range dundCommands {
		out[i] = c.spec
	}
	return out
}

// RunCommand runs one of dund's commands, line without its slash, typed in
// session by principal: its reply, and what to run once the reply is
// queued to the client (nil for none).
func (s *Server) RunCommand(principal, session, line string) (proto.DundReply, func(), error) {
	f := strings.Fields(line)
	if len(f) == 0 {
		return proto.DundReply{}, nil, fmt.Errorf("no command")
	}
	name := strings.ToLower(f[0])
	for _, c := range dundCommands {
		if c.spec.Name == name {
			out := &cmdOut{}
			text, err := c.run(cmdCall{svc: s.svc, srv: s, who: principal, session: session, out: out}, f[1:])
			if err != nil {
				return proto.DundReply{}, nil, err
			}
			return proto.DundReply{Text: text, Open: out.open}, out.after, nil
		}
	}
	return proto.DundReply{}, nil, fmt.Errorf("dund has no command /%s", name)
}

// runSessions is /sessions: the TUI's /sessions screen as text
// (sesslist.LiveText), every workspace's live sessions the caller is a
// member of.
func runSessions(c cmdCall, _ []string) (string, error) {
	return sesslist.LiveText(c.svc.List(c.who), c.session, time.Now(), sesslist.LiveTail), nil
}

// runPersist is /persist [on|off|status], as the TUI's: bare is on, or the
// status when already on.
//
// What persist changes depends on how a client leaves. A TUI's /exit
// stops the engine at once unless the session persists (Leave). An ACP
// editor never leaves that way: closing it detaches, and the engine runs
// on until dund's idle stop (idleStop with nobody following and nothing
// under way). Persist keeps it past that stop, for either.
func runPersist(c cmdCall, args []string) (string, error) {
	mode := ""
	if len(args) > 0 {
		mode = strings.ToLower(args[0])
	}
	switch mode {
	case "", "on", "off", "status":
	default:
		return "usage: /persist [on|off|status]", nil
	}
	on, changed, err := c.svc.SetPersist(c.who, c.session, mode)
	if err != nil {
		return "", err
	}
	return persistText(on, changed), nil
}

// persistText says a session's persist setting, for any client.
func persistText(on, changed bool) string {
	stop := sesslist.Dur(idleStop)
	switch {
	case on && changed:
		return "persist: on — this session and its sub-agents keep running when no client follows it (past dund's " + stop + " idle stop, and a TUI's /exit) · /persist off to undo"
	case on:
		return "persist: on — this session keeps running when no client follows it · /persist off to let it stop"
	case changed:
		return "persist: off — with no client following it, this session's engine stops after " + stop + " idle (a TUI's /exit stops it at once); the conversation is kept"
	}
	return "persist: off — with no client following it, this session's engine stops after " + stop + " idle · /persist to keep it running"
}

// runWho is /who: the TUI's /who list as text (sesslist.WhoText). This
// session by dund's name for it (dun_list's, the name dun_msg takes), its
// sub-agents as its engine last said them, then the caller's other live
// sessions and `dun msg` listeners (dund's Peers and Listeners, what `dun
// msg --who` lists).
func runWho(c cmdCall, _ []string) (string, error) {
	ses, err := c.svc.Get(c.who, c.session)
	if err != nil {
		return "", err
	}
	ses.actMu.Lock()
	agents, at := slices.Clone(ses.agentList), ses.agentsAt
	ses.actMu.Unlock()
	name := c.session
	var self *proto.PeerSession
	var others []proto.PeerSession
	for _, p := range c.svc.Peers(c.who, c.session) {
		if p.ID == c.session {
			p := p
			self, name = &p, p.Name
			continue
		}
		others = append(others, p)
	}
	return sesslist.WhoText(name, self, agents, at, others, c.svc.Listeners(c.who), time.Now()), nil
}

// psRead takes /ps's reading: a variable for the tests.
var psRead = pssample.Read

// runPS is /ps: `dun ps`'s table as text, one reading (CPU and IO over
// pssample.Window: the answer waits that long). dund reads the process
// table itself, as the CLI does (internal/pssample), with its own Procs
// and retrieval's state for the sessions. Read-only: kill and stop are
// `dun ps --watch`'s.
func runPS(c cmdCall, _ []string) (string, error) {
	fetch := func() (*proto.ProcsList, error) {
		list := c.svc.Procs(c.who)
		if h := c.srv.ragNow(); h != nil {
			list.Rag = h.Status()
		}
		return list, nil
	}
	v, _, err := psRead(fetch, procps.Snapshot{}, &pssample.Cache{})
	if err != nil {
		return "", fmt.Errorf("cannot read the process table: %w", err)
	}
	return strings.TrimRight(pssample.Render(v, 0, 0), "\n"), nil
}

// dundConnectWait is how long /dund connect waits for the other dund's
// code (the dial and its first answer): a variable for the tests.
var dundConnectWait = 15 * time.Second

// runDund is /dund: the peer dunds (docs/multi-host.md), through the same
// peer ops `dun dund …` and the TUI's /dund ask (Server.SetPeers,
// dundcli.PeerOps), and their text (dundpeer.FormatPeers, FormatConnect).
// connect answers once the other dund has shown its code: the code to
// type there and that dund's key. The pairing waits on in dund after the
// answer, until the code is typed or expires; clients hear the link come
// up as dund's dund_peer notice, and /dund peers shows it.
func runDund(c cmdCall, args []string) (string, error) {
	op, ok := dundpeer.ParseSlash(args)
	if !ok {
		return "usage: /dund " + dundpeer.SlashUsage, nil
	}
	peers := c.srv.peers
	if peers == nil {
		return "this dund has no peer links (it was started without them)", nil
	}
	if op.Op != "connect" {
		var last proto.DundPeers
		if err := peers(op, func(st proto.DundPeers) { last = st }); err != nil {
			return "/dund " + op.Op + ": " + err.Error(), nil
		}
		if op.Op == "peers" || op.Op == "status" {
			return dundpeer.FormatPeers(last), nil
		}
		return last.Said, nil
	}
	first := make(chan proto.DundPeers, 1)
	done := make(chan error, 1)
	go func() {
		done <- peers(op, func(st proto.DundPeers) {
			select {
			case first <- st:
			default: // the answer is the first; the rest are the notice's
			}
		})
	}()
	timer := time.NewTimer(dundConnectWait)
	defer timer.Stop()
	select {
	case st := <-first:
		if st.Connect == nil {
			return dundpeer.FormatPeers(st), nil
		}
		text := dundpeer.FormatConnect(*st.Connect)
		if st.Connect.State == "waiting" {
			text += "\n(or /dund pair " + st.Connect.Code + " in a dun there; /dund peers here shows the link once it is up)"
		}
		return text, nil
	case err := <-done:
		if err != nil {
			return "/dund connect: " + err.Error(), nil
		}
		return "/dund connect: no answer", nil
	case <-timer.C:
		return "/dund connect: " + op.Arg + " has not answered in " + sesslist.Dur(dundConnectWait) +
			"; dund goes on trying: /dund peers shows the link if it comes up", nil
	}
}

// runReconnect is /reconnect: this session's engine restarted on its flags
// and conversation (Service.Restart), as the TUI's /reconnect after an
// engine gave up. Every client follows the engine's events, so each sees
// the new engine start and its history; the answer says what it ended.
func runReconnect(c cmdCall, _ []string) (string, error) {
	ses, err := c.svc.Get(c.who, c.session)
	if err != nil {
		return "", err
	}
	ses.mu.Lock()
	args, running, gaveUp := slices.Clone(ses.args), ses.running && ses.eng != nil, ses.gaveUp
	ses.mu.Unlock()
	ses.actMu.Lock()
	held := ses.holders()
	ses.actMu.Unlock()
	if err := c.svc.Restart(c.who, c.session, args); err != nil {
		return "reconnect: the engine did not start again: " + err.Error(), nil
	}
	var b strings.Builder
	switch {
	case running:
		b.WriteString("reconnect: restarted this session's engine on the same conversation")
	case gaveUp:
		b.WriteString("reconnect: started this session's engine again (it had given up) on the same conversation")
	default:
		b.WriteString("reconnect: started this session's engine (none was running) on the same conversation")
	}
	ses.mu.Lock()
	eng := ses.eng
	ses.mu.Unlock()
	if p, ok := eng.(pider); ok && p.PID() > 0 {
		fmt.Fprintf(&b, ", pid %d", p.PID())
	}
	if running && len(held) > 0 {
		b.WriteString("; it ended " + strings.Join(held, ", "))
	}
	return b.String(), nil
}
