package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/memory"
)

// Memory in lean (docs/lean.md "Memory"): the same stores, standing list and
// recall as the legacy profile's memory tool had (memories.go), reached
// through `dunctl memory search|add|rm`. The learning phase (strategy
// candidates) went with the legacy profile.

// leanMemoryParams are `dunctl memory …`'s params (ctl.Verbs).
type leanMemoryParams struct {
	Query    string   `json:"query"`
	Content  string   `json:"content"`
	Question string   `json:"question"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Tags     []string `json:"tags"`
	Scope    string   `json:"scope"`
	Global   bool     `json:"global"` // --scope global
	ID       string   `json:"id"`
	Why      string   `json:"why"`
	Source   string   `json:"source"`
}

// errMemoryOff is every memory verb's answer when the session keeps none.
var errMemoryOff = errors.New("memory is off in this session: it needs dund (and DUN_MEMORY=0 turns it off)")

// leanMemory opens the session's stores, as the default set's rebuild does
// (one link per harness tree: a child shares its parent's), and answers read
// on memory:<name>, strategy:<name> and constraint:<name>. It returns the
// finders recall searches (nil without a link).
func (h *Harness) leanMemory(dispatch agent.ToolDispatcher) (agent.ToolDispatcher, *memory.Finder, *memory.Finder) {
	h.memory.Store(nil)
	h.strategies.Store(nil)
	l := h.memLink()
	if l == nil {
		return dispatch, nil, nil
	}
	m := h.notesFor(l, h.cfg.Workspace)
	h.memory.Store(m)
	memF := memory.NewFinder(l, m, h.listedImportant)
	var stratF *memory.Finder
	if sl := h.stratLink(); sl != nil {
		s := h.strategiesFor(sl, h.cfg.Workspace)
		h.strategies.Store(s)
		stratF = memory.NewFinder(sl, s, h.listedImportant)
	}
	return memory.WithItemRead(dispatch, h.memStores), memF, stratF
}

// leanRecall is the proactive search over the notes (notify.go), the one
// part of the default set's preparer lean keeps: no docs server, no code
// index. nil without a finder.
func (h *Harness) leanRecall(memF, stratF *memory.Finder) agent.NotificationPreparer {
	if memF == nil {
		return nil
	}
	group := docGroup([]*memory.Store{h.memoryStore(), h.strategyStore()}, h.skillForDoc, h.isRulesDoc)
	home, _ := os.UserHomeDir()
	src := &hitSources{lean: true, display: func(p string) string { return displayPath(p, home, h.cfg.Workspace, h.cfg.ConfigDir) }}
	finder, fetch := withMemFinder(memF, nil, nil, src)
	if stratF != nil {
		finder, fetch = withMemFinder(stratF, finder, fetch, src)
	}
	return docsPreparer(h.store, finder, agent.FinderOpts{}, h.surfacing, h.meter.Estimate, fetch, group, h.skillForDoc, src, h.cfg.OnDocs)
}

// leanMemoryLine is the root's prompt line naming the memory commands, ""
// for a child or a session that keeps no notes.
func (h *Harness) leanMemoryLine() string {
	if h.memoryStore() == nil {
		return ""
	}
	if h.isChild() {
		return leanSystemMemoryChild
	}
	return leanSystemMemory
}

// leanSystemMemoryChild is a sub-agent's line: add and search, no rm. The
// notes it adds are tagged for its parent's review.
const leanSystemMemoryChild = "\nMemory: notes saved for this project come back when relevant. " +
	"`dunctl memory add \"<fact>\" --question \"<question it answers>\"` saves one (only what the code and docs cannot tell; --scope session for this session only, --scope global for all projects); " +
	"`dunctl memory search \"<words>\"`. You cannot remove notes."

const leanSystemMemory = "\nMemory: notes saved for this project come back to you when relevant. " +
	"`dunctl memory add \"<fact>\" --question \"<question it answers>\"` saves one (only what the code and docs cannot tell; see --help); " +
	"`dunctl memory search \"<words>\"`; `dunctl memory rm <id> --why \"…\" --source user|code`."

// leanStanding is the standing list (memories.go) on the root, worded for
// read; "" when there is none, and for a child: the list costs ~64 tokens
// plus ~10 per item (up to 12) on every child, and a child is short and
// scoped, so it gets recall (which then also surfaces the important items,
// as none is listed) and search, not the list.
func (h *Harness) leanStanding() string {
	if h.memoryStore() == nil || h.isChild() {
		return ""
	}
	return strings.Replace(h.standingBlock(), "with file_read on its path", "with read on its path", 1)
}

// leanMemoryHandlers registers memory.search, memory.add and memory.rm.
func (h *Harness) leanMemoryHandlers(srv *ctl.Server) {
	handler := func(curate bool, f func(ctx context.Context, h *Harness, c ctl.Caller, p leanMemoryParams) (string, error)) ctl.Handler {
		return func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
			ch, _ := c.Ref.(*Harness)
			if ch == nil {
				return nil, errors.New("no session for this token")
			}
			// A child reads, searches and adds notes; voiding stays with
			// the parent.
			if curate && c.Role != ctl.RoleParent {
				return nil, errors.New("not allowed: a sub-agent cannot remove notes; tell your parent in your report which note is wrong and why")
			}
			if ch.memoryStore() == nil {
				return nil, errMemoryOff
			}
			var p leanMemoryParams
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
			}
			out, err := f(ctx, ch, c, p)
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
	}
	srv.Handle("memory.search", handler(false, func(ctx context.Context, h *Harness, _ ctl.Caller, p leanMemoryParams) (string, error) {
		return h.leanMemorySearch(ctx, p.Query)
	}))
	srv.Handle("memory.add", handler(false, func(_ context.Context, h *Harness, c ctl.Caller, p leanMemoryParams) (string, error) {
		by := ""
		if c.Role == ctl.RoleChild {
			// Constraints are the user's rules: a child never hears the user.
			if strings.EqualFold(strings.TrimSpace(p.Kind), memory.KindConstraint) {
				return "", errors.New("not allowed: a sub-agent cannot add constraints; constraints come from the user — tell your parent in your report")
			}
			by = "child " + c.Session
			if h.cfg.LeanStep != "" {
				by += " step " + h.cfg.LeanStep
			}
			p.Tags = append(p.Tags, childNoteTag)
		}
		return h.leanMemoryAdd(p, by)
	}))
	srv.Handle("memory.rm", handler(true, func(_ context.Context, h *Harness, _ ctl.Caller, p leanMemoryParams) (string, error) {
		return h.leanMemoryRm(p)
	}))
}

// leanMemorySearch is one line per hit: its id, its scope and its question
// (or first line), best first.
func (h *Harness) leanMemorySearch(ctx context.Context, q string) (string, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return "", errors.New(`a query: dunctl memory search "<words>"`)
	}
	var lines []string
	seen := map[string]bool{}
	for _, f := range h.leanFinders() {
		hits, err := f.Find(ctx, []string{q})
		if err != nil {
			return "", err
		}
		for _, hit := range hits {
			if seen[hit.DocID] {
				continue
			}
			seen[hit.DocID] = true
			ref, title, ok := memory.ItemRef(hit.DocID)
			if !ok { // a remote layer's hit: no local file
				ref, title = hit.DocID, hit.Title
			}
			lines = append(lines, ref+" — "+oneLine(title, 120))
		}
	}
	if len(lines) == 0 {
		return "No notes match.", nil
	}
	return strings.Join(lines, "\n"), nil
}

// leanFinders are the session's finders, notes first, with nothing left out
// (the standing list's items too: search is asked, recall is not).
func (h *Harness) leanFinders() []*memory.Finder {
	var out []*memory.Finder
	if m := h.memoryStore(); m != nil {
		out = append(out, memory.NewFinder(h.memLink(), m, nil))
	}
	if s := h.strategyStore(); s != nil && h.stratLink() != nil {
		out = append(out, memory.NewFinder(h.stratLink(), s, nil))
	}
	return out
}

// childNoteTag marks a note a sub-agent wrote (its frontmatter `by:` says
// which); the parent finds them with `dunctl memory search from-child`.
const childNoteTag = "from-child"

// leanMemoryAdd is the memory tool's add (memory.Stores.Call). by is the
// note's provenance for a sub-agent's note, "" for the root's.
func (h *Harness) leanMemoryAdd(p leanMemoryParams, by string) (string, error) {
	a := map[string]any{"action": "add", "content": p.Content, "question": p.Question, "kind": p.Kind,
		"name": p.Name, "tags": p.Tags, "scope": p.Scope}
	if p.Global && p.Scope == "" {
		a["scope"] = memory.ScopeGlobal
	}
	return h.leanMemoryCallBy(a, by)
}

// leanMemoryRm is the memory tool's void. The id is kind:name, or a note's
// file path (recall names a hit by it).
func (h *Harness) leanMemoryRm(p leanMemoryParams) (string, error) {
	id := strings.TrimSpace(p.ID)
	if filepath.IsAbs(id) {
		ref, _, ok := memory.ItemRef(id)
		if !ok {
			return "", fmt.Errorf("no note at %s", id)
		}
		id = ref
	}
	if !strings.Contains(id, ":") {
		return "", fmt.Errorf("%q is not a note id: memory:<name> (dunctl memory search prints them)", id)
	}
	return h.leanMemoryCall(map[string]any{"action": "void", "old_text": id, "why": p.Why, "source": p.Source})
}

// leanMemoryCall applies one memory call; a refusal is an error.
func (h *Harness) leanMemoryCall(a map[string]any) (string, error) {
	return h.leanMemoryCallBy(a, "")
}

// leanMemoryCallBy is leanMemoryCall with the note's provenance.
func (h *Harness) leanMemoryCallBy(a map[string]any, by string) (string, error) {
	m := h.memoryStore()
	if m == nil {
		return "", errMemoryOff
	}
	raw, _ := json.Marshal(a)
	out := h.memoryCallBy(m, string(raw), by)
	if msg, bad := strings.CutPrefix(out, "memory: "); bad {
		return "", errors.New(msg)
	}
	return out, nil
}

// leanRemember is /remember in lean: the memory fork, forced to bash (the
// session's own tool, so the prompt prefix is the turn's and stays cached),
// and of its calls only `dunctl memory add` is run, here.
func (h *Harness) leanRemember(ctx context.Context, what string) (string, error) {
	var bash llm.ToolDef
	if s := h.Session; s != nil {
		for _, t := range s.Tools {
			if t.Function.Name == leanBash {
				bash = t
			}
		}
	}
	if bash.Function.Name == "" {
		return "", errors.New("this session has no bash to run dunctl memory add with")
	}
	results, err := h.fork(ctx, "remember", leanRememberWording.Replace(rememberInstruction(what)), bash, h.leanRememberRun)
	if err != nil {
		return "", err
	}
	return strings.Join(results, "; "), nil
}

// leanRememberWording turns the memory fork's instruction to dunctl's.
var leanRememberWording = strings.NewReplacer(
	"Save it with ONE memory call (action add),", "Save it with ONE bash call, `dunctl memory add \"<note>\" --question \"<question>\"`,",
	"one memory call (action add) per fact", "one bash call `dunctl memory add \"<note>\" --question \"<question>\"` per fact")

// leanRememberRun runs one forced bash call when it is only `dunctl memory
// add …`; anything else is not run.
func (h *Harness) leanRememberRun(args string) string {
	var a struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal([]byte(args), &a)
	words, ok := leanAskWords(a.Command)
	if !ok || len(words) < 3 || words[0] != ctl.Cmd {
		return "not run: not a plain dunctl memory add"
	}
	v, params, _, _, err := ctl.Parse(words[1:])
	if err != nil {
		return "not saved: " + err.Error()
	}
	if v.Method != "memory.add" {
		return "not run: not a plain dunctl memory add"
	}
	raw, _ := json.Marshal(params)
	var p leanMemoryParams
	_ = json.Unmarshal(raw, &p)
	out, err := h.leanMemoryAdd(p, "")
	if err != nil {
		return "not saved: " + err.Error()
	}
	return out
}
