package mcpserver

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/project"
)

// The sections of dun.json beside its servers: how /worktree commit writes
// its message (commit.go), the file tools (files.go) and what dund's indexes
// are given (rag_ingest.go), in internal/harness. They are read across the
// same layers as the servers.

// CommitConfig is the `commit` section of dun.json: how the message is written.
type CommitConfig struct {
	// Format names a built-in style. "conventional" (the default) or "plain".
	Format string `json:"format,omitempty"`
	// Instruction replaces the built-in rules with free text handed to the
	// model verbatim, for a project whose convention is its own. It wins over
	// Format, which is why both can be set without a precedence puzzle: the
	// specific statement beats the named one.
	Instruction string `json:"instruction,omitempty"`
}

// FilesConfig is the "files" section of dun.json.
type FilesConfig struct {
	// Tools enables tools by name: read, edit, write, grep, list, delete,
	// move. nil inherits (default: DefaultFileTools); an empty list turns the
	// file tools off.
	// No omitempty: null inherits and [] is off, and both must round-trip.
	Tools []string `json:"tools"`
	// ReadOnly makes the workspace read only: the tools that change files stay
	// listed and refuse (harness withFiles). A pointer so a higher layer can
	// say false.
	ReadOnly *bool `json:"read_only,omitempty"`
	// Caps; 0 inherits agentkit's defaults (64KB ranged read, 8KB unranged,
	// 100 grep matches, 200 list entries).
	ReadMax     int `json:"read_max,omitempty"`
	UnrangedMax int `json:"unranged_max,omitempty"`
	GrepMax     int `json:"grep_max,omitempty"`
	ListMax     int `json:"list_max,omitempty"`
	// Ignore are gitignore-syntax patterns hidden from grep and list on top
	// of .gitignore. Accumulated across layers, not replaced.
	Ignore []string `json:"ignore,omitempty"`
}

// LoadFiles resolves the effective files config for a workspace across the
// same layers as LoadCommit. nil means no section anywhere: the defaults.
func LoadFiles(dir string) *FilesConfig {
	var out *FilesConfig
	for _, path := range append([]string{UserServersFile()}, serverConfigPaths(dir)...) {
		f, err := ReadConfig(path)
		if err != nil || f == nil || f.Files == nil {
			continue
		}
		if out == nil {
			cp := *f.Files
			out = &cp
			continue
		}
		merged := mergeFiles(*out, *f.Files)
		out = &merged
	}
	return out
}

// mergeFiles layers next over prev: what next states wins, what it does not
// state is inherited, and ignore patterns add up.
func mergeFiles(prev, next FilesConfig) FilesConfig {
	if next.Tools != nil {
		prev.Tools = next.Tools
	}
	if next.ReadOnly != nil {
		prev.ReadOnly = next.ReadOnly
	}
	if next.ReadMax != 0 {
		prev.ReadMax = next.ReadMax
	}
	if next.UnrangedMax != 0 {
		prev.UnrangedMax = next.UnrangedMax
	}
	if next.GrepMax != 0 {
		prev.GrepMax = next.GrepMax
	}
	if next.ListMax != 0 {
		prev.ListMax = next.ListMax
	}
	if len(next.Ignore) > 0 {
		prev.Ignore = append(append([]string(nil), prev.Ignore...), next.Ignore...)
	}
	return prev
}

// RagConfig is the "rag" section of dun.json.
type RagConfig struct {
	Include     []string `json:"include,omitempty"`
	Exclude     []string `json:"exclude,omitempty"`
	MaxFileKB   int      `json:"max_file_kb,omitempty"`
	MaxDirFiles int      `json:"max_dir_files,omitempty"`
	MaxDirMB    int      `json:"max_dir_mb,omitempty"`

	// The dund-wide caps and the pinned list (docs/rag.md, "Caps"). Global
	// only: read from the user file (LoadRagGlobal); a project's dun.json
	// that sets one has it ignored. Zero: the default.
	MaxOpen          int      `json:"max_open,omitempty"`           // open project sets, LRU close; default 4
	IdleCloseMin     int      `json:"idle_close_min,omitempty"`     // close a set unused this long; default 10
	RSSBudgetPct     int      `json:"rss_budget_pct,omitempty"`     // percent of RAM for dund's RSS; default 25
	Pinned           []string `json:"pinned,omitempty"`             // project roots indexed at start and hourly
	AutoloadEveryMin int      `json:"autoload_every_min,omitempty"` // default 60
	AutoloadMaxMB    int      `json:"autoload_max_mb,omitempty"`    // skip a pinned project whose index is larger; default 1024

	// SessionKeepDays is how long a closed session's folded history stays in
	// the sessions index before dun prunes it (docs/rag.md, "Retention").
	// Global, and a project may set its own. Zero: SessionKeepDefault.
	SessionKeepDays int `json:"session_keep_days,omitempty"`

	// Sources switches a source of the project index off (false) or on
	// (true), by name: code, docs, sessions, memory (docs/rag.md, "Sources").
	// Off: dund does not ingest that source for the project, and search and
	// recall skip it; the index stays on disk until it is dropped. A key
	// that is absent is on. Global, and a project overrides per key.
	Sources map[string]bool `json:"sources,omitempty"`
}

// RagSources are the sources of the project index, in the order shown.
var RagSources = []string{"code", "docs", "sessions", "memory"}

// IsRagSource says whether name is a source.
func IsRagSource(name string) bool { return slices.Contains(RagSources, name) }

// SourceOfIndex is the source a dund index belongs to: code, docs and
// sessions are their own; the notes and the strategies are memory. "" for
// an index that is no source.
func SourceOfIndex(index string) string {
	switch index {
	case "code", "docs", "sessions":
		return index
	case "memories", "strategies":
		return "memory"
	}
	return ""
}

// SessionKeepDefault is SessionKeepDays when no file sets it.
const SessionKeepDefault = 30

// globalOnly clears the keys that only the user file may set, and names
// the ones that were set.
func (c *RagConfig) globalOnly() (set []string) {
	for k, on := range map[string]bool{"max_open": c.MaxOpen != 0, "idle_close_min": c.IdleCloseMin != 0,
		"rss_budget_pct": c.RSSBudgetPct != 0, "pinned": len(c.Pinned) > 0,
		"autoload_every_min": c.AutoloadEveryMin != 0, "autoload_max_mb": c.AutoloadMaxMB != 0} {
		if on {
			set = append(set, k)
		}
	}
	slices.Sort(set)
	c.MaxOpen, c.IdleCloseMin, c.RSSBudgetPct, c.Pinned, c.AutoloadEveryMin, c.AutoloadMaxMB = 0, 0, 0, nil, 0, 0
	return set
}

// LoadRagGlobal is the user file's rag section: where the global keys are
// read. nil when there is none.
func LoadRagGlobal() *RagConfig {
	f, err := ReadConfig(UserServersFile())
	if err != nil || f == nil || f.Rag == nil {
		return nil
	}
	cp := *f.Rag
	return &cp
}

var ignoredWarned sync.Map

// warnIgnored logs once per file and key that a project file set a
// global-only key.
func warnIgnored(path string, keys []string) {
	for _, k := range keys {
		if _, dup := ignoredWarned.LoadOrStore(path+"\x00"+k, true); !dup {
			log.Printf("dun: %s: rag.%s is global (the user file); ignored here", path, k)
		}
	}
}

// LoadRag resolves the effective rag config across the same layers as
// LoadFiles. nil means no section anywhere: the defaults.
func LoadRag(dir string) *RagConfig {
	var out *RagConfig
	user := UserServersFile()
	for _, p := range append([]string{user}, serverConfigPaths(dir)...) {
		f, err := ReadConfig(p)
		if err != nil || f == nil || f.Rag == nil {
			continue
		}
		layer := *f.Rag
		if p != user {
			warnIgnored(p, layer.globalOnly())
		}
		if out == nil {
			cp := layer
			out = &cp
			continue
		}
		merged := mergeRag(*out, layer)
		out = &merged
	}
	return out
}

// mergeRag layers next over prev: limits next states win, patterns add up.
func mergeRag(prev, next RagConfig) RagConfig {
	prev.Include = append(append([]string(nil), prev.Include...), next.Include...)
	prev.Exclude = append(append([]string(nil), prev.Exclude...), next.Exclude...)
	if next.MaxFileKB != 0 {
		prev.MaxFileKB = next.MaxFileKB
	}
	if next.MaxDirFiles != 0 {
		prev.MaxDirFiles = next.MaxDirFiles
	}
	if next.MaxDirMB != 0 {
		prev.MaxDirMB = next.MaxDirMB
	}
	if next.SessionKeepDays != 0 {
		prev.SessionKeepDays = next.SessionKeepDays
	}
	if len(next.Sources) > 0 {
		m := make(map[string]bool, len(prev.Sources)+len(next.Sources))
		maps.Copy(m, prev.Sources)
		maps.Copy(m, next.Sources) // the nearer layer wins, per source
		prev.Sources = m
	}
	return prev
}

// SessionKeepDays is how many days dir's closed sessions' folded history is
// kept: the project's own value, else the user's, else SessionKeepDefault.
func SessionKeepDays(dir string) int {
	if c := LoadRag(dir); c != nil && c.SessionKeepDays > 0 {
		return c.SessionKeepDays
	}
	return SessionKeepDefault
}

// SourceOn says whether source name is on for the project at dir: the
// project's setting, else the user's, else on.
func SourceOn(dir, name string) bool {
	c := LoadRagGlobal() // no directory: the user file alone
	if dir != "" {
		c = LoadRag(dir)
	}
	if c != nil {
		if on, ok := c.Sources[name]; ok {
			return on
		}
	}
	return true
}

// SourceScope says where SourceOn's answer for name comes from: "project"
// (the project's own file), "global" (the user file) or "default" (nothing
// sets it).
func SourceScope(dir, name string) string {
	if dir != "" {
		var own *RagConfig
		for _, p := range serverConfigPaths(dir) {
			if f, err := ReadConfig(p); err == nil && f != nil && f.Rag != nil {
				if _, ok := f.Rag.Sources[name]; ok {
					own = f.Rag
				}
			}
		}
		if own != nil {
			return "project"
		}
	}
	if g := LoadRagGlobal(); g != nil {
		if _, ok := g.Sources[name]; ok {
			return "global"
		}
	}
	return "default"
}

// SourcesOff are the sources that are off for the project at dir.
func SourcesOff(dir string) []string {
	var out []string
	for _, n := range RagSources {
		if !SourceOn(dir, n) {
			out = append(out, n)
		}
	}
	return out
}

// EditUserRag edits the rag section of the user file and returns the file
// written: where the global keys live.
func EditUserRag(edit func(*RagConfig)) (string, error) {
	path := UserServersFile()
	f, err := ReadConfig(path)
	if err != nil {
		return "", err
	}
	if f == nil {
		f = &ConfigFile{}
	}
	if f.Rag == nil {
		f.Rag = &RagConfig{}
	}
	edit(f.Rag)
	return path, writeUserServers(path, f)
}

// EditLocalRag edits the rag section of dir's machine-state dun.local.json
// (where a project's own settings are written, as UpdateLocalServer) and
// returns the file written.
func EditLocalRag(dir string, edit func(*RagConfig)) (string, error) {
	p, err := project.Ensure(dir)
	if err != nil {
		return "", err
	}
	path := filepath.Join(p.WriteDir(), project.LocalServersFile)
	f, err := ReadConfig(path)
	if err != nil {
		return "", err
	}
	if f == nil {
		f = &ConfigFile{}
	}
	if f.Rag == nil {
		f.Rag = &RagConfig{}
	}
	edit(f.Rag)
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return "", fmt.Errorf("dun: encode %s: %w", path, err)
	}
	return path, fsutil.WriteAtomic(path, append(b, '\n'), 0o600)
}

// RepoTier is a tier in dun.json. Only Use is honored.
type RepoTier struct {
	Use      string `json:"use,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// LoadTiers is what a workspace's dun.json layers say of the model tiers:
// use texts and default_tier, the later layer winning. $DUN_HOME/mcp.json is
// not read: the tiers' home is $DUN_HOME/config.json. A provider, model or
// effort set here is named in Ignored and has no effect.
func LoadTiers(dir string) dunconfig.RepoTiers {
	var out dunconfig.RepoTiers
	for _, p := range serverConfigPaths(dir) {
		f, err := ReadConfig(p)
		if err != nil || f == nil {
			continue
		}
		if s := strings.TrimSpace(f.DefaultTier); s != "" {
			out.Default = s
		}
		for _, name := range slices.Sorted(maps.Keys(f.Tiers)) {
			t := f.Tiers[name]
			if s := strings.TrimSpace(t.Use); s != "" {
				if out.Use == nil {
					out.Use = map[string]string{}
				}
				out.Use[name] = s
			}
			for _, x := range []struct{ field, v string }{{"provider", t.Provider}, {"model", t.Model}, {"effort", t.Effort}} {
				if strings.TrimSpace(x.v) != "" {
					out.Ignored = append(out.Ignored, "tiers."+name+"."+x.field+" ("+p+")")
				}
			}
		}
	}
	return out
}
