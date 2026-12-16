package port

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/raglit"

	"github.com/iodesystems/dun/internal/rag"
	"github.com/iodesystems/dun/internal/rag/ragtest"
)

// raglit's embedder plugs straight in.
var _ Embedder = (*raglit.Embedder)(nil)

var sp = rag.Space{Owner: "host-a", Name: "notes"}

func TestContract(t *testing.T) {
	ragtest.Run(t, func(t *testing.T, root string) rag.Backend { return open(t, root, Options{}) })
}

// The contract again with an embedder: search is fused, and still finds
// what the text ranking finds.
func TestContractEmbedded(t *testing.T) {
	ragtest.Run(t, func(t *testing.T, root string) rag.Backend {
		return open(t, root, Options{Embedder: &fakeEmbed{}})
	})
}

func open(t *testing.T, root string, opt Options) *Backend {
	t.Helper()
	b, err := Open(root, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

// fakeEmbed is a two-dimensional embedding: how much a text is about cats
// and about boats. hook, when set, runs first on every call.
type fakeEmbed struct {
	hook  func(ctx context.Context) error
	calls int
}

func vec(s string) []float32 {
	s = strings.ToLower(s)
	var v [2]float32
	for _, w := range []string{"cat", "kitten", "feline", "purr"} {
		v[0] += float32(strings.Count(s, w))
	}
	for _, w := range []string{"boat", "sail", "hull", "keel"} {
		v[1] += float32(strings.Count(s, w))
	}
	return v[:]
}

func (f *fakeEmbed) EmbedDocs(ctx context.Context, texts []string) ([][]float32, error) {
	f.calls++
	if f.hook != nil {
		if err := f.hook(ctx); err != nil {
			return nil, err
		}
	}
	out := make([][]float32, len(texts))
	for i, s := range texts {
		out[i] = vec(s)
	}
	return out, nil
}

func (f *fakeEmbed) EmbedQuery(_ context.Context, s string) ([]float32, error) { return vec(s), nil }

func write(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func onlyJob(t *testing.T, b *Backend) rag.Job {
	t.Helper()
	js, err := b.Jobs(sp, 0)
	if err != nil || len(js) == 0 {
		t.Fatalf("jobs = %v, %v", js, err)
	}
	return js[0]
}

func TestVectorsFindWhatTheWordsDoNot(t *testing.T) {
	b := open(t, t.TempDir(), Options{Embedder: &fakeEmbed{}})
	cat := write(t, "cat.md", "The kitten will purr on the rug.\n")
	boat := write(t, "boat.md", "Scrape the hull before you sail.\n")
	if _, err := b.Enqueue(sp, rag.Doc{Path: cat}, rag.Doc{Path: boat}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Process(context.Background(), sp); err != nil {
		t.Fatal(err)
	}
	hs, err := b.Search(context.Background(), sp, "feline", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) == 0 || hs[0].Path != cat {
		t.Errorf("search feline = %v, want %s first", hs, cat)
	}
}

func TestBinaryIsRefusedAtExtract(t *testing.T) {
	b := open(t, t.TempDir(), Options{})
	p := write(t, "a.pdf", "%PDF-1.7\x00\x01\x02")
	if _, err := b.Enqueue(sp, rag.Doc{Path: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Process(context.Background(), sp); err != nil {
		t.Fatal(err)
	}
	if j := onlyJob(t, b); j.State != rag.Error || !strings.HasPrefix(j.Error, "extract: ") {
		t.Errorf("job = %+v, want an extract error", j)
	}
}

func TestUnchangedBytesSkipTheStages(t *testing.T) {
	emb := &fakeEmbed{}
	b := open(t, t.TempDir(), Options{Embedder: emb})
	p := write(t, "same.md", "a boat with a keel\n")
	for range 2 {
		if _, err := b.Enqueue(sp, rag.Doc{Path: p}); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Process(context.Background(), sp); err != nil {
			t.Fatal(err)
		}
	}
	if emb.calls != 1 {
		t.Errorf("embedded %d times, want once: the second read was unchanged", emb.calls)
	}
	if j := onlyJob(t, b); j.State != rag.Done || j.Fragments != 1 {
		t.Errorf("unchanged job = %+v, want done with the fragment it kept", j)
	}
	if _, err := b.Enqueue(sp, rag.Doc{Path: p, Title: "Renamed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Process(context.Background(), sp); err != nil {
		t.Fatal(err)
	}
	hs, err := b.Search(context.Background(), sp, "keel", 5)
	if err != nil || len(hs) != 1 || hs[0].Title != "Renamed" {
		t.Errorf("after a new title, hits = %v, %v", hs, err)
	}
}

// A job cut off by a stop goes back to pending, and the next Process runs it.
func TestCutOffJobIsRequeued(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	emb := &fakeEmbed{hook: func(context.Context) error { cancel(); return context.Canceled }}
	b := open(t, t.TempDir(), Options{Embedder: emb})
	p := write(t, "cut.md", "a cat\n")
	if _, err := b.Enqueue(sp, rag.Doc{Path: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Process(ctx, sp); err == nil {
		t.Fatal("a cut-off Process returned no error")
	}
	if j := onlyJob(t, b); j.State != rag.Pending {
		t.Fatalf("cut-off job = %+v, want pending", j)
	}
	emb.hook = nil
	if n, err := b.Process(context.Background(), sp); err != nil || n != 1 {
		t.Fatalf("process = %d, %v", n, err)
	}
	if j := onlyJob(t, b); j.State != rag.Done {
		t.Errorf("job = %+v", j)
	}
}

// A job a stopped process left running is pending when the space opens.
func TestRunningJobIsPendingAfterReopen(t *testing.T) {
	root := t.TempDir()
	b := open(t, root, Options{})
	p := write(t, "left.md", "a sail\n")
	if _, err := b.Enqueue(sp, rag.Doc{Path: p}); err != nil {
		t.Fatal(err)
	}
	s, err := b.space(sp, false)
	if err != nil {
		t.Fatal(err)
	}
	if j, err := s.claim(); err != nil || j == nil {
		t.Fatalf("claim = %v, %v", j, err)
	}
	if j := onlyJob(t, b); j.State != rag.Running {
		t.Fatalf("claimed job = %+v", j)
	}
	b.Close()
	b = open(t, root, Options{})
	if j := onlyJob(t, b); j.State != rag.Pending {
		t.Errorf("after reopen, job = %+v, want pending", j)
	}
}

func TestFTSSyntaxInAQueryIsWords(t *testing.T) {
	b := open(t, t.TempDir(), Options{})
	p := write(t, "q.md", "NEAR the AND gate\n")
	if _, err := b.Enqueue(sp, rag.Doc{Path: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Process(context.Background(), sp); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`gate"`, "AND", "NEAR(", "*", "-gate"} {
		if _, err := b.Search(context.Background(), sp, q, 5); err != nil {
			t.Errorf("search %q: %v", q, err)
		}
	}
}
