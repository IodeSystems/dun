package ragd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// gateOff switches these "<project>/<index>" off.
func gateOff(h *Host, off ...string) {
	set := map[string]bool{}
	for _, o := range off {
		set[o] = true
	}
	h.SetSourceGate(func(project, index string) bool { return set[project+"/"+index] })
}

// A source that is off is not indexed: Index skips its files and does not
// prune what the index holds; Search says nothing from it; the index stays
// on disk with its size; Drop deletes it, and turning the source on builds
// it again.
func TestSourceOffIndexSearchDrop(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	h := open(t, t.TempDir())
	root := indexRepo(t)
	runIndex(t, h, root)
	if h.RootOf("dun") == "" {
		t.Fatal("Index did not note the project's directory")
	}
	if n := h.sourceBytes("dun")["docs"]; n == 0 {
		t.Fatal("docs index has no bytes")
	}

	gateOff(h, "dun/docs")
	if err := os.WriteFile(filepath.Join(root, "new.md"), []byte("# New\n\nthe quokka chapter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, _ := harness.IndexFiles(root)
	r, err := h.Index(proto.RagIndex{Project: "dun", Root: root}, files)
	if err != nil {
		t.Fatal(err)
	}
	if r.Docs.Queued != 0 || r.Docs.Removed != 0 || r.Docs.Current != 0 {
		t.Fatalf("docs off but touched: %+v", r.Docs)
	}
	if got := search(t, h, proto.RagSearch{Project: "dun", Index: "docs", Query: "harpoon", Mode: "fts"}); len(got.Hits) != 0 || !strings.Contains(got.Note, "off") {
		t.Fatalf("docs off but searched: %+v", got)
	}
	if got := search(t, h, proto.RagSearch{Project: "dun", Index: "code", Query: "walrus", Mode: "fts"}); len(got.Hits) == 0 {
		t.Fatal("code is on and must be searched")
	}
	if _, err := h.Ingest(proto.RagIngest{Project: "dun", Index: "docs", Path: filepath.Join(root, "new.md")}); err == nil {
		t.Fatal("ingest into an index that is off must be refused")
	}
	// Off keeps the index: it is still on disk with its size.
	if n := h.sourceBytes("dun")["docs"]; n == 0 {
		t.Fatal("off must keep the index on disk")
	}

	d, err := h.Drop(proto.RagDrop{Project: "dun", Index: "docs"})
	if err != nil || !d.Removed || d.Bytes == 0 {
		t.Fatalf("drop: %+v %v", d, err)
	}
	if _, ok := h.sourceBytes("dun")["docs"]; ok {
		t.Fatal("drop left the docs index on disk")
	}
	if n := h.sourceBytes("dun")["code"]; n == 0 {
		t.Fatal("drop touched code")
	}

	// On again: indexed from scratch, the new file too.
	gateOff(h)
	files, _ = harness.IndexFiles(root)
	if r, err = h.Index(proto.RagIndex{Project: "dun", Root: root}, files); err != nil || r.Docs.Queued != 2 {
		t.Fatalf("re-enabled: %+v %v, want 2 docs queued from scratch", r, err)
	}
}

// Sync (sessions, memory) of an index that is off queues nothing and
// removes nothing.
func TestSourceOffSync(t *testing.T) {
	h := open(t, t.TempDir())
	p := writeDoc(t, "span.md", "# span\n\nthe pangolin\n")
	got, err := h.Sync(proto.RagSync{Project: "dun", Index: "sessions", Files: []proto.RagSyncFile{{Path: p}}})
	if err != nil || got.Queued != 1 {
		t.Fatalf("on: %+v %v", got, err)
	}
	waitIdle(t, h, "dun", "sessions")
	gateOff(h, "dun/sessions")
	p2 := writeDoc(t, "span2.md", "# span\n\nthe aardvark\n")
	got, err = h.Sync(proto.RagSync{Project: "dun", Index: "sessions", Files: []proto.RagSyncFile{{Path: p2}}, Gone: []string{p}})
	if err != nil || got.Queued != 0 || got.Removed != 0 {
		t.Fatalf("off: %+v %v", got, err)
	}
	if hits := search(t, h, proto.RagSearch{Project: "dun", Index: "sessions", Query: "pangolin", Mode: "fts"}); len(hits.Hits) != 0 {
		t.Fatalf("searched while off: %+v", hits)
	}
	gateOff(h)
	if hits := search(t, h, proto.RagSearch{Project: "dun", Index: "sessions", Query: "pangolin", Mode: "fts"}); len(hits.Hits) == 0 {
		t.Fatal("what was indexed before it went off is still there when it is on again")
	}
}

// Drop refuses what it cannot name and a project's index that does not exist
// is not an error.
func TestDropEdges(t *testing.T) {
	h := open(t, t.TempDir())
	if _, err := h.Drop(proto.RagDrop{Project: "dun", Index: "nope"}); err == nil {
		t.Error("unknown index must be refused")
	}
	if d, err := h.Drop(proto.RagDrop{Project: "dun", Index: "docs"}); err != nil || d.Removed {
		t.Errorf("no index: %+v %v", d, err)
	}
}
