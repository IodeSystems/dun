package dund

import (
	"os"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/sesslist"
	"github.com/iodesystems/dun/proto"
)

// /new and /resume as dund's commands (docs/acp.md "dund's commands"):
// they make or find the session, and the reply's Open (cmdOut.open,
// proto.DundReply.Open) names it for the asking client to open. A client
// that can switch sessions opens it; an ACP editor cannot be switched by
// its agent (the protocol has no such message), so the bridge says the id
// and how to open it, and the editor stays on its session. The TUI keeps
// its own /new and /resume (its picker), which switch its screen.

// resumeListN bounds bare /resume's rows, as the TUI's picker's.
const resumeListN = 30

// sessionFileExists: dun has a session file for id in the workspace ws;
// a variable so tests need no dun home.
var sessionFileExists = func(ws, id string) bool {
	_, err := os.Stat(harness.SessionFile(ws, id))
	return err == nil
}

// runNew is /new: a fresh session in this session's workspace, on its
// engine flags, as the TUI's /new asks dund for one (proto.Create with no
// Resume and no ReuseIdle: Service.Create). It is held for the asking
// client as CreateOrReuse holds a new one (reuseHold), so a plain `dun`
// starting meanwhile does not take it. This session runs on for whoever
// else follows it, until dund's idle stop.
func runNew(c cmdCall, _ []string) (string, error) {
	ses, err := c.svc.Get(c.who, c.session)
	if err != nil {
		return "", err
	}
	ses.mu.Lock()
	args := withoutClientRunFlags(ses.args) // the new one is no client run
	ses.mu.Unlock()
	id, err := c.svc.create(c.who, ses.workspace, args, "", true, nil)
	if err != nil {
		return "new: no session was started: " + err.Error(), nil
	}
	c.out.open = id
	return "new session " + id + " in " + sesslist.TildeDir(ses.workspace) + " (this one, " + c.session + ", runs on for whoever follows it)", nil
}

// runResume is /resume [id]. Bare: this workspace's sessions, saved and
// running (sesslist.Collect over dund's list and the session files, as
// the TUI's picker and `dun sessions` list them), as text. With an id:
// that session, the one dund runs (any workspace the caller is in), or
// adopted from this workspace's session file as an ACP session/load does
// (Service.Create with Resume). The reply's Open names it.
func runResume(c cmdCall, args []string) (string, error) {
	ses, err := c.svc.Get(c.who, c.session)
	if err != nil {
		return "", err
	}
	ws := ses.workspace
	if len(args) == 0 {
		rows, total, _ := sesslist.Collect(sesslist.Opts{WS: ws, N: resumeListN,
			Dund: func() ([]proto.SessionSummary, error) { return c.svc.List(c.who), nil }})
		text := sesslist.ResumeText(rows, total, c.session, time.Now())
		if len(rows) > 0 {
			text += "\n/resume <id> opens one"
		}
		return text, nil
	}
	if len(args) > 1 {
		return "usage: /resume [id]", nil
	}
	id := args[0]
	if id == c.session {
		return "already in session " + id, nil
	}
	if _, err := c.svc.Get(c.who, id); err == nil {
		c.out.open = id
		return "resume session " + id + " (dund has it)", nil
	}
	if !sessionFileExists(ws, id) {
		return "no session " + id + " in " + sesslist.TildeDir(ws) + " — bare /resume lists them", nil
	}
	ses.mu.Lock()
	sargs := withoutClientRunFlags(ses.args) // the resumed one is no client run
	ses.mu.Unlock()
	got, err := c.svc.Create(c.who, ws, sargs, id)
	if err != nil {
		return "resume: session " + id + " did not start: " + err.Error(), nil
	}
	c.out.open = got
	return "resume session " + got + " (started from its session file)", nil
}
