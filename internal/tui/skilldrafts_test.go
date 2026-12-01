package tui

import "testing"

// /skill drafts|show|approve|reject go to the engine's drafts, unless a
// skill has that name: then /skill <name> runs it.
func TestSkillDraftVerb(t *testing.T) {
	none := []catalogSkill{{Name: "deploy"}}
	for _, v := range []string{"drafts", "show", "approve", "reject"} {
		if !skillDraftVerb(none, v) {
			t.Errorf("%s: not a drafts verb", v)
		}
	}
	if skillDraftVerb(none, "deploy") || skillDraftVerb(append(none, catalogSkill{Name: "show"}), "show") {
		t.Error("a skill's name taken as a drafts verb")
	}
}
