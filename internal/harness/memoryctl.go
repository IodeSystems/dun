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

// Memory (docs/sessions.md "Memory"): the same stores, standing list and
// recall as the legacy profile's memory tool had (memories.go), reached
// through `dunctl memory search|add|rm`. The learning phase (strategy
// candidates) went with the legacy profile.

// memoryParams are `dunctl memory …`'s params (ctl.Verbs).
type memoryParams struct {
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

// openMemory opens the session's stores, as the default set's rebuild does
// (one link per harness tree: a child shares its parent's), and answers read
// on memory:<name>, strategy:<name> and constraint:<name>. It returns the
// finders recall searches (nil without a link).
func (h *Harness) openMemory(dispatch agent.ToolDispatcher) (agent.ToolDispatcher, *memory.Finder, *memory.Finder) {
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

// recall is the proactive search over the notes (notify.go), the one
// part of the default set's preparer dun keeps: no docs server, no code
// index. nil without a finder.
func (h *Harness) recall(memF, stratF *memory.Finder) agent.NotificationPreparer {
	// A sub-agent is given its brief and nothing of its parent's: no notes
	// surface in its context on their own (Carl 2026-12-17, fixed; brief).
	if memF == nil || h.isChild() {
		return nil
	}
	group := docGroup([]*memory.Store{h.memoryStore(), h.strategyStore()}, h.skillForDoc, h.isRulesDoc)
	home, _ := os.UserHomeDir()
	src := &hitSources{dunctlWords: true, display: func(p string) string { return displayPath(p, home, h.cfg.Workspace, h.cfg.ConfigDir) }}
	finder, fetch := withMemFinder(memF, nil, nil, src)
	if stratF != nil {
		finder, fetch = withMemFinder(stratF, finder, fetch, src)
	}
	return docsPreparer(h.store, finder, agent.FinderOpts{}, h.surfacing, h.meter.Estimate, fetch, group, h.skillForDoc, src, h.cfg.OnDocs)
}

// memoryLine is the root's prompt line naming the memory commands, ""
// for a child or a session that keeps no notes.
func (h *Harness) memoryLine() string {
	if h.memoryStore() == nil {
		return ""
	}
	if h.isChild() {
		return systemMemoryChild
	}
	return systemMemory
}

// systemMemoryChild is a sub-agent's line: add and search, no rm. The
// notes it adds are tagged for its parent's review.
const systemMemoryChild = "\nMemory: your brief is all you are given; no saved notes come into your context. " +
	"`dunctl memory add \"<fact>\" --question \"<question it answers>\"` saves one (only what the code and docs cannot tell; --scope session for this session only, --scope global for all projects); " +
	"`dunctl memory search \"<words>\"`. You cannot remove notes."

const systemMemory = "\nMemory: notes saved for this project come back to you when relevant. " +
	"`dunctl memory add \"<fact>\" --question \"<question it answers>\"` saves one (only what the code and docs cannot tell; see --help); " +
	"`dunctl memory search \"<words>\"`; `dunctl memory rm <id> --why \"…\" --source user|code`."

// standing is the standing list (memories.go) on the root, worded for
// read; "" when there is none, and for a child: the list costs ~64 tokens
// plus ~10 per item (up to 12) on every child, and a child is short and
// scoped, so it gets recall (which then also surfaces the important items,
// as none is listed) and search, not the list.
func (h *Harness) standing() string {
	if h.memoryStore() == nil || h.isChild() {
		return ""
	}
	return strings.Replace(h.standingBlock(), "with file_read on its path", "with read on its path", 1)
}

// memoryHandlers registers memory.search, memory.add and memory.rm.
func (h *Harness) memoryHandlers(srv *ctl.Server) {
	handler := func(curate bool, f func(ctx context.Context, h *Harness, c ctl.Caller, p memoryParams) (string, error)) ctl.Handler {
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
			var p memoryParams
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
	srv.Handle("memory.search", handler(false, func(ctx context.Context, h *Harness, _ ctl.Caller, p memoryParams) (string, error) {
		return h.memorySearch(ctx, p.Query)
	}))
	srv.Handle("memory.add", handler(false, func(ctx context.Context, h *Harness, c ctl.Caller, p memoryParams) (string, error) {
		by := ""
		if c.Role == ctl.RoleChild {
			// Constraints are the user's rules: a child never hears the user.
			if strings.EqualFold(strings.TrimSpace(p.Kind), memory.KindConstraint) {
				return "", errors.New("not allowed: a sub-agent cannot add constraints; constraints come from the user — tell your parent in your report")
			}
			by = "child " + c.Session
			if h.cfg.Step != "" {
				by += " step " + h.cfg.Step
			}
			p.Tags = append(p.Tags, childNoteTag)
		} else if h.personAskedRemember() {
			// The person asked for it: they say where (where.go). A note
			// the model saves on its own keeps the model's scope.
			scope, note, err := h.askWhere(ctx, p.Content)
			if err != nil {
				return "", fmt.Errorf("not saved: %w", err)
			}
			if scope != "" {
				return h.memoryAddWhere(p, scope, note)
			}
		}
		return h.memoryAdd(p, by)
	}))
	srv.Handle("memory.rm", handler(true, func(_ context.Context, h *Harness, _ ctl.Caller, p memoryParams) (string, error) {
		return h.memoryRm(p)
	}))
}

// memorySearch is one line per hit: its id, its scope and its question
// (or first line), best first.
func (h *Harness) memorySearch(ctx context.Context, q string) (string, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return "", errors.New(`a query: dunctl memory search "<words>"`)
	}
	var lines []string
	seen := map[string]bool{}
	for _, f := range h.finders() {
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

// finders are the session's finders, notes first, with nothing left out
// (the standing list's items too: search is asked, recall is not).
func (h *Harness) finders() []*memory.Finder {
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

// memoryAdd is the memory tool's add (memory.Stores.Call). by is the
// note's provenance for a sub-agent's note, "" for the root's.
func (h *Harness) memoryAdd(p memoryParams, by string) (string, error) {
	a := map[string]any{"action": "add", "content": p.Content, "question": p.Question, "kind": p.Kind,
		"name": p.Name, "tags": p.Tags, "scope": p.Scope}
	if p.Global && p.Scope == "" {
		a["scope"] = memory.ScopeGlobal
	}
	return h.memoryCallWith(a, by)
}

// personAskedRemember reports whether the running turn is the person's and
// their latest message asks to keep something ("remember I want …"), so
// the save is theirs, not the model's own.
func (h *Harness) personAskedRemember() bool {
	if h.store == nil || h.autoRound() {
		return false
	}
	if o, _ := h.turnOriginNow(); o != originPerson {
		return false
	}
	all, _ := h.store.Context(context.Background(), "")
	for i := len(all) - 1; i >= 0; i-- {
		if e := all[i]; e.Kind == agent.KindUser && PersonText(e.Content) {
			return memory.AsksToRemember(e.Content)
		}
	}
	return false
}

// askWhere asks the person where to keep what they asked dun to remember
// (memory.WhereQuestion): session, project or everywhere, project
// recommended, as the file-access question asks (fileaccess.go). scope ""
// with no error: nobody to ask (non-interactive, a sub-agent), so the
// call's own scope stands. Their own words are an error: nothing is saved.
func (h *Harness) askWhere(ctx context.Context, what string) (scope, note string, err error) {
	ask := h.askFunc()
	if ask == nil || h.isChild() {
		return "", "", nil
	}
	opts, rec := memory.WhereOptions()
	ans, err := ask(ctx, memory.WhereQuestion(what), opts, false, false, rec)
	switch {
	case errors.Is(err, ErrSuspended):
		return "", "", err
	case err != nil:
		return "", "", fmt.Errorf("the user was asked where to keep it and gave no answer (%v)", err)
	}
	scope, note = memory.ParseWhere(ans)
	if scope == "" {
		return "", "", fmt.Errorf("asked where to keep it, the user answered: %s", note)
	}
	return scope, note, nil
}

// memoryAddWhere is the root's add at the scope the person chose.
// Everywhere is global and important: the standing list carries it to
// every session (Carl 2026-12-09; the person chose it, so it is their
// mark, not the model's). note is what they added to their answer.
func (h *Harness) memoryAddWhere(p memoryParams, scope, note string) (string, error) {
	p.Scope, p.Global = scope, false
	out, err := h.memoryAdd(p, "")
	if err != nil {
		return "", err
	}
	if scope == memory.ScopeGlobal {
		if ref := savedRef(out); ref != "" {
			if _, err := h.MemoriesCommand("important " + ref); err != nil {
				out += " (not marked important: " + err.Error() + ")"
			} else {
				out += " — important: listed in every session"
			}
		}
	}
	out += " — the user chose " + scope
	if note != "" {
		out += "; they added: " + note
	}
	return out, nil
}

// savedRef is the kind:name an add's "saved <file> (<kind>:<name>)" names.
func savedRef(out string) string {
	_, rest, ok := strings.Cut(out, " (")
	ref, _, ok2 := strings.Cut(rest, ")")
	if !ok || !ok2 || !strings.Contains(ref, ":") {
		return ""
	}
	return ref
}

// memoryRm is the memory tool's void. The id is kind:name, or a note's
// file path (recall names a hit by it).
func (h *Harness) memoryRm(p memoryParams) (string, error) {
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
	return h.memoryCall(map[string]any{"action": "void", "old_text": id, "why": p.Why, "source": p.Source})
}

// memoryCall applies one memory call; a refusal is an error.
func (h *Harness) memoryCall(a map[string]any) (string, error) {
	return h.memoryCallWith(a, "")
}

// memoryCallWith is memoryCall with the note's provenance.
func (h *Harness) memoryCallWith(a map[string]any, by string) (string, error) {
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

// remember is /remember: the memory fork, forced to bash (the
// session's own tool, so the prompt prefix is the turn's and stays cached),
// and of its calls only `dunctl memory add` is run, here.
func (h *Harness) remember(ctx context.Context, what, scope, note string) (string, error) {
	var bash llm.ToolDef
	if s := h.Session; s != nil {
		for _, t := range s.Tools {
			if t.Function.Name == toolBash {
				bash = t
			}
		}
	}
	if bash.Function.Name == "" {
		return "", errors.New("this session has no bash to run dunctl memory add with")
	}
	run := func(args string) string { return h.rememberRun(args, scope, note) }
	results, err := h.fork(ctx, "remember", rememberWording.Replace(rememberInstruction(what)), bash, run)
	if err != nil {
		return "", err
	}
	return strings.Join(results, "; "), nil
}

// rememberWording turns the memory fork's instruction to dunctl's.
var rememberWording = strings.NewReplacer(
	"Save it with ONE memory call (action add),", "Save it with ONE bash call, `dunctl memory add \"<note>\" --question \"<question>\"`,",
	"one memory call (action add) per fact", "one bash call `dunctl memory add \"<note>\" --question \"<question>\"` per fact")

// rememberRun runs one forced bash call when it is only `dunctl memory
// add …`; anything else is not run. scope is the person's answer to the
// where question ("" for none: the call's own).
func (h *Harness) rememberRun(args, scope, note string) string {
	var a struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal([]byte(args), &a)
	words, ok := askWords(a.Command)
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
	var p memoryParams
	_ = json.Unmarshal(raw, &p)
	add := h.memoryAdd
	if scope != "" {
		add = func(p memoryParams, _ string) (string, error) { return h.memoryAddWhere(p, scope, note) }
	}
	out, err := add(p, "")
	if err != nil {
		return "not saved: " + err.Error()
	}
	return out
}
