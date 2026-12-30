// Package yourasks keeps the person's asks: their questions and requests
// to agents, the mirror of Waiting on you (docs/asks.md "Your questions
// and requests: the other direction"). dund holds one Store, in its
// directory (File), for every session it runs.
//
// Each item quotes the person's words and the message they came from, has
// one state and one condensed resolution, its sources, the plan steps and
// sub-agents on it, and its links (came from, merged). The agent records
// and moves items (Record: heard, working, answered, done); the person
// accepts, drops, reopens, re-words, splits and merges them (Person).
// Nothing the agent sends reaches the person's states: Record refuses
// accepted and dropped, and an archived item, whatever the words around
// them. Nothing archives itself: an item leaves the open list only by the
// person's act, and a session forgotten or archived leaves its items as
// they are.
package yourasks

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/findings"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// File is the store's name in its State.
const File = "your-asks.json"

// State keeps bytes by name, durably: plansvc's (dund's directory).
type State = plansvc.State

// The bounds of what the agent writes: the person's words are a quote, a
// resolution a line or two.
const (
	maxWords      = 1000
	maxResolution = 400
	maxLinks      = 20
)

// Who records: the principal, the session (its parents, its sub-agent)
// and the session's name and folder as dund knows them.
type Who struct {
	Owner     string
	Session   string
	Chain     []string
	Agent     string
	Name      string
	Workspace string
}

// Store is the items, kept in State.
type Store struct {
	st State
	// Now is the clock (tests set it).
	Now func() time.Time
	// Decided: the person answered an ask whose subject is item id
	// (plansvc.Asks.Decided; nil none). Its steps then stay as they are,
	// the person's merge of it is refused, and no agent changes the done
	// when of it or of an item from it (a fix: its check is what they
	// approved).
	Decided func(id string) bool

	mu    sync.Mutex
	next  int
	items []proto.YourAsk
}

type file struct {
	Next  int             `json:"next"`
	Items []proto.YourAsk `json:"items"`
}

// Open reads the items kept in st. A file that does not read is kept
// aside (.bad) and the store starts empty.
func Open(st State) *Store {
	s := &Store{st: st, Now: time.Now}
	b, err := st.ReadState(File)
	if err != nil || len(b) == 0 {
		return s
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("your asks: %s: %v (kept as %s.bad)", File, err, File)
		_ = st.WriteState(File+".bad", b)
		return s
	}
	s.next, s.items = f.Next, f.Items
	readSide(st, s.items)
	return s
}

// saveLocked writes SideFile, then File without SideFile's fields.
func (s *Store) saveLocked() error {
	main, side := splitSide(s.items)
	b, err := json.MarshalIndent(side, "", "  ")
	if err == nil {
		err = s.st.WriteState(SideFile, b)
	}
	if err != nil {
		return err
	}
	b, err = json.MarshalIndent(file{Next: s.next, Items: main}, "", "  ")
	if err == nil {
		err = s.st.WriteState(File, b)
	}
	return err
}

// related: item it is w's to work on: heard in w's session, in a session
// above it (a plan owner works its spawner's request), or below it.
func related(it *proto.YourAsk, w Who) bool {
	return it.Owner == w.Owner && (it.Session == w.Session || slices.Contains(w.Chain, it.Session) || slices.Contains(it.Chain, w.Session))
}

func (s *Store) findLocked(id string) *proto.YourAsk {
	for i := range s.items {
		if s.items[i].ID == id {
			return &s.items[i]
		}
	}
	return nil
}

// agentState is st as the agent may set it, or why not.
func agentState(kind, st string) (string, error) {
	st = strings.ToLower(strings.TrimSpace(st))
	switch st {
	case proto.YoursHeard, proto.YoursWorking:
		return st, nil
	case proto.YoursAnswered:
		if kind != proto.YoursQuestion {
			return "", fmt.Errorf("a %s is done, not answered: --state done", kind)
		}
		return st, nil
	case proto.YoursDone:
		if kind == proto.YoursQuestion {
			return "", errors.New("a question is answered, not done: --state answered")
		}
		return st, nil
	case proto.YoursAccepted, proto.YoursDropped, "archived":
		return "", fmt.Errorf("%s is the person's: they accept or drop an item themselves; set answered or done and say so", st)
	}
	return "", fmt.Errorf("state %q: heard, working, answered (a question) or done (a request)", st)
}

func checkResolution(r string) error {
	if len(r) > maxResolution || strings.Count(strings.TrimSpace(r), "\n") > 1 {
		return fmt.Errorf("a resolution is a line or two (at most %d characters): the answer or what was done; the rest goes in the chat", maxResolution)
	}
	return nil
}

func union(have, add []string) []string {
	for _, a := range add {
		if a = strings.TrimSpace(a); a != "" && !slices.Contains(have, a) {
			have = append(have, a)
		}
	}
	if len(have) > maxLinks {
		have = have[len(have)-maxLinks:]
	}
	return have
}

func clone(it proto.YourAsk) proto.YourAsk {
	b, _ := json.Marshal(it)
	var c proto.YourAsk
	_ = json.Unmarshal(b, &c)
	return c
}

// Record applies the agent's adds, then its sets, for w: all of them, or
// none and why. It returns each item added, refined or changed, in order.
func (s *Store) Record(w Who, adds []proto.YourAskAdd, sets []proto.YourAskSet) ([]proto.YourAsk, error) {
	return s.record(w, recording{adds: adds, sets: sets})
}

// Suggest keeps a discussion's suggestion on its item (one at a time: a
// newer one replaces it) for the person to apply or dismiss; nothing of
// it is the item's until they apply it.
func (s *Store) Suggest(w Who, g proto.YourAskSuggestion) ([]proto.YourAsk, error) {
	return s.record(w, recording{suggest: &g})
}

type recording struct {
	adds    []proto.YourAskAdd
	sets    []proto.YourAskSet
	suggest *proto.YourAskSuggestion
}

// checkSuggestion is g as kept on it, or why not: an open item, a change
// to at least one of its words, condensed answer or done when.
func checkSuggestion(it *proto.YourAsk, g proto.YourAskSuggestion, now time.Time) (proto.YourAskSuggestion, error) {
	if it.Archived != nil {
		return g, fmt.Errorf("item %s is archived (%s by the person): nothing to suggest for it", it.ID, it.State)
	}
	g.ID = it.ID
	g.Words, g.Resolution, g.DoneWhen, g.Why = strings.TrimSpace(g.Words), strings.TrimSpace(g.Resolution), strings.TrimSpace(g.DoneWhen), strings.TrimSpace(g.Why)
	if g.Words == it.Words {
		g.Words = ""
	}
	if g.Resolution == it.Resolution {
		g.Resolution = ""
	}
	if g.DoneWhen == it.DoneWhen {
		g.DoneWhen = ""
	}
	if g.Words == "" && g.Resolution == "" && g.DoneWhen == "" {
		return g, fmt.Errorf("item %s: a suggestion changes its --words, --resolution or --done-when", it.ID)
	}
	if len(g.Words) > maxWords {
		return g, fmt.Errorf("item %s: the words are a quote (at most %d characters)", it.ID, maxWords)
	}
	if err := checkResolution(g.Resolution); err != nil {
		return g, fmt.Errorf("item %s: %w", it.ID, err)
	}
	if len(g.Why) > maxResolution {
		g.Why = g.Why[:maxResolution]
	}
	g.At = now
	return g, nil
}

func (s *Store) record(w Who, r recording) ([]proto.YourAsk, error) {
	adds, sets := r.adds, r.sets
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	// Work on a copy: a refusal anywhere leaves the store as it was.
	items := make([]proto.YourAsk, len(s.items))
	for i := range s.items {
		items[i] = clone(s.items[i])
	}
	next := s.next
	find := func(id string) *proto.YourAsk {
		for i := range items {
			if items[i].ID == id {
				return &items[i]
			}
		}
		return nil
	}
	var batch []string // the ids of this record's adds, in order (#N)
	var out []string
	mine := func(id string) (*proto.YourAsk, error) {
		it := find(strings.TrimSpace(id))
		switch {
		case it == nil:
			return nil, fmt.Errorf("no item %q (dunctl asks ls lists this session's)", id)
		case !related(it, w):
			return nil, fmt.Errorf("item %s is not this session's", id)
		}
		return it, nil
	}
	for i, a := range adds {
		n := i + 1
		words := strings.TrimSpace(a.Words)
		if words == "" {
			return nil, fmt.Errorf("ask %d: the person's words, quoted exactly", n)
		}
		if len(words) > maxWords {
			return nil, fmt.Errorf("ask %d: quote the words that ask it (at most %d characters), not the whole message", n, maxWords)
		}
		if strings.TrimSpace(a.Message.Text) == "" {
			return nil, fmt.Errorf("ask %d: no message of the person's to quote", n)
		}
		if a.Refines != "" {
			it, err := mine(a.Refines)
			if err != nil {
				return nil, fmt.Errorf("ask %d: %w", n, err)
			}
			if it.Archived != nil {
				return nil, fmt.Errorf("ask %d: item %s is archived (%s by the person): a new ask is a new item", n, it.ID, it.State)
			}
			it.More = append(it.More, a.Message)
			it.History = append(it.History, proto.YourAskChange{At: now, State: it.State, By: proto.YoursByAgent, What: "refined: " + words})
			batch = append(batch, it.ID)
			out = append(out, it.ID)
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(a.Kind))
		if !slices.Contains([]string{proto.YoursQuestion, proto.YoursRequest, proto.YoursInvestigation, proto.YoursMeeting}, kind) {
			return nil, fmt.Errorf("ask %d: its kind, question or request", n)
		}
		from := strings.TrimSpace(a.From)
		if strings.HasPrefix(from, "#") {
			k, err := strconv.Atoi(from[1:])
			if err != nil || k < 1 || k >= n {
				return nil, fmt.Errorf("ask %d: from %s: #N names an earlier ask of this call (#1 to #%d)", n, from, n-1)
			}
			from = batch[k-1]
		} else if from != "" {
			if _, err := mine(from); err != nil {
				return nil, fmt.Errorf("ask %d: from: %w", n, err)
			}
		}
		fixes := strings.ToLower(strings.TrimSpace(a.Fixes))
		if fixes != "" {
			inv := find(from)
			if kind != proto.YoursRequest || inv == nil || inv.Kind != proto.YoursInvestigation ||
				!slices.ContainsFunc(inv.Findings, func(f proto.Finding) bool { return f.ID == fixes }) {
				return nil, fmt.Errorf("ask %d: fixes %s: a request from an investigation that has that finding", n, fixes)
			}
			if s.Decided != nil && !s.Decided(from) {
				return nil, fmt.Errorf("ask %d: fixes %s: a fix starts from the person's pick of ask:%s's findings, and there is none", n, fixes, from)
			}
		}
		dw := strings.TrimSpace(a.DoneWhen)
		switch kind { // fixed done whens (docs/notes/intake.md)
		case proto.YoursQuestion:
			if dw == "" {
				dw = proto.QuestionDoneWhen
			}
		case proto.YoursInvestigation:
			dw = proto.ReportDoneWhen
		case proto.YoursMeeting:
			dw = proto.MeetingDoneWhen
		}
		if dw == "" {
			return nil, fmt.Errorf("ask %d: a request's done when: what makes it done, checkable (\"merged to dev and deployed on prod\"), from the person's words or the project's asks.done_when", n)
		}
		next++
		it := proto.YourAsk{ID: "ya" + strconv.Itoa(next), Owner: w.Owner, Session: w.Session, Chain: slices.Clone(w.Chain), Agent: w.Agent,
			Name: w.Name, Workspace: w.Workspace, Kind: kind, Words: words, Message: a.Message, State: proto.YoursHeard, From: from, Created: now,
			Fixes: fixes, DoneWhen: dw, DoneWhenBy: proto.YoursByAgent,
			History: []proto.YourAskChange{{At: now, State: proto.YoursHeard, By: proto.YoursByAgent}}}
		items = append(items, it)
		batch = append(batch, it.ID)
		out = append(out, it.ID)
	}
	for _, c := range sets {
		it, err := mine(c.ID)
		if err != nil {
			return nil, err
		}
		if it.Archived != nil {
			return nil, fmt.Errorf("item %s is archived (%s by the person): it is theirs now; a new ask is a new item", it.ID, it.State)
		}
		res := strings.TrimSpace(c.Resolution)
		if err := checkResolution(res); err != nil {
			return nil, fmt.Errorf("item %s: %w", it.ID, err)
		}
		st := it.State
		if c.State != "" {
			if st, err = agentState(it.Kind, c.State); err != nil {
				return nil, fmt.Errorf("item %s: %w", it.ID, err)
			}
		}
		if (st == proto.YoursAnswered || st == proto.YoursDone) && res == "" && it.Resolution == "" {
			return nil, fmt.Errorf("item %s: %s needs its resolution: --resolution \"<the answer, or what was done, in a line or two>\"", it.ID, st)
		}
		var what []string
		if dw := strings.TrimSpace(c.DoneWhen); dw != "" && dw != it.DoneWhen {
			if it.DoneWhenBy == proto.YoursByYou {
				return nil, fmt.Errorf("item %s: its done when is the person's (%q): they change it", it.ID, it.DoneWhen)
			}
			if s.Decided != nil && (s.Decided(it.ID) || (it.From != "" && s.Decided(it.From))) {
				return nil, fmt.Errorf("item %s: its done when is what the person approved (%q): only they change it", it.ID, it.DoneWhen)
			}
			it.DoneWhen, it.DoneWhenBy = dw, proto.YoursByAgent
			what = append(what, "done when: "+dw)
		}
		if rep := strings.TrimSpace(c.Report); rep != "" && rep != it.Report {
			switch {
			case it.Kind != proto.YoursInvestigation:
				return nil, fmt.Errorf("item %s: a report is an investigation's; this is a %s", it.ID, it.Kind)
			case it.Report != "":
				return nil, fmt.Errorf("item %s: its report is set (%s): a report is set once; a new report is a new investigation", it.ID, it.Report)
			case w.Session != it.Session && !slices.Contains(it.Agents, w.Session):
				return nil, fmt.Errorf("item %s: its report is set by its own session (%s) or the agent on it, not by another (a fix's child included)", it.ID, it.Session)
			}
			fs, err := findings.ParseFile(rep) // dund reads the report: an investigation returns findings (F20)
			if err != nil {
				return nil, fmt.Errorf("item %s: the report %s: %w", it.ID, rep, err)
			}
			for i := range fs {
				fs[i].Seen = seenBefore(items, it, fs[i].Lesson)
			}
			it.Report, it.Findings, it.Folder = rep, fs, w.Workspace
			what = append(what, fmt.Sprintf("report: %s (%d findings)", rep, len(fs)))
		}
		if st == proto.YoursDone && it.Kind == proto.YoursInvestigation && it.Report == "" {
			return nil, fmt.Errorf("item %s: an investigation is done when its report is in front of the person: --report <file>", it.ID)
		}
		evidence := union(it.Evidence, c.Evidence)
		if st == proto.YoursDone && it.Kind == proto.YoursInvestigation && len(evidence) == 0 {
			evidence = []string{"the report: " + it.Report}
		}
		if st == proto.YoursDone && len(evidence) == 0 {
			return nil, fmt.Errorf("item %s: done is its done when met (%s): give the --evidence that shows it (the commit on dev, the CI run, the deploy check); until it is met, keep it working with --progress \"<what is met so far>\"", it.ID, it.DoneWhen)
		}
		it.Evidence = evidence
		if p := strings.TrimSpace(c.Progress); p != "" && p != it.Progress {
			if err := checkResolution(p); err != nil {
				return nil, fmt.Errorf("item %s: progress: %w", it.ID, err)
			}
			it.Progress = p
			what = append(what, "progress: "+p)
		}
		if st == proto.YoursDone || st == proto.YoursAnswered {
			it.Progress = ""
		}
		if res != "" && res != it.Resolution {
			it.Resolution = res
			what = append(what, "resolution: "+res)
		}
		if (len(c.Lessons) > 0 || c.Refused != "") && w.Session != it.Session {
			return nil, fmt.Errorf("item %s: a lesson's outcome and a refusal are set by the item's own session (%s), which starts the work approved on it; not by a fix's", it.ID, it.Session)
		}
		if r := strings.TrimSpace(c.Refused); r != "" && r != it.Refused {
			if err := checkResolution(r); err != nil {
				return nil, fmt.Errorf("item %s: refused: %w", it.ID, err)
			}
			it.Refused = r
			what = append(what, "refused: "+r)
		}
		for _, l := range c.Lessons {
			l.Finding = strings.ToLower(strings.TrimSpace(l.Finding))
			switch {
			case it.Kind != proto.YoursInvestigation || !slices.ContainsFunc(it.Findings, func(f proto.Finding) bool { return f.ID == l.Finding && f.Lesson == l.Key }):
				return nil, fmt.Errorf("item %s: lesson %s of %s: a finding of an investigation's, with that lesson", it.ID, l.Key, l.Finding)
			case l.State != proto.LessonProposed && l.State != proto.LessonStarted && l.State != proto.LessonRejected:
				return nil, fmt.Errorf("item %s: lesson %s: state %q (proposed, started or rejected)", it.ID, l.Key, l.State)
			}
			it.Lessons = lessonInto(it.Lessons, l)
			what = append(what, "lesson "+l.Key+": "+l.State)
		}
		if len(c.Items) > 0 && it.Kind != proto.YoursMeeting {
			return nil, fmt.Errorf("item %s: items are a meeting's; this is a %s", it.ID, it.Kind)
		}
		if items := union(it.Items, c.Items); len(items) != len(it.Items) {
			it.Items = items
			what = append(what, "items: "+strings.Join(c.Items, ", "))
		}
		if agents := union(it.Agents, c.Agents); len(agents) != len(it.Agents) {
			switch {
			case actAsk(items, it.ID):
				return nil, fmt.Errorf("item %s: dund made it from the person's approval: its agent is the child dund started, never set by a session", it.ID)
			case w.Session != it.Session:
				return nil, fmt.Errorf("item %s: its agents are set by its own session (%s), which spawns them", it.ID, it.Session)
			}
		}
		if steps := union(it.Steps, c.Steps); len(steps) != len(it.Steps) && s.Decided != nil && s.Decided(it.ID) {
			return nil, fmt.Errorf("item %s: the person answered the ask on its step: its steps stay as they are", it.ID)
		}
		it.Sources, it.Steps, it.Agents = union(it.Sources, c.Sources), union(it.Steps, c.Steps), union(it.Agents, c.Agents)
		if st != it.State || len(what) > 0 {
			it.State = st
			it.History = append(it.History, proto.YourAskChange{At: now, State: st, By: proto.YoursByAgent, What: strings.Join(what, "; ")})
		}
		if !slices.Contains(out, it.ID) {
			out = append(out, it.ID)
		}
	}
	if g := r.suggest; g != nil {
		it, err := mine(g.ID)
		if err != nil {
			return nil, err
		}
		sg, err := checkSuggestion(it, *g, now)
		if err != nil {
			return nil, err
		}
		it.Suggestion = &sg
		if !slices.Contains(out, it.ID) {
			out = append(out, it.ID)
		}
	}
	prev, prevNext := s.items, s.next
	s.items, s.next = items, next
	if err := s.saveLocked(); err != nil {
		s.items, s.next = prev, prevNext
		return nil, fmt.Errorf("your asks: not kept: %w", err)
	}
	return s.copiesLocked(out), nil
}

func (s *Store) copiesLocked(ids []string) []proto.YourAsk {
	out := make([]proto.YourAsk, 0, len(ids))
	for _, id := range ids {
		if it := s.findLocked(id); it != nil {
			out = append(out, clone(*it))
		}
	}
	return out
}

// List is owner's items, oldest first.
func (s *Store) List(owner string) []proto.YourAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []proto.YourAsk
	for _, it := range s.items {
		if it.Owner == owner {
			out = append(out, clone(it))
		}
	}
	return out
}

// OpenOf is the open items w works on (related), oldest first.
func (s *Store) OpenOf(w Who) []proto.YourAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []proto.YourAsk
	for i := range s.items {
		if it := &s.items[i]; it.Archived == nil && related(it, w) {
			out = append(out, clone(*it))
		}
	}
	return out
}

// OwnerItems is owner's items, every session's, oldest first: the open
// ones (what intake searches for its targets, docs/notes/intake.md), and
// the archived ones too when archived (F20's lessons and fixes). Reading
// is open (one dot); changing stays related's.
func (s *Store) OwnerItems(owner string, archived bool) []proto.YourAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []proto.YourAsk
	for i := range s.items {
		if it := &s.items[i]; (archived || it.Archived == nil) && it.Owner == owner {
			out = append(out, clone(*it))
		}
	}
	return out
}

// Get is owner's item id.
func (s *Store) Get(owner, id string) (proto.YourAsk, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it := s.findLocked(id); it != nil && it.Owner == owner {
		return clone(*it), true
	}
	return proto.YourAsk{}, false
}

// SetTold records on owner's item id what its session was told of the
// person's act: why it was not (untold, "" it was), and how many of their
// words in its discussion it has heard (said, 0 unchanged).
func (s *Store) SetTold(owner, id, untold string, said int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it := s.findLocked(id)
	if it == nil || it.Owner != owner {
		return
	}
	if said == 0 {
		said = it.SaidTold
	}
	if it.Untold == untold && it.SaidTold == said {
		return
	}
	it.Untold, it.SaidTold = untold, said
	if err := s.saveLocked(); err != nil {
		log.Printf("your asks: %v", err)
	}
}

// ErrNoItem: no such item of the person's.
var ErrNoItem = errors.New("no such item of yours")

// Person applies the person's operation q to owner's items: the items it
// changed (or made), in order.
func (s *Store) Person(owner string, q proto.YourAsks) ([]proto.YourAsk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	at := now
	get := func(id string) (*proto.YourAsk, error) {
		it := s.findLocked(strings.TrimSpace(id))
		if it == nil || it.Owner != owner {
			return nil, ErrNoItem
		}
		return it, nil
	}
	note := func(it *proto.YourAsk, st, what string) {
		it.History = append(it.History, proto.YourAskChange{At: now, State: st, By: proto.YoursByYou, What: what})
	}
	var out []string
	switch q.Op {
	case proto.YoursAccept, proto.YoursDrop:
		it, err := get(q.Item)
		if err != nil {
			return nil, err
		}
		if it.Archived != nil {
			return nil, fmt.Errorf("item %s is archived already (%s)", it.ID, it.State)
		}
		st := proto.YoursAccepted
		if q.Op == proto.YoursDrop {
			st = proto.YoursDropped
		}
		it.State, it.Archived, it.Suggestion = st, &at, nil
		note(it, st, strings.TrimSpace(q.Note))
		out = append(out, it.ID)
	case proto.YoursReopen:
		it, err := get(q.Item)
		if err != nil {
			return nil, err
		}
		if it.Archived == nil && it.State != proto.YoursAnswered && it.State != proto.YoursDone {
			return nil, fmt.Errorf("item %s is open (%s)", it.ID, it.State)
		}
		it.State, it.Archived, it.Into = proto.YoursHeard, nil, ""
		note(it, proto.YoursHeard, "reopened")
		out = append(out, it.ID)
	case proto.YoursArchiveAnswered:
		for i := range s.items {
			it := &s.items[i]
			if it.Owner != owner || it.Archived != nil || it.State != proto.YoursAnswered {
				continue
			}
			if q.Of != "" && it.Session != q.Of && !slices.Contains(it.Chain, q.Of) {
				continue
			}
			it.Archived = &at
			note(it, it.State, "archived")
			out = append(out, it.ID)
		}
	case proto.YoursReword:
		it, err := get(q.Item)
		if err != nil {
			return nil, err
		}
		if len(q.Words) != 1 || strings.TrimSpace(q.Words[0]) == "" {
			return nil, errors.New("re-word: the new words")
		}
		was := it.Words
		it.Words = strings.TrimSpace(q.Words[0])
		note(it, it.State, "re-worded from: "+was)
		out = append(out, it.ID)
	case proto.YoursDoneWhen:
		it, err := get(q.Item)
		if err != nil {
			return nil, err
		}
		if len(q.Words) != 1 || strings.TrimSpace(q.Words[0]) == "" {
			return nil, errors.New("done when: what makes it done")
		}
		it.DoneWhen, it.DoneWhenBy = strings.TrimSpace(q.Words[0]), proto.YoursByYou
		if it.Archived == nil && it.State == proto.YoursDone {
			it.State = proto.YoursWorking // met for the old done when, not this one
		}
		note(it, it.State, "done when: "+it.DoneWhen)
		out = append(out, it.ID)
	case proto.YoursSplit:
		it, err := get(q.Item)
		if err != nil {
			return nil, err
		}
		var parts []string
		for _, w := range q.Words {
			if w = strings.TrimSpace(w); w != "" {
				parts = append(parts, w)
			}
		}
		if len(parts) < 2 {
			return nil, errors.New("split: the words of each part, two or more")
		}
		it.Words = parts[0]
		note(it, it.State, "split")
		out = append(out, it.ID)
		base := clone(*it)
		for _, w := range parts[1:] {
			s.next++
			n := proto.YourAsk{ID: "ya" + strconv.Itoa(s.next), Owner: owner, Session: base.Session, Chain: base.Chain, Agent: base.Agent,
				Name: base.Name, Workspace: base.Workspace, Kind: base.Kind, Words: w, Message: base.Message, State: proto.YoursHeard,
				DoneWhen: base.DoneWhen, DoneWhenBy: base.DoneWhenBy,
				From: base.From, Created: now, Archived: nil,
				History: []proto.YourAskChange{{At: now, State: proto.YoursHeard, By: proto.YoursByYou, What: "split from " + base.ID}}}
			s.items = append(s.items, n)
			out = append(out, n.ID)
		}
	case proto.YoursMerge:
		it, err := get(q.Item)
		if err != nil {
			return nil, err
		}
		into, err := get(q.Into)
		if err != nil {
			return nil, err
		}
		if it.ID == into.ID {
			return nil, errors.New("merge: an item into another")
		}
		if it.Archived != nil || into.Archived != nil {
			return nil, errors.New("merge: two open items")
		}
		if s.Decided != nil && (s.Decided(it.ID) || s.Decided(into.ID)) {
			return nil, errors.New("merge: you answered an ask on one of them: what you approved is for that item alone")
		}
		into.More = append(into.More, proto.YourQuote{ID: it.Message.ID, At: it.Message.At, Text: it.Words})
		into.More = append(into.More, it.More...)
		into.Merged = union(into.Merged, append([]string{it.ID}, it.Merged...))
		into.Sources, into.Steps, into.Agents = union(into.Sources, it.Sources), union(into.Steps, it.Steps), union(into.Agents, it.Agents)
		note(into, into.State, "merged "+it.ID+": "+it.Words)
		it.Into, it.Archived = into.ID, &at
		note(it, it.State, "merged into "+into.ID)
		out = append(out, into.ID, it.ID)
	case proto.YoursApply, proto.YoursDismiss:
		it, err := get(q.Item)
		if err != nil {
			return nil, err
		}
		g := it.Suggestion
		if g == nil {
			return nil, fmt.Errorf("item %s has no suggestion", it.ID)
		}
		it.Suggestion = nil
		if q.Op == proto.YoursDismiss {
			note(it, it.State, "suggestion set aside")
			out = append(out, it.ID)
			break
		}
		if it.Archived != nil {
			return nil, fmt.Errorf("item %s is archived (%s): reopen it first", it.ID, it.State)
		}
		var what []string
		if g.Words != "" {
			what = append(what, "re-worded from: "+it.Words)
			it.Words = g.Words
		}
		if g.DoneWhen != "" {
			it.DoneWhen, it.DoneWhenBy = g.DoneWhen, proto.YoursByYou
			if it.State == proto.YoursDone {
				it.State = proto.YoursWorking // met for the old done when, not this one
			}
			what = append(what, "done when: "+g.DoneWhen)
		}
		if g.Resolution != "" {
			it.Resolution = g.Resolution
			what = append(what, "resolution: "+g.Resolution)
		}
		note(it, it.State, "applied its discussion's suggestion: "+strings.Join(what, "; "))
		out = append(out, it.ID)
	default:
		return nil, fmt.Errorf("your asks: no operation %q", q.Op)
	}
	if len(out) > 0 {
		if err := s.saveLocked(); err != nil {
			return nil, fmt.Errorf("your asks: not kept: %w", err)
		}
	}
	return s.copiesLocked(out), nil
}

// lessonInto merges l into ls by its finding: a field l leaves "" keeps
// the one kept.
func lessonInto(ls []proto.LessonOutcome, l proto.LessonOutcome) []proto.LessonOutcome {
	for i := range ls {
		if ls[i].Finding != l.Finding {
			continue
		}
		o := &ls[i]
		o.State = l.State
		for _, f := range []struct {
			to *string
			v  string
		}{{&o.Fix, l.Fix}, {&o.Proposal, l.Proposal}, {&o.File, l.File}, {&o.Line, l.Line}, {&o.Item, l.Item}} {
			if f.v != "" {
				*f.to = f.v
			}
		}
		return ls
	}
	return append(ls, l)
}

// seenBefore is the first finding with lesson in it's owner's other
// investigations (archived too, any session's), nil none (F20: a lesson
// found twice).
func seenBefore(items []proto.YourAsk, it *proto.YourAsk, lesson string) *proto.FindingSeen {
	if lesson == "" {
		return nil
	}
	var first *proto.FindingSeen
	var at time.Time
	for _, x := range items {
		if x.ID == it.ID || x.Owner != it.Owner || x.Kind != proto.YoursInvestigation {
			continue
		}
		for _, f := range x.Findings {
			if f.Lesson == lesson && (first == nil || x.Created.Before(at)) {
				first, at = &proto.FindingSeen{Item: proto.KindAsk + ":" + x.ID, Finding: f.ID, Claim: f.Claim, Fix: f.Fix}, x.Created
			}
		}
	}
	return first
}
