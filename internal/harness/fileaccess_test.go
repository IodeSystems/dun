package harness

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/fileperm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// accessAsker is an Ask that answers the allow question with ans (or the
// next of answers, while there are any) and the expand question with
// expand ("": the narrowest), and keeps what it was asked: the allow
// questions in asks, the expand ones in expands.
type accessAsker struct {
	ans, expand string
	answers     []string
	expands2    []string // the expand answers to give first
	write       string   // the write question's answer ("": the file)
	writes      []string // the write questions asked
	writeOpts   [][]string
	writeRec    [][]string
	asks        []string
	opts        [][]string
	expands     []string
	expandOpts  [][]string
	expandRec   [][]string
	expandErr   error
}

func (a *accessAsker) ask(_ context.Context, q string, opts []string, _ bool, _ bool, rec []string) (string, error) {
	if strings.Contains(q, "Make what writable?") {
		a.writes = append(a.writes, q)
		a.writeOpts = append(a.writeOpts, opts)
		a.writeRec = append(a.writeRec, rec)
		return a.write, nil
	}
	if strings.Contains(q, "Expand access?") {
		a.expands = append(a.expands, q)
		a.expandOpts = append(a.expandOpts, opts)
		a.expandRec = append(a.expandRec, rec)
		if len(a.expands2) > 0 {
			ans := a.expands2[0]
			a.expands2 = a.expands2[1:]
			return ans, nil
		}
		return a.expand, a.expandErr
	}
	a.asks = append(a.asks, q)
	a.opts = append(a.opts, opts)
	if len(a.answers) > 0 {
		ans := a.answers[0]
		a.answers = a.answers[1:]
		return ans, nil
	}
	return a.ans, nil
}

// accessHarness is a session in ws, with a file outside it, whose Ask is a.
func accessHarness(t *testing.T, a *accessAsker) (h *Harness, ws, outside string) {
	t.Helper()
	return accessHarnessFiles(t, a, nil)
}

func accessHarnessFiles(t *testing.T, a *accessAsker, files *mcpserver.FilesConfig) (h *Harness, ws, outside string) {
	t.Helper()
	testHome(t)
	ws, other := t.TempDir(), t.TempDir()
	outside = filepath.Join(other, "notes.txt")
	if err := os.WriteFile(outside, []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Workspace: ws, SessionFile: testSessionFile(t, t.TempDir()), Client: &scriptRunner{}, Files: files}
	if a != nil {
		cfg.Ask = a.ask
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h, ws, outside
}

func editAlpha(t *testing.T, h *Harness, path string) string {
	return fileCall(t, h, "write", map[string]any{"path": path, "old": "alpha", "new": "gamma"})
}

func entryFor(h *Harness, p string) *AddedPath {
	for _, a := range h.AddedEntries() {
		if a.Path == p {
			return &a
		}
	}
	return nil
}

// A yes at each scope opens the file there, for writing (the call writes)
// and unindexed, and the edit that asked goes through in the same call.
func TestFileAccess_YesAtEachScopeRetries(t *testing.T) {
	for ans, scope := range map[string]string{fileperm.AllowSession: mcpserver.ScopeSession, fileperm.AllowProject: mcpserver.ScopeProject, fileperm.AllowGlobal: mcpserver.ScopeGlobal} {
		t.Run(scope, func(t *testing.T) {
			a := &accessAsker{ans: ans}
			h, _, outside := accessHarness(t, a)
			out := editAlpha(t, h, outside)
			if strings.Contains(out, "ERROR") {
				t.Fatalf("edit after yes: %s", out)
			}
			if len(a.asks) != 1 || !strings.Contains(a.asks[0], outside) || !strings.Contains(a.asks[0], "read and write") {
				t.Fatalf("asks: %q", a.asks)
			}
			if want := []string{fileperm.AllowSession, fileperm.AllowProject, fileperm.AllowGlobal, fileperm.Deny}; !slices.Equal(a.opts[0], want) {
				t.Errorf("options %q, want %q", a.opts[0], want)
			}
			if b, _ := os.ReadFile(outside); !strings.Contains(string(b), "gamma") {
				t.Errorf("not edited: %s", b)
			}
			e := entryFor(h, outside)
			if e == nil || !e.On || !e.Write || e.Scopes[scope] != "on" || e.From != scope {
				t.Fatalf("entry: %+v", e)
			}
			// Open now: the next call asks nothing.
			if out := fileCall(t, h, "read", map[string]any{"path": outside}); !strings.Contains(out, "gamma") || len(a.asks) != 1 {
				t.Errorf("read after: %s (%d asks)", out, len(a.asks))
			}
		})
	}
}

// A no in the person's own words is the model's error, and nothing opens.
func TestFileAccess_NoWithReason(t *testing.T) {
	parallel(t)
	a := &accessAsker{ans: "no, use the copy in docs/ instead"}
	h, _, outside := accessHarness(t, a)
	out := editAlpha(t, h, outside)
	if !strings.HasPrefix(out, "ERROR") || !strings.Contains(out, "They said: use the copy in docs/ instead") || len(a.asks) != 1 {
		t.Fatalf("no: %s", out)
	}
	if e := entryFor(h, outside); e != nil {
		t.Errorf("opened on a no: %+v", e)
	}
	if b, _ := os.ReadFile(outside); strings.Contains(string(b), "gamma") {
		t.Error("edited on a no")
	}
	a.ans = fileperm.Deny
	if out := editAlpha(t, h, outside); !strings.HasPrefix(out, "ERROR: the user did not open") || strings.Contains(out, "They said") {
		t.Errorf("a bare no: %s", out)
	}
}

// A path that climbs out with `..` is asked about by its real path, and a
// read opens it read only.
func TestFileAccess_RelativeEscapeAsks(t *testing.T) {
	parallel(t)
	a := &accessAsker{ans: fileperm.AllowSession}
	h, ws, outside := accessHarness(t, a)
	rel, err := filepath.Rel(ws, outside)
	if err != nil || !strings.HasPrefix(rel, "..") {
		t.Fatalf("rel %q: %v", rel, err)
	}
	out := fileCall(t, h, "read", map[string]any{"path": rel})
	if !strings.Contains(out, "alpha") {
		t.Fatalf("read after yes: %s", out)
	}
	if len(a.asks) != 1 || !strings.Contains(a.asks[0], outside) || !strings.Contains(a.asks[0], "read only") {
		t.Fatalf("asks: %q", a.asks)
	}
	if e := entryFor(h, outside); e == nil || e.Write {
		t.Errorf("entry: %+v", e)
	}
	// A symlink in the tree to outside it is asked about the same way.
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(ws, "out")); err != nil {
		t.Skip(err)
	}
	if out := editAlpha(t, h, "out/notes.txt"); strings.Contains(out, "ERROR") || len(a.asks) != 2 || !strings.Contains(a.asks[1], "reading only") {
		t.Errorf("through a link: %s, asks %q", out, a.asks)
	}
}

// Open for reading only and the call writes: the person is asked, and after
// a yes, how much: the file alone, recommended, or the whole directory
// (Carl 2026-12-09). The file opens for writing at that scope and its
// neighbours stay read only; the whole directory gets mode write.
func TestFileAccess_ReadOnlyGrantAsksForWrite(t *testing.T) {
	a := &accessAsker{ans: fileperm.AllowSession}
	h, _, outside := accessHarness(t, a)
	dir := filepath.Dir(outside)
	if _, err := h.AddPath(dir, mcpserver.ScopeGlobal, PathOptions{NoIndex: true}); err != nil {
		t.Fatal(err)
	}
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") {
		t.Fatalf("edit after yes: %s", out)
	}
	if len(a.asks) != 1 || !strings.Contains(a.asks[0], "reading only ("+dir+")") {
		t.Fatalf("asks: %q", a.asks)
	}
	want := []string{"just this file: " + outside, "the whole directory: " + dir + "/"}
	if len(a.writes) != 1 || !slices.Equal(a.writeOpts[0], want) || !slices.Equal(a.writeRec[0], want[:1]) {
		t.Fatalf("write question %q opts %q rec %q", a.writes, a.writeOpts, a.writeRec)
	}
	if e := entryFor(h, outside); e == nil || !e.Write || e.From != mcpserver.ScopeSession {
		t.Errorf("file entry: %+v", e)
	}
	if e := entryFor(h, dir); e == nil || e.Write {
		t.Errorf("dir entry: %+v", e)
	}
	sib := filepath.Join(dir, "sib.txt")
	os.WriteFile(sib, []byte("alpha\n"), 0o644)
	if out := fileCall(t, h, "read", map[string]any{"path": sib}); !strings.Contains(out, "alpha") || len(a.asks) != 1 {
		t.Errorf("read a neighbour: %s (%d asks)", out, len(a.asks))
	}
	a.write = "the whole directory: " + dir + "/"
	if out := editAlpha(t, h, sib); strings.Contains(out, "ERROR") || len(a.asks) != 2 || len(a.writes) != 2 {
		t.Fatalf("neighbour, whole directory: %s (%d asks)", out, len(a.asks))
	}
	if e := entryFor(h, dir); e == nil || !e.Write || e.From != mcpserver.ScopeGlobal {
		t.Errorf("dir entry after the whole: %+v", e)
	}
	if b, _ := os.ReadFile(sib); !strings.Contains(string(b), "gamma") {
		t.Errorf("neighbour not edited: %s", b)
	}
}

// A file open for reading only on its own asks no second question.
func TestFileAccess_ReadOnlyFileAsksOnce(t *testing.T) {
	parallel(t)
	a := &accessAsker{ans: "yes"}
	h, _, outside := accessHarness(t, a)
	if _, err := h.AddPath(outside, mcpserver.ScopeSession, PathOptions{}); err != nil {
		t.Fatal(err)
	}
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") || len(a.asks) != 1 || len(a.writes) != 0 || len(a.expands) != 0 {
		t.Fatalf("edit: %s (%d asks, %d writes)", out, len(a.asks), len(a.writes))
	}
	if e := entryFor(h, outside); e == nil || !e.Write {
		t.Errorf("entry: %+v", e)
	}
}

// In a round dun added (the end-of-turn check's) the person is not asked:
// the refusal names the command.
func TestFileAccess_AutomaticRoundRefused(t *testing.T) {
	parallel(t)
	a := &accessAsker{ans: fileperm.AllowSession}
	h, _, outside := accessHarness(t, a)
	h.idle.mu.Lock()
	h.idle.checked = true
	h.idle.mu.Unlock()
	out := editAlpha(t, h, outside)
	if len(a.asks) != 0 {
		t.Fatalf("asked in an automatic round: %q", a.asks)
	}
	for _, w := range []string{"ERROR", "/file add " + outside + " --write"} {
		if !strings.Contains(out, w) {
			t.Errorf("refusal lacks %q: %s", w, out)
		}
	}
	h.idle.mu.Lock()
	h.idle.checked = false
	h.idle.mu.Unlock()
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") || len(a.asks) != 1 {
		t.Errorf("the person's turn: %s (%d asks)", out, len(a.asks))
	}
}

// With nobody to ask, a session with no Ask (--non-interactive) and a
// sub-agent whose root has none refuse as before, with the command; the
// sub-agent's own Ask is not asked.
func TestFileAccess_NobodyToAskRefuses(t *testing.T) {
	parallel(t)
	a := &accessAsker{ans: fileperm.AllowSession}
	h, _, outside := accessHarness(t, a)
	setParent(h, &Harness{})
	out := editAlpha(t, h, outside)
	setParent(h, nil)
	if len(a.asks) != 0 || !strings.Contains(out, "Ask the user to add it: /file add "+outside+" --write") {
		t.Errorf("sub-agent: %s (%d asks)", out, len(a.asks))
	}
	h2, _, outside2 := accessHarness(t, nil)
	if out := editAlpha(t, h2, outside2); !strings.Contains(out, "Ask the user to add it: /file add "+outside2+" --write") {
		t.Errorf("no Ask: %s", out)
	}
}

// A sub-agent's file call asks through its root session's Ask, the
// question led by the sub-agent's number and step (Carl 2026-12-09). The
// grant is the sub-agent's and the root's, at the scope chosen; the
// sub-agent's call runs, and neither asks again.
func TestFileAccess_SubAgentAsksThroughRoot(t *testing.T) {
	parallel(t)
	testUserHome(t)
	a := &accessAsker{ans: fileperm.AllowSession}
	root, _, _ := accessHarness(t, a)
	mid, _, _ := accessHarness(t, nil)
	child, _, outside := accessHarness(t, nil)
	mid.cfg.AgentID = 2
	child.cfg.AgentID, child.cfg.Step = 1, "3"
	setParent(mid, root)
	setParent(child, mid)
	defer setParent(child, nil)
	defer setParent(mid, nil)
	if out := editAlpha(t, child, outside); strings.Contains(out, "ERROR") {
		t.Fatalf("sub-agent edit: %s", out)
	}
	if len(a.asks) != 1 || !strings.HasPrefix(a.asks[0], "Sub-agent 2.1 (step 3): ") || !strings.Contains(a.asks[0], outside) {
		t.Fatalf("asks %q", a.asks)
	}
	if len(a.expands) != 1 || !strings.HasPrefix(a.expands[0], "Sub-agent 2.1 (step 3): Expand access?") {
		t.Fatalf("expands %q", a.expands)
	}
	if b, _ := os.ReadFile(outside); !strings.Contains(string(b), "gamma") {
		t.Errorf("not edited: %s", b)
	}
	for name, x := range map[string]*Harness{"root": root, "mid": mid, "child": child} {
		if e := entryFor(x, outside); e == nil || !e.Write || e.From != mcpserver.ScopeSession {
			t.Errorf("%s entry: %+v", name, e)
		}
	}
	if out := fileCall(t, root, "read", map[string]any{"path": outside}); !strings.Contains(out, "gamma") || len(a.asks) != 1 {
		t.Errorf("root read after: %s (%d asks)", out, len(a.asks))
	}
}

// A read-only workspace keeps write, and it refuses with the command.
func TestFileTools_ReadOnlyRefuses(t *testing.T) {
	parallel(t)
	h, ws, _ := accessHarness(t, nil)
	p := filepath.Join(ws, "a.txt")
	os.WriteFile(p, []byte("one\ntwo\nthree\n"), 0o644)
	if out := fileCall(t, h, "write", map[string]any{"path": "a.txt", "old": "one", "new": "1"}); strings.Contains(out, "ERROR") {
		t.Fatalf("edit: %s", out)
	}
	if _, err := h.SetWorkspaceMode(mcpserver.ScopeSession, "read"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.ToolNames(), "write") {
		t.Fatalf("read only took write off the list: %v", h.ToolNames())
	}
	for _, args := range []map[string]any{
		{"path": "a.txt", "old": "two", "new": "2"},
		{"path": "b.txt", "content": "x\n"},
	} {
		if out := fileCall(t, h, "write", args); !strings.Contains(out, "reading only") || !strings.Contains(out, "/file mode . write") {
			t.Errorf("write %v in a read-only workspace: %s", args, out)
		}
	}
	if b, _ := os.ReadFile(p); strings.Contains(string(b), "2") {
		t.Error("edited a read-only workspace")
	}
}

// An option with the TUI's note after it is that option, and the note
// reaches the model. Typed words read by their lead: a yes word is this
// session, or the scope named after it, a no word a no, the rest the note;
// other words are unclear (Carl 2026-12-09).
func TestFileAccess_AnswerWithANote(t *testing.T) {
	for _, c := range []struct {
		ans, scope, note string
		clear            bool
	}{
		{fileperm.AllowProject + " — only the README", mcpserver.ScopeProject, "only the README", true},
		{"Yes, for this session — careful", mcpserver.ScopeSession, "careful", true},
		{"yes", mcpserver.ScopeSession, "", true}, {"y", mcpserver.ScopeSession, "", true}, {"OK", mcpserver.ScopeSession, "", true},
		{"yes please", mcpserver.ScopeSession, "", true},
		{"Sure!", mcpserver.ScopeSession, "", true},
		{"go ahead, but keep the header", mcpserver.ScopeSession, "but keep the header", true},
		{"yeah for this project", mcpserver.ScopeProject, "", true},
		{"ok, everywhere. it's my dotfiles", mcpserver.ScopeGlobal, "it's my dotfiles", true},
		{"do it", mcpserver.ScopeSession, "", true},
		{fileperm.Deny + " — use docs/ instead", "", "use docs/ instead", true},
		{"nope, use docs/ instead", "", "use docs/ instead", true},
		{"Don’t", "", "", true},
		{"never", "", "", true},
		{"not that one", "", "not that one", false},
		{"nobody should", "", "nobody should", false},
		{"yesterday's copy", "", "yesterday's copy", false},
		{"", "", "", false},
	} {
		if scope, note, clear := fileperm.ParseAllow(c.ans); scope != c.scope || note != c.note || clear != c.clear {
			t.Errorf("%q: %q %q %v, want %q %q %v", c.ans, scope, note, clear, c.scope, c.note, c.clear)
		}
	}
	a := &accessAsker{ans: fileperm.AllowSession + " — keep the header"}
	h, _, outside := accessHarness(t, a)
	out := editAlpha(t, h, outside)
	if strings.Contains(out, "ERROR") || !strings.Contains(out, "keep the header") {
		t.Fatalf("yes with a note: %s", out)
	}
	if b, _ := os.ReadFile(outside); !strings.Contains(string(b), "gamma") {
		t.Errorf("not edited: %s", b)
	}
}

// An answer that is neither a yes nor a no asks once more, quoting it, with
// the same options; a yes then opens. Unclear twice is a no with the words.
func TestFileAccess_UnclearAsksAgain(t *testing.T) {
	parallel(t)
	a := &accessAsker{answers: []string{"hmm, is that the tax folder?", "yes please"}}
	h, _, outside := accessHarness(t, a)
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") {
		t.Fatalf("yes after the clarify: %s", out)
	}
	if len(a.asks) != 2 || !strings.Contains(a.asks[1], `"hmm, is that the tax folder?"`) || !strings.Contains(a.asks[1], "yes or no") ||
		!slices.Equal(a.opts[0], a.opts[1]) {
		t.Fatalf("asks %q opts %q", a.asks, a.opts)
	}
	other := filepath.Join(t.TempDir(), "other.txt")
	os.WriteFile(other, []byte("alpha\n"), 0o644)
	a.answers = []string{"what is this", "still not sure"}
	out := editAlpha(t, h, other)
	if !strings.HasPrefix(out, "ERROR: the user did not open") || !strings.Contains(out, "They said: still not sure") || len(a.asks) != 4 {
		t.Errorf("unclear twice: %s (%d asks)", out, len(a.asks))
	}
	if e := entryFor(h, realAbs(other)); e != nil {
		t.Errorf("opened on unclear: %+v", e)
	}
}

// The scope the person picks decides, though a nearer one said otherwise:
// a session's read under a project's yes, and a session's off.
func TestFileAccess_ChosenScopeOutranksNearer(t *testing.T) {
	parallel(t)
	a := &accessAsker{ans: fileperm.AllowProject}
	h, _, outside := accessHarness(t, a)
	if _, err := h.AddPath(outside, mcpserver.ScopeSession, PathOptions{}); err != nil {
		t.Fatal(err)
	}
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") || len(a.asks) != 1 {
		t.Fatalf("write at project under a session read: %s (%d asks)", out, len(a.asks))
	}
	if e := entryFor(h, outside); e == nil || !e.Write || !e.On {
		t.Errorf("entry: %+v", e)
	}
	other := filepath.Join(filepath.Dir(outside), "other.txt")
	os.WriteFile(other, []byte("alpha\n"), 0o644)
	if _, err := h.SetPathOn(other, mcpserver.ScopeSession, false); err != nil {
		t.Fatal(err)
	}
	if out := editAlpha(t, h, other); strings.Contains(out, "ERROR") || len(a.asks) != 2 {
		t.Fatalf("on at project under a session off: %s (%d asks)", out, len(a.asks))
	}
}

// One file open for writing does not open its read-only neighbour, with
// nobody to ask.
func TestFileAccess_WriteIsPerFile(t *testing.T) {
	parallel(t)
	h, _, outside := accessHarness(t, nil)
	ro := filepath.Join(filepath.Dir(outside), "ro.txt")
	os.WriteFile(ro, []byte("alpha\n"), 0o644)
	if _, err := h.AddPath(outside, mcpserver.ScopeSession, PathOptions{Write: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddPath(ro, mcpserver.ScopeSession, PathOptions{}); err != nil {
		t.Fatal(err)
	}
	if out := editAlpha(t, h, ro); !strings.Contains(out, ro+" is open to dun for reading only") {
		t.Errorf("read-only neighbour: %s", out)
	}
	if b, _ := os.ReadFile(ro); strings.Contains(string(b), "gamma") {
		t.Error("edited a read-only file")
	}
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") {
		t.Errorf("the write file: %s", out)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": ro}); !strings.Contains(out, "alpha") {
		t.Errorf("read the read-only file: %s", out)
	}
}

// A project or global grant one running session gets is the other running
// session's too: it neither asks again nor refuses (Carl 2026-12-10: its
// file tools kept the grants they had built until it edited one itself).
func TestFileAccess_GrantReachesARunningSession(t *testing.T) {
	for ans, scope := range map[string]string{fileperm.AllowProject: mcpserver.ScopeProject, fileperm.AllowGlobal: mcpserver.ScopeGlobal} {
		t.Run(scope, func(t *testing.T) {
			a := &accessAsker{ans: ans}
			h1, ws, outside := accessHarness(t, a)
			b := &accessAsker{ans: fileperm.Deny}
			h2, err := Start(context.Background(), Config{Workspace: ws, SessionFile: filepath.Join(t.TempDir(), "s2.jsonl"), Client: &scriptRunner{}, Ask: b.ask})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { h2.Close() })
			// h2 builds its grants first: none for outside yet.
			if out := fileCall(t, h2, "read", map[string]any{"path": filepath.Join(ws, "x")}); out == "" {
				t.Fatal("no output")
			}
			if out := editAlpha(t, h1, outside); strings.Contains(out, "ERROR") {
				t.Fatalf("h1 edit after yes: %s", out)
			}
			out := fileCall(t, h2, "read", map[string]any{"path": outside})
			if !strings.Contains(out, "gamma") || len(b.asks) != 0 {
				t.Fatalf("h2 read after h1's %s grant: %s (asks %q)", scope, out, b.asks)
			}
		})
	}
}
