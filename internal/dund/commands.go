package dund

import (
	"fmt"
	"strings"
	"time"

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
	run  func(svc *Service, who, session string, args []string) (string, error)
}

// dundCommands is dund's command list. To add one (the other TUI-local
// commands that are dund's: who, ps, dund, upgrade, resume, new,
// reconnect), add its entry here; clients offer it with no change.
var dundCommands = []dundCommand{
	{proto.CommandSpec{Name: "sessions", Group: "session",
		Description: "the sessions dund runs, every workspace: clients, busy or idle, editor prompts waiting, last event; SPINNING where an editor waits on a turn dun does not run"},
		runSessions},
	{proto.CommandSpec{Name: "persist", Usage: "[on|off|status]", Group: "session",
		Description: "keep this session running when no client follows it, past dund's idle stop (bare: on, or the status if already on)",
		Choices: []proto.CommandChoice{{Value: "on", Description: "keep it running"}, {Value: "off", Description: "let it stop when nobody follows it"},
			{Value: "status", Description: "say which"}}},
		runPersist},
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
// session by principal.
func (s *Service) RunCommand(principal, session, line string) (string, error) {
	f := strings.Fields(line)
	if len(f) == 0 {
		return "", fmt.Errorf("no command")
	}
	name := strings.ToLower(f[0])
	for _, c := range dundCommands {
		if c.spec.Name == name {
			return c.run(s, principal, session, f[1:])
		}
	}
	return "", fmt.Errorf("dund has no command /%s", name)
}

// runSessions is /sessions: the TUI's /sessions screen as text
// (sesslist.LiveText), every workspace's live sessions the caller is a
// member of.
func runSessions(svc *Service, who, session string, _ []string) (string, error) {
	return sesslist.LiveText(svc.List(who), session, time.Now(), sesslist.LiveTail), nil
}

// runPersist is /persist [on|off|status], as the TUI's: bare is on, or the
// status when already on.
//
// What persist changes depends on how a client leaves. A TUI's /exit
// stops the engine at once unless the session persists (Leave). An ACP
// editor never leaves that way: closing it detaches, and the engine runs
// on until dund's idle stop (idleStop with nobody following and nothing
// under way). Persist keeps it past that stop, for either.
func runPersist(svc *Service, who, session string, args []string) (string, error) {
	mode := ""
	if len(args) > 0 {
		mode = strings.ToLower(args[0])
	}
	switch mode {
	case "", "on", "off", "status":
	default:
		return "usage: /persist [on|off|status]", nil
	}
	on, changed, err := svc.SetPersist(who, session, mode)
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
