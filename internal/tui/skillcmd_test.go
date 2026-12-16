package tui

import (
	"strings"
	"testing"
)

// Each skill that is on is /<name> (Carl 2026-12-15: "/skill blah should
// be /blah"): typed whole it runs the skill's turn; the palette lists it
// once a letter is typed, a plugin's by the part after its colon too; a
// prefix is never taken for it, so /re stays /resume's; a name a command
// has keeps the command; a skill that is off is no command.
func TestSkillCmd_SlashName(t *testing.T) {
	m, buf := skillModel(t, 0)
	m.skills = []catalogSkill{
		{Name: "review-pr", Description: "review a pull request"},
		{Name: "superpowers:brainstorming", Description: "think first", Source: "plugin superpowers"},
		{Name: "help", Description: "a skill named like a command"},
		{Name: "quiet", Description: "off", Off: true},
	}
	cmds := m.skillCmds()
	if !cmds["review-pr"] || !cmds["superpowers:brainstorming"] || cmds["help"] || cmds["quiet"] {
		t.Fatalf("skill commands: %v", cmds)
	}
	m.runSlash("/review-pr the open one")
	if !strings.Contains(buf.String(), "Use the skill review-pr") || !strings.Contains(buf.String(), "the open one") {
		t.Fatalf("/review-pr: %s", buf.String())
	}
	buf.Reset()
	m.runSlash("/superpowers:brainstorming")
	if !strings.Contains(buf.String(), "Use the skill superpowers:brainstorming") {
		t.Errorf("a plugin skill: %s", buf.String())
	}
	buf.Reset()
	m.runSlash("/review")
	if strings.Contains(buf.String(), "Use the skill") {
		t.Errorf("a prefix ran the skill: %s", buf.String())
	}

	names := func(in string) []string {
		m.input.Reset()
		m = typeStr(m, in)
		var out []string
		for _, c := range m.paletteMatches() {
			out = append(out, c.Name)
		}
		return out
	}
	for _, n := range names("/") {
		if n == "review-pr" {
			t.Errorf("bare / lists the skills: %v", names("/"))
		}
	}
	if got := names("/revi"); !strings.Contains(strings.Join(got, ","), "review-pr") {
		t.Errorf("/revi: %v", got)
	}
	if got := names("/brain"); strings.Join(got, ",") != "superpowers:brainstorming" {
		t.Errorf("/brain: %v", got)
	}

	// /skill <name> still runs one, and a skill that is off says so.
	buf.Reset()
	skillSlash(&m, []string{"help", "now"})
	if !strings.Contains(buf.String(), "Use the skill help") {
		t.Errorf("/skill help: %s", buf.String())
	}
	buf.Reset()
	skillSlash(&m, []string{"quiet"})
	if buf.Len() != 0 || !strings.Contains(lastText(m), "skill quiet is off") {
		t.Errorf("/skill quiet: %s / %s", buf.String(), lastText(m))
	}
}

// A skill worn or taken off is a dim line in the transcript.
func TestSkillCmd_WornNote(t *testing.T) {
	m, _ := skillModel(t, 0)
	nm, _ := m.Update(evMsg{"type": "notification", "kind": "skill", "text": "wearing the skill tdd: in the instructions until dunctl skill drop tdd"})
	m = nm.(tuiModel)
	if v := lastText(m); !strings.Contains(v, "◆ wearing the skill tdd") {
		t.Errorf("line: %q", v)
	}
}

// /skill drop <name> is the engine's (cmd/dun/skillcmd.go): the TUI sends
// it as the skill control; its completion offers the worn skills only.
func TestSkillCmd_Drop(t *testing.T) {
	m, buf := skillModel(t, 0)
	m.skills = []catalogSkill{
		{Name: "tdd", Description: "test first", Worn: true},
		{Name: "review", Description: "review a diff"},
	}
	skillSlash(&m, []string{"drop", "tdd"})
	if got := buf.String(); !strings.Contains(got, `"skill"`) || !strings.Contains(got, `"drop tdd"`) || strings.Contains(got, "Use the skill") {
		t.Errorf("/skill drop tdd sent %s", got)
	}
	l := skillChoices(&m, "drop ")
	if l == nil || len(l.choices) != 1 || l.choices[0].value != "drop tdd" {
		t.Fatalf("completion: %+v", l)
	}
	if got := argFilled("skill", l.choices[0].value); got != "/skill drop tdd " {
		t.Errorf("filled: %q", got)
	}
}
