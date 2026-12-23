package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// sessHarness is a session with a log file and a RagLink over rag, and the
// notices it gave.
func sessHarness(t *testing.T, rag RagLink) (*Harness, string, func() []string) {
	t.Helper()
	testHome(t)
	ws := t.TempDir()
	var mu sync.Mutex
	var notices []string
	cfg := Config{Workspace: ws, SessionFile: filepath.Join(t.TempDir(), "s1.jsonl"),
		OnNotify: func(s string) { mu.Lock(); notices = append(notices, s); mu.Unlock() }}
	if rag != nil {
		cfg.Rag = rag
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h, ws, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(notices) }
}

func putFold(t *testing.T, h *Harness, key, text string) {
	t.Helper()
	entries := []agent.Entry{{Kind: agent.KindUser, Content: "find the port"}, {Kind: agent.KindToolResult, Content: text}}
	if err := agent.PutSpan(context.Background(), lateSessionIndex{h}, agent.SessionDocFold, key, "", "Found it.", entries); err != nil {
		t.Fatal(err)
	}
}

// No dund link (DUN_MEMORY=0): no session_search, and a fold puts nothing.
func TestSessionIndex_OffWithoutARagLink(t *testing.T) {
	h, _, _ := sessHarness(t, nil)
	if slices.Contains(modelToolNames(h), agent.SessionSearchName) {
		t.Error("session_search with no RagLink")
	}
	putFold(t, h, "fold-1", "x")
	if _, err := os.Stat(foldsDir(h.cfg.SessionFile)); !os.IsNotExist(err) {
		t.Errorf("span files with no RagLink: %v", err)
	}
}

// dund down at a fold: said once, the span kept; the next fold with dund
// back syncs both.
func TestSessionIndex_DundDownIsSaidAndCaughtUp(t *testing.T) {
	parallel(t)
	rag := &fakeRag{down: true}
	h, _, notices := sessHarness(t, rag)
	putFold(t, h, "fold-1", "first")
	putFold(t, h, "fold-2", "second")
	// Both folds' syncs have run (each Put adds its sync before it
	// returns), and each said what it found.
	h.sessionIndex().syncs.Wait()
	n := 0
	for _, s := range notices() {
		if strings.Contains(s, "session history: dund is not reachable") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("said %d times: %q", n, notices())
	}
	rag.setDown(false)
	putFold(t, h, "fold-3", "third")
	waitFor(t, 5*time.Second, func() bool { return len(rag.syncCalls()) == 1 })
	if files := rag.syncCalls()[0].Files; len(files) != 3 {
		t.Errorf("caught up %d files, want 3", len(files))
	}
}

// refusingRag is a dund from before the sessions index.
type refusingRag struct{ *fakeRag }

const oldDundRefusal = `rag: no index "sessions": a project has code, docs, memories, strategies`

// Spans already on disk (written while dund was down, or a resume) are
// synced when the session starts.
func TestSessionIndex_StartSyncsExistingFolds(t *testing.T) {
	parallel(t)
	testHome(t)
	sf := filepath.Join(t.TempDir(), "s1.jsonl")
	span := filepath.Join(foldsDir(sf), "fold-0.md")
	writeRule(t, span, "# old\n\nkind: fold\nkey: fold-0\n")
	rag := &fakeRag{}
	h, err := Start(context.Background(), Config{Workspace: t.TempDir(), SessionFile: sf, Rag: rag})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	// Only the sessions index's: a global note another test left in the
	// shared DUN_HOME is synced at start too (parallel tests,
	// i_1m7rcydjs33e96z8aghtwq, 2026-12-07).
	sessionSyncs := func() []proto.RagSync {
		var out []proto.RagSync
		for _, c := range rag.syncCalls() {
			if c.Index == sessionsIndex {
				out = append(out, c)
			}
		}
		return out
	}
	waitFor(t, 5*time.Second, func() bool { return len(sessionSyncs()) == 1 })
	if f := sessionSyncs()[0].Files; len(f) != 1 || f[0].Path != span || !slices.Contains(f[0].Tags, "kind:fold") {
		t.Errorf("start sync %+v", f)
	}
}

// vanishingRag fails its first sync as dund does when a file it was sent
// is gone, after removing it.
type vanishingRag struct {
	*fakeRag
	gone string
	once sync.Once
}

func (r *vanishingRag) Sync(ctx context.Context, q proto.RagSync) (*proto.RagSynced, error) {
	var err error
	r.once.Do(func() {
		os.Remove(r.gone)
		err = errors.New("rag: stat " + r.gone + ": no such file or directory")
	})
	if err != nil {
		return nil, err
	}
	return r.fakeRag.Sync(ctx, q)
}

// A span gone between the glob and dund's read does not cost the others,
// and leaves no half-written file behind.
func TestSessionIndex_VanishedSpanDoesNotAbortTheSync(t *testing.T) {
	rag := &vanishingRag{fakeRag: &fakeRag{}}
	testHome(t)
	sf := filepath.Join(t.TempDir(), "s1.jsonl")
	rag.gone = filepath.Join(foldsDir(sf), "fold-1.md")
	var mu sync.Mutex
	var notices []string
	h, err := Start(context.Background(), Config{Workspace: t.TempDir(), SessionFile: sf, Rag: rag,
		OnNotify: func(s string) { mu.Lock(); notices = append(notices, s); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	putFold(t, h, "fold-1", "first")
	x := h.sessionIndex()
	x.wait(5 * time.Second)
	if err := x.write(agent.SessionDoc{Key: "fold-2", Kind: "fold", Body: "second"}); err != nil {
		t.Fatal(err)
	}
	x.sync(context.Background())
	calls := rag.syncCalls()
	if len(calls) == 0 {
		t.Fatal("no sync reached dund")
	}
	for _, f := range calls[len(calls)-1].Files {
		if f.Path == rag.gone {
			t.Errorf("the vanished span was sent again: %+v", calls)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(notices) != 0 {
		t.Errorf("notices %q", notices)
	}
	if tmp, _ := filepath.Glob(filepath.Join(x.dir, ".*.tmp-*")); len(tmp) != 0 {
		t.Errorf("temp files left: %v", tmp)
	}
}

// /close: the documents leave dund first, then ForgetSession takes the
// files; a prune (pruneTranscript) leaves the files.
func TestForgetSessionFolds(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	dir := foldsDir(SessionFile(ws, "s1"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	span := filepath.Join(dir, "fold-1.md")
	writeRule(t, span, "# x\n")
	writeRule(t, SessionFile(ws, "s1"), "{}\n")
	rag := &fakeRag{}
	if err := ForgetSessionFolds(rag, ws, "s1"); err != nil {
		t.Fatal(err)
	}
	if q := rag.syncCalls(); len(q) != 1 || q[0].Index != sessionsIndex || q[0].Project != mcpserver.RaglitProject(ws) || !slices.Equal(q[0].Gone, []string{span}) {
		t.Fatalf("sync %+v", q)
	}
	if !pruneTranscript(ws, "s1") {
		t.Fatal("pruneTranscript")
	}
	if _, err := os.Stat(span); err != nil {
		t.Errorf("a prune removed the span file: %v", err)
	}
	ForgetSession(ws, "s1")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("ForgetSession left %s: %v", dir, err)
	}
	if err := ForgetSessionFolds(&fakeRag{down: true}, ws, "s1"); err != nil {
		t.Errorf("no spans, nothing to do: %v", err)
	}
}

// dund down at a forget: the documents are kept in the pending list and
// sent at the next forget that reaches dund; the list then goes.
func TestForgetSessionFolds_RetriedWhenDundIsBack(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	span := filepath.Join(foldsDir(SessionFile(ws, "s1")), "fold-1.md")
	writeRule(t, span, "# x\n")
	rag := &fakeRag{down: true}
	if err := ForgetSessionFolds(rag, ws, "s1"); err == nil || !strings.Contains(err.Error(), "kept to retry") {
		t.Fatalf("down: %v", err)
	}
	ForgetSession(ws, "s1")
	pending := pendingForgetFile(RootDir(ws))
	if _, err := os.Stat(pending); err != nil {
		t.Fatalf("no pending list: %v", err)
	}
	rag.setDown(false)
	if err := ForgetSessionFolds(rag, ws, "s2"); err != nil {
		t.Fatal(err)
	}
	if q := rag.syncCalls(); len(q) != 1 || !slices.Equal(q[0].Gone, []string{span}) || q[0].Project != mcpserver.RaglitProject(ws) {
		t.Fatalf("retry %+v", q)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Errorf("the pending list stayed: %v", err)
	}
}

// A closed session's span is found from another session of the project,
// below this session's own; a prune 30 days on takes it; --forget takes it now.
func TestSessionIndex_ClosedSessionFoundThenPruned(t *testing.T) {
	parallel(t)
	rag := &fakeRag{}
	h, ws := harness(t, func(c *Config) { c.Rag = rag })
	old := foldsDir(SessionFile(ws, "old"))
	writeRule(t, filepath.Join(old, "fold-1.md"), "# older\n\nkey: fold-1\n\nzebra crossing")
	writeRule(t, SessionFile(ws, "old"), "{}\n")
	if err := KeepSessionFolds(rag, ws, "old"); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	CloseSession(ws, "old", t0)
	if _, err := os.Stat(SessionFile(ws, "old")); !os.IsNotExist(err) {
		t.Errorf("transcript stays: %v", err)
	}
	if _, err := os.Stat(filepath.Join(old, "fold-1.md")); err != nil {
		t.Fatalf("span gone: %v", err)
	}
	out, msg := ctlCall(t, h, h.control.token, "search", map[string]any{"query": "zebra", "in": "sessions"})
	if msg != "" || !strings.Contains(out, filepath.Join(old, "fold-1.md")) || !strings.Contains(out, "(past session)") {
		t.Fatalf("not found: %q %q", out, msg)
	}
	// 29 days: kept. 31 days: pruned from dund and disk.
	if g := PruneClosedFolds(rag, ws, t0.AddDate(0, 0, 29), SessionKeepDays); len(g) != 0 {
		t.Fatalf("pruned early: %v", g)
	}
	if g := PruneClosedFolds(rag, ws, t0.AddDate(0, 0, 31), SessionKeepDays); !slices.Equal(g, []string{"old"}) {
		t.Fatalf("pruned: %v", g)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("folds dir stays: %v", err)
	}
	q := rag.syncCalls()
	if last := q[len(q)-1]; !slices.Equal(last.Gone, []string{filepath.Join(old, "fold-1.md")}) {
		t.Errorf("dund not told: %+v", last)
	}
	out, _ = ctlCall(t, h, h.control.token, "search", map[string]any{"query": "zebra", "in": "sessions"})
	if strings.Contains(out, "fold-1.md") {
		t.Errorf("found after prune: %q", out)
	}
}

func TestSessionIndex_ForgetNow(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	rag := &fakeRag{}
	dir := foldsDir(SessionFile(ws, "s9"))
	span := filepath.Join(dir, "fold-1.md")
	writeRule(t, span, "# x\n\nkey: fold-1\n\nzebra")
	if err := ForgetSessionFolds(rag, ws, "s9"); err != nil {
		t.Fatal(err)
	}
	ForgetSession(ws, "s9")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("dir stays: %v", err)
	}
	if q := rag.syncCalls(); len(q) != 1 || !slices.Equal(q[0].Gone, []string{span}) {
		t.Errorf("%+v", q)
	}
}
