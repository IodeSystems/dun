package acp

import (
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/proto"
)

// The bridge offers every command dund lists (dund.CommandSpecs): /who,
// /ps, /dund, /reconnect, /upgrade, /new and /resume beside /sessions and
// /persist, none of them shadowed by the engine's own list, and sends
// each to dund.
func TestDundCommands_OfferedAll(t *testing.T) {
	r := newRig(t)
	r.d.dundCmds = dund.CommandSpecs()
	engine := enginecmd.OwnCommands("")
	r.d.state = []any{&proto.Commands{Items: engine}}
	sid := r.newSession()
	names := lastCommands(t, r, "resume")
	for _, want := range []string{"sessions", "persist", "who", "ps", "dund", "reconnect", "upgrade", "new", "resume"} {
		if n := strings.Count(","+strings.Join(names, ",")+",", ","+want+","); n != 1 {
			t.Errorf("/%s offered %d times: %q", want, n, names)
		}
		if slices.ContainsFunc(engine, func(c proto.CommandSpec) bool { return c.Name == want }) {
			t.Errorf("the engine's list has /%s: the bridge would send it there", want)
		}
	}
	for _, line := range []string{"who", "ps", "dund connect h:1", "reconnect", "upgrade now --force", "new", "resume", "resume s7"} {
		ch := r.prompt(sid, "/"+line)
		c := sentDund(t, r, line)
		r.d.reply(c, &proto.DundReply{Text: "ok " + line})
		r.ed.waitSaid(t, "ok "+line)
		if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn || res.err != nil {
			t.Fatalf("/%s: %+v", line, res)
		}
	}
}

// A reply that names a session to open (/new, /resume <id>): ACP has no
// message to switch the editor, so the bridge says dund's text, then the
// id and how to open it, and the editor's session stays this one: its
// next prompt goes to the same dund session.
func TestDundCommands_Open(t *testing.T) {
	r := newRig(t)
	r.d.dundCmds = dund.CommandSpecs()
	sid := r.newSession()
	ch := r.prompt(sid, "/new")
	c := sentDund(t, r, "new")
	if c.Session != string(sid) {
		t.Fatalf("/new sent in session %q", c.Session)
	}
	r.d.reply(c, &proto.DundReply{Text: "new session s9 in ~/w", Open: "s9"})
	said := r.ed.waitSaid(t, "load session s9")
	for _, want := range []string{"new session s9 in ~/w", "this editor stays on session " + string(sid), "ACP has no such message", "`dun --resume s9`"} {
		if !strings.Contains(said, want) {
			t.Errorf("the open note lacks %q: %q", want, said)
		}
	}
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn || res.err != nil {
		t.Fatalf("/new: %+v", res)
	}
	r.prompt(sid, "hello")
	if c := r.d.next(); c.Session != string(sid) {
		t.Fatalf("the next prompt went to session %q, not %s", c.Session, sid)
	} else if u, ok := c.Payload.(*proto.User); !ok || u.Content != "hello" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}

}

// An Open naming the editor's own session says nothing more.
func TestDundCommands_OpenSelf(t *testing.T) {
	r := newRig(t)
	r.d.dundCmds = dund.CommandSpecs()
	sid := r.newSession()
	ch := r.prompt(sid, "/resume "+string(sid))
	c := sentDund(t, r, "resume "+string(sid))
	r.d.reply(c, &proto.DundReply{Text: "already in session", Open: string(sid)})
	r.d.reply(c, &proto.DundReply{Text: "end mark"}) // after it, on the same link
	if said := r.ed.waitSaid(t, "end mark"); strings.Contains(said, "stays on session") {
		t.Errorf("an open of this session: %q", said)
	}
	waitPrompt(t, ch)
}

// dundRig is a session on a dund that lists /sessions and /persist, whose
// engine lists engine.
func dundRig(t *testing.T, engine ...string) (*rig, sdk.SessionId) {
	t.Helper()
	r := newRig(t)
	r.d.dundCmds = []proto.CommandSpec{
		{Name: "sessions", Description: "the sessions dund runs"},
		{Name: "persist", Usage: "[on|off|status]", Description: "keep this session running"},
	}
	var items []proto.CommandSpec
	for _, n := range engine {
		items = append(items, proto.CommandSpec{Name: n})
	}
	r.d.state = []any{&proto.Commands{Items: items}}
	sid := r.newSession()
	return r, sid
}

// sentDund fails unless the bridge's next command is dund's command line,
// and returns it.
func sentDund(t *testing.T, r *rig, line string) proto.Command {
	t.Helper()
	c := r.d.next()
	if dc, ok := c.Payload.(*proto.DundCommand); !ok || dc.Line != line {
		t.Fatalf("sent %s %+v, want dund_command %q", c.Type, c.Payload, line)
	}
	return c
}

// dund's commands, from its hello, are offered after the engine's: a skill
// of the same name gives way to them as it does to the engine's.
func TestDundCommands_Offered(t *testing.T) {
	r := newRig(t)
	r.d.dundCmds = []proto.CommandSpec{{Name: "sessions", Description: "the sessions dund runs"},
		{Name: "persist", Usage: "[on|off|status]", Description: "keep it running"}}
	r.d.state = []any{&proto.Commands{Items: []proto.CommandSpec{{Name: "plan"}}},
		skillCatalog(proto.Skill{Name: "sessions", Description: "a skill", Source: "project"})}
	r.newSession()
	names := lastCommands(t, r, "skill sessions")
	for _, want := range []string{"plan", "sessions", "persist", "skill sessions"} {
		if !slices.Contains(names, want) {
			t.Errorf("no /%s in %q", want, names)
		}
	}
	if strings.Join(names, ",") != "plan,sessions,persist,skill,skill sessions" {
		t.Errorf("order: %q", names)
	}
}

// A prompt naming one of dund's commands goes to dund, not the engine; its
// reply is the agent's text (a table fenced, as an engine command's) and
// ends the prompt.
func TestDundCommands_Routed(t *testing.T) {
	r, sid := dundRig(t, "plan")
	r.ed.take()
	ch := r.prompt(sid, "/sessions")
	c := sentDund(t, r, "sessions")
	r.d.reply(c, &proto.DundReply{Text: "session  status\ns1       idle"})
	said := r.ed.waitSaid(t, "s1       idle")
	if !strings.HasPrefix(said, "```") {
		t.Errorf("a table not fenced: %q", said)
	}
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn || res.err != nil {
		t.Fatalf("prompt: %+v", res)
	}

	ch = r.prompt(sid, "/persist off")
	c = sentDund(t, r, "persist off")
	r.d.reply(c, &proto.DundReply{Text: "persist: off"})
	r.ed.waitSaid(t, "persist: off")
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}

	// dund refusing it (no such session) fails the prompt with why.
	ch = r.prompt(sid, "/persist")
	c = sentDund(t, r, "persist")
	r.d.reply(c, &proto.Ack{Error: "no such session"})
	if res := waitPrompt(t, ch); res.err == nil || !strings.Contains(res.err.Error(), "no such session") {
		t.Fatalf("prompt: %+v", res)
	}

	// The engine's commands still go to the engine.
	ch = r.prompt(sid, "/plan")
	sentSlash(t, r, "plan")
	r.d.emit(&proto.ControlEvent{ID: "plan", Message: "no plan"})
	waitPrompt(t, ch)
}

// A dund that never answers does not hold the editor: slashWait ends the
// prompt, and a reply after it is still shown.
func TestDundCommands_Slow(t *testing.T) {
	old := slashWait
	slashWait = 100 * time.Millisecond
	t.Cleanup(func() { slashWait = old })
	r, sid := dundRig(t)
	ch := r.prompt(sid, "/sessions")
	c := sentDund(t, r, "sessions")
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	r.d.reply(c, &proto.DundReply{Text: "late list"})
	r.ed.waitSaid(t, "late list")
}

// An engine command of the same name keeps it: the engine is asked.
func TestDundCommands_EngineWins(t *testing.T) {
	r, sid := dundRig(t, "persist")
	names := lastCommands(t, r, "sessions")
	if n := strings.Count(","+strings.Join(names, ",")+",", ",persist,"); n != 1 {
		t.Errorf("persist offered %d times: %q", n, names)
	}
	ch := r.prompt(sid, "/persist on")
	sentSlash(t, r, "persist on")
	r.d.emit(&proto.ControlEvent{ID: "persist", Message: "the engine's"})
	waitPrompt(t, ch)
}

// A dund older than its commands lists none: none is offered, and
// /sessions is not sent as one (it is a message, as any unknown /word).
// A reconnect to a dund that lists them offers them.
func TestDundCommands_OlderDund(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{&proto.Commands{Items: []proto.CommandSpec{{Name: "plan"}}}}
	sid := r.newSession()
	names := lastCommands(t, r, "plan")
	if slices.Contains(names, "sessions") || slices.Contains(names, "persist") {
		t.Errorf("an older dund's session offers %q", names)
	}
	r.prompt(sid, "/sessions")
	if c := r.d.next(); c.Type == "dund_command" {
		t.Fatalf("sent %s to a dund that has none", c.Type)
	} else if u, ok := c.Payload.(*proto.User); !ok || u.Content != "/sessions" {
		t.Fatalf("sent %s %+v, want the message", c.Type, c.Payload)
	}

	r.d.set(func(f *fakeDund) { f.dundCmds = []proto.CommandSpec{{Name: "sessions"}} })
	r.d.restart("e2", nil, &proto.Commands{Items: []proto.CommandSpec{{Name: "plan"}}})
	lastCommands(t, r, "sessions")
}
