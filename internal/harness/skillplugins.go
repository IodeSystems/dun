package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/iodesystems/dun/internal/project"
)

// Claude Code's plugins' skills, and a repository's own skills/ (Carl
// 2026-12-15: "I have some skills and was unable to load them in the
// agent"; docs/sessions.md "Skills").
//
// A plugin is read as Claude Code reads it, read-only: installed means an
// entry in ~/.claude/plugins/installed_plugins.json (version 1, one entry
// per plugin, or version 2, a list of installs each with a scope; a project
// or local install counts only in its own project), and enabled unless an
// enabledPlugins entry says false: the user's ~/.claude/settings.json, then
// the project's .claude/settings.json and .claude/settings.local.json, the
// later winning. Its skills are <installPath>/skills/*/SKILL.md and the
// paths its .claude-plugin/plugin.json "skills" names (a directory of
// skills or one skill's directory). Each is named <plugin>:<skill>, as
// Claude Code names them, so a plugin's skill never takes a user's name.
// A marketplace's clone under ~/.claude/plugins/marketplaces is a
// catalogue, not an install, and is not read.

// pluginSkillRoots is the installed plugins' skill roots, and a skipped
// entry for each SKILL.md of a disabled plugin.
func pluginSkillRoots(home, projectDir string) ([]skillRoot, []SkippedSkill) {
	if home == "" {
		return nil, nil
	}
	var roots []skillRoot
	var skipped []SkippedSkill
	for _, p := range installedPlugins(home, projectDir) {
		var rs []skillRoot
		for _, d := range p.skillDirs() {
			rs = append(rs, skillRoot{dir: d.dir, only: d.only, source: "plugin " + p.name, prefix: p.name + ":", label: "plugin " + p.name})
		}
		if p.enabled {
			roots = append(roots, rs...)
			continue
		}
		for _, r := range rs {
			for _, md := range rootSkillFiles(r) {
				skipped = append(skipped, SkippedSkill{Path: md, Root: r.label,
					Name: p.name + ":" + filepath.Base(filepath.Dir(md)),
					Why:  "plugin " + p.name + " is disabled (" + p.why + ")"})
			}
		}
	}
	return roots, skipped
}

// claudePlugin is one installed plugin: key is its name@marketplace.
type claudePlugin struct {
	key, name, dir string
	enabled        bool
	why            string // the settings file that turned it off
}

// installedPlugins reads installed_plugins.json and the enabledPlugins
// settings, sorted by key.
func installedPlugins(home, projectDir string) []claudePlugin {
	b, err := os.ReadFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"))
	if err != nil {
		return nil
	}
	var f struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(b, &f) != nil {
		return nil
	}
	type install struct {
		Scope       string `json:"scope"`
		InstallPath string `json:"installPath"`
		ProjectPath string `json:"projectPath"`
	}
	proj := ""
	if projectDir != "" {
		proj = project.RealPath(projectDir)
	}
	enabled, why := enabledPlugins(home, projectDir)
	var out []claudePlugin
	for key, raw := range f.Plugins {
		var list []install
		if json.Unmarshal(raw, &list) != nil {
			var one install
			if json.Unmarshal(raw, &one) != nil {
				continue
			}
			list = []install{one}
		}
		dir := ""
		for _, in := range list {
			switch in.Scope {
			case "project", "local":
				if proj == "" || in.ProjectPath == "" || project.RealPath(in.ProjectPath) != proj {
					continue
				}
			}
			if in.InstallPath != "" {
				dir = in.InstallPath
				break
			}
		}
		if dir == "" {
			continue
		}
		p := claudePlugin{key: key, name: pluginName(key, dir), dir: dir, enabled: true}
		if on, ok := enabled[key]; ok && !on {
			p.enabled, p.why = false, "enabledPlugins in "+why[key]
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// enabledPlugins is the enabledPlugins switches, later files winning, and
// the file that set each.
func enabledPlugins(home, projectDir string) (map[string]bool, map[string]string) {
	on, from := map[string]bool{}, map[string]string{}
	files := []string{filepath.Join(home, ".claude", "settings.json")}
	if projectDir != "" {
		files = append(files, filepath.Join(projectDir, ".claude", "settings.json"), filepath.Join(projectDir, ".claude", "settings.local.json"))
	}
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var s struct {
			EnabledPlugins map[string]bool `json:"enabledPlugins"`
		}
		if json.Unmarshal(b, &s) != nil {
			continue
		}
		for k, v := range s.EnabledPlugins {
			on[k], from[k] = v, tildePath(p, home)
		}
	}
	return on, from
}

// pluginName is the manifest's name, else the key's part before @.
func pluginName(key, dir string) string {
	if b, err := os.ReadFile(filepath.Join(dir, ".claude-plugin", "plugin.json")); err == nil {
		var m struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(b, &m) == nil && strings.TrimSpace(m.Name) != "" {
			return strings.TrimSpace(m.Name)
		}
	}
	name, _, _ := strings.Cut(key, "@")
	return name
}

// skillDirs is the plugin's skill roots: skills/, then each path the
// manifest's "skills" names (a string or a list), inside the plugin.
func (p claudePlugin) skillDirs() []struct{ dir, only string } {
	out := []struct{ dir, only string }{{dir: filepath.Join(p.dir, "skills")}}
	b, err := os.ReadFile(filepath.Join(p.dir, ".claude-plugin", "plugin.json"))
	if err != nil {
		return out
	}
	var m struct {
		Skills json.RawMessage `json:"skills"`
	}
	if json.Unmarshal(b, &m) != nil || len(m.Skills) == 0 {
		return out
	}
	var paths []string
	if json.Unmarshal(m.Skills, &paths) != nil {
		var one string
		if json.Unmarshal(m.Skills, &one) != nil {
			return out
		}
		paths = []string{one}
	}
	for _, rel := range paths {
		d := filepath.Join(p.dir, filepath.Clean("/"+rel))
		if d == out[0].dir {
			continue
		}
		if _, err := os.Stat(filepath.Join(d, "SKILL.md")); err == nil {
			out = append(out, struct{ dir, only string }{filepath.Dir(d), filepath.Base(d)})
			continue
		}
		out = append(out, struct{ dir, only string }{dir: d})
	}
	return out
}

// marketplaceSkills counts the SKILL.md files in the marketplaces' clones:
// what a person sees under ~/.claude/plugins and may take for installed.
func marketplaceSkills(home string) (string, int) {
	dir := filepath.Join(home, ".claude", "plugins", "marketplaces")
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "SKILL.md" {
			n++
		}
		return nil
	})
	return dir, n
}

// repoSkillsRef finds a root rules file naming the repository's skills/
// directory: "[skills/](skills/)", "skills/<name>/SKILL.md", "the skills/
// directory". llama.cpp's AGENTS.md: "reusable task workflows live in the
// [skills/](skills/) directory".
var repoSkillsRef = regexp.MustCompile(`(^|[\s(\[` + "`" + `"'])(\./)?skills/`)

// repoSkillsRoot is <workspace>/skills when the workspace's root AGENTS.md
// or CLAUDE.md names it, and which file does; ok false otherwise. Not every
// repository's skills/ is the Agent Skills layout, so the project's own
// rules saying so is the convention (no other was found: Claude Code reads
// .claude/skills, and a plugin its own skills/).
func repoSkillsRoot(projectDir string) (skillRoot, bool) {
	if projectDir == "" {
		return skillRoot{}, false
	}
	dir := filepath.Join(projectDir, "skills")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return skillRoot{}, false
	}
	for _, names := range rulesRoots {
		for _, n := range names {
			b, err := os.ReadFile(filepath.Join(projectDir, n))
			if err != nil {
				continue
			}
			if repoSkillsRef.Match(b) {
				return skillRoot{dir: dir, source: "project", label: "project skills/ (named in " + n + ")"}, true
			}
			break
		}
	}
	return skillRoot{}, false
}

// rootSkillFiles is every <dir>/*/SKILL.md of a root (only the one skill
// for a root with only set).
func rootSkillFiles(r skillRoot) []string {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if r.only != "" && e.Name() != r.only {
			continue
		}
		p := filepath.Join(r.dir, e.Name(), "SKILL.md")
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// tildePath writes a path under home as ~/….
func tildePath(p, home string) string {
	if home != "" {
		if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.Join("~", rel)
		}
	}
	return p
}

// SkippedSkill is a SKILL.md that is not a skill in this session, and why:
// its frontmatter, a name another root has and wins, a disabled plugin.
type SkippedSkill struct {
	Name string `json:"name,omitempty"`
	Path string `json:"path"`
	Root string `json:"root,omitempty"`
	Why  string `json:"why"`
}

// String is one line: the name or path, where, why.
func (s SkippedSkill) String() string {
	what := s.Name
	if what == "" {
		what = s.Path
	}
	if s.Root != "" {
		what += " · " + s.Root
	}
	return fmt.Sprintf("%s: %s", what, s.Why)
}
