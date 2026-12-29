package proto

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// An address names a session, a step of its plan, or an ask, anywhere
// (Carl 2026-12-17, 2026-12-28; docs/notes/coordinators-and-asks.md
// "The address"):
//
//	[<kind>:]<id>[#<step>][@<host>][?depth=N&depsDepth=N]
//
//   - kind is the namespace id is in: none (or dun) is a dun session;
//     ask is an ask; another agent's name is that agent's session. An
//     id shaped as an ask's (ya3, pa67, pag2) is an ask with no kind
//     written.
//   - id is the session's id (<session>.<sub> for a sub-agent), or the
//     ask's.
//   - #<step> is a step of the session's plan. # has this one meaning.
//     An ask has no steps of its own (its steps are its session's).
//   - @<host> is the dund it is on; none is this one.
//   - depth and depsDepth are a query's (dunctl q): how many levels of
//     containment and of needs to follow from it, a number or all (to
//     the bound, 16). No other param.
//
// Old forms read: dun#<rest> (the agent prefix before 2026-12-28) is
// <rest>. The old sub-agent alias <owner>#<n> now reads as step n of
// <owner>'s plan: nothing writes it since sub-agents are <owner>.<n>.

// KindAsk is an ask's kind: ask:ya3.
const KindAsk = "ask"

// Address is a parsed address.
type Address struct {
	// Kind is the namespace ID is in: "" a dun session, KindAsk an ask,
	// else another agent's name (its session).
	Kind string
	// ID is the session's id (<parent>.<sub> for a sub-agent) or the ask's.
	ID string
	// Step is a step of the session's plan ("" the session itself).
	Step string
	// Host is the dund it is on ("" this one).
	Host string
	// Depth and DepsDepth are the query's levels of containment and of
	// needs to follow (0: none).
	Depth, DepsDepth int
}

// askID is an ask's id: your asks' ya<N>, plan asks' pa<N>, the gateway's
// pag<N>.
var askID = regexp.MustCompile(`^(?:ya|pa|pag)[1-9][0-9]*$`)

// IsAskID: id is shaped as an ask's.
func IsAskID(id string) bool { return askID.MatchString(id) }

// maxDepth bounds a query's levels.
const maxDepth = 16

// ChildSession is in-process sub-agent n of session parent: <parent>.<n>.
// The only builder of the shape (increment 6a).
func ChildSession(parent string, n int) string { return parent + "." + strconv.Itoa(n) }

// ParseChildSession is the one read of a session id's shape (increment
// 6a, docs/notes/coordinators-and-asks.md): an in-process sub-agent's id,
// <parent>.<n>, split into its parent's id and its number. ok false for
// any other id. A row's parent is its SpawnedBy; this read is for what
// only the id names: the hosted path's routing and transcript file, and a
// row from an older dund or gateway that names no SpawnedBy for a hosted
// child (SessionSummary's decode, hostmodel's nodes). Since 6g it is a
// legacy read only: an older engine's or dund's ids, and the S.n
// transcripts on disk.
func ParseChildSession(id string) (parent string, n int, ok bool) {
	i := strings.LastIndexByte(id, '.')
	if i <= 0 || i == len(id)-1 {
		return "", 0, false
	}
	n, err := strconv.Atoi(id[i+1:])
	if err != nil || n < 1 || strings.ContainsAny(id[:i], ".#/@") {
		return "", 0, false
	}
	return id[:i], n, true
}

// LoadChildRow is the loader of a session row from a build older than
// SpawnedBy on every row (6a): such a row names a hosted sub-agent's
// parent only in its "parent" field and its id. It fills spawnedBy and
// agent from the id when the row names no SpawnedBy, so every reader takes
// SpawnedBy alone. SessionSummary's decode and dun-acp's read of `dun
// sessions --json` call it. Rollback (6g): needed only while a dund of
// v0.26.x can answer this build; goes after v0.27.x.
func LoadChildRow(id string, spawnedBy *string, agent *int) {
	if *spawnedBy != "" {
		return
	}
	if p, n, ok := ParseChildSession(id); ok {
		*spawnedBy = p
		if *agent == 0 {
			*agent = n
		}
	}
}

// PlanID is the id of the plan the address names a step of: the address
// without its step, host and query. dund's plans are its sessions' ids;
// the gateway's, another agent's session, <agent>:<sid>.
func (a Address) PlanID() string { return Address{Kind: a.Kind, ID: a.ID}.String() }

// StepAddress is step of plan's, written out: <plan>#<step> (plan a
// PlanID).
func StepAddress(session, step string) string { return Address{ID: session, Step: step}.String() }

// ParseAddress reads an address; the error says what is wrong with it.
func ParseAddress(s string) (Address, error) {
	var a Address
	in := strings.TrimSpace(s)
	rest := in
	if rest == "" {
		return a, errors.New("an empty address")
	}
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		if err := a.query(rest[i+1:]); err != nil {
			return Address{}, fmt.Errorf("%q: %w", in, err)
		}
		rest = rest[:i]
	}
	if i := strings.LastIndexByte(rest, '@'); i >= 0 {
		a.Host, rest = rest[i+1:], rest[:i]
		if !part(a.Host) {
			return Address{}, fmt.Errorf("%q: a host after @", in)
		}
	}
	if i := strings.IndexByte(rest, ':'); i >= 0 {
		a.Kind, rest = rest[:i], rest[i+1:]
		if !part(a.Kind) {
			return Address{}, fmt.Errorf("%q: a kind before :", in)
		}
	} else if r, ok := strings.CutPrefix(rest, "dun#"); ok {
		rest = r // the old agent prefix
	}
	if a.Kind == "dun" {
		a.Kind = ""
	}
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		a.Step, rest = rest[i+1:], rest[:i]
		if !part(a.Step) {
			return Address{}, fmt.Errorf("%q: a step after #", in)
		}
	}
	a.ID = rest
	if !part(a.ID) {
		return Address{}, fmt.Errorf("%q: no session or ask named", in)
	}
	if a.Kind == "" && IsAskID(a.ID) {
		a.Kind = KindAsk
	}
	if a.Kind == KindAsk {
		if !IsAskID(a.ID) {
			return Address{}, fmt.Errorf("%q: an ask's id is ya<N>, pa<N> or pag<N>", in)
		}
		if a.Step != "" {
			return Address{}, fmt.Errorf("%q: an ask has no steps of its own: a step is <session>#<step>", in)
		}
	}
	return a, nil
}

// part: s is one part of an address: not empty, none of the marks
// between parts, no space or comma.
func part(s string) bool { return s != "" && !strings.ContainsAny(s, "#@?:&=, \t\r\n") }

func (a *Address) query(q string) error {
	seen := map[string]bool{}
	for _, kv := range strings.Split(q, "&") {
		k, v, _ := strings.Cut(kv, "=")
		if k != "depth" && k != "depsDepth" {
			return fmt.Errorf("query param %q: only depth and depsDepth", k)
		}
		if seen[k] {
			return fmt.Errorf("query param %s twice", k)
		}
		seen[k] = true
		n, err := strconv.Atoi(v)
		if v == "all" {
			n, err = maxDepth, nil // every level there is, to the bound
		} else if err != nil || strings.TrimLeft(v, "0123456789") != "" || n > maxDepth {
			return fmt.Errorf("%s=%s: a number from 0 to %d, or all", k, v, maxDepth)
		}
		if k == "depth" {
			a.Depth = n
		} else {
			a.DepsDepth = n
		}
	}
	return nil
}

// String is the address written out, its defaults left out; an ask's
// kind is written (ask:ya3).
func (a Address) String() string {
	s := a.ID
	if a.Kind != "" && a.Kind != "dun" {
		s = a.Kind + ":" + s
	}
	if a.Step != "" {
		s += "#" + a.Step
	}
	if a.Host != "" {
		s += "@" + a.Host
	}
	var q []string
	level := func(n int) string {
		if n == maxDepth {
			return "all"
		}
		return strconv.Itoa(n)
	}
	if a.Depth > 0 {
		q = append(q, "depth="+level(a.Depth))
	}
	if a.DepsDepth > 0 {
		q = append(q, "depsDepth="+level(a.DepsDepth))
	}
	if len(q) > 0 {
		s += "?" + strings.Join(q, "&")
	}
	return s
}

// QueryResult answers the peer op "query" (dunctl q): the address asked,
// and the nodes reached from it: by containment up to its depth (an
// ask's steps; a session's plan's steps and its children, by SpawnedBy;
// a delegated step's owner's plan's steps), then from each of those by
// needs up to its depsDepth (a step's own needs and its needs on other
// plans' steps). Nodes are in the order reached, the asked one first.
// Chain is the asked session's (a step's: its plan's) parents, by
// SpawnedBy, up to its root, then PlanOwnerOf, the person: empty for an
// ask, or a host that keeps no sessions (a test's plans).
type QueryResult struct {
	Address string      `json:"address"`
	Chain   []string    `json:"chain,omitempty"`
	Nodes   []QueryNode `json:"nodes"`
	Edges   []QueryEdge `json:"edges,omitempty"`
}

// QueryNode is one node a query reached: its address, its kind (session,
// step, ask), its title and its state (a step's status, an ask's state;
// gone: a need's other side is not there).
type QueryNode struct {
	Address string `json:"address"`
	Kind    string `json:"kind"`
	Title   string `json:"title,omitempty"`
	State   string `json:"state,omitempty"`
	// Session is a session node's facts (nil: a step, an ask, or a host
	// that keeps no sessions): what `dunctl q <root>?depth=all` says of
	// each session in a coordinator's tree.
	Session *SessionFacts `json:"session,omitempty"`
}

// SessionFacts are a session's facts as dund knows them now (6f): Run is
// queued (waiting for a slot), busy, asking, idle (no turn: its engine
// runs, or has none and its next message starts it), done (a child whose
// step, discussion or chat ended, or that reported and gave its slot
// back), or stopped (the person's Stop or Stop all stopped it). Work is what it was spawned to do: "step <S>#<N>",
// "subject <key>", "brief"; "" a root. Asks are the open asks it raised,
// "ask:<id> <question>". Spent is the spend its engine last reported (nil:
// none). Report is the first line of its last report to its spawner.
type SessionFacts struct {
	Run    string   `json:"run"`
	Work   string   `json:"work,omitempty"`
	Asks   []string `json:"asks,omitempty"`
	Spent  *float64 `json:"spent,omitempty"`
	Report string   `json:"report,omitempty"`
}

// QueryEdge is From contains To, or From needs To.
type QueryEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

// The kinds of a QueryNode and of a QueryEdge.
const (
	QuerySession  = "session"
	QueryStep     = "step"
	QueryAsk      = "ask"
	QueryContains = "contains"
	QueryNeeds    = "needs"
)
