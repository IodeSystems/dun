package harness

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/fileperm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// After a yes the expand question offers the file, its directory and the
// git root, the root recommended; a pick opens that directory, and a
// sibling, or a file elsewhere in the repository, then asks nothing. A
// path that only shares the prefix (/x/repo vs /x/repoX) still asks, and
// so does a `..` that climbs out of the grant.
func TestFileAccess_ExpandToGitRoot(t *testing.T) {
	parallel(t)
	testUserHome(t)
	a := &accessAsker{ans: fileperm.AllowProject}
	h, _, outside := accessHarness(t, a)
	repo := filepath.Dir(outside)
	sub := filepath.Join(repo, "sub")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	os.MkdirAll(sub, 0o755)
	f := filepath.Join(sub, "f.txt")
	os.WriteFile(f, []byte("alpha\n"), 0o644)
	a.expand = "git root: " + repo + "/"
	if out := editAlpha(t, h, f); strings.Contains(out, "ERROR") {
		t.Fatalf("edit: %s", out)
	}
	want := []string{"just this file: " + f, "parent directory: " + sub + "/", "git root: " + repo + "/"}
	if len(a.expands) != 1 || !slices.Equal(a.expandOpts[0], want) || !slices.Equal(a.expandRec[0], want[:1]) {
		t.Fatalf("expand %q opts %q rec %q", a.expands, a.expandOpts, a.expandRec)
	}
	if e := entryFor(h, repo); e == nil || !e.Dir || !e.Write || e.From != mcpserver.ScopeProject {
		t.Fatalf("root entry: %+v", e)
	}
	if e := entryFor(h, f); e != nil {
		t.Errorf("the file has its own entry too: %+v", e)
	}
	sib := filepath.Join(sub, "g.txt")
	os.WriteFile(sib, []byte("alpha\n"), 0o644)
	if out := editAlpha(t, h, sib); strings.Contains(out, "ERROR") || len(a.asks) != 1 {
		t.Errorf("sibling: %s (%d asks)", out, len(a.asks))
	}
	if out := fileCall(t, h, "file_read", map[string]any{"path": outside}); !strings.Contains(out, "alpha") || len(a.asks) != 1 {
		t.Errorf("elsewhere in the repo: %s (%d asks)", out, len(a.asks))
	}
	// /x/repo is open; /x/repoX is not.
	near := repo + "X"
	os.MkdirAll(near, 0o755)
	nf := filepath.Join(near, "n.txt")
	os.WriteFile(nf, []byte("alpha\n"), 0o644)
	a.ans = fileperm.Deny
	if out := fileCall(t, h, "file_read", map[string]any{"path": nf}); !strings.HasPrefix(out, "ERROR") || len(a.asks) != 2 {
		t.Errorf("prefix neighbour: %s (%d asks)", out, len(a.asks))
	}
	if out := fileCall(t, h, "file_read", map[string]any{"path": sub + "/../../" + filepath.Base(near) + "/n.txt"}); !strings.HasPrefix(out, "ERROR") || len(a.asks) != 3 {
		t.Errorf("../ out of the grant: %s (%d asks)", out, len(a.asks))
	}
	// A link into the grant reaches it by its real path.
	link := filepath.Join(filepath.Dir(near), "lnk")
	if os.Symlink(sub, link) == nil {
		if out := fileCall(t, h, "file_read", map[string]any{"path": filepath.Join(link, "g.txt")}); !strings.Contains(out, "gamma") || len(a.asks) != 3 {
			t.Errorf("through a link: %s (%d asks)", out, len(a.asks))
		}
	}
}

// The parent directory, read only for a read. The recommendation is still
// the narrowest, the file.
func TestFileAccess_ExpandToParent(t *testing.T) {
	parallel(t)
	testUserHome(t)
	a := &accessAsker{ans: fileperm.AllowSession}
	h, _, outside := accessHarness(t, a)
	dir := filepath.Dir(outside)
	a.expand = "parent directory: " + dir + "/"
	if out := fileCall(t, h, "file_read", map[string]any{"path": outside}); !strings.Contains(out, "alpha") {
		t.Fatalf("read: %s", out)
	}
	if len(a.expandRec) != 1 || !slices.Equal(a.expandRec[0], []string{"just this file: " + outside}) {
		t.Errorf("rec %q", a.expandRec)
	}
	if e := entryFor(h, dir); e == nil || !e.Dir || e.Write || e.From != mcpserver.ScopeSession {
		t.Fatalf("dir entry: %+v", e)
	}
	sib := filepath.Join(dir, "s.txt")
	os.WriteFile(sib, []byte("beta\n"), 0o644)
	if out := fileCall(t, h, "file_read", map[string]any{"path": sib}); !strings.Contains(out, "beta") || len(a.asks) != 1 {
		t.Errorf("sibling: %s (%d asks)", out, len(a.asks))
	}
}

// Another directory typed in: it opens, and the file too when it does not
// hold it; a glob opens the file only, and the model reads why.
func TestFileAccess_ExpandOther(t *testing.T) {
	parallel(t)
	testUserHome(t)
	a := &accessAsker{ans: fileperm.AllowSession}
	h, _, outside := accessHarness(t, a)
	other := t.TempDir()
	a.expand = other
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") {
		t.Fatalf("edit: %s", out)
	}
	if e := entryFor(h, realAbs(other)); e == nil || !e.Dir || !e.Write {
		t.Errorf("other entry: %+v", e)
	}
	if e := entryFor(h, outside); e == nil || !e.Write {
		t.Errorf("the file, not under other: %+v", e)
	}
	a2 := &accessAsker{ans: fileperm.AllowSession}
	h2, _, outside2 := accessHarness(t, a2)
	a2.expand = filepath.Dir(outside2) + "/*.txt"
	out := fileCall(t, h2, "file_read", map[string]any{"path": outside2})
	if !strings.Contains(out, "alpha") || !strings.Contains(out, "a glob") {
		t.Errorf("glob: %s", out)
	}
	if e := entryFor(h2, filepath.Dir(outside2)); e != nil {
		t.Errorf("a glob opened the directory: %+v", e)
	}
}

// A yes for everywhere asks the second question too, and the widened
// directory opens globally (Carl 2026-12-09); a second question with no
// answer opens the file.
func TestFileAccess_ExpandEverywhereOrUnanswered(t *testing.T) {
	testUserHome(t)
	a := &accessAsker{ans: fileperm.AllowGlobal}
	h, _, outside := accessHarness(t, a)
	a.expand = filepath.Dir(outside)
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") || len(a.expands) != 1 {
		t.Fatalf("everywhere: %s (%d expands)", out, len(a.expands))
	}
	if e := entryFor(h, realAbs(filepath.Dir(outside))); e == nil || !e.Dir || e.From != mcpserver.ScopeGlobal || !e.Write {
		t.Errorf("everywhere entry: %+v", e)
	}
	a2 := &accessAsker{ans: fileperm.AllowSession, expandErr: errors.New("interrupted")}
	h2, _, outside2 := accessHarness(t, a2)
	if out := fileCall(t, h2, "file_read", map[string]any{"path": outside2}); !strings.Contains(out, "alpha") || len(a2.expands) != 1 {
		t.Fatalf("unanswered: %s (%d expands)", out, len(a2.expands))
	}
	if e := entryFor(h2, outside2); e == nil || e.From != mcpserver.ScopeSession {
		t.Errorf("unanswered entry: %+v", e)
	}
	if e := entryFor(h2, filepath.Dir(outside2)); e != nil {
		t.Errorf("unanswered opened the directory: %+v", e)
	}
}

// Words that name no choice and no path ask the expand question once more;
// unclear twice opens the file, the words its note (Carl 2026-12-09).
func TestFileAccess_ExpandUnclearAsksAgain(t *testing.T) {
	parallel(t)
	testUserHome(t)
	a := &accessAsker{ans: fileperm.AllowSession}
	h, _, outside := accessHarness(t, a)
	dir := filepath.Dir(outside)
	a.expands2 = []string{"whichever is smaller", "parent directory: " + dir + "/"}
	if out := fileCall(t, h, "file_read", map[string]any{"path": outside}); !strings.Contains(out, "alpha") {
		t.Fatalf("read: %s", out)
	}
	if len(a.expands) != 2 || !strings.Contains(a.expands[1], `"whichever is smaller"`) || !slices.Equal(a.expandOpts[0], a.expandOpts[1]) {
		t.Fatalf("expands %q", a.expands)
	}
	if e := entryFor(h, dir); e == nil || !e.Dir {
		t.Fatalf("dir entry: %+v", e)
	}
	a2 := &accessAsker{ans: fileperm.AllowSession, expands2: []string{"hmm", "whatever you think"}}
	h2, _, outside2 := accessHarness(t, a2)
	out := fileCall(t, h2, "file_read", map[string]any{"path": outside2})
	if !strings.Contains(out, "alpha") || !strings.Contains(out, "whatever you think") || len(a2.expands) != 2 {
		t.Fatalf("unclear twice: %s (%d expands)", out, len(a2.expands))
	}
	if e := entryFor(h2, filepath.Dir(outside2)); e != nil {
		t.Errorf("unclear opened the directory: %+v", e)
	}
}

// A follow-up's answer carrying a scope (ACP's form after its two-way
// permission, Carl 2026-12-09) re-scopes the grant: allow always (global),
// then project in the form, opens the typed directory for this project.
func TestFileAccess_ExpandScopeFromForm(t *testing.T) {
	testUserHome(t)
	a := &accessAsker{ans: fileperm.AllowGlobal}
	h, _, outside := accessHarness(t, a)
	other := t.TempDir()
	a.expand = fileperm.WithScope(other, fileperm.ScopeProject)
	if out := editAlpha(t, h, outside); strings.Contains(out, "ERROR") || !strings.Contains(out, "at project scope") {
		t.Fatalf("edit: %s", out)
	}
	if e := entryFor(h, realAbs(other)); e == nil || !e.Dir || !e.Write || e.From != mcpserver.ScopeProject {
		t.Errorf("typed directory: %+v", e)
	}
	for _, e := range h.AddedEntries() {
		if e.From == mcpserver.ScopeGlobal {
			t.Errorf("a global grant: %+v", e)
		}
	}
}
