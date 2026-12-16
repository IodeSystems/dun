package acp

import (
	"slices"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Skills as the editor's commands (docs/acp.md "Skills"). dun's engine
// sends its skills in the catalog event, which the engine's command list
// does not carry; the TUI offers each as /<name> too (tui/catalog.go). Here each
// skill that is on is a command of its own, /<name>, beside dun's: chosen,
// it sends the turn the TUI's /skill <name> [text] sends (harness.SkillUse),
// so the model loads it with `dunctl skill show <name>`. A skill whose name
// a dun command already has keeps the dun command on the bare name and is
// offered as "skill <name>". /skill <name> [text] for a skill that is on is
// the bridge's too; the rest of /skill is the engine's since 2026-12-09
// (cmd/dun/skillcmd.go): the list, on|off|unset and mode, the drafts. The
// editor is offered the engine's /skill, once. With an older engine, whose
// list has no /skill, the bridge offers its own: alone it lists the skills,
// and drafts|show|approve|reject go to the engine.

// skillDraftVerbs are /skill's words the engine carries out
// (cmd/dun/commands.go routeSlash).
var skillDraftVerbs = []string{"drafts", "show", "approve", "reject"}

// onCatalog keeps the skills that are on and offers them again when the
// set changed.
func (s *session) onCatalog(c *proto.Catalog) {
	var on []proto.Skill
	for _, k := range c.Skills {
		if !k.Off {
			on = append(on, k)
		}
	}
	s.mu.Lock()
	same := slices.Equal(on, s.skills)
	s.skills = on
	s.mu.Unlock()
	if !same {
		s.sendCommands()
	}
}

// sendCommands sends the editor dun's commands and the skills' as one list.
func (s *session) sendCommands() {
	s.mu.Lock()
	c, dund, skills := s.cmds, s.dundCmds, s.skills
	s.mu.Unlock()
	if c == nil {
		c = &proto.Commands{}
	}
	s.update(sdk.SessionUpdate{AvailableCommandsUpdate: &sdk.SessionAvailableCommandsUpdate{AvailableCommands: commandList(c, dund, skills)}})
}

// commandList is the engine's commands, then dund's own whose names the
// engine's do not take (dundcmd.go), then /skill and each skill's.
func commandList(c *proto.Commands, dund []proto.CommandSpec, skills []proto.Skill) []sdk.AvailableCommand {
	out := availableCommands(c)
	if len(dund) > 0 {
		have := map[string]bool{}
		for _, ac := range out {
			have[strings.ToLower(ac.Name)] = true
		}
		for _, ac := range availableCommands(&proto.Commands{Items: dund}) {
			if !have[strings.ToLower(ac.Name)] {
				out = append(out, ac)
			}
		}
	}
	if len(skills) == 0 {
		return out
	}
	taken := map[string]bool{}
	for _, ac := range out {
		taken[strings.ToLower(ac.Name)] = true
	}
	hint := func(h string) *sdk.AvailableCommandInput {
		return &sdk.AvailableCommandInput{Unstructured: &sdk.UnstructuredCommandInput{Hint: h}}
	}
	// The engine's /skill (since 2026-12-09) is the one /skill; an older
	// engine's list has none, and the bridge offers its own.
	engineSkill := taken["skill"]
	if !engineSkill {
		out = append(out, sdk.AvailableCommand{Name: "skill", Input: hint("<name> [text]"),
			Description: "use a skill: /skill <name> [what for]; alone, lists them"})
		taken["skill"] = true
	}
	for _, k := range skills {
		name := k.Name
		if taken[strings.ToLower(name)] {
			name = "skill " + k.Name
		}
		d := k.Description
		if k.UserOnly {
			d += " (a skill only you start)"
		}
		switch {
		case k.Worn && engineSkill:
			// The person takes it off with the engine's /skill drop
			// (cmd/dun/skillcmd.go): said where the editor shows the skill.
			d = "(worn; /skill drop " + k.Name + " takes it off) " + d
		case k.Worn:
			d = "(worn) " + d
		}
		out = append(out, sdk.AvailableCommand{Name: name, Description: d, Input: hint("[what for]")})
	}
	return out
}

// skillPrompt reads a prompt as a skill's command. use is the message to
// send for /<skill> [text] or /skill <skill> [text]; reply is an answer the
// bridge gives itself (the list, a name it does not know); cmd: the line
// is the engine's /skill (the drafts). All empty: not a skill's.
func (s *session) skillPrompt(text string) (use, reply string, cmd bool) {
	line, ok := strings.CutPrefix(strings.TrimSpace(text), "/")
	if !ok {
		return "", "", false
	}
	name, rest, _ := strings.Cut(line, " ")
	s.mu.Lock()
	skills := s.skills
	dun := s.commands[strings.ToLower(name)] || s.dundNamed(name)
	s.mu.Unlock()
	known := func(n string) bool {
		return slices.ContainsFunc(skills, func(k proto.Skill) bool { return k.Name == n })
	}
	if name != "skill" {
		if !dun && known(name) {
			return harness.SkillUse(name, rest), "", false
		}
		return "", "", false
	}
	arg, more, _ := strings.Cut(strings.TrimSpace(rest), " ")
	switch {
	case arg != "" && known(arg):
		// A skill that is on is used here, the engine's /skill or not: the
		// turn starts as the prompt's own (the engine would send it back
		// as a prompt event, which is a client's to send).
		return harness.SkillUse(arg, more), "", false
	case dun:
		// The engine's /skill (since 2026-12-09): the list, the switches,
		// the drafts, a skill that is off or part of a name.
		return "", "", false
	case slices.Contains(skillDraftVerbs, arg):
		return "", "", true
	case arg == "" || arg == "list" || arg == "info":
		return "", skillListing(skills), false
	}
	return "", "no skill " + arg + " is on in this session (/skill lists them; the TUI's /skill turns one on)", false
}

// skillListing is bare /skill's answer.
func skillListing(skills []proto.Skill) string {
	if len(skills) == 0 {
		return "no skills — add <name>/SKILL.md under ~/.dun/skills or .dun/skills (Claude Code's ~/.claude/skills is read too)"
	}
	var b strings.Builder
	b.WriteString("skills (/<name> [what for] or /skill <name> [what for] uses one):\n")
	for _, k := range skills {
		b.WriteString("- " + k.Name + ": " + k.Description)
		if k.UserOnly {
			b.WriteString(" (only you start it)")
		}
		if k.Worn {
			b.WriteString(" (worn: in the agent's instructions)")
		}
		b.WriteString("\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// answered is a prompt the bridge answers itself: msg as the agent's text,
// the turn ended.
func (s *session) answered(msg string) *prompt {
	s.text(slashText(msg))
	p := &prompt{done: make(chan outcome, 1)}
	p.resolve(outcome{stop: sdk.StopReasonEndTurn})
	return p
}
