package memory

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/raglit"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// fakeRag is a Rag that records calls and answers searches from hits;
// down makes every call fail as unreachable (harness memrecall_test.go has
// the full one).
type fakeRag struct {
	mu      sync.Mutex
	down    bool
	ingests []proto.RagIngest
	forgets []proto.RagForget
	syncs   []proto.RagSync
	tags    []proto.RagTag
	hits    map[string][]proto.RagHit // by project ("" global)
	mode    string
	// ingestErr, when set, is every ingest's error (a dund that took
	// past the call's bound: context.DeadlineExceeded).
	ingestErr error
}

func (f *fakeRag) isDown() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.down
}

func (f *fakeRag) setDown(v bool) {
	f.mu.Lock()
	f.down = v
	f.mu.Unlock()
}

func (f *fakeRag) Search(_ context.Context, q proto.RagSearch) (*proto.RagHits, error) {
	if f.isDown() {
		return nil, ErrDown
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	mode := f.mode
	if mode == "" {
		mode = "fts"
	}
	return &proto.RagHits{Mode: mode, Hits: f.hits[q.Project]}, nil
}

func (f *fakeRag) Ingest(_ context.Context, q proto.RagIngest) (*proto.RagIngested, error) {
	if f.isDown() {
		return nil, ErrDown
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ingestErr != nil {
		return nil, f.ingestErr
	}
	f.ingests = append(f.ingests, q)
	return &proto.RagIngested{Job: int64(len(f.ingests)), URL: "file://" + q.Path}, nil
}

func (f *fakeRag) Forget(_ context.Context, q proto.RagForget) (*proto.RagForgotten, error) {
	if f.isDown() {
		return nil, ErrDown
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forgets = append(f.forgets, q)
	return &proto.RagForgotten{Removed: true}, nil
}

func (f *fakeRag) Sync(_ context.Context, q proto.RagSync) (*proto.RagSynced, error) {
	if f.isDown() {
		return nil, ErrDown
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.syncs = append(f.syncs, q)
	return &proto.RagSynced{Queued: len(q.Files), Removed: len(q.Gone)}, nil
}

func (f *fakeRag) Tag(_ context.Context, q proto.RagTag) (*proto.RagTagged, error) {
	if f.isDown() {
		return nil, ErrDown
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tags = append(f.tags, q)
	return &proto.RagTagged{URL: "file://" + q.Path}, nil
}

func (f *fakeRag) syncCalls() []proto.RagSync {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.syncs)
}

// memWith is a store and finder over f, in a temp DUN_HOME, with the
// notices it gave.
func memWith(t *testing.T, f *fakeRag) (*Store, *Finder, *[]string) {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	var mu sync.Mutex
	var notices []string
	l := NewLink(f, "proj", func(s string) { mu.Lock(); notices = append(notices, s); mu.Unlock() })
	m := NotesFor(l, t.TempDir())
	m.dir = memoryDir("proj")
	return m, &Finder{l: l, m: m}, &notices
}

// A note goes to the memories index of its scope, with its tags; global
// notes live in their own directory.
func TestMemRecall_AddIngestsIntoTheScopesIndexWithTags(t *testing.T) {
	f := &fakeRag{}
	m, _, _ := memWith(t, f)
	out, err := m.apply(toolArgs{Action: "add", Content: "Builds need CGO off.", Question: "how to build?", Tags: []string{"Build", " build ", "CI"}}, NoteMeta{})
	if err != nil || !strings.HasPrefix(out, "saved ") || strings.Contains(out, "global") {
		t.Fatalf("project add: %q %v", out, err)
	}
	out, err = m.apply(toolArgs{Action: "add", Content: "The user writes fragments, not prose.", Scope: "global"}, NoteMeta{})
	if err != nil || !strings.HasSuffix(out, "(global)") {
		t.Fatalf("global add: %q %v", out, err)
	}
	if _, err := m.apply(toolArgs{Action: "add", Content: "x", Scope: "team"}, NoteMeta{}); err == nil {
		t.Error("an unknown scope was taken")
	}
	if _, err := m.apply(toolArgs{Action: "add", Content: "x", Tags: []string{"a,b"}}, NoteMeta{}); err == nil {
		t.Error("a tag with a comma was taken")
	}
	if len(f.ingests) != 2 {
		t.Fatalf("ingests %+v", f.ingests)
	}
	p, g := f.ingests[0], f.ingests[1]
	if p.Project != "proj" || p.Index != "memories" || filepath.Dir(p.Path) != m.dir || p.Title != "how to build?" ||
		!slices.Equal(p.Tags, []string{"build", "ci", "kind:memory"}) {
		t.Errorf("project ingest %+v", p)
	}
	if g.Project != "" || filepath.Dir(g.Path) != memoryDir(globalMemoryDir) {
		t.Errorf("global ingest %+v", g)
	}
	b, _ := os.ReadFile(p.Path)
	if !strings.Contains(string(b), "tags: build, ci\n") {
		t.Errorf("the note's frontmatter lacks its tags:\n%s", b)
	}
	// refine keeps the tags it is not given, and finds a global note too.
	if _, err := m.apply(toolArgs{Action: "refine", OldText: "CGO off", Content: "Builds need CGO on.", Why: "w", Source: "user"}, NoteMeta{}); err != nil {
		t.Fatal(err)
	}
	if last := f.ingests[len(f.ingests)-1]; !slices.Equal(last.Tags, []string{"build", "ci", "kind:memory"}) {
		t.Errorf("refine dropped the tags: %+v", last)
	}
	if _, err := m.apply(toolArgs{Action: "void", OldText: "fragments", Why: "w", Source: "user"}, NoteMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(f.forgets) != 1 || f.forgets[0].Project != "" {
		t.Errorf("forget %+v, want the global index", f.forgets)
	}
	ls := m.List()
	if len(ls) != 2 || !ls[1].Global || !ls[1].Void || !slices.Equal(ls[0].Tags, []string{"build", "ci"}) {
		t.Errorf("list %+v", ls)
	}
}

// A note found twice (its text and the caption its tags became) is one hit,
// with the best of both measures; a hit outside the notes, or on a file that
// is gone, is dropped.
func TestMemRecall_FindKeepsOneHitPerNote(t *testing.T) {
	f := &fakeRag{mode: "hybrid"}
	m, mf, _ := memWith(t, f)
	_, _ = m.apply(toolArgs{Action: "add", Content: "Deploys go through the zebra cluster.", Question: "where do deploys go?"}, NoteMeta{})
	note := f.ingests[0].Path
	sim := 0.71
	f.hits = map[string][]proto.RagHit{"proj": {
		{Path: "file://" + note, Title: "where do deploys go?", Text: "Deploys go through the zebra cluster.", Score: 0.03, Matched: 1, Terms: 2},
		{Path: "file://" + note, Title: "where do deploys go?", Text: "caption", Score: 0.02, Similarity: &sim},
		{Path: "file:///elsewhere/x.md", Score: 0.5},
		{Path: "file://" + filepath.Join(m.dir, "gone.md"), Score: 0.5},
	}}
	hits, err := mf.Find(context.Background(), []string{"zebra deploys"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].DocID != note || hits[0].Score != 0.03 {
		t.Fatalf("hits %+v, want the one note", hits)
	}
	h, ok := mf.l.hit(note)
	if !ok || !h.Meta.HasSim || h.Meta.Sim != 0.71 || h.Meta.Matched != 1 || h.Meta.Terms != 2 || !h.Meaning || h.Index != "proj/memories" {
		t.Errorf("measures %+v", h)
	}
}

// dund down: the note is written and the result says it is not indexed yet;
// recall searches the files and says once that it is degraded; on the next
// contact the whole set goes to dund, voided notes as gone.
func TestMemRecall_DundDownDegradesAndReconcilesOnReconnect(t *testing.T) {
	f := &fakeRag{down: true}
	m, mf, notices := memWith(t, f)
	out, err := m.apply(toolArgs{Action: "add", Content: "Never stash to tidy: a stash lost untracked work.", Question: "may I git stash?"}, NoteMeta{})
	if err != nil || !strings.Contains(out, "dund is not reachable") {
		t.Fatalf("add with dund down: %q %v", out, err)
	}
	_, _ = m.apply(toolArgs{Action: "add", Content: "The tests need postgres.", Scope: "global"}, NoteMeta{})
	out, err = m.apply(toolArgs{Action: "void", OldText: "postgres", Why: "sqlite now", Source: "user"}, NoteMeta{})
	if err != nil || !strings.Contains(out, "leaves the index when dund is") {
		t.Fatalf("void with dund down: %q %v", out, err)
	}
	hits, err := mf.Find(context.Background(), []string{"should I stash my untracked work before rebasing?"})
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].DocID, "may-i-git-stash") {
		t.Fatalf("local recall: %+v %v", hits, err)
	}
	if h, _ := mf.l.hit(hits[0].DocID); h.Meaning || h.Meta.Terms == 0 || h.Meta.Matched == 0 || h.Index != localIndex {
		t.Errorf("a local hit is for the coverage rule: %+v", h)
	}
	if hits, _ := mf.Find(context.Background(), []string{"postgres"}); len(hits) != 0 {
		t.Errorf("a voided note was recalled: %+v", hits)
	}
	if len(*notices) != 1 || !strings.Contains((*notices)[0], "plain word search") {
		t.Errorf("notices %q, want one", *notices)
	}

	f.setDown(false)
	if _, err := mf.Find(context.Background(), []string{"stash"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(f.syncCalls()) == 2 })
	s := f.syncCalls()
	byProject := map[string]proto.RagSync{s[0].Project: s[0], s[1].Project: s[1]}
	if p := byProject["proj"]; len(p.Files) != 1 || !strings.Contains(p.Files[0].Path, "may-i-git-stash") || p.Files[0].Title != "may I git stash?" {
		t.Errorf("project sync %+v", p)
	}
	if g := byProject[""]; len(g.Files) != 0 || len(g.Gone) != 1 || strings.HasSuffix(g.Gone[0], voidSuffix) {
		t.Errorf("global sync %+v, want the voided note as gone", g)
	}
	// Synced: another contact does not send the set again. Once the link
	// holds the sync as done, a contact decides on its own goroutine, so
	// a second sync would have been counted when Find returns.
	waitFor(t, 5*time.Second, func() bool {
		mf.l.mu.Lock()
		defer mf.l.mu.Unlock()
		return mf.l.synced && !mf.l.syncing
	})
	_, _ = mf.Find(context.Background(), []string{"stash"})
	if n := len(f.syncCalls()); n != 2 {
		t.Errorf("%d syncs after a second contact, want 2", n)
	}
	if len(*notices) != 1 {
		t.Errorf("degraded said %d times", len(*notices))
	}
}

// A session note lives in the session's directory and goes into the
// project's index; a search finds it in that session and its children (the
// same directory), never in another session; the sync sends it; /memories
// lists it as session.
func TestMemRecall_SessionScope(t *testing.T) {
	f := &fakeRag{}
	m, mf, _ := memWith(t, f)
	sess := filepath.Join(t.TempDir(), "s1.memory")
	m.WithSession(sess)
	out, err := m.apply(toolArgs{Action: "add", Content: "This run targets the zebra cluster.", Question: "which cluster?", Scope: "session"}, NoteMeta{})
	if err != nil || !strings.Contains(out, "(session)") {
		t.Fatalf("session add: %q %v", out, err)
	}
	if len(f.ingests) != 1 || f.ingests[0].Project != "proj" || filepath.Dir(f.ingests[0].Path) != sess {
		t.Fatalf("ingest %+v, want the project's index from the session's directory", f.ingests)
	}
	note := f.ingests[0].Path
	other := filepath.Join(t.TempDir(), "s2.memory", "x.md")
	f.hits = map[string][]proto.RagHit{"proj": {
		{Path: "file://" + note, Title: "which cluster?", Score: 0.4, Matched: 1, Terms: 1},
		{Path: "file://" + other, Title: "another session's", Score: 0.5, Matched: 1, Terms: 1},
	}}
	hits, err := mf.Find(context.Background(), []string{"zebra cluster"})
	if err != nil || len(hits) != 1 || hits[0].DocID != note {
		t.Fatalf("hits %+v %v, want this session's note only", hits, err)
	}
	if g := m.Group(note); g != GroupMemory {
		t.Errorf("group %q, want the project's", g)
	}
	// A child's store over the root's session directory sees it.
	child := NotesFor(mf.l, t.TempDir()).WithSession(sess)
	child.dir = m.dir
	if p := child.Named(KindMemory, "which-cluster"); p != note {
		t.Errorf("child Named = %q, want %q", p, note)
	}
	ls := m.List()
	if len(ls) != 1 || ls[0].Scope != ScopeSession || ls[0].Global {
		t.Errorf("list %+v", ls)
	}
	if _, err := NotesFor(mf.l, t.TempDir()).apply(toolArgs{Action: "add", Content: "x", Scope: "session"}, NoteMeta{}); err == nil {
		t.Error("a session add with no session directory was taken")
	}
	// The sync sends the session's directory under the project.
	f.mu.Lock()
	f.syncs = nil
	f.mu.Unlock()
	NewLink(f, "proj", nil).syncOnce(m)
	found := false
	for _, s := range f.syncCalls() {
		for _, fl := range s.Files {
			found = found || (fl.Path == note && s.Project == "proj")
		}
	}
	if !found {
		t.Errorf("syncs %+v lack the session note", f.syncCalls())
	}
}

func waitFor(t *testing.T, limit time.Duration, ok func() bool) {
	t.Helper()
	testwait.Until(t, "the condition", 0, ok)
}

// fakeRaglitClient records the layer a document went to and serves forgets;
// down makes every call fail (daemon unreachable). hits serves canned
// search results per layer.
type fakeRaglitClient struct {
	mu      sync.Mutex
	down    bool
	uploads []struct {
		index, name, text string
	}
	forgets []struct{ index, path string }
	hits    map[string][]raglit.SearchHit // by index name
}

func (f *fakeRaglitClient) Upload(_ context.Context, index string, doc raglit.UploadDoc) (raglit.UploadResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return raglit.UploadResult{}, raglit.ErrUnavailable
	}
	f.uploads = append(f.uploads, struct {
		index, name, text string
	}{index, doc.Name, doc.Text})
	return raglit.UploadResult{Index: index, Path: "/layers/" + index + "/" + doc.Name}, nil
}

func (f *fakeRaglitClient) Forget(_ context.Context, index, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return raglit.ErrUnavailable
	}
	f.forgets = append(f.forgets, struct{ index, path string }{index, path})
	return nil
}

func (f *fakeRaglitClient) Search(_ context.Context, index, query string, limit int) ([]raglit.SearchHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return nil, raglit.ErrUnavailable
	}
	return f.hits[index], nil
}

// memWithRaglit is memWith plus a raglit registration: the link uploads
// notes to their layer.
func memWithRaglit(t *testing.T, f *fakeRag, rc *fakeRaglitClient) (*Store, raglit.Registration) {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	reg := raglit.Registration{ProjectID: "r", Namespace: "ns", Base: "ns__base", Private: "ns__u1-priv", Public: "ns__u1-pub"}
	l := NewLinkWithRaglit(f, "proj", func(s string) {}, rc, reg)
	m := NotesFor(l, t.TempDir())
	m.dir = memoryDir("proj")
	return m, reg
}

// A note goes to the private layer; a refine re-uploads the same name to
// it; a void forgets it from the layer it went to (the public one for an
// old public: true note) and keeps the file; a layer failure leaves the
// note saved locally.
func TestMemRecall_RaglitLayers(t *testing.T) {
	f := &fakeRag{}
	rc := &fakeRaglitClient{}
	m, reg := memWithRaglit(t, f, rc)
	if _, err := m.apply(toolArgs{Action: "add", Content: "Builds need CGO off.", Question: "how to build?"}, NoteMeta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.apply(toolArgs{Action: "add", Content: "The deploy uses the canary lane."}, NoteMeta{}); err != nil {
		t.Fatal(err)
	}
	rc.mu.Lock()
	if len(rc.uploads) != 2 || rc.uploads[0].index != reg.Private || rc.uploads[1].index != reg.Private {
		t.Fatalf("uploads %+v, want both private", rc.uploads)
	}
	p1 := rc.uploads[1].name
	p0 := rc.uploads[0].name // the document name: the note's file name
	rc.mu.Unlock()
	// The daemon's path is in the note's frontmatter, so the void forgets
	// the right document.
	pth := ""
	if ps, _ := filepath.Glob(filepath.Join(m.dir, "*.md")); len(ps) == 2 {
		for _, p := range ps {
			b, _ := os.ReadFile(p)
			if strings.Contains(string(b), "how to build?") {
				pth = p
			}
		}
	}
	if n, _ := readNote(pth); n.meta["raglit_path"] != "/layers/"+reg.Private+"/"+p0 {
		t.Errorf("raglit_path in frontmatter = %q, want the upload's path", n.meta["raglit_path"])
	}
	// A refine re-uploads under the same name, to the same layer.
	if _, err := m.apply(toolArgs{Action: "refine", OldText: "CGO off", Content: "Builds need CGO on.", Why: "w", Source: "user"}, NoteMeta{}); err != nil {
		t.Fatal(err)
	}
	rc.mu.Lock()
	if len(rc.uploads) != 3 || rc.uploads[2].index != reg.Private || rc.uploads[2].name != p0 {
		t.Fatalf("refine uploads %+v, want the same name to the private layer", rc.uploads)
	}
	rc.mu.Unlock()
	// An old note uploaded public: a void forgets it from the public layer.
	canary, _ := m.find("canary")
	setNoteField(canary, "public", "true")
	setNoteField(canary, "raglit_path", "/layers/"+reg.Public+"/"+p1)
	if _, err := m.apply(toolArgs{Action: "void", OldText: "canary", Why: "w", Source: "user"}, NoteMeta{}); err != nil {
		t.Fatal(err)
	}
	rc.mu.Lock()
	if len(rc.forgets) != 1 || rc.forgets[0].index != reg.Public || !strings.HasPrefix(rc.forgets[0].path, "/layers/"+reg.Public+"/") {
		t.Fatalf("forgets %+v, want the public layer's path", rc.forgets)
	}
	rc.mu.Unlock()
	if vs, _ := filepath.Glob(filepath.Join(m.dir, "*.md"+voidSuffix)); len(vs) != 1 {
		t.Errorf("voided file kept: %v", vs)
	}
	// A layer failure is a down-note, never a hard failure: the note is
	// saved locally and the dund ingest proceeds.
	rc.mu.Lock()
	rc.down = true
	rc.mu.Unlock()
	out, err := m.apply(toolArgs{Action: "add", Content: "The queue drains on restart.", Question: "drain?"}, NoteMeta{})
	if err != nil || !strings.HasPrefix(out, "saved ") {
		t.Fatalf("a layer failure failed the write: %q %v", out, err)
	}
}

// dund is down, the remote raglit layer is reachable: a later session on a
// different machine retrieves the note from the remote layer.
func TestFinderFindRetrievesFromRemoteRaglitLayer(t *testing.T) {
	f := &fakeRag{down: true}
	rc := &fakeRaglitClient{
		hits: map[string][]raglit.SearchHit{
			"ns__u1-priv": {
				{DocID: "note-123.md", Snippet: "The build needs CGO off.", Score: 0.42, Title: "how to build?", Index: "ns__u1-priv", Name: "how-to-build.md", Kind: "memory", Similarity: 0.88},
				{DocID: "note-456.md", Snippet: "Deploys go through the canary lane.", Score: 0.31, Title: "where do deploys go?", Index: "ns__u1-priv", Name: "where-do-deploys-go.md", Kind: "memory", Similarity: 0.74},
			},
		},
	}
	t.Setenv("DUN_HOME", t.TempDir())
	reg := raglit.Registration{ProjectID: "r", Namespace: "ns", Base: "ns__base", Private: "ns__u1-priv", Public: "ns__u1-pub"}
	l := NewLinkWithRaglit(f, "proj", func(s string) {}, rc, reg)
	m := NotesFor(l, t.TempDir())
	m.dir = memoryDir("proj")
	finder := &Finder{l: l, m: m}

	hits, err := finder.Find(context.Background(), []string{"how to build"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("hits %+v, want 2 remote hits", hits)
	}
	if hits[0].DocID != "note-123.md" || hits[0].Title != "how to build?" || hits[0].Score != 0.42 || hits[0].Line != "The build needs CGO off." {
		t.Errorf("hit[0] %+v", hits[0])
	}
	if hits[1].DocID != "note-456.md" || hits[1].Title != "where do deploys go?" {
		t.Errorf("hit[1] %+v", hits[1])
	}
	// The hit's measures carry the similarity from the remote layer.
	h, ok := l.hit("note-123.md")
	if !ok || !h.Meaning || !h.Meta.HasSim || h.Meta.Sim != 0.88 || h.Index != raglitIndex {
		t.Errorf("measures for note-123 %+v, want meaning with sim 0.88 from %s", h, raglitIndex)
	}
}

// dund is down and the remote layer is also unreachable: the local file scan
// is the last resort.
func TestFinderFindFallsBackToLocalWhenRemoteLayerDown(t *testing.T) {
	f := &fakeRag{down: true}
	rc := &fakeRaglitClient{down: true}
	t.Setenv("DUN_HOME", t.TempDir())
	reg := raglit.Registration{ProjectID: "r", Namespace: "ns", Base: "ns__base", Private: "ns__u1-priv", Public: "ns__u1-pub"}
	l := NewLinkWithRaglit(f, "proj", func(s string) {}, rc, reg)
	m := NotesFor(l, t.TempDir())
	m.dir = memoryDir("proj")
	finder := &Finder{l: l, m: m}

	// A note on disk; dund down, remote layer down.
	if _, err := m.apply(toolArgs{Action: "add", Content: "The build needs CGO off.", Question: "how to build?"}, NoteMeta{}); err != nil {
		t.Fatal(err)
	}
	hits, err := finder.Find(context.Background(), []string{"how to build"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("hits %+v, want 1 local hit", hits)
	}
	if !strings.Contains(hits[0].DocID, "how-to-build") {
		t.Errorf("hit %+v, want the local note", hits[0])
	}
}

// dund is up: the remote layer is not consulted; local dund results come first.
func TestFinderFindDoesNotConsultRemoteWhenDundIsUp(t *testing.T) {
	f := &fakeRag{mode: "hybrid"}
	rc := &fakeRaglitClient{
		hits: map[string][]raglit.SearchHit{
			"ns__u1-priv": {
				{DocID: "remote-note.md", Snippet: "should not appear", Score: 0.99, Title: "remote", Index: "ns__u1-priv"},
			},
		},
	}
	t.Setenv("DUN_HOME", t.TempDir())
	reg := raglit.Registration{ProjectID: "r", Namespace: "ns", Base: "ns__base", Private: "ns__u1-priv", Public: "ns__u1-pub"}
	l := NewLinkWithRaglit(f, "proj", func(s string) {}, rc, reg)
	m := NotesFor(l, t.TempDir())
	m.dir = memoryDir("proj")
	finder := &Finder{l: l, m: m}

	// dund is up and returns a hit for a local note.
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(m.dir, "local-note.md")
	if err := os.WriteFile(notePath, []byte("---\nquestion: how to build?\n---\nThe build needs CGO off.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sim := 0.9
	f.hits = map[string][]proto.RagHit{"proj": {
		{Path: "file://" + notePath, Title: "how to build?", Text: "The build needs CGO off.", Score: 0.5, Similarity: &sim},
	}}
	hits, err := finder.Find(context.Background(), []string{"how to build"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].DocID != notePath {
		t.Fatalf("hits %+v, want only the local dund hit", hits)
	}
}

// An ingest that runs past its bound (dund slow: a first ingest opens its
// index, and a starved disk took a minute) leaves the index behind: the
// result says dund did not answer, not that it is not reachable, and the
// next call that reaches dund syncs the note, as after dund was down.
func TestMemRecall_AnIngestPastItsBoundIsSyncedLater(t *testing.T) {
	f := &fakeRag{}
	m, mf, _ := memWith(t, f)
	if _, err := mf.Find(context.Background(), []string{"anything"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		mf.l.mu.Lock()
		defer mf.l.mu.Unlock()
		return mf.l.synced && !mf.l.syncing
	})
	f.mu.Lock()
	f.ingestErr = context.DeadlineExceeded
	f.mu.Unlock()
	out, err := m.apply(toolArgs{Action: "add", Content: "The walrus job runs at night.", Question: "when does walrus run?"}, NoteMeta{})
	if err != nil || !strings.HasPrefix(out, "saved ") ||
		!strings.Contains(out, "dund did not answer within 10s: the note is on disk, and it is indexed when dund answers") ||
		strings.Contains(out, "not reachable") {
		t.Fatalf("add past the bound: %q %v", out, err)
	}
	f.mu.Lock()
	f.ingestErr = nil
	f.mu.Unlock()
	if _, err := mf.Find(context.Background(), []string{"walrus"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, s := range f.syncCalls() {
			for _, file := range s.Files {
				if strings.Contains(file.Path, "when-does-walrus-run") {
					return true
				}
			}
		}
		return false
	})
}
