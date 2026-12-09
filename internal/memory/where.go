package memory

import (
	"strings"
)

// The where question (Carl 2026-12-09: "project wide? user wide? session
// wide?"): asked when the person asks dun to remember something, through
// the session's Ask as the file-access question is (internal/fileperm,
// whose option style this copies). The harness asks it
// (harness/leanmemory.go); a note the model saves on its own is not asked
// about.

// The where question's options.
// /file's and the file question's scope words (Carl 2026-12-09).
const (
	WhereSession = "session"
	WhereProject = "project"
	WhereGlobal  = "global"
)

// WhereOptions is the where question's options, in order, and the one
// recommended.
func WhereOptions() (opts []string, recommended []string) {
	return []string{WhereSession, WhereProject, WhereGlobal}, []string{WhereProject}
}

// WhereQuestion is the where question's text; what is the note, "" when
// it is not written yet (/remember).
func WhereQuestion(what string) string {
	q := "Remember this"
	if what = strings.TrimSpace(what); what != "" {
		q += ": " + cutUTF8(strings.Join(strings.Fields(what), " "), 300)
	}
	return q + " — session, project, or global (every session in every project)? " +
		"Or answer in your own words: nothing is saved, and the model gets them."
}

// ParseWhere reads the answer to the where question: a scope ("" for
// none) and what the person said besides (an option may carry "— <note>",
// as the TUI sends it; anything else is their own words, and no scope).
func ParseWhere(ans string) (scope, note string) {
	a := strings.TrimSpace(ans)
	for _, o := range []struct{ label, scope string }{
		{WhereSession, ScopeSession}, {WhereProject, ScopeProject}, {WhereGlobal, ScopeGlobal},
		// The labels before 2026-12-09, from a replayed transcript.
		{"yes, for this session", ScopeSession}, {"yes, for this project", ScopeProject}, {"yes, everywhere", ScopeGlobal},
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

// AsksToRemember reports whether a person's message asks to keep
// something (a clause that starts "remember", "from now on", ...; the
// trigger's pattern, trigger.go).
func AsksToRemember(text string) bool { return userRememberRx.MatchString(text) }
