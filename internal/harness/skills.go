package harness

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/frontmatter"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/project"
)

// Skills — instructions for one kind of task, loaded when the task comes up.
//
// The format is Agent Skills, the one Claude Code reads: a directory holding
// SKILL.md, whose YAML frontmatter has a name and a description, whose body
// is the instructions, and which may mention other files in the directory.
// Only the name and description ride every request (in the skill tool's
// description);
// the body costs tokens only once the model calls skill for it. That split is
// the point — a skill library can be large without the prompt being large.
//
// Sources, lowest first; a later one wins on a name it shares with an earlier:
//
//	~/.claude/skills/*/SKILL.md      the user's Claude Code skills
//	Claude Code plugins              <plugin>:<skill>, installed and enabled (skillplugins.go)
//	$DUN_HOME/skills/*/SKILL.md      the user's dun skills
//	extensions' skills directories
//	MCP servers                      a resource skill://… or …/SKILL.md
//	<project>/skills/…               only when its AGENTS.md or CLAUDE.md names skills/
//	<project>/.claude/skills/…       the project's, Claude Code layout
//	<project>/.dun/skills/…          the project's, dun layout
//
// A skill whose frontmatter says disable-model-invocation: true is the user's
// to invoke (/<name>, /skill <name>) and is not offered to the model. A
// SKILL.md that is not a skill here says why (SkippedSkills).

type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Source is where it came from: "user", "project", "plugin <name>",
	// "extension <id>" or "mcp:<server>".
	Source string `json:"source"`
	// Dir is a local skill's directory. Server and URI locate an MCP one;
	// Files are the other resources under the same prefix.
	Dir      string   `json:"-"`
	Server   string   `json:"-"`
	URI      string   `json:"-"`
	Files    []string `json:"-"`
	UserOnly bool     `json:"userOnly,omitempty"`
	// Root names the root a skill was loaded from, for a person reading
	// where a surfaced skill came from (skillRootLabel).
	Root string `json:"-"`
}

const (
	skillDescMax   = 120 // a description's share of the tool description
	skillListMax   = 80  // skills listed in the system prompt
	skillBodyMax   = 64 << 10
	skillResPrefix = "skill://"
)

// userHomeDir finds ~/.claude/skills; a variable so tests can keep a user's
// own skills out of them.
var userHomeDir = os.UserHomeDir

// skillRoot is a directory of skills: dir/*/SKILL.md (only: that one
// skill). source is the skills' Source; prefix goes before each name (a
// plugin's "<plugin>:"); label names the root for a person (skillRootLabel).
type skillRoot struct {
	dir, source, prefix, label, only string
}

// skillDirs lists the local skill roots, lowest precedence first: the
// user's (with the installed plugins'), then the project's.
func skillDirs(projectDir string) (user, proj []skillRoot) {
	home, _ := userHomeDir()
	if home != "" {
		user = append(user, skillRoot{dir: filepath.Join(home, ".claude", "skills"), source: "user"})
		plugins, _ := pluginSkillRoots(home, projectDir)
		user = append(user, plugins...)
	}
	user = append(user, skillRoot{dir: filepath.Join(filepath.Dir(SessionsDir()), "skills"), source: "user"})
	if projectDir != "" {
		if r, ok := repoSkillsRoot(projectDir); ok {
			proj = append(proj, r)
		}
		proj = append(proj,
			skillRoot{dir: filepath.Join(projectDir, ".claude", "skills"), source: "project"},
			skillRoot{dir: filepath.Join(projectDir, project.DunDir, "skills"), source: "project"})
	}
	return user, proj
}

// withSynced adds, before each root, the buckets Claude syncs skills into:
// <root>/synced/<bucket>/<name>/SKILL.md (claude.ai's skills, USER
// 2026-10-22). A skill directly in the root wins over a synced one of the
// same name.
func withSynced(roots []skillRoot) []skillRoot {
	var out []skillRoot
	for _, r := range roots {
		if r.only == "" {
			buckets, _ := os.ReadDir(filepath.Join(r.dir, "synced"))
			for _, b := range buckets {
				d := filepath.Join(r.dir, "synced", b.Name())
				if st, err := os.Stat(d); err == nil && st.IsDir() {
					out = append(out, skillRoot{dir: d, source: r.source, prefix: r.prefix})
				}
			}
		}
		out = append(out, r)
	}
	return out
}

// skillRootLabel names a skill root for a person: the user's
// ~/.claude/skills, a claude.ai sync bucket under a root, the dun user
// skills, a plugin's, the project's, or an extension's.
func skillRootLabel(r skillRoot) string {
	dir, source := r.dir, r.source
	if r.label != "" {
		return r.label
	}
	if filepath.Base(filepath.Dir(dir)) == "synced" {
		return "claude.ai sync (synced/" + filepath.Base(dir) + ")"
	}
	switch {
	case strings.HasPrefix(source, "extension "), strings.HasPrefix(source, "plugin "):
		return source
	case source == "project":
		return "project " + filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir))
	}
	if home, _ := userHomeDir(); home != "" && dir == filepath.Join(home, ".claude", "skills") {
		return "user ~/.claude/skills"
	}
	if dir == filepath.Join(filepath.Dir(SessionsDir()), "skills") {
		return "dun user skills"
	}
	return source
}

// loadLocalSkills reads every */SKILL.md under the roots, and under their
// synced buckets; a SKILL.md that is no skill is skipped, with why.
func loadLocalSkills(roots []skillRoot) ([]Skill, []SkippedSkill) {
	var out []Skill
	var skipped []SkippedSkill
	for _, r := range withSynced(roots) {
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		label := skillRootLabel(r)
		for _, e := range entries {
			if r.only != "" && e.Name() != r.only {
				continue
			}
			dir := filepath.Join(r.dir, e.Name())
			if st, err := os.Stat(dir); err != nil || !st.IsDir() { // follows symlinks
				continue
			}
			md := filepath.Join(dir, "SKILL.md")
			b, err := os.ReadFile(md)
			if errors.Is(err, fs.ErrNotExist) {
				continue // not a skill's directory
			}
			if err != nil {
				skipped = append(skipped, SkippedSkill{Name: r.prefix + e.Name(), Path: md, Root: label, Why: "unreadable: " + err.Error()})
				continue
			}
			s, why := parseSkillWhy(string(b), e.Name())
			if why != "" {
				skipped = append(skipped, SkippedSkill{Name: r.prefix + s.Name, Path: md, Root: label, Why: why})
				continue
			}
			s.Name = r.prefix + s.Name
			s.Source, s.Dir, s.Root = r.source, dir, label
			out = append(out, s)
		}
	}
	return out, skipped
}

// parseSkill reads a SKILL.md's frontmatter. fallback names a skill whose
// frontmatter has no name. A skill with no description is not usable — the
// model could not tell when to load it — and is dropped.
func parseSkill(text, fallback string) (Skill, bool) {
	s, why := parseSkillWhy(text, fallback)
	return s, why == ""
}

// parseSkillWhy is parseSkill, with why a SKILL.md is no skill ("" it is).
func parseSkillWhy(text, fallback string) (Skill, string) {
	meta, _ := frontmatter.Split(text)
	s := Skill{Name: firstNonEmptyStr(meta["name"], fallback), Description: meta["description"]}
	s.UserOnly = strings.EqualFold(meta["disable-model-invocation"], "true")
	s.Name = strings.TrimSpace(s.Name)
	s.Description = strings.Join(strings.Fields(s.Description), " ")
	switch {
	case len(meta) == 0:
		return s, "bad frontmatter: no --- block with a name and a description at the top"
	case s.Name == "":
		return s, "bad frontmatter: no name"
	case s.Description == "":
		return s, "bad frontmatter: no description (the model could not tell when to use it)"
	}
	return s, ""
}

// isSkillResource reports whether an MCP resource is a skill's SKILL.md.
func isSkillResource(r mcpmgr.Resource) bool {
	return path.Base(r.URI) == "SKILL.md" && (strings.HasPrefix(r.URI, skillResPrefix) || strings.Contains(r.URI, "/skills/"))
}

// uriDir is a URI up to its last slash. Not path.Dir: that would clean
// "skill://x" to "skill:/x".
func uriDir(u string) string {
	if i := strings.LastIndex(u, "/"); i >= 0 {
		return u[:i]
	}
	return u
}

// isSkillFile reports whether a resource belongs to a skill's directory: a
// skill:// resource, or any file next to a SKILL.md — these are not docs.
func isSkillFile(r mcpmgr.Resource) bool {
	return strings.HasPrefix(r.URI, skillResPrefix) || isSkillResource(r)
}

// discoverMCPSkills reads the SKILL.md resources among rs.
func discoverMCPSkills(ctx context.Context, rr resourceReader, id string, rs []mcpmgr.Resource) []Skill {
	out, _ := discoverMCPSkillsWhy(ctx, rr, id, rs)
	return out
}

// discoverMCPSkillsWhy is discoverMCPSkills, and the SKILL.md resources
// that are no skill, with why.
func discoverMCPSkillsWhy(ctx context.Context, rr resourceReader, id string, rs []mcpmgr.Resource) ([]Skill, []SkippedSkill) {
	var out []Skill
	var skipped []SkippedSkill
	for _, r := range rs {
		if !isSkillResource(r) {
			continue
		}
		dir := uriDir(r.URI)
		cs, err := rr.ReadResource(ctx, id, r.URI)
		if err != nil || len(cs) == 0 {
			why := "unreadable: the server returned nothing"
			if err != nil {
				why = "unreadable: " + err.Error()
			}
			skipped = append(skipped, SkippedSkill{Name: path.Base(dir), Path: r.URI, Root: "mcp server " + id, Why: why})
			continue
		}
		s, why := parseSkillWhy(cs[0].Text, path.Base(dir))
		if why != "" {
			skipped = append(skipped, SkippedSkill{Name: s.Name, Path: r.URI, Root: "mcp server " + id, Why: why})
			continue
		}
		s.Source, s.Server, s.URI, s.Root = "mcp:"+id, id, r.URI, "mcp server "+id
		for _, o := range rs {
			if o.URI != r.URI && strings.HasPrefix(o.URI, dir+"/") {
				s.Files = append(s.Files, strings.TrimPrefix(o.URI, dir+"/"))
			}
		}
		out = append(out, s)
	}
	return out, skipped
}

// mcpCatalog is what a started server offers besides tools.
type mcpCatalog struct {
	skills  []Skill
	skipped []SkippedSkill
	prompts []mcpmgr.Prompt
}

// discoverCatalog lists a just-started server's skills and prompts. A server
// that declares neither capability is not asked.
func (h *Harness) discoverCatalog(ctx context.Context, id string) {
	caps := h.mgr.Capabilities(id)
	var c mcpCatalog
	if _, ok := caps["resources"]; ok {
		if rs, err := h.mgr.ListResources(ctx, id); err == nil {
			c.skills, c.skipped = discoverMCPSkillsWhy(ctx, h.mgr, id, rs)
		}
	}
	if _, ok := caps["prompts"]; ok {
		c.prompts, _ = h.mgr.ListPrompts(ctx, id)
	}
	h.srvMu.Lock()
	if h.catalog == nil {
		h.catalog = map[string]mcpCatalog{}
	}
	h.catalog[id] = c
	h.srvMu.Unlock()
}

// Skills returns every skill in reach, by precedence: a later source
// replaces an earlier one of the same name. Sorted by name.
func (h *Harness) Skills() []Skill {
	out, _ := h.skillScan(false)
	return out
}

// SkippedSkills is every SKILL.md in reach that is not one of Skills, and
// why: bad frontmatter, a name a later root has too, a disabled plugin;
// and the marketplaces' catalogue under ~/.claude/plugins, which is not
// installed, as one entry.
func (h *Harness) SkippedSkills() []SkippedSkill {
	_, skipped := h.skillScan(true)
	return skipped
}

// skillScan is Skills, and with skipped the SkippedSkills.
func (h *Harness) skillScan(withSkipped bool) ([]Skill, []SkippedSkill) {
	user, project := h.skillRoots()
	all, skipped := loadLocalSkills(user)
	h.srvMu.Lock()
	ids := make([]string, 0, len(h.catalog))
	for id := range h.catalog {
		if h.mgr.ServerStarted(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		all = append(all, h.catalog[id].skills...)
		skipped = append(skipped, h.catalog[id].skipped...)
	}
	h.srvMu.Unlock()
	ps, pskipped := loadLocalSkills(project)
	all, skipped = append(all, ps...), append(skipped, pskipped...)

	by := map[string]Skill{}
	for _, s := range all {
		if old, ok := by[s.Name]; ok && withSkipped {
			path := filepath.Join(old.Dir, "SKILL.md")
			if old.Dir == "" {
				path = old.URI
			}
			skipped = append(skipped, SkippedSkill{Name: old.Name, Path: path, Root: old.Root,
				Why: "name clash: " + firstNonEmptyStr(s.Root, s.Source) + " has a skill named " + s.Name + " too, and wins"})
		}
		by[s.Name] = s
	}
	out := make([]Skill, 0, len(by))
	for _, s := range by {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if !withSkipped {
		return out, nil
	}
	if home, _ := userHomeDir(); home != "" {
		_, disabled := pluginSkillRoots(home, h.skillProjectDir())
		skipped = append(skipped, disabled...)
		if dir, n := marketplaceSkills(home); n > 0 {
			skipped = append(skipped, SkippedSkill{Path: tildePath(dir, home),
				Why: fmt.Sprintf("%d SKILL.md in Claude Code's plugin marketplaces: a catalogue, not installed (install a plugin with Claude Code's /plugin; its skills are read from there)", n)})
		}
	}
	return out, skipped
}

// skillProjectDir is the directory the project's skills are read from.
func (h *Harness) skillProjectDir() string {
	if h.cfg.ConfigDir != "" {
		return h.cfg.ConfigDir
	}
	return h.cfg.Workspace
}

// skillRoots is the local skill roots: the user's (below the servers'
// skills in precedence) and the project's (above them).
func (h *Harness) skillRoots() (user, project []skillRoot) {
	user, project = skillDirs(h.skillProjectDir())
	// Extensions' skills directories, above the user's own.
	for _, e := range h.extensions() {
		if d := e.SkillsDir(); d != "" {
			user = append(user, skillRoot{dir: d, source: "extension " + e.ID})
		}
	}
	return user, project
}

// skillsSig fingerprints the local skill roots: every skill directory's
// SKILL.md path, size and modification time. Cheap enough to poll.
func skillsSig(roots []skillRoot) string {
	var b strings.Builder
	// The plugins' install record and switches: a plugin installed,
	// removed, enabled or disabled changes the roots themselves.
	if home, _ := userHomeDir(); home != "" {
		for _, p := range []string{filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), filepath.Join(home, ".claude", "settings.json")} {
			if st, err := os.Stat(p); err == nil {
				fmt.Fprintf(&b, "%s %d %d\n", p, st.Size(), st.ModTime().UnixNano())
			}
		}
	}
	for _, r := range withSynced(roots) {
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(r.dir, e.Name(), "SKILL.md")
			if st, err := os.Stat(p); err == nil {
				fmt.Fprintf(&b, "%s %d %d\n", p, st.Size(), st.ModTime().UnixNano())
			}
		}
	}
	return b.String()
}

// CheckSkills reports whether a local skill was added, removed or edited
// since the last check. If so the tool set is rebuilt — the skill tool's
// description lists the skills, so the model would not otherwise see a new
// one — at the end of the running turn if there is one, and the model is told
// which skills came and went. The first call only records.
func (h *Harness) CheckSkills() bool {
	user, project := h.skillRoots()
	sig := skillsSig(append(append([]skillRoot{}, user...), project...))
	h.skillMu.Lock()
	first, changed := !h.skillSeen, sig != h.skillSig
	h.skillSeen, h.skillSig = true, sig
	before := h.skillNames
	var now []string
	for _, s := range h.Skills() {
		now = append(now, s.Name)
	}
	h.skillNames = now
	h.skillMu.Unlock()
	if first || !changed {
		return false
	}
	h.forgetWornText() // a worn skill is worn as it is on disk now
	var added, gone []string
	for _, n := range now {
		if !slices.Contains(before, n) {
			added = append(added, n)
		}
	}
	for _, n := range before {
		if !slices.Contains(now, n) {
			gone = append(gone, n)
		}
	}
	h.fired(nudgeSkills)
	switch {
	case len(added) > 0 || len(gone) > 0:
		note := "skills changed:"
		if len(added) > 0 {
			note += " new " + strings.Join(added, ", ") + ";"
		}
		if len(gone) > 0 {
			note += " gone " + strings.Join(gone, ", ") + ";"
		}
		h.Aside(strings.TrimSuffix(note, ";") + " (the skill tool lists them)")
	default:
		h.Aside("a skill was edited; load it again with the skill tool for the new text")
	}
	h.applyTools()
	return true
}

// skillsIndex is the raglit index local skills go into, in the docs server's
// store: the proactive search then surfaces a skill that matches the
// conversation, without the model knowing to ask for it (USER 2026-10-22).
const skillsIndex = "skills"

// A skill's reference files go into the index too (USER 2026-10-22): a
// match is often in the file SKILL.md points at, not in SKILL.md. Only text
// documents, small ones, a bounded number per skill; scripts/ and hidden
// directories are code and tooling, not instructions.
const (
	skillRefMax       = 64 << 10 // a reference file larger than this is not indexed
	skillRefsPerSkill = 50
)

var skillRefExt = map[string]bool{".md": true, ".markdown": true, ".txt": true, ".rst": true}

// skillHit is an indexed file of a skill: its SKILL.md (File "") or a
// reference file (File relative to the skill's dir).
type skillHit struct {
	Skill
	File string
}

// skillForDoc names the skill a surfaced document belongs to, so the
// surfacing can point at the skill instead of quoting a fragment of it.
func (h *Harness) skillForDoc(docID string) (skillHit, bool) {
	h.skillIdxMu.Lock()
	defer h.skillIdxMu.Unlock()
	s, ok := h.skillDocs[docID]
	return s, ok
}

// PromptInfo is one MCP prompt, for a UI to offer as a slash command.
type PromptInfo struct {
	Server      string                  `json:"server"`
	Name        string                  `json:"name"`
	Description string                  `json:"description,omitempty"`
	Arguments   []mcpmgr.PromptArgument `json:"arguments,omitempty"`
}

// Prompts returns the prompts of every running server, by server then name.
func (h *Harness) Prompts() []PromptInfo {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	var out []PromptInfo
	for id, c := range h.catalog {
		if !h.mgr.ServerStarted(id) {
			continue
		}
		for _, p := range c.prompts {
			out = append(out, PromptInfo{Server: id, Name: p.Name, Description: firstNonEmptyStr(p.Description, p.Title), Arguments: p.Arguments})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Server != out[j].Server {
			return out[i].Server < out[j].Server
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// RenderPrompt gets one MCP prompt with its arguments and renders its
// messages as the text of one user message.
func (h *Harness) RenderPrompt(ctx context.Context, server, name string, args map[string]string) (string, error) {
	_, msgs, err := h.mgr.GetPrompt(ctx, server, name, args)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, m := range msgs {
		if t := strings.TrimSpace(m.Text()); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("prompt %s returned no text", name)
	}
	return strings.Join(parts, "\n\n"), nil
}

// skillToolRef finds the tool names a skill's description gives in Claude's
// form, mcp__<server>__<tool> or mcp__<server>__*; the match is the server.
var skillToolRef = regexp.MustCompile(`mcp__([A-Za-z0-9-]+(?:_[A-Za-z0-9-]+)*?)__`)

// skillDesc cuts a description to skillDescMax runes at a word boundary,
// marked with "…".
func skillDesc(d string) string {
	r := []rune(d)
	if len(r) <= skillDescMax {
		return d
	}
	n := skillDescMax - 1 // room for the "…"
	cut := r[:n]
	if r[n] != ' ' {
		if k := slices.Index(slices.Clone(cut), ' '); k >= 0 {
			for k = len(cut) - 1; cut[k] != ' '; k-- {
			}
			cut = cut[:k]
		}
	}
	return strings.TrimRight(string(cut), " ,;:.") + "…"
}

// skillList renders the model's skills as "- name: description" lines, or
// "" when there are none it may use.
func skillList(skills []Skill) string {
	var b strings.Builder
	n := 0
	for _, s := range skills {
		if s.UserOnly {
			continue
		}
		if n == skillListMax {
			fmt.Fprintf(&b, "\n- … and more; call skill with a name you expect to exist")
			break
		}
		fmt.Fprintf(&b, "\n- %s: %s", s.Name, skillDesc(s.Description))
		n++
	}
	return b.String()
}

// loadSkill renders the skill tool's result: the SKILL.md body, or one of
// the skill's files.
func (h *Harness) loadSkill(ctx context.Context, name, file string) string {
	var s *Skill
	for _, k := range h.Skills() {
		if k.Name == name {
			s = &k
			break
		}
	}
	if s == nil {
		var names []string
		for _, k := range h.enabledSkills() {
			names = append(names, k.Name)
		}
		return fmt.Sprintf("ERROR: no skill %q (have: %s)", name, strings.Join(names, ", "))
	}
	if !h.skillAllowed(s.Name) {
		return fmt.Sprintf("ERROR: the skill %q is switched off (the user can turn it on with /skill on %s)", s.Name, s.Name)
	}
	if s.Server != "" {
		uri := s.URI
		if file != "" {
			uri = uriDir(s.URI) + "/" + strings.TrimPrefix(path.Clean("/"+file), "/")
		}
		cs, err := h.mgr.ReadResource(ctx, s.Server, uri)
		if err != nil {
			return "ERROR: " + err.Error()
		}
		var text strings.Builder
		for _, c := range cs {
			text.WriteString(c.Text)
		}
		out := text.String()
		if file == "" {
			_, out = frontmatter.Split(out)
			if len(s.Files) > 0 {
				out += "\n\n(Other files of this skill, read with skill name=" + s.Name + " file=<path>: " + strings.Join(s.Files, ", ") + ")"
			}
		}
		return clipSkill(out)
	}
	if file != "" {
		p := filepath.Join(s.Dir, filepath.Clean("/"+file))
		b, err := os.ReadFile(p)
		if err != nil {
			return "ERROR: " + err.Error()
		}
		return clipSkill(string(b))
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, "SKILL.md"))
	if err != nil {
		return "ERROR: " + err.Error()
	}
	_, body := frontmatter.Split(string(b))
	return clipSkill(body) + "\n\n(This skill's directory is " + s.Dir + "; paths it mentions are relative to it. " +
		"Read them with read, and run its scripts from there.)"
}

func clipSkill(s string) string {
	if len(s) > skillBodyMax {
		return s[:skillBodyMax] + "\n… (cut at " + fmt.Sprint(skillBodyMax) + " bytes)"
	}
	return s
}

// skillKind is skills as a kind of scoped switches (switches.go): each skill
// on or off. The modes no longer change anything: they chose whether the
// skill tool's description listed the skills, and the skill tool went with
// the legacy profile (09768cad). In either mode the model lists and loads
// the skills that are on with `dunctl skill ls|show` (skill.go), an ACP
// editor offers each as /<name> (acp/skills.go), and with the skills index
// on a skill that fits a turn is hinted beside it (notify.go). The mode is
// kept so a settings file that names one still loads.
func (h *Harness) skillKind() switchKind {
	return switchKind{
		name:  "skills",
		modes: []string{SkillsListed, SkillsSurfaced},
		items: func() []SwitchItem {
			var out []SwitchItem
			for _, s := range h.Skills() {
				it := SwitchItem{Name: s.Name, Description: s.Description, Source: s.Source,
					Tokens: h.meter.Estimate(skillList([]Skill{s}))}
				if s.UserOnly {
					it.Detail = "only you can run it (/" + s.Name + "): not in the model's list"
				}
				if h.wears(s.Name) {
					it.Detail = strings.TrimPrefix(it.Detail+"; worn: in the instructions until the agent's dunctl skill drop "+s.Name, "; ")
				}
				out = append(out, it)
			}
			return out
		},
		changed: h.applyTools,
		about: map[string]string{
			SkillsListed:   "no effect (the skill tool is gone): the model lists and loads the skills that are on with dunctl skill ls / show, in either mode",
			SkillsSurfaced: "no effect, the same as listed: a skill is hinted beside a turn it fits when the skills index is on, in either mode",
		},
		status: func(string) []string {
			out := []string{"skills index (raglit): off · no skill hints (/rag on)"}
			if h.skillsSearchable() {
				out = []string{"skills index (raglit): on · a skill is hinted when a turn fits"}
			}
			if w := h.WornSkills(); len(w) > 0 {
				out = append(out, "worn: "+strings.Join(w, ", ")+" · in the instructions until the agent's dunctl skill drop")
			}
			return append(out, skippedLines(h.SkippedSkills(), skippedShown)...)
		},
	}
}

// skippedShown is how many skipped SKILL.md files /skill names one by one.
const skippedShown = 8

// skippedLines says the skipped SKILL.md files: a count, then up to max
// of them, each with why; the rest counted (dunctl skill ls --all lists
// them all).
func skippedLines(sk []SkippedSkill, max int) []string {
	if len(sk) == 0 {
		return nil
	}
	out := []string{fmt.Sprintf("skipped: %d SKILL.md, not skills here:", len(sk))}
	for i, s := range sk {
		if i == max {
			out = append(out, fmt.Sprintf("  … %d more (dunctl skill ls --all)", len(sk)-i))
			break
		}
		out = append(out, "  "+s.String())
	}
	return out
}

// SkippedLines is skippedLines for a client's text (the engine's /skill).
func SkippedLines(sk []SkippedSkill, max int) []string { return skippedLines(sk, max) }

// Skill modes (skillKind).
const (
	SkillsListed   = "listed"
	SkillsSurfaced = "surfaced"
)

// enabledSkills is the skills that are on.
func (h *Harness) enabledSkills() []Skill {
	set := h.switchSet("skills")
	var out []Skill
	for _, s := range h.Skills() {
		if on, _, _ := set.on(s.Name); on {
			out = append(out, s)
		}
	}
	return out
}

// skillAllowed reports whether the skill tool may load name.
func (h *Harness) skillAllowed(name string) bool {
	on, _, _ := h.switchSet("skills").on(name)
	return on
}

// skillsSearchable reports whether skills reach the proactive search: an
// extension that takes the skills index is running.
func (h *Harness) skillsSearchable() bool {
	_, ok := hookExt(h.extensions(), mcpserver.HookSkillsChanged, h.mgr.GetTools())
	return ok
}
