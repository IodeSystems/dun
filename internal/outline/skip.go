package outline

import (
	"fmt"
	"slices"
)

// SkipRule changes the skip list: names (or base-name globs) added and
// removed.
type SkipRule struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// skipWhy is why a built-in skip entry is skipped: the word in its line.
var skipWhy = map[string]string{
	".git":         "repository",
	"node_modules": "dependencies", "bower_components": "dependencies", "vendor": "dependencies",
	".venv": "dependencies", "venv": "dependencies", "env": "dependencies", "site-packages": "dependencies",
	"__pycache__": "cache", ".mypy_cache": "cache", ".pytest_cache": "cache", ".tox": "cache", ".nox": "cache",
	".cache": "cache", ".gradle": "cache", ".terraform": "cache",
	"*.egg-info": "generated", "target": "build output", "dist": "build output", "build": "build output",
	"out": "build output", ".next": "build output", ".nuxt": "build output", "coverage": "generated",
	".idea": "editor",
}

// skipBuiltin is the built-in skip list, in docs/outline.md's order.
var skipBuiltin = []string{".git", "node_modules", "bower_components", "vendor", ".venv", "venv", "env",
	"__pycache__", ".mypy_cache", ".pytest_cache", ".tox", ".nox", "site-packages", "*.egg-info", "target",
	"dist", "build", "out", ".next", ".nuxt", ".cache", ".gradle", ".idea", ".terraform", "coverage"}

// skipList is the layers' skip list: the built-in one, then each layer's
// add and remove.
func skipList(layers []*Rules) []string {
	var out []string
	for _, l := range layers {
		if l == nil || l.SkipDirs == nil {
			continue
		}
		for _, a := range l.SkipDirs.Add {
			if !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
		out = slices.DeleteFunc(out, func(s string) bool { return slices.Contains(l.SkipDirs.Remove, s) })
	}
	return out
}

// SkipReason is why the directory named name is skipped, "" if it is not.
// has reports whether a path relative to the directory exists: env is
// skipped only with a pyvenv.cfg, target only beside a Cargo.toml or a
// pom.xml, and any directory holding a CACHEDIR.TAG is a cache.
func (s Settings) SkipReason(name string, has func(rel string) bool) string {
	for _, p := range s.SkipDirs {
		if !globMatch(p, name) {
			continue
		}
		switch p {
		case "env":
			if !has("pyvenv.cfg") {
				continue
			}
		case "target":
			if !has("../Cargo.toml") && !has("../pom.xml") {
				continue
			}
		}
		if why := skipWhy[p]; why != "" {
			return why
		}
		return "rules"
	}
	if has("CACHEDIR.TAG") {
		return "cache"
	}
	return ""
}

// skipNote is a skipped directory's line: what it holds, counted up to a
// cap.
func skipNote(e Entry) string {
	plus := ""
	if e.More {
		plus = "+"
	}
	return fmt.Sprintf("skipped (%s): %s%s dirs, %s%s files, %s%s — read it by path to list",
		e.Skipped, count(e.Dirs), plus, count(e.Files), plus, humanSize(e.Size), plus)
}

func count(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%dk", n/1000)
}
