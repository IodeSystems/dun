package acp

import (
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// slashRig is a session whose editor knows the commands named.
func slashRig(t *testing.T, names ...string) (*rig, sdk.SessionId) {
	t.Helper()
	r := newRig(t)
	var items []proto.CommandSpec
	for _, n := range names {
		items = append(items, proto.CommandSpec{Name: n})
	}
	r.d.state = []any{&proto.Commands{Items: items}}
	sid := r.newSession()
	r.ed.take()
	return r, sid
}

// sentSlash fails unless the bridge's next command is control slash line.
func sentSlash(t *testing.T, r *rig, line string) {
	t.Helper()
	c := r.d.next()
	if cc, ok := c.Payload.(*proto.ControlCmd); !ok || cc.ID != "slash" || cc.Action != line {
		t.Fatalf("sent %s %+v, want slash %q", c.Type, c.Payload, line)
	}
}

// saidNothing fails when the agent said anything for the events emitted so
// far: the bridge handles dund's events in order and the editor gets its
// updates in order, so once a plan emitted after them reaches the editor,
// anything they would have said is already there.
func saidNothing(t *testing.T, r *rig, what string) {
	t.Helper()
	r.barrier()
	for _, u := range r.ed.take() {
		if u.AgentMessageChunk != nil {
			t.Fatalf("%s: said %q", what, u.AgentMessageChunk.Content.Text.Text)
		}
	}
}

// A command slower than slashWait (/mcp info waiting on a server start, a
// model call) has its prompt answered, and its reply, when it comes, is
// still the agent's text; a reply nothing is owed (another client's
// command) is not shown. i_1m99h9epd9wgnp38dak8ey.
func TestSlashLateReply(t *testing.T) {
	old := slashWait
	slashWait = 100 * time.Millisecond
	t.Cleanup(func() { slashWait = old })
	r, sid := slashRig(t, "mcp")
	ch := r.prompt(sid, "/mcp info")
	sentSlash(t, r, "mcp info")
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	r.d.emit(&proto.ControlEvent{ID: "mcpinfo", Message: "mcp servers\n  raglit on"})
	r.ed.waitSaid(t, "mcp servers")
	r.d.emit(&proto.ControlEvent{ID: "jobs", Message: "another client's"})
	saidNothing(t, r, "a reply nothing is owed")
}

// The bare /plan answers with the plan's data, no message: its text is
// the agent's, as well as the plan update. i_1m99h9epd9wgnp38dak8ey.
func TestSlashPlanView(t *testing.T) {
	r, sid := slashRig(t, "plan")
	ch := r.prompt(sid, "/plan")
	sentSlash(t, r, "plan")
	r.d.emit(&proto.Plan{Total: 2, Done: 1, Rows: []proto.PlanNode{
		{ID: "1", Title: "edit", Status: "done"}, {ID: "2", Title: "test", Status: "doing", Depth: 1}}})
	said := r.ed.waitSaid(t, "test (doing)")
	if !strings.Contains(said, "1 of 2 done") || !strings.Contains(said, "- edit (done)") {
		t.Errorf("said %q", said)
	}
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
}

// /plan summary sends the plan (summarizing) before its reply: the plan
// event does not end the prompt, the summary does, and it is shown.
// i_1m99h9epd9wgnp38dak8ey.
func TestSlashPlanSummary(t *testing.T) {
	r, sid := slashRig(t, "plan")
	ch := r.prompt(sid, "/plan summary")
	sentSlash(t, r, "plan summary")
	r.d.emit(&proto.Plan{Rows: []proto.PlanNode{{ID: "1", Title: "edit", Status: "doing"}}, Summary: &proto.PlanSummary{Running: true}})
	pending(t, ch, "after the plan event")
	r.d.emit(&proto.ControlEvent{ID: "plan", Action: "summary", Message: "plan summary · now\n\nediting"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	r.ed.waitSaid(t, "plan summary")
}

// The bare /context answers with the context as text, one control event:
// the window, the system prompt, what shaped it (Carl 2026-12-09: "/context
// is missing" in an editor).
func TestSlashContext(t *testing.T) {
	r, sid := slashRig(t, "context")
	ch := r.prompt(sid, "/context")
	sentSlash(t, r, "context")
	r.d.emit(&proto.ControlEvent{ID: "context", Message: "window\n  used:         50,000 of 200,000 tokens (25%), the last request\n\nsettings\n  max 200,000 tokens"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	said := r.ed.waitSaid(t, "50,000 of 200,000 tokens")
	if !strings.Contains(said, "max 200,000 tokens") {
		t.Errorf("said %q", said)
	}
}

// The bare /model answers with every role's model as text; a set form goes
// as typed, and its answer is the agent's (Carl 2026-12-09).
func TestSlashModel(t *testing.T) {
	r, sid := slashRig(t, "model")
	ch := r.prompt(sid, "/model")
	sentSlash(t, r, "model")
	r.d.emit(&proto.ControlEvent{ID: "model", Message: "models by role\n  main      qwen3-big on gw · config\n  embed     off · default"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	if said := r.ed.waitSaid(t, "qwen3-big on gw"); !strings.Contains(said, "embed     off") {
		t.Errorf("said %q", said)
	}
	ch = r.prompt(sid, "/model far Big-One --session")
	sentSlash(t, r, "model far Big-One --session")
	r.d.emit(&proto.ControlEvent{ID: "model", Action: "far Big-One --session", Message: "model: using Big-One on far · this session only"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("set: %+v", res)
	}
	r.ed.waitSaid(t, "using Big-One on far")
}

// The bare /usage answers with the session's usage and the month's spend
// as text; /usage spend budget goes as typed, its answer the spend
// control's (Carl 2026-12-09).
func TestSlashUsage(t *testing.T) {
	r, sid := slashRig(t, "usage")
	ch := r.prompt(sid, "/usage")
	sentSlash(t, r, "usage")
	r.d.emit(&proto.ControlEvent{ID: "usage", Message: "tokens (this session)\n  processed:     1,000,000\n\nthis month\n  ~$4.20 est this month"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	if said := r.ed.waitSaid(t, "1,000,000"); !strings.Contains(said, "est this month") {
		t.Errorf("said %q", said)
	}
	ch = r.prompt(sid, "/usage spend budget 50")
	sentSlash(t, r, "usage spend budget 50")
	r.d.emit(&proto.ControlEvent{ID: "spend", Action: "budget 50", Message: "spend: budget $50.00 a month (saved)"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("spend: %+v", res)
	}
	r.ed.waitSaid(t, "budget $50.00 a month")
}

// The bare /config answers with the session's model settings as text;
// /config effort goes as typed, its answer the save's (Carl 2026-12-09).
func TestSlashConfig(t *testing.T) {
	r, sid := slashRig(t, "config")
	ch := r.prompt(sid, "/config")
	sentSlash(t, r, "config")
	r.d.emit(&proto.ControlEvent{ID: "config", Message: "model settings (this session)\n  provider: gw\n  model:    qwen3-big\n  key:      set"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	if said := r.ed.waitSaid(t, "qwen3-big"); !strings.Contains(said, "key:      set") {
		t.Errorf("said %q", said)
	}
	ch = r.prompt(sid, "/config effort high .5")
	sentSlash(t, r, "config effort high .5")
	r.d.emit(&proto.ControlEvent{ID: "config", Action: "effort high .5", Message: "config: high: effort .5 · saved (sub-agents started from now)"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("effort: %+v", res)
	}
	r.ed.waitSaid(t, "high: effort .5")
}

// The bare /status answers with this session as text (Carl 2026-12-09).
func TestSlashStatus(t *testing.T) {
	r, sid := slashRig(t, "status")
	ch := r.prompt(sid, "/status")
	sentSlash(t, r, "status")
	r.d.emit(&proto.ControlEvent{ID: "status", Message: "this session\n  build:       v1.2.3\n  model:       qwen3-big on gw\n\nservers\n  shell:       running · 5 tools"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	if said := r.ed.waitSaid(t, "build:       v1.2.3"); !strings.Contains(said, "running · 5 tools") {
		t.Errorf("said %q", said)
	}
}

// /mcp tools answers with the tools' data: its text is the agent's.
// i_1m99h9epd9wgnp38dak8ey.
func TestSlashMcpTools(t *testing.T) {
	r, sid := slashRig(t, "mcp")
	ch := r.prompt(sid, "/mcp tools raglit")
	sentSlash(t, r, "mcp tools raglit")
	r.d.emit(&proto.McpTools{Server: "raglit", Tools: []proto.McpTool{{Name: "search", Enabled: true, Tokens: 120}, {Name: "ingest", Tokens: 80}}})
	said := r.ed.waitSaid(t, "ingest  off")
	if !strings.Contains(said, "search  on · 120 tokens") {
		t.Errorf("said %q", said)
	}
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
}

// A slash prompt sent before the engine's command list has come (a client
// that prompts as soon as session/new answers: the gateway's session
// review sends /file mode . read) waits for the list, and is the command
// it names, not a message to the model. With no list in commandsWait it
// goes as it would have: the text.
func TestSlashBeforeTheCommandList(t *testing.T) {
	waiting := make(chan struct{}, 2)
	commandsWaiting = func() { waiting <- struct{}{} }
	t.Cleanup(func() { commandsWaiting = nil })
	r := newRig(t)
	r.d.state = nil // the list comes later
	sid := r.newSession()
	r.ed.take()
	ch := r.prompt(sid, "/file mode . read")
	testwait.Recv(t, "the prompt to wait for the list", 5*time.Second, waiting)
	r.d.emit(&proto.Commands{Items: []proto.CommandSpec{{Name: "file"}}})
	sentSlash(t, r, "file mode . read")
	r.d.emit(&proto.ControlEvent{ID: "slash", Message: "files: the workspace . is read only"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}

	old := commandsWait
	commandsWait = 50 * time.Millisecond
	t.Cleanup(func() { commandsWait = old })
	r2 := newRig(t)
	r2.d.state = nil
	sid2 := r2.newSession()
	r2.ed.take()
	r2.prompt(sid2, "/file mode . read")
	if c := r2.d.next(); c.Type != "user" {
		t.Fatalf("with no list: sent %s %+v", c.Type, c.Payload)
	}
}
