package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// sentNoLine fails when the bridge sends dun a slash line, a message or an
// answer within a short wait.
func sentNoLine(t *testing.T, r *rig, what string) {
	t.Helper()
	deadline := time.After(200 * time.Millisecond) // testlint:timer a window: nothing sent within it
	for {
		select {
		case c := <-r.d.cmds:
			switch p := c.Payload.(type) {
			case *proto.ControlCmd:
				if p.ID == "slash" {
					t.Fatalf("%s: sent the line %q", what, p.Action)
				}
			case *proto.User, *proto.Answer:
				t.Fatalf("%s: sent %s %+v", what, c.Type, p)
			}
		case <-deadline:
			return
		}
	}
}

// With the engine's /skill (since 2026-12-09) the editor is offered one
// /skill, the engine's; the list, the switches and the drafts are its; a
// skill that is on is still used here, as a message (Carl 2026-12-09).
func TestSlashSkillIsTheEngines(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{
		&proto.Commands{Items: []proto.CommandSpec{{Name: "skill", Usage: "[<name> [text] | on|off ...]", Description: "skills"}}},
		skillCatalog(proto.Skill{Name: "deploy", Description: "ship it", Source: "project"}),
	}
	sid := r.newSession()
	names := lastCommands(t, r, "deploy")
	if n := slices.Index(names, "skill"); n < 0 || slices.Index(names[n+1:], "skill") >= 0 {
		t.Errorf("want /skill once: %q", names)
	}

	for _, line := range []string{"/skill", "/skill off deploy --project", "/skill drafts", "/skill dep"} {
		ch := r.prompt(sid, line)
		sentSlash(t, r, strings.TrimPrefix(line, "/"))
		r.d.emit(&proto.ControlEvent{ID: "skill", Action: strings.TrimPrefix(line, "/skill "), Message: "answer to " + line})
		if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
			t.Fatalf("%s: %+v", line, res)
		}
		r.ed.waitSaid(t, "answer to "+line)
	}

	ch := r.prompt(sid, "/skill deploy to staging")
	c := r.d.next()
	if u, ok := c.Payload.(*proto.User); !ok || u.Content != harness.SkillUse("deploy", "to staging") {
		t.Fatalf("/skill deploy sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: harness.SkillUse("deploy", "to staging")}, &proto.Turn{Kind: "user"}, &proto.Done{})
	waitPrompt(t, ch)
}

// /provider and /logout answer with the engine's text.
func TestSlashProviderLogout(t *testing.T) {
	r, sid := slashRig(t, "provider", "logout", "login")
	ch := r.prompt(sid, "/provider")
	sentSlash(t, r, "provider")
	r.d.emit(&proto.ControlEvent{ID: "providers", Message: "providers\n● gw — in use: qwen3-big\n    http://gw:4000 · key set · 2 models: qwen3-big, qwen3-small"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	r.ed.waitSaid(t, "key set · 2 models")
	ch = r.prompt(sid, "/logout gw")
	sentSlash(t, r, "logout gw")
	r.d.emit(&proto.ControlEvent{ID: "providers", Action: "logout gw", Message: "logged out of gw · its address and key are forgotten"})
	waitPrompt(t, ch)
	r.ed.waitSaid(t, "logged out of gw")
}

// /login from an editor that shows no forms is refused with where to log
// in, and nothing goes to dun; a /login with more than a name is refused
// everywhere, its line never sent on (Carl 2026-12-09).
func TestSlashLoginRefused(t *testing.T) {
	r, sid := slashRig(t, "login", "provider")
	for _, line := range []string{"/login", "/login gw", "/provider login gw"} {
		if res := waitPrompt(t, r.prompt(sid, line)); res.stop != sdk.StopReasonEndTurn {
			t.Fatalf("%s: %+v", line, res)
		}
		r.ed.waitSaid(t, "Run `dun login` in a terminal")
		sentNoLine(t, r, line)
	}

	f := newRigCaps(t, formCaps)
	f.d.state = []any{&proto.Commands{Items: []proto.CommandSpec{{Name: "login"}, {Name: "provider"}}}}
	fsid := f.newSession()
	f.ed.take()
	for _, line := range []string{"/login gw https://gw sk-TYPED-1", "/provider login gw https://gw sk-TYPED-1"} {
		if res := waitPrompt(t, f.prompt(fsid, line)); res.stop != sdk.StopReasonEndTurn {
			t.Fatalf("%s: %+v", line, res)
		}
		f.ed.waitSaid(t, "never in a message")
		sentNoLine(t, f, line)
	}
	// rename has no key: it goes on.
	f.prompt(fsid, "/login rename gw gate")
	sentSlash(t, f, "login rename gw gate")
}

// loginAsk is the engine's /login form (cmd/dun/login.go).
func loginAsk() *proto.Ask {
	return &proto.Ask{AskID: "a-login", Question: "Log in to an AI service", Options: []string{"cancel"}, NoCustom: true,
		Fields: []proto.AskField{
			{Name: "name", Title: "Name", Default: "gw", Required: true},
			{Name: "url", Title: "Address", Required: true},
			{Name: "key", Title: "API key", Secret: true, Default: "never-sent"},
		}}
}

// /login from an editor with forms: the engine's form question is an
// elicitation form, the key's field marked secret and with no default;
// the accepted values go to the engine as the answer and nowhere else:
// the agent's text and the trace never hold the key.
func TestSlashLoginForm(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	t.Setenv(traceEnv, "1")
	const key = "sk-ELICIT-SECRET-31337"
	r := newRigCaps(t, formCaps)
	r.d.state = []any{&proto.Commands{Items: []proto.CommandSpec{{Name: "login"}}}}
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	r.ed.elicit = accept(map[string]sdk.ElicitationContentValue{
		"name": strVal("gw"), "url": strVal("http://gw:4000"), "key": strVal(key)})
	sid := r.newSession()
	r.ed.take()

	ch := r.prompt(sid, "/login")
	sentSlash(t, r, "login")
	a := loginAsk()
	r.d.emit(a)
	var q sdk.CreateElicitationRequest
	select {
	case q = <-r.ed.elicited:
	case <-testwait.After(t):
		t.Fatal("no form")
	}
	props := q.Form.RequestedSchema.Properties
	if len(props) != 3 || props["name"].String.Default == nil || *props["name"].String.Default != "gw" {
		t.Fatalf("form: %+v", props)
	}
	if k := props["key"].String; k == nil || k.Default != nil || string(k.Meta["secret"]) != "true" {
		t.Errorf("the key field: %+v", k)
	}
	if !slices.Equal(q.Form.RequestedSchema.Required, []string{"name", "url"}) {
		t.Errorf("required: %v", q.Form.RequestedSchema.Required)
	}
	ans := answerSent(t, r)
	var vals map[string]string
	if ans.AskID != "a-login" || json.Unmarshal([]byte(ans.Value), &vals) != nil || vals["key"] != key || vals["url"] != "http://gw:4000" {
		t.Fatalf("answer: %+v", ans)
	}
	r.d.emit(&proto.Answered{AskID: "a-login", Value: proto.AnsweredSecret},
		&proto.ControlEvent{ID: "login", Message: "logged in to gw · http://gw:4000 · key set · 2 models"})
	waitPrompt(t, ch)
	said := r.ed.waitSaid(t, "logged in to gw")
	r.barrier() // any text after it is with the editor
	said += saidText(r.ed.take())
	if strings.Contains(said, key) {
		t.Errorf("the agent said the key: %q", said)
	}
	tr, err := os.ReadFile(filepath.Join(home, "logs", "acp-trace.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tr), `elicitation accept content="key":custom,"name":custom,"url":custom`) {
		t.Errorf("the trace lacks the form's shape:\n%s", tr)
	}
	if strings.Contains(string(tr), key) {
		t.Errorf("the trace holds the key:\n%s", tr)
	}
}

// A form declined, or asked of an editor that shows none (another client
// ran /login), is the form's way out, cancel: never text to answer.
func TestFormWayOut(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicit = func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
		return sdk.CreateElicitationResponse{Decline: &sdk.CreateElicitationDecline{Action: "decline"}}
	}
	r.newSession()
	r.d.emit(loginAsk())
	if a := answerSent(t, r); a.Value != "cancel" || a.AskID != "a-login" {
		t.Errorf("declined: %+v", a)
	}

	n := newRig(t)
	n.newSession()
	n.ed.take()
	n.d.emit(loginAsk())
	if a := answerSent(t, n); a.Value != "cancel" {
		t.Errorf("no forms: %+v", a)
	}
	if said := n.ed.waitSaid(t, "dun login"); strings.Contains(said, "next message is the answer") {
		t.Errorf("asked as text: %q", said)
	}
}
