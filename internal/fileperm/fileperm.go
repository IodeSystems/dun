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
// The scope words are /file's and memory's: session, project, global
// (Carl 2026-12-09; they were "for this session", "for this project",
// "everywhere", still read as answers: oldAllow).
const (
	AllowSession = "yes, session"
	AllowProject = "yes, project"
	AllowGlobal  = "yes, global"
	Deny         = "no"
)

// oldAllow is the options before 2026-12-09: a transcript replayed, or an
// engine older than its client, still answers with them.
var oldAllow = []string{"yes, for this session", "yes, for this project", "yes, everywhere", Deny}

// AllowOptions is the allow question's options, in order, and the one
// recommended.
func AllowOptions() (opts []string, recommended []string) {
	return []string{AllowSession, AllowProject, AllowGlobal, Deny}, []string{AllowSession}
}

// IsAllow reports whether opts are the allow question's (AllowOptions): a
// permission, not a question. A surface that asks a permission its own way
// (ACP's session/request_permission, Carl 2026-12-07) tells it apart by its
// options; an ask carries no kind.
func IsAllow(opts []string) bool {
	allow, _ := AllowOptions()
	return slices.Equal(opts, allow) || slices.Equal(opts, oldAllow)
}

// ParseAllow reads the person's answer to the allow question: a scope (""
// for no), what they said besides, and whether it read as a yes or a no at
// all. An option may carry a note after it (the TUI sends "<option> —
// <note>"). Typed words read by their lead (Carl 2026-12-09): a yes word
// (yesWords) is this session, or the scope named after it ("yes for this
// project"); a no word (noWords) is a no; the words after either are the
// note. Anything else is unclear (clear false), the words the note: the
// harness asks once more (Clarify), then reads it as a no. No model reads
// intent here; the word lists are the reading.
func ParseAllow(ans string) (scope, note string, clear bool) {
	a := strings.TrimSpace(ans)
	for _, o := range []struct{ label, scope string }{
		{AllowSession, ScopeSession}, {AllowProject, ScopeProject}, {AllowGlobal, ScopeGlobal}, {Deny, ""},
		{oldAllow[0], ScopeSession}, {oldAllow[1], ScopeProject}, {oldAllow[2], ScopeGlobal},
	} {
		if n, ok := cutLabel(a, o.label); ok {
			return o.scope, n, true
		}
	}
	if rest, ok := lead(a, yesWords); ok {
		scope, rest = scopeWords(rest)
		return scope, noteOf(rest), true
	}
	if rest, ok := lead(a, noWords); ok {
		return "", noteOf(rest), true
	}
	return "", a, false
}

// Clarify is the allow question again after an answer that read as neither
// yes nor no: same options, the person's words quoted.
func Clarify(r Request, ans string) string {
	return fmt.Sprintf("Open %s to dun's file tools: yes or no? Your answer %q reads as neither. "+
		"Pick an option, or start with yes or no; the words after it go to the model.", r.Target, ans)
}

// The words a typed answer leads with to read as a yes or a no.
var (
	yesWords = byLength("y", "ya", "yes", "yeah", "yea", "yep", "yup", "sure", "ok", "okay", "alright", "all right",
		"fine", "go ahead", "go for it", "do it", "please do", "allow", "allowed", "approve", "approved", "granted",
		"of course", "absolutely", "affirmative", "sounds good", "proceed")
	noWords = byLength("n", "no", "nope", "nah", "nay", "no way", "deny", "denied", "don't", "dont", "do not",
		"never", "refuse", "reject", "not now", "not allowed", "cancel", "stop")
	// politeWords alone after a yes or a no are no note.
	politeWords = []string{"please", "pls", "plz", "thanks", "thank you", "thx", "ty"}
)

// byLength is words, longest first: "no way" is tried before "no".
func byLength(words ...string) []string {
	slices.SortStableFunc(words, func(a, b string) int { return len(b) - len(a) })
	return words
}

// cutLabel: a is label, or label then " — " and a note.
func cutLabel(a, label string) (note string, ok bool) {
	if strings.EqualFold(a, label) {
		return "", true
	}
	if p := label + " — "; len(a) > len(p) && strings.EqualFold(a[:len(p)], p) {
		return strings.TrimSpace(a[len(p):]), true
	}
	return "", false
}

// lead: a starts with one of words, as whole words, case aside; rest is
// what follows, separators trimmed.
func lead(a string, words []string) (rest string, ok bool) {
	a = strings.ReplaceAll(a, "’", "'")
	l := strings.ToLower(a)
	for _, w := range words {
		if !strings.HasPrefix(l, w) {
			continue
		}
		if r := l[len(w):]; r != "" && isWordByte(r[0]) {
			continue // "nobody", "yesterday"
		}
		return trimSep(a[len(w):]), true // the words are ASCII: same offsets in a
	}
	return "", false
}

func isWordByte(c byte) bool {
	return c == '\'' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c >= 0x80
}

func trimSep(s string) string { return strings.TrimLeft(s, " \t,.;:!-—–") }

// scopeWords is the scope named after a yes ("for this project",
// "everywhere") and the words after it; this session when none is.
func scopeWords(rest string) (scope, after string) {
	r := rest
	for _, p := range []string{"for ", "this ", "the "} {
		if len(r) >= len(p) && strings.EqualFold(r[:len(p)], p) {
			r = r[len(p):]
		}
	}
	for _, s := range []struct{ word, scope string }{
		{"session", ScopeSession}, {"project", ScopeProject},
		{"everywhere", ScopeGlobal}, {"globally", ScopeGlobal}, {"global", ScopeGlobal}, {"always", ScopeGlobal},
	} {
		if t, ok := lead(r, []string{s.word}); ok {
			return s.scope, t
		}
	}
	return ScopeSession, rest
}

// noteOf is the words after a yes or a no as a note: none when they are
// only a please or a thanks.
func noteOf(rest string) string {
	r := strings.TrimSpace(rest)
	if slices.Contains(politeWords, strings.ToLower(strings.TrimRight(r, ".!"))) {
		return ""
	}
	return r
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
	switch {
	case r.ReadOnly != "" && r.Dir && r.ReadOnly != r.Path:
		// The write question then asks how much (WriteChoices).
		q = fmt.Sprintf("%s wants to change %s, which is open to dun for reading only (%s). Let dun's file tools change it?",
			r.Tool, r.Path, r.ReadOnly)
	case r.ReadOnly != "":
		q = fmt.Sprintf("%s wants to change %s, which is open to dun for reading only (%s). Let dun's file tools change %s %s?",
			r.Tool, r.Path, r.ReadOnly, kind, r.Target)
	default:
		q = fmt.Sprintf("%s wants to %s %s, outside this workspace (%s). Open %s to dun's file tools, %s?",
			r.Tool, map[bool]string{true: "change", false: "read"}[r.Writes], r.Path, r.Workspace, kind,
			map[bool]string{true: "to read and write", false: "to read only"}[r.Writes])
	}
	return q + " Words after a yes or a no go to the model."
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
	case strings.HasPrefix(l, AllowProject), strings.HasPrefix(l, AllowGlobal),
		strings.HasPrefix(l, oldAllow[1]), strings.HasPrefix(l, oldAllow[2]):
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
// recommend: the narrowest, target itself (Carl 2026-12-10; until then the
// widest, the git root when target is in a repository, so a hurried OK
// opened the whole repository). home is the person's home directory: neither it,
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
	return choices, 0
}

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
// It names the scope: "at the same scope" hid it, and a directory typed
// for this project read as a global grant (Carl 2026-12-09).
func ExpandQuestion(target string, writes bool, scope string) string {
	return fmt.Sprintf("Expand access? dun may now %s %s, %s. Open more with it, %s too: its parent directory or git root, "+
		"or type another directory (an absolute path).", map[bool]string{true: "read and write", false: "read"}[writes], target,
		ScopeWords(scope), ScopeWords(scope))
}

// ScopeWords is how a grant's scope reads in a sentence: /file's words.
func ScopeWords(scope string) string {
	switch scope {
	case ScopeSession, ScopeProject:
		return "at " + scope + " scope"
	case ScopeGlobal:
		return "at global scope (every project and session)"
	}
	return scope
}

// ParseExpand reads the person's answer to the expand question: the path
// to open (a choice's, or another directory they typed), what they said
// besides, and whether it read as an answer (clear). A yes or a no word
// (ParseAllow's) is the narrowest choice, the words after it the note. A
// glob (not supported) or a typed path that does not exist is the
// narrowest choice, and the words are the note. Other words are unclear
// (Carl 2026-12-09): the harness asks once more (ClarifyExpand), then
// opens the narrowest with the words as the note.
func ParseExpand(ans string, choices []Choice) (c Choice, note string, clear bool) {
	a := strings.TrimSpace(ans)
	if c, n, ok := pickChoice(a, choices); ok {
		// A path typed as the choice's note ("git root: … — /a/b", the TUI's
		// option-plus-note) is the directory meant, not a remark: taken as
		// typed, it opened the choice and dropped the path (Carl 2026-12-09).
		if strings.HasPrefix(n, "/") || strings.HasPrefix(n, "~/") {
			return ParseExpand(n, choices)
		}
		return c, n, true
	}
	narrow := choices[0]
	if a == "" {
		return narrow, "", true
	}
	if !strings.HasPrefix(a, "/") && !strings.HasPrefix(a, "~/") {
		if _, n, ok := ParseAllow(a); ok {
			return narrow, n, true
		}
		return narrow, a, false
	}
	if strings.ContainsAny(a, "*?[") {
		return narrow, a + " (a glob: dun opens a path, not a pattern; opened " + narrow.Path + " only)", true
	}
	p := a
	if strings.HasPrefix(p, "~/") {
		h, _ := os.UserHomeDir()
		p = filepath.Join(h, p[2:])
	}
	p = realPath(filepath.Clean(p))
	st, err := os.Stat(p)
	if err != nil {
		return narrow, a + " (" + err.Error() + "; opened " + narrow.Path + " only)", true
	}
	if p == string(filepath.Separator) {
		return narrow, a + " (not the whole filesystem; opened " + narrow.Path + " only)", true
	}
	return Choice{Label: a, Path: p, Dir: st.IsDir()}, "", true
}

// ClarifyExpand is the expand question again after an answer that named no
// choice and no path.
func ClarifyExpand(ans string) string {
	return fmt.Sprintf("Expand access? Your answer %q names no choice and no path. "+
		"Pick one, or type a directory (an absolute path).", ans)
}

// The scope a follow-up's answer may carry (Carl 2026-12-09): ACP's
// permission dialog offers allow once (session) and allow always (global)
// only, its kinds unique, so the expand or write form after it has a scope
// field, sent as "<answer> — scope: <scope>". The harness re-scopes the
// grant by it (CutScope); the TUI never sends it.
const scopeTag = " — scope: "

// WithScope is ans carrying scope.
func WithScope(ans, scope string) string { return ans + scopeTag + scope }

// CutScope is ans without the scope it carries, and that scope; "" when it
// carries none.
func CutScope(ans string) (rest, scope string) {
	i := strings.LastIndex(ans, scopeTag)
	if i < 0 {
		return ans, ""
	}
	switch sc := strings.ToLower(strings.TrimSpace(ans[i+len(scopeTag):])); sc {
	case ScopeSession, ScopeProject, ScopeGlobal:
		return strings.TrimSpace(ans[:i]), sc
	}
	return ans, ""
}

// IsFollowup reports whether opts are a follow-up's to the allow question
// (Expand's or WriteChoices' labels): the question whose answer may carry
// a scope.
func IsFollowup(opts []string) bool {
	if len(opts) == 0 {
		return false
	}
	for _, o := range opts {
		if !slices.ContainsFunc([]string{ExpandFile, ExpandThis, ExpandParent, ExpandRoot, WriteAll},
			func(p string) bool { return strings.HasPrefix(o, p+": ") }) {
			return false
		}
	}
	return true
}

// pickChoice: a is one of choices' labels, with or without a note.
func pickChoice(a string, choices []Choice) (Choice, string, bool) {
	for _, o := range choices {
		if n, ok := cutLabel(a, o.Label); ok {
			return o, n, true
		}
	}
	return Choice{}, "", false
}

// WriteAll is the write question's wider choice: the read-only grant.
const WriteAll = "the whole directory"

// WriteChoices is the write question's choices, asked after a yes to write
// file under dir, a directory open for reading only (Carl 2026-12-09): the
// file alone, recommended (index 0), or all of dir. Before, a yes made all
// of dir writable.
func WriteChoices(file, dir string) []Choice {
	return []Choice{{ExpandFile + ": " + file, file, false}, {WriteAll + ": " + slash(dir), dir, true}}
}

// WriteQuestion is the write question's text.
func WriteQuestion(file, dir string) string {
	return fmt.Sprintf("Make what writable? %s is under %s, open to dun for reading only. "+
		"Let dun change just this file, or everything in the directory?", file, slash(dir))
}

// ParseWrite reads the answer to the write question as ParseExpand does,
// with no typed path: a choice, or a yes or a no word (the file, the words
// after it the note); other words are unclear, the file and the words.
func ParseWrite(ans string, choices []Choice) (c Choice, note string, clear bool) {
	a := strings.TrimSpace(ans)
	if c, n, ok := pickChoice(a, choices); ok {
		return c, n, true
	}
	if a == "" {
		return choices[0], "", true
	}
	if _, n, ok := ParseAllow(a); ok {
		return choices[0], n, true
	}
	return choices[0], a, false
}

// ClarifyWrite is the write question again after an answer that named no
// choice.
func ClarifyWrite(ans string) string {
	return fmt.Sprintf("Make what writable? Your answer %q names neither choice. Pick one.", ans)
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
