// Package fileperm decides dun's file-access question: its text, its
// options, how an answer reads, and which grant covers a path (docs/
// decisions.md, "File access asks in the turn"). The harness asks it
// (harness/fileaccess.go) through the session's Ask; every surface (TUI,
// web, mobile, ACP) only renders the options it is given. A change to the
// question is made here.
package fileperm

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Scopes, as mcpserver names them (session, project, global).
const (
	ScopeSession = "session"
	ScopeProject = "project"
	ScopeGlobal  = "global"
)

// The allow question's options.
const (
	AllowSession    = "yes, for this session"
	AllowProject    = "yes, for this project"
	AllowEverywhere = "yes, everywhere"
	Deny            = "no"
)

// AllowOptions is the allow question's options, in order, and the one
// recommended.
func AllowOptions() (opts []string, recommended []string) {
	return []string{AllowSession, AllowProject, AllowEverywhere, Deny}, []string{AllowSession}
}

// IsAllow reports whether opts are the allow question's (AllowOptions): a
// permission, not a question. A surface that asks a permission its own way
// (ACP's session/request_permission, Carl 2026-12-07) tells it apart by its
// options; an ask carries no kind.
func IsAllow(opts []string) bool {
	allow, _ := AllowOptions()
	return slices.Equal(opts, allow)
}

// ParseAllow reads the person's answer to the allow question: a scope (""
// for no) and what they said besides. An option may carry a note after it
// (the TUI sends "<option> — <note>"); anything else in their own words is
// a no, and the words are the note. A bare yes, y or ok is this session.
func ParseAllow(ans string) (scope, note string) {
	a := strings.TrimSpace(ans)
	for _, o := range []struct{ label, scope string }{
		{AllowSession, ScopeSession}, {AllowProject, ScopeProject}, {AllowEverywhere, ScopeGlobal},
		{"yes", ScopeSession}, {"ok", ScopeSession}, {"y", ScopeSession},
		{Deny, ""}, {"n", ""},
	} {
		if strings.EqualFold(a, o.label) {
			return o.scope, ""
		}
		if p := o.label + " — "; len(a) > len(p) && strings.EqualFold(a[:len(p)], p) {
			return o.scope, strings.TrimSpace(a[len(p):])
		}
	}
	return "", a
}

// Request is what the allow question is about.
type Request struct {
	Tool      string // the file tool that called
	Path      string // the real absolute path it named
	Workspace string // the workspace root
	Writes    bool   // the call changes files
	Dir       bool   // Target is a directory
	Target    string // the path the grant opens: Path, or ReadOnly
	ReadOnly  string // the grant that holds Path for reading only; "" for none
}

// AllowQuestion is the allow question's text.
func AllowQuestion(r Request) string {
	kind := "the file"
	if r.Dir {
		kind = "the directory, and everything under it,"
	}
	var q string
	if r.ReadOnly != "" {
		q = fmt.Sprintf("%s wants to change %s, which is open to dun for reading only (%s). Let dun's file tools change %s %s?",
			r.Tool, r.Path, r.ReadOnly, kind, r.Target)
	} else {
		q = fmt.Sprintf("%s wants to %s %s, outside this workspace (%s). Open %s to dun's file tools, %s?",
			r.Tool, map[bool]string{true: "change", false: "read"}[r.Writes], r.Path, r.Workspace, kind,
			map[bool]string{true: "to read and write", false: "to read only"}[r.Writes])
	}
	return q + " Or answer in your own words: the model gets them as the reason."
}

// Covers reports whether a grant of grant (a directory when dir) opens p:
// p is grant, or, for a directory, lies under it. Both are clean absolute
// paths, symlinks resolved; /a/bc is not under /a/b.
func Covers(grant string, dir bool, p string) bool {
	if p == grant {
		return true
	}
	return dir && strings.HasPrefix(p, strings.TrimSuffix(grant, string(filepath.Separator))+string(filepath.Separator))
}

// Option kinds, for a surface that styles a choice (ACP's PermissionOptionKind).
const (
	KindAllowOnce   = "allow_once"
	KindAllowAlways = "allow_always"
	KindRejectOnce  = "reject_once"
)

// OptionKind reads an answer's words for its kind: a no rejects, a yes
// scoped beyond the session allows always, anything else allows once. It
// serves any question's options, not only this package's.
func OptionKind(o string) string {
	l := strings.ToLower(strings.TrimSpace(o))
	switch {
	case l == "no" || l == "n" || strings.HasPrefix(l, "no,") || strings.HasPrefix(l, "no "):
		return KindRejectOnce
	case strings.HasPrefix(l, AllowProject), strings.HasPrefix(l, AllowEverywhere):
		return KindAllowAlways
	}
	return KindAllowOnce
}

// Choice is one answer to the expand question: the path a grant opens.
type Choice struct {
	Label string
	Path  string
	Dir   bool
}

// The expand question's choices, before their paths.
const (
	ExpandFile   = "just this file"
	ExpandThis   = "just this directory"
	ExpandParent = "parent directory"
	ExpandRoot   = "git root"
)

// Expand is the expand question's choices for a grant of target (a
// directory when dir), narrowest first, and the index of the one to
// recommend: the git root when target is in a repository, else the parent
// directory, else target. home is the person's home directory: neither it,
// nor a directory holding it, nor / is offered. One choice means there is
// nothing to ask.
func Expand(target string, dir bool, home string) (choices []Choice, recommended int) {
	home = realPath(home)
	if dir {
		choices = []Choice{{ExpandThis + ": " + slash(target), target, true}}
	} else {
		choices = []Choice{{ExpandFile + ": " + target, target, false}}
		if p := filepath.Dir(target); offerable(p, home) && isDir(p) {
			choices = append(choices, Choice{ExpandParent + ": " + slash(p), p, true})
		}
	}
	if r := GitRoot(target, home); r != "" && r != target && (dir || r != filepath.Dir(target)) {
		choices = append(choices, Choice{ExpandRoot + ": " + slash(r), r, true})
	}
	return choices, len(choices) - 1
}

// AsksExpand reports whether a yes at scope asks the expand question: not
// for everywhere (Carl 2026-11-30), which opens the path the call named.
func AsksExpand(scope string) bool { return scope != ScopeGlobal }

// GitRoot is the nearest directory at or above p that holds a .git (a
// directory, or a worktree's file), p's missing tail skipped; "" when there
// is none, or when it is home, a directory holding home, or /.
func GitRoot(p, home string) string {
	home = realPath(home)
	for cur := p; ; {
		if isDir(cur) {
			if _, err := os.Lstat(filepath.Join(cur, ".git")); err == nil {
				if offerable(cur, home) {
					return cur
				}
				return ""
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

// ExpandQuestion is the expand question's text, asked after a yes to the
// allow question for target.
func ExpandQuestion(target string, writes bool) string {
	return fmt.Sprintf("Expand access? dun may now %s %s. Open more with it, at the same scope: its parent directory or git root, "+
		"or type another directory (an absolute path).", map[bool]string{true: "read and write", false: "read"}[writes], target)
}

// ParseExpand reads the person's answer to the expand question: the path
// to open (a choice's, or another directory they typed) and what they said
// besides. A yes to the allow question (the same words again) is the
// narrowest choice. Words that name no path, a glob (not supported) or a
// path that does not exist are the narrowest choice, and the words are
// the note.
func ParseExpand(ans string, choices []Choice) (c Choice, note string) {
	a := strings.TrimSpace(ans)
	for _, o := range choices {
		if strings.EqualFold(a, o.Label) {
			return o, ""
		}
		if p := o.Label + " — "; len(a) > len(p) && strings.EqualFold(a[:len(p)], p) {
			return o, strings.TrimSpace(a[len(p):])
		}
	}
	narrow := choices[0]
	if scope, n := ParseAllow(a); scope != "" {
		return narrow, n
	}
	if !strings.HasPrefix(a, "/") && !strings.HasPrefix(a, "~/") {
		return narrow, a
	}
	if strings.ContainsAny(a, "*?[") {
		return narrow, a + " (a glob: dun opens a path, not a pattern; opened " + narrow.Path + " only)"
	}
	p := a
	if strings.HasPrefix(p, "~/") {
		h, _ := os.UserHomeDir()
		p = filepath.Join(h, p[2:])
	}
	p = realPath(filepath.Clean(p))
	st, err := os.Stat(p)
	if err != nil {
		return narrow, a + " (" + err.Error() + "; opened " + narrow.Path + " only)"
	}
	if p == string(filepath.Separator) {
		return narrow, a + " (not the whole filesystem; opened " + narrow.Path + " only)"
	}
	return Choice{Label: a, Path: p, Dir: st.IsDir()}, ""
}

// offerable: d is a directory a choice may open: not /, home or above it.
func offerable(d, home string) bool {
	if d == string(filepath.Separator) {
		return false
	}
	return home == "" || !Covers(d, true, home)
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func realPath(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// slash is a directory's path with a separator after it, so it reads as one.
func slash(d string) string {
	return strings.TrimSuffix(d, string(filepath.Separator)) + string(filepath.Separator)
}
