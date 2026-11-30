// Package fileperm decides dun's file-access question: its text, its
// options, how an answer reads, and which grant covers a path (docs/
// decisions.md, "File access asks in the turn"). The harness asks it
// (harness/fileaccess.go) through the session's Ask; every surface (TUI,
// web, mobile, ACP) only renders the options it is given. A change to the
// question is made here.
package fileperm

import (
	"fmt"
	"path/filepath"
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
