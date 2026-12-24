package plansvc

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
)

// Data is a stored plan: the graph and the host's fields beside it. As
// JSON it is dun's <session>.plan.json sidecar, so a session's plan written
// before this package loads as it is.
//
// Archived: ids /plan clear set aside, finished trees the graph keeps so
// edges stay valid, and every view of the plan leaves out (HideArchived).
// By: who wrote a node when it was not the agent (an older session's done
// nodes the idle suggestion call recorded: "suggest"); taskgraph's node has
// no such field. Mode and Approved: the removed plan mode's flags, kept so a
// rewrite does not lose them. Reopens: the reasons each step was sent back
// for, kept by a host whose store keeps them (Service); dun's engine keeps
// its own (per run), so it writes none.
type Data struct {
	Graph    taskgraph.Graph     `json:"graph"`
	Mode     bool                `json:"mode,omitempty"`
	Approved bool                `json:"approved,omitempty"`
	Archived []string            `json:"archived,omitempty"`
	By       map[string]string   `json:"by,omitempty"`
	Reopens  map[string][]string `json:"reopens,omitempty"`
	// Conversation is the conversation id the plan belongs to, written
	// only for a conversation after the first: a first conversation's
	// sidecar is the legacy <session>.plan.json and carries none, so
	// reading it needs no marker. A sidecar under a .cN name whose
	// Conversation names another conversation is not that conversation's.
	Conversation string `json:"conversation,omitempty"`
	// Asked: the question of each step's ask the host has kept for the
	// person (a step's ask: field, applied from the plan file), so the
	// same ask is kept once.
	Asked map[string]string `json:"asked,omitempty"`
	// Preamble: the plan text's free text between "# Plan:" and the first
	// step, for a host that keeps it here (dun's engine keeps preamble.md).
	Preamble string `json:"preamble,omitempty"`
}

// UnmarshalJSON reads a sidecar written before agentkit's plan node became
// title, details, done_when and needs: a node's goal and notes become its
// details (goal, a blank line, notes; an empty part is skipped), and its
// files are dropped. A node that already has details keeps them.
func (d *Data) UnmarshalJSON(b []byte) error {
	type plain Data
	if err := json.Unmarshal(b, (*plain)(d)); err != nil {
		return err
	}
	var old struct {
		Graph struct {
			Nodes []struct {
				Goal  string `json:"goal"`
				Notes string `json:"notes"`
			} `json:"nodes"`
		} `json:"graph"`
	}
	if json.Unmarshal(b, &old) != nil || len(old.Graph.Nodes) != len(d.Graph.Nodes) {
		return nil
	}
	for i, o := range old.Graph.Nodes {
		if n := d.Graph.Nodes[i]; n != nil && n.Details == "" {
			n.Details = strings.Join(slices.DeleteFunc([]string{o.Goal, o.Notes}, func(s string) bool { return s == "" }), "\n\n")
		}
	}
	return nil
}

// Clone is a deep copy of d.
func (d Data) Clone() Data {
	c := d
	c.Graph = d.Graph.Clone()
	c.Archived = slices.Clone(d.Archived)
	if d.By != nil {
		c.By = make(map[string]string, len(d.By))
		for k, v := range d.By {
			c.By[k] = v
		}
	}
	if d.Asked != nil {
		c.Asked = make(map[string]string, len(d.Asked))
		for k, v := range d.Asked {
			c.Asked[k] = v
		}
	}
	if d.Reopens != nil {
		c.Reopens = make(map[string][]string, len(d.Reopens))
		for k, v := range d.Reopens {
			c.Reopens[k] = slices.Clone(v)
		}
	}
	return c
}

// Visible is the graph as every view shows it: the archived nodes left out.
func (d Data) Visible() taskgraph.Graph {
	g := d.Graph.Clone()
	HideArchived(&g, d.Archived)
	return g
}

// HideArchived takes the archived nodes out of g. A component with a node
// shown is shown whole: a node reopened, or made after the archive with a
// need on an archived node, brings its archived neighbours back, so no edge
// dangles and nothing open hides. The ids stay archived: when the component
// finishes again, the next clear archives it again.
func HideArchived(g *taskgraph.Graph, archived []string) {
	if len(archived) == 0 {
		return
	}
	hid := map[string]bool{}
	for _, id := range archived {
		hid[id] = true
	}
	for _, n := range g.Nodes {
		if hid[n.ID] && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
			delete(hid, n.ID)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, n := range g.Nodes {
			for _, d := range n.Needs {
				if hid[n.ID] != hid[d] && g.Get(d) != nil {
					delete(hid, n.ID)
					delete(hid, d)
					changed = true
				}
			}
		}
	}
	g.Nodes = slices.DeleteFunc(g.Nodes, func(n *taskgraph.Node) bool { return hid[n.ID] })
}

// SessionFile is the plan sidecar of a dun session file:
// <session>.plan.json beside <session>.jsonl. It is the first
// conversation's; a later conversation's is SessionFileForConversation.
func SessionFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".plan.json"
}

// ConversationSuffix is the "cN" suffix of a conversation id after the
// first ("s.c2" -> "c2", "c2" -> "c2"), "" for the first conversation,
// an empty id, or an id with no recognisable .cN suffix. A plan, its
// plan file and its reports are keyed by this suffix, so the first
// conversation keeps the legacy paths and only a clear's successor
// gets a path of its own.
func ConversationSuffix(conv string) string {
	var rest string
	switch {
	case strings.HasPrefix(conv, "c"):
		rest = conv[1:]
	case strings.Contains(conv, ".c"):
		rest = conv[strings.LastIndex(conv, ".c")+2:]
	default:
		return ""
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 2 {
		return ""
	}
	return "c" + strconv.Itoa(n)
}

// SessionFileForConversation is the plan sidecar of conversation conv
// of a dun session file: the legacy SessionFile for the first
// conversation, <session>.cN.plan.json for a later one, so a cleared
// conversation's plan stays readable under its own id and the
// successor starts with no sidecar of its own.
func SessionFileForConversation(sessionFile, conv string) string {
	if s := ConversationSuffix(conv); s != "" {
		return strings.TrimSuffix(sessionFile, ".jsonl") + "." + s + ".plan.json"
	}
	return SessionFile(sessionFile)
}

// ReadForConversation reads conversation conv's plan sidecar for a
// dun session file; ok false when it has none, or when a marked
// sidecar names another conversation.
func ReadForConversation(sessionFile, conv string) (Data, bool) {
	d, ok := ReadFile(SessionFileForConversation(sessionFile, conv))
	if !ok || (d.Conversation != "" && d.Conversation != conv) {
		return Data{}, false
	}
	return d, true
}

// ReadFile reads a plan sidecar; ok false when it is missing or not a plan.
func ReadFile(path string) (Data, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Data{}, false
	}
	var d Data
	if json.Unmarshal(b, &d) != nil {
		return Data{}, false
	}
	return d, true
}

// WriteFile writes d as a plan sidecar, atomically.
func WriteFile(path string, d Data) error {
	b, err := json.MarshalIndent(d, "", " ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, append(b, '\n'), 0o600)
}

// Brief is a plan sidecar's brief (its open work in a few short lines), ""
// with no plan.
func Brief(path string) string {
	d, ok := ReadFile(path)
	if !ok {
		return ""
	}
	g := d.Visible()
	return g.Brief("")
}

// Mem keeps one plan's graph in memory and hands it to Save after each
// kept change (nil Save: a plan with no file). agentkit's taskgraph ships
// no store: the host provides it; Mem is a taskgraph.Store. One per plan,
// shared by every caller.
type Mem struct {
	mu sync.Mutex
	g  taskgraph.Graph
	// Save writes the plan out. If it fails the change is undone.
	Save func(g taskgraph.Graph) error
	// Hide takes the archived nodes out of a copy View hands out; Update's
	// function still sees the whole graph. Nil: nothing is archived.
	Hide func(g *taskgraph.Graph)
	// Stamp runs on each change before it is saved, with the graph before
	// it: dun's own values that follow from the change (a step's time box,
	// planfile.StampBoxes). Nil: planfile.StampBoxes at time.Now and
	// planfile.DefaultBox.
	Stamp func(prev, next *taskgraph.Graph)
	// rev counts the kept changes that changed the graph (an archive changes
	// only the host's list, not the graph).
	rev int
}

var _ taskgraph.Store = (*Mem)(nil)

// NewMem is a Mem holding g.
func NewMem(g taskgraph.Graph, save func(taskgraph.Graph) error, hide func(*taskgraph.Graph)) *Mem {
	return &Mem{g: g, Save: save, Hide: hide}
}

// Rev is the store's revision: how many kept changes changed the graph.
func (s *Mem) Rev() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

// View is the graph, the archived nodes hidden.
func (s *Mem) View(context.Context) (taskgraph.Graph, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.g.Clone()
	if s.Hide != nil {
		s.Hide(&g)
	}
	return g, nil
}

// Update changes the graph with fn and saves it; on an error nothing changes.
func (s *Mem) Update(_ context.Context, fn func(g *taskgraph.Graph) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.g.Clone()
	if err := fn(&next); err != nil {
		return err
	}
	if s.Stamp != nil {
		s.Stamp(&s.g, &next)
	} else {
		planfile.StampBoxes(&s.g, &next, time.Now(), planfile.DefaultBox)
	}
	if s.Save != nil {
		if err := s.Save(next); err != nil {
			return err
		}
	}
	if !reflect.DeepEqual(s.g, next) {
		s.rev++
	}
	s.g = next
	return nil
}

// Full is the whole graph, archived nodes too.
func (s *Mem) Full() taskgraph.Graph {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.g.Clone()
}
