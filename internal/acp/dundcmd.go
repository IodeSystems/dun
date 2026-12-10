package acp

import (
	"fmt"
	"slices"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// dund's own commands (docs/acp.md "dund's commands"; proto/dundcmd.go).
// dund lists them in its hello reply: /sessions, /persist, the TUI's
// commands that are about dund's state rather than one engine's. The
// bridge offers them after the engine's (an engine command of the same
// name keeps it) and before the skills', and a prompt naming one goes to
// dund as proto.DundCommand, not to the engine as control "slash". dund's
// DundReply, which answers this link's command only, is the agent's text
// and ends the prompt; an error ack fails it (onAck). A dund older than
// them lists none, and none is offered or sent.

// setDundCmds takes dund's command list from a link's hello; a change
// after the first snapshot is sent to the editor (a reconnect to a newer
// dund).
func (s *session) setDundCmds(cmds []proto.CommandSpec) {
	s.mu.Lock()
	same := slices.EqualFunc(cmds, s.dundCmds, func(a, b proto.CommandSpec) bool {
		return a.Name == b.Name && a.Usage == b.Usage && a.Description == b.Description
	})
	s.dundCmds = cmds
	send := !same && s.snapped
	s.mu.Unlock()
	if send {
		s.sendCommands()
	}
}

// isDundCommand reports whether a prompt names one of dund's commands that
// no engine command of the same name takes.
func (s *session) isDundCommand(text string) bool {
	line, ok := strings.CutPrefix(strings.TrimSpace(text), "/")
	if !ok {
		return false
	}
	name, _, _ := strings.Cut(line, " ")
	name = strings.ToLower(strings.TrimSpace(name))
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.commands[name] && s.dundNamed(name)
}

// dundNamed: dund lists a command called name. Under mu.
func (s *session) dundNamed(name string) bool {
	return slices.ContainsFunc(s.dundCmds, func(c proto.CommandSpec) bool { return strings.EqualFold(c.Name, name) })
}

// submitDund sends a prompt that names one of dund's commands to dund. Its
// reply answers it; a dund that says nothing within slashWait has it
// answered anyway, so the editor is never held.
func (s *session) submitDund(text string) (*prompt, error) {
	line := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "/"))
	p := &prompt{dund: true, cmd: line, done: make(chan outcome, 1)}
	p.cid = s.link0().nextCID("p")
	s.mu.Lock()
	s.pn++
	p.n, p.at = s.pn, time.Now()
	behind := len(s.prompts)
	s.prompts = append(s.prompts, p)
	s.mu.Unlock()
	s.trace.note(s.id, fmt.Sprintf("prompt id=%d dund command queued_behind=%d", p.n, behind))
	s.reportClient(false)
	if err := s.send(p.cid, &proto.DundCommand{Line: line}); err != nil {
		s.drop(p)
		return nil, err
	}
	time.AfterFunc(slashWait, func() { s.dundDone(p.cid) })
	return p, nil
}

// onDundReply shows dund's answer to one of this link's commands and
// answers its prompt. dund sends it to the connection that asked only, so
// one whose prompt slashWait already ended is still this session's, and
// shown.
func (s *session) onDundReply(re string, r *proto.DundReply) {
	if strings.TrimSpace(r.Text) != "" {
		s.text(slashText(r.Text))
	}
	if r.Open != "" && r.Open != s.id {
		s.text(openText(s.id, r.Open))
	}
	s.dundDone(re)
}

// openText is what the editor is told when dund's reply names a session
// to open (/new, /resume <id>). ACP has no message for an agent to switch
// the editor to another session: session/new and session/load are the
// editor's requests, and no session/update asks for one (SDK v0.20.0;
// the unstable subagent update announces a child session, which this is
// not). Rebinding this ACP session's id to the other dund session would
// show the editor one conversation under another's id. So the editor
// stays on its session, and is told the id and how to open it.
func openText(cur, open string) string {
	return "\n[dun] this editor stays on session " + cur + ": an agent cannot switch an editor to another session (ACP has no such message). " +
		"Session " + open + " is ready in dund: load session " + open + " in the editor, if it loads a session by id, or open it with `dun --resume " + open + "` in a terminal.\n"
}

// dundDone answers the dund command prompt sent as cid, if it still waits.
func (s *session) dundDone(cid string) {
	s.finish(outcome{stop: sdk.StopReasonEndTurn}, func(p *prompt) bool { return p.dund && p.cid == cid })
}
