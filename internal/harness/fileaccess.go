package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/fileperm"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/sandbox"
)

// File access asks in the turn (USER 2026-11-18, docs/decisions.md). A file
// call for a path outside the workspace that no scope opens, or for one open
// for reading only when the call writes, pauses the turn and asks the
// person: yes for this session, this project or everywhere, or no; typed
// words after a yes or a no reach the model. Words that are neither ask
// once more, then are a no (fileperm.ParseAllow). A yes asks a second
// question, how much to open: the path the call named, its parent
// directory, its git root, or another directory typed in (fileperm.Expand;
// Carl 2026-11-30). The pick opens at that scope, for writing when the call
// writes, and unindexed: raglit watching a directory is not
// what a file call asked for (/file index turns it on). The call then runs
// once and its result is the answer. Before, the model was told to ask for
// /file add, and in 17 sessions it edited through exec instead. A move asks
// about its target too. A write under a directory open for reading only
// asks instead: this file alone, or the whole directory (Carl 2026-12-09).
//
// The questions' text, options and answers are internal/fileperm's; this
// file asks them and applies the grant.
//
// A sub-agent asks through its root session (fileAsk, Carl 2026-12-09), and
// the grant is both sessions'. Nobody to ask (--non-interactive: no Ask)
// and the refusal is as before. In a round dun added (autoRound) the refusal also says to
// block the ask with the question, as ask_user's does.

// outsideHint is the answer to a file call for a path outside the
// workspace that dun has not been given (abs: outsidePath's): the model is
// to ask the person for it, with the command.
func outsideHint(ts *filetools.Toolset, name, abs string) string {
	if abs == "" {
		return ""
	}
	return "ERROR: " + outsideWhat(ts, abs) + " Ask the user to add it: " + addCommand(ts, name, abs) + ". Do not work around this with exec."
}

func outsideWhat(ts *filetools.Toolset, abs string) string {
	return fmt.Sprintf("%s is outside this workspace (%s), and the user has not added it.", abs, ts.Root())
}

// addCommand is the /file add that opens abs for the call, and for a file
// its directory as the other choice. A write or an edit needs the path
// open for writing: the command says so, or the person adds it read only
// and the call is refused again.
func addCommand(ts *filetools.Toolset, name, abs string) string {
	write := ""
	if writesFiles(ts, name) {
		write = " --write"
	}
	if st, err := os.Stat(abs); err == nil && st.IsDir() {
		return "/file add " + abs + write
	}
	return fmt.Sprintf("/file add %s%s (or /file add %s%s for its directory)", abs, write, filepath.Dir(abs), write)
}

// writesFiles reports whether the file tool called name changes files.
func writesFiles(ts *filetools.Toolset, name string) bool {
	switch ts.Bare(name) {
	case filetools.Edit, filetools.Write, filetools.Delete, filetools.Move:
		return true
	}
	return false
}

// pathKeys are the arguments of the file tool called name that name a
// path: path, and a move's to.
func pathKeys(ts *filetools.Toolset, name string) []string {
	if ts.Bare(name) == filetools.Move {
		return []string{"path", "to"}
	}
	return []string{"path"}
}

// argPath is the string argument key of a call, trimmed; "" when absent.
func argPath(args, key string) string {
	var a map[string]any
	if json.Unmarshal([]byte(args), &a) != nil {
		return ""
	}
	s, _ := a[key].(string)
	return strings.TrimSpace(s)
}

// outsidePath is the real absolute path a call's argument key (path, or a
// move's to) names when it lies outside the working tree — absolute,
// climbing out with `..`, or through a symlink whose target is outside —
// and "" when it does not, or names no path.
func outsidePath(ts *filetools.Toolset, args, key string) string {
	p := argPath(args, key)
	if p == "" {
		return ""
	}
	if _, err := filetools.Under(ts.Root(), p); !errors.Is(err, filetools.ErrEscape) {
		return ""
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(ts.Root(), p)
	}
	real := resolveExisting(filepath.Clean(p))
	if _, err := filetools.Under(ts.Root(), real); err == nil {
		return "" // the tree, named through a link to it
	}
	return real
}

// withPath is args with argument key replaced by p.
func withPath(args, key, p string) string {
	var a map[string]any
	if json.Unmarshal([]byte(args), &a) != nil {
		return args
	}
	a[key] = p
	b, _ := json.Marshal(a)
	return string(b)
}

// coveringEntry is the open path that grants abs: abs itself, or the
// nearest open directory above it; nil when none does.
func (h *Harness) coveringEntry(abs string) *AddedPath {
	var best *AddedPath
	for _, a := range h.AddedEntries() {
		if !a.On {
			continue
		}
		if a.Path == abs {
			return &a
		}
		if a.Dir && fileperm.Covers(a.Path, true, abs) && (best == nil || len(a.Path) > len(best.Path)) {
			best = &a
		}
	}
	return best
}

// fileAsk is who asks the person about this session's file call: its own
// Ask, or for a sub-agent its root session's (Carl 2026-12-09), each
// question led by which sub-agent asks ("Sub-agent 2 (step 3): …"). nil
// when the root has none (--non-interactive): the refusal is as before.
func (h *Harness) fileAsk() AskFunc {
	if !h.isChild() {
		return h.askFunc()
	}
	root := h
	for root.parent != nil {
		root = root.parent
	}
	ask := root.askFunc()
	if ask == nil {
		return nil
	}
	who := "Sub-agent " + h.agentPath()
	if h.cfg.Step != "" {
		who += " (step " + h.cfg.Step + ")"
	}
	return func(ctx context.Context, q string, opts []string, multi, noCustom bool, rec []string) (string, error) {
		// Not the root's call: its replay (pendingWrapAsk) would keep the
		// question as one of its own calls to ask again after a restart.
		ctx = context.WithValue(ctx, callKey{}, (*llm.ToolCall)(nil))
		return ask(ctx, who+": "+q, opts, multi, noCustom, rec)
	}
}

// grantUp applies a grant the person gave to this session and, for a
// sub-agent, each one above it to the root: the root asked, so the grant is
// the root's too, and a session scope is each session's own file.
func (h *Harness) grantUp(grant func(*Harness) error) error {
	for x := h; x != nil; x = x.parent {
		if err := grant(x); err != nil {
			return err
		}
	}
	return nil
}

// askFunc is the session's way to ask the person; nil when there is none.
func (h *Harness) askFunc() AskFunc {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	return h.cfg.Ask
}

// clearNearer makes scope's say about p decide: the scopes nearer than it
// (session before project before global) forget p's on (when on) and its
// mode (when mode), which would otherwise outrank the grant the person
// just gave (a session's read hiding a project's write, a session's off
// hiding a project's on). An entry left with nothing is removed.
func (h *Harness) clearNearer(p, scope string, on, mode bool) error {
	for _, sc := range []string{mcpserver.ScopeSession, mcpserver.ScopeProject, mcpserver.ScopeGlobal} {
		if sc == scope {
			return nil
		}
		if h.pathsFile(sc) == "" {
			continue
		}
		e, ok := h.loadPaths(sc)[p]
		if !ok || (!on || e.On == nil) && (!mode || e.Mode == "") {
			continue
		}
		if err := h.editPaths(sc, func(m map[string]PathEntry) {
			e := m[p]
			if on {
				e.On = nil
			}
			if mode {
				e.Mode = ""
			}
			if e == (PathEntry{}) {
				delete(m, p)
			} else {
				m[p] = e
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

// fileAccess runs before a file call is routed. It returns the arguments to
// route — each outside path resolved, so a `..` or a link reaches the grant
// that holds it — and, when the call is not to run, its answer. note is
// what the person wrote beside a yes, for the model to read with the
// call's result.
func (h *Harness) fileAccess(ctx context.Context, ts *filetools.Toolset, tmp []*filetools.Toolset, name, args string) (string, string, string) {
	if tmpReader(ts, tmp, name, args) != nil {
		return args, "", ""
	}
	var notes []string
	for _, key := range pathKeys(ts, name) {
		var out, note string
		args, out, note = h.accessOne(ctx, ts, name, args, key)
		if out != "" {
			return args, out, ""
		}
		if note != "" {
			notes = append(notes, note)
		}
	}
	return args, "", strings.Join(notes, "; ")
}

// accessOne is fileAccess for one path argument.
func (h *Harness) accessOne(ctx context.Context, ts *filetools.Toolset, name, args, key string) (string, string, string) {
	abs := outsidePath(ts, args, key)
	if abs == "" {
		return args, "", ""
	}
	args = withPath(args, key, abs)
	if p := h.sandboxProtects(abs); p != "" {
		return args, "ERROR: " + abs + " is in " + p + ", which a session at sandbox " + sandbox.Name(h.Sandbox()) +
			" does not reach (credentials: the gateway's or dun's home, a CLI's credential store). It is not asked: no grant opens it at this sandbox.", ""
	}
	writes := writesFiles(ts, name)
	e := h.coveringEntry(abs)
	if e != nil && (e.Write || !writes) {
		return args, "", ""
	}
	ask := h.fileAsk()
	if ask == nil {
		return args, "", "" // nobody to ask: the routing refuses with the command
	}
	what, cmd, target := outsideWhat(ts, abs), addCommand(ts, name, abs), abs
	if e != nil {
		what = fmt.Sprintf("%s is open to dun for reading only (%s).", abs, e.Path)
		cmd, target = "/file mode "+e.Path+" write", e.Path
	}
	if h.autoRound() {
		return args, "ERROR: " + what + " dun started this round, not the user, so no one may be there to answer, " +
			"and the file tools did not ask. Do not wait for an answer and do not work around this with exec. " +
			"The question for the user: " + cmd + ". " + askBlockHow, ""
	}
	st, err := os.Stat(target)
	opts, rec := fileperm.AllowOptions()
	req := fileperm.Request{Tool: name, Path: abs, Workspace: ts.Root(), Writes: writes, Dir: err == nil && st.IsDir(), Target: target}
	if e != nil {
		req.ReadOnly = e.Path
	}
	ans, err := ask(ctx, fileperm.AllowQuestion(req), opts, false, false, rec)
	if err != nil {
		return args, "ERROR: " + what + " The user was asked and gave no answer (" + err.Error() + "). Do not work around this with exec.", ""
	}
	scope, note, clear := fileperm.ParseAllow(ans)
	if !clear {
		// Neither a yes nor a no (Carl 2026-12-09): asked once more, then a
		// no with the words as the reason, so the turn cannot hang on it.
		if ans, err = ask(ctx, fileperm.Clarify(req, ans), opts, false, false, rec); err != nil {
			return args, "ERROR: " + what + " The user was asked and gave no answer (" + err.Error() + "). Do not work around this with exec.", ""
		}
		scope, note, _ = fileperm.ParseAllow(ans)
	}
	if scope == "" {
		out := "ERROR: the user did not open " + target + " to dun's file tools"
		if note != "" {
			out += ". They said: " + note
		}
		return args, out + ". Do not work around this with exec.", ""
	}
	// A follow-up's answer may carry a scope (fileperm.CutScope): ACP's
	// form after its two-way permission (Carl 2026-12-09). It re-scopes
	// the grant.
	scoped := func(parse func(string, []fileperm.Choice) (fileperm.Choice, string, bool)) func(string, []fileperm.Choice) (fileperm.Choice, string, bool) {
		return func(ans string, cs []fileperm.Choice) (fileperm.Choice, string, bool) {
			a, sc := fileperm.CutScope(ans)
			if sc != "" {
				scope = sc
			}
			return parse(a, cs)
		}
	}
	if e != nil {
		// A file under a directory open for reading only: the second
		// question, the file alone (recommended) or the whole directory
		// (Carl 2026-12-09; before, the whole directory). No answer opens
		// the file.
		grant := fileperm.Choice{Path: e.Path, Dir: e.Dir}
		if e.Dir && e.Path != abs {
			choices := fileperm.WriteChoices(abs, e.Path)
			var note2 string
			grant, note2 = askChoice(ctx, ask, fileperm.WriteQuestion(abs, e.Path), fileperm.ClarifyWrite, choices, 0, scoped(fileperm.ParseWrite))
			note = joinNotes(note, note2)
		}
		err = h.grantUp(func(x *Harness) error {
			if grant.Dir {
				if _, err := x.SetPathMode(e.Path, scope, "write"); err != nil {
					return err
				}
				return x.clearNearer(e.Path, scope, false, true)
			}
			if _, err := x.AddPath(grant.Path, scope, PathOptions{Write: true, NoIndex: true}); err != nil {
				return err
			}
			return x.clearNearer(grant.Path, scope, true, true)
		})
		if err != nil {
			return args, "ERROR: the user said " + ans + ", and opening " + grant.Path + " failed: " + err.Error(), ""
		}
		return args, "", note
	}
	// A yes, at any scope: the second question, how much to open
	// (fileperm.Expand). Everywhere asks it too (Carl 2026-12-09, reversing
	// 2026-11-30). No answer to it (cancelled, failed) opens the path the
	// call named: the person said yes to it.
	grant := fileperm.Choice{Path: abs, Dir: req.Dir}
	home, _ := os.UserHomeDir()
	if choices, rec := fileperm.Expand(abs, req.Dir, home); len(choices) > 1 {
		var note2 string
		grant, note2 = askChoice(ctx, ask, fileperm.ExpandQuestion(abs, writes, scope), fileperm.ClarifyExpand, choices, rec, scoped(fileperm.ParseExpand))
		note = joinNotes(note, note2)
	}
	for _, p := range grantPaths(grant, abs) {
		err = h.grantUp(func(x *Harness) error {
			if _, err := x.AddPath(p, scope, PathOptions{Write: writes, NoIndex: true}); err != nil {
				return err
			}
			return x.clearNearer(p, scope, true, writes)
		})
		if err != nil {
			return args, "ERROR: the user said " + ans + ", and opening " + p + " failed: " + err.Error(), ""
		}
		note = joinNotes(note, "opened "+p+" "+map[bool]string{true: "to read and write", false: "to read"}[writes]+", "+fileperm.ScopeWords(scope))
	}
	return args, "", note
}

// askChoice asks a second question, q, with choices, rec recommended: the
// choice and the note. An answer parse reads as unclear asks once more
// (clarify), then is parse's pick. No answer (cancelled, failed) is the
// first choice, the narrowest: the person said yes to it.
func askChoice(ctx context.Context, ask AskFunc, q string, clarify func(string) string, choices []fileperm.Choice, rec int,
	parse func(string, []fileperm.Choice) (fileperm.Choice, string, bool)) (fileperm.Choice, string) {
	labels := make([]string, len(choices))
	for i, c := range choices {
		labels[i] = c.Label
	}
	for try := 0; ; try++ {
		ans, err := ask(ctx, q, labels, false, false, []string{labels[rec]})
		if err != nil {
			return choices[0], ""
		}
		c, note, clear := parse(ans, choices)
		if clear || try > 0 {
			return c, note
		}
		q = clarify(ans)
	}
}

// grantPaths is what to open for a grant the person chose: its path, and
// abs too when another directory they typed does not hold it (the call
// was allowed either way).
func grantPaths(grant fileperm.Choice, abs string) []string {
	if fileperm.Covers(grant.Path, grant.Dir, abs) {
		return []string{grant.Path}
	}
	return []string{grant.Path, abs}
}

func joinNotes(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "; " + b
}
