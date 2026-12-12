package harness

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// codeHarness is a root session over a fake dund in a temp workspace, with
// the notices it gave.
func codeHarness(t *testing.T, rag *fakeRag, cfg Config) (*Harness, string, func() []string) {
	t.Helper()
	testHome(t)
	ws := t.TempDir()
	var mu sync.Mutex
	var notices []string
	cfg.Workspace, cfg.Rag = ws, rag
	cfg.OnNotify = func(s string) { mu.Lock(); notices = append(notices, s); mu.Unlock() }
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h, ws, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(notices) }
}

// The session sends rag_index for its workspace when it starts and again
// when a turn ends; a child does not.
func TestCodeSearch_IndexAtStartAndTurnEnd(t *testing.T) {
	rag := &fakeRag{}
	h, ws, _ := codeHarness(t, rag, Config{Client: &visionRunner{vision: true}})
	waitFor(t, 5*time.Second, func() bool { return len(rag.indexCalls()) == 1 })
	if q := rag.indexCalls()[0]; q.Root != filepath.Clean(ws) || q.Project != mcpserver.RaglitProject(ws) {
		t.Fatalf("rag_index %+v, want the workspace %s", q, ws)
	}
	if _, err := h.Ask(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(rag.indexCalls()) == 2 })
}

// DUN_CODE_SEARCH=0 (NoCodeSearch): no index, no search tool.
func TestCodeSearch_OffWithNoCodeSearch(t *testing.T) {
	parallel(t)
	rag := &fakeRag{}
	h, _, _ := codeHarness(t, rag, Config{NoCodeSearch: true})
	if slices.Contains(modelToolNames(h), "search") {
		t.Error("a search tool with NoCodeSearch")
	}
	// Every rag_index goes through the code link (codeReindex): none, none
	// can be sent.
	if h.codeLink() != nil {
		t.Error("a code link with NoCodeSearch")
	}
	if n := len(rag.indexCalls()); n != 0 {
		t.Errorf("%d rag_index calls with NoCodeSearch", n)
	}
}

// A workspace of many repositories is not indexed wholesale: no rag_index,
// at start or at a turn's end. A small one is.
func TestCodeSearch_RootGuard(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := manyRepos(t, 20)
	rag := &fakeRag{}
	h, err := Start(context.Background(), Config{Workspace: ws, Rag: rag, Client: &visionRunner{vision: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	if _, err := h.Ask(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	// The root guard decides once (codeIndexRoot waits for it); the start's
	// and the turn end's reindex take the same answer, and send nothing
	// for "".
	if h.codeIndexRoot() != "" {
		t.Fatalf("root %q", h.codeIndexRoot())
	}
	if n := len(rag.indexCalls()); n != 0 {
		t.Fatalf("%d rag_index calls for a root of 20 repos: %+v", n, rag.indexCalls())
	}

	small := manyRepos(t, 2)
	rag2 := &fakeRag{}
	h2, err := Start(context.Background(), Config{Workspace: small, Rag: rag2, Client: &visionRunner{vision: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h2.Close)
	waitFor(t, 5*time.Second, func() bool { return len(rag2.indexCalls()) == 1 })
	if q := rag2.indexCalls()[0]; q.Root != filepath.Clean(small) {
		t.Fatalf("rag_index %+v", q)
	}
}
