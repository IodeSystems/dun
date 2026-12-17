package proto

import (
	"strconv"
	"strings"
)

// An address names a session anywhere (Carl 2026-12-17; docs/multi-host.md):
//
//	[<agent>#]<session>[.<sub>][@<host>]
//
// dun#3.5@hz is session 3's sub-agent 5 on host hz. The agent defaults to
// dun, no host is this one, the session is the id dund shows, and a
// sub-agent's session id is <session>.<sub> (one level: sub-agents do not
// spawn). <owner>#<N>, the desk's name for a sub-agent before sub-agents
// were sessions, is read as <owner>.<N>.

// Address is a parsed address.
type Address struct {
	Agent   string // "" is dun
	Session string // the session's id: <parent>.<sub> for a sub-agent
	Host    string // "" is this host
}

// ChildSession is sub-agent n of session parent: <parent>.<n>.
func ChildSession(parent string, n int) string { return parent + "." + strconv.Itoa(n) }

// ParseAddress reads an address. ok is false for an empty session.
func ParseAddress(s string) (a Address, ok bool) {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		a.Host, s = s[i+1:], s[:i]
	}
	if i := strings.IndexByte(s, '#'); i >= 0 {
		head, tail := s[:i], s[i+1:]
		if n, err := strconv.Atoi(tail); err == nil && n > 0 && !strings.Contains(tail, ".") && looksLikeSession(head) {
			// The old alias <owner>#N: a sub-agent of a session.
			s = ChildSession(head, n)
		} else {
			a.Agent, s = head, tail
		}
	}
	if a.Agent == "dun" {
		a.Agent = ""
	}
	a.Session = s
	return a, s != ""
}

// looksLikeSession: s is a session id as dund makes them (a time, digits
// and dashes), not an agent's name. An agent is named in letters.
func looksLikeSession(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// String is the address written out, its defaults left out.
func (a Address) String() string {
	s := a.Session
	if a.Agent != "" && a.Agent != "dun" {
		s = a.Agent + "#" + s
	}
	if a.Host != "" {
		s += "@" + a.Host
	}
	return s
}
