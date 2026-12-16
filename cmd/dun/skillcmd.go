package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/textfmt"
)

// /skill for a client with no TUI (an ACP editor, dun-acp), Carl
// 2026-12-09: bare (or list, info), every skill with its switch, source,
// cost and the mode, as text; on|off|unset <name|glob> [--scope] and mode
// <mode|unset> [--scope], the skill switches the TUI's list changes
// (switchesengine.go); <name> [text], the turn that uses it
// (harness.SkillUse), sent back as a prompt event for the client to send
// as the person's message, as an MCP prompt is; drop <name>, the person
// takes off a skill the agent wears (harness.DropSkill). drafts, show, approve and
// reject are the drafts' (skilldrafts, routeSlash). The TUI keeps its list
// and its own /skill <name>.

// skillVerbs are /skill's switch words, unless a skill has the name.
var skillVerbs = []string{"on", "off", "unset", "mode"}

// skillListMax is how many skills the bare /skill names; more are counted.
const skillListMax = 60

// skippedTextMax is how many skipped SKILL.md files it names.
const skippedTextMax = 20

// skillControl answers the engine's "skill" control: msg is the answer;
// use, when not "", is the message that uses a skill (msg is then "");
// changed: a switch or the mode changed.
func skillControl(h *harness.Harness, action string) (msg, use string, changed bool) {
	v, _ := h.SwitchView("skills")
	has := func(n string) bool {
		return slices.ContainsFunc(v.Items, func(it harness.SwitchState) bool { return it.Name == n })
	}
	f := strings.Fields(action)
	if len(f) == 0 || len(f) == 1 && (f[0] == "list" || f[0] == "info") && !has(f[0]) {
		return skillsText(v, h.WornSkills(), h.SkippedSkills()), "", false
	}
	// drop <name>: the person takes off a skill the agent wears
	// (harness.DropSkill); the catalog's worn marks follow.
	if strings.EqualFold(f[0], "drop") && !has(f[0]) {
		name := ""
		if len(f) > 1 {
			name = f[1]
		}
		out, err := h.DropSkill(name)
		if err != nil {
			return "skill: " + err.Error(), "", false
		}
		return out, "", true
	}
	if verb := strings.ToLower(f[0]); slices.Contains(skillVerbs, verb) && !has(f[0]) {
		if len(f) < 2 {
			return skillUsage, "", false
		}
		args := append([]string{verb}, f[1:]...)
		for i, a := range args {
			if strings.HasPrefix(a, "-") || i > 0 && verb == "mode" {
				args[i] = strings.ToLower(a) // a scope flag, a mode; a name keeps its case
			}
		}
		out, err := switchOp(h, "skills", args)
		if err != nil {
			return "skill: " + err.Error(), "", false
		}
		return out, "", true
	}
	name, text := f[0], ""
	if _, rest := textfmt.CutFields(strings.TrimSpace(action), 1); rest != "" {
		text = rest
	}
	i := slices.IndexFunc(v.Items, func(it harness.SwitchState) bool { return it.Name == name })
	if i < 0 {
		// Part of a name: one match is that skill; more are listed.
		var ms []harness.SwitchState
		for _, it := range v.Items {
			if strings.Contains(strings.ToLower(it.Name), strings.ToLower(name)) {
				ms = append(ms, it)
			}
		}
		switch len(ms) {
		case 0:
			return "no skill matches " + name + " — /skill lists them", "", false
		case 1:
			i = slices.IndexFunc(v.Items, func(it harness.SwitchState) bool { return it.Name == ms[0].Name })
		default:
			var b strings.Builder
			fmt.Fprintf(&b, "%d skills match %q:", len(ms), name)
			for _, it := range ms {
				b.WriteString("\n  " + skillRow(it))
			}
			b.WriteString("\n/skill <name> [text] uses one")
			return b.String(), "", false
		}
	}
	it := v.Items[i]
	if !it.On {
		return "skill " + it.Name + " is off in this session — /skill on " + it.Name + " (--project or --global to keep it on)", "", false
	}
	return "", harness.SkillUse(it.Name, text), false
}

// skillUsage is /skill's usage line, the engine's.
const skillUsage = "usage: /skill [<name> [text] | drop <name> | on|off|unset <name|glob> [--global|--project|--session] | mode listed|surfaced|unset [--global|--project|--session] | drafts | show|approve|reject <draft> [--global]]"

// skillsText is the bare /skill: the count on, the mode and where it came
// from, then each skill (worn: the ones the session wears), then the
// SKILL.md files skipped and why.
func skillsText(v harness.SwitchView, worn []string, skipped []harness.SkippedSkill) string {
	if len(v.Items) == 0 {
		msg := "no skills — add <name>/SKILL.md under ~/.dun/skills or .dun/skills (Claude Code's ~/.claude/skills and its installed plugins are read too)"
		for _, l := range harness.SkippedLines(skipped, skippedTextMax) {
			msg += "\n" + l
		}
		return msg
	}
	on, tok := 0, 0
	for _, it := range v.Items {
		if it.On {
			on++
			tok += it.Tokens
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "skills · %d of %d on · mode %s", on, len(v.Items), v.Mode)
	if v.ModeFrom != "" {
		b.WriteString(" (" + v.ModeFrom + ")")
	}
	if tok > 0 {
		b.WriteString(" · the list costs ~" + numfmt.TokN(tok) + " tokens in every request")
	}
	for i, it := range v.Items {
		if i == skillListMax {
			fmt.Fprintf(&b, "\n  … %d more — /skill <part of a name> lists the matches", len(v.Items)-i)
			break
		}
		b.WriteString("\n  " + skillRow(it))
		if slices.Contains(worn, it.Name) {
			b.WriteString(" · worn")
		}
	}
	for _, l := range harness.SkippedLines(skipped, skippedTextMax) {
		b.WriteString("\n" + l)
	}
	if len(worn) > 0 {
		b.WriteString("\nworn: " + strings.Join(worn, ", ") + " — in the agent's instructions until /skill drop <name>")
	}
	b.WriteString("\n/<name> [text] or /skill <name> [text] uses one · drop <name> takes off a worn one · on|off|unset <name|glob> [--global|--project|--session] · mode listed|surfaced|unset [--scope] · drafts")
	return b.String()
}

// skillRow is one skill: on or off (and the scope that decided it), the
// name, the source and the description.
func skillRow(it harness.SwitchState) string {
	state := "off"
	if it.On {
		state = "on "
	}
	from := ""
	if it.From != "" {
		from = " (" + it.From + ")"
	}
	row := state + " " + it.Name + from + " · " + it.Source
	if it.Description != "" {
		row += " — " + textfmt.Clip(textfmt.OneLine(it.Description), 160)
	}
	return row
}
