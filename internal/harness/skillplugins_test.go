package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/mcpmgr"
)

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Claude Code's installed plugins' skills are read, named <plugin>:<skill>
// with source "plugin <name>": skills/ and a manifest's extra path. A plugin
// enabledPlugins turns off, a project install of another project, and the
// marketplaces' catalogue are not; every SKILL.md not read says why, as do
// bad frontmatter and a name a later root wins.
func TestSkills_PluginsAndSkipped(t *testing.T) {
	home := t.TempDir()
	old := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = old })
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	proj := t.TempDir()
	plugins := filepath.Join(home, ".claude", "plugins")
	sup := filepath.Join(plugins, "cache", "mkt", "superpowers", "1.0")
	off := filepath.Join(plugins, "cache", "mkt", "noisy", "1.0")
	other := filepath.Join(plugins, "cache", "mkt", "elsewhere", "1.0")
	writeFile(t, filepath.Join(plugins, "installed_plugins.json"), `{"version":2,"plugins":{
		"superpowers@mkt":[{"scope":"user","installPath":"`+sup+`"}],
		"noisy@mkt":[{"scope":"user","installPath":"`+off+`"}],
		"elsewhere@mkt":[{"scope":"project","projectPath":"/some/other/project","installPath":"`+other+`"}]}}`)
	writeFile(t, filepath.Join(sup, ".claude-plugin", "plugin.json"), `{"name":"superpowers","skills":"./extra/one"}`)
	writeSkill(t, filepath.Join(sup, "skills"), "brainstorming", "---\nname: brainstorming\ndescription: think first\n---\nbody")
	writeSkill(t, filepath.Join(sup, "extra"), "one", "---\nname: one\ndescription: from the manifest\n---\n")
	writeSkill(t, filepath.Join(off, "skills"), "loud", "---\nname: loud\ndescription: off\n---\n")
	writeSkill(t, filepath.Join(other, "skills"), "far", "---\nname: far\ndescription: not here\n---\n")
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins":{"noisy@mkt":false,"superpowers@mkt":true}}`)
	writeSkill(t, filepath.Join(plugins, "marketplaces", "mkt", "plugins", "x", "skills"), "listed", "---\nname: listed\ndescription: a catalogue entry\n---\n")
	// Bad frontmatter, wrapped description, and a clash the project wins.
	writeSkill(t, filepath.Join(home, ".claude", "skills"), "nodesc", "---\nname: nodesc\n---\nx")
	writeSkill(t, filepath.Join(home, ".claude", "skills"), "plain", "no frontmatter at all")
	writeSkill(t, filepath.Join(home, ".claude", "skills"), "wrapped", "---\nname: wrapped\ndescription:\n  \"over two\n  lines\"\n---\n")
	writeSkill(t, filepath.Join(home, ".claude", "skills"), "deploy", "---\nname: deploy\ndescription: user's\n---\n")
	writeSkill(t, filepath.Join(proj, ".dun", "skills"), "deploy", "---\nname: deploy\ndescription: project's\n---\n")

	h := newNoteHarness(t)
	h.mgr, h.cfg.ConfigDir = mcpmgr.NewManager(), proj
	var got []string
	for _, s := range h.Skills() {
		got = append(got, s.Name+"="+s.Source)
	}
	want := "deploy=project,superpowers:brainstorming=plugin superpowers,superpowers:one=plugin superpowers,wrapped=user"
	if strings.Join(got, ",") != want {
		t.Fatalf("skills = %v\nwant %s", got, want)
	}
	var why []string
	for _, s := range h.SkippedSkills() {
		why = append(why, s.String())
	}
	all := strings.Join(why, "\n")
	for _, w := range []string{
		"noisy:loud · plugin noisy: plugin noisy is disabled (enabledPlugins in ~/.claude/settings.json)",
		"nodesc · user ~/.claude/skills: bad frontmatter: no description",
		"plain · user ~/.claude/skills: bad frontmatter: no --- block",
		"deploy · user ~/.claude/skills: name clash: project .dun/skills has a skill named deploy too, and wins",
		"1 SKILL.md in Claude Code's plugin marketplaces: a catalogue, not installed",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("skipped lacks %q:\n%s", w, all)
		}
	}
	if strings.Contains(all, "far") {
		t.Errorf("another project's install is not this one's to report:\n%s", all)
	}
	if out := h.skillLsAll(); !strings.Contains(out, "superpowers:brainstorming: on · plugin superpowers") || !strings.Contains(out, "Skipped (5):") {
		t.Errorf("ls --all:\n%s", out)
	}
}

// A repository's top-level skills/ is read only when its AGENTS.md or
// CLAUDE.md names it (llama.cpp: "reusable task workflows live in the
// [skills/](skills/) directory").
func TestSkills_RepoSkillsByRules(t *testing.T) {
	home := t.TempDir()
	old := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = old })
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	proj := t.TempDir()
	writeSkill(t, filepath.Join(proj, "skills"), "slice-model", "---\nname: slice-model\ndescription: a small slice\n---\n")
	h := newNoteHarness(t)
	h.mgr, h.cfg.ConfigDir = mcpmgr.NewManager(), proj
	if n := len(h.Skills()); n != 0 {
		t.Fatalf("skills/ read with no rules naming it: %d", n)
	}
	writeFile(t, filepath.Join(proj, "AGENTS.md"), "Skills: reusable task workflows live in the [skills/](skills/) directory.\n")
	s := h.Skills()
	if len(s) != 1 || s[0].Name != "slice-model" || s[0].Root != "project skills/ (named in AGENTS.md)" {
		t.Fatalf("skills = %+v", s)
	}
	writeFile(t, filepath.Join(proj, "AGENTS.md"), "See .claude/skills/ for ours.\n")
	if n := len(h.Skills()); n != 0 {
		t.Errorf("a path ending in skills/ is not the repo's skills/: %d", n)
	}
}
