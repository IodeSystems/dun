package acp

import (
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// lastCommands waits for an available_commands_update that has want, and
// returns its command names.
func lastCommands(t *testing.T, r *rig, want string) []string {
	t.Helper()
	var names []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for _, u := range r.ed.take() {
			if u.AvailableCommandsUpdate == nil {
				continue
			}
			names = names[:0]
			for _, c := range u.AvailableCommandsUpdate.AvailableCommands {
				names = append(names, c.Name)
			}
		}
		if slices.Contains(names, want) {
			return names
		}
	}
	t.Fatalf("no command list with %q: %q", want, names)
	return nil
}

func skillCatalog(skills ...proto.Skill) *proto.Catalog {
	return &proto.Catalog{Skills: skills, Prompts: []proto.Prompt{}}
}

// The project's skills, from the session's catalog, are the editor's
// commands beside dun's: each that is on as /<name>; a user-only one too
// (only a person starts it); one whose name a dun command has as
// "skill <name>"; one switched off not at all.
func TestSkillCommands_Advertised(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{
		&proto.Commands{Items: []proto.CommandSpec{{Name: "plan", Description: "the plan"}}},
		skillCatalog(
			proto.Skill{Name: "deploy", Description: "ship it", Source: "project"},
			proto.Skill{Name: "mine", Description: "mine alone", Source: "project", UserOnly: true},
			proto.Skill{Name: "plan", Description: "a planning skill", Source: "user"},
			proto.Skill{Name: "dormant", Description: "off", Source: "user", Off: true}),
	}
	r.newSession()
	names := lastCommands(t, r, "deploy")
	for _, want := range []string{"plan", "skill", "deploy", "mine", "skill plan"} {
		if !slices.Contains(names, want) {
			t.Errorf("no /%s in %q", want, names)
		}
	}
	if slices.Contains(names, "dormant") || slices.Contains(names, "skill dormant") {
		t.Errorf("a skill switched off is offered: %q", names)
	}
	if n := strings.Count(strings.Join(names, ","), "plan"); n != 2 {
		t.Errorf("want dun's /plan and the skill's /skill plan: %q", names)
	}

	// A skill added (or switched on): the list follows, no restart.
	r.d.emit(skillCatalog(
		proto.Skill{Name: "deploy", Description: "ship it", Source: "project"},
		proto.Skill{Name: "review", Description: "review a diff", Source: "project"}))
	names = lastCommands(t, r, "review")
	if slices.Contains(names, "mine") {
		t.Errorf("a skill gone is still offered: %q", names)
	}
}

// Invoking a skill's command sends the turn the TUI's /skill <name> [text]
// sends: use the skill, loaded with dunctl skill show, for the text.
func TestSkillCommands_Invoke(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{
		&proto.Commands{Items: []proto.CommandSpec{{Name: "plan", Description: "the plan"}}},
		skillCatalog(
			proto.Skill{Name: "deploy", Description: "ship it", Source: "project"},
			proto.Skill{Name: "plan", Description: "a planning skill", Source: "user"},
			proto.Skill{Name: "mine", Description: "mine alone", Source: "project", UserOnly: true}),
	}
	sid := r.newSession()
	lastCommands(t, r, "deploy")
	for _, tc := range []struct{ line, want string }{
		{"/deploy to staging", harness.SkillUse("deploy", "to staging")},
		{"/skill plan the release", harness.SkillUse("plan", "the release")},
		{"/mine", harness.SkillUse("mine", "")},
	} {
		ch := r.prompt(sid, tc.line)
		c := r.d.next()
		u, ok := c.Payload.(*proto.User)
		if !ok || u.Content != tc.want {
			t.Fatalf("%s: sent %s %+v, want the user message %q", tc.line, c.Type, c.Payload, tc.want)
		}
		if !strings.Contains(u.Content, "dunctl skill show") {
			t.Errorf("%s: the message does not say how to load it: %q", tc.line, u.Content)
		}
		r.d.emit(&proto.UserEcho{ID: "m1", Content: u.Content}, &proto.Turn{Kind: "user"}, &proto.Done{})
		if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
			t.Fatalf("%s: %+v", tc.line, res)
		}
	}

	// /plan is still dun's command.
	ch := r.prompt(sid, "/plan")
	if c := r.d.next(); c.Type != "control" || c.Payload.(*proto.ControlCmd).Action != "plan" {
		t.Fatalf("/plan sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.ControlEvent{ID: "plan", Action: "", Message: "no plan"})
	waitPrompt(t, ch)

	// /skill drafts is the engine's.
	ch = r.prompt(sid, "/skill drafts")
	if c := r.d.next(); c.Type != "control" || c.Payload.(*proto.ControlCmd).Action != "skill drafts" {
		t.Fatalf("/skill drafts sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.ControlEvent{ID: "skilldrafts", Action: "", Message: "no drafts"})
	waitPrompt(t, ch)

	// /skill alone is the bridge's own answer: the list.
	r.ed.take()
	if res := waitPrompt(t, r.prompt(sid, "/skill")); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("/skill: %+v", res)
	}
	if said := r.ed.waitSaid(t, "deploy: ship it"); !strings.Contains(said, "mine: mine alone") {
		t.Errorf("/skill lists %q", said)
	}
}
